package transplant

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/paper-format-checker/backend/internal/core/blockmap"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templatecompile"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const defaultPatchTarget = "word/document.xml"
const contentTableMaxWidth = 8640
const longTableRowsPerPage = 20

var finalSectPrPattern = regexp.MustCompile(`(?s)<w:sectPr(?:\s[^>]*)?>.*?</w:sectPr>`)
var tablePattern = regexp.MustCompile(`(?s)<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
var bracketCitationPattern = regexp.MustCompile(`\[\d+(?:-\d+)?\]`)
var fallbackStartTagPattern = regexp.MustCompile(`<mc:Fallback\b[^>]*>`)
var startTagAttributePattern = regexp.MustCompile(`\s+([A-Za-z_][A-Za-z0-9_.:-]*)\s*=\s*("[^"]*"|'[^']*')`)
var levelJustificationStartPattern = regexp.MustCompile(`(<w:lvlJc\b[^>]*\bw:val=")start("[^>]*/>)`)
var charsetCharacterSetPattern = regexp.MustCompile(`(<w:charset\b[^>]*)\s+w:characterSet=("[^"]*"|'[^']*')`)
var logicalJustificationPattern = regexp.MustCompile(`(<w:jc\b[^>]*\bw:val=")(start|end)("[^>]*/>)`)
var shortSymbolCharacterPattern = regexp.MustCompile(`<w:sym\b[^>]*\bw:char="[0-9A-Fa-f]{1,3}"[^>]*/>`)
var symbolCharacterAttributePattern = regexp.MustCompile(`w:char="([0-9A-Fa-f]+)"`)
var emptyGutterPattern = regexp.MustCompile(`\s+w:gutter=""`)
var vmlElementIDPattern = regexp.MustCompile(`<v:[A-Za-z][A-Za-z0-9]*\b[^>]*\bid="([^"]+)"[^>]*>`)
var unqualifiedIDAttributePattern = regexp.MustCompile(`\bid="([^"]+)"`)
var styleDefinitionPattern = regexp.MustCompile(`<w:style\b[^>]*\bw:styleId="([^"]+)"`)
var styleReferencePattern = regexp.MustCompile(`<w:(?:pStyle|rStyle|tblStyle)\b[^>]*\bw:val="([^"]+)"[^>]*/>`)
var pageSizePattern = regexp.MustCompile(`<w:pgSz\b[^>]*/>`)
var pageMarginPattern = regexp.MustCompile(`<w:pgMar\b[^>]*/>`)
var drawingExtentPattern = regexp.MustCompile(`<wp:extent\b[^>]*\bcx="([0-9]+)"[^>]*\bcy="([0-9]+)"[^>]*/>`)
var tableStartPattern = regexp.MustCompile(`<w:tbl(?:\s[^>]*)?>`)
var tablePropertyStartPattern = regexp.MustCompile(`(?s)<w:tblPr(?:\s[^>]*)?>`)
var tablePropertyPattern = regexp.MustCompile(`(?s)<w:tblPr(?:\s[^>]*)?>.*?</w:tblPr>`)
var tableWidthPattern = regexp.MustCompile(`<w:tblW\b[^>]*/>`)
var tableBordersPattern = regexp.MustCompile(`(?s)<w:tblBorders>.*?</w:tblBorders>`)
var tableCellMarginPattern = regexp.MustCompile(`(?s)<w:tblCellMar>.*?</w:tblCellMar>`)
var tableCellBordersPattern = regexp.MustCompile(`(?s)<w:tcBorders>.*?</w:tcBorders>`)
var floatingTablePropertyPattern = regexp.MustCompile(`(?s)<w:tblpPr\b[^>]*/>`)
var tableOverlapPropertyPattern = regexp.MustCompile(`(?s)<w:tblOverlap\b[^>]*/>`)
var autoTableWidthPattern = regexp.MustCompile(`<w:tblW\b[^>]*\bw:w="0"[^>]*/>`)
var tableGridColWidthPattern = regexp.MustCompile(`<w:gridCol\b[^>]*\bw:w="([0-9]+)"[^>]*/>`)
var tableCellWidthPattern = regexp.MustCompile(`<w:tcW\b[^>]*\bw:w="([0-9]+)"[^>]*/>`)
var tableParagraphIndentPattern = regexp.MustCompile(`<w:ind\b[^>]*/>`)
var tableJustifyBothPattern = regexp.MustCompile(`<w:jc\b[^>]*\bw:val="both"[^>]*/>`)
var tableJustificationPattern = regexp.MustCompile(`<w:jc\b[^>]*/>`)
var tableAnyFontSizePattern = regexp.MustCompile(`<w:sz(Cs)?\b[^>]*/>`)
var tableFontSize24Pattern = regexp.MustCompile(`<w:sz(Cs)? w:val="24"/>`)
var tableRowHeightPattern = regexp.MustCompile(`<w:trHeight\b[^>]*/>`)
var tableRowCantSplitPattern = regexp.MustCompile(`<w:cantSplit\b[^>]*/>`)
var tableRowStartPattern = regexp.MustCompile(`<w:tr(?:\s[^>]*)?>`)
var tableRowPropertyStartPattern = regexp.MustCompile(`<w:trPr(?:\s[^>]*)?>`)
var numberedHeadingPattern = regexp.MustCompile(`^\d+(?:\.\d+)*\s*\S+`)
var numberedHeadingTextPattern = regexp.MustCompile(`^(\d+(?:\.\d+)*)(\s*)(\S.*)$`)
var tocEntryPattern = regexp.MustCompile(`^.+\s+(\d+|[IVXLCDM]+)$`)
var tableCaptionPattern = regexp.MustCompile(`^(?:\x{8868}|\x{7eed}\x{8868})\s*\S+`)
var normalTableCaptionNumberPattern = regexp.MustCompile(`^\s*\x{8868}\s*(\d+)([-.\x{ff0e}])(\d+)\s+`)
var continuedTableCaptionNumberPattern = regexp.MustCompile(`^(\s*\x{7eed}\x{8868}\s*)\d+([-\.\x{ff0e}])\d+(\s+.*)$`)
var headerReferencePattern = regexp.MustCompile(`<w:headerReference\b[^>]*/>`)
var headerReferenceIDPattern = regexp.MustCompile(`<w:headerReference\b[^>]*\br:id="([^"]+)"[^>]*/>`)
var footerReferenceIDPattern = regexp.MustCompile(`<w:footerReference\b[^>]*\br:id="([^"]+)"[^>]*/>`)
var evenFooterReferencePattern = regexp.MustCompile(`<w:footerReference\b[^>]*\bw:type="even"[^>]*\br:id="([^"]+)"[^>]*/>`)
var relationshipPattern = regexp.MustCompile(`<Relationship\b[^>]*/>`)
var relIDPattern = regexp.MustCompile(`Id="rId(\d+)"`)
var footerNamePattern = regexp.MustCompile(`^word/footer\d+\.xml$`)
var xmlAttributePattern = regexp.MustCompile(`\b([A-Za-z_:][A-Za-z0-9_.:-]*)="([^"]*)"`)
var shadingPattern = regexp.MustCompile(`<w:shd\b[^>]*/>`)
var documentBackgroundPattern = regexp.MustCompile(`<w:background\b[^>]*/>`)
var pageBreakBeforePattern = regexp.MustCompile(`<w:pageBreakBefore\b[^>]*/>`)
var keepNextPattern = regexp.MustCompile(`<w:keepNext\b[^>]*/>`)
var keepLinesPattern = regexp.MustCompile(`<w:keepLines\b[^>]*/>`)
var widowControlPattern = regexp.MustCompile(`<w:widowControl\b[^>]*/>`)

type GenerateInput struct {
	CompiledTemplate *templatecompile.CompiledTemplatePackage
	Mapping          *blockmap.MappingResult
	OutputPath       string
	SourcePath       string
	RepairContract   *repaircontract.Contract
	TemplateProfile  *templateprofile.Profile
}

type Transplanter struct{}

type replacementSet struct {
	inline             map[string]string
	paragraph          map[string]string
	fallbackParagraphs string
	fallbackReferences string
	fallbackThanks     string
}

// transplantProfile is the template Profile injected by Generate.  Leaf
// functions that produce header/footer XML or fallback paragraph styles
// will prefer values from this Profile when available.
var transplantProfile *templateprofile.Profile

// SetTransplantProfile injects a template Profile.  Called automatically
// by Generate; external callers should not need this.
func SetTransplantProfile(p *templateprofile.Profile) {
	transplantProfile = p
}

func getTransplantStyle(key string) *templateprofile.StyleRule {
	if transplantProfile == nil || transplantProfile.Styles == nil {
		return nil
	}
	if sr, ok := transplantProfile.Styles[key]; ok {
		return &sr
	}
	return nil
}

func profileStyleToParagraphStyle(pr *templateprofile.StyleRule, defaults paragraphStyle) paragraphStyle {
	ps := defaults
	if pr.FontEastAsia != "" {
		ps.EastAsiaFont = pr.FontEastAsia
	}
	if pr.FontASCII != "" {
		ps.AsciiFont = pr.FontASCII
	}
	if pr.FontHAnsi != "" {
		ps.HAnsiFont = pr.FontHAnsi
	}
	if pr.FontCS != "" {
		ps.ComplexFont = pr.FontCS
	}
	if pr.FontHint != "" {
		ps.FontHint = pr.FontHint
	}
	if pr.FontSizeHalfPt != "" {
		val, err := strconv.Atoi(strings.TrimSpace(pr.FontSizeHalfPt))
		if err == nil {
			ps.Size = val
		}
	}
	if pr.ComplexSizeHalfPt != "" {
		val, err := strconv.Atoi(strings.TrimSpace(pr.ComplexSizeHalfPt))
		if err == nil {
			ps.ComplexSize = val
		}
	}
	if pr.BoldSet {
		ps.BoldSet = true
		ps.Bold = pr.Bold
	}
	if pr.ItalicSet {
		ps.ItalicSet = true
		ps.Italic = pr.Italic
	}
	if pr.Alignment != "" {
		ps.Alignment = pr.Alignment
	}
	if pr.Line != "" {
		line, err := strconv.Atoi(strings.TrimSpace(pr.Line))
		if err == nil {
			ps.Line = line
		}
	}
	if pr.LineRule != "" {
		ps.LineRule = pr.LineRule
	}
	if pr.BeforeTwips != "" {
		if value, err := strconv.Atoi(strings.TrimSpace(pr.BeforeTwips)); err == nil {
			ps.Before = value
		}
	}
	if pr.AfterTwips != "" {
		if value, err := strconv.Atoi(strings.TrimSpace(pr.AfterTwips)); err == nil {
			ps.After = value
		}
	}
	if pr.BeforeLines != "" {
		if value, err := strconv.Atoi(strings.TrimSpace(pr.BeforeLines)); err == nil {
			ps.BeforeLines = value
		}
	}
	if pr.AfterLines != "" {
		if value, err := strconv.Atoi(strings.TrimSpace(pr.AfterLines)); err == nil {
			ps.AfterLines = value
		}
	}
	if pr.FirstLineChars != "" {
		fc, err := strconv.Atoi(strings.TrimSpace(pr.FirstLineChars))
		if err == nil {
			ps.FirstLineChars = fc
		}
	}
	if pr.FirstLineTwips != "" {
		if value, err := strconv.Atoi(strings.TrimSpace(pr.FirstLineTwips)); err == nil {
			ps.FirstLine = value
		}
	}
	if pr.OutlineLevel != "" {
		if value, err := strconv.Atoi(strings.TrimSpace(pr.OutlineLevel)); err == nil {
			ps.OutlineLevel = value
			ps.OutlineLevelSet = true
		}
	}
	return ps
}

func NewTransplanter() *Transplanter {
	return &Transplanter{}
}

func (t *Transplanter) Generate(ctx context.Context, input GenerateInput) error {

	if ctx == nil {
		return fmt.Errorf("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateInput(input); err != nil {
		return err
	}
	SetTransplantProfile(input.TemplateProfile)
	log.Printf("component=transplant stage=start targets=%d bindings=%d", len(input.CompiledTemplate.PatchTargets), len(input.Mapping.Bindings))

	pkg, err := ooxmlpkg.Open(input.CompiledTemplate.SkeletonPath)
	if err != nil {
		return fmt.Errorf("open skeleton docx %q: %w", input.CompiledTemplate.SkeletonPath, err)
	}
	usesCQRWSTNormalizers := packageUsesCQRWSTNormalizers(pkg)

	// 若提供了学生源 DOCX，预先对包含无损结构（图片/公式/脚注/尾注/书签/列表编号/超链接）的 XML 块
	// 执行跨包资源迁移与 ID 防冲突重映射。
	bindingsForRender := append([]blockmap.Binding(nil), input.Mapping.Bindings...)
	if strings.TrimSpace(input.SourcePath) != "" {
		bindingsForRender, err = mergeBindingsSourceResources(input.SourcePath, pkg, bindingsForRender)
		if err != nil {
			return fmt.Errorf("merge source package resources: %w", err)
		}
	}

	var allowedUnnumberedTOC map[string]bool
	templateTOCPkgPath := strings.TrimSpace(input.CompiledTemplate.SkeletonSource)
	if templateTOCPkgPath == "" {
		templateTOCPkgPath = input.CompiledTemplate.SkeletonPath
	}
	if strings.TrimSpace(templateTOCPkgPath) != "" {
		if tplPkg, tplErr := ooxmlpkg.Open(templateTOCPkgPath); tplErr == nil {
			allowedUnnumberedTOC = ExtractTemplateTOCUnnumberedFromPackage(tplPkg)
		}
	}

	allowContentRewrite := input.RepairContract == nil || !input.RepairContract.Blocks("visible_content_rewrite")
	replacements := buildReplacementsWithTemplateTOC(bindingsForRender, input.Mapping.HasTOC, input.CompiledTemplate.MappingContract, allowedUnnumberedTOC, input.CompiledTemplate.StyleProfiles, allowContentRewrite)
	coverFields := input.Mapping.CoverFields
	for _, target := range patchTargets(input.CompiledTemplate.PatchTargets) {
		log.Printf("component=transplant stage=patch target=%q", target)
		content, ok := pkg.Get(target)
		if !ok {
			// 允许缺少可选的 word/settings.xml（精简上传模板可能无此部件，后续 ensureUpdateFieldsOnOpen 会自动创建）
			if target == "word/settings.xml" {
				continue
			}
			return fmt.Errorf("patch target %q not found in skeleton docx", target)
		}
		patched, applied := applyReplacements(string(content), replacements)
		fullBodyRebuilt := false
		if target == defaultPatchTarget && usesCQRWSTNormalizers {
			if rebuilt := rebuildCQRWSTDocumentBody(patched, coverFields, replacements.fallbackParagraphs, replacements.fallbackReferences, replacements.fallbackThanks); rebuilt != "" {
				patched = rebuilt
				applied = true
				fullBodyRebuilt = true
			}
		}
		if target == defaultPatchTarget && !fullBodyRebuilt && !applied && strings.TrimSpace(replacements.fallbackParagraphs) != "" {
			patched = injectParagraphsBeforeFinalSection(patched, replacements.fallbackParagraphs)
		}
		if target == defaultPatchTarget && len(coverFields) > 0 && !fullBodyRebuilt {
			if !usesCQRWSTNormalizers {
				patched = fillCoverTableFields(patched, coverFields)
				patched = fillCoverTextBoxFields(patched, coverFields)
			} else if rebuilt := rebuildCQRWSTCoverPage(patched, coverFields); rebuilt != "" {
				patched = rebuilt
			} else {
				patched = fillCoverTableFields(patched, coverFields)
				patched = fillCoverTextBoxFields(patched, coverFields)
			}
		}
		if target == defaultPatchTarget && !fullBodyRebuilt && strings.TrimSpace(replacements.fallbackReferences) != "" && !strings.Contains(string(content), "{{references}}") {
			patched = injectParagraphsAfterHeading(patched, replacements.fallbackReferences, []string{"References", "参考文献"})
		}
		patched = normalizeRendererIncompatibleXML(patched)
		if target == defaultPatchTarget {
			if err := validateXML(patched); err != nil {
				return fmt.Errorf("generated %s is invalid XML: %w", target, err)
			}
		}
		pkg.Set(target, []byte(patched))
	}
	normalizePackageXML(pkg)
	ooxmlpatch.FinalizeReviewMarkup(pkg)
	// Comments present here originate from the template skeleton. Student
	// comments are handled by the in-place repair path and are never removed.

	ooxmlpatch.RemoveComments(pkg)
	if !usesCQRWSTNormalizers {
		ensureAllBodySectPrFooterReferences(pkg)
	}
	ensureUpdateFieldsOnOpen(pkg)
	if _, err := ooxmlpatch.ApplyHeadingNumberingDefinitions(pkg, []string{"1", "1.1", "1.1.1"}); err != nil {
		return err
	}
	if usesCQRWSTNormalizers {
		templateHeaders, templateFooters, extractErr := extractTemplateParts(input.CompiledTemplate.SkeletonSource)
		if extractErr != nil {
			log.Printf("component=transplant warning=template_header_footer_extract_failed err=%v", extractErr)
		}
		if input.TemplateProfile == nil || !input.TemplateProfile.Header.Exists {
			normalizeCQRWSTMainHeader(pkg, coverFields, templateHeaders)
		} else {
			materializeCQRWSTMainHeader(pkg, coverFields, templateHeaders)
		}
		normalizeCQRWSTFrontFooter(pkg, templateFooters)
		normalizeCQRWSTMainFooter(pkg, templateFooters)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(input.OutputPath), 0o755); err != nil {
		return fmt.Errorf("create output dir for generated docx %q: %w", input.OutputPath, err)
	}
	if err := pkg.Write(input.OutputPath); err != nil {
		return fmt.Errorf("write generated docx %q: %w", input.OutputPath, err)
	}
	log.Printf("component=transplant stage=complete")
	return nil
}

func packageUsesCQRWSTNormalizers(pkg *ooxmlpkg.DocxPackage) bool {
	if pkg == nil {
		return false
	}
	for _, name := range pkg.Names() {
		if !isCQRWSTDetectionPart(name) {
			continue
		}
		content, ok := pkg.Get(name)
		if ok && containsCQRWSTMarker(string(content)) {
			return true
		}
	}
	return false
}

func UsesCQRWSTNormalizers(path string) bool {
	pkg, err := ooxmlpkg.Open(path)
	return err == nil && packageUsesCQRWSTNormalizers(pkg)
}

func packageContainsRefreshableField(pkg *ooxmlpkg.DocxPackage) bool {
	if pkg == nil {
		return false
	}
	for _, name := range pkg.Names() {
		if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		if isProtectedNoteOrCommentPart(name) {
			continue
		}
		content, ok := pkg.Get(name)
		if ok && refreshableFieldPattern.Match(content) {
			return true
		}
	}
	return false
}

func ensureUpdateFieldsOnOpen(pkg *ooxmlpkg.DocxPackage) {
	if pkg == nil {
		return
	}
	settingsXML := `<?xml version="1.0" encoding="UTF-8"?><w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"></w:settings>`
	if content, ok := pkg.Get("word/settings.xml"); ok && strings.TrimSpace(string(content)) != "" {
		settingsXML = string(content)
	}
	document, _ := pkg.Get(defaultPatchTarget)
	spec := ooxmlpatch.SettingsPropertiesSpec{
		UpdateFieldsOnOpen: true,
		EvenAndOddHeaders:  evenFooterHasPageField(pkg, string(document)),
	}
	if updated, ok := ooxmlpatch.ApplySettingsProperties(settingsXML, spec); ok {
		pkg.Set("word/settings.xml", []byte(updated))
	}
	ooxmlpatch.EnsurePartRelationship(pkg, "word/settings.xml", ooxmlpatch.SettingsRelationshipType, ooxmlpatch.SettingsContentType)
}

// evenFooterHasPageField checks whether any even footer referenced in the
// document actually contains a PAGE field. If no even footer exists or none
// contains PAGE, Word would render even pages without page numbers when
// evenAndOddHeaders is enabled — so we must not enable it.
func evenFooterHasPageField(pkg *ooxmlpkg.DocxPackage, documentXML string) bool {
	for _, match := range evenFooterReferencePattern.FindAllStringSubmatch(documentXML, -1) {
		if len(match) < 2 || match[1] == "" {
			continue
		}
		target := relationshipTarget(pkg, match[1])
		if target == "" {
			continue
		}
		content, ok := pkg.Get(target)
		if !ok {
			continue
		}
		if strings.Contains(string(content), " PAGE ") {
			return true
		}
	}
	return false
}

// NormalizeFinalDOCX applies the safe package cleanup used by the template
// transplant path to formatter outputs produced by the other engines.
func NormalizeFinalDOCX(path string) (int, error) {
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	changed := ooxmlpatch.FinalizeReviewMarkup(pkg)
	changed += removeDanglingStyleReferences(pkg)
	for _, name := range pkg.Names() {
		if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		if isProtectedNoteOrCommentPart(name) {
			continue
		}
		content, ok := pkg.Get(name)
		if !ok {
			continue
		}
		updated := removeWhiteDocumentBackground(string(content))
		updated = removeWhiteShading(updated)
		updated = logicalJustificationPattern.ReplaceAllStringFunc(updated, normalizeLogicalJustification)
		updated = shortSymbolCharacterPattern.ReplaceAllStringFunc(updated, normalizeSymbolCharacter)
		updated = emptyGutterPattern.ReplaceAllString(updated, "")
		updated = deduplicateVMLIDs(updated)
		if name == defaultPatchTarget {
			beforeParagraphs := countTopLevelParagraphs(updated)
			updated = fallbackStartTagPattern.ReplaceAllStringFunc(updated, deduplicateStartTagAttributes)
			logParagraphMutation(name, "fallback-attributes", beforeParagraphs, updated)
			beforeParagraphs = countTopLevelParagraphs(updated)
			updated = normalizeContentTablesStructurally(updated)
			logParagraphMutation(name, "content-tables", beforeParagraphs, updated)
			beforeParagraphs = countTopLevelParagraphs(updated)
			updated = constrainOversizedDrawings(updated)
			logParagraphMutation(name, "drawings", beforeParagraphs, updated)
		}
		if strings.HasPrefix(name, "word/footer") && strings.Contains(updated, "PAGE") {
			updated = replaceTopLevelParagraphs(updated, func(paragraph string) string {
				if !strings.Contains(paragraph, "PAGE") {
					return paragraph
				}
				centered, _ := ooxmlpatch.ApplyParagraphProperties(paragraph, ooxmlpatch.ParagraphPropertiesSpec{Alignment: "center"})
				return centered
			})
		}
		if name == "word/numbering.xml" {
			updated = levelJustificationStartPattern.ReplaceAllString(updated, `${1}left${2}`)
		}
		if name == "word/fontTable.xml" {
			updated = charsetCharacterSetPattern.ReplaceAllString(updated, `${1}`)
		}
		if updated != string(content) {
			pkg.Set(name, []byte(updated))
			changed++
		}
	}
	settingsBefore, _ := pkg.Get("word/settings.xml")
	ensureUpdateFieldsOnOpen(pkg)
	settingsAfter, _ := pkg.Get("word/settings.xml")
	if !bytes.Equal(settingsBefore, settingsAfter) {
		changed++
	}
	if changed == 0 {
		return 0, nil
	}
	return changed, pkg.Write(path)
}

func isProtectedNoteOrCommentPart(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "word/comments") ||
		lower == "word/footnotes.xml" ||
		lower == "word/endnotes.xml"
}

func countTopLevelParagraphs(content string) int {
	spans, err := topLevelElementSpans(content, "p")
	if err != nil {
		return 0
	}
	return len(spans)
}

func logParagraphMutation(name, operation string, before int, content string) {
	after := countTopLevelParagraphs(content)
	if before != after {
		log.Printf("[内容保全] part=%s operation=%s paragraphs=%d->%d", name, operation, before, after)
	}
}

type xmlElementSpan struct {
	start, end int
	hasNested  bool
}

func normalizeContentTablesStructurally(content string) string {
	spans, err := leafElementSpans(content, "tbl")
	if err != nil {
		return content
	}
	updated := content
	for index := len(spans) - 1; index >= 0; index-- {
		span := spans[index]
		table := updated[span.start:span.end]
		if isCoverLayoutTableXML(table) {
			continue
		}
		replacement := floatingTablePropertyPattern.ReplaceAllString(table, "")
		replacement = tableOverlapPropertyPattern.ReplaceAllString(replacement, "")
		replacement = normalizeAutoTableWidths(replacement)
		replacement = ensureTableHasStableLayout(replacement)
		replacement = allowTableRowsToSplitAndRepeatHeader(replacement)
		updated = updated[:span.start] + replacement + updated[span.end:]
	}
	return updated
}

func leafElementSpans(content string, localName string) ([]xmlElementSpan, error) {
	decoder := xml.NewDecoder(strings.NewReader(content))
	var stack []xmlElementSpan
	var spans []xmlElementSpan
	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			return spans, nil
		}
		if err != nil {
			return nil, err
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if typed.Name.Local == localName {
				if len(stack) > 0 {
					stack[len(stack)-1].hasNested = true
				}
				stack = append(stack, xmlElementSpan{start: start})
			}
		case xml.EndElement:
			if typed.Name.Local != localName || len(stack) == 0 {
				continue
			}
			span := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			span.end = int(decoder.InputOffset())
			if !span.hasNested {
				spans = append(spans, span)
			}
		}
	}
}

