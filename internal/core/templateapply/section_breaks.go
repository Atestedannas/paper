package templateapply

import (
	"encoding/xml"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var sectionBreakTypeValue = regexp.MustCompile(`<w:type\b[^>]*\bw:val="([^"]+)"`)

// A next/odd/even-page section boundary already satisfies pagination. Adding
// pageBreakBefore after it can create an extra empty page in Word/LibreOffice.
func hasRolePageBoundary(paragraphs map[int]string, index int) bool {
	if ooxmlpatch.ParagraphPageBreakBefore(paragraphs[index]) {
		return true
	}
	for i := index - 1; i >= 0; i-- {
		raw, ok := paragraphs[i]
		if !ok {
			return false
		}
		if section := sectionPropertiesPattern.FindString(raw); section != "" {
			// A sectPr closes the previous section; its type does not describe
			// how the target's section starts. Read the next governing sectPr.
			kind := "nextPage"
			nearest := int(^uint(0) >> 1)
			for j, paragraph := range paragraphs {
				if j < index || j >= nearest {
					continue
				}
				if current := sectionPropertiesPattern.FindString(paragraph); current != "" {
					kind = sectionStartType(current)
					nearest = j
				}
			}
			return kind == "nextPage" || kind == "oddPage" || kind == "evenPage"
		}
		if !ooxmlpatch.IsSectionBoundaryPadding(raw) {
			return false
		}
		if ooxmlpatch.ParagraphPageBreakBefore(raw) {
			return true
		}
	}
	return false
}

// applySectionBreaksToDocumentXML synthesizes the template's section boundaries
// on the in-place repair path. A sectPr belongs to the section it closes, so a
// target's start type is written to its next governing sectPr, never the old one.
func applySectionBreaksToDocumentXML(documentXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, int) {
	if profile == nil || len(profile.Sections) == 0 {
		return documentXML, 0
	}
	spans := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(spans) == 0 {
		return documentXML, 0
	}
	plan := BuildRoleFormatPlan(profile, assignments)
	remapped := remapRoleAssignments(documentXML, assignments)
	hosts := map[int]string{}
	for i := range remapped {
		if i >= len(plan) {
			break
		}
		item := plan[i]
		if item.Flow == nil || item.Flow.SectionBreakType == "" {
			continue
		}
		idx := remapped[i].Index
		if idx <= 0 || idx >= len(spans) {
			continue // no paragraph before the target; cannot place a safe break
		}
		// The nearest non-blank paragraph owns the section break. Blank
		// paragraphs are page padding inserted for the heading's page break and
		// must stay blank so the blank-paragraph validation still passes.
		host := idx - 1
		for host >= 0 && ooxmlpatch.IsSectionBoundaryPadding(documentXML[spans[host][0]:spans[host][1]]) {
			host--
		}
		if host < 0 {
			continue
		}
		hostXML := documentXML[spans[host][0]:spans[host][1]]
		if !strings.HasPrefix(hostXML, "<w:p") {
			continue // the element before the target is not a paragraph
		}
		hosts[host] = item.Flow.SectionBreakType
	}
	if len(hosts) == 0 {
		return documentXML, 0
	}
	parts := make([]string, len(spans))
	for i, span := range spans {
		parts[i] = documentXML[span[0]:span[1]]
	}
	oldTail := terminalSectionProperties(documentXML)
	tail := oldTail
	if tail == "" {
		tail = `<w:sectPr>` + sectionBreakInner(profile, "nextPage") + `</w:sectPr>`
	}
	count := 0
	// First split all requested scopes. Copying the next sectPr preserves the
	// old scope's geometry, running parts and numbering, as Word does on insert.
	for host := range hosts {
		if sectionPropertiesPattern.MatchString(parts[host]) {
			continue
		}
		governing := tail
		for j := host + 1; j < len(parts); j++ {
			if section := sectionPropertiesPattern.FindString(parts[j]); section != "" {
				governing = section
				break
			}
		}
		inner := ""
		if end := strings.Index(governing, ">"); end >= 0 && !strings.HasSuffix(governing, "/>") {
			inner = strings.TrimSuffix(governing[end+1:], "</w:sectPr>")
		}
		parts[host] = addOrReplaceParagraphSectionProperties(parts[host], inner)
		count++
	}
	tailNeeded := oldTail != ""
	for host, breakType := range hosts {
		end := -1
		for j := host + 1; j < len(parts); j++ {
			if sectionPropertiesPattern.MatchString(parts[j]) {
				end = j
				break
			}
		}
		if end < 0 {
			next := updateExistingSectionType(tail, breakType)
			if next != tail || !tailNeeded {
				count++
			}
			tail, tailNeeded = next, true
			continue
		}
		original := parts[end]
		parts[end] = sectionPropertiesPattern.ReplaceAllStringFunc(original, func(section string) string {
			return updateExistingSectionType(section, breakType)
		})
		if parts[end] != original {
			count++
		}
	}
	var b strings.Builder
	last := 0
	for i, span := range spans {
		b.WriteString(documentXML[last:span[0]])
		b.WriteString(parts[i])
		last = span[1]
	}
	suffix := documentXML[last:]
	if oldTail != "" {
		suffix = strings.Replace(suffix, oldTail, tail, 1)
	} else if tailNeeded {
		suffix = strings.Replace(suffix, "</w:body>", tail+"</w:body>", 1)
	}
	b.WriteString(suffix)
	return b.String(), count
}

func terminalSectionProperties(documentXML string) string {
	sections := sectionPropertiesPattern.FindAllStringIndex(documentXML, -1)
	if len(sections) == 0 {
		return ""
	}
	last := sections[len(sections)-1]
	if strings.HasPrefix(strings.TrimSpace(documentXML[last[1]:]), "</w:body>") {
		return documentXML[last[0]:last[1]]
	}
	return ""
}

func sectionStartType(section string) string {
	if kind := sectionBreakTypeValue.FindStringSubmatch(section); len(kind) > 1 {
		return kind[1]
	}
	return "nextPage"
}

// updateExistingSectionType preserves references, numbering, columns and other
// unrelated properties, inserting the type at its schema position if absent.
func updateExistingSectionType(section, breakType string) string {
	if strings.HasSuffix(strings.TrimSpace(section), "/>") {
		end := strings.LastIndex(section, "/>")
		return section[:end] + `><w:type w:val="` + breakType + `"/></w:sectPr>`
	}
	decoder := xml.NewDecoder(strings.NewReader(section))
	depth, start, insert := 0, -1, -1
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err != nil {
			return section // Malformed section properties are not safe to rewrite.
		}
		switch v := token.(type) {
		case xml.StartElement:
			depth++
			if depth != 2 {
				continue
			}
			if v.Name.Local == "type" {
				for _, attr := range v.Attr {
					if attr.Name.Local == "val" && attr.Value == breakType {
						return section
					}
				}
				start = offset
			}
			if insert < 0 && v.Name.Local != "headerReference" && v.Name.Local != "footerReference" && v.Name.Local != "footnotePr" && v.Name.Local != "endnotePr" {
				insert = offset
			}
		case xml.EndElement:
			if depth == 2 && v.Name.Local == "type" && start >= 0 {
				return section[:start] + `<w:type w:val="` + breakType + `"/>` + section[int(decoder.InputOffset()):]
			}
			if depth == 1 {
				if breakType == "nextPage" {
					return section // The omitted type already means nextPage.
				}
				if insert < 0 {
					insert = offset
				}
				return section[:insert] + `<w:type w:val="` + breakType + `"/>` + section[insert:]
			}
			depth--
		}
	}
}

