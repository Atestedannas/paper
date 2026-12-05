package templateapply

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/coveridentity"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

type CoverThesisTitlePlan struct {
	Target           coveridentity.Target                 `json:"target"`
	Rule             templateprofile.CoverThesisTitleRule `json:"rule"`
	Expected         templateprofile.StyleRule            `json:"expected"`
	Apply            bool                                 `json:"apply"`
	Changed          bool                                 `json:"changed"`
	Reason           string                               `json:"reason,omitempty"`
	ReviewProperties []string                             `json:"review_properties,omitempty"`
	BeforeRuns       []templateprofile.ResolvedRun        `json:"before_runs,omitempty"`
	WrittenRuns      []templateprofile.ResolvedRun        `json:"written_runs,omitempty"`
}

func BuildCoverThesisTitlePlan(sourceXML string, profile *templateprofile.Profile) ([]CoverThesisTitlePlan, error) {
	doc, err := coveridentity.Parse(sourceXML)
	if err != nil {
		return nil, err
	}
	var plan []CoverThesisTitlePlan
	for _, target := range coveridentity.Targets(doc) {
		item := CoverThesisTitlePlan{Target: target, Reason: "cover_thesis_title_rule_missing_preserve_original"}
		if profile != nil {
			if rule, found := profile.CoverThesisTitles[target.Language]; found {
				item.Rule = rule
				item.ReviewProperties = append([]string(nil), rule.ReviewProperties...)
				var blocked []string
				item.Expected, blocked = templateprofile.ExecutableStyle(templateprofile.CoverTitleTextStyle(rule.Style))
				item.ReviewProperties = append(item.ReviewProperties, blocked...)
				item.Reason = rule.Reason
				item.Apply = rule.Reason == "" && !item.Expected.ReviewRequired && (item.Expected.FontSizeHalfPt != "" || item.Expected.FontEastAsia != "" || item.Expected.FontASCII != "" || item.Expected.BoldSet)
				if !item.Apply && item.Reason == "" {
					item.Reason = "unresolved_cover_thesis_title_rule"
				}
			}
		}
		plan = append(plan, item)
	}
	for _, target := range coveridentity.UnresolvedCoverTitles(doc) {
		plan = append(plan, CoverThesisTitlePlan{Target: target, Reason: "cover_thesis_title_identity_requires_review", ReviewProperties: []string{"source_identity"}})
	}
	if len(plan) == 0 && profile != nil && len(profile.CoverThesisTitles) > 0 {
		plan = append(plan, CoverThesisTitlePlan{Target: coveridentity.Target{NodeID: "cover:unresolved", SourcePart: "word/document.xml", Path: "/body"}, Reason: "cover_thesis_title_identity_requires_review", ReviewProperties: []string{"source_identity"}})
	}
	return plan, nil
}

func coverTitleSpec(style templateprofile.StyleRule) (ooxmlpatch.RunPropertiesSpec, error) {
	parse := func(value string) (int, error) {
		if value == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid cover title size %q", value)
		}
		return n, nil
	}
	size, err := parse(style.FontSizeHalfPt)
	if err != nil {
		return ooxmlpatch.RunPropertiesSpec{}, err
	}
	csSize, err := parse(style.ComplexSizeHalfPt)
	if err != nil {
		return ooxmlpatch.RunPropertiesSpec{}, err
	}
	return ooxmlpatch.RunPropertiesSpec{EastAsiaFont: style.FontEastAsia, AsciiFont: style.FontASCII, HAnsiFont: style.FontHAnsi, ComplexFont: style.FontCS, FontSizeHalfPoints: size, ComplexSizeHalfPts: csSize, Bold: style.Bold, BoldSet: style.BoldSet}, nil
}

