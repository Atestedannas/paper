package paperparse

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

type Parser struct{}

func NewParser() *Parser {
	return &Parser{}
}

func (p *Parser) Parse(ctx context.Context, docPath string) (*ParsedPaper, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(docPath) == "" {
		return nil, errors.New("docPath is empty")
	}

	pkg, err := ooxmlpkg.Open(docPath)
	if err != nil {
		return nil, fmt.Errorf("open docx: %w", err)
	}

	documentXML, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, errors.New("word/document.xml not found")
	}

	elements, err := extractBodyElements(ctx, documentXML)
	if err != nil {
		return nil, err
	}

	styleLevels := headingStyleLevels(pkg)
	paper := parseElementsWithStyles(elements, styleLevels)
	for key, value := range extractCoverFieldsFromTables(ctx, documentXML) {
		if _, exists := paper.CoverFields[key]; !exists {
			paper.CoverFields[key] = value
		}
		if canonical := canonicalCoverFieldKey(key); canonical != "" {
			if _, exists := paper.CoverFields[canonical]; !exists {
				paper.CoverFields[canonical] = value
			}
		}
	}
	return paper, nil
}

type section int

const (
	sectionCover section = iota
	sectionAbstractCN
	sectionKeywordsCN
	sectionAbstractEN
	sectionKeywordsEN
	sectionTOC
	sectionBody
	sectionReferences
	sectionAcknowledgements
)

var (
	coverYearPattern = regexp.MustCompile(`(20\d{2})\s*届`)
	coverDatePattern = regexp.MustCompile(`^(20\d{2})\s*年\s*(\d{1,2})?\s*月?(?:\s*(\d{1,2})\s*日?)?$`)
)

var headingPattern = regexp.MustCompile(`^(\d+(?:\.\d+){0,3})(?:\.)?[\s　]+(.+)$`)
var chineseChapterHeadingPattern = regexp.MustCompile(`^第[一二三四五六七八九十百千万零〇两\d]+章\s*(.*)$`)
var chineseSectionHeadingPattern = regexp.MustCompile(`^第[一二三四五六七八九十百千万零〇两\d]+节\s*(.*)$`)
var chineseListHeadingPattern = regexp.MustCompile(`^[一二三四五六七八九十百]+[、．.]\s*(.+)$`)
var chineseParenthesizedHeadingPattern = regexp.MustCompile(`^（[一二三四五六七八九十]+）\s*(.+)$`)
var parenthesizedHeadingPattern = regexp.MustCompile(`^（\d+）\s*(.+)$`)
var appendixHeadingPattern = regexp.MustCompile(`^附录[A-Za-z0-9]+(?:\s+(.+))?$`)
var paragraphStylePattern = regexp.MustCompile(`<w:pStyle\b[^>]*\bw:val="([^"]+)"`)
var paragraphOutlinePattern = regexp.MustCompile(`<w:outlineLvl\b[^>]*\bw:val="(\d+)"`)
var compactHeadingPattern = regexp.MustCompile(`^(\d+\.\d+(?:\.\d+){0,2})(?:\.)?([^\d\s].+)$`)
var tocFieldInstructionPattern = regexp.MustCompile(`(?is)<w:instrText\b[^>]*>[^<]*\bTOC(?:\s|\\)`)
var tocPageNumberPattern = regexp.MustCompile(`(?:\t|[.．·…]{2,})?.*(?:\t|[.．·…]{2,}|\s)(?:[ivxlcdm]+|\d+)\s*$`)
var bodyElementPattern = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
var ooxmlTextElementPattern = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
var ooxmlTagPattern = regexp.MustCompile(`(?s)<[^>]+>`)
var rejectedReviewMarkupPattern = regexp.MustCompile(`(?s)<w:(?:del|moveFrom)\b[^>]*>.*?</w:(?:del|moveFrom)>`)

type bodyElement struct {
	kind string
	text string
	xml  string
}

func parseParagraphs(paragraphs []string) *ParsedPaper {
	elements := make([]bodyElement, 0, len(paragraphs))
	for _, paragraph := range paragraphs {
		elements = append(elements, bodyElement{kind: "p", text: paragraph})
	}
	return parseElements(elements)
}

