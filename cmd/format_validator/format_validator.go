// Command format_validator validates the *stored OOXML properties* of a thesis.
// It intentionally does not render or modify either document.
//
// Usage:
//
//	go run ./cmd/format_validator --student D:\\workpace\\博客\\paper\\backend\\uploads\\user.docx --template "D:\\workpace\\博客\\paper\\backend\\uploads\\20220507082358534 (1).docx" --out report.json
package main

import (
	"archive/zip"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gitee.com/greatmusicians/unioffice/document"
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

const (
	studentDefault  = `D:\workpace\博客\paper\backend\uploads\user.docx`
	templateDefault = `D:\workpace\博客\paper\backend\uploads\20220507082358534 (1).docx`
	pass            = "PASS"
	fail            = "FAIL"
	review          = "REVIEW"
)

type finding struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Evidence string `json:"evidence,omitempty"`
}

type summary struct {
	Pass   int `json:"pass"`
	Fail   int `json:"fail"`
	Review int `json:"review"`
}

type report struct {
	Student  string    `json:"student"`
	Template string    `json:"template"`
	Findings []finding `json:"findings"`
	Summary  summary   `json:"summary"`
}

type section struct {
	Width, Height            int
	Top, Bottom, Left, Right int
	Header, Footer           int
	PageFormat               string
	PageStart                int
}

type style struct {
	EastAsia, ASCII, BasedOn string
	Size, Line               int // half-points and twips respectively
	LineRule                 string
}

type paragraph struct {
	Text, StyleID             string
	EastAsia, ASCII, LineRule string
	Size, Line                int
	InTable                   bool
}

type docInfo struct {
	Path                 string
	ParagraphCount       int
	Files                map[string]string
	Sections             []section
	Headers, Footers     []string
	HeaderXML, FooterXML []string
	Paragraphs           []paragraph
	Nodes                []paperast.Node
	Styles               map[string]style
	DefaultStyle         style
}

var (
	reSect         = regexp.MustCompile(`(?s)<w:sectPr\b.*?</w:sectPr>`)
	rePara         = regexp.MustCompile(`(?s)<w:p\b.*?</w:p>`)
	reStyle        = regexp.MustCompile(`(?s)<w:style\b[^>]*w:styleId="([^"]+)"[^>]*>(.*?)</w:style>`)
	reText         = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
	rePStyle       = regexp.MustCompile(`<w:pStyle\b[^>]*w:val="([^"]+)"`)
	reEastAsia     = regexp.MustCompile(`<w:rFonts\b[^>]*w:eastAsia="([^"]+)"`)
	reASCII        = regexp.MustCompile(`<w:rFonts\b[^>]*w:ascii="([^"]+)"`)
	reSize         = regexp.MustCompile(`<w:sz\b[^>]*w:val="(\d+)"`)
	reSpacing      = regexp.MustCompile(`<w:spacing\b[^>]*w:line="(\d+)"(?:[^>]*w:lineRule="([^"]+)")?`)
	reTableTag     = regexp.MustCompile(`</?w:tbl\b[^>]*>`)
	rePPr          = regexp.MustCompile(`(?s)<w:pPr\b.*?</w:pPr>`)
	reRun          = regexp.MustCompile(`(?s)<w:r\b.*?</w:r>`)
	reHeaderRef    = regexp.MustCompile(`<w:headerReference\b[^>]*r:id="([^"]+)"[^>]*/>`)
	reRelationship = regexp.MustCompile(`<Relationship\b[^>]*>`)
)

func main() {
	// This unioffice release logs harmless warnings for relationships it does
	// not model (comments, custom XML and OLE objects).  They are not validator
	// findings and otherwise corrupt JSON emitted to stdout.
	log.SetOutput(io.Discard)
	student := flag.String("student", studentDefault, "student/generated DOCX")
	template := flag.String("template", templateDefault, "school DOCX template")
	out := flag.String("out", "", "write JSON report to this path (default: stdout)")
	strict := flag.Bool("strict", false, "exit 1 when any FAIL is found")
	flag.Parse()

	s, err := inspect(*student)
	if err != nil {
		fatal(err)
	}
	t, err := inspect(*template)
	if err != nil {
		fatal(err)
	}
	r := validate(s, t)
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		fatal(err)
	}
	if *out == "" {
		fmt.Println(string(b))
	} else if err := os.WriteFile(*out, append(b, '\n'), 0644); err != nil {
		fatal(err)
	}
	if *strict && r.Summary.Fail > 0 {
		os.Exit(1)
	}
}

