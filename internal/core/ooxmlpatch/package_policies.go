package ooxmlpatch

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

const (
	documentRelationshipsTarget = "word/_rels/document.xml.rels"
	contentTypesTarget          = "[Content_Types].xml"
	settingsTarget              = "word/settings.xml"

	relationshipNamespace = "http://schemas.openxmlformats.org/package/2006/relationships"
	headerRelationship    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/header"
	footerRelationship    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer"
	headerContentType     = "application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"
	footerContentType     = "application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"
	stylesRelationship    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles"
	numberingRelationship = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering"
	settingsRelationship  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/settings"
	stylesContentType     = "application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"
	numberingContentType  = "application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml"
	settingsContentType   = "application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml"
)

const (
	HeaderRelationshipType   = headerRelationship
	FooterRelationshipType   = footerRelationship
	SettingsRelationshipType = settingsRelationship
	HeaderContentType        = headerContentType
	FooterContentType        = footerContentType
	SettingsContentType      = settingsContentType
)

type FixedRelationshipPartSpec struct {
	PartName         string
	Content          string
	RelationshipID   string
	RelationshipType string
	ContentType      string
}

var (
	relationshipElement = regexp.MustCompile(`(?s)<Relationship\b[^>]*(?:/>|>.*?</Relationship>)`)
	relationshipIDAttr  = regexp.MustCompile(`\bId="([^"]+)"`)
	sectionStartElement = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>`)
	numberingEndElement = regexp.MustCompile(`</w:numbering>`)
	stylesEndElement    = regexp.MustCompile(`</w:styles>`)
)

type HeaderFooterPolicySpec struct {
	Policy           string
	OddText          string
	EvenText         string
	HeaderLine       string
	FontEastAsia     string
	FontASCII        string
	FontSizeHalf     int
	StyleRefTarget   string
	HeaderBorderSize int
}

type PageNumberingPolicySpec struct {
	Policy       string
	FrontFormat  string
	BodyFormat   string
	BodyStart    int
	BodyWrapper  string
	FontSizeHalf int
	FontEastAsia string
	FontASCII    string
}

func ApplyHeaderFooterAndPageNumbering(pkg *ooxmlpkg.DocxPackage, documentTarget string, header HeaderFooterPolicySpec, page PageNumberingPolicySpec) (int, error) {
	if pkg == nil {
		return 0, fmt.Errorf("docx package is nil")
	}
	if strings.TrimSpace(documentTarget) == "" {
		documentTarget = "word/document.xml"
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("%s missing", documentTarget)
	}

	documentXML := string(content)
	originalDocument := documentXML
	changed := 0

	if header.Policy == "odd_even" {
		oddRelID := ensureHeaderPart(pkg, "word/header1.xml", headerXML(defaultHeaderText(header.OddText), header), headerRelationship, headerContentType)
		evenRelID := ensureHeaderPart(pkg, "word/header2.xml", headerXML(header.EvenText, header), headerRelationship, headerContentType)
		documentXML = ensureLastSectionReferences(documentXML, []sectionReference{
			{kind: "header", refType: "default", relID: oddRelID},
			{kind: "header", refType: "even", relID: evenRelID},
		})
		settingsXML := ensureSettingsXML(pkg)
		if updated, ok := ApplySettingsProperties(settingsXML, SettingsPropertiesSpec{EvenAndOddHeaders: true}); ok {
			pkg.Set(settingsTarget, []byte(updated))
			changed++
		}
		changed += 2
	}

	if needsPageFooter(page) {
		footerRelID := ensureHeaderPart(pkg, "word/footer1.xml", footerXML(page), footerRelationship, footerContentType)
		documentXML = ensureLastSectionReferences(documentXML, []sectionReference{{kind: "footer", refType: "default", relID: footerRelID}})
		changed++
	}

	documentXML = applyPageNumberingToSections(documentXML, page)
	if documentXML != originalDocument {
		pkg.Set(documentTarget, []byte(documentXML))
		changed++
	}
	return changed, nil
}

func ApplyHeadingNumberingDefinitions(pkg *ooxmlpkg.DocxPackage, levels []string) (int, error) {
	if pkg == nil {
		return 0, fmt.Errorf("docx package is nil")
	}
	if len(levels) == 0 {
		return 0, nil
	}
	existingNumbering, _ := pkg.Get("word/numbering.xml")
	pkg.Set("word/numbering.xml", []byte(mergeHeadingNumberingXML(string(existingNumbering), levels)))
	existingStyles, _ := pkg.Get("word/styles.xml")
	pkg.Set("word/styles.xml", []byte(mergeHeadingStylesXML(string(existingStyles), levels)))
	ensureContentTypeOverride(pkg, "word/numbering.xml", numberingContentType)
	ensureContentTypeOverride(pkg, "word/styles.xml", stylesContentType)
	ensureRelationship(pkg, numberingRelationship, "numbering.xml")
	ensureRelationship(pkg, stylesRelationship, "styles.xml")
	return 2, nil
}

func EnsureFixedRelationshipPart(pkg *ooxmlpkg.DocxPackage, spec FixedRelationshipPartSpec) int {
	if pkg == nil || spec.PartName == "" || spec.RelationshipID == "" || spec.RelationshipType == "" || spec.ContentType == "" {
		return 0
	}
	count := 0
	current, ok := pkg.Get(spec.PartName)
	if !ok || string(current) != spec.Content {
		pkg.Set(spec.PartName, []byte(spec.Content))
		count++
	}
	if ensureFixedRelationship(pkg, spec.RelationshipID, spec.RelationshipType, strings.TrimPrefix(spec.PartName, "word/")) {
		count++
	}
	beforeTypes, _ := pkg.Get(contentTypesTarget)
	ensureContentTypeOverride(pkg, spec.PartName, spec.ContentType)
	afterTypes, _ := pkg.Get(contentTypesTarget)
	if string(beforeTypes) != string(afterTypes) {
		count++
	}
	return count
}

func EnsurePartRelationship(pkg *ooxmlpkg.DocxPackage, partName string, relationshipType string, contentType string) int {
	if pkg == nil || partName == "" || relationshipType == "" || contentType == "" {
		return 0
	}
	count := 0
	beforeTypes, _ := pkg.Get(contentTypesTarget)
	ensureContentTypeOverride(pkg, partName, contentType)
	afterTypes, _ := pkg.Get(contentTypesTarget)
	if string(beforeTypes) != string(afterTypes) {
		count++
	}
	beforeRels, _ := pkg.Get(documentRelationshipsTarget)
	ensureRelationship(pkg, relationshipType, strings.TrimPrefix(partName, "word/"))
	afterRels, _ := pkg.Get(documentRelationshipsTarget)
	if string(beforeRels) != string(afterRels) {
		count++
	}
	return count
}

func ensureFixedRelationship(pkg *ooxmlpkg.DocxPackage, id string, relationshipType string, target string) bool {
	rels := ensureRelationshipsXML(pkg)
	replacement := fmt.Sprintf(`<Relationship Id="%s" Type="%s" Target="%s"/>`, id, relationshipType, target)
	for _, rel := range relationshipElement.FindAllString(rels, -1) {
		if strings.Contains(rel, `Id="`+id+`"`) {
			if rel == replacement {
				return false
			}
			rels = strings.Replace(rels, rel, replacement, 1)
			pkg.Set(documentRelationshipsTarget, []byte(rels))
			return true
		}
	}
	rels = insertBeforeClosingTag(rels, "Relationships", replacement)
	pkg.Set(documentRelationshipsTarget, []byte(rels))
	return true
}

type sectionReference struct {
	kind    string
	refType string
	relID   string
}

func ensureHeaderPart(pkg *ooxmlpkg.DocxPackage, partName, xmlText, relationshipType, contentType string) string {
	pkg.Set(partName, []byte(xmlText))
	ensureContentTypeOverride(pkg, partName, contentType)
	return ensureRelationship(pkg, relationshipType, strings.TrimPrefix(partName, "word/"))
}

func ensureRelationship(pkg *ooxmlpkg.DocxPackage, relationshipType, target string) string {
	rels := ensureRelationshipsXML(pkg)
	for _, rel := range relationshipElement.FindAllString(rels, -1) {
		if strings.Contains(rel, `Type="`+relationshipType+`"`) && strings.Contains(rel, `Target="`+target+`"`) {
			if match := relationshipIDAttr.FindStringSubmatch(rel); len(match) == 2 {
				return match[1]
			}
		}
	}
	nextID := nextRelationshipID(rels)
	rel := fmt.Sprintf(`<Relationship Id="%s" Type="%s" Target="%s"/>`, nextID, relationshipType, target)
	rels = insertBeforeClosingTag(rels, "Relationships", rel)
	pkg.Set(documentRelationshipsTarget, []byte(rels))
	return nextID
}

func ensureRelationshipsXML(pkg *ooxmlpkg.DocxPackage) string {
	content, ok := pkg.Get(documentRelationshipsTarget)
	if !ok || strings.TrimSpace(string(content)) == "" {
		return `<Relationships xmlns="` + relationshipNamespace + `"></Relationships>`
	}
	return string(content)
}

func nextRelationshipID(rels string) string {
	maxID := 0
	for _, match := range relationshipIDAttr.FindAllStringSubmatch(rels, -1) {
		if !strings.HasPrefix(match[1], "rId") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(match[1], "rId"))
		if err == nil && n > maxID {
			maxID = n
		}
	}
	return "rId" + strconv.Itoa(maxID+1)
}

func ensureContentTypeOverride(pkg *ooxmlpkg.DocxPackage, partName, contentType string) {
	partName = "/" + strings.TrimPrefix(partName, "/")
	content := ensureContentTypesXML(pkg)
	if strings.Contains(content, `PartName="`+partName+`"`) {
		return
	}
	override := fmt.Sprintf(`<Override PartName="%s" ContentType="%s"/>`, partName, contentType)
	content = insertBeforeClosingTag(content, "Types", override)
	pkg.Set(contentTypesTarget, []byte(content))
}

func ensureContentTypesXML(pkg *ooxmlpkg.DocxPackage) string {
	content, ok := pkg.Get(contentTypesTarget)
	if !ok || strings.TrimSpace(string(content)) == "" {
		return `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`
	}
	return string(content)
}

func ensureSettingsXML(pkg *ooxmlpkg.DocxPackage) string {
	content, ok := pkg.Get(settingsTarget)
	if !ok || strings.TrimSpace(string(content)) == "" {
		return `<?xml version="1.0" encoding="UTF-8"?><w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"></w:settings>`
	}
	return string(content)
}