func parseElements(elements []bodyElement) *ParsedPaper {
	return parseElementsWithStyles(elements, nil)
}

func parseElementsWithStyles(elements []bodyElement, styleLevels map[string]int) *ParsedPaper {
	paper := &ParsedPaper{
		CoverFields: make(map[string]string),
	}
	current := sectionCover
	pendingPageBoundary := false

	for _, element := range elements {
		text := strings.TrimSpace(element.text)
		hasPageBoundary := paragraphStartsNewPage(element.xml)
		hasTOCField := tocFieldInstructionPattern.MatchString(element.xml)
		if text == "" {
			if current == sectionTOC && hasPageBoundary {
				pendingPageBoundary = true
			}
			if hasTOCField {
				paper.HasTOC = true
				current = sectionTOC
			}
			// 保留正文区纯图片、纯公式、绘图或域代码段落的原生 XML，防止被当作空行过滤丢弃
			if current == sectionBody && element.xml != "" &&
				(strings.Contains(element.xml, "<w:drawing") ||
					strings.Contains(element.xml, "<w:pict") ||
					strings.Contains(element.xml, "<mc:AlternateContent") ||
					strings.Contains(element.xml, "<m:oMath") ||
					strings.Contains(element.xml, "<w:fldChar")) {
				appendContentBlockWithXML(paper, "body", 0, "", element.xml)
			}
			continue
		}
		startsNewPage := pendingPageBoundary || hasPageBoundary
		pendingPageBoundary = false

		if isTOCTitle(text) || hasTOCField || isTOCParagraph(element.xml) {
			paper.HasTOC = true
			current = sectionTOC
			continue
		}
		if current == sectionTOC {
			if isTOCParagraph(element.xml) || looksLikeTOCEntry(text) {
				continue
			}
			heading, isHeading := parseHeading(text)
			if !isHeading {
				if level := paragraphHeadingLevel(element.xml, styleLevels); level > 0 {
					heading = Heading{Level: level, Text: text}
					isHeading = true
				}
			}
			if !startsNewPage && (!isHeading || heading.Level != 1) {
				continue
			}
			current = sectionBody
		}
		if element.kind == "tbl" {
			if current == sectionBody {
				appendContentBlockWithXML(paper, "table", 0, text, element.xml)
			}
			continue
		}

		if isDeclarationLine(text) {
			if current == sectionCover || current == sectionTOC || len(paper.Body) == 0 {
				paper.HasDeclaration = true
				continue
			}
		}
		if current == sectionCover && strings.Contains(text, "授权") && (strings.Contains(text, "本人完全了解") || strings.Contains(text, "本人声明") || strings.Contains(text, "版权")) {
			paper.HasDeclaration = true
			continue
		}

		if content, ok := splitSectionMarkerFold(text, "中文摘要", "摘要"); ok {
			current = sectionAbstractCN
			appendContentBlock(paper, "section_label", 0, text)
			if content != "" {
				paper.AbstractCN = append(paper.AbstractCN, content)
			}
			continue
		}
		if content, ok := splitSectionMarkerFold(text, "关键词"); ok {
			appendContentBlock(paper, "section_label", 0, text)
			if content == "" {
				current = sectionKeywordsCN
			} else {
				paper.KeywordsCN = parseKeywords(content)
				current = sectionAbstractEN
			}
			continue
		}
		if current != sectionBody && current != sectionReferences && current != sectionAcknowledgements {
			if content, ok := splitSectionMarkerFold(text, "abstract"); ok {
				current = sectionAbstractEN
				appendContentBlock(paper, "section_label", 0, text)
				if content != "" {
					paper.AbstractEN = append(paper.AbstractEN, content)
				}
				continue
			}
			if content, ok := splitSectionMarkerFold(text, "keywords", "key words"); ok {
				appendContentBlock(paper, "section_label", 0, text)
				if content == "" {
					current = sectionKeywordsEN
				} else {
					paper.KeywordsEN = parseKeywords(content)
					current = sectionBody
				}
				continue
			}
		}
		if content, ok := splitSectionMarker(text, "参考文献"); ok {
			current = sectionReferences
			appendContentBlock(paper, "section_label", 0, text)
			if content != "" {
				paper.References = append(paper.References, content)
			}
			continue
		}
		if content, ok := splitSectionMarker(text, "致谢"); ok {
			current = sectionAcknowledgements
			appendContentBlock(paper, "section_label", 0, text)
			if content != "" {
				paper.Acknowledgements = append(paper.Acknowledgements, content)
			}
			continue
		}

		if current != sectionReferences && current != sectionAcknowledgements {
			heading, ok := parseHeading(text)
			if !ok {
				if level := paragraphHeadingLevel(element.xml, styleLevels); level > 0 {
					heading = Heading{Level: level, Text: text}
					ok = true
				}
			}
			if ok {
				paper.Headings = append(paper.Headings, heading)
				appendContentBlockWithXML(paper, "heading", heading.Level, text, element.xml)
				current = sectionBody
				continue
			}
		}

		switch current {
		case sectionCover:
			if key, value, ok := parseCoverField(text); ok {
				paper.CoverFields[key] = value
				if canonical := canonicalCoverFieldKey(key); canonical != "" {
					if _, exists := paper.CoverFields[canonical]; !exists {
						paper.CoverFields[canonical] = value
					}
				}
				continue
			}
			captureLooseCoverLine(paper.CoverFields, text)
			continue
		case sectionAbstractCN:
			paper.AbstractCN = append(paper.AbstractCN, text)
			appendContentBlock(paper, "abstract_cn", 0, text)
		case sectionKeywordsCN:
			paper.KeywordsCN = parseKeywords(text)
			appendContentBlock(paper, "keywords_cn", 0, text)
			current = sectionAbstractEN
		case sectionAbstractEN:
			// 如果在中文关键词之后没有英文摘要直接进入了正文或无英摘内容，保持合理收集
			paper.AbstractEN = append(paper.AbstractEN, text)
			appendContentBlock(paper, "abstract_en", 0, text)
		case sectionKeywordsEN:
			paper.KeywordsEN = parseKeywords(text)
			appendContentBlock(paper, "keywords_en", 0, text)
			current = sectionBody
		case sectionReferences:
			paper.References = append(paper.References, text)
			appendContentBlock(paper, "references", 0, text)
		case sectionAcknowledgements:
			paper.Acknowledgements = append(paper.Acknowledgements, text)
			appendContentBlock(paper, "acknowledgement", 0, text)
		default:
			paper.Body = append(paper.Body, text)
			appendContentBlockWithXML(paper, "body", 0, text, element.xml)
		}
	}

	return paper
}