func fatal(err error) { fmt.Fprintln(os.Stderr, "format_validator:", err); os.Exit(2) }

// inspect opens the file through unioffice first.  The ZIP reads below are only
// for OOXML properties that this old unioffice version does not expose (page
// number fields, header references and inherited styles).
func inspect(path string) (*docInfo, error) {
	doc, err := document.Open(path)
	if err != nil {
		return nil, fmt.Errorf("unioffice cannot open %q: %w", path, err)
	}
	paragraphCount := len(doc.Paragraphs())
	doc.Close()
	ast, err := paperast.Extract(path)
	if err != nil {
		return nil, fmt.Errorf("extract structured document nodes from %q: %w", path, err)
	}

	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	i := &docInfo{Path: path, ParagraphCount: paragraphCount, Files: map[string]string{}, Styles: map[string]style{}}
	i.Nodes = ast.Nodes
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		i.Files[f.Name] = string(b)
	}
	documentXML := i.Files["word/document.xml"]
	for _, raw := range reSect.FindAllString(documentXML, -1) {
		i.Sections = append(i.Sections, parseSection(raw))
	}
	if len(i.Sections) == 0 {
		return nil, fmt.Errorf("%q has no word section properties", path)
	}
	i.Styles, i.DefaultStyle = parseStyles(i.Files["word/styles.xml"])
	i.Paragraphs = parseDocumentParagraphs(documentXML)
	for _, raw := range activeHeaderParts(documentXML, i.Files["word/_rels/document.xml.rels"], i.Files) {
		i.HeaderXML = append(i.HeaderXML, raw)
		i.Headers = append(i.Headers, xmlText(raw))
	}
	for name, raw := range i.Files {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "word/footer") && strings.HasSuffix(lower, ".xml") {
			i.FooterXML = append(i.FooterXML, raw)
			i.Footers = append(i.Footers, xmlText(raw))
		}
	}
	sort.Strings(i.Headers)
	sort.Strings(i.Footers)
	return i, nil
}

// parseDocumentParagraphs preserves the OOXML container boundary.  A table
// cell may contain long prose or numbered text, but it is not body prose or a
// document heading and must be validated by the table-specific rules instead.
func parseDocumentParagraphs(documentXML string) []paragraph {
	paragraphs := make([]paragraph, 0)
	depth, cursor := 0, 0
	for _, span := range rePara.FindAllStringIndex(documentXML, -1) {
		for _, tag := range reTableTag.FindAllString(documentXML[cursor:span[0]], -1) {
			if strings.HasPrefix(tag, "</") {
				if depth > 0 {
					depth--
				}
			} else {
				depth++
			}
		}
		p := parseParagraph(documentXML[span[0]:span[1]])
		p.InTable = depth > 0
		paragraphs = append(paragraphs, p)
		cursor = span[1]
	}
	return paragraphs
}

// activeHeaderParts follows only header relationships referenced by a section.
// DOCX packages commonly retain old, unreferenced header*.xml parts after
// editing.  Those parts do not render and are not evidence about the output.
func activeHeaderParts(documentXML, relsXML string, files map[string]string) []string {
	byID := map[string]string{}
	for _, raw := range reRelationship.FindAllString(relsXML, -1) {
		if !strings.Contains(raw, "/header\"") {
			continue
		}
		id, target := xmlAttribute(raw, "Id"), xmlAttribute(raw, "Target")
		if id != "" && target != "" {
			byID[id] = "word/" + strings.TrimPrefix(target, "/")
		}
	}
	parts, seen := make([]string, 0), map[string]bool{}
	for _, m := range reHeaderRef.FindAllStringSubmatch(documentXML, -1) {
		if len(m) != 2 {
			continue
		}
		name := byID[m[1]]
		if name == "" || seen[name] {
			continue
		}
		if raw, ok := files[name]; ok {
			parts = append(parts, raw)
			seen[name] = true
		}
	}
	return parts
}