func ensureLastSectionReferences(documentXML string, refs []sectionReference) string {
	if !sectionPropertiesElement.MatchString(documentXML) {
		documentXML, _ = ApplySectionProperties(documentXML, SectionPropertiesSpec{})
	}
	matches := sectionPropertiesElement.FindAllStringIndex(documentXML, -1)
	if len(matches) == 0 {
		return documentXML
	}
	last := matches[len(matches)-1]
	section := documentXML[last[0]:last[1]]
	section = normalizeSectionElement(section)
	for _, ref := range refs {
		section = removeSectionReference(section, ref.kind, ref.refType)
		section = insertAfterSectionStart(section, fmt.Sprintf(`<w:%sReference w:type="%s" r:id="%s"/>`, ref.kind, ref.refType, ref.relID))
	}
	return documentXML[:last[0]] + section + documentXML[last[1]:]
}

func removeSectionReference(section, kind, refType string) string {
	pattern := regexp.MustCompile(fmt.Sprintf(`<w:%sReference\b[^>]*\bw:type="%s"[^>]*(?:/>|></w:%sReference>)`, regexp.QuoteMeta(kind), regexp.QuoteMeta(refType), regexp.QuoteMeta(kind)))
	return pattern.ReplaceAllString(section, "")
}

func insertAfterSectionStart(section, insertion string) string {
	loc := sectionStartElement.FindStringIndex(section)
	if loc == nil {
		return section
	}
	return section[:loc[1]] + insertion + section[loc[1]:]
}