func sectionBreakInner(profile *templateprofile.Profile, breakType string) string {
	if breakType == "" {
		breakType = "nextPage"
	}
	return `<w:type w:val="` + breakType + `"/>` + buildPageSize(profile.PageSetup) + buildPageMargins(profile.PageSetup)
}

// applyBlankParagraphsBeforeToDocumentXML materializes the template's
// blank-paragraph spacing before a section label (references, acknowledgements,
// appendix). Blank paragraphs are empty so the blank-paragraph validation and
// the section-break host detection both treat them as page padding.
func applyBlankParagraphsBeforeToDocumentXML(documentXML string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) (string, int) {
	if profile == nil || len(profile.Sections) == 0 {
		return documentXML, 0
	}
	plan := BuildRoleFormatPlan(profile, assignments)
	remapped := remapRoleAssignments(documentXML, assignments)
	needed := map[int]int{}
	for i := range remapped {
		if i >= len(plan) {
			break
		}
		item := plan[i]
		if item.Flow == nil || item.Flow.BlankParagraphsBefore <= 0 {
			continue
		}
		if item.Role == "heading_1" {
			// Chapter-heading blank paragraphs are handled by applyHeadingBlanks,
			// which also relocates the page break onto the blank paragraph.
			continue
		}
		idx := remapped[i].Index
		if idx <= 0 {
			continue
		}
		needed[idx] = item.Flow.BlankParagraphsBefore
	}
	if len(needed) == 0 {
		return documentXML, 0
	}
	spans := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	toInsert := map[int]int{}
	for idx, want := range needed {
		if idx >= len(spans) {
			continue
		}
		existing := 0
		for j := idx - 1; j >= 0; j-- {
			seg := documentXML[spans[j][0]:spans[j][1]]
			if !strings.HasPrefix(seg, "<w:p") || !isHeadingBlank(seg) {
				break
			}
			existing++
		}
		if existing < want {
			toInsert[idx] = want - existing
		}
	}
	if len(toInsert) == 0 {
		return documentXML, 0
	}
	count := 0
	var b strings.Builder
	last := 0
	for i, span := range spans {
		b.WriteString(documentXML[last:span[0]])
		if n, ok := toInsert[i]; ok {
			for k := 0; k < n; k++ {
				b.WriteString(blankSectionParagraph())
			}
			count += n
		}
		b.WriteString(documentXML[span[0]:span[1]])
		last = span[1]
	}
	b.WriteString(documentXML[last:])
	return b.String(), count
}

func blankSectionParagraph() string {
	return "<w:p><w:r><w:t></w:t></w:r></w:p>"
}