type wordStyle struct {
	name     string
	basedOn  string
	outline  int
	hasLevel bool
}

func headingStyleLevels(pkg *ooxmlpkg.DocxPackage) map[string]int {
	content, ok := pkg.Get("word/styles.xml")
	if !ok {
		return nil
	}
	styles := parseWordStyles(content)
	levels := make(map[string]int, len(styles))
	var resolve func(string, map[string]bool, int) int
	resolve = func(id string, seen map[string]bool, depth int) int {
		if depth > 64 {
			return 0
		}
		if level := levels[id]; level > 0 {
			return level
		}
		if seen[id] {
			return 0
		}
		seen[id] = true
		style, ok := styles[id]
		if !ok {
			return headingLevelFromName(id)
		}
		level := 0
		if style.hasLevel {
			level = style.outline + 1
		}
		if level == 0 {
			level = headingLevelFromName(style.name)
		}
		if level == 0 {
			level = headingLevelFromName(id)
		}
		if level == 0 && style.basedOn != "" {
			level = resolve(style.basedOn, seen, depth+1)
		}
		if level >= 1 && level <= 9 {
			levels[id] = level
			return level
		}
		return 0
	}
	for id := range styles {
		resolve(id, map[string]bool{}, 0)
	}
	return levels
}

func parseWordStyles(content []byte) map[string]wordStyle {
	styles := make(map[string]wordStyle)
	decoder := xml.NewDecoder(bytes.NewReader(content))
	var current wordStyle
	styleID := ""
	insideStyle := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return styles
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "style":
				insideStyle = true
				current = wordStyle{}
				styleID = xmlAttr(value.Attr, "styleId")
			case "name":
				if insideStyle {
					current.name = xmlAttr(value.Attr, "val")
				}
			case "basedOn":
				if insideStyle {
					current.basedOn = xmlAttr(value.Attr, "val")
				}
			case "outlineLvl":
				if insideStyle {
					if outline, parseErr := strconv.Atoi(xmlAttr(value.Attr, "val")); parseErr == nil && outline >= 0 && outline <= 8 {
						current.outline = outline
						current.hasLevel = true
					}
				}
			}
		case xml.EndElement:
			if value.Name.Local == "style" {
				if styleID != "" {
					styles[styleID] = current
				}
				insideStyle = false
				styleID = ""
			}
		}
	}
	return styles
}