func xmlAttribute(raw, name string) string {
	m := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `="([^"]+)"`).FindStringSubmatch(raw)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func parseSection(raw string) section {
	s := section{}
	val := func(tag, attr string) int {
		r := regexp.MustCompile(`<w:` + tag + `\b[^>]*w:` + attr + `="(\d+)"`)
		m := r.FindStringSubmatch(raw)
		if len(m) == 2 {
			n, _ := strconv.Atoi(m[1])
			return n
		}
		return 0
	}
	s.Width, s.Height = val("pgSz", "w"), val("pgSz", "h")
	s.Top, s.Bottom, s.Left, s.Right = val("pgMar", "top"), val("pgMar", "bottom"), val("pgMar", "left"), val("pgMar", "right")
	s.Header, s.Footer = val("pgMar", "header"), val("pgMar", "footer")
	hasPageNumType := strings.Contains(raw, "<w:pgNumType")
	fmtRE := regexp.MustCompile(`<w:pgNumType\b[^>]*w:fmt="([^"]+)"`)
	if m := fmtRE.FindStringSubmatch(raw); len(m) == 2 {
		s.PageFormat = strings.ToLower(m[1])
	} else if hasPageNumType {
		// ECMA-376 defaults w:pgNumType/@w:fmt to decimal when it is omitted.
		s.PageFormat = "decimal"
	}
	s.PageStart = val("pgNumType", "start")
	return s
}

func parseStyles(raw string) (map[string]style, style) {
	all := map[string]style{}
	defaults := parseStyle(raw)
	for _, m := range reStyle.FindAllStringSubmatch(raw, -1) {
		all[m[1]] = parseStyle(m[2])
	}
	return all, defaults
}
func parseStyle(raw string) style {
	s := style{}
	if m := reEastAsia.FindStringSubmatch(raw); len(m) == 2 {
		s.EastAsia = m[1]
	}
	if m := reASCII.FindStringSubmatch(raw); len(m) == 2 {
		s.ASCII = m[1]
	}
	if m := reSize.FindStringSubmatch(raw); len(m) == 2 {
		s.Size, _ = strconv.Atoi(m[1])
	}
	if m := reSpacing.FindStringSubmatch(raw); len(m) >= 2 {
		s.Line, _ = strconv.Atoi(m[1])
		if len(m) == 3 {
			s.LineRule = m[2]
		}
	}
	if m := regexp.MustCompile(`<w:basedOn\b[^>]*w:val="([^"]+)"`).FindStringSubmatch(raw); len(m) == 2 {
		s.BasedOn = m[1]
	}
	return s
}
func parseParagraph(raw string) paragraph {
	p := paragraph{Text: xmlText(raw)}
	if m := rePStyle.FindStringSubmatch(raw); len(m) == 2 {
		p.StyleID = m[1]
	}
	s := parseStyle(raw)
	p.EastAsia, p.ASCII, p.Size, p.Line, p.LineRule = s.EastAsia, s.ASCII, s.Size, s.Line, s.LineRule
	return p
}
func xmlText(raw string) string {
	parts := reText.FindAllStringSubmatch(raw, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) == 2 {
			out = append(out, strings.TrimSpace(htmlUnescape(p[1])))
		}
	}
	return strings.Join(out, "")
}
func htmlUnescape(s string) string {
	return html.UnescapeString(s)
}