func normalizeSectionElement(section string) string {
	if strings.HasSuffix(section, "/>") {
		return strings.TrimSpace(strings.TrimSuffix(section, "/>")) + "></w:sectPr>"
	}
	return section
}

func applyPageNumberingToSections(documentXML string, page PageNumberingPolicySpec) string {
	matches := sectionPropertiesElement.FindAllStringIndex(documentXML, -1)
	if len(matches) == 0 {
		documentXML, _ = ApplySectionProperties(documentXML, SectionPropertiesSpec{})
		matches = sectionPropertiesElement.FindAllStringIndex(documentXML, -1)
	}
	if len(matches) == 0 {
		return documentXML
	}

	type replacement struct {
		start int
		end   int
		text  string
	}
	var replacements []replacement
	if page.FrontFormat != "" && len(matches) > 1 {
		first := matches[0]
		section := replaceSectionPageNumber(documentXML[first[0]:first[1]], page.FrontFormat, 1)
		replacements = append(replacements, replacement{start: first[0], end: first[1], text: section})
	}
	bodyFormat := page.BodyFormat
	if bodyFormat == "" && (page.Policy == "body_arabic_footer_center" || page.Policy == "front_roman_body_arabic_center" || page.Policy == "nuaa_dash_arabic_bottom_right") {
		bodyFormat = "decimal"
	}
	bodyStart := page.BodyStart
	if bodyStart == 0 {
		bodyStart = 1
	}
	if bodyFormat != "" {
		last := matches[len(matches)-1]
		section := replaceSectionPageNumber(documentXML[last[0]:last[1]], bodyFormat, bodyStart)
		replacements = append(replacements, replacement{start: last[0], end: last[1], text: section})
	}
	for i := len(replacements) - 1; i >= 0; i-- {
		r := replacements[i]
		documentXML = documentXML[:r.start] + r.text + documentXML[r.end:]
	}
	return documentXML
}

func replaceSectionPageNumber(section, format string, start int) string {
	section = normalizeSectionElement(section)
	section = pageNumberTypeElement.ReplaceAllString(section, "")
	return insertAfterSectionStart(section, buildPageNumberType(format, start))
}

func needsPageFooter(page PageNumberingPolicySpec) bool {
	return page.Policy != "" || page.BodyWrapper != "" || page.BodyFormat != "" || page.BodyStart > 0
}

func defaultHeaderText(text string) string {
	if strings.TrimSpace(text) == "" || text == "chapter" {
		return "chapter"
	}
	return text
}

func BuildHeaderXML(text string, spec HeaderFooterPolicySpec) string {
	return headerXML(text, spec)
}

func BuildPageFooterXML(page PageNumberingPolicySpec) string {
	return footerXML(page)
}