func topLevelElementSpans(content string, localName string) ([]xmlElementSpan, error) {
	decoder := xml.NewDecoder(strings.NewReader(content))
	depth := 0
	currentStart := -1
	var spans []xmlElementSpan
	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			return spans, nil
		}
		if err != nil {
			return nil, err
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if typed.Name.Local == localName {
				if depth == 0 {
					currentStart = start
				}
				depth++
			}
		case xml.EndElement:
			if typed.Name.Local == localName && depth > 0 {
				depth--
				if depth == 0 && currentStart >= 0 {
					spans = append(spans, xmlElementSpan{
						start: currentStart,
						end:   int(decoder.InputOffset()),
					})
					currentStart = -1
				}
			}
		}
	}
}

func replaceTopLevelParagraphs(content string, transform func(string) string) string {
	spans, err := topLevelElementSpans(content, "p")
	if err != nil || len(spans) == 0 {
		return content
	}
	updated := content
	for index := len(spans) - 1; index >= 0; index-- {
		span := spans[index]
		paragraph := updated[span.start:span.end]
		replacement := transform(paragraph)
		if replacement != paragraph {
			updated = updated[:span.start] + replacement + updated[span.end:]
		}
	}
	return updated
}

func replaceTopLevelParagraphsForward(content string, transform func(string) string) string {
	spans, err := topLevelElementSpans(content, "p")
	if err != nil || len(spans) == 0 {
		return content
	}
	var builder strings.Builder
	builder.Grow(len(content))
	cursor := 0
	changed := false
	for _, span := range spans {
		if span.start > cursor {
			builder.WriteString(content[cursor:span.start])
		}
		paragraph := content[span.start:span.end]
		replacement := transform(paragraph)
		if replacement != paragraph {
			changed = true
		}
		builder.WriteString(replacement)
		cursor = span.end
	}
	if !changed {
		return content
	}
	if cursor < len(content) {
		builder.WriteString(content[cursor:])
	}
	return builder.String()
}

func xmlOpenTagEnd(fragment string) int {
	if !strings.HasPrefix(fragment, "<") {
		return -1
	}
	var quote byte
	for i := 1; i < len(fragment); i++ {
		ch := fragment[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '>':
			return i
		}
	}
	return -1
}

func isCoverLayoutTableXML(table string) bool {
	text := xmlText(table)
	matches := 0
	for _, marker := range []string{"题目", "学院", "专业", "班级", "学号", "姓名", "指导教师"} {
		if strings.Contains(text, marker) {
			matches++
		}
	}
	return matches >= 2 || strings.Contains(text, "题目")
}

func removeDanglingStyleReferences(pkg *ooxmlpkg.DocxPackage) int {
	styles, ok := pkg.Get("word/styles.xml")
	if !ok {
		return 0
	}
	defined := make(map[string]bool)
	for _, match := range styleDefinitionPattern.FindAllStringSubmatch(string(styles), -1) {
		defined[match[1]] = true
	}
	changed := 0
	for _, name := range pkg.Names() {
		if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") || name == "word/styles.xml" {
			continue
		}
		content, ok := pkg.Get(name)
		if !ok {
			continue
		}
		updated := styleReferencePattern.ReplaceAllStringFunc(string(content), func(reference string) string {
			match := styleReferencePattern.FindStringSubmatch(reference)
			if len(match) == 2 && !defined[match[1]] {
				return ""
			}
			return reference
		})
		if updated != string(content) {
			pkg.Set(name, []byte(updated))
			changed++
		}
	}
	return changed
}

func constrainOversizedDrawings(content string) string {
	maxWidth := int64(documentTextWidthTwips(content)) * 635
	if maxWidth <= 0 {
		return content
	}
	maxHeight := int64(documentTextHeightTwips(content)) * 635
	grpSpPrExtPattern := regexp.MustCompile(`(?s)(<wpg:grpSpPr\b[^>]*>.*?<a:xfrm\b[^>]*>.*?<a:ext\b[^>]*\bcx=")\d+("\s+\bcy=")\d+(")`)
	return replaceTopLevelParagraphs(content, func(paragraph string) string {
		if strings.Contains(paragraph, "<v:group") && !strings.Contains(paragraph, "<wpg:wgp") {
			return paragraph
		}
		match := drawingExtentPattern.FindStringSubmatch(paragraph)
		if len(match) != 3 {
			return paragraph
		}
		width, widthErr := strconv.ParseInt(match[1], 10, 64)
		height, heightErr := strconv.ParseInt(match[2], 10, 64)
		if widthErr != nil || heightErr != nil || width <= 0 || height <= 0 {
			return paragraph
		}
		needScale := width > maxWidth || (maxHeight > 0 && height > maxHeight)
		isWPG := strings.Contains(paragraph, "<wpg:wgp")
		if !needScale && !isWPG {
			return paragraph
		}
		newWidth, newHeight := width, height
		if newWidth > maxWidth {
			newHeight = newHeight * maxWidth / newWidth
			newWidth = maxWidth
		}
		if maxHeight > 0 && newHeight > maxHeight {
			newWidth = newWidth * maxHeight / newHeight
			newHeight = maxHeight
		}
		if newWidth <= 0 || newHeight <= 0 {
			return paragraph
		}
		if !needScale && isWPG {
			// 即使外层 wp:extent 未超限，也同步对齐 grpSpPr/a:ext 防止画布外框与组容器尺寸错位裁切
			return grpSpPrExtPattern.ReplaceAllString(paragraph, fmt.Sprintf("${1}%d${2}%d${3}", newWidth, newHeight))
		}
		oldPair := fmt.Sprintf(`cx="%d" cy="%d"`, width, height)
		newPair := fmt.Sprintf(`cx="%d" cy="%d"`, newWidth, newHeight)
		if isWPG {
			// 组合画布仅联动外层 wp:extent 与 wpg:grpSpPr 下的 xfrm a:ext，严禁篡改 a:chExt 子坐标系导致图形被裁切
			updated := strings.Replace(paragraph, oldPair, newPair, 1)
			updated = grpSpPrExtPattern.ReplaceAllString(updated, fmt.Sprintf("${1}%d${2}%d${3}", newWidth, newHeight))
			return updated
		}
		return strings.ReplaceAll(paragraph, oldPair, newPair)
	})
}

func documentTextHeightTwips(content string) int {
	height := 0
	for _, section := range finalSectPrPattern.FindAllString(content, -1) {
		size := xmlAttributes(pageSizePattern.FindString(section))
		margin := xmlAttributes(pageMarginPattern.FindString(section))
		pageHeight, _ := strconv.Atoi(size["w:h"])
		top, _ := strconv.Atoi(margin["w:top"])
		bottom, _ := strconv.Atoi(margin["w:bottom"])
		textHeight := pageHeight - top - bottom
		if textHeight > 0 && (height == 0 || textHeight < height) {
			height = textHeight
		}
	}
	if height <= 0 {
		height = 13500
	}
	// 预留单页 85% 安全高度，确保流程图与周围空白/段落完整同页展示
	return height * 85 / 100
}

func documentTextWidthTwips(content string) int {
	width := 0
	for _, section := range finalSectPrPattern.FindAllString(content, -1) {
		size := xmlAttributes(pageSizePattern.FindString(section))
		margin := xmlAttributes(pageMarginPattern.FindString(section))
		pageWidth, _ := strconv.Atoi(size["w:w"])
		left, _ := strconv.Atoi(margin["w:left"])
		right, _ := strconv.Atoi(margin["w:right"])
		textWidth := pageWidth - left - right
		if textWidth > 0 && (width == 0 || textWidth < width) {
			width = textWidth
		}
	}
	return width
}

func normalizeLogicalJustification(tag string) string {
	if strings.Contains(tag, `w:val="start"`) {
		return strings.Replace(tag, `w:val="start"`, `w:val="left"`, 1)
	}
	return strings.Replace(tag, `w:val="end"`, `w:val="right"`, 1)
}

func normalizeSymbolCharacter(tag string) string {
	return symbolCharacterAttributePattern.ReplaceAllStringFunc(tag, func(attribute string) string {
		match := symbolCharacterAttributePattern.FindStringSubmatch(attribute)
		return `w:char="` + strings.Repeat("0", 4-len(match[1])) + match[1] + `"`
	})
}

func deduplicateVMLIDs(content string) string {
	seen := make(map[string]int)
	used := make(map[string]bool)
	for _, match := range vmlElementIDPattern.FindAllStringSubmatch(content, -1) {
		used[match[1]] = true
	}
	return vmlElementIDPattern.ReplaceAllStringFunc(content, func(tag string) string {
		match := unqualifiedIDAttributePattern.FindStringSubmatch(tag)
		if len(match) < 2 {
			return tag
		}
		id := match[1]
		seen[id]++
		if seen[id] == 1 {
			return tag
		}
		suffix := seen[id]
		replacement := fmt.Sprintf("%s_%d", id, suffix)
		for used[replacement] {
			suffix++
			replacement = fmt.Sprintf("%s_%d", id, suffix)
		}
		used[replacement] = true
		return unqualifiedIDAttributePattern.ReplaceAllString(tag, `id="`+replacement+`"`)
	})
}

func deduplicateStartTagAttributes(tag string) string {
	closeToken := ">"
	if strings.HasSuffix(tag, "/>") {
		closeToken = "/>"
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(tag, "<"), closeToken)
	nameEnd := strings.IndexAny(inner, " \t\r\n")
	if nameEnd < 0 {
		return tag
	}
	var builder strings.Builder
	builder.WriteString("<")
	builder.WriteString(inner[:nameEnd])
	seen := make(map[string]bool)
	for _, match := range startTagAttributePattern.FindAllStringSubmatch(inner[nameEnd:], -1) {
		if len(match) < 2 || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		builder.WriteString(match[0])
	}
	builder.WriteString(closeToken)
	return builder.String()
}

func isCQRWSTDetectionPart(name string) bool {
	return name == defaultPatchTarget ||
		strings.HasPrefix(name, "word/header") ||
		strings.HasPrefix(name, "word/footer")
}

func containsCQRWSTMarker(content string) bool {
	return strings.Contains(content, "重庆人文科技学院") ||
		strings.Contains(content, "本科毕业论文") ||
		strings.Contains(content, "本科毕业设计")
}

func validateInput(input GenerateInput) error {
	if input.CompiledTemplate == nil {
		return fmt.Errorf("compiled template is nil")
	}
	if strings.TrimSpace(input.CompiledTemplate.SkeletonPath) == "" {
		return fmt.Errorf("compiled template skeleton path is empty")
	}
	if input.Mapping == nil {
		return fmt.Errorf("mapping is nil")
	}
	if strings.TrimSpace(input.OutputPath) == "" {
		return fmt.Errorf("output path is empty")
	}
	for _, target := range input.CompiledTemplate.PatchTargets {
		if strings.TrimSpace(target) == "" {
			return fmt.Errorf("patch target is empty")
		}
	}
	return nil
}

func patchTargets(targets []string) []string {
	if len(targets) == 0 {
		return []string{defaultPatchTarget}
	}
	return targets
}

func buildReplacements(bindings []blockmap.Binding, hasTOC bool, contract templatecompile.MappingContract, profiles []templatecompile.StyleProfile, allowContentRewrite ...bool) replacementSet {
	canRewrite := len(allowContentRewrite) == 0 || allowContentRewrite[0]
	return buildReplacementsWithTemplateTOC(bindings, hasTOC, contract, nil, profiles, canRewrite)
}

func buildReplacementsWithTemplateTOC(bindings []blockmap.Binding, hasTOC bool, contract templatecompile.MappingContract, allowedUnnumberedTOC map[string]bool, profiles []templatecompile.StyleProfile, allowContentRewrite ...bool) replacementSet {
	canRewrite := len(allowContentRewrite) == 0 || allowContentRewrite[0]
	grouped := make(map[string][]blockmap.Binding)
	for _, binding := range bindings {
		grouped[binding.BlockID] = append(grouped[binding.BlockID], binding)
	}

	replacements := replacementSet{
		inline:    make(map[string]string, len(grouped)),
		paragraph: make(map[string]string),
	}
	for blockID, blockBindings := range grouped {
		payloads := bindingPayloads(blockBindings)
		replacement := strings.Join(escapePayloads(payloads), "\n")
		replacements.inline["{{"+blockID+"}}"] = replacement
		if token := strings.TrimSpace(contract.BlockBindings[blockID]); token != "" {
			replacements.inline[token] = replacement
			if blockID == "content_blocks" {
				replacements.paragraph[token] = renderBindingsWithTemplateTOC(blockBindings, hasTOC, canRewrite, allowedUnnumberedTOC, profiles...)
			}
		}
		if blockID == "content_blocks" {
			paragraphs := renderBindingsWithTemplateTOC(blockBindings, hasTOC, canRewrite, allowedUnnumberedTOC, profiles...)
			replacements.paragraph["{{"+blockID+"}}"] = paragraphs
			replacements.fallbackParagraphs = paragraphs
		}
		if blockID == "references" {
			replacements.fallbackReferences = renderReferences(payloads, profiles...)
		}
		if blockID == "acknowledgement" {
			replacements.fallbackThanks = renderAcknowledgements(payloads, profiles...)
		}
	}
	return replacements
}

func bindingPayloads(bindings []blockmap.Binding) []string {
	payloads := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		payloads = append(payloads, binding.Payload)
	}
	return payloads
}

func renderBindings(bindings []blockmap.Binding, hasTOC bool, allowContentRewrite bool, profiles ...templatecompile.StyleProfile) string {
	return renderBindingsWithTemplateTOC(bindings, hasTOC, allowContentRewrite, nil, profiles...)
}

func renderBindingsWithTemplateTOC(bindings []blockmap.Binding, hasTOC bool, allowContentRewrite bool, allowedUnnumberedTOC map[string]bool, profiles ...templatecompile.StyleProfile) string {
	metadata := make(map[string]blockmap.Binding, len(bindings))
	metadataByIndex := make([]blockmap.Binding, len(bindings))
	copy(metadataByIndex, bindings)
	for _, binding := range bindings {
		if binding.PayloadKind != "" || binding.PayloadXML != "" {
			metadata[strings.TrimSpace(binding.Payload)] = binding
		}
	}
	return renderParagraphsWithLosslessAndTOC(bindingPayloads(bindings), metadata, metadataByIndex, hasTOC, allowContentRewrite, allowedUnnumberedTOC, profiles...)
}

func mergeBindingsSourceResources(sourcePath string, dstPkg *ooxmlpkg.DocxPackage, bindings []blockmap.Binding) ([]blockmap.Binding, error) {
	var indices []int
	var xmlBlocks []string
	for i, b := range bindings {
		raw := strings.TrimSpace(b.PayloadXML)
		if raw == "" && strings.HasPrefix(strings.TrimSpace(b.Payload), "<w:") {
			raw = strings.TrimSpace(b.Payload)
		}
		if raw != "" && (BlockContainsLosslessStructures(raw) || strings.Contains(raw, "w14:paraId")) {
			indices = append(indices, i)
			xmlBlocks = append(xmlBlocks, raw)
		}
	}
	if len(xmlBlocks) == 0 {
		return bindings, nil
	}
	merged, err := MergeSourceResourcesIntoPackage(sourcePath, dstPkg, xmlBlocks)
	if err != nil {
		return nil, err
	}
	out := append([]blockmap.Binding(nil), bindings...)
	for k, idx := range indices {
		out[idx].PayloadXML = merged[k]
		if strings.HasPrefix(strings.TrimSpace(out[idx].Payload), "<w:") {
			out[idx].Payload = merged[k]
		}
	}
	return out, nil
}