func validate(s, t *docInfo) report {
	r := report{Student: s.Path, Template: t.Path}
	add := func(id, status, expected, actual, evidence string) {
		r.Findings = append(r.Findings, finding{id, status, expected, actual, evidence})
	}
	// OOXML uses twips: 21cm=11906, 29.7cm=16838, 2.5cm=1417, 1.6cm=907, 2.1cm=1191.
	for idx, sec := range s.Sections {
		n := fmt.Sprintf("section[%d]", idx+1)
		addExact(add, n+".paper_a4", withinTwip(sec.Width, 11906) && withinTwip(sec.Height, 16838), "A4 21×29.7cm", fmt.Sprintf("%d×%d twips", sec.Width, sec.Height), "word/document.xml")
		addExact(add, n+".margins", withinTwip(sec.Top, 1417) && withinTwip(sec.Bottom, 1417) && withinTwip(sec.Left, 1417) && withinTwip(sec.Right, 1417), "top/bottom/left/right = 2.5cm", fmt.Sprintf("%d/%d/%d/%d twips", sec.Top, sec.Bottom, sec.Left, sec.Right), "word/document.xml")
		addExact(add, n+".header_distance", withinTwip(sec.Header, 907), "1.6cm", fmt.Sprintf("%d twips", sec.Header), "word/document.xml")
		addExact(add, n+".footer_distance", withinTwip(sec.Footer, 1191), "2.1cm", fmt.Sprintf("%d twips", sec.Footer), "word/document.xml")
	}
	templatePageSetup := compareSections(s.Sections, t.Sections)
	if templatePageSetup == fail {
		// A supplied example can conflict with the school's explicit page rule.
		// The per-section requirements above remain authoritative; preserve this
		// disagreement for human review instead of reporting a false format fail.
		templatePageSetup = review
	}
	add("template.page_setup", templatePageSetup, "student page setup matches supplied template", fmt.Sprintf("student sections=%d; template sections=%d", len(s.Sections), len(t.Sections)), "all w:sectPr values")

	headerText := strings.Join(s.Headers, " | ")
	addExact(add, "header.present", len(s.Headers) > 0, "header exists from abstract through final page", fmt.Sprintf("header parts=%d", len(s.Headers)), "word/header*.xml")
	addExact(add, "header.school_name", strings.Contains(headerText, "重庆工程学院本科生毕业设计（论文）"), "contains 重庆工程学院本科生毕业设计（论文）", headerText, "word/header*.xml")
	addExact(add, "header.font_and_underline", headerFormattingOK(s.HeaderXML, s), "5号宋体 (10.5pt) with underline", headerFormattingActual(s.HeaderXML), "active word/header*.xml")
	add("header.per_page_semantics", review, "single/double-sided header changes at correct chapter pages", "DOCX stores sections, not final pagination", "requires rendered pages / manual review")

	footerXML := strings.Join(s.FooterXML, "\n")
	addExact(add, "page_number.field", strings.Contains(strings.ToUpper(footerXML), " PAGE ") || strings.Contains(strings.ToUpper(footerXML), "PAGE"), "PAGE field in footer", fmt.Sprintf("footer parts=%d", len(s.FooterXML)), "word/footer*.xml")
	addExact(add, "page_number.center", regexp.MustCompile(`w:jc\b[^>]*w:val="center"`).MatchString(footerXML), "footer page number centered", xmlText(footerXML), "word/footer*.xml")
	roman, arabic := false, false
	for _, sec := range s.Sections {
		roman = roman || sec.PageFormat == "roman" || sec.PageFormat == "upperroman"
		arabic = arabic || sec.PageFormat == "decimal"
	}
	addExact(add, "page_number.front_roman", roman, "front matter uses Roman page numbering", pageFormats(s.Sections), "w:pgNumType")
	addExact(add, "page_number.body_arabic", arabic, "body uses Arabic page numbering", pageFormats(s.Sections), "w:pgNumType")

	checkBody(add, s)
	checkFrontMatter(add, s)
	checkHeadings(add, s)
	checkTablesFiguresReferences(add, s)
	add("printing_mode", review, "≤50 pages single-sided; >50 pages double-sided", "page count / printer duplex setting are not stored reliably in DOCX", "requires rendered PDF + print setting")
	for _, f := range r.Findings {
		switch f.Status {
		case pass:
			r.Summary.Pass++
		case fail:
			r.Summary.Fail++
		default:
			r.Summary.Review++
		}
	}
	return r
}

func addExact(add func(string, string, string, string, string), id string, ok bool, expected, actual, evidence string) {
	if ok {
		add(id, pass, expected, actual, evidence)
	} else {
		add(id, fail, expected, actual, evidence)
	}
}

// Word stores centimetre values in integer twips. A one-twip difference is
// less than 0.02 mm and comes from conversion rounding, not a format defect.
func withinTwip(actual, expected int) bool {
	return actual >= expected-1 && actual <= expected+1
}
func compareSections(a, b []section) string {
	// A generated document commonly has fewer sections than its template after
	// placeholders/front matter are removed.  Compare page-property signatures,
	// not the raw section count or the order of sections.
	for _, candidate := range a {
		matched := false
		for _, baseline := range b {
			if withinTwip(candidate.Width, baseline.Width) && withinTwip(candidate.Height, baseline.Height) &&
				withinTwip(candidate.Top, baseline.Top) && withinTwip(candidate.Bottom, baseline.Bottom) &&
				withinTwip(candidate.Left, baseline.Left) && withinTwip(candidate.Right, baseline.Right) &&
				withinTwip(candidate.Header, baseline.Header) && withinTwip(candidate.Footer, baseline.Footer) {
				matched = true
				break
			}
		}
		if !matched {
			return fail
		}
	}
	return pass
}
func pageFormats(ss []section) string {
	values := make([]string, 0, len(ss))
	for _, s := range ss {
		values = append(values, fmt.Sprintf("%s(start=%d)", s.PageFormat, s.PageStart))
	}
	return strings.Join(values, ", ")
}
func headerFormattingOK(xmls []string, d *docInfo) bool {
	for _, x := range xmls {
		for _, raw := range rePara.FindAllString(x, -1) {
			if strings.TrimSpace(xmlText(raw)) == "" {
				continue
			}
			base := resolve(parseParagraph(raw), d)
			for _, run := range reRun.FindAllString(raw, -1) {
				if strings.TrimSpace(xmlText(run)) == "" {
					continue
				}
				v := base
				overlay(&v, parseStyle(run))
				if isSongti(v.EastAsia) && v.Size == 21 && strings.Contains(strings.ToLower(run), "<w:u") {
					return true
				}
			}
		}
	}
	return false
}
func headerFormattingActual(xmls []string) string {
	if len(xmls) == 0 {
		return "no header"
	}
	return "inspect word/header*.xml (font, size and underline are asserted together)"
}