func headerXML(text string, spec HeaderFooterPolicySpec) string {
	if spec.FontEastAsia == "" {
		spec.FontEastAsia = "宋体"
	}
	if spec.FontSizeHalf <= 0 {
		spec.FontSizeHalf = 18
	}
	border := ""
	switch spec.HeaderLine {
	case "double":
		sz := 4
		if spec.HeaderBorderSize > 0 {
			sz = spec.HeaderBorderSize
		}
		border = fmt.Sprintf(`<w:pBdr><w:bottom w:val="double" w:sz="%d" w:space="1" w:color="auto"/></w:pBdr>`, sz)
	case "", "none":
	default:
		sz := 6
		if spec.HeaderBorderSize > 0 {
			sz = spec.HeaderBorderSize
		}
		border = fmt.Sprintf(`<w:pBdr><w:bottom w:val="single" w:sz="%d" w:space="1" w:color="auto"/></w:pBdr>`, sz)
	}
	fontASCII := strings.TrimSpace(spec.FontASCII)
	if fontASCII == "" {
		fontASCII = "Times New Roman"
	}
	runProperties := fmt.Sprintf(`<w:rPr><w:rFonts w:eastAsia="%s" w:ascii="%s" w:hAnsi="%s"/><w:color w:val="000000"/><w:sz w:val="%d"/><w:szCs w:val="%d"/></w:rPr>`,
		escapeText(spec.FontEastAsia), escapeText(fontASCII), escapeText(fontASCII), spec.FontSizeHalf, spec.FontSizeHalf)
	body := `<w:r>` + runProperties + `<w:t>` + escapeText(text) + `</w:t></w:r>`
	if strings.EqualFold(strings.TrimSpace(text), "chapter") {
		styleRefArg := "1"
		if t := strings.TrimSpace(spec.StyleRefTarget); t != "" {
			allDigits := true
			for _, r := range t {
				if r < '0' || r > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				styleRefArg = t
			} else {
				styleRefArg = `"` + escapeText(t) + `"`
			}
		}
		body = `<w:r>` + runProperties + `<w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r>` +
			`<w:r>` + runProperties + `<w:instrText xml:space="preserve"> STYLEREF ` + styleRefArg + ` \* MERGEFORMAT </w:instrText></w:r>` +
			`<w:r>` + runProperties + `<w:fldChar w:fldCharType="separate"/></w:r>` +
			`<w:r>` + runProperties + `<w:t></w:t></w:r>` +
			`<w:r>` + runProperties + `<w:fldChar w:fldCharType="end"/></w:r>`
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr>%s<w:spacing w:before="0" w:after="0" w:line="240" w:lineRule="auto"/><w:ind w:left="0" w:right="0" w:firstLine="0" w:firstLineChars="0"/><w:jc w:val="center"/></w:pPr>%s</w:p></w:hdr>`, border, body)
}

func footerXML(page PageNumberingPolicySpec) string {
	buildFooterRunPr := func(defaultSz int) string {
		sz := page.FontSizeHalf
		if sz <= 0 {
			sz = defaultSz
		}
		if sz <= 0 && strings.TrimSpace(page.FontEastAsia) == "" && strings.TrimSpace(page.FontASCII) == "" {
			return ""
		}
		ea := strings.TrimSpace(page.FontEastAsia)
		if ea == "" {
			ea = "宋体"
		}
		asc := strings.TrimSpace(page.FontASCII)
		if asc == "" {
			asc = "Times New Roman"
		}
		if sz <= 0 {
			sz = 18
		}
		szStr := strconv.Itoa(sz)
		return `<w:rPr><w:rFonts w:ascii="` + escapeText(asc) + `" w:eastAsia="` + escapeText(ea) + `" w:hAnsi="` + escapeText(asc) + `"/><w:color w:val="000000"/><w:sz w:val="` + szStr + `"/><w:szCs w:val="` + szStr + `"/></w:rPr>`
	}
	const centeredRunPPr = `<w:spacing w:before="0" w:after="0" w:line="240" w:lineRule="auto"/><w:ind w:left="0" w:right="0" w:firstLine="0" w:firstLineChars="0"/><w:jc w:val="center"/>`
	if page.BodyWrapper == "dash" || page.Policy == "nuaa_dash_arabic_bottom_right" {
		runPr := buildFooterRunPr(0)
		return `<?xml version="1.0" encoding="UTF-8"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr>` + centeredRunPPr + runPr + `</w:pPr><w:r>` + runPr + `<w:t>-</w:t></w:r><w:r>` + runPr + `<w:fldChar w:fldCharType="begin"/></w:r><w:r>` + runPr + `<w:instrText xml:space="preserve"> PAGE </w:instrText></w:r><w:r>` + runPr + `<w:fldChar w:fldCharType="end"/></w:r><w:r>` + runPr + `<w:t>-</w:t></w:r></w:p></w:ftr>`
	}
	if page.BodyWrapper == "chinese_total" || page.Policy == "chinese_page_total" {
		runPr := buildFooterRunPr(21)
		return `<?xml version="1.0" encoding="UTF-8"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr>` + centeredRunPPr + runPr + `</w:pPr>` +
			`<w:r>` + runPr + `<w:t xml:space="preserve">第 </w:t></w:r>` +
			`<w:r>` + runPr + `<w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r><w:r>` + runPr + `<w:instrText xml:space="preserve"> PAGE \* MERGEFORMAT </w:instrText></w:r><w:r>` + runPr + `<w:fldChar w:fldCharType="separate"/></w:r><w:r>` + runPr + `<w:t>1</w:t></w:r><w:r>` + runPr + `<w:fldChar w:fldCharType="end"/></w:r>` +
			`<w:r>` + runPr + `<w:t xml:space="preserve"> 页 共 </w:t></w:r>` +
			`<w:r>` + runPr + `<w:fldChar w:fldCharType="begin" w:dirty="true"/></w:r><w:r>` + runPr + `<w:instrText xml:space="preserve"> SECTIONPAGES \* MERGEFORMAT </w:instrText></w:r><w:r>` + runPr + `<w:fldChar w:fldCharType="separate"/></w:r><w:r>` + runPr + `<w:t>1</w:t></w:r><w:r>` + runPr + `<w:fldChar w:fldCharType="end"/></w:r>` +
			`<w:r>` + runPr + `<w:t xml:space="preserve"> 页</w:t></w:r>` +
			`</w:p></w:ftr>`
	}
	runPr := buildFooterRunPr(0)
	return `<?xml version="1.0" encoding="UTF-8"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr>` + centeredRunPPr + runPr + `</w:pPr><w:r>` + runPr + `<w:fldChar w:fldCharType="begin"/></w:r><w:r>` + runPr + `<w:instrText xml:space="preserve"> PAGE </w:instrText></w:r><w:r>` + runPr + `<w:fldChar w:fldCharType="end"/></w:r></w:p></w:ftr>`
}

func headingNumberingXML(levels []string) string {
	var builder strings.Builder
	builder.WriteString(`<w:abstractNum w:abstractNumId="9000">`)
	for index := range levels {
		builder.WriteString(fmt.Sprintf(`<w:lvl w:ilvl="%d"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%s"/><w:pStyle w:val="Heading%d"/></w:lvl>`, index, headingLevelText(index), index+1))
	}
	builder.WriteString(`</w:abstractNum><w:num w:numId="9000"><w:abstractNumId w:val="9000"/></w:num>`)
	return builder.String()
}