func escapePayloads(payloads []string) []string {
	escaped := make([]string, 0, len(payloads))
	for _, payload := range payloads {
		escaped = append(escaped, html.EscapeString(payload))
	}
	return escaped
}

func renderParagraphs(payloads []string, profiles ...templatecompile.StyleProfile) string {
	return renderParagraphsWithPolicy(payloads, true, profiles...)
}

func renderParagraphsWithPolicy(payloads []string, allowContentRewrite bool, profiles ...templatecompile.StyleProfile) string {
	return renderParagraphsWithMetadata(payloads, nil, false, allowContentRewrite, profiles...)
}

func renderParagraphsWithMetadata(payloads []string, metadata map[string]blockmap.Binding, forceTOC bool, allowContentRewrite bool, profiles ...templatecompile.StyleProfile) string {
	return renderParagraphsWithLosslessSupport(payloads, metadata, nil, forceTOC, allowContentRewrite, profiles...)
}

func renderParagraphsWithLosslessSupport(payloads []string, metadata map[string]blockmap.Binding, orderedBindings []blockmap.Binding, forceTOC bool, allowContentRewrite bool, profiles ...templatecompile.StyleProfile) string {
	return renderParagraphsWithLosslessAndTOC(payloads, metadata, orderedBindings, forceTOC, allowContentRewrite, nil, profiles...)
}

func renderParagraphsWithLosslessAndTOC(payloads []string, metadata map[string]blockmap.Binding, orderedBindings []blockmap.Binding, forceTOC bool, allowContentRewrite bool, allowedUnnumberedTOC map[string]bool, profiles ...templatecompile.StyleProfile) string {
	// 当绑定包含需要无损迁入的原生 OOXML 块时，跳过会破坏 XML 顺序的合并分支，按逐块通道处理
	hasLosslessNative := false
	for _, b := range orderedBindings {
		if b.PayloadXML != "" && BlockContainsLosslessStructures(b.PayloadXML) {
			hasLosslessNative = true
			break
		}
	}
	if hasLosslessNative && len(orderedBindings) == len(payloads) {
		var out strings.Builder
		for _, b := range orderedBindings {
			rawXML := strings.TrimSpace(b.PayloadXML)
			if rawXML != "" && BlockContainsLosslessStructures(rawXML) {
				out.WriteString(rawXML)
				continue
			}
			txt := strings.TrimSpace(b.Payload)
			if txt == "" {
				if rawXML != "" {
					out.WriteString(rawXML)
				}
				continue
			}
			// 纯文本段落优先保留原段落 w14:paraId 以便后续 role_plan 跟踪并应用模板样式
			paraID := extractParaIDAttr(rawXML)
			var rendered string
			if b.PayloadKind == "heading" && b.Level > 0 {
				if style, found := compiledParagraphStyle(profiles, fmt.Sprintf("heading_%d", b.Level)); found {
					style.HeadingLevel = minHeadingLevel(b.Level, 9)
					rendered = paragraphWithStyle(txt, style)
				}
			}
			if rendered == "" {
				rendered = renderStyledPayloadWithPolicy(txt, allowContentRewrite, profiles...)
			}
			if paraID != "" && !strings.Contains(rendered, "w14:paraId=") {
				rendered = injectParaIDAttr(rendered, paraID)
			}
			out.WriteString(rendered)
		}
		return out.String()
	}

	payloads = coalesceFragmentedTextPayloads(payloads)
	payloads, hadSourceTOC := removeSourceTOCPayloads(payloads)
	hadSourceTOC = hadSourceTOC || forceTOC
	var builder strings.Builder
	generatedTOCWritten := false
	lastTableNumber := ""
	for index := 0; index < len(payloads); index++ {
		payload := payloads[index]
		payload = strings.TrimSpace(payload)
		if payload == "" {
			continue
		}
		normalized := strings.TrimSpace(payload)
		if hadSourceTOC && !generatedTOCWritten && (numberedHeadingPattern.MatchString(normalized) || MatchAllowedUnnumberedTOCHeading(normalized, allowedUnnumberedTOC)) {
			builder.WriteString(pageBreakParagraph())
			builder.WriteString(renderGeneratedTOCWithPolicy(payloads, allowedUnnumberedTOC, profiles...))
			builder.WriteString(pageBreakParagraph())
			generatedTOCWritten = true
		}
		if isTableCaption(normalized) && nextNonEmptyPayloadIsTable(payloads, index+1) {
			if allowContentRewrite {
				normalized = normalizeContinuedTableCaptionNumber(normalized, lastTableNumber)
			}
			if match := normalTableCaptionNumberPattern.FindStringSubmatch(normalized); len(match) == 4 {
				lastTableNumber = match[1] + match[2] + match[3]
			}
			if shouldBreakBeforeLongTableCaption(normalized, payloads, index+1) {
				builder.WriteString(pageBreakParagraph())
			}
			builder.WriteString(renderTableCaption(normalized, true, profiles...))
			if tableIndex := nextNonEmptyPayloadIndex(payloads, index+1); tableIndex >= 0 {
				// 取消按固定行数硬拆长表：改为直接输出完整单表并依赖 Word 原生 <w:tblHeader/> 跨页重复表头
				rawTable := strings.TrimSpace(payloads[tableIndex])
				if isTableXML(rawTable) {
					builder.WriteString(renderCleanTableFromOOXML(rawTable))
					index = tableIndex
				}
			}
			continue
		}
		if binding, ok := metadata[strings.TrimSpace(payload)]; ok && binding.PayloadKind == "heading" && binding.Level > 0 {
			if style, found := compiledParagraphStyle(profiles, fmt.Sprintf("heading_%d", binding.Level)); found {
				style.HeadingLevel = minHeadingLevel(binding.Level, 9)
				builder.WriteString(paragraphWithStyle(strings.TrimSpace(payload), style))
				continue
			}
		}
		builder.WriteString(renderStyledPayloadWithPolicy(payload, allowContentRewrite, profiles...))
	}
	return builder.String()
}

func nextNonEmptyPayloadIndex(payloads []string, start int) int {
	for index := start; index < len(payloads); index++ {
		if strings.TrimSpace(payloads[index]) != "" {
			return index
		}
	}
	return -1
}

func renderLongTableChunks(tableXML, caption string, profiles ...templatecompile.StyleProfile) (string, bool) {
	if !isTableXML(tableXML) {
		return "", false
	}
	rows := tableRowPattern.FindAllStringIndex(tableXML, -1)
	if len(rows) <= longTableRowsPerPage {
		return "", false
	}
	prefix := tableXML[:rows[0][0]]
	suffix := tableXML[rows[len(rows)-1][1]:]
	header := tableXML[rows[0][0]:rows[0][1]]
	continuedCaption := "续" + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(caption), "续"))

	var builder strings.Builder
	for start := 1; start < len(rows); start += longTableRowsPerPage - 1 {
		end := start + longTableRowsPerPage - 1
		if end > len(rows) {
			end = len(rows)
		}
		if start > 1 {
			builder.WriteString(pageBreakParagraph())
			builder.WriteString(renderTableCaption(continuedCaption, true, profiles...))
		}
		var chunk strings.Builder
		chunk.WriteString(prefix)
		chunk.WriteString(header)
		for _, row := range rows[start:end] {
			chunk.WriteString(tableXML[row[0]:row[1]])
		}
		chunk.WriteString(suffix)
		builder.WriteString(renderCleanTableFromOOXML(chunk.String()))
	}
	return builder.String(), true
}

func normalizeContinuedTableCaptionNumber(caption string, lastTableNumber string) string {
	if strings.TrimSpace(lastTableNumber) == "" {
		return caption
	}
	match := continuedTableCaptionNumberPattern.FindStringSubmatch(caption)
	if len(match) != 4 {
		return caption
	}
	return match[1] + lastTableNumber + match[3]
}

func removeSourceTOCPayloads(payloads []string) ([]string, bool) {
	filtered := make([]string, 0, len(payloads))
	skippingTOC := false
	removed := false
	for _, payload := range payloads {
		normalized := strings.TrimSpace(payload)
		if normalized == "" {
			continue
		}
		if isTOCHeading(normalized) {
			skippingTOC = true
			removed = true
			continue
		}
		if skippingTOC {
			if isTOCEntry(normalized) {
				continue
			}
			skippingTOC = false
		}
		filtered = append(filtered, normalized)
	}
	return filtered, removed
}

func renderGeneratedTOC(payloads []string, profiles ...templatecompile.StyleProfile) string {
	return renderGeneratedTOCWithPolicy(payloads, nil, profiles...)
}

func renderGeneratedTOCWithPolicy(payloads []string, allowedUnnumbered map[string]bool, profiles ...templatecompile.StyleProfile) string {
	entries := generatedTOCEntriesForTemplate(payloads, allowedUnnumbered)
	if len(entries) == 0 {
		return ""
	}
	var builder strings.Builder
	tocStyle, ok := compiledParagraphStyle(profiles, "toc_title")
	if !ok {
		tocStyle = paragraphStyle{Size: 32, Line: 360, After: 624, AfterLines: 200, AsciiFont: "Times New Roman", EastAsiaFont: "黑体"}
	}
	builder.WriteString(centeredParagraphWithFonts("\u76ee      \u5f55", tocStyle, tocStyle.AsciiFont, tocStyle.EastAsiaFont))
	builder.WriteString(tocFieldBeginParagraph())
	for _, entry := range entries {
		builder.WriteString(tocEntryParagraph(entry, profiles...))
	}
	builder.WriteString(tocFieldEndParagraph())
	return builder.String()
}

func tocEntryParagraph(entry string, profiles ...templatecompile.StyleProfile) string {
	style, ok := compiledParagraphStyle(profiles, "toc_entry")
	if !ok {
		style = paragraphStyle{Size: 20, Line: 240, AsciiFont: "宋体", EastAsiaFont: "宋体"}
	}
	rPr := runPropertiesWithFonts(style.Size, false, style.EastAsiaFont, style.EastAsiaFont)
	return `<w:p><w:pPr><w:tabs><w:tab w:val="right" w:leader="dot" w:pos="9000"/></w:tabs>` + spacingXML(style) + rPr + `</w:pPr><w:r>` + rPr + `<w:t>` + html.EscapeString(entry) + `</w:t></w:r><w:r>` + rPr + `<w:tab/></w:r><w:r>` + rPr + `<w:t>0</w:t></w:r></w:p>`
}

func tocFieldBeginParagraph() string {
	return `<w:p><w:r><w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \o "1-3" \h \z \u </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>`
}

func tocFieldEndParagraph() string {
	return `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
}

func renderReferences(payloads []string, profiles ...templatecompile.StyleProfile) string {
	style, ok := compiledParagraphStyle(profiles, "references")
	if !ok {
		style = paragraphStyle{Size: 21, FirstLine: 0, Line: 288}
	}
	return renderLinePayloads(payloads, style)
}

func renderAcknowledgements(payloads []string, profiles ...templatecompile.StyleProfile) string {
	style, ok := compiledParagraphStyle(profiles, "acknowledgements", "acknowledgement")
	if !ok {
		style = paragraphStyle{Size: 21, FirstLine: 420, FirstLineChars: 200, Line: 360, AsciiFont: "宋体", EastAsiaFont: "宋体"}
	}
	return renderLinePayloads(payloads, style)
}

func renderLeadLabelParagraph(text string, label string, profileKey string, asciiFont string, eastAsiaFont string, profiles ...templatecompile.StyleProfile) string {
	style, ok := compiledParagraphStyle(profiles, profileKey)
	if !ok {
		style = paragraphStyle{Size: 30, FirstLine: 480, FirstLineChars: 200, Line: 360, After: 624, AfterLines: 200}
	}
	contentSize := 24
	if contentStyle, found := compiledParagraphStyle(profiles, "body"); found && contentStyle.Size > 0 {
		contentSize = contentStyle.Size
	}
	remainder := strings.TrimPrefix(text, label)
	paragraphXML, _ := ooxmlpatch.ApplyParagraphProperties(`<w:p></w:p>`, transplantParagraphSpec(text, style, true))
	insertAt := strings.LastIndex(paragraphXML, "</w:p>")
	if insertAt < 0 {
		insertAt = len(paragraphXML)
	}
	var builder strings.Builder
	builder.WriteString(paragraphXML[:insertAt])
	builder.WriteString(runXMLWithFonts(label, style.Size, true, asciiFont, eastAsiaFont))
	if strings.TrimSpace(remainder) != "" {
		builder.WriteString(runXMLPreservingText(remainder, contentSize, false))
	}
	builder.WriteString(paragraphXML[insertAt:])
	return builder.String()
}

func renderLinePayloads(payloads []string, style paragraphStyle) string {
	var builder strings.Builder
	for _, payload := range payloads {
		for _, line := range strings.Split(payload, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			builder.WriteString(paragraphWithStyle(line, style))
		}
	}
	return builder.String()
}

func generatedTOCEntries(payloads []string) []string {
	return generatedTOCEntriesForTemplate(payloads, nil)
}

func generatedTOCEntriesForTemplate(payloads []string, allowedUnnumbered map[string]bool) []string {
	entries := make([]string, 0, 16)
	seen := make(map[string]bool)
	for _, payload := range payloads {
		normalized := strings.TrimSpace(payload)
		if normalized == "" {
			continue
		}
		if isNumberedHeadingText(normalized) {
			normalized = normalizeNumberedHeadingText(normalized)
		} else if MatchAllowedUnnumberedTOCHeading(normalized, allowedUnnumbered) {
			normalized = NormalizeUnnumberedTOCHeadingDisplay(normalized)
		} else {
			continue
		}
		if normalized == "" || seen[normalized] {
			continue
		}
		seen[normalized] = true
		entries = append(entries, normalized)
	}
	return entries
}

func coalesceFragmentedTextPayloads(payloads []string) []string {
	payloads = splitEmbeddedAbstractPayloads(payloads)
	coalesced := make([]string, 0, len(payloads))
	buffer := ""
	flush := func() {
		if strings.TrimSpace(buffer) != "" {
			coalesced = append(coalesced, strings.TrimSpace(buffer))
			buffer = ""
		}
	}
	for _, payload := range payloads {
		normalized := strings.TrimSpace(payload)
		if normalized == "" {
			continue
		}
		if isStructuralPayload(normalized) {
			flush()
			coalesced = append(coalesced, normalized)
			continue
		}
		if buffer == "" {
			buffer = normalized
			continue
		}
		if shouldMergeTextFragments(buffer, normalized) {
			buffer = joinTextFragments(buffer, normalized)
			continue
		}
		flush()
		buffer = normalized
	}
	flush()
	return coalesced
}

func splitEmbeddedAbstractPayloads(payloads []string) []string {
	split := make([]string, 0, len(payloads))
	for _, payload := range payloads {
		normalized := strings.TrimSpace(payload)
		if normalized == "" {
			continue
		}
		if index := strings.Index(normalized, "Abstract:"); index > 0 {
			before := strings.TrimSpace(normalized[:index])
			after := strings.TrimSpace(normalized[index:])
			if before != "" {
				split = append(split, before)
			}
			if after != "" {
				split = append(split, after)
			}
			continue
		}
		split = append(split, normalized)
	}
	return split
}

func isStructuralPayload(text string) bool {
	normalized := strings.TrimSpace(text)
	return isTableXML(normalized) ||
		isTableCaption(normalized) ||
		isTOCHeading(normalized) ||
		isTOCEntry(normalized) ||
		numberedHeadingPattern.MatchString(normalized) ||
		isAbstractOrKeywordPayload(normalized)
}

func isAbstractOrKeywordPayload(text string) bool {
	normalized := strings.TrimSpace(text)
	return strings.HasPrefix(normalized, "摘要") ||
		strings.HasPrefix(normalized, "关键词") ||
		strings.HasPrefix(normalized, "Abstract") ||
		strings.HasPrefix(normalized, "Key words") ||
		strings.HasPrefix(normalized, "Keywords")
}

func shouldMergeTextFragments(left string, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	if endsWithTerminalPunctuation(left) {
		return false
	}
	if startsWithParagraphBoundary(right) {
		return false
	}
	return true
}

func endsWithTerminalPunctuation(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	last := []rune(text)[len([]rune(text))-1]
	return strings.ContainsRune("銆傦紒锛燂紱.!?;", last)
}

func startsWithParagraphBoundary(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	return numberedHeadingPattern.MatchString(text) ||
		isTableCaption(text) ||
		strings.HasPrefix(text, "）") ||
		strings.HasPrefix(text, "(")
}

func joinTextFragments(left string, right string) string {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" {
		return right
	}
	if right == "" {
		return left
	}
	if isMostlyASCII(left) && isMostlyASCII(right) {
		return left + " " + right
	}
	return left + right
}

func renderStyledPayload(text string, profiles ...templatecompile.StyleProfile) string {
	return renderStyledPayloadWithPolicy(text, true, profiles...)
}

func renderStyledPayloadWithPolicy(text string, allowContentRewrite bool, profiles ...templatecompile.StyleProfile) string {
	normalized := strings.TrimSpace(text)
	if normalized == "" {
		return ""
	}
	if isTableXML(normalized) {
		return renderCleanTableFromOOXML(normalized)
	}
	if isRawParagraphXML(normalized) {
		return normalizeRendererIncompatibleXML(normalized)
	}
	switch {
	case isTOCHeading(normalized):
		return pageBreakParagraph() + centerParagraph(normalized, 32, true)
	case isTOCEntry(normalized):
		return paragraphWithStyle(normalized, paragraphStyle{Size: 24, FirstLine: 0, Line: 360})
	case isTableCaption(normalized):
		return renderTableCaption(normalized, false, profiles...)
	case strings.HasPrefix(normalized, "摘要"):
		return renderLeadLabelParagraph(normalized, leadLabel(normalized, "摘要：", "摘要"), "abstract_title", "Times New Roman", "黑体", profiles...)
	case strings.HasPrefix(normalized, "关键词"):
		return renderLeadLabelParagraph(normalized, leadLabel(normalized, "关键词：", "关键词"), "keywords_title", "Times New Roman", "黑体", profiles...)
	case strings.HasPrefix(normalized, "Abstract"):
		return renderLeadLabelParagraph(normalized, leadLabel(normalized, "Abstract:", "Abstract"), "en_abstract_title", "Times New Roman", "Times New Roman", profiles...)
	case strings.HasPrefix(normalized, "Key words"), strings.HasPrefix(normalized, "Keywords"):
		if allowContentRewrite {
			normalized = normalizeEnglishKeywords(normalized)
		}
		if strings.HasPrefix(normalized, "Keywords") {
			return renderLeadLabelParagraph(normalized, leadLabel(normalized, "Keywords:", "Keywords"), "en_keywords_title", "Times New Roman", "Times New Roman", profiles...)
		}
		return renderLeadLabelParagraph(normalized, leadLabel(normalized, "Key words:", "Key words"), "en_keywords_title", "Times New Roman", "Times New Roman", profiles...)
	case isNumberedHeadingText(normalized):
		normalized = normalizeNumberedHeadingText(normalized)
		level := headingLevel(normalized)
		if style, ok := compiledParagraphStyle(profiles, fmt.Sprintf("heading_%d", level)); ok {
			style.HeadingLevel = minHeadingLevel(level, 9)
			return paragraphWithStyle(normalized, style)
		}
		// 🔒 LOCKED: uses profile/template value; hardcoded values are fallback only.
		if level <= 1 {
			defaults := paragraphStyle{Size: 32, Bold: true, Line: 360, Before: 312, BeforeLines: 100, After: 312, AfterLines: 100, Alignment: "left", HeadingLevel: 1, SnapToGridOff: true, AdjustRightIndZero: true, AsciiFont: "宋体", EastAsiaFont: "宋体"}
			if pr := getTransplantStyle("heading_1"); pr != nil {
				return paragraphWithStyle(normalized, profileStyleToParagraphStyle(pr, defaults))
			}
			return paragraphWithStyle(normalized, defaults)
		}
		if level == 2 {
			defaults := paragraphStyle{Size: 30, Bold: true, Line: 360, HeadingLevel: 2, AsciiFont: "宋体", EastAsiaFont: "宋体"}
			if pr := getTransplantStyle("heading_2"); pr != nil {
				return paragraphWithStyle(normalized, profileStyleToParagraphStyle(pr, defaults))
			}
			return paragraphWithStyle(normalized, defaults)
		}
		defaults := paragraphStyle{Size: 28, Bold: true, Line: 360, HeadingLevel: minHeadingLevel(level, 9), AsciiFont: "宋体", EastAsiaFont: "宋体"}
		if pr := getTransplantStyle("heading_3"); pr != nil {
			return paragraphWithStyle(normalized, profileStyleToParagraphStyle(pr, defaults))
		}
		return paragraphWithStyle(normalized, defaults)
	default:
		if style, ok := compiledParagraphStyle(profiles, "body"); ok {
			return paragraphWithStyle(normalized, style)
		}
		// 🔒 LOCKED: uses profile/template value; hardcoded values are fallback only.
		defaults := paragraphStyle{Size: 24, FirstLine: 480, FirstLineChars: 200, Line: 360, AsciiFont: "宋体", EastAsiaFont: "宋体"}
		if pr := getTransplantStyle("body"); pr != nil {
			return paragraphWithStyle(normalized, profileStyleToParagraphStyle(pr, defaults))
		}
		return paragraphWithStyle(normalized, defaults)
	}
}

func normalizeEnglishKeywords(text string) string {
	label := "Key words:"
	if strings.HasPrefix(strings.TrimSpace(text), "Keywords") {
		label = "Keywords:"
	}
	content := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), strings.TrimSuffix(label, ":")))
	content = strings.TrimSpace(strings.TrimPrefix(content, ":"))
	content = strings.NewReplacer("；", ";", "，", ";", "、", ";", ",", ";").Replace(content)
	parts := strings.Split(content, ";")
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		cleaned = append(cleaned, part)
	}
	return label + " " + strings.Join(cleaned, ",  ")
}

func leadLabel(text string, preferred string, fallback string) string {
	if strings.HasPrefix(text, preferred) {
		return preferred
	}
	return fallback
}

func nextNonEmptyPayloadIsTable(payloads []string, start int) bool {
	for _, payload := range payloads[start:] {
		normalized := strings.TrimSpace(payload)
		if normalized == "" {
			continue
		}
		return isTableXML(normalized)
	}
	return false
}

func shouldBreakBeforeLongTableCaption(caption string, payloads []string, start int) bool {
	if strings.HasPrefix(strings.TrimSpace(caption), "\u7eed\u8868") {
		return false
	}
	for _, payload := range payloads[start:] {
		normalized := strings.TrimSpace(payload)
		if normalized == "" {
			continue
		}
		return isTableXML(normalized) && len(tableRowPattern.FindAllString(normalized, -1)) >= 8
	}
	return false
}

func isTableCaption(text string) bool {
	return tableCaptionPattern.MatchString(strings.TrimSpace(text))
}

func renderTableCaption(text string, keepNext bool, profiles ...templatecompile.StyleProfile) string {
	style, ok := compiledParagraphStyle(profiles, "table_caption")
	if !ok {
		style = paragraphStyle{Size: 21, FirstLine: 0, Line: 300, Alignment: "center"}
	}
	style.KeepNext = keepNext
	return paragraphWithStyle(text, style)
}

func isTableXML(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasPrefix(text, "<w:tbl") && strings.Contains(text, "</w:tbl>")
}

func isRawParagraphXML(text string) bool {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "<w:p") || !strings.Contains(text, "</w:p>") {
		return false
	}
	return strings.Contains(text, "<w:fldChar") ||
		strings.Contains(text, "<w:instrText") ||
		strings.Contains(text, "<w:bookmarkStart") ||
		strings.Contains(text, "<w:bookmarkEnd") ||
		strings.Contains(text, "<w:hyperlink") ||
		strings.Contains(text, "<w:drawing") ||
		strings.Contains(text, "<w:pict")
}

func renderCleanTableFromOOXML(tableXML string) string {
	if strings.Contains(tableXML, "<m:oMath") || strings.Contains(tableXML, "<m:oMathPara") {
		return renderFormulaTable(tableXML)
	}
	rows := structuredTableRowsFromOOXML(tableXML)
	if len(rows) == 0 {
		normalized := normalizeRendererIncompatibleXML(tableXML)
		normalized = ensureTableHasStableLayout(normalized)
		normalized = constrainContentTableWidth(normalized, contentTableMaxWidth)
		normalized = normalizeDenseTableReadability(normalized)
		normalized = applyThreeLineTableBorders(normalized)
		normalized = allowTableRowsToSplitAndRepeatHeader(normalized)
		return normalized
	}
	return renderStructuredTable(rows, tableGridWidths(tableXML))
}

func renderFormulaTable(tableXML string) string {
	tableXML = normalizeRendererIncompatibleXML(tableXML)
	properties := ooxmlpatch.BuildTableProperties(ooxmlpatch.TablePropertiesSpec{
		WidthTwips:  contentTableMaxWidth,
		Alignment:   "center",
		FixedLayout: true,
	})
	if tablePropertyPattern.MatchString(tableXML) {
		tableXML = tablePropertyPattern.ReplaceAllString(tableXML, properties)
	} else {
		tableXML = tableStartPattern.ReplaceAllStringFunc(tableXML, func(start string) string { return start + properties })
	}

	cells := tableCellPattern.FindAllStringIndex(tableXML, -1)
	for index := len(cells) - 1; index >= 0; index-- {
		alignment := "center"
		if index == len(cells)-1 {
			alignment = "right"
		}
		start, end := cells[index][0], cells[index][1]
		cell := replaceTopLevelParagraphs(tableXML[start:end], func(paragraph string) string {
			updated, _ := ooxmlpatch.ApplyParagraphProperties(paragraph, ooxmlpatch.ParagraphPropertiesSpec{Alignment: alignment})
			return updated
		})
		tableXML = tableXML[:start] + cell + tableXML[end:]
	}
	return tableXML
}

type structuredTableCell struct {
	Text     string
	Span     int
	VMerge   string
	Continue bool
}

func structuredTableRowsFromOOXML(tableXML string) [][]structuredTableCell {
	rowXMLs := tableRowPattern.FindAllString(tableXML, -1)
	rows := make([][]structuredTableCell, 0, len(rowXMLs))
	for _, rowXML := range rowXMLs {
		cellXMLs := tableCellPattern.FindAllString(rowXML, -1)
		if len(cellXMLs) == 0 {
			continue
		}
		row := make([]structuredTableCell, 0, len(cellXMLs))
		for _, cellXML := range cellXMLs {
			cell := structuredTableCell{
				Text: strings.TrimSpace(xmlText(cellXML)),
				Span: tableCellGridSpan(cellXML),
			}
			cell.VMerge, cell.Continue = tableCellVMerge(cellXML)
			row = append(row, cell)
		}
		rows = append(rows, row)
	}
	return rows
}

func tableCellGridSpan(cellXML string) int {
	match := regexp.MustCompile(`<w:gridSpan\b[^>]*\bw:val="([0-9]+)"[^>]*/>`).FindStringSubmatch(cellXML)
	if len(match) != 2 {
		return 1
	}
	var span int
	if _, err := fmt.Sscanf(match[1], "%d", &span); err != nil || span < 1 {
		return 1
	}
	return span
}

func tableCellVMerge(cellXML string) (string, bool) {
	match := regexp.MustCompile(`<w:vMerge\b([^>]*)/>`).FindStringSubmatch(cellXML)
	if len(match) != 2 {
		return "", false
	}
	valueMatch := regexp.MustCompile(`w:val="([^"]+)"`).FindStringSubmatch(match[1])
	if len(valueMatch) == 2 {
		return valueMatch[1], true
	}
	return "", true
}

