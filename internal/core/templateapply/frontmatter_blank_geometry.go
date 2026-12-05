package templateapply

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

// FrontmatterBlankGeometrySpec binds this layout-only change to the student's
// actual source, the current candidate and the user's explicit layout request.
type FrontmatterBlankGeometrySpec struct {
	SourcePath     string
	SourceSHA256   string
	DocumentSHA256 string
	Authority      string
}

type frontmatterBlankRegion struct {
	tail    []*splitMathElement
	context []string
	start   string
}

// ApplyFrontmatterBlankGeometry gives an excessive empty declaration tail a
// one-point exact line height. It retains every paragraph, run and section byte;
// only spacing line/lineRule may change. It does not remove parity blank pages.
func ApplyFrontmatterBlankGeometry(path string, spec FrontmatterBlankGeometrySpec) (int, error) {
	if spec.Authority != "user_requested_layout_quality" {
		return 0, fmt.Errorf("frontmatter blank geometry requires user-requested layout authority")
	}
	sourcePath, err := filepath.Abs(spec.SourcePath)
	if err != nil || spec.SourcePath == "" {
		return 0, fmt.Errorf("frontmatter blank geometry requires a source path")
	}
	candidatePath, err := filepath.Abs(path)
	if err != nil {
		return 0, fmt.Errorf("resolve frontmatter candidate: %w", err)
	}
	if strings.EqualFold(sourcePath, candidatePath) {
		return 0, fmt.Errorf("frontmatter candidate must not overwrite the student source")
	}
	for _, binding := range []struct{ path, hash string }{{sourcePath, spec.SourceSHA256}, {candidatePath, spec.DocumentSHA256}} {
		if err := frontmatterCheckHash(binding.path, binding.hash); err != nil {
			return 0, err
		}
	}
	source, err := ooxmlpkg.Open(sourcePath)
	if err != nil {
		return 0, fmt.Errorf("open frontmatter student source: %w", err)
	}
	candidate, err := ooxmlpkg.Open(candidatePath)
	if err != nil {
		return 0, fmt.Errorf("open frontmatter candidate: %w", err)
	}
	sourceXML, ok := source.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("student source is missing %s", documentTarget)
	}
	documentXML, ok := candidate.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("candidate is missing %s", documentTarget)
	}
	before := string(documentXML)
	region, err := frontmatterFindBlankRegion(string(sourceXML))
	if err != nil || region == nil {
		return 0, err
	}
	target, err := frontmatterFindBlankRegion(before)
	if err != nil {
		return 0, err
	}
	if target == nil || len(region.tail) != len(target.tail) || region.start != target.start || strings.Join(region.context, "\x00") != strings.Join(target.context, "\x00") {
		return 0, fmt.Errorf("frontmatter declaration and abstract scope differs from the bound student source")
	}
	for _, item := range []struct {
		pkg    *ooxmlpkg.DocxPackage
		region *frontmatterBlankRegion
	}{{source, region}, {candidate, target}} {
		styleSafe, err := frontmatterStyleSafety(item.pkg)
		if err != nil {
			return 0, err
		}
		for _, paragraph := range item.region.tail {
			if !frontmatterPureBlank(paragraph, true) || !styleSafe(paragraph) {
				return 0, fmt.Errorf("frontmatter blank tail has unsupported content, properties or inherited formatting")
			}
		}
	}
	updated, changed := before, 0
	for i := len(target.tail) - 1; i >= 0; i-- {
		paragraph := target.tail[i]
		raw := before[paragraph.start:paragraph.end]
		if !strings.HasPrefix(raw, "<w:p") {
			return 0, fmt.Errorf("frontmatter blank geometry requires the supported w: paragraph encoding")
		}
		next, didChange := ooxmlpatch.ApplyParagraphProperties(raw, ooxmlpatch.ParagraphPropertiesSpec{LineTwips: 20, LineRule: "exact"})
		if !didChange {
			continue
		}
		// The shared writer may reorder malformed properties. Such collateral
		// edits are outside this narrow authority and reject the entire batch.
		if stripParagraphSpacing(raw) != stripParagraphSpacing(next) || !frontmatterOtherSpacingEqual(raw, next) {
			return 0, fmt.Errorf("frontmatter writer changed properties outside the authorized line height")
		}
		updated = updated[:paragraph.start] + next + updated[paragraph.end:]
		changed++
	}
	if changed == 0 {
		return 0, nil
	}
	if err := frontmatterCheckHash(sourcePath, spec.SourceSHA256); err != nil {
		return 0, err
	}
	if err := frontmatterCheckHash(candidatePath, spec.DocumentSHA256); err != nil {
		return 0, err
	}
	if err := candidate.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := candidate.Write(candidatePath); err != nil {
		return 0, fmt.Errorf("write frontmatter blank geometry: %w", err)
	}
	return changed, nil
}