func mergeHeadingNumberingXML(existing string, levels []string) string {
	if strings.TrimSpace(existing) == "" {
		existing = `<?xml version="1.0" encoding="UTF-8"?><w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"></w:numbering>`
	}
	existing = regexp.MustCompile(`(?s)<w:abstractNum\b[^>]*\bw:abstractNumId="9000"[^>]*>.*?</w:abstractNum>`).ReplaceAllString(existing, "")
	existing = regexp.MustCompile(`(?s)<w:num\b[^>]*\bw:numId="9000"[^>]*>.*?</w:num>`).ReplaceAllString(existing, "")
	insert := headingNumberingXML(levels)
	if numberingEndElement.MatchString(existing) {
		return numberingEndElement.ReplaceAllString(existing, insert+`</w:numbering>`)
	}
	return existing + insert
}

func mergeHeadingStylesXML(existing string, levels []string) string {
	if strings.TrimSpace(existing) == "" {
		existing = `<?xml version="1.0" encoding="UTF-8"?><w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"></w:styles>`
	}
	for index := range levels {
		styleID := fmt.Sprintf("Heading%d", index+1)
		stylePattern := regexp.MustCompile(fmt.Sprintf(`(?s)<w:style\b[^>]*\bw:styleId="%s"[^>]*>.*?</w:style>|<w:style\b[^>]*\bw:styleId="%s"[^>]*/>`, regexp.QuoteMeta(styleID), regexp.QuoteMeta(styleID)))
		existing = stylePattern.ReplaceAllString(existing, "")
	}
	insert := headingStylesXML(levels)
	if stylesEndElement.MatchString(existing) {
		return stylesEndElement.ReplaceAllString(existing, insert+`</w:styles>`)
	}
	return existing + insert
}

func headingStylesXML(levels []string) string {
	var builder strings.Builder
	for index := range levels {
		builder.WriteString(fmt.Sprintf(`<w:style w:type="paragraph" w:styleId="Heading%d"><w:name w:val="heading %d"/><w:basedOn w:val="Normal"/><w:uiPriority w:val="%d"/><w:qFormat/><w:pPr><w:outlineLvl w:val="%d"/></w:pPr></w:style>`, index+1, index+1, 9+index, index))
	}
	return builder.String()
}

func headingLevelText(index int) string {
	switch index {
	case 0:
		return `%1`
	case 1:
		return `%1.%2`
	case 2:
		return `%1.%2.%3`
	default:
		return `%1.%2.%3.%` + strconv.Itoa(index+1)
	}
}

func escapeText(text string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return replacer.Replace(text)
}

// SectionHeaderFooterSpec 描述单个 OOXML 分节（按 sectionPropertiesElement 顺序索引）的页眉、页脚与页码配置。
type SectionHeaderFooterSpec struct {
	SectionIndex     int
	ClearHeader      bool
	ClearEvenHeader  bool
	ClearFirstHeader bool
	ClearFooter      bool
	ClearEvenFooter  bool
	ClearFirstFooter bool
	ClearPageNumber  bool
	DefaultHeaderXML string
	EvenHeaderXML    string
	FirstHeaderXML   string
	DefaultFooterXML string
	EvenFooterXML    string
	FirstFooterXML   string
	PageNumberFormat string
	PageNumberStart  int // <= 0 表示延续上一节页码，不写入 w:start
}