func renderStructuredTable(rows [][]structuredTableCell, sourceWidths []int) string {
	columns := structuredColumnCount(rows)
	if columns == 0 {
		return ""
	}
	var widths []int
	if len(sourceWidths) >= columns {
		widths = append([]int(nil), sourceWidths[:columns]...)
		if sumInts(widths) <= 0 {
			widths = evenWidths(columns, contentTableMaxWidth)
		}
	} else {
		widths = evenWidths(columns, minInt(contentTableMaxWidth, sumInts(sourceWidths)))
	}
	targetWidth := sumInts(widths)
	if targetWidth <= 0 || targetWidth > contentTableMaxWidth {
		targetWidth = contentTableMaxWidth
		widths = scaledWidths(widths, targetWidth)
	}
	dense := columns >= 6
	if dense {
		widths = enforceMinimumColumnWidths(widths, targetWidth, 900)
	}
	fontSize := 18
	margin := `<w:tblCellMar><w:top w:w="60" w:type="dxa"/><w:start w:w="80" w:type="dxa"/><w:bottom w:w="60" w:type="dxa"/><w:end w:w="80" w:type="dxa"/></w:tblCellMar>`
	if dense {
		fontSize = 16
		margin = `<w:tblCellMar><w:top w:w="20" w:type="dxa"/><w:start w:w="20" w:type="dxa"/><w:bottom w:w="20" w:type="dxa"/><w:end w:w="20" w:type="dxa"/></w:tblCellMar>`
	}

	var builder strings.Builder
	builder.WriteString(`<w:tbl>`)
	builder.WriteString(ooxmlpatch.BuildTableProperties(ooxmlpatch.TablePropertiesSpec{
		WidthTwips:            targetWidth,
		Alignment:             "center",
		FixedLayout:           true,
		ThreeLine:             true,
		CellMarginTopTwips:    tableMarginTwips(margin, "top"),
		CellMarginStartTwips:  tableMarginTwips(margin, "start"),
		CellMarginBottomTwips: tableMarginTwips(margin, "bottom"),
		CellMarginEndTwips:    tableMarginTwips(margin, "end"),
	}))
	builder.WriteString(`<w:tblGrid>`)
	for _, width := range widths {
		builder.WriteString(fmt.Sprintf(`<w:gridCol w:w="%d"/>`, width))
	}
	builder.WriteString(`</w:tblGrid>`)
	for rowIndex, row := range rows {
		builder.WriteString(`<w:tr>`)
		if rowIndex == 0 {
			builder.WriteString(`<w:trPr><w:tblHeader/></w:trPr>`)
		}
		column := 0
		for _, cell := range row {
			span := cell.Span
			if span < 1 {
				span = 1
			}
			cellWidth := sumSpanWidths(widths, column, span)
			width := cellWidth
			if dense {
				width = 0
			}
			builder.WriteString(`<w:tc>`)
			builder.WriteString(ooxmlpatch.BuildTableCellProperties(ooxmlpatch.TableCellPropertiesSpec{
				WidthTwips:     width,
				GridSpan:       span,
				VMerge:         cell.VMerge,
				VMergeContinue: cell.Continue,
				VerticalAlign:  "center",
			}))
			builder.WriteString(cleanTableCellParagraphWithSize(cell.Text, rowIndex == 0, fontSize))
			builder.WriteString(`</w:tc>`)
			column += span
		}
		builder.WriteString(`</w:tr>`)
	}
	builder.WriteString(`</w:tbl>`)
	return applyThreeLineTableBorders(builder.String())
}

func structuredColumnCount(rows [][]structuredTableCell) int {
	columns := 0
	for _, row := range rows {
		count := 0
		for _, cell := range row {
			if cell.Span < 1 {
				count++
			} else {
				count += cell.Span
			}
		}
		if count > columns {
			columns = count
		}
	}
	return columns
}

func tableMarginTwips(marginXML string, side string) int {
	if strings.Contains(marginXML, `<w:`+side+` w:w="20"`) {
		return 20
	}
	if strings.Contains(marginXML, `<w:`+side+` w:w="80"`) {
		return 80
	}
	return 60
}

func evenWidths(columns int, total int) []int {
	if columns <= 0 {
		return nil
	}
	if total <= 0 {
		total = contentTableMaxWidth
	}
	widths := make([]int, columns)
	base := total / columns
	for index := range widths {
		widths[index] = base
	}
	widths[len(widths)-1] += total - base*columns
	return widths
}

func sumSpanWidths(widths []int, start int, span int) int {
	total := 0
	for index := start; index < start+span && index < len(widths); index++ {
		total += widths[index]
	}
	if total <= 0 && len(widths) > 0 {
		return widths[0]
	}
	return total
}

func minInt(a int, b int) int {
	if a < b && a > 0 {
		return a
	}
	return b
}

func ensureTableHasStableLayout(tableXML string) string {
	if !strings.Contains(tableXML, "<w:tblPr") {
		return tableStartPattern.ReplaceAllStringFunc(tableXML, func(tableStart string) string {
			return tableStart + `<w:tblPr><w:tblLayout w:type="fixed"/><w:jc w:val="center"/></w:tblPr>`
		})
	}
	tableProperties := tablePropertyPattern.FindString(tableXML)
	tableProperties = tableJustificationPattern.ReplaceAllString(tableProperties, `<w:jc w:val="center"/>`)
	tableXML = tablePropertyPattern.ReplaceAllString(tableXML, tableProperties)
	tableXML = tablePropertyStartPattern.ReplaceAllStringFunc(tableXML, func(tblPrStart string) string {
		insert := ""
		if !strings.Contains(tableProperties, "<w:tblLayout") {
			insert += `<w:tblLayout w:type="fixed"/>`
		}
		if !strings.Contains(tableProperties, "<w:jc ") {
			insert += `<w:jc w:val="center"/>`
		}
		return tblPrStart + insert
	})
	return tableXML
}

func constrainContentTableWidth(tableXML string, maxWidth int) string {
	if maxWidth <= 0 {
		return tableXML
	}
	gridWidths := tableGridWidths(tableXML)
	total := 0
	for _, width := range gridWidths {
		total += width
	}
	target := total
	if target <= 0 || target > maxWidth {
		target = maxWidth
	}
	if len(gridWidths) > 0 && total > maxWidth {
		scaled := scaledWidths(gridWidths, maxWidth)
		if len(scaled) >= 6 {
			scaled = enforceMinimumColumnWidths(scaled, maxWidth, 900)
		}
		index := 0
		tableXML = tableGridColWidthPattern.ReplaceAllStringFunc(tableXML, func(_ string) string {
			if index >= len(scaled) {
				return fmt.Sprintf(`<w:gridCol w:w="%d"/>`, maxWidth/len(scaled))
			}
			width := scaled[index]
			index++
			return fmt.Sprintf(`<w:gridCol w:w="%d"/>`, width)
		})
		tableXML = tableCellWidthPattern.ReplaceAllStringFunc(tableXML, func(match string) string {
			matches := tableCellWidthPattern.FindStringSubmatch(match)
			if len(matches) != 2 {
				return match
			}
			var width int
			if _, err := fmt.Sscanf(matches[1], "%d", &width); err != nil {
				return match
			}
			scaledWidth := int(float64(width)*float64(maxWidth)/float64(total) + 0.5)
			if scaledWidth < 1 {
				scaledWidth = 1
			}
			return fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, scaledWidth)
		})
	}
	widthXML := fmt.Sprintf(`<w:tblW w:w="%d" w:type="dxa"/>`, target)
	if tableWidthPattern.MatchString(tableXML) {
		return tableWidthPattern.ReplaceAllString(tableXML, widthXML)
	}
	return tablePropertyStartPattern.ReplaceAllStringFunc(tableXML, func(tblPrStart string) string {
		return tblPrStart + widthXML
	})
}

func tableGridWidths(tableXML string) []int {
	matches := tableGridColWidthPattern.FindAllStringSubmatch(tableXML, -1)
	widths := make([]int, 0, len(matches))
	for _, match := range matches {
		if len(match) != 2 {
			continue
		}
		var width int
		if _, err := fmt.Sscanf(match[1], "%d", &width); err == nil && width > 0 {
			widths = append(widths, width)
		}
	}
	return widths
}

func scaledWidths(widths []int, targetTotal int) []int {
	scaled := make([]int, len(widths))
	total := 0
	for _, width := range widths {
		total += width
	}
	if total <= 0 || len(widths) == 0 {
		return scaled
	}
	running := 0
	for index, width := range widths {
		if index == len(widths)-1 {
			scaled[index] = targetTotal - running
			break
		}
		scaledWidth := int(float64(width)*float64(targetTotal)/float64(total) + 0.5)
		if scaledWidth < 1 {
			scaledWidth = 1
		}
		scaled[index] = scaledWidth
		running += scaledWidth
	}
	return scaled
}

func enforceMinimumColumnWidths(widths []int, targetTotal int, minimum int) []int {
	if len(widths) == 0 || minimum <= 0 || minimum*len(widths) > targetTotal {
		return widths
	}
	adjusted := append([]int(nil), widths...)
	for index, width := range adjusted {
		if width < minimum {
			adjusted[index] = minimum
		}
	}
	for over := sumInts(adjusted) - targetTotal; over > 0; over = sumInts(adjusted) - targetTotal {
		largest := -1
		for index, width := range adjusted {
			if width <= minimum {
				continue
			}
			if largest == -1 || width > adjusted[largest] {
				largest = index
			}
		}
		if largest == -1 {
			break
		}
		reduction := adjusted[largest] - minimum
		if reduction > over {
			reduction = over
		}
		adjusted[largest] -= reduction
	}
	return adjusted
}

func sumInts(values []int) int {
	total := 0
	for _, value := range values {
		total += value
	}
	return total
}

func normalizeDenseTableReadability(tableXML string) string {
	if len(tableGridWidths(tableXML)) < 6 {
		return tableXML
	}
	tableXML = tableCellWidthPattern.ReplaceAllString(tableXML, "")
	tableXML = tableAnyFontSizePattern.ReplaceAllStringFunc(tableXML, func(sizeXML string) string {
		if strings.HasPrefix(sizeXML, "<w:szCs") {
			return `<w:szCs w:val="16"/>`
		}
		return `<w:sz w:val="16"/>`
	})
	margins := `<w:tblCellMar><w:top w:w="20" w:type="dxa"/><w:start w:w="20" w:type="dxa"/><w:bottom w:w="20" w:type="dxa"/><w:end w:w="20" w:type="dxa"/></w:tblCellMar>`
	if tableCellMarginPattern.MatchString(tableXML) {
		return tableCellMarginPattern.ReplaceAllString(tableXML, margins)
	}
	return tablePropertyStartPattern.ReplaceAllStringFunc(tableXML, func(tblPrStart string) string {
		return tblPrStart + margins
	})
}

func applyThreeLineTableBorders(tableXML string) string {
	topSize, headerSize, bottomSize := 12, 8, 12
	if transplantProfile != nil {
		if transplantProfile.RulePack.TableTopBorderEighthPt > 0 {
			topSize = transplantProfile.RulePack.TableTopBorderEighthPt
		}
		if transplantProfile.RulePack.TableHeaderBorderEighthPt > 0 {
			headerSize = transplantProfile.RulePack.TableHeaderBorderEighthPt
		}
		if transplantProfile.RulePack.TableBottomBorderEighthPt > 0 {
			bottomSize = transplantProfile.RulePack.TableBottomBorderEighthPt
		}
	}
	tableXML = tableCellBordersPattern.ReplaceAllString(tableXML, "")
	updated, _ := ooxmlpatch.ApplyThreeLineTableBorders(tableXML, ooxmlpatch.TableBordersSpec{
		TopSize:    topSize,
		HeaderSize: headerSize,
		BottomSize: bottomSize,
	})
	return updated
}

func allowTableRowsToSplitAndRepeatHeader(tableXML string) string {
	tableXML = tableRowCantSplitPattern.ReplaceAllString(tableXML, "")
	// A single row can be a whole code listing or layout container. Making it
	// a repeating header prevents its content from flowing across page breaks.
	if len(tableRowPattern.FindAllStringIndex(tableXML, 2)) < 2 {
		return tableXML
	}
	firstRow := tableRowPattern.FindString(tableXML)
	if firstRow == "" || strings.Contains(firstRow, "<w:tblHeader") {
		return tableXML
	}
	updated := firstRow
	if tableRowPropertyStartPattern.MatchString(firstRow) {
		updated = tableRowPropertyStartPattern.ReplaceAllStringFunc(firstRow, func(trPrStart string) string {
			return trPrStart + `<w:tblHeader/>`
		})
	} else {
		updated = tableRowStartPattern.ReplaceAllStringFunc(firstRow, func(rowStart string) string {
			return rowStart + `<w:trPr><w:tblHeader/></w:trPr>`
		})
	}
	return strings.Replace(tableXML, firstRow, updated, 1)
}