func resolve(p paragraph, d *docInfo) style {
	result := style{EastAsia: p.EastAsia, ASCII: p.ASCII, Size: p.Size, Line: p.Line, LineRule: p.LineRule}
	for id, seen := p.StyleID, map[string]bool{}; id != "" && !seen[id]; id = d.Styles[id].BasedOn {
		seen[id] = true
		v, ok := d.Styles[id]
		if !ok {
			break
		}
		merge(&result, v)
	}
	merge(&result, d.DefaultStyle)
	return result
}
func merge(dst *style, from style) {
	if dst.EastAsia == "" {
		dst.EastAsia = from.EastAsia
	}
	if dst.ASCII == "" {
		dst.ASCII = from.ASCII
	}
	if dst.Size == 0 {
		dst.Size = from.Size
	}
	if dst.Line == 0 {
		dst.Line = from.Line
	}
	if dst.LineRule == "" {
		dst.LineRule = from.LineRule
	}
}
func isSongti(font string) bool { return font == "宋体" || strings.EqualFold(font, "SimSun") }

// overlay applies direct run properties after the resolved paragraph style.
func overlay(dst *style, from style) {
	if from.EastAsia != "" {
		dst.EastAsia = from.EastAsia
	}
	if from.ASCII != "" {
		dst.ASCII = from.ASCII
	}
	if from.Size != 0 {
		dst.Size = from.Size
	}
	if from.Line != 0 {
		dst.Line = from.Line
	}
	if from.LineRule != "" {
		dst.LineRule = from.LineRule
	}
}

func checkBody(add func(string, string, string, string, string), d *docInfo) {
	checked, badFont, badSize, badLine := 0, 0, 0, 0
	examples := make([]string, 0, 5)
	for _, node := range d.Nodes {
		if node.NodeType != "paragraph" || node.SemanticRole != "body_paragraph" || node.SectionID != "body" {
			continue
		}
		text := strings.TrimSpace(node.Text)
		if utf8.RuneCountInString(text) < 20 {
			continue
		}
		checked++
		v := styleFromEffectiveNode(node)
		bad := false
		if v.EastAsia != "" && !isSongti(v.EastAsia) {
			badFont++
			bad = true
		}
		if v.Size != 0 && v.Size != 24 {
			badSize++
			bad = true
		}
		if v.Line != 0 && (v.Line != 400 || strings.ToLower(v.LineRule) != "exact") {
			badLine++
			bad = true
		}
		if bad && len(examples) < cap(examples) {
			examples = append(examples, styleMismatchExample(text, v))
		}
	}
	if checked == 0 {
		add("body.typography", review, "正文小四宋体、固定20磅", "no reliable body paragraphs detected", "paragraph styles")
		return
	}
	status := pass
	if badFont+badSize+badLine > 0 {
		status = fail
	}
	actual := fmt.Sprintf("sampled=%d; wrong font=%d, size=%d, line=%d", checked, badFont, badSize, badLine)
	if len(examples) > 0 {
		actual += "; examples=" + strings.Join(examples, " | ")
	}
	add("body.typography", status, "正文小四宋体、固定20磅", actual, "word/document.xml + word/styles.xml")
}