func xmlAttr(attrs []xml.Attr, name string) string {
	for _, attr := range attrs {
		if attr.Name.Local == name {
			return strings.TrimSpace(attr.Value)
		}
	}
	return ""
}

func paragraphHeadingLevel(paragraphXML string, styleLevels map[string]int) int {
	if match := paragraphOutlinePattern.FindStringSubmatch(paragraphXML); len(match) == 2 {
		if outline, err := strconv.Atoi(match[1]); err == nil && outline >= 0 && outline <= 8 {
			return outline + 1
		}
	}
	match := paragraphStylePattern.FindStringSubmatch(paragraphXML)
	if len(match) != 2 {
		return 0
	}
	if level := styleLevels[match[1]]; level > 0 {
		return level
	}
	return headingLevelFromName(match[1])
}

func isTOCTitle(text string) bool {
	compact := strings.NewReplacer(" ", "", "\t", "", "\u00a0", "", "\u3000", "").Replace(strings.TrimSpace(text))
	return compact == "目录" || strings.EqualFold(compact, "tableofcontents")
}

func isTOCParagraph(paragraphXML string) bool {
	match := paragraphStylePattern.FindStringSubmatch(paragraphXML)
	if len(match) != 2 {
		return false
	}
	styleID := strings.ToLower(strings.NewReplacer(" ", "", "_", "", "-", "").Replace(match[1]))
	if styleID == "tocheading" {
		return true
	}
	if !strings.HasPrefix(styleID, "toc") {
		return false
	}
	level, err := strconv.Atoi(strings.TrimPrefix(styleID, "toc"))
	return err == nil && level >= 1 && level <= 9
}

func paragraphStartsNewPage(paragraphXML string) bool {
	for _, marker := range []string{
		"<w:pageBreakBefore",
		`<w:br w:type="page"`,
		"<w:lastRenderedPageBreak",
		"<w:sectPr",
	} {
		if strings.Contains(paragraphXML, marker) {
			return true
		}
	}
	return false
}

func looksLikeTOCEntry(text string) bool {
	return tocPageNumberPattern.MatchString(strings.TrimSpace(text))
}

func headingLevelFromName(name string) int {
	normalized := strings.ToLower(strings.TrimSpace(name))
	normalized = strings.NewReplacer(" ", "", "_", "", "-", "").Replace(normalized)
	chineseLevels := []string{"一", "二", "三", "四", "五", "六", "七", "八", "九"}
	for level := 1; level <= 9; level++ {
		if normalized == "heading"+strconv.Itoa(level) ||
			normalized == "标题"+strconv.Itoa(level) ||
			normalized == "标题"+chineseLevels[level-1] {
			return level
		}
	}
	return 0
}

func appendContentBlock(paper *ParsedPaper, kind string, level int, text string) {
	appendContentBlockWithXML(paper, kind, level, text, "")
}