func renderCleanTable(rows [][]string) string {
	columns := maxColumns(rows)
	if columns == 0 {
		return ""
	}
	widths := cleanTableWidths(columns)
	var builder strings.Builder
	builder.WriteString(`<w:tbl>`)
	builder.WriteString(strings.Replace(
		ooxmlpatch.BuildTableProperties(ooxmlpatch.TablePropertiesSpec{
			WidthTwips:            8640,
			Alignment:             "center",
			FixedLayout:           true,
			ThreeLine:             true,
			CellMarginTopTwips:    60,
			CellMarginStartTwips:  80,
			CellMarginBottomTwips: 60,
			CellMarginEndTwips:    80,
		}),
		`<w:tblPr>`,
		`<w:tblPr><w:tblStyle w:val="TableGrid"/>`,
		1,
	))
	builder.WriteString(`<w:tblGrid>`)
	for _, width := range widths {
		builder.WriteString(fmt.Sprintf(`<w:gridCol w:w="%d"/>`, width))
	}
	builder.WriteString(`</w:tblGrid>`)
	for rowIndex, row := range rows {
		builder.WriteString(`<w:tr>`)
		for col := 0; col < columns; col++ {
			text := ""
			if col < len(row) {
				text = row[col]
			}
			builder.WriteString(`<w:tc>`)
			builder.WriteString(ooxmlpatch.BuildTableCellProperties(ooxmlpatch.TableCellPropertiesSpec{
				WidthTwips:        widths[col],
				VerticalAlign:     "center",
				IncludeAllBorders: true,
			}))
			builder.WriteString(cleanTableCellParagraph(text, rowIndex == 0))
			builder.WriteString(`</w:tc>`)
		}
		builder.WriteString(`</w:tr>`)
	}
	builder.WriteString(`</w:tbl>`)
	return applyThreeLineTableBorders(builder.String())
}

func maxColumns(rows [][]string) int {
	columns := 0
	for _, row := range rows {
		if len(row) > columns {
			columns = len(row)
		}
	}
	return columns
}

func cleanTableWidths(columns int) []int {
	widths := make([]int, columns)
	if columns == 4 {
		return []int{3000, 2100, 1500, 2040}
	}
	width := 8640 / columns
	for i := range widths {
		widths[i] = width
	}
	return widths
}

func cleanTableCellParagraph(text string, header bool) string {
	return cleanTableCellParagraphWithSize(text, header, 18)
}

func cleanTableCellParagraphWithSize(text string, header bool, size int) string {
	var builder strings.Builder
	builder.WriteString(`<w:p><w:pPr><w:spacing w:before="0" w:after="0" w:line="240" w:lineRule="auto"/><w:jc w:val="center"/><w:rPr>`)
	builder.WriteString(runPropertiesWithFonts(size, header, "Times New Roman", "SimSun"))
	builder.WriteString(`</w:rPr></w:pPr>`)
	builder.WriteString(runXMLWithFonts(text, size, header, "Times New Roman", "SimSun"))
	builder.WriteString(`</w:p>`)
	return builder.String()
}

func isTOCHeading(text string) bool {
	return strings.Join(strings.Fields(strings.TrimSpace(text)), "") == "目录"
}

func isTOCEntry(text string) bool {
	return tocEntryPattern.MatchString(strings.TrimSpace(text))
}

func pageBreakParagraph() string {
	return `<w:p><w:r><w:br w:type="page"/></w:r></w:p>`
}

type paragraphStyle struct {
	Size               int
	ComplexSize        int
	Bold               bool
	BoldSet            bool
	Italic             bool
	ItalicSet          bool
	BoldPrefix         string
	FirstLine          int
	FirstLineChars     int
	Line               int
	LineRule           string
	Before             int
	After              int
	BeforeLines        int
	AfterLines         int
	Alignment          string
	HeadingLevel       int
	OutlineLevel       int
	OutlineLevelSet    bool
	KeepNext           bool
	SnapToGridOff      bool
	AdjustRightIndZero bool
	SuperscriptCites   bool
	AsciiFont          string
	HAnsiFont          string
	EastAsiaFont       string
	ComplexFont        string
	FontHint           string
}

func compiledParagraphStyle(profiles []templatecompile.StyleProfile, names ...string) (paragraphStyle, bool) {
	for _, name := range names {
		for _, profile := range profiles {
			if profile.Name != name {
				continue
			}
			properties := profile.Properties
			if !hasCompiledStyleProperties(properties) {
				continue
			}
			return paragraphStyle{
				Size:            properties.FontSizeHalfPoints,
				ComplexSize:     properties.ComplexSizeHalfPoints,
				Bold:            properties.Bold,
				BoldSet:         properties.BoldSet,
				Italic:          properties.Italic,
				ItalicSet:       properties.ItalicSet,
				FirstLine:       properties.FirstLineTwips,
				FirstLineChars:  properties.FirstLineChars,
				Line:            properties.LineTwips,
				LineRule:        properties.LineRule,
				Before:          properties.BeforeTwips,
				After:           properties.AfterTwips,
				Alignment:       properties.Alignment,
				AsciiFont:       properties.ASCIIFont,
				HAnsiFont:       properties.HAnsiFont,
				EastAsiaFont:    properties.EastAsiaFont,
				ComplexFont:     properties.ComplexFont,
				FontHint:        properties.FontHint,
				OutlineLevel:    properties.OutlineLevel,
				OutlineLevelSet: properties.OutlineLevelSet,
			}, true
		}
	}
	return paragraphStyle{}, false
}

func hasCompiledStyleProperties(properties templatecompile.StyleProperties) bool {
	return properties.EastAsiaFont != "" || properties.ASCIIFont != "" || properties.HAnsiFont != "" || properties.ComplexFont != "" || properties.FontHint != "" || properties.FontSizeHalfPoints > 0 ||
		properties.ComplexSizeHalfPoints > 0 || properties.BoldSet || properties.ItalicSet || properties.Alignment != "" ||
		properties.LineTwips > 0 || properties.BeforeTwips > 0 || properties.AfterTwips > 0 || properties.FirstLineChars > 0 ||
		properties.FirstLineTwips > 0 || properties.OutlineLevelSet
}

func paragraphWithStyle(text string, style paragraphStyle) string {
	if style.Size == 0 {
		style.Size = 24
	}
	if style.Line == 0 {
		style.Line = 360
	}
	paragraphXML, _ := ooxmlpatch.ApplyParagraphProperties(`<w:p></w:p>`, transplantParagraphSpec(text, style, true))
	insertAt := strings.LastIndex(paragraphXML, "</w:p>")
	if insertAt < 0 {
		insertAt = len(paragraphXML)
	}
	if style.BoldPrefix != "" && strings.HasPrefix(text, style.BoldPrefix) {
		runs := runXMLForParagraphStyle(style.BoldPrefix, style, true) +
			runXMLForParagraphStyle(strings.TrimPrefix(text, style.BoldPrefix), style, style.Bold)
		return paragraphXML[:insertAt] + runs + paragraphXML[insertAt:]
	}
	run := runXMLForParagraphStyle(text, style, style.Bold)
	return paragraphXML[:insertAt] + run + paragraphXML[insertAt:]
}

func transplantParagraphSpec(text string, style paragraphStyle, includeRunProperties bool) ooxmlpatch.ParagraphPropertiesSpec {
	asciiFont, eastAsiaFont := fontsForParagraphText(text, style)
	hAnsiFont := firstNonEmpty(style.HAnsiFont, asciiFont)
	complexFont := firstNonEmpty(style.ComplexFont, hAnsiFont)
	return ooxmlpatch.ParagraphPropertiesSpec{
		StyleID:            headingStyleID(style.HeadingLevel),
		OutlineLevel:       effectiveOutlineLevel(style),
		OutlineLevelSet:    style.OutlineLevelSet || style.HeadingLevel > 0,
		Alignment:          style.Alignment,
		LineTwips:          style.Line,
		LineRule:           firstNonEmpty(style.LineRule, "auto"),
		BeforeTwips:        style.Before,
		AfterTwips:         style.After,
		BeforeLines:        style.BeforeLines,
		AfterLines:         style.AfterLines,
		BeforeLinesSet:     style.BeforeLines > 0,
		AfterLinesSet:      style.AfterLines > 0,
		FirstLineChars:     style.FirstLineChars,
		FirstLineTwips:     style.FirstLine,
		FirstLineCharsSet:  style.FirstLineChars > 0,
		KeepNext:           style.KeepNext,
		SnapToGridOff:      style.SnapToGridOff,
		AdjustRightIndZero: style.AdjustRightIndZero,
		RunPropertiesInPPr: includeRunProperties,
		EastAsiaFont:       eastAsiaFont,
		FontHint:           style.FontHint,
		AsciiFont:          asciiFont,
		HAnsiFont:          hAnsiFont,
		ComplexFont:        complexFont,
		FontSizeHalfPoints: style.Size,
		ComplexSizeHalfPts: firstPositive(style.ComplexSize, style.Size),
		Bold:               style.Bold,
		BoldSet:            style.BoldSet,
		Italic:             style.Italic,
		ItalicSet:          style.ItalicSet,
	}
}

func effectiveOutlineLevel(style paragraphStyle) int {
	if style.OutlineLevelSet {
		return style.OutlineLevel
	}
	return style.HeadingLevel - 1
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func headingStyleID(level int) string {
	if level <= 0 {
		return ""
	}
	if level > 9 {
		level = 9
	}
	return fmt.Sprintf("Heading%d", level)
}

func minHeadingLevel(level int, max int) int {
	if level > max {
		return max
	}
	return level
}

func runPropertiesForParagraphStyle(text string, style paragraphStyle) string {
	if style.AsciiFont != "" || style.EastAsiaFont != "" {
		asciiFont := style.AsciiFont
		if asciiFont == "" {
			asciiFont = "Times New Roman"
		}
		eastAsiaFont := style.EastAsiaFont
		if eastAsiaFont == "" {
			eastAsiaFont = "宋体"
		}
		return runPropertiesWithFonts(style.Size, style.Bold, asciiFont, eastAsiaFont)
	}
	return runPropertiesForText(text, style.Size, style.Bold)
}

func runXMLForParagraphStyle(text string, style paragraphStyle, bold bool) string {
	asciiFont, eastAsiaFont := fontsForParagraphText(text, style)
	hAnsiFont := firstNonEmpty(style.HAnsiFont, asciiFont)
	complexFont := firstNonEmpty(style.ComplexFont, hAnsiFont)
	if (style.SuperscriptCites || (style.Size == 24 && style.FirstLineChars == 200)) && !bold && style.HeadingLevel == 0 && bracketCitationPattern.MatchString(text) {
		return runXMLWithSuperscriptCitations(text, style.Size, asciiFont, eastAsiaFont)
	}
	run := runXMLWithFonts(text, style.Size, bold, asciiFont, eastAsiaFont)
	updated, _ := ooxmlpatch.ApplyRunProperties(run, ooxmlpatch.RunPropertiesSpec{
		EastAsiaFont: eastAsiaFont, AsciiFont: asciiFont, HAnsiFont: hAnsiFont, ComplexFont: complexFont,
		FontHint:           style.FontHint,
		FontSizeHalfPoints: style.Size, ComplexSizeHalfPts: firstPositive(style.ComplexSize, style.Size),
		Bold: bold, BoldSet: style.BoldSet, Italic: style.Italic, ItalicSet: style.ItalicSet,
	})
	return updated
}

func runXMLWithSuperscriptCitations(text string, size int, asciiFont string, eastAsiaFont string) string {
	var builder strings.Builder
	last := 0
	for _, match := range bracketCitationPattern.FindAllStringIndex(text, -1) {
		if match[0] > last {
			builder.WriteString(runXMLWithFonts(text[last:match[0]], size, false, asciiFont, eastAsiaFont))
		}
		builder.WriteString(runXMLWithFontsAndVertAlign(text[match[0]:match[1]], size, asciiFont, eastAsiaFont, "superscript"))
		last = match[1]
	}
	if last < len(text) {
		builder.WriteString(runXMLWithFonts(text[last:], size, false, asciiFont, eastAsiaFont))
	}
	return builder.String()
}

func runXMLWithFontsAndVertAlign(text string, size int, asciiFont string, eastAsiaFont string, vertAlign string) string {
	run := runXMLWithFonts(text, size, false, asciiFont, eastAsiaFont)
	updated, _ := ooxmlpatch.ApplyRunProperties(run, ooxmlpatch.RunPropertiesSpec{VerticalAlign: vertAlign})
	return updated
}

func fontsForParagraphText(text string, style paragraphStyle) (string, string) {
	if style.AsciiFont != "" || style.EastAsiaFont != "" {
		asciiFont := style.AsciiFont
		if asciiFont == "" {
			asciiFont = "Times New Roman"
		}
		eastAsiaFont := style.EastAsiaFont
		if eastAsiaFont == "" {
			eastAsiaFont = "宋体"
		}
		return asciiFont, eastAsiaFont
	}
	if isMostlyASCII(text) {
		return "Times New Roman", "宋体"
	}
	return "宋体", "宋体"
}

func spacingXML(style paragraphStyle) string {
	var builder strings.Builder
	builder.WriteString(`<w:spacing`)
	if style.BeforeLines > 0 {
		builder.WriteString(fmt.Sprintf(` w:beforeLines="%d"`, style.BeforeLines))
	}
	if style.Before > 0 {
		builder.WriteString(fmt.Sprintf(` w:before="%d"`, style.Before))
	}
	if style.AfterLines > 0 {
		builder.WriteString(fmt.Sprintf(` w:afterLines="%d"`, style.AfterLines))
	}
	if style.After > 0 {
		builder.WriteString(fmt.Sprintf(` w:after="%d"`, style.After))
	}
	lineRule := style.LineRule
	if lineRule == "" {
		lineRule = "auto"
	}
	builder.WriteString(fmt.Sprintf(` w:line="%d" w:lineRule="%s"/>`, style.Line, lineRule))
	return builder.String()
}

func runXML(text string, size int, bold bool) string {
	return runXMLWithFonts(text, size, bold, "", "")
}

func runXMLPreservingText(text string, size int, bold bool) string {
	var builder strings.Builder
	preserveSpace := text != strings.TrimSpace(text)
	builder.WriteString(`<w:r><w:rPr>`)
	builder.WriteString(runPropertiesForText(text, size, bold))
	if preserveSpace {
		builder.WriteString(`</w:rPr><w:t xml:space="preserve">`)
	} else {
		builder.WriteString(`</w:rPr><w:t>`)
	}
	builder.WriteString(html.EscapeString(text))
	builder.WriteString(`</w:t></w:r>`)
	return builder.String()
}

func runXMLWithFonts(text string, size int, bold bool, asciiFont string, eastAsiaFont string) string {
	var builder strings.Builder
	builder.WriteString(`<w:r><w:rPr>`)
	if asciiFont != "" || eastAsiaFont != "" {
		if asciiFont == "" {
			asciiFont = "Times New Roman"
		}
		if eastAsiaFont == "" {
			eastAsiaFont = "SimSun"
		}
		builder.WriteString(runPropertiesWithFonts(size, bold, asciiFont, eastAsiaFont))
	} else {
		builder.WriteString(runPropertiesForText(text, size, bold))
	}
	builder.WriteString(`</w:rPr><w:t>`)
	builder.WriteString(html.EscapeString(strings.TrimSpace(text)))
	builder.WriteString(`</w:t></w:r>`)
	return builder.String()
}

func runProperties(size int, bold bool) string {
	return runPropertiesWithFonts(size, bold, "宋体", "宋体")
}

func runPropertiesForText(text string, size int, bold bool) string {
	if isMostlyASCII(text) {
		return runPropertiesWithFonts(size, bold, "Times New Roman", "宋体")
	}
	return runPropertiesWithFonts(size, bold, "宋体", "宋体")
}

func runPropertiesWithFonts(size int, bold bool, asciiFont string, eastAsiaFont string) string {
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf(`<w:rFonts w:ascii="%s" w:eastAsia="%s" w:hAnsi="%s"/>`, asciiFont, eastAsiaFont, asciiFont))
	if bold {
		builder.WriteString(`<w:b/><w:bCs/>`)
	}
	builder.WriteString(fmt.Sprintf(`<w:sz w:val="%d"/><w:szCs w:val="%d"/>`, size, size))
	return builder.String()
}

func isMostlyASCII(text string) bool {
	letters := 0
	ascii := 0
	for _, r := range text {
		if r == ' ' || r == '\t' || r == '\n' {
			continue
		}
		letters++
		if r < 128 {
			ascii++
		}
	}
	return letters > 0 && ascii*2 >= letters
}

func headingLevel(text string) int {
	match := numberedHeadingTextPattern.FindStringSubmatch(strings.TrimSpace(text))
	if len(match) != 4 {
		return 0
	}
	return strings.Count(match[1], ".") + 1
}

func isNumberedHeadingText(text string) bool {
	match := numberedHeadingTextPattern.FindStringSubmatch(strings.TrimSpace(text))
	if len(match) != 4 {
		return false
	}
	number := match[1]
	title := match[3]
	if !strings.Contains(number, ".") && len(number) > 1 {
		return false
	}
	first, _ := utf8.DecodeRuneInString(title)
	return first != utf8.RuneError && !unicode.IsDigit(first)
}

func normalizeNumberedHeadingText(text string) string {
	text = strings.TrimSpace(text)
	match := numberedHeadingTextPattern.FindStringSubmatch(text)
	if len(match) != 4 || match[2] != "" || !isNumberedHeadingText(text) {
		return text
	}
	return match[1] + " " + match[3]
}

func applyReplacements(content string, replacements replacementSet) (string, bool) {
	original := content
	for token, paragraphXML := range replacements.paragraph {
		content = replaceParagraphContainingToken(content, token, paragraphXML)
	}
	content = applyInlineReplacements(content, replacements.inline)
	return content, content != original
}

func replaceParagraphContainingToken(content string, token string, replacement string) string {
	if !strings.Contains(content, token) {
		return content
	}
	return replaceTopLevelParagraphs(content, func(paragraph string) string {
		if strings.Contains(paragraph, token) {
			return replacement
		}
		return paragraph
	})
}

func injectParagraphsBeforeFinalSection(content string, paragraphs string) string {
	paragraphs = strings.TrimSpace(paragraphs)
	if paragraphs == "" {
		return content
	}
	matches := finalSectPrPattern.FindAllStringIndex(content, -1)
	if len(matches) > 0 {
		last := matches[len(matches)-1]
		return content[:last[0]] + paragraphs + content[last[0]:]
	}
	endBody := strings.LastIndex(content, "</w:body>")
	if endBody >= 0 {
		return content[:endBody] + paragraphs + content[endBody:]
	}
	return content + paragraphs
}

func injectParagraphsAfterHeading(content string, paragraphs string, headings []string) string {
	paragraphs = strings.TrimSpace(paragraphs)
	if paragraphs == "" {
		return content
	}
	spans, err := topLevelElementSpans(content, "p")
	if err == nil {
		for _, span := range spans {
			paragraph := content[span.start:span.end]
			text := strings.TrimSpace(xmlText(paragraph))
			for _, heading := range headings {
				if strings.EqualFold(text, heading) || strings.Contains(text, heading) {
					return content[:span.end] + paragraphs + content[span.end:]
				}
			}
		}
	}
	return injectParagraphsBeforeFinalSection(content, paragraphs)
}

func fillCoverTableFields(content string, fields map[string]string) string {
	if len(fields) == 0 {
		return content
	}
	fields = coverFieldsWithDefaults(fields)
	lastLabel := ""
	return tableRowPattern.ReplaceAllStringFunc(content, func(row string) string {
		cells := tableCellPattern.FindAllString(row, -1)
		if len(cells) < 2 {
			return row
		}
		label := strings.TrimSpace(xmlText(cells[0]))
		value := strings.TrimSpace(fields[label])
		if label == "" && lastLabel == "题目" {
			value = strings.TrimSpace(fields["题目续行"])
		}
		if value == "" || (label == "" && lastLabel != "题目") {
			if label != "" {
				lastLabel = label
			}
			return row
		}
		updated := replaceCellText(cells[1], value)
		if label != "" {
			lastLabel = label
		} else {
			lastLabel = ""
		}
		return strings.Replace(row, cells[1], updated, 1)
	})
}