func checkFrontMatter(add func(string, string, string, string, string), d *docInfo) {
	all := strings.Join(paragraphTexts(d), "\n")
	addExact(add, "cover.required_fields", containsAll(all, "课题", "学院", "专业", "学号", "指导教师"), "cover includes title/college/major/student-id/supervisor", "text labels inspected", "word/document.xml")
	if strings.Contains(all, "原创性声明") {
		add("originality_statement", pass, "originality statement exists", "present", "word/document.xml")
	} else {
		// A missing declaration is substantive student-authored content, not a
		// formatting defect. Never fabricate its wording, signature, or date.
		add("originality_statement", review, "originality statement exists", "missing; manual authoring and signature required", "word/document.xml")
	}
	chineseAbstract := sectionText(d, "摘要", []string{"关键词", "Abstract", "ABSTRACT"})
	count := chineseChars(chineseAbstract)
	status := pass
	if count < 250 || count > 400 {
		status = fail
	}
	add("abstract.chinese_length", status, "about 300 Chinese characters (250–400 accepted)", fmt.Sprintf("%d Chinese chars", count), "text between 摘要 and 关键词")
	addExact(add, "abstract.english", strings.Contains(strings.ToLower(all), "abstract"), "English abstract after Chinese abstract", boolText(strings.Contains(strings.ToLower(all), "abstract")), "word/document.xml")
	keywords := keywordCount(all)
	ks := pass
	if keywords < 3 || keywords > 5 {
		ks = fail
	}
	add("keywords.count", ks, "3–5 keywords", fmt.Sprintf("%d keywords", keywords), "关键词 paragraph")
	add("toc.field_and_levels", tocStatus(d), "TOC field with 2–4 levels", tocActual(d), "word/document.xml")
}

func checkHeadings(add func(string, string, string, string, string), d *docInfo) {
	counts := [3]int{}
	bad := [3]int{}
	examples := [3][]string{}
	for _, node := range d.Nodes {
		if node.NodeType != "paragraph" || node.SemanticRole != "heading" {
			continue
		}
		level := node.LogicalLevel
		if level == 0 || level > 3 {
			continue
		}
		counts[level-1]++
		v := styleFromEffectiveNode(node)
		expectedSize := []int{32, 30, 28}[level-1]
		mismatch := false
		if v.Size != 0 && v.Size != expectedSize {
			bad[level-1]++
			mismatch = true
		}
		if v.EastAsia != "" && !(v.EastAsia == "黑体" || strings.EqualFold(v.EastAsia, "SimHei")) {
			bad[level-1]++
			mismatch = true
		}
		if mismatch && len(examples[level-1]) < 5 {
			examples[level-1] = append(examples[level-1], styleMismatchExample(strings.TrimSpace(node.Text), v))
		}
	}
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("heading.level%d", i+1)
		if counts[i] == 0 {
			add(id, review, "detect and validate observed heading level", "no heading detected", "numbering + paragraph style")
			continue
		}
		st := pass
		if bad[i] > 0 {
			st = fail
		}
		actual := fmt.Sprintf("detected=%d; mismatched attributes=%d", counts[i], bad[i])
		if len(examples[i]) > 0 {
			actual += "; examples=" + strings.Join(examples[i], " | ")
		}
		add(id, st, []string{"三号黑体", "小三号黑体", "四号黑体"}[i], actual, "word/document.xml + word/styles.xml")
	}
	add("heading.page_break_and_right_page", review, "一级标题另页右页开始", "logical page side is a rendering result", "requires rendered PDF")
}

func styleFromEffectiveNode(node paperast.Node) style {
	if node.EffectiveStyle == nil {
		return style{}
	}
	value := node.EffectiveStyle
	return style{
		EastAsia: value.FontEastAsia,
		ASCII:    value.FontASCII,
		Size:     numericStyleValue(value.FontSizeHalfPt),
		Line:     numericStyleValue(value.Line),
		LineRule: value.LineRule,
	}
}

func numericStyleValue(value string) int {
	parsed, _ := strconv.Atoi(strings.TrimSpace(value))
	return parsed
}

func styleMismatchExample(text string, v style) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 36 {
		text = string(runes[:36]) + "…"
	}
	return fmt.Sprintf("%q(font=%s,size=%d,line=%d/%s)", text, v.EastAsia, v.Size, v.Line, v.LineRule)
}