func hasLosslessParagraphXML(trimmedXML string) bool {
	if trimmedXML == "" {
		return false
	}
	for _, marker := range []string{
		"<w:tbl", "<w:drawing", "<w:pict", "<mc:AlternateContent",
		"<m:oMath", "<w:fldChar", "<w:instrText",
		"<w:footnoteReference", "<w:endnoteReference",
		"<w:bookmarkStart", "<w:hyperlink", "<w:numPr",
	} {
		if strings.Contains(trimmedXML, marker) {
			return true
		}
	}
	return false
}

func appendContentBlockWithXML(paper *ParsedPaper, kind string, level int, text string, rawXML string) {
	text = strings.TrimSpace(text)
	trimmedXML := strings.TrimSpace(rawXML)
	lossless := hasLosslessParagraphXML(trimmedXML)
	if text == "" && !lossless {
		return
	}
	// 仅表格或包含图片/公式/脚注/书签/编号/超链接/域的无损段落才保留原生 XML，纯文本段落保持 XML 为空以兼容既有语义断言。
	storedXML := ""
	if kind == "table" || lossless {
		storedXML = trimmedXML
	}
	paper.ContentBlocks = append(paper.ContentBlocks, ContentBlock{Kind: kind, Level: level, Text: text, XML: storedXML})
}

func extractBodyElements(ctx context.Context, content []byte) ([]bodyElement, error) {
	bodyXML := string(content)
	start := strings.Index(bodyXML, "<w:body")
	if start < 0 {
		return nil, errors.New("word/document.xml body not found")
	}
	openEnd := strings.Index(bodyXML[start:], ">")
	if openEnd < 0 {
		return nil, errors.New("word/document.xml body start is malformed")
	}
	bodyStart := start + openEnd + 1
	bodyEnd := strings.LastIndex(bodyXML, "</w:body>")
	if bodyEnd < bodyStart {
		return nil, errors.New("word/document.xml body end not found")
	}

	var elements []bodyElement
	for _, match := range bodyElementPattern.FindAllString(bodyXML[bodyStart:bodyEnd], -1) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, err := textFromOOXMLFragment([]byte(match))
		if err != nil {
			text = looseTextFromOOXMLFragment(match)
		}
		kind := "p"
		if strings.HasPrefix(match, "<w:tbl") {
			kind = "tbl"
		}
		elements = append(elements, bodyElement{
			kind: kind,
			text: strings.TrimSpace(text),
			xml:  match,
		})
	}
	return elements, nil
}

func looseTextFromOOXMLFragment(fragment string) string {
	fragment = rejectedReviewMarkupPattern.ReplaceAllString(fragment, "")
	texts := ooxmlTextElementPattern.FindAllStringSubmatch(fragment, -1)
	var builder strings.Builder
	for _, text := range texts {
		if len(text) < 2 {
			continue
		}
		builder.WriteString(ooxmlTagPattern.ReplaceAllString(text[1], ""))
	}
	return html.UnescapeString(builder.String())
}

func textFromOOXMLFragment(content []byte) (string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(content))
	var builder strings.Builder
	inText := false
	rejectedDepth := 0

	for {
		token, err := decoder.Token()
		if err == nil {
			switch value := token.(type) {
			case xml.StartElement:
				switch value.Name.Local {
				case "del", "moveFrom":
					rejectedDepth++
				case "t":
					if rejectedDepth == 0 {
						inText = true
					}
				case "tab":
					if rejectedDepth == 0 {
						builder.WriteByte('\t')
					}
				case "br":
					if rejectedDepth == 0 {
						builder.WriteByte('\n')
					}
				}
			case xml.EndElement:
				if (value.Name.Local == "del" || value.Name.Local == "moveFrom") && rejectedDepth > 0 {
					rejectedDepth--
					inText = false
				} else if value.Name.Local == "t" {
					inText = false
				}
			case xml.CharData:
				if inText && rejectedDepth == 0 {
					builder.Write([]byte(value))
				}
			}
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		return "", fmt.Errorf("parse OOXML fragment: %w", err)
	}
	return builder.String(), nil
}