var (
	anyEvenHeaderFooterRefPattern = regexp.MustCompile(`<w:(?:header|footer)Reference\b[^>]*\bw:type="even"[^>]*/>`)
	anyHeaderFooterRefIDPattern   = regexp.MustCompile(`<w:(?:header|footer)Reference\b[^>]*\br:id="([^"]+)"`)
	evenAndOddHeadersTagPattern   = regexp.MustCompile(`(?s)<w:evenAndOddHeaders\b[^>]*/>|<w:evenAndOddHeaders\b[^>]*>.*?</w:evenAndOddHeaders>`)
	titlePgElementPattern         = regexp.MustCompile(`(?s)<w:titlePg\b[^>]*(?:/>|>.*?</w:titlePg>)`)
	relTargetAttrPattern          = regexp.MustCompile(`\bTarget="([^"]+)"`)
)

// ApplySectionHeaderFooterSpecs 按节索引精细应用页眉、页脚与页码格式（支持封面无页眉页码、前置罗马、正文阿拉伯分节）。
func ApplySectionHeaderFooterSpecs(pkg *ooxmlpkg.DocxPackage, documentTarget string, specs []SectionHeaderFooterSpec) (int, error) {
	if pkg == nil {
		return 0, fmt.Errorf("docx package is nil")
	}
	if len(specs) == 0 {
		return 0, nil
	}
	if strings.TrimSpace(documentTarget) == "" {
		documentTarget = "word/document.xml"
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("%s missing", documentTarget)
	}
	documentXML := string(content)
	originalDocument := documentXML
	matches := sectionPropertiesElement.FindAllStringIndex(documentXML, -1)
	if len(matches) == 0 {
		documentXML, _ = ApplySectionProperties(documentXML, SectionPropertiesSpec{})
		matches = sectionPropertiesElement.FindAllStringIndex(documentXML, -1)
	}
	if len(matches) == 0 {
		return 0, nil
	}

	specByIndex := make(map[int]SectionHeaderFooterSpec, len(specs))
	needEvenOdd := false
	for _, spec := range specs {
		specByIndex[spec.SectionIndex] = spec
		if spec.EvenHeaderXML != "" || spec.EvenFooterXML != "" {
			needEvenOdd = true
		}
	}

	changed := 0
	partCounter := map[string]int{"header": 10, "footer": 10}
	partByContent := map[string]string{}
	writePart := func(kind, xmlText string) string {
		key := kind + ":" + xmlText
		if relID, exists := partByContent[key]; exists {
			return relID
		}
		partCounter[kind]++
		partName := fmt.Sprintf("word/%s_sec%d.xml", kind, partCounter[kind])
		relType, contentType := headerRelationship, headerContentType
		if kind == "footer" {
			relType, contentType = footerRelationship, footerContentType
		}
		relID := ensureHeaderPart(pkg, partName, xmlText, relType, contentType)
		partByContent[key] = relID
		changed++
		return relID
	}

	var updatedSections []struct {
		start int
		end   int
		text  string
	}
	for secIdx, loc := range matches {
		spec, ok := specByIndex[secIdx]
		if !ok {
			continue
		}
		section := normalizeSectionElement(documentXML[loc[0]:loc[1]])
		origSection := section
		if spec.ClearHeader {
			section = removeSectionReference(section, "header", "default")
			section = removeSectionReference(section, "header", "even")
			section = removeSectionReference(section, "header", "first")
		} else {
			if spec.ClearEvenHeader {
				section = removeSectionReference(section, "header", "even")
			}
			if spec.ClearFirstHeader {
				section = removeSectionReference(section, "header", "first")
			}
		}
		if spec.ClearFooter {
			section = removeSectionReference(section, "footer", "default")
			section = removeSectionReference(section, "footer", "even")
			section = removeSectionReference(section, "footer", "first")
		} else {
			if spec.ClearEvenFooter {
				section = removeSectionReference(section, "footer", "even")
			}
			if spec.ClearFirstFooter {
				section = removeSectionReference(section, "footer", "first")
			}
		}
		if spec.ClearPageNumber {
			section = pageNumberTypeElement.ReplaceAllString(section, "")
		}

		var refs []sectionReference
		if spec.DefaultHeaderXML != "" {
			refs = append(refs, sectionReference{kind: "header", refType: "default", relID: writePart("header", spec.DefaultHeaderXML)})
		}
		if spec.EvenHeaderXML != "" {
			refs = append(refs, sectionReference{kind: "header", refType: "even", relID: writePart("header", spec.EvenHeaderXML)})
		}
		if spec.FirstHeaderXML != "" {
			refs = append(refs, sectionReference{kind: "header", refType: "first", relID: writePart("header", spec.FirstHeaderXML)})
		}
		if spec.DefaultFooterXML != "" {
			defaultFooterRelID := writePart("footer", spec.DefaultFooterXML)
			refs = append(refs, sectionReference{kind: "footer", refType: "default", relID: defaultFooterRelID})
			if needEvenOdd && !spec.ClearFooter && spec.EvenFooterXML == "" {
				refs = append(refs, sectionReference{kind: "footer", refType: "even", relID: defaultFooterRelID})
			}
		}
		if spec.DefaultHeaderXML != "" && needEvenOdd && !spec.ClearHeader && spec.EvenHeaderXML == "" && !spec.ClearEvenHeader {
			refs = append(refs, sectionReference{kind: "header", refType: "even", relID: writePart("header", spec.DefaultHeaderXML)})
		}
		if spec.EvenFooterXML != "" {
			refs = append(refs, sectionReference{kind: "footer", refType: "even", relID: writePart("footer", spec.EvenFooterXML)})
		}
		if spec.FirstFooterXML != "" {
			refs = append(refs, sectionReference{kind: "footer", refType: "first", relID: writePart("footer", spec.FirstFooterXML)})
		}
		for _, ref := range refs {
			section = removeSectionReference(section, ref.kind, ref.refType)
			section = insertAfterSectionStart(section, fmt.Sprintf(`<w:%sReference w:type="%s" r:id="%s"/>`, ref.kind, ref.refType, ref.relID))
		}
		if spec.FirstHeaderXML != "" || spec.FirstFooterXML != "" {
			if !strings.Contains(section, "<w:titlePg") {
				section = insertAfterSectionStart(section, `<w:titlePg/>`)
			}
		} else if (spec.ClearHeader || spec.ClearFirstHeader) && (spec.ClearFooter || spec.ClearFirstFooter) {
			section = titlePgElementPattern.ReplaceAllString(section, "")
		}
		if spec.PageNumberFormat != "" {
			section = pageNumberTypeElement.ReplaceAllString(section, "")
			section = insertAfterSectionStart(section, buildPageNumberType(spec.PageNumberFormat, spec.PageNumberStart))
		}
		if section != origSection {
			updatedSections = append(updatedSections, struct {
				start int
				end   int
				text  string
			}{start: loc[0], end: loc[1], text: section})
		}
	}

	for i := len(updatedSections) - 1; i >= 0; i-- {
		u := updatedSections[i]
		documentXML = documentXML[:u.start] + u.text + documentXML[u.end:]
	}
	hasAnyEvenRef := anyEvenHeaderFooterRefPattern.MatchString(documentXML)
	if needEvenOdd || hasAnyEvenRef {
		documentXML = mirrorDefaultFooterToEvenWhenEvenOddEnabled(documentXML, specByIndex)
		settingsXML := ensureSettingsXML(pkg)
		if updated, ok := ApplySettingsProperties(settingsXML, SettingsPropertiesSpec{EvenAndOddHeaders: true}); ok {
			pkg.Set(settingsTarget, []byte(updated))
			changed++
		}
	} else if rawSettings, hasSettings := pkg.Get(settingsTarget); hasSettings {
		cleanedSettings := evenAndOddHeadersTagPattern.ReplaceAllString(string(rawSettings), "")
		if cleanedSettings != string(rawSettings) {
			pkg.Set(settingsTarget, []byte(cleanedSettings))
			changed++
		}
	}
	if documentXML != originalDocument {
		pkg.Set(documentTarget, []byte(documentXML))
		changed++
	}
	if pruneUnreferencedHeaderFooterParts(pkg, documentXML) > 0 {
		changed++
	}
	return changed, nil
}