func fillCoverTextBoxFields(content string, fields map[string]string) string {
	if len(fields) == 0 {
		return content
	}
	fields = coverFieldsWithDefaults(fields)
	return textBoxContentPattern.ReplaceAllStringFunc(content, func(textBox string) string {
		spans, err := topLevelElementSpans(textBox, "p")
		if err != nil || len(spans) < 2 {
			return textBox
		}
		replacements := make([]string, len(spans))
		for i, span := range spans {
			replacements[i] = textBox[span.start:span.end]
		}
		changed := false
		for i := 0; i < len(spans)-1; i++ {
			label := strings.TrimSpace(xmlText(replacements[i]))
			value := strings.TrimSpace(fields[label])
			if value == "" {
				continue
			}
			nextText := strings.TrimSpace(xmlText(replacements[i+1]))
			if !isCoverTextBoxPlaceholder(nextText) {
				continue
			}
			replacement := replaceParagraphTextPreservingStyle(replacements[i+1], value)
			if replacement != replacements[i+1] {
				replacements[i+1] = replacement
				changed = true
			}
		}
		if !changed {
			return textBox
		}
		var builder strings.Builder
		builder.Grow(len(textBox))
		cursor := 0
		for i, span := range spans {
			if span.start > cursor {
				builder.WriteString(textBox[cursor:span.start])
			}
			builder.WriteString(replacements[i])
			cursor = span.end
		}
		if cursor < len(textBox) {
			builder.WriteString(textBox[cursor:])
		}
		return builder.String()
	})
}

func isCoverTextBoxPlaceholder(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return true
	}
	if strings.Contains(text, "XXXX") || strings.Contains(text, "____") {
		return true
	}
	for _, r := range text {
		switch r {
		case 'X', 'x', '_', '-', '—', '－':
			continue
		default:
			return false
		}
	}
	return true
}