func extractParagraphs(ctx context.Context, content []byte) ([]string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(content))
	var paragraphs []string
	var builder strings.Builder
	inParagraph := false
	inText := false

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		token, err := decoder.Token()
		if err == nil {
			switch value := token.(type) {
			case xml.StartElement:
				switch value.Name.Local {
				case "p":
					inParagraph = true
					builder.Reset()
				case "t":
					if inParagraph {
						inText = true
					}
				case "tab":
					if inParagraph {
						builder.WriteByte('\t')
					}
				case "br":
					if inParagraph {
						builder.WriteByte('\n')
					}
				}
			case xml.EndElement:
				switch value.Name.Local {
				case "p":
					if inParagraph {
						paragraphs = append(paragraphs, strings.TrimSpace(builder.String()))
					}
					inParagraph = false
					inText = false
				case "t":
					inText = false
				}
			case xml.CharData:
				if inParagraph && inText {
					builder.Write([]byte(value))
				}
			}
			continue
		}
		if errors.Is(err, io.EOF) {
			break
		}
		return nil, fmt.Errorf("parse document.xml: %w", err)
	}

	return paragraphs, nil
}

func extractCoverFieldsFromTables(ctx context.Context, content []byte) map[string]string {
	fields := make(map[string]string)
	decoder := xml.NewDecoder(bytes.NewReader(content))
	var row []string
	var cell strings.Builder
	inRow := false
	inCell := false
	inText := false
	lastKey := ""

	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return fields
			}
		}
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "tr":
				inRow = true
				row = nil
			case "tc":
				if inRow {
					inCell = true
					cell.Reset()
				}
			case "t":
				if inCell {
					inText = true
				}
			case "tab":
				if inCell {
					cell.WriteByte('\t')
				}
			case "br":
				if inCell {
					cell.WriteByte('\n')
				}
			}
		case xml.EndElement:
			switch value.Name.Local {
			case "t":
				inText = false
			case "tc":
				if inCell {
					row = append(row, strings.TrimSpace(cell.String()))
				}
				inCell = false
				inText = false
			case "tr":
				values := nonEmptyCells(row)
				if len(values) >= 2 {
					fields[values[0]] = strings.Join(values[1:], " ")
					lastKey = values[0]
				} else if len(values) == 1 && lastKey == "题目" {
					fields["题目续行"] = values[0]
				}
				inRow = false
			}
		case xml.CharData:
			if inCell && inText {
				cell.Write([]byte(value))
			}
		}
	}
	return fields
}