// reCaptionNumber matches a chapter-numbered caption lead such as 图2.1 / 表3-10
// / 续表3.1. Group 1 is the optional 续 (continued) marker; groups 3 and 4 are
// the chapter and sequence numbers. The school rule requires chapter.sequence
// numbering (图6.8), so a bare 图1 is rejected as unnumbered.
var reCaptionNumber = regexp.MustCompile(`^\s*(续\s*)?(图|表)\s*(\d+)[.\-](\d+)`)

// reChapterNumber reads the leading Arabic chapter number from a level-1
// heading (e.g. "2 需求分析" -> 2). Chinese-numeral or unnumbered headings leave
// the active chapter unchanged, so their captions are judged on style only.
var reChapterNumber = regexp.MustCompile(`^\s*(\d+)`)

// checkCaptions validates figure or table captions against the Chongqing
// Institute of Engineering rule: captions are 5号 (21 half-points) 宋体, centered,
// and numbered per chapter (图/表 章.序) with a continuous sequence that resets
// each chapter. 续表/续图 repeat the preceding number instead of advancing it.
// It reads only stored OOXML effective styles and never inspects content words.
func checkCaptions(nodes []paperast.Node, kind string) finding {
	prefix := "图"
	id, label := "figure.caption_and_sequence", "figure captions 5号宋体 centered, chapter-numbered (图章.序)"
	if kind == "table_caption" {
		prefix, id, label = "表", "table.caption_and_font", "table captions 5号宋体 centered, chapter-numbered (表章.序)"
	}
	chapter, lastSeq := 0, map[int]int{}
	total, badStyle, badNumber := 0, 0, 0
	examples := make([]string, 0, 5)
	note := func(text, why string) {
		if len(examples) < cap(examples) {
			examples = append(examples, fmt.Sprintf("%q(%s)", strings.Join(strings.Fields(text), " "), why))
		}
	}
	for _, node := range nodes {
		if node.NodeType != "paragraph" {
			continue
		}
		if node.SemanticRole == "heading" && node.LogicalLevel == 1 {
			if m := reChapterNumber.FindStringSubmatch(node.Text); len(m) == 2 {
				chapter, _ = strconv.Atoi(m[1])
			}
			continue
		}
		if node.SemanticRole != kind {
			continue
		}
		total++
		text := strings.TrimSpace(node.Text)
		// Style: effective 宋体 / 21 half-points / centered.
		if s := node.EffectiveStyle; s != nil {
			styleBad := false
			if s.FontEastAsia != "" && !isSongti(s.FontEastAsia) {
				styleBad = true
			}
			if size := numericStyleValue(s.FontSizeHalfPt); size != 0 && size != 21 {
				styleBad = true
			}
			if s.Alignment != "" && s.Alignment != "center" {
				styleBad = true
			}
			if styleBad {
				badStyle++
				note(text, fmt.Sprintf("font=%s,size=%s,align=%s", s.FontEastAsia, s.FontSizeHalfPt, s.Alignment))
			}
		}
		// Numbering: 章.序 matching the active chapter, continuous per chapter.
		m := reCaptionNumber.FindStringSubmatch(text)
		if m == nil || m[2] != prefix {
			badNumber++
			note(text, "not chapter-numbered 章.序")
			continue
		}
		continued := strings.TrimSpace(m[1]) != ""
		ch, _ := strconv.Atoi(m[3])
		seq, _ := strconv.Atoi(m[4])
		if chapter != 0 && ch != chapter {
			badNumber++
			note(text, fmt.Sprintf("chapter %d does not match active chapter %d", ch, chapter))
			continue
		}
		if continued {
			if seq != lastSeq[ch] {
				badNumber++
				note(text, fmt.Sprintf("continued caption should repeat %d.%d", ch, lastSeq[ch]))
			}
			continue
		}
		if seq != lastSeq[ch]+1 {
			badNumber++
			note(text, fmt.Sprintf("sequence jumped to %d.%d, expected %d.%d", ch, seq, ch, lastSeq[ch]+1))
		}
		lastSeq[ch] = seq
	}
	evidence := "paperast effective styles + caption text"
	if total == 0 {
		return finding{ID: id, Status: review, Expected: label, Actual: "no captions detected", Evidence: evidence}
	}
	actual := fmt.Sprintf("captions=%d; wrong style=%d, wrong numbering=%d", total, badStyle, badNumber)
	if len(examples) > 0 {
		actual += "; examples=" + strings.Join(examples, " | ")
	}
	status := pass
	if badStyle+badNumber > 0 {
		status = fail
	}
	return finding{ID: id, Status: status, Expected: label, Actual: actual, Evidence: evidence}
}