var tableRowPattern = regexp.MustCompile(`(?s)<w:tr(?:\s[^>]*)?>.*?</w:tr>`)
var tableCellPattern = regexp.MustCompile(`(?s)<w:tc(?:\s[^>]*)?>.*?</w:tc>`)
var paragraphPropertyPattern = regexp.MustCompile(`(?s)<w:pPr(?:\s[^>]*)?>.*?</w:pPr>`)
var runPropertyPattern = regexp.MustCompile(`(?s)<w:rPr(?:\s[^>]*)?>.*?</w:rPr>`)
var pictPattern = regexp.MustCompile(`(?s)<w:pict>.*?</w:pict>`)
var textBoxContentPattern = regexp.MustCompile(`(?s)<w:txbxContent>.*?</w:txbxContent>|<v:textbox\b[^>]*>.*?</v:textbox>`)
var refreshableFieldPattern = regexp.MustCompile(`(?is)<w:instrText\b[^>]*>\s*(?:TOC|REF|PAGEREF|NOTEREF|SEQ|HYPERLINK)\b`)
var textElementPattern = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>.*?</w:t>`)
var tagPattern = regexp.MustCompile(`(?s)<[^>]+>`)

func xmlText(fragment string) string {
	texts := textElementPattern.FindAllString(fragment, -1)
	var builder strings.Builder
	for _, text := range texts {
		builder.WriteString(tagPattern.ReplaceAllString(text, ""))
	}
	return html.UnescapeString(builder.String())
}

func replaceCellText(cell string, value string) string {
	if spans, err := topLevelElementSpans(cell, "p"); err == nil && len(spans) > 0 {
		first := spans[0]
		replacement := replaceParagraphTextPreservingStyle(cell[first.start:first.end], value)
		return cell[:first.start] + replacement + cell[first.end:]
	}
	end := strings.LastIndex(cell, "</w:tc>")
	if end >= 0 {
		replacement := `<w:p><w:r><w:t>` + html.EscapeString(value) + `</w:t></w:r></w:p>`
		return cell[:end] + replacement + cell[end:]
	}
	return cell
}

func replaceParagraphTextPreservingStyle(paragraph string, value string) string {
	start := `<w:p>`
	if strings.HasPrefix(paragraph, "<w:p") && (len(paragraph) == 4 || paragraph[4] == '>' || paragraph[4] == '/' || paragraph[4] == ' ' || paragraph[4] == '\t' || paragraph[4] == '\r' || paragraph[4] == '\n') {
		if openEnd := xmlOpenTagEnd(paragraph); openEnd > 0 {
			openTag := paragraph[:openEnd+1]
			if strings.HasSuffix(openTag, "/>") {
				openTag = strings.TrimSuffix(openTag, "/>") + ">"
			}
			start = openTag
		}
	}
	pPr := paragraphPropertyPattern.FindString(paragraph)
	rPr := runPropertyPattern.FindString(paragraph)
	return start + pPr + `<w:r>` + rPr + `<w:t>` + html.EscapeString(value) + `</w:t></w:r></w:p>`
}

type cqrwstCoverPart struct {
	prefixEnd   int
	suffixStart int
	cover       string
}

func extractCQRWSTCoverPart(content string) (cqrwstCoverPart, bool) {
	matches := finalSectPrPattern.FindAllStringIndex(content, -1)
	if len(matches) == 0 {
		return cqrwstCoverPart{}, false
	}
	first := matches[0]
	bodyStart := strings.Index(content, "<w:body>")
	if bodyStart < 0 || bodyStart+len("<w:body>") > first[0] {
		return cqrwstCoverPart{}, false
	}
	suffixStart := first[1]
	if spans, err := topLevelElementSpans(content, "p"); err == nil {
		for _, span := range spans {
			if span.start <= first[0] && first[0] < span.end {
				suffixStart = span.end
				break
			}
		}
	}
	prefixEnd := bodyStart + len("<w:body>")
	return cqrwstCoverPart{
		prefixEnd:   prefixEnd,
		suffixStart: suffixStart,
		cover:       content[prefixEnd:suffixStart],
	}, true
}

func fillCQRWSTTemplateCover(content string, fields map[string]string) string {
	content = cleanCQRWSTCoverInstructionArtifacts(content)
	content = compactCQRWSTCoverBlankParagraphs(content)
	content = fillCoverTableFields(content, fields)
	content = fillCoverTextBoxFields(content, fields)
	return fillCoverDate(content, fields)
}

func cleanCQRWSTCoverInstructionArtifacts(content string) string {
	content = pictPattern.ReplaceAllStringFunc(content, func(pict string) string {
		text := xmlText(pict)
		if strings.Contains(text, "要求") || strings.Contains(text, "封面格式不要调整") || strings.Contains(text, "选题题目") {
			return ""
		}
		return pict
	})
	return replaceTopLevelParagraphs(content, func(paragraph string) string {
		text := strings.TrimSpace(xmlText(paragraph))
		if strings.Contains(text, "封面格式不要调整") || strings.Contains(text, "选题题目一般不超过") {
			return ""
		}
		return paragraph
	})
}

func compactCQRWSTCoverBlankParagraphs(content string) string {
	decoder := xml.NewDecoder(strings.NewReader(content))
	type pOccurrence struct {
		start int
		end   int
		tcID  int
	}
	var occurrences []pOccurrence
	tcStack := make([]int, 0, 4)
	nextTCID := 0
	pDepth := 0
	currentPStart := -1
	currentPTC := 0

	for {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return content
		}
		switch typed := token.(type) {
		case xml.StartElement:
			switch typed.Name.Local {
			case "tc":
				if pDepth == 0 {
					nextTCID++
					tcStack = append(tcStack, nextTCID)
				}
			case "p":
				if pDepth == 0 {
					currentPStart = start
					currentPTC = 0
					if len(tcStack) > 0 {
						currentPTC = tcStack[len(tcStack)-1]
					}
				}
				pDepth++
			}
		case xml.EndElement:
			switch typed.Name.Local {
			case "p":
				if pDepth > 0 {
					pDepth--
					if pDepth == 0 && currentPStart >= 0 {
						occurrences = append(occurrences, pOccurrence{
							start: currentPStart,
							end:   int(decoder.InputOffset()),
							tcID:  currentPTC,
						})
						currentPStart = -1
						currentPTC = 0
					}
				}
			case "tc":
				if pDepth == 0 && len(tcStack) > 0 {
					tcStack = tcStack[:len(tcStack)-1]
				}
			}
		}
	}
	if len(occurrences) == 0 {
		return content
	}

	tcTotalCount := map[int]int{}
	for _, occ := range occurrences {
		if occ.tcID > 0 {
			tcTotalCount[occ.tcID]++
		}
	}

	var builder strings.Builder
	builder.Grow(len(content))
	cursor := 0
	changed := false
	bodyBlankRun := 0
	tcBlankRun := map[int]int{}
	tcKeptCount := map[int]int{}
	tcSeenCount := map[int]int{}
	prevTC := -1

	for _, occ := range occurrences {
		if occ.start > cursor {
			between := content[cursor:occ.start]
			if occ.tcID == 0 && strings.Contains(between, "<w:tbl") {
				bodyBlankRun = 0
			}
			builder.WriteString(between)
		}
		paragraph := content[occ.start:occ.end]
		if occ.tcID == 0 {
			if prevTC > 0 {
				bodyBlankRun = 0
			}
			prevTC = 0
			if !isPlainBlankCoverParagraph(paragraph) {
				bodyBlankRun = 0
				builder.WriteString(paragraph)
			} else {
				bodyBlankRun++
				if bodyBlankRun > 1 {
					changed = true
				} else {
					builder.WriteString(paragraph)
				}
			}
		} else {
			prevTC = occ.tcID
			tcSeenCount[occ.tcID]++
			isLastInTC := tcSeenCount[occ.tcID] == tcTotalCount[occ.tcID]
			if !isPlainBlankCoverParagraph(paragraph) {
				tcBlankRun[occ.tcID] = 0
				tcKeptCount[occ.tcID]++
				builder.WriteString(paragraph)
			} else {
				tcBlankRun[occ.tcID]++
				if tcBlankRun[occ.tcID] > 1 && !(isLastInTC && tcKeptCount[occ.tcID] == 0) {
					changed = true
				} else {
					tcKeptCount[occ.tcID]++
					builder.WriteString(paragraph)
				}
			}
		}
		cursor = occ.end
	}
	if !changed {
		return content
	}
	if cursor < len(content) {
		builder.WriteString(content[cursor:])
	}
	return builder.String()
}

func isPlainBlankCoverParagraph(paragraph string) bool {
	if strings.TrimSpace(xmlText(paragraph)) != "" {
		return false
	}
	for _, marker := range []string{"<w:pict", "<w:drawing", "<v:shape", "<w:sectPr", "<w:br", "<w:pageBreakBefore", "<w:lastRenderedPageBreak"} {
		if strings.Contains(paragraph, marker) {
			return false
		}
	}
	return true
}

func coverFieldsWithDefaults(fields map[string]string) map[string]string {
	next := make(map[string]string, len(fields)+1)
	for key, value := range fields {
		next[key] = value
	}
	if strings.TrimSpace(firstNonEmpty(next["完成日期"], next["日期"])) == "" {
		next["完成日期"] = defaultCoverDate()
	}
	return next
}

func defaultCoverDate() string {
	return time.Now().Format("2006年1月")
}

func fillCoverDate(content string, fields map[string]string) string {
	date := strings.TrimSpace(firstNonEmpty(fields["完成日期"], fields["日期"], defaultCoverDate()))
	if date == "" || strings.Contains(xmlText(content), date) {
		return content
	}
	spans, err := topLevelElementSpans(content, "p")
	if err != nil {
		return content
	}
	for i := len(spans) - 1; i >= 0; i-- {
		span := spans[i]
		paragraph := content[span.start:span.end]
		text := strings.TrimSpace(xmlText(paragraph))
		if strings.Contains(text, "202X") || strings.Contains(text, "20XX") || looksLikeCoverDatePlaceholder(text) {
			updated := replaceParagraphTextPreservingStyle(paragraph, date)
			return content[:span.start] + updated + content[span.end:]
		}
	}
	for i := len(spans) - 1; i >= 0; i-- {
		span := spans[i]
		paragraph := content[span.start:span.end]
		if strings.TrimSpace(xmlText(paragraph)) == "" && strings.Contains(paragraph, `<w:jc w:val="center"`) {
			updated := replaceParagraphTextPreservingStyle(paragraph, date)
			return content[:span.start] + updated + content[span.end:]
		}
	}
	return content + centerParagraphWithStyle(date, paragraphStyle{Size: 32, Bold: true, Line: 360})
}

func looksLikeCoverDatePlaceholder(text string) bool {
	compact := strings.Join(strings.Fields(text), "")
	return strings.Contains(compact, "****年**月") || strings.Contains(compact, "____年__月") || strings.Contains(compact, "年月")
}

func rebuildCQRWSTCoverPage(content string, fields map[string]string) string {
	if len(fields) == 0 || !strings.Contains(content, "本科毕业论文") {
		return ""
	}
	cover, ok := extractCQRWSTCoverPart(content)
	if !ok {
		return ""
	}
	return content[:cover.prefixEnd] + fillCQRWSTTemplateCover(cover.cover, fields) + content[cover.suffixStart:]
}

func rebuildCQRWSTDocumentBody(content string, fields map[string]string, bodyParagraphs string, references string, thanks string) string {
	if len(fields) == 0 || strings.TrimSpace(bodyParagraphs) == "" || !strings.Contains(content, "本科毕业论文") {
		return ""
	}
	matches := finalSectPrPattern.FindAllStringIndex(content, -1)
	if len(matches) == 0 {
		return ""
	}
	bodyStart := strings.Index(content, "<w:body>")
	bodyEnd := strings.LastIndex(content, "</w:body>")
	if bodyStart < 0 || bodyEnd < 0 || bodyStart > bodyEnd {
		return ""
	}
	cover, ok := extractCQRWSTCoverPart(content)
	if !ok {
		return ""
	}

	frontSectPr := selectCQRWSTFrontMatterSectPr(content, matches)
	finalSectPr := selectCQRWSTBodySectPr(content, matches)
	frontMatterParagraphs, mainBodyParagraphs := splitCQRWSTFrontMatterAndBody(strings.TrimSpace(bodyParagraphs))
	var builder strings.Builder
	builder.WriteString(content[:bodyStart+len("<w:body>")])
	builder.WriteString(fillCQRWSTTemplateCover(cover.cover, fields))
	builder.WriteString(renderCQRWSTFrontMatterTitle(fields))
	if strings.TrimSpace(frontSectPr) != "" && frontSectPr != finalSectPr {
		frontMatterParagraphs = appendSectPrToLastParagraph(frontMatterParagraphs, frontSectPr)
	}
	builder.WriteString(frontMatterParagraphs)
	builder.WriteString(mainBodyParagraphs)
	if strings.TrimSpace(references) != "" {
		builder.WriteString(pageBreakParagraph())
		builder.WriteString(backMatterTitleParagraph("参考文献"))
		builder.WriteString(strings.TrimSpace(references))
	}
	if strings.TrimSpace(thanks) != "" {
		builder.WriteString(pageBreakParagraph())
		builder.WriteString(backMatterTitleParagraph("致      谢"))
		builder.WriteString(strings.TrimSpace(thanks))
	}
	builder.WriteString(finalSectPr)
	builder.WriteString(content[bodyEnd:])
	return builder.String()
}

func splitCQRWSTFrontMatterAndBody(bodyXML string) (string, string) {
	spans, err := topLevelElementSpans(bodyXML, "p")
	if err != nil {
		return bodyXML, ""
	}
	bodyStart := -1
	seenBodyHeading := 0
	for _, span := range spans {
		text := strings.Join(strings.Fields(xmlText(bodyXML[span.start:span.end])), " ")
		if templateprofile.IsBodyStartParagraph(text) || strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "1 introduction") {
			seenBodyHeading++
			if seenBodyHeading >= 2 {
				bodyStart = span.start
				break
			}
		}
	}
	if bodyStart <= 0 {
		return bodyXML, ""
	}
	return strings.TrimSpace(bodyXML[:bodyStart]), strings.TrimSpace(bodyXML[bodyStart:])
}

func appendSectPrToLastParagraph(fragment string, sectPr string) string {
	spans, err := topLevelElementSpans(fragment, "p")
	if err != nil || len(spans) == 0 || strings.TrimSpace(sectPr) == "" {
		return fragment + sectPr
	}
	last := spans[len(spans)-1]
	paragraph := fragment[last.start:last.end]
	if strings.Contains(paragraph, "<w:sectPr") {
		return fragment
	}
	if end := strings.LastIndex(paragraph, "</w:pPr>"); end >= 0 {
		paragraph = paragraph[:end] + sectPr + paragraph[end:]
	} else if openEnd := xmlOpenTagEnd(paragraph); openEnd > 0 {
		if paragraph[openEnd-1] == '/' {
			paragraph = paragraph[:openEnd-1] + `><w:pPr>` + sectPr + `</w:pPr></w:p>`
		} else {
			paragraph = paragraph[:openEnd+1] + `<w:pPr>` + sectPr + `</w:pPr>` + paragraph[openEnd+1:]
		}
	}
	return fragment[:last.start] + paragraph + fragment[last.end:]
}

func renderCQRWSTFrontMatterTitle(fields map[string]string) string {
	title := strings.TrimSpace(firstNonEmpty(fields["题目"], fields["Title"], fields["论文题目"]))
	subtitle := strings.TrimSpace(fields["题目续行"])
	if title == "" && subtitle == "" {
		return ""
	}
	return frontMatterTitleParagraph(joinTextFragments(title, subtitle))
}

func frontMatterTitleParagraph(text string) string {
	return centeredParagraphWithFonts(text, paragraphStyle{
		Size:          32,
		Bold:          true,
		Line:          360,
		Before:        312,
		BeforeLines:   100,
		After:         624,
		AfterLines:    200,
		SnapToGridOff: true,
	}, "黑体", "黑体")
}

func selectCQRWSTBodySectPr(content string, matches [][]int) string {
	if len(matches) == 0 {
		return ""
	}
	headerReference := firstCQRWSTHeaderReference(content, matches)
	for i := len(matches) - 1; i >= 0; i-- {
		sectPr := content[matches[i][0]:matches[i][1]]
		if strings.Contains(sectPr, "<w:footerReference") && strings.Contains(sectPr, `<w:pgNumType w:start="1"`) {
			return ensureSectPrHeaderReference(sectPr, headerReference)
		}
	}
	for i := len(matches) - 1; i >= 0; i-- {
		sectPr := content[matches[i][0]:matches[i][1]]
		if strings.Contains(sectPr, "<w:footerReference") {
			return ensureSectPrHeaderReference(sectPr, headerReference)
		}
	}
	return ensureSectPrHeaderReference(content[matches[len(matches)-1][0]:matches[len(matches)-1][1]], headerReference)
}

func selectCQRWSTFrontMatterSectPr(content string, matches [][]int) string {
	if len(matches) == 0 {
		return ""
	}
	headerReference := firstCQRWSTHeaderReference(content, matches)
	footerReference := firstCQRWSTRomanFooterReference(content, matches)
	for _, match := range matches {
		sectPr := content[match[0]:match[1]]
		if (strings.Contains(sectPr, `w:fmt="upperRoman"`) || strings.Contains(sectPr, `w:fmt="lowerRoman"`)) && strings.Contains(sectPr, `w:start="1"`) {
			return ensureSectPrFooterReference(ensureSectPrHeaderReference(sectPr, headerReference), footerReference)
		}
	}
	for _, match := range matches {
		sectPr := content[match[0]:match[1]]
		if strings.Contains(sectPr, `w:fmt="upperRoman"`) || strings.Contains(sectPr, `w:fmt="lowerRoman"`) {
			sectPr = regexp.MustCompile(`<w:pgNumType\b[^>]*/>`).ReplaceAllString(sectPr, `<w:pgNumType w:fmt="upperRoman" w:start="1"/>`)
			return ensureSectPrFooterReference(ensureSectPrHeaderReference(sectPr, headerReference), footerReference)
		}
	}
	return ""
}

func firstCQRWSTRomanFooterReference(content string, matches [][]int) string {
	for _, match := range matches {
		sectPr := content[match[0]:match[1]]
		if !(strings.Contains(sectPr, `w:fmt="upperRoman"`) || strings.Contains(sectPr, `w:fmt="lowerRoman"`)) {
			continue
		}
		if footer := regexp.MustCompile(`<w:footerReference\b[^>]*/>`).FindString(sectPr); footer != "" {
			return footer
		}
	}
	return ""
}

func firstCQRWSTHeaderReference(content string, matches [][]int) string {
	for _, match := range matches {
		sectPr := content[match[0]:match[1]]
		if header := headerReferencePattern.FindString(sectPr); header != "" {
			return header
		}
	}
	return ""
}

func ensureSectPrHeaderReference(sectPr string, headerReference string) string {
	if strings.TrimSpace(headerReference) == "" || strings.Contains(sectPr, "<w:headerReference") {
		return sectPr
	}
	start := strings.Index(sectPr, ">")
	if start < 0 {
		return sectPr
	}
	return sectPr[:start+1] + headerReference + sectPr[start+1:]
}

func ensureSectPrFooterReference(sectPr string, footerReference string) string {
	if strings.TrimSpace(footerReference) == "" || strings.Contains(sectPr, "<w:footerReference") {
		return sectPr
	}
	start := strings.Index(sectPr, ">")
	if start < 0 {
		return sectPr
	}
	return sectPr[:start+1] + footerReference + sectPr[start+1:]
}

func renderCQRWSTCoverPage(fields map[string]string) string {
	title := firstNonEmpty(fields["题目"], fields["Title"], fields["论文题目"])
	rows := []struct {
		label string
		value string
	}{
		{"学院", fields["学院"]},
		{"专业", fields["专业"]},
		{"班级", fields["班级"]},
		{"学号", fields["学号"]},
		{"姓名", firstNonEmpty(fields["姓名"], fields["学生姓名"])},
		{"指导教师", fields["指导教师"]},
		{"完成日期", firstNonEmpty(fields["完成日期"], fields["日期"])},
	}

	var builder strings.Builder
	builder.WriteString(`<w:p><w:pPr><w:spacing w:after="1200"/></w:pPr></w:p>`)
	builder.WriteString(centerParagraph("本科毕业论文/设计", 72, true))
	builder.WriteString(`<w:p><w:pPr><w:spacing w:after="360"/></w:pPr></w:p>`)
	builder.WriteString(centerParagraph(title, 44, true))
	builder.WriteString(`<w:p><w:pPr><w:spacing w:after="720"/></w:pPr></w:p>`)
	for _, row := range rows {
		if strings.TrimSpace(row.value) == "" {
			continue
		}
		builder.WriteString(centerParagraph(row.label+"："+row.value, 36, true))
	}
	builder.WriteString(`<w:p><w:r><w:br w:type="page"/></w:r></w:p>`)
	return builder.String()
}

func centerParagraph(text string, size int, bold bool) string {
	return centerParagraphWithStyle(text, paragraphStyle{Size: size, Bold: bold, Line: 360})
}

func backMatterTitleParagraph(text string) string {
	return centeredParagraphWithFonts(text, paragraphStyle{
		Size:       30,
		Bold:       true,
		Line:       360,
		After:      624,
		AfterLines: 200,
	}, "Times New Roman", "黑体")
}

func centerParagraphWithStyle(text string, style paragraphStyle) string {
	return centeredParagraphWithFonts(text, style, "宋体", "宋体")
}

func centeredParagraphWithFonts(text string, style paragraphStyle, asciiFont string, eastAsiaFont string) string {
	if style.Size == 0 {
		style.Size = 24
	}
	if style.Line == 0 {
		style.Line = 360
	}
	style.Alignment = "center"
	style.AsciiFont = asciiFont
	style.EastAsiaFont = eastAsiaFont
	return paragraphWithStyle(text, style)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func normalizeRendererIncompatibleXML(content string) string {
	content = strings.ReplaceAll(content, `w:val="start"`, `w:val="left"`)
	content = strings.ReplaceAll(content, `w:val='start'`, `w:val='left'`)
	content = removeWhiteDocumentBackground(content)
	content = removeWhiteShading(content)
	content = normalizeParagraphPaginationControls(content)
	content = promoteNavigationHeadingParagraphs(content)
	content = normalizeImageParagraphs(content)
	if cover, ok := extractCQRWSTCoverPart(content); ok {
		return content[:cover.suffixStart] + normalizeRendererIncompatibleTables(content[cover.suffixStart:])
	}
	return normalizeRendererIncompatibleTables(content)
}

func normalizeRendererIncompatibleTables(content string) string {
	content = floatingTablePropertyPattern.ReplaceAllString(content, "")
	content = tableOverlapPropertyPattern.ReplaceAllString(content, "")
	content = normalizeTableCellParagraphs(content)
	content = normalizeAutoTableWidths(content)
	return content
}

func normalizeTableCellParagraphs(content string) string {
	return tablePattern.ReplaceAllStringFunc(content, func(table string) string {
		table = tableParagraphIndentPattern.ReplaceAllString(table, "")
		table = tableJustifyBothPattern.ReplaceAllString(table, `<w:jc w:val="center"/>`)
		table = tableRowHeightPattern.ReplaceAllString(table, "")
		table = tableFontSize24Pattern.ReplaceAllStringFunc(table, func(size string) string {
			if strings.Contains(size, "Cs") {
				return `<w:szCs w:val="18"/>`
			}
			return `<w:sz w:val="18"/>`
		})
		return table
	})
}

func normalizeAutoTableWidths(content string) string {
	return tablePattern.ReplaceAllStringFunc(content, func(table string) string {
		if !autoTableWidthPattern.MatchString(table) {
			return table
		}
		width := tableGridWidth(table)
		if width <= 0 {
			return table
		}
		table = autoTableWidthPattern.ReplaceAllString(table, fmt.Sprintf(`<w:tblW w:w="%d" w:type="dxa"/>`, width))
		if !strings.Contains(table, "<w:jc ") {
			table = strings.Replace(table, "<w:tblPr>", `<w:tblPr><w:jc w:val="center"/>`, 1)
		}
		return table
	})
}

func tableGridWidth(table string) int {
	matches := tableGridColWidthPattern.FindAllStringSubmatch(table, -1)
	total := 0
	for _, match := range matches {
		if len(match) != 2 {
			continue
		}
		var width int
		if _, err := fmt.Sscanf(match[1], "%d", &width); err == nil {
			total += width
		}
	}
	return total
}

func normalizePackageXML(pkg *ooxmlpkg.DocxPackage) {
	if pkg == nil {
		return
	}
	for _, name := range pkg.Names() {
		if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		content, ok := pkg.Get(name)
		if !ok {
			continue
		}
		pkg.Set(name, []byte(normalizeRendererIncompatibleXML(string(content))))
	}
}

func removeWhiteDocumentBackground(content string) string {
	return documentBackgroundPattern.ReplaceAllStringFunc(content, func(background string) string {
		attrs := xmlAttributes(background)
		color := strings.ToLower(strings.TrimSpace(firstNonEmpty(attrs["w:color"], attrs["color"])))
		if color == "ffffff" || color == "fff" || color == "auto" {
			return ""
		}
		return background
	})
}

func removeWhiteShading(content string) string {
	return shadingPattern.ReplaceAllStringFunc(content, func(shading string) string {
		attrs := xmlAttributes(shading)
		fill := strings.ToLower(strings.TrimSpace(firstNonEmpty(attrs["w:fill"], attrs["fill"])))
		if fill == "ffffff" || fill == "fff" || fill == "auto" {
			return ""
		}
		return shading
	})
}

func normalizeParagraphPaginationControls(content string) string {
	return replaceTopLevelParagraphs(content, func(paragraph string) string {
		if strings.Contains(paragraph, "<w:sectPr") {
			return paragraph
		}
		text := strings.TrimSpace(xmlText(paragraph))
		if text == "" && paragraphHasPaginationControl(paragraph) {
			paragraph = pageBreakBeforePattern.ReplaceAllString(paragraph, "")
			paragraph = keepNextPattern.ReplaceAllString(paragraph, "")
			paragraph = keepLinesPattern.ReplaceAllString(paragraph, "")
			paragraph = widowControlPattern.ReplaceAllString(paragraph, "")
			return paragraph
		}
		if isNavigationHeadingText(text) || isTableCaption(text) {
			return paragraph
		}
		paragraph = pageBreakBeforePattern.ReplaceAllString(paragraph, "")
		paragraph = keepNextPattern.ReplaceAllString(paragraph, "")
		paragraph = keepLinesPattern.ReplaceAllString(paragraph, "")
		paragraph = widowControlPattern.ReplaceAllString(paragraph, "")
		return paragraph
	})
}

func paragraphContainsNonTextObject(paragraph string) bool {
	return strings.Contains(paragraph, "<w:pict") ||
		strings.Contains(paragraph, "<w:drawing") ||
		strings.Contains(paragraph, "<w:object") ||
		strings.Contains(paragraph, "<v:shape") ||
		strings.Contains(paragraph, "<w:txbxContent")
}

func paragraphHasPaginationControl(paragraph string) bool {
	return strings.Contains(paragraph, "<w:pageBreakBefore") ||
		strings.Contains(paragraph, "<w:keepNext") ||
		strings.Contains(paragraph, "<w:keepLines") ||
		strings.Contains(paragraph, "<w:widowControl")
}

func promoteNavigationHeadingParagraphs(content string) string {
	return replaceTopLevelParagraphs(content, func(paragraph string) string {
		text := strings.TrimSpace(xmlText(paragraph))
		if !isNavigationHeadingText(text) {
			return paragraph
		}
		alignment := ""
		if strings.Contains(paragraph, `<w:jc w:val="center"`) {
			alignment = "center"
		}
		updated, ok := ooxmlpatch.ApplyParagraphProperties(paragraph, ooxmlpatch.ParagraphPropertiesSpec{
			StyleID:         "Heading1",
			OutlineLevel:    0,
			OutlineLevelSet: true,
			Alignment:       alignment,
		})
		if !ok {
			return paragraph
		}
		return updated
	})
}

func isNavigationHeadingText(text string) bool {
	compact := strings.Join(strings.Fields(strings.TrimSpace(text)), "")
	switch compact {
	case "摘要", "Abstract", "参考文献", "致谢":
		return true
	default:
		return false
	}
}

func containsTextBoxMarkup(fragment string) bool {
	return strings.Contains(fragment, "<w:txbxContent") ||
		strings.Contains(fragment, "<wps:txbx") ||
		strings.Contains(fragment, "<v:textbox")
}

func isPairedWPAnchorElement(fragment string) bool {
	if !strings.HasPrefix(fragment, "<wp:anchor") || !strings.HasSuffix(fragment, "</wp:anchor>") {
		return false
	}
	if len(fragment) <= len("<wp:anchor")+len("</wp:anchor>") {
		return false
	}
	next := fragment[len("<wp:anchor")]
	return next == '>' || next == ' ' || next == '\t' || next == '\r' || next == '\n'
}

func shouldPreserveFloatingAnchor(anchor, paragraph string) bool {
	if strings.Contains(anchor, `behindDoc="1"`) || strings.Contains(anchor, `behindDoc="true"`) {
		return true
	}
	hasTextWrap := strings.Contains(anchor, "<wp:wrapSquare") ||
		strings.Contains(anchor, "<wp:wrapTight") ||
		strings.Contains(anchor, "<wp:wrapThrough")
	if hasTextWrap && strings.TrimSpace(xmlText(paragraph)) != "" {
		return true
	}
	return false
}

func convertPureImageAnchorsToInline(paragraph string) string {
	if !strings.Contains(paragraph, "<wp:anchor") {
		return paragraph
	}
	spans, err := topLevelElementSpans(paragraph, "anchor")
	if err != nil || len(spans) == 0 {
		return paragraph
	}
	updated := paragraph
	for index := len(spans) - 1; index >= 0; index-- {
		span := spans[index]
		anchor := updated[span.start:span.end]
		if !isPairedWPAnchorElement(anchor) || containsTextBoxMarkup(anchor) || shouldPreserveFloatingAnchor(anchor, paragraph) {
			continue
		}
		openEnd := xmlOpenTagEnd(anchor)
		if openEnd <= 0 || anchor[openEnd-1] == '/' {
			continue
		}
		inline := "<wp:inline>" + anchor[openEnd+1:len(anchor)-len("</wp:anchor>")] + "</wp:inline>"
		updated = updated[:span.start] + inline + updated[span.end:]
	}
	return updated
}

func normalizeImageParagraphs(content string) string {
	return replaceTopLevelParagraphs(content, func(paragraph string) string {
		if !strings.Contains(paragraph, "<w:drawing") {
			return paragraph
		}
		updated := convertPureImageAnchorsToInline(paragraph)
		if containsTextBoxMarkup(updated) || strings.Contains(updated, "<wp:anchor") {
			return updated
		}
		if !paragraphContainsNonTextObject(updated) {
			return updated
		}
		styled, ok := ooxmlpatch.ApplyParagraphProperties(updated, ooxmlpatch.ParagraphPropertiesSpec{
			Alignment: "center",
			KeepNext:  true,
		})
		if !ok {
			return updated
		}
		return styled
	})
}

func titleCaseEnglishAbstractBodies(content string) string {
	inEnglishAbstract := false
	return replaceTopLevelParagraphsForward(content, func(paragraph string) string {
		text := strings.TrimSpace(xmlText(paragraph))
		if text == "" {
			return paragraph
		}
		switch {
		case isEnglishAbstractHeading(text):
			inEnglishAbstract = true
			return paragraph
		case inEnglishAbstract && isEnglishAbstractStop(text):
			inEnglishAbstract = false
			return paragraph
		case inEnglishAbstract && isMostlyASCII(text):
			titled := titleCaseEnglishAbstractText(text)
			if titled != text {
				return replaceParagraphTextPreservingStyle(paragraph, titled)
			}
		}
		return paragraph
	})
}

func isEnglishAbstractHeading(text string) bool {
	normalized := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(text, ":"), "："))
	return strings.EqualFold(normalized, "Abstract")
}

func isEnglishAbstractStop(text string) bool {
	trimmed := strings.TrimSpace(text)
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "key words") ||
		strings.HasPrefix(lower, "keywords") ||
		strings.HasPrefix(trimmed, "1 ") ||
		numberedHeadingPattern.MatchString(trimmed) ||
		strings.Contains(trimmed, "参考文献") ||
		strings.Contains(trimmed, "致谢")
}

func titleCaseEnglishAbstractText(text string) string {
	var builder strings.Builder
	for i := 0; i < len(text); {
		if !isASCIILetter(text[i]) {
			builder.WriteByte(text[i])
			i++
			continue
		}
		start := i
		for i < len(text) && isEnglishWordByte(text[i]) {
			i++
		}
		builder.WriteString(titleCaseEnglishToken(text[start:i]))
	}
	return builder.String()
}

func titleCaseEnglishToken(token string) string {
	if token == "" || shouldPreserveEnglishToken(token) {
		return token
	}
	lower := strings.ToLower(token)
	return strings.ToUpper(lower[:1]) + lower[1:]
}

func shouldPreserveEnglishToken(token string) bool {
	if strings.Contains(token, "-") {
		return true
	}
	if token == "pH" {
		return true
	}
	letters := 0
	upper := 0
	for i := 0; i < len(token); i++ {
		if isASCIILetter(token[i]) {
			letters++
			if token[i] >= 'A' && token[i] <= 'Z' {
				upper++
			}
		}
	}
	return letters > 1 && letters == upper
}

func isEnglishWordByte(b byte) bool {
	return isASCIILetter(b) || (b >= '0' && b <= '9') || b == '\'' || b == '-' || b == '/'
}

func isASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// 🔒 LOCKED: 修复空页脚与缺失动态页码问题
// 1. 页脚内容为空（仅空 <w:p>）→ 视为需要重写
// 2. 内容不为空但不含 PAGE/SECTIONPAGES → 也重写
func normalizeCQRWSTMainFooter(pkg *ooxmlpkg.DocxPackage, templateFooters map[string]string) {
	if pkg == nil {
		return
	}

	// Phase 1: Try template footer first
	if len(templateFooters) > 0 {
		var templateXML string
		for _, content := range templateFooters {
			if !isFooterEffectivelyEmpty(content) && footerHasPageAndSectionPages(content) && footerIsCentered(content) {
				templateXML = content
				break
			}
		}
		if templateXML != "" {
			document, ok := pkg.Get(defaultPatchTarget)
			if !ok {
				return
			}
			footerID := mainBodyFooterReferenceID(string(document))
			if footerID == "" {
				return
			}
			footerTarget := relationshipTarget(pkg, footerID)
			if footerTarget == "" {
				return
			}
			pkg.Set(footerTarget, []byte(templateXML))
			ensureBodySectPrFooterReferences(pkg, string(document), footerID)
			return
		}
	}

	document, ok := pkg.Get(defaultPatchTarget)
	if !ok {
		return
	}
	footerID := mainBodyFooterReferenceID(string(document))
	if footerID == "" {
		return
	}
	footerTarget := relationshipTarget(pkg, footerID)
	if footerTarget == "" {
		return
	}
	needsRewrite := false
	if content, ok := pkg.Get(footerTarget); ok {
		xmlContent := string(content)
		if isFooterEffectivelyEmpty(xmlContent) {
			needsRewrite = true
		} else if !footerHasPageAndSectionPages(xmlContent) || !footerIsCentered(xmlContent) {
			needsRewrite = true
		}
	} else {
		needsRewrite = true
	}
	if needsRewrite {
		pkg.Set(footerTarget, []byte(renderCQRWSTMainFooterXML()))
	}
	// 确保所有 body sectPr 正确关联 footerReference
	ensureBodySectPrFooterReferences(pkg, string(document), footerID)
}

func normalizeCQRWSTFrontFooter(pkg *ooxmlpkg.DocxPackage, templateFooters map[string]string) {
	if pkg == nil {
		return
	}

	// Phase 1: Try template footer first
	if len(templateFooters) > 0 {
		var templateXML string
		for _, content := range templateFooters {
			if !isFooterEffectivelyEmpty(content) && strings.Contains(content, " PAGE ") &&
				!strings.Contains(content, "SECTIONPAGES") && !strings.Contains(content, "NUMPAGES") &&
				!strings.Contains(content, "<w:pict") &&
				footerIsCentered(content) {
				templateXML = content
				break
			}
		}
		if templateXML != "" {
			document, ok := pkg.Get(defaultPatchTarget)
			if !ok {
				return
			}
			footerID := frontMatterFooterReferenceID(string(document))
			if footerID == "" {
				return
			}
			footerTarget := relationshipTarget(pkg, footerID)
			if footerTarget == "" {
				return
			}
			pkg.Set(footerTarget, []byte(templateXML))
			return
		}
	}

	document, ok := pkg.Get(defaultPatchTarget)
	if !ok {
		return
	}
	footerID := frontMatterFooterReferenceID(string(document))
	if footerID == "" {
		return
	}
	footerTarget := relationshipTarget(pkg, footerID)
	if footerTarget == "" {
		return
	}
	if content, ok := pkg.Get(footerTarget); ok && strings.Contains(string(content), " PAGE ") &&
		!strings.Contains(string(content), "<w:pict") && !strings.Contains(string(content), "NUMPAGES") &&
		footerIsCentered(string(content)) {
		return
	}
	pkg.Set(footerTarget, []byte(renderCQRWSTFrontFooterXML()))
}

func footerHasPageAndSectionPages(footerXML string) bool {
	return strings.Contains(footerXML, " PAGE ") && strings.Contains(footerXML, " SECTIONPAGES ")
}

func footerIsCentered(footerXML string) bool {
	return strings.Contains(footerXML, `<w:jc w:val="center"`)
}

// isFooterEffectivelyEmpty 检测页脚 XML 是否仅含空壳（无实际文本内容）
func isFooterEffectivelyEmpty(footerXML string) bool {
	cleaned := regexp.MustCompile(`<\?xml[^?]*\?>`).ReplaceAllString(footerXML, "")
	cleaned = regexp.MustCompile(`<w:ftr[^>]*>`).ReplaceAllString(cleaned, "")
	cleaned = regexp.MustCompile(`</w:ftr>`).ReplaceAllString(cleaned, "")
	cleaned = regexp.MustCompile(`<w:p[^>]*>[\s]*</w:p>`).ReplaceAllString(cleaned, "")
	cleaned = regexp.MustCompile(`<w:pPr[^>]*>[\s]*</w:pPr>`).ReplaceAllString(cleaned, "")
	cleaned = strings.TrimSpace(cleaned)
	return cleaned == ""
}

func isHeaderEffectivelyEmpty(headerXML string) bool {
	return strings.TrimSpace(xmlText(headerXML)) == "" &&
		!strings.Contains(headerXML, "<w:drawing") &&
		!strings.Contains(headerXML, "<w:pict")
}

// extractTemplateParts opens the template DOCX and extracts all non-empty
// header and footer XML parts keyed by target path (e.g., word/header1.xml).
func extractTemplateParts(templatePath string) (headers map[string]string, footers map[string]string, err error) {
	headers = make(map[string]string)
	footers = make(map[string]string)

	if templatePath == "" {
		return headers, footers, nil
	}

	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return headers, footers, fmt.Errorf("open template for header/footer extraction: %w", err)
	}

	documentXML, ok := pkg.Get("word/document.xml")
	if !ok {
		return headers, footers, fmt.Errorf("word/document.xml not found in template")
	}

	for _, match := range headerReferenceIDPattern.FindAllStringSubmatch(string(documentXML), -1) {
		target := relationshipTarget(pkg, match[1])
		if target == "" {
			continue
		}
		content, ok := pkg.Get(target)
		if !ok {
			continue
		}
		if isHeaderEffectivelyEmpty(string(content)) {
			continue
		}
		headers[target] = string(content)
	}

	for _, match := range footerReferenceIDPattern.FindAllStringSubmatch(string(documentXML), -1) {
		target := relationshipTarget(pkg, match[1])
		if target == "" {
			continue
		}
		content, ok := pkg.Get(target)
		if !ok {
			continue
		}
		if isFooterEffectivelyEmpty(string(content)) {
			continue
		}
		footers[target] = string(content)
	}

	return headers, footers, nil
}

// ensureBodySectPrFooterReferences 确保所有正文分节 sectPr 都包含正确的 footerReference
func ensureBodySectPrFooterReferences(pkg *ooxmlpkg.DocxPackage, documentXML string, footerID string) {
	if pkg == nil || footerID == "" {
		return
	}
	footerRefTag := regexp.MustCompile(`<w:footerReference\b[^>]*/>`).FindString(documentXML)
	if footerRefTag == "" {
		return
	}
	// 对每个 body sectPr (含 w:pgNumType fmt="decimal")，确保 footerReference 存在
	updated := finalSectPrPattern.ReplaceAllStringFunc(documentXML, func(sectPr string) string {
		if !strings.Contains(sectPr, `w:fmt="decimal"`) {
			return sectPr
		}
		if strings.Contains(sectPr, "<w:footerReference") {
			return sectPr
		}
		if idx := strings.Index(sectPr, ">"); idx >= 0 {
			return sectPr[:idx+1] + footerRefTag + sectPr[idx+1:]
		}
		return sectPr
	})
	if updated != documentXML {
		pkg.Set(defaultPatchTarget, []byte(updated))
	}
}

func normalizeCQRWSTMainHeader(pkg *ooxmlpkg.DocxPackage, fields map[string]string, templateHeaders map[string]string) {
	if pkg == nil || len(fields) == 0 {
		return
	}

	// Phase 1: Try template header first (same path as materialize)
	if len(templateHeaders) > 0 {
		materializeCQRWSTMainHeader(pkg, fields, templateHeaders)
		return
	}

	document, ok := pkg.Get(defaultPatchTarget)
	if !ok {
		return
	}
	headerTargets := referencedHeaderTargets(pkg, string(document))
	if len(headerTargets) == 0 {
		return
	}
	for _, headerTarget := range headerTargets {
		content, ok := pkg.Get(headerTarget)
		if !ok {
			continue
		}
		templateHeader := xmlText(string(content))
		if !containsCQRWSTMarker(templateHeader) && !containsCQRWSTMarker(string(content)) {
			continue
		}
		pkg.Set(headerTarget, []byte(renderCQRWSTMainHeaderXML(fields, templateHeader)))
	}
}

func materializeCQRWSTMainHeader(pkg *ooxmlpkg.DocxPackage, fields map[string]string, templateHeaders map[string]string) {
	if pkg == nil || len(fields) == 0 {
		return
	}
	document, ok := pkg.Get(defaultPatchTarget)
	if !ok {
		return
	}

	// Phase 1: Use template header as base if available
	if len(templateHeaders) > 0 {
		var templateXML string
		for _, content := range templateHeaders {
			templateXML = content
			break
		}
		if templateXML != "" {
			year := coverYear(fields)
			major := cqrwstCoverMajor(fields)
			docType := cqrwstHeaderDocumentType(fields, xmlText(templateXML))

			processed := templateXML
			processed = regexp.MustCompile(`>(\d{4})届<`).ReplaceAllString(processed, ">"+year+"届<")
			if major != "" && major != "XXX" {
				processed = strings.ReplaceAll(processed, ">XXX<", ">"+html.EscapeString(major)+"<")
			}
			switch docType {
			case "\u8bba\u6587":
				processed = strings.ReplaceAll(processed, "\u6bd5\u4e1a\u8bba\u6587/\u8bbe\u8ba1", "\u6bd5\u4e1a\u8bba\u6587")
				processed = removeCQRWSTHeaderDesignSuffix(processed)
			case "\u8bbe\u8ba1":
				processed = strings.ReplaceAll(processed, "\u6bd5\u4e1a\u8bba\u6587/\u8bbe\u8ba1", "\u6bd5\u4e1a\u8bbe\u8ba1")
				processed = removeCQRWSTHeaderDesignSuffix(processed)
			}

			for _, headerTarget := range referencedHeaderTargets(pkg, string(document)) {
				if _, ok := pkg.Get(headerTarget); !ok {
					continue
				}
				pkg.Set(headerTarget, []byte(processed))
			}
			return
		}
	}

	// Phase 2: Fallback to string replacement on skeleton headers
	for _, headerTarget := range referencedHeaderTargets(pkg, string(document)) {
		content, ok := pkg.Get(headerTarget)
		if !ok {
			continue
		}
		headerXML := string(content)
		templateHeader := xmlText(headerXML)
		if !containsCQRWSTMarker(templateHeader) && !containsCQRWSTMarker(headerXML) {
			continue
		}
		updated := headerXML
		if major := cqrwstCoverMajor(fields); major != "" && major != "XXX" {
			updated = strings.ReplaceAll(updated, ">XXX<", ">"+html.EscapeString(major)+"<")
		}
		switch cqrwstHeaderDocumentType(fields, templateHeader) {
		case "\u8bba\u6587":
			updated = removeCQRWSTHeaderDesignSuffix(updated)
		case "\u8bbe\u8ba1":
			updated = strings.ReplaceAll(updated, "\u6bd5\u4e1a\u8bba\u6587", "\u6bd5\u4e1a\u8bbe\u8ba1")
			updated = removeCQRWSTHeaderDesignSuffix(updated)
		}
		if updated != headerXML {
			pkg.Set(headerTarget, []byte(updated))
		}
	}
}

func removeCQRWSTHeaderDesignSuffix(headerXML string) string {
	runs := regexp.MustCompile(`(?s)<w:r\b[^>]*>.*?</w:r>`).FindAllStringIndex(headerXML, -1)
	for index := len(runs) - 2; index >= 0; index-- {
		current := headerXML[runs[index][0]:runs[index][1]]
		next := headerXML[runs[index+1][0]:runs[index+1][1]]
		if xmlText(current) == "/" && xmlText(next) == "设计" {
			return headerXML[:runs[index][0]] + headerXML[runs[index+1][1]:]
		}
	}
	return headerXML
}

func mainBodyHeaderReferenceID(documentXML string) string {
	matches := finalSectPrPattern.FindAllString(documentXML, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		sectPr := matches[i]
		if !strings.Contains(sectPr, `<w:pgNumType w:start="1"`) {
			continue
		}
		if match := headerReferenceIDPattern.FindStringSubmatch(sectPr); len(match) == 2 {
			return match[1]
		}
	}
	for i := 0; i < len(matches); i++ {
		if match := headerReferenceIDPattern.FindStringSubmatch(matches[i]); len(match) == 2 {
			return match[1]
		}
	}
	return ""
}

// ensureAllBodySectPrFooterReferences ensures every body sectPr (w:fmt="decimal")
// has a footerReference, even when the document originally lacked one.
// It follows a three-step fallback:
//
//	a) Reuse an existing type="default" footerReference r:id from the document
//	b) Search word/_rels/document.xml.rels for an existing footer XML with PAGE + center alignment
//	c) Generate a fresh centered PAGE-only footer XML and register it in the rels
func ensureAllBodySectPrFooterReferences(pkg *ooxmlpkg.DocxPackage) {
	if pkg == nil {
		return
	}
	document, ok := pkg.Get(defaultPatchTarget)
	if !ok {
		return
	}
	documentXML := string(document)

	// Check if any body sectPr actually needs a footerReference
	needFooter := false
	for _, sectPr := range finalSectPrPattern.FindAllString(documentXML, -1) {
		if !strings.Contains(sectPr, `w:fmt="decimal"`) {
			continue
		}
		if !strings.Contains(sectPr, "<w:footerReference") {
			needFooter = true
			break
		}
	}
	if !needFooter {
		return
	}

	footerRefID := findSuitableFooterRefID(pkg, documentXML)
	if footerRefID == "" {
		return
	}
	footerRefTag := fmt.Sprintf(`<w:footerReference w:type="default" r:id="%s"/>`, footerRefID)

	updated := finalSectPrPattern.ReplaceAllStringFunc(documentXML, func(sectPr string) string {
		if !strings.Contains(sectPr, `w:fmt="decimal"`) {
			return sectPr
		}
		if strings.Contains(sectPr, "<w:footerReference") {
			return sectPr
		}
		if idx := strings.Index(sectPr, ">"); idx >= 0 {
			return sectPr[:idx+1] + footerRefTag + sectPr[idx+1:]
		}
		return sectPr
	})
	if updated != documentXML {
		pkg.Set(defaultPatchTarget, []byte(updated))
	}
}

func findSuitableFooterRefID(pkg *ooxmlpkg.DocxPackage, documentXML string) string {
	// Step a: search for an existing type="default" footerReference
	for _, match := range footerReferenceIDPattern.FindAllStringSubmatch(documentXML, -1) {
		found := match[0]
		if !strings.Contains(found, `w:type="even"`) && !strings.Contains(found, `w:type="first"`) {
			return match[1]
		}
	}

	// Step b: scan rels for footer XML files with PAGE field and center alignment
	rels, ok := pkg.Get("word/_rels/document.xml.rels")
	if ok {
		for _, rel := range relationshipPattern.FindAllString(string(rels), -1) {
			attrs := xmlAttributes(rel)
			relType := attrs["Type"]
			if !strings.HasSuffix(relType, "/footer") {
				continue
			}
			target := normalizeRelationshipTarget(attrs["Target"])
			if target == "" {
				continue
			}
			relID := attrs["Id"]
			if relID == "" {
				continue
			}
			content, ok := pkg.Get(target)
			if !ok {
				continue
			}
			if strings.Contains(string(content), " PAGE ") && strings.Contains(string(content), `<w:jc w:val="center"`) {
				return relID
			}
		}
	}

	// Step c: generate a fresh centered PAGE-only footer XML
	return createDefaultFooter(pkg)
}

func createDefaultFooter(pkg *ooxmlpkg.DocxPackage) string {
	rels, ok := pkg.Get("word/_rels/document.xml.rels")
	if !ok {
		return ""
	}
	relsXML := string(rels)

	// Find the next available rId
	maxRID := 0
	for _, match := range relIDPattern.FindAllStringSubmatch(relsXML, -1) {
		if n, err := strconv.Atoi(match[1]); err == nil && n > maxRID {
			maxRID = n
		}
	}
	nextRID := maxRID + 1
	newRelID := fmt.Sprintf("rId%d", nextRID)

	// Find the next available footer filename
	nextFooter := nextFooterName(pkg)

	footerContent := strings.Replace(
		ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{}),
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`,
		1,
	)
	pkg.Set(nextFooter, []byte(footerContent))

	// Add the relationship entry before </Relationships>
	newRel := fmt.Sprintf(`<Relationship Id="%s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="%s"/>`, newRelID, strings.TrimPrefix(nextFooter, "word/"))
	updatedRels := strings.Replace(relsXML, "</Relationships>", newRel+"</Relationships>", 1)
	pkg.Set("word/_rels/document.xml.rels", []byte(updatedRels))

	return newRelID
}