var (
	footerRefTagPattern  = regexp.MustCompile(`<w:footerReference\b[^>]*/>`)
	evenFooterRefPattern = regexp.MustCompile(`<w:footerReference\b[^>]*\bw:type="even"[^>]*/>`)
)

// mirrorDefaultFooterToEvenWhenEvenOddEnabled 在文档启用 <w:evenAndOddHeaders/> 时，
// 若某节持有自己的 default 页脚引用但缺少 even 页脚引用（且未显式要求清空页脚/偶数页脚），
// 自动将 default 页脚关系镜像给 even，防止前置/正文偶数页因缺 even 引用而丢失页码。
func mirrorDefaultFooterToEvenWhenEvenOddEnabled(documentXML string, specByIndex map[int]SectionHeaderFooterSpec) string {
	matches := sectionPropertiesElement.FindAllStringIndex(documentXML, -1)
	if len(matches) == 0 {
		return documentXML
	}
	type patch struct {
		start int
		end   int
		text  string
	}
	var patches []patch
	for secIdx, loc := range matches {
		spec, hasSpec := specByIndex[secIdx]
		if hasSpec && (spec.ClearFooter || spec.ClearEvenFooter || spec.EvenFooterXML != "") {
			continue
		}
		section := documentXML[loc[0]:loc[1]]
		if evenFooterRefPattern.MatchString(section) {
			continue
		}
		defaultRelID := ""
		for _, tag := range footerRefTagPattern.FindAllString(section, -1) {
			if !strings.Contains(tag, `w:type="default"`) {
				continue
			}
			if m := anyHeaderFooterRefIDPattern.FindStringSubmatch(tag); len(m) == 2 && m[1] != "" {
				defaultRelID = m[1]
				break
			}
		}
		if defaultRelID == "" {
			continue
		}
		updated := insertAfterSectionStart(section, fmt.Sprintf(`<w:footerReference w:type="even" r:id="%s"/>`, defaultRelID))
		if updated != section {
			patches = append(patches, patch{start: loc[0], end: loc[1], text: updated})
		}
	}
	for i := len(patches) - 1; i >= 0; i-- {
		p := patches[i]
		documentXML = documentXML[:p.start] + p.text + documentXML[p.end:]
	}
	return documentXML
}