func frontmatterCheckHash(path, expected string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read frontmatter binding: %w", err)
	}
	if expected == "" || !strings.EqualFold(expected, fmt.Sprintf("%x", sha256.Sum256(data))) {
		return fmt.Errorf("frontmatter source or candidate SHA256 binding changed")
	}
	return nil
}

func frontmatterFindBlankRegion(raw string) (*frontmatterBlankRegion, error) {
	root, nodes, err := readSplitMathElements(raw)
	if err != nil {
		return nil, err
	}
	if root == nil || !root.is(splitMathWordNS, "document") {
		return nil, fmt.Errorf("frontmatter input has no Word document root")
	}
	figureProtectRangeScopes(nodes)
	body := figureChild(root, splitMathWordNS, "body")
	if body == nil {
		return nil, fmt.Errorf("frontmatter input has no unique body")
	}
	declaration, abstract := -1, -1
	for i, child := range body.children {
		if !child.is(splitMathWordNS, "p") {
			continue
		}
		key := figureCaptionKey(child)
		if strings.Contains(key, "原创性声明") {
			if declaration >= 0 {
				return nil, nil
			}
			declaration = i
		}
		if key == "摘要" || key == "中文摘要" {
			if abstract >= 0 {
				return nil, nil
			}
			abstract = i
		}
	}
	if declaration < 0 || abstract <= declaration {
		return nil, nil
	}
	boundary := abstract - 1
	for boundary > declaration && frontmatterSection(body.children[boundary]) == nil && frontmatterPureBlank(body.children[boundary], false) {
		boundary--
	}
	section := frontmatterSection(body.children[boundary])
	if section == nil || boundary <= declaration || !frontmatterPureBlank(body.children[boundary], true) {
		return nil, nil
	}
	start := figureChild(section, splitMathWordNS, "type")
	// Retain right-page requirements. This repair only has evidence for a
	// next-page CN abstract following the student's declaration section.
	if start == nil || start.attr(splitMathWordNS, "val") != "nextPage" {
		return nil, nil
	}
	first := boundary
	for first > declaration && frontmatterSection(body.children[first-1]) == nil && figureCaptionKey(body.children[first-1]) == "" {
		first--
	}
	// A lone padding paragraph plus the boundary is not excessive evidence.
	if boundary-first+1 < 3 {
		return nil, nil
	}
	if boundary-first+1 > 128 {
		return nil, fmt.Errorf("frontmatter blank tail exceeds the supported 128-paragraph bound")
	}
	region := &frontmatterBlankRegion{tail: body.children[first : boundary+1], start: "nextPage"}
	for _, child := range body.children[declaration:first] {
		if !child.is(splitMathWordNS, "p") || frontmatterSection(child) != nil {
			return nil, nil
		}
		region.context = append(region.context, frontmatterVisibleText(child))
	}
	context := strings.Join(region.context, "")
	if !strings.Contains(context, "签") || !strings.Contains(context, "年") || !strings.Contains(context, "月") || !strings.Contains(context, "日") {
		return nil, nil
	}
	return region, nil
}

func frontmatterSection(p *splitMathElement) *splitMathElement {
	properties := figureChild(p, splitMathWordNS, "pPr")
	if properties == nil {
		return nil
	}
	return figureChild(properties, splitMathWordNS, "sectPr")
}

func frontmatterVisibleText(node *splitMathElement) string {
	if node.is(splitMathWordNS, "t") {
		return node.text
	}
	var text strings.Builder
	for _, child := range node.children {
		text.WriteString(frontmatterVisibleText(child))
	}
	return text.String()
}

func frontmatterPureBlank(p *splitMathElement, sectionAllowed bool) bool {
	if !p.is(splitMathWordNS, "p") || p.opaque || p.externallyScoped || strings.TrimSpace(p.text) != "" {
		return false
	}
	if _, unique := figureReservationUniqueChild(p, "pPr"); !unique {
		return false
	}
	for _, child := range p.children {
		if child.is(splitMathWordNS, "pPr") {
			if child.opaque || strings.TrimSpace(child.text) != "" {
				return false
			}
			seen := map[string]bool{}
			for _, property := range child.children {
				if seen[property.Name.Local] {
					return false
				}
				seen[property.Name.Local] = true
				if sectionAllowed && property.is(splitMathWordNS, "sectPr") {
					continue
				}
				if !frontmatterSafeProperty(property) {
					return false
				}
			}
			continue
		}
		if !child.is(splitMathWordNS, "r") || child.opaque || strings.TrimSpace(child.text) != "" {
			return false
		}
		for _, property := range child.children {
			if !property.is(splitMathWordNS, "rPr") || !frontmatterSafeProperty(property) {
				return false
			}
		}
	}
	return true
}