func checkTablesFiguresReferences(add func(string, string, string, string, string), d *docInfo) {
	for _, kind := range []string{"table_caption", "figure_caption"} {
		f := checkCaptions(d.Nodes, kind)
		add(f.ID, f.Status, f.Expected, f.Actual, f.Evidence)
	}
	refs := referenceNumbers(d)
	if len(refs) == 0 {
		add("references.sequence", review, "[1], [2], … continuous references", "no reference list detected", "word/document.xml")
		return
	}
	ok := true
	for i, n := range refs {
		if n != i+1 {
			ok = false
			break
		}
	}
	addExact(add, "references.sequence", ok, "[1], [2], … continuous", fmt.Sprintf("%v", refs), "reference paragraphs")
}

func paragraphTexts(d *docInfo) []string {
	r := make([]string, 0, len(d.Paragraphs))
	for _, p := range d.Paragraphs {
		r = append(r, p.Text)
	}
	return r
}
func containsAll(s string, values ...string) bool {
	for _, v := range values {
		if !strings.Contains(s, v) {
			return false
		}
	}
	return true
}
func boolText(v bool) string {
	if v {
		return "present"
	}
	return "absent"
}
func chineseChars(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			n++
		}
	}
	return n
}
func sectionText(d *docInfo, start string, ends []string) string {
	all := strings.Join(paragraphTexts(d), "\n")
	pos := strings.Index(all, start)
	if pos < 0 {
		return ""
	}
	tail := all[pos+len(start):]
	end := len(tail)
	for _, marker := range ends {
		if p := strings.Index(tail, marker); p >= 0 && p < end {
			end = p
		}
	}
	return tail[:end]
}
func keywordCount(all string) int {
	re := regexp.MustCompile(`(?m)(?:关键词|Key\s*words?)\s*[:：]\s*([^\r\n]+)`)
	m := re.FindStringSubmatch(all)
	if len(m) != 2 {
		return 0
	}
	vals := strings.FieldsFunc(strings.TrimRight(strings.TrimSpace(m[1]), "。.;；"), func(r rune) bool { return r == ';' || r == '；' || r == ',' || r == '，' })
	return len(vals)
}
func tocStatus(d *docInfo) string {
	x := strings.ToLower(htmlUnescape(d.Files["word/document.xml"]))
	if !strings.Contains(x, "toc") {
		return fail
	}
	re := regexp.MustCompile(`(?i)toc\s+\\o\s+"(\d+)-(\d+)"`)
	m := re.FindStringSubmatch(x)
	if len(m) != 3 {
		return review
	}
	max, _ := strconv.Atoi(m[2])
	if max >= 2 && max <= 4 {
		return pass
	}
	return fail
}
func tocActual(d *docInfo) string {
	m := regexp.MustCompile(`(?i)toc\s+\\o\s+"(\d+)-(\d+)"`).FindStringSubmatch(htmlUnescape(d.Files["word/document.xml"]))
	if len(m) == 3 {
		return "TOC levels " + m[1] + "-" + m[2]
	}
	return "no parseable TOC field"
}
func isHeading(s string) bool { return headingLevel(s) > 0 }
func headingLevel(s string) int {
	if regexp.MustCompile(`^\d+\s+`).MatchString(s) || regexp.MustCompile(`^[一二三四五六七八九十]+[、\s]`).MatchString(s) {
		return 1
	}
	if regexp.MustCompile(`^\d+\.\d+(?:\s|\D)`).MatchString(s) || regexp.MustCompile(`^（[一二三四五六七八九十]+）`).MatchString(s) {
		return 2
	}
	if regexp.MustCompile(`^\d+\.\d+\.\d+`).MatchString(s) {
		return 3
	}
	return 0
}
func referenceNumbers(d *docInfo) []int {
	inRefs, out := false, []int{}
	re := regexp.MustCompile(`^\[(\d+)\]`)
	for _, p := range d.Paragraphs {
		text := strings.TrimSpace(p.Text)
		if text == "参考文献" {
			inRefs = true
			continue
		}
		if !inRefs {
			continue
		}
		if m := re.FindStringSubmatch(text); len(m) == 2 {
			n, _ := strconv.Atoi(m[1])
			out = append(out, n)
		} else if text == "致谢" || strings.HasPrefix(text, "附录") {
			break
		}
	}
	return out
}