// pruneUnreferencedHeaderFooterParts 剥离不再被 document.xml 任何分节引用的孤立页眉/页脚关系与部件，
// 防止跨校格式化后包内残留原稿旧学校的页眉页脚文件。
func pruneUnreferencedHeaderFooterParts(pkg *ooxmlpkg.DocxPackage, documentXML string) int {
	relsBytes, ok := pkg.Get(documentRelationshipsTarget)
	if !ok {
		return 0
	}
	activeIDs := map[string]bool{}
	for _, m := range anyHeaderFooterRefIDPattern.FindAllStringSubmatch(documentXML, -1) {
		if len(m) == 2 && m[1] != "" {
			activeIDs[m[1]] = true
		}
	}
	relsXML := string(relsBytes)
	origRelsXML := relsXML
	keptTargets := map[string]bool{}
	removedTargets := map[string]bool{}

	for _, rel := range relationshipElement.FindAllString(relsXML, -1) {
		isHdrFtr := strings.Contains(rel, `Type="`+headerRelationship+`"`) || strings.Contains(rel, `Type="`+footerRelationship+`"`)
		if !isHdrFtr {
			continue
		}
		idMatch := relationshipIDAttr.FindStringSubmatch(rel)
		tgtMatch := relTargetAttrPattern.FindStringSubmatch(rel)
		if len(idMatch) != 2 || len(tgtMatch) != 2 {
			continue
		}
		relID := idMatch[1]
		partName := "word/" + strings.TrimPrefix(strings.ReplaceAll(tgtMatch[1], `\`, "/"), "/")
		partName = strings.TrimPrefix(strings.ReplaceAll(partName, "word/word/", "word/"), "/")
		_, partExists := pkg.Get(partName)
		if activeIDs[relID] && partExists {
			keptTargets[partName] = true
			continue
		}
		relsXML = strings.Replace(relsXML, rel, "", 1)
		removedTargets[partName] = true
	}
	pruned := 0
	if relsXML != origRelsXML {
		_ = pkg.Set(documentRelationshipsTarget, []byte(relsXML))
		pruned++
	}
	contentTypesBytes, hasCT := pkg.Get(contentTypesTarget)
	ctXML := string(contentTypesBytes)
	origCT := ctXML
	for partName := range removedTargets {
		if keptTargets[partName] {
			continue
		}
		if !strings.HasPrefix(partName, "word/header") && !strings.HasPrefix(partName, "word/footer") {
			continue
		}
		pkg.Delete(partName)
		base := strings.TrimPrefix(partName, "word/")
		pkg.Delete("word/_rels/" + base + ".rels")
		if hasCT {
			overridePat := regexp.MustCompile(`(?s)<Override\b[^>]*\bPartName="/` + regexp.QuoteMeta(partName) + `"[^>]*(?:/>|>.*?</Override>)`)
			ctXML = overridePat.ReplaceAllString(ctXML, "")
		}
		pruned++
	}
	// 同时清理此前由其他步骤（如 CopyTemplateHeaderFooter）提前从 document.xml.rels 移除关系
	// 但仍残留在压缩包内的孤立 word/header*.xml 与 word/footer*.xml 部件，以及 [Content_Types].xml 中的悬空覆盖项。
	for _, partName := range pkg.Names() {
		if keptTargets[partName] || !strings.HasSuffix(partName, ".xml") {
			continue
		}
		if !strings.HasPrefix(partName, "word/header") && !strings.HasPrefix(partName, "word/footer") {
			continue
		}
		pkg.Delete(partName)
		base := strings.TrimPrefix(partName, "word/")
		pkg.Delete("word/_rels/" + base + ".rels")
		if hasCT {
			overridePat := regexp.MustCompile(`(?s)<Override\b[^>]*\bPartName="/` + regexp.QuoteMeta(partName) + `"[^>]*(?:/>|>.*?</Override>)`)
			ctXML = overridePat.ReplaceAllString(ctXML, "")
		}
		pruned++
	}
	if hasCT {
		headerFooterOverridePat := regexp.MustCompile(`(?s)<Override\b[^>]*\bPartName="/(word/(?:header|footer)[^"]+\.xml)"[^>]*(?:/>|>.*?</Override>)`)
		for _, m := range headerFooterOverridePat.FindAllStringSubmatch(ctXML, -1) {
			if len(m) != 2 {
				continue
			}
			partName := m[1]
			if keptTargets[partName] {
				continue
			}
			if _, exists := pkg.Get(partName); !exists {
				ctXML = strings.Replace(ctXML, m[0], "", 1)
				pruned++
			}
		}
	}
	if hasCT && ctXML != origCT {
		_ = pkg.Set(contentTypesTarget, []byte(ctXML))
	}
	return pruned
}