func nonEmptyCells(row []string) []string {
	values := make([]string, 0, len(row))
	for _, cell := range row {
		if value := strings.TrimSpace(cell); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func parseKeywords(text string) []string {
	content := strings.TrimSpace(text)
	fields := strings.FieldsFunc(content, func(r rune) bool {
		return r == '，' || r == '、' || r == '；' || r == ';' || r == ','
	})

	keywords := make([]string, 0, len(fields))
	for _, field := range fields {
		keyword := strings.TrimSpace(field)
		if keyword != "" {
			keywords = append(keywords, keyword)
		}
	}
	return keywords
}

func splitSectionMarker(text string, marker string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == marker {
		return "", true
	}
	if !strings.HasPrefix(trimmed, marker) {
		return "", false
	}

	remainder := strings.TrimSpace(strings.TrimPrefix(trimmed, marker))
	if remainder == "" {
		return "", true
	}

	remainder = strings.TrimSpace(remainder)
	if strings.HasPrefix(remainder, "：") {
		return strings.TrimSpace(strings.TrimPrefix(remainder, "：")), true
	}
	if strings.HasPrefix(remainder, ":") {
		return strings.TrimSpace(strings.TrimPrefix(remainder, ":")), true
	}
	if strings.HasPrefix(remainder, "；") || strings.HasPrefix(remainder, ";") {
		return strings.TrimSpace(strings.TrimLeft(remainder, "；;")), true
	}

	return "", false
}

func parseHeading(text string) (Heading, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return Heading{}, false
	}
	// Try Arabic numbered headings: 1, 1.1, 1.1.1, 1.1.1.1
	for _, pattern := range []*regexp.Regexp{headingPattern, compactHeadingPattern} {
		matches := pattern.FindStringSubmatch(trimmed)
		if matches != nil {
			level := strings.Count(matches[1], ".") + 1
			if level < 1 || level > 4 {
				continue
			}
			title := strings.TrimSpace(matches[2])
			if !isPlausibleHeadingTitle(title, level) || strings.HasPrefix(title, ".") || strings.HasPrefix(title, "．") {
				continue
			}
			return Heading{Level: level, Text: title}, true
		}
	}
	// Try Chinese chapter heading: 第X章
	if matches := chineseChapterHeadingPattern.FindStringSubmatch(trimmed); len(matches) == 2 {
		label := strings.TrimSpace(matches[1])
		if label == "" {
			label = trimmed
		}
		if isPlausibleHeadingTitle(label, 1) {
			return Heading{Level: 1, Text: label}, true
		}
	}
	// Try Chinese section heading: 第X节 (level 2)
	if matches := chineseSectionHeadingPattern.FindStringSubmatch(trimmed); len(matches) == 2 {
		label := strings.TrimSpace(matches[1])
		if label == "" {
			label = trimmed
		}
		if isPlausibleHeadingTitle(label, 2) {
			return Heading{Level: 2, Text: label}, true
		}
	}
	// Try Chinese list heading: 一、二、三、 (level 1)
	if matches := chineseListHeadingPattern.FindStringSubmatch(trimmed); len(matches) == 2 {
		label := strings.TrimSpace(matches[1])
		if isPlausibleHeadingTitle(label, 1) {
			return Heading{Level: 1, Text: label}, true
		}
	}
	// Try Chinese parenthesized heading: （一）（二） (level 2)
	if matches := chineseParenthesizedHeadingPattern.FindStringSubmatch(trimmed); len(matches) == 2 {
		label := strings.TrimSpace(matches[1])
		if isPlausibleHeadingTitle(label, 2) {
			return Heading{Level: 2, Text: label}, true
		}
	}
	// Try parenthesized heading: （1）（2） (level 2)
	if matches := parenthesizedHeadingPattern.FindStringSubmatch(trimmed); len(matches) == 2 {
		label := strings.TrimSpace(matches[1])
		if isPlausibleHeadingTitle(label, 2) {
			return Heading{Level: 2, Text: label}, true
		}
	}
	return Heading{}, false
}

// IsPlausibleHeadingTitle shares text-only heading guards with the document AST.
// Explicit OOXML outline levels are structural evidence and need no such guard.
func IsPlausibleHeadingTitle(title string, level int) bool {
	return isPlausibleHeadingTitle(strings.TrimSpace(title), level)
}

// isPlausibleHeadingTitle filters out obvious false positives for heading detection.
func isPlausibleHeadingTitle(title string, level int) bool {
	if title == "" {
		return false
	}
	runes := []rune(title)
	if len(runes) == 0 {
		return false
	}
	// Headings are usually not too long
	if len(runes) > 100 {
		return false
	}
	first := runes[0]
	// Reject if starts with a number (likely scientific expression or date)
	if first >= '0' && first <= '9' {
		return false
	}
	// Reject common non-heading starting characters
	if strings.ContainsRune("×+-=/％%°℃", first) {
		return false
	}
	// Reject if title contains sentence-ending punctuation (likely body text)
	if strings.ContainsAny(title, "。！？；;!?") {
		return false
	}
	if regexp.MustCompile(`(?i)^(?:mm|cm|kg|m/s|nm)(?:\b|[²³])`).MatchString(title) {
		return false
	}
	// Reject date-like patterns at level 1
	if level == 1 {
		if strings.HasPrefix(title, "年") || strings.HasPrefix(title, "月") ||
			strings.HasPrefix(title, "日") || strings.HasPrefix(title, "星") {
			return false
		}
	}
	return true
}

func parseCoverField(text string) (string, string, bool) {
	key, value, ok := strings.Cut(text, "：")
	if !ok {
		key, value, ok = strings.Cut(text, ":")
	}
	if !ok {
		return "", "", false
	}

	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	if key == "" || value == "" {
		return "", "", false
	}
	return key, value, true
}

func isDeclarationLine(text string) bool {
	compact := compactMarkerText(text)
	return compact == "原创性声明" ||
		compact == "独创性声明" ||
		compact == "学位论文原创性声明" ||
		compact == "毕业论文原创性声明" ||
		compact == "版权使用授权书" ||
		compact == "学位论文版权使用授权书" ||
		strings.Contains(compact, "原创性声明") && strings.Contains(compact, "授权")
}

func splitSectionMarkerFold(text string, markers ...string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", false
	}
	compact := compactMarkerText(trimmed)
	for _, m := range markers {
		nm := compactMarkerText(m)
		if strings.EqualFold(compact, nm) {
			return "", true
		}
	}
	// 尝试提取前缀到第一个冒号或分号前，或以“摘 要 正文”形式分隔
	lowerTrimmed := strings.ToLower(trimmed)
	for _, m := range markers {
		// 先直接前缀匹配（支持“摘要：xxx”、“Abstract: xxx”）
		nm := strings.ToLower(compactMarkerText(m))
		if content, ok := extractFoldedMarkerRemainder(trimmed, lowerTrimmed, nm); ok {
			return content, true
		}
	}
	return "", false
}