func frontmatterSafeProperty(property *splitMathElement) bool {
	if property.Name.Space != splitMathWordNS || property.opaque || strings.TrimSpace(property.text) != "" {
		return false
	}
	switch property.Name.Local {
	case "pPr", "rPr", "pStyle", "rFonts", "sz", "szCs", "b", "bCs", "i", "iCs", "kern", "color", "lang", "noProof", "spacing", "ind", "jc", "widowControl", "suppressAutoHyphens":
	case "bidi", "keepNext", "keepLines", "pageBreakBefore":
		if !figureReservationOff(property.attr(splitMathWordNS, "val")) {
			return false
		}
	default:
		return false
	}
	if property.Name.Local != "pPr" && property.Name.Local != "rPr" && len(property.children) != 0 {
		return false
	}
	seen := map[string]bool{}
	for _, child := range property.children {
		if seen[child.Name.Local] || !frontmatterSafeProperty(child) {
			return false
		}
		seen[child.Name.Local] = true
	}
	return true
}

func frontmatterStyleSafety(pkg *ooxmlpkg.DocxPackage) (func(*splitMathElement) bool, error) {
	raw, exists := pkg.Get("word/styles.xml")
	if !exists {
		return func(p *splitMathElement) bool {
			properties := figureChild(p, splitMathWordNS, "pPr")
			return properties == nil || figureChild(properties, splitMathWordNS, "pStyle") == nil
		}, nil
	}
	root, _, err := readSplitMathElements(string(raw))
	if err != nil || root == nil || !root.is(splitMathWordNS, "styles") {
		return nil, fmt.Errorf("frontmatter inherited styles are invalid")
	}
	styles := map[string]*splitMathElement{}
	defaultID := ""
	for _, style := range root.children {
		if style.is(splitMathWordNS, "docDefaults") {
			for _, defaults := range style.children {
				for _, properties := range defaults.children {
					if !frontmatterSafeProperty(properties) {
						return nil, fmt.Errorf("frontmatter default formatting is unsupported")
					}
				}
			}
		}
		if style.is(splitMathWordNS, "style") {
			id := style.attr(splitMathWordNS, "styleId")
			if id == "" || styles[id] != nil {
				return nil, fmt.Errorf("frontmatter styles have missing or duplicate identities")
			}
			styles[id] = style
			if style.attr(splitMathWordNS, "type") == "paragraph" && figureReservationOn(style.attr(splitMathWordNS, "default")) {
				if defaultID != "" {
					return nil, fmt.Errorf("frontmatter styles have multiple default paragraph styles")
				}
				defaultID = id
			}
		}
	}
	return func(p *splitMathElement) bool {
		id := defaultID
		if properties := figureChild(p, splitMathWordNS, "pPr"); properties != nil {
			if reference := figureChild(properties, splitMathWordNS, "pStyle"); reference != nil {
				id = reference.attr(splitMathWordNS, "val")
			}
		}
		seen := map[string]bool{}
		for id != "" {
			style := styles[id]
			if style == nil || seen[id] || style.attr(splitMathWordNS, "type") != "paragraph" {
				return false
			}
			seen[id] = true
			for _, property := range style.children {
				if (property.is(splitMathWordNS, "pPr") || property.is(splitMathWordNS, "rPr")) && !frontmatterSafeProperty(property) {
					return false
				}
			}
			id = ""
			if base := figureChild(style, splitMathWordNS, "basedOn"); base != nil {
				id = base.attr(splitMathWordNS, "val")
			}
		}
		return true
	}, nil
}

func stripParagraphSpacing(raw string) string {
	return spacingPattern.ReplaceAllString(raw, "")
}

func frontmatterOtherSpacingEqual(before, after string) bool {
	attributes := func(raw string) (map[string]string, bool) {
		root, _, err := readSplitMathElements(`<w:root xmlns:w="` + splitMathWordNS + `">` + spacingPattern.FindString(raw) + `</w:root>`)
		if err != nil || root == nil {
			return nil, false
		}
		values := map[string]string{}
		if spacing := figureChild(root, splitMathWordNS, "spacing"); spacing != nil {
			for _, attribute := range spacing.Attr {
				if attribute.Name.Space == splitMathWordNS && (attribute.Name.Local == "line" || attribute.Name.Local == "lineRule") {
					continue
				}
				values[attribute.Name.Space+":"+attribute.Name.Local] = attribute.Value
			}
		}
		return values, true
	}
	old, ok := attributes(before)
	if !ok {
		return false
	}
	next, ok := attributes(after)
	if !ok || len(old) != len(next) {
		return false
	}
	for attribute, value := range old {
		if next[attribute] != value {
			return false
		}
	}
	return true
}