// ApplyCoverThesisTitlePlan never relies on body indices or generic cover
// styles. All source targets are rebound before any package bytes are saved.
func ApplyCoverThesisTitlePlan(path, sourceXML string, profile *templateprofile.Profile) ([]CoverThesisTitlePlan, error) {
	backup, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	plan, err := BuildCoverThesisTitlePlan(sourceXML, profile)
	if err != nil {
		return nil, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	content, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	before := string(content)
	doc, err := coveridentity.Parse(before)
	if err != nil {
		return nil, err
	}
	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	for i := range plan {
		item := &plan[i]
		if !item.Apply {
			continue
		}
		p, err := coveridentity.Rebind(doc, item.Target)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(p.Raw, "<w:p") {
			return nil, fmt.Errorf("unsupported cover title namespace prefix")
		}
		item.BeforeRuns, err = templateprofile.ResolveCoverTitleRuns(path, p.Raw)
		if err != nil {
			return nil, err
		}
		spec, err := coverTitleSpec(item.Expected)
		if err != nil {
			return nil, err
		}
		runs, err := ooxmlpkg.LeafWordElements(p.Raw, "r")
		if err != nil {
			return nil, err
		}
		updated, writable := p.Raw, 0
		for r := len(runs) - 1; r >= 0; r-- {
			span := runs[r]
			raw := updated[span.Start:span.End]
			if strings.TrimSpace(paragraphPlainText(raw)) == "" {
				continue
			}
			writable++
			replacement, _ := ooxmlpatch.ApplyRunProperties(raw, spec)
			updated = updated[:span.Start] + replacement + updated[span.End:]
		}
		if writable == 0 {
			return nil, fmt.Errorf("cover title %s has no writable text runs", item.Target.NodeID)
		}
		item.Changed = updated != p.Raw
		if item.Changed {
			edits = append(edits, edit{p.Start, p.End, updated})
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	updated := before
	for _, edit := range edits {
		updated = updated[:edit.start] + edit.text + updated[edit.end:]
	}
	if err := ValidateCoverTitleMutation(before, updated, plan); err != nil {
		return nil, err
	}
	if len(edits) > 0 {
		pkg.Set("word/document.xml", []byte(updated))
		if err := pkg.Write(path); err != nil {
			return nil, err
		}
	}
	if err := ValidateCoverThesisTitles(path, plan); err != nil {
		if restoreErr := os.WriteFile(path, backup, 0600); restoreErr != nil {
			return nil, fmt.Errorf("cover validation: %v; restore: %w", err, restoreErr)
		}
		return nil, err
	}
	finalDoc, err := coveridentity.Parse(updated)
	if err != nil {
		return nil, err
	}
	for i := range plan {
		if !plan[i].Apply {
			continue
		}
		p, err := coveridentity.Rebind(finalDoc, plan[i].Target)
		if err != nil {
			return nil, err
		}
		plan[i].WrittenRuns, err = templateprofile.ResolveCoverTitleRuns(path, p.Raw)
		if err != nil {
			return nil, err
		}
	}
	return plan, nil
}

// ValidateCoverThesisTitles checks every saved visible run, including its
// character style and paragraph/document defaults. Mixed text cannot pass by
// matching just a representative or an aggregate value.
func ValidateCoverThesisTitles(path string, plan []CoverThesisTitlePlan) error {
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return err
	}
	raw, found := pkg.Get("word/document.xml")
	if !found {
		return fmt.Errorf("missing word/document.xml")
	}
	doc, err := coveridentity.Parse(string(raw))
	if err != nil {
		return err
	}
	for _, item := range plan {
		if !item.Apply {
			continue
		}
		p, err := coveridentity.Rebind(doc, item.Target)
		if err != nil {
			return err
		}
		runs, err := templateprofile.ResolveCoverTitleRuns(path, p.Raw)
		if err != nil {
			return err
		}
		want := reflect.ValueOf(item.Expected)
		for index, run := range runs {
			actual := reflect.ValueOf(run.Style)
			for _, name := range []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontCS", "FontSizeHalfPt", "ComplexSizeHalfPt"} {
				value := want.FieldByName(name).String()
				if value == "" {
					continue
				}
				if run.Style.PropertyEvidence[name].State != "resolved" || !strings.EqualFold(actual.FieldByName(name).String(), value) {
					return fmt.Errorf("cover title %s run %d property %s is unresolved or differs", item.Target.NodeID, index, name)
				}
			}
			if item.Expected.BoldSet && (!run.Style.BoldSet || run.Style.Bold != item.Expected.Bold || strings.Contains(run.Style.BoldEvidence, "conflict") || strings.HasPrefix(run.Style.BoldEvidence, "unresolved")) {
				return fmt.Errorf("cover title %s run %d bold differs", item.Target.NodeID, index)
			}
		}
	}
	return nil
}

// ValidateCoverTitleMutation independently compares all XML outside the
// authorized paragraphs, then all non-authorized properties inside their runs.
func ValidateCoverTitleMutation(before, after string, plan []CoverThesisTitlePlan) error {
	old, err := coveridentity.Parse(before)
	if err != nil {
		return err
	}
	now, err := coveridentity.Parse(after)
	if err != nil {
		return err
	}
	type replacement struct{ start, end int }
	var a, b []replacement
	seen := map[string]bool{}
	for _, item := range plan {
		if !item.Apply {
			continue
		}
		if seen[item.Target.NodeID] {
			return fmt.Errorf("duplicate cover target authority %s", item.Target.NodeID)
		}
		seen[item.Target.NodeID] = true
		p, err := coveridentity.Rebind(old, item.Target)
		if err != nil {
			return err
		}
		q, err := coveridentity.Rebind(now, item.Target)
		if err != nil {
			return err
		}
		left, err := coverTitleProtectedXML(p.Raw, item.Expected)
		if err != nil {
			return err
		}
		right, err := coverTitleProtectedXML(q.Raw, item.Expected)
		if err != nil {
			return err
		}
		if left != right {
			return fmt.Errorf("cover title %s changed protected XML", item.Target.NodeID)
		}
		a, b = append(a, replacement{p.Start, p.End}), append(b, replacement{q.Start, q.End})
	}
	mask := func(raw string, spans []replacement) string {
		sort.Slice(spans, func(i, j int) bool { return spans[i].start > spans[j].start })
		for _, s := range spans {
			raw = raw[:s.start] + "<authorized-cover-title/>" + raw[s.end:]
		}
		return raw
	}
	if mask(before, a) != mask(after, b) {
		return fmt.Errorf("cover title repair changed XML outside authorized targets")
	}
	return nil
}

type coverXMLNode struct {
	name     xml.Name
	attrs    []xml.Attr
	text     string
	children []*coverXMLNode
}

func coverTitleProtectedXML(raw string, expected templateprofile.StyleRule) (string, error) {
	d := xml.NewDecoder(strings.NewReader(raw))
	root := &coverXMLNode{}
	stack := []*coverXMLNode{root}
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch e := token.(type) {
		case xml.StartElement:
			node := &coverXMLNode{name: e.Name, attrs: e.Attr}
			parent := stack[len(stack)-1]
			parent.children = append(parent.children, node)
			stack = append(stack, node)
		case xml.CharData:
			stack[len(stack)-1].children = append(stack[len(stack)-1].children, &coverXMLNode{text: string(e)})
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	word := func(name xml.Name) bool {
		return name.Space == "w" || name.Space == "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	}
	var visible func(*coverXMLNode) bool
	visible = func(node *coverXMLNode) bool {
		if word(node.name) && node.name.Local == "t" {
			for _, c := range node.children {
				if strings.TrimSpace(c.text) != "" {
					return true
				}
			}
		}
		for _, c := range node.children {
			if visible(c) {
				return true
			}
		}
		return false
	}
	var filter func(*coverXMLNode, bool)
	filter = func(node *coverXMLNode, inRunPr bool) {
		var retained []*coverXMLNode
		for _, child := range node.children {
			inside := word(node.name) && node.name.Local == "r" && visible(node) && word(child.name) && child.name.Local == "rPr"
			filter(child, inside)
			if inRunPr && word(child.name) {
				allowed := map[string]bool{}
				switch child.name.Local {
				case "sz":
					if expected.FontSizeHalfPt != "" {
						allowed["val"] = true
					}
				case "szCs":
					if expected.ComplexSizeHalfPt != "" {
						allowed["val"] = true
					}
				case "b", "bCs":
					if expected.BoldSet {
						allowed["val"] = true
					}
				case "rFonts":
					for _, pair := range [][3]string{{expected.FontASCII, "ascii", "asciiTheme"}, {expected.FontHAnsi, "hAnsi", "hAnsiTheme"}, {expected.FontEastAsia, "eastAsia", "eastAsiaTheme"}, {expected.FontCS, "cs", "cstheme"}} {
						if pair[0] != "" {
							allowed[pair[1]], allowed[pair[2]] = true, true
							if pair[1] == "cs" {
								allowed["csTheme"] = true
							}
						}
					}
				}
				var attrs []xml.Attr
				for _, a := range child.attrs {
					if !word(a.Name) || !allowed[a.Name.Local] {
						attrs = append(attrs, a)
					}
				}
				child.attrs = attrs
				if len(allowed) > 0 && len(child.attrs) == 0 && len(child.children) == 0 {
					continue
				}
			}
			if inside && len(child.attrs) == 0 && len(child.children) == 0 {
				continue
			}
			retained = append(retained, child)
		}
		node.children = retained
	}
	filter(root, false)
	var out strings.Builder
	var encode func(*coverXMLNode)
	encode = func(node *coverXMLNode) {
		if node.name.Local == "" {
			out.WriteString(strconv.Quote(node.text))
		} else {
			out.WriteString("<" + node.name.Space + ":" + node.name.Local)
			sort.Slice(node.attrs, func(i, j int) bool {
				return node.attrs[i].Name.Space+node.attrs[i].Name.Local < node.attrs[j].Name.Space+node.attrs[j].Name.Local
			})
			for _, a := range node.attrs {
				out.WriteString(" " + a.Name.Space + ":" + a.Name.Local + "=" + strconv.Quote(a.Value))
			}
			out.WriteByte('>')
		}
		for _, c := range node.children {
			encode(c)
		}
		if node.name.Local != "" {
			out.WriteString("</>")
		}
	}
	encode(root)
	return out.String(), nil
}