func nextFooterName(pkg *ooxmlpkg.DocxPackage) string {
	used := map[int]bool{}
	for _, name := range pkg.Names() {
		if !footerNamePattern.MatchString(name) {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(name, "word/footer%d.xml", &n); err == nil {
			used[n] = true
		}
	}
	for i := 1; ; i++ {
		if !used[i] {
			return fmt.Sprintf("word/footer%d.xml", i)
		}
	}
}

func mainBodyFooterReferenceID(documentXML string) string {
	matches := finalSectPrPattern.FindAllString(documentXML, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		sectPr := matches[i]
		if !strings.Contains(sectPr, `<w:pgNumType w:start="1"`) {
			continue
		}
		if match := footerReferenceIDPattern.FindStringSubmatch(sectPr); len(match) == 2 {
			return match[1]
		}
	}
	for i := len(matches) - 1; i >= 0; i-- {
		if match := footerReferenceIDPattern.FindStringSubmatch(matches[i]); len(match) == 2 {
			return match[1]
		}
	}
	return ""
}

func frontMatterFooterReferenceID(documentXML string) string {
	matches := finalSectPrPattern.FindAllString(documentXML, -1)
	for _, sectPr := range matches {
		if !(strings.Contains(sectPr, `w:fmt="upperRoman"`) || strings.Contains(sectPr, `w:fmt="lowerRoman"`)) {
			continue
		}
		if match := footerReferenceIDPattern.FindStringSubmatch(sectPr); len(match) == 2 {
			return match[1]
		}
	}
	return ""
}

func relationshipTarget(pkg *ooxmlpkg.DocxPackage, relationshipID string) string {
	rels, ok := pkg.Get("word/_rels/document.xml.rels")
	if !ok || relationshipID == "" {
		return ""
	}
	for _, relationship := range relationshipPattern.FindAllString(string(rels), -1) {
		attrs := xmlAttributes(relationship)
		if attrs["Id"] != relationshipID {
			continue
		}
		return normalizeRelationshipTarget(attrs["Target"])
	}
	return ""
}

func xmlAttributes(fragment string) map[string]string {
	attrs := map[string]string{}
	for _, match := range xmlAttributePattern.FindAllStringSubmatch(fragment, -1) {
		if len(match) == 3 {
			attrs[match[1]] = html.UnescapeString(match[2])
		}
	}
	return attrs
}

func normalizeRelationshipTarget(target string) string {
	target = strings.TrimSpace(target)
	if target == "" || strings.Contains(target, "://") {
		return ""
	}
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(target, "/")
	}
	return "word/" + strings.TrimPrefix(target, "word/")
}

func referencedHeaderTargets(pkg *ooxmlpkg.DocxPackage, documentXML string) []string {
	seen := map[string]bool{}
	targets := []string{}
	for _, match := range headerReferenceIDPattern.FindAllStringSubmatch(documentXML, -1) {
		if len(match) != 2 {
			continue
		}
		target := relationshipTarget(pkg, match[1])
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		targets = append(targets, target)
	}
	return targets
}

func renderCQRWSTMainHeaderXML(fields map[string]string, templateHeader string) string {
	text := cqrwstMainHeaderText(fields, templateHeader)
	// 🔒 LOCKED: uses profile/template value; hardcoded values are fallback only.
	fontEA := "宋体"
	fontSize := 18
	if transplantProfile != nil {
		if transplantProfile.Header.FontEastAsia != "" {
			fontEA = transplantProfile.Header.FontEastAsia
		}
		if transplantProfile.Header.FontSizeHalfPt != "" {
			if v, err := strconv.Atoi(strings.TrimSpace(transplantProfile.Header.FontSizeHalfPt)); err == nil {
				fontSize = v
			}
		}
	}
	return strings.Replace(ooxmlpatch.BuildHeaderXML(text, ooxmlpatch.HeaderFooterPolicySpec{
		HeaderLine:   "double",
		FontEastAsia: fontEA,
		FontSizeHalf: fontSize,
	}), `<?xml version="1.0" encoding="UTF-8"?>`, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`, 1)
}

func cqrwstMainHeaderText(fields map[string]string, templateHeader string) string {
	year := coverYear(fields)
	major := cqrwstCoverMajor(fields)
	docType := cqrwstHeaderDocumentType(fields, templateHeader)
	college := templateprofile.ExtractCollegeName(templateHeader, schoolNameFromFields(fields))
	return college + year + "\u5c4a" + major + "\u4e13\u4e1a\u672c\u79d1\u6bd5\u4e1a" + docType
}

func schoolNameFromFields(fields map[string]string) string {
	for _, key := range []string{"\u5b66\u6821", "\u5b66\u6821\u540d\u79f0", "\u9662\u6821", "university", "university_name"} {
		if value := strings.TrimSpace(fields[key]); value != "" {
			return value
		}
	}
	return ""
}

func cqrwstCoverMajor(fields map[string]string) string {
	for key, value := range fields {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if key == "\u4e13\u4e1a" || strings.Contains(key, "\u4e13\u4e1a") || strings.Contains(key, "\u6d93\u64b2\u7b1f") {
			return value
		}
	}
	return "XXX"
}

func cqrwstHeaderDocumentType(fields map[string]string, templateHeader string) string {
	sources := make([]string, 0, len(fields)+1)
	sources = append(sources, templateHeader)
	for key, value := range fields {
		sources = append(sources, key, value)
	}
	for _, source := range sources {
		compact := strings.ReplaceAll(strings.TrimSpace(source), " ", "")
		if strings.Contains(compact, "\u6bd5\u4e1a\u8bbe\u8ba1") && !strings.Contains(compact, "\u8bba\u6587") {
			return "\u8bbe\u8ba1"
		}
		if strings.Contains(compact, "\u6bd5\u4e1a\u8bba\u6587") && !strings.Contains(compact, "\u6bd5\u4e1a\u8bba\u6587/\u8bbe\u8ba1") {
			return "\u8bba\u6587"
		}
	}
	return "\u8bba\u6587"
}

func coverYear(fields map[string]string) string {
	date := strings.TrimSpace(firstNonEmpty(fields["完成日期"], fields["日期"], defaultCoverDate()))
	for _, r := range date {
		if r < '0' || r > '9' {
			date = strings.ReplaceAll(date, string(r), " ")
		}
	}
	parts := strings.Fields(date)
	if len(parts) > 0 && len([]rune(parts[0])) >= 4 {
		return string([]rune(parts[0])[:4])
	}
	return time.Now().Format("2006")
}

func renderCQRWSTMainFooterXML() string {
	return strings.Replace(ooxmlpatch.BuildPageFooterXML(ooxmlpatch.PageNumberingPolicySpec{
		BodyWrapper: "chinese_total",
	}), `<?xml version="1.0" encoding="UTF-8"?>`, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`, 1)
}

func renderCQRWSTFrontFooterXML() string {
	// 🔒 LOCKED: uses profile/template value; hardcoded values are fallback only.
	sz := "21"
	if transplantProfile != nil && transplantProfile.Footer.FontSizeHalfPt != "" {
		sz = transplantProfile.Footer.FontSizeHalfPt
	}
	// 🔒 LOCKED: 前导页页脚 — 动态 PAGE 域 + 小五号(21) Times New Roman
	rPr := `<w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="` + sz + `"/><w:szCs w:val="` + sz + `"/></w:rPr>`
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:jc w:val="center"/>` + rPr + `</w:pPr><w:r>` + rPr + `<w:fldChar w:fldCharType="begin"/></w:r><w:r>` + rPr + `<w:instrText xml:space="preserve"> PAGE \* MERGEFORMAT </w:instrText></w:r><w:r>` + rPr + `<w:fldChar w:fldCharType="end"/></w:r></w:p></w:ftr>`
}

func validateXML(content string) error {
	decoder := xml.NewDecoder(bytes.NewBufferString(content))
	for {
		if _, err := decoder.Token(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func applyInlineReplacements(content string, replacements map[string]string) string {
	var builder strings.Builder
	for len(content) > 0 {
		start := strings.Index(content, "{{")
		if start == -1 {
			builder.WriteString(content)
			break
		}

		builder.WriteString(content[:start])
		remaining := content[start:]
		end := strings.Index(remaining, "}}")
		if end == -1 {
			builder.WriteString(remaining)
			break
		}

		end += len("}}")
		token := remaining[:end]
		if replacement, ok := replacements[token]; ok {
			builder.WriteString(replacement)
		} else {
			builder.WriteString(token)
		}
		content = remaining[end:]
	}
	return builder.String()
}