func extractFoldedMarkerRemainder(original, lowerOriginal, compactLowerMarker string) (string, bool) {
	// 找到 original 前几个非空白字符拼接刚好等于 compactLowerMarker 的字节结束位置
	var compactBuilder strings.Builder
	cutPos := -1
	for idx, r := range lowerOriginal {
		if r == ' ' || r == '\t' || r == '\u00a0' || r == '\u3000' {
			continue
		}
		compactBuilder.WriteRune(r)
		cur := compactBuilder.String()
		if cur == compactLowerMarker {
			cutPos = idx + len(string(r))
			break
		}
		if !strings.HasPrefix(compactLowerMarker, cur) {
			return "", false
		}
	}
	if cutPos < 0 || cutPos > len(original) {
		return "", false
	}
	remainder := strings.TrimSpace(original[cutPos:])
	if remainder == "" {
		return "", true
	}
	for _, sep := range []string{"：", ":", "；", ";"} {
		if strings.HasPrefix(remainder, sep) {
			return strings.TrimSpace(strings.TrimPrefix(remainder, sep)), true
		}
	}
	return "", false
}

func compactMarkerText(s string) string {
	return strings.NewReplacer(" ", "", "\t", "", "\u00a0", "", "\u3000", "").Replace(strings.TrimSpace(s))
}

func canonicalCoverFieldKey(raw string) string {
	compact := compactMarkerText(raw)
	switch strings.ToLower(compact) {
	case "题目", "论文题目", "毕业论文题目", "title":
		return "题目"
	case "副标题", "subtitle":
		return "副标题"
	case "题目续行":
		return "题目续行"
	case "学院", "院系", "二级学院", "系别", "college", "department":
		return "学院"
	case "专业", "major":
		return "专业"
	case "班级", "class":
		return "班级"
	case "学号", "studentid":
		return "学号"
	case "姓名", "作者", "作者姓名", "学生姓名", "author", "name":
		return "姓名"
	case "指导教师", "指导老师", "导师", "advisor":
		return "指导教师"
	default:
		return compact
	}
}

func captureLooseCoverLine(fields map[string]string, text string) {
	if fields == nil {
		return
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	if strings.HasPrefix(trimmed, "——") || strings.HasPrefix(trimmed, "--") {
		sub := strings.TrimSpace(strings.TrimLeft(trimmed, "—- "))
		if sub != "" {
			if _, exists := fields["副标题"]; !exists {
				fields["副标题"] = sub
			}
		}
		return
	}
	if m := coverYearPattern.FindStringSubmatch(trimmed); len(m) == 2 {
		if _, exists := fields["届"]; !exists {
			fields["届"] = m[1]
		}
	}
	if coverDatePattern.MatchString(trimmed) && !strings.Contains(trimmed, "202X") {
		if _, exists := fields["日期"]; !exists {
			fields["日期"] = trimmed
		}
	}
}
