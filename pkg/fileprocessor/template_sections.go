package fileprocessor

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// splitTemplateBackMatterSections creates missing section boundaries without
// adding or deleting paragraphs. Header/footer relationships are subsequently
// mapped by copyTemplateHeaderFooterPackage, using the new semantic sections.
func splitTemplateBackMatterSections(documentXML string, rules map[string]templateprofile.SectionRule) (string, int, error) {
	type span struct{ start, end int }
	var paragraphs []span
	decoder := xml.NewDecoder(strings.NewReader(documentXML))
	depth, bodyDepth, start := 0, -1, -1
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", 0, fmt.Errorf("parse section boundaries: %w", err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			depth++
			if token.Name.Local == "body" {
				bodyDepth = depth
			}
			if token.Name.Local == "p" && depth == bodyDepth+1 {
				start = offset
			}
		case xml.EndElement:
			if token.Name.Local == "p" && depth == bodyDepth+1 && start >= 0 {
				paragraphs = append(paragraphs, span{start, int(decoder.InputOffset())})
				start = -1
			}
			depth--
		}
	}
	sectPattern := regexp.MustCompile(`(?s)<w:sectPr\b(?:[^>]*/>|[^>]*>.*?</w:sectPr>)`)
	pprPattern := regexp.MustCompile(`(?s)<w:pPr\b[^>]*>.*?</w:pPr>`)
	typePattern := regexp.MustCompile(`<w:type\b[^>]*/>`)
	changed := 0
	for i := len(paragraphs) - 1; i > 0; i-- {
		current := paragraphs[i]
		text := strings.Join(extractDocxTextNodes(documentXML[current.start:current.end]), "")
		key := ""
		switch {
		case isReferencesTitleText(text):
			key = "references_title"
		case isAcknowledgementsTitleText(text):
			key = "acknowledgements_title"
		case isAppendixTitleKW(text) && len([]rune(text)) < 60:
			key = "appendix_title"
		}
		rule, ok := rules[key]
		if !ok || !rule.SectionBreak {
			continue
		}
		previous := paragraphs[i-1]
		before := documentXML[previous.start:previous.end]
		if strings.TrimSpace(documentXML[previous.end:current.start]) != "" {
			return "", 0, fmt.Errorf("no adjacent paragraph host for %s section boundary", key)
		}
		// Empty padding may separate the title from its existing boundary. Raw
		// gaps also matter: the paragraph inventory omits tables/content controls.
		existingBoundary := false
		for j, next := i-1, current.start; j >= 0; j-- {
			candidate := paragraphs[j]
			if strings.TrimSpace(documentXML[candidate.end:next]) != "" {
				break
			}
			raw := documentXML[candidate.start:candidate.end]
			if sectPattern.MatchString(raw) {
				existingBoundary = true
				break
			}
			if !ooxmlpatch.IsSectionBoundaryPadding(raw) {
				break
			}
			next = candidate.start
		}
		if existingBoundary {
			continue
		}
		// The enclosing section's properties belong to its ending paragraph/body.
		location := sectPattern.FindStringIndex(documentXML[current.start:])
		if location == nil {
			return "", 0, fmt.Errorf("missing enclosing section for %s", key)
		}
		sectionStart, sectionEnd := current.start+location[0], current.start+location[1]
		outgoing := documentXML[sectionStart:sectionEnd]
		incoming := outgoing
		// A restart belongs to the original section start, not to a new split
		// inside it. Keep numbering continuous across the inserted boundary.
		pageNumbers := regexp.MustCompile(`<w:pgNumType\b[^>]*/>`)
		incoming = pageNumbers.ReplaceAllStringFunc(incoming, func(tag string) string { return removeStrictXMLAttributeFold(tag, "w:start") })
		if rule.SectionBreakType != "" {
			switch rule.SectionBreakType {
			case "nextPage", "oddPage", "evenPage", "continuous":
			default:
				return "", 0, fmt.Errorf("unsupported section type %q", rule.SectionBreakType)
			}
			tag := `<w:type w:val="` + rule.SectionBreakType + `"/>`
			if typePattern.MatchString(incoming) {
				incoming = typePattern.ReplaceAllString(incoming, tag)
			} else {
				incoming = strings.Replace(incoming, "</w:sectPr>", tag+"</w:sectPr>", 1)
			}
		}
		// The original section keeps its properties; the incoming section gets its
		// own references during the relationship-aware template copy immediately next.
		documentXML = documentXML[:sectionStart] + incoming + documentXML[sectionEnd:]
		if strings.HasSuffix(before, "/>") {
			before = strings.TrimSuffix(before, "/>") + "></w:p>"
		}
		ppr := pprPattern.FindString(before)
		if ppr != "" {
			before = strings.Replace(before, ppr, strings.TrimSuffix(ppr, "</w:pPr>")+outgoing+"</w:pPr>", 1)
		} else {
			before = strings.Replace(before, "<w:pPr/>", "", 1)
			end := strings.Index(before, ">") + 1
			before = before[:end] + "<w:pPr>" + outgoing + "</w:pPr>" + before[end:]
		}
		documentXML = documentXML[:previous.start] + before + documentXML[previous.end:]
		changed++
	}
	return documentXML, changed, nil
}

// materializeCopiedPageNumbers converts numeric sample footer labels into PAGE
// fields, including both DrawingML and VML fallback representations.
func materializeCopiedPageNumbers(entries map[string][]byte, parts map[string]bool) {
	numbers := regexp.MustCompile(`^[0-9]{1,3}$`)
	node := regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
	for part, allowed := range parts {
		if !allowed || !strings.HasPrefix(part, "word/footer") {
			continue
		}
		raw := string(entries[part])
		if strings.Contains(raw, "<w:instrText") || strings.Contains(raw, "<w:fldSimple") {
			continue
		}
		texts := extractDocxTextNodes(raw)
		sample := ""
		valid := true
		for _, text := range texts {
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			if !numbers.MatchString(text) || (sample != "" && sample != text) {
				valid = false
				break
			}
			sample = text
		}
		if !valid || sample == "" {
			continue
		}
		entries[part] = []byte(node.ReplaceAllStringFunc(raw, func(tag string) string {
			match := node.FindStringSubmatch(tag)
			if !numbers.MatchString(strings.TrimSpace(match[1])) {
				return tag
			}
			return `<w:fldChar w:fldCharType="begin" w:dirty="true"/><w:instrText xml:space="preserve"> PAGE </w:instrText><w:fldChar w:fldCharType="separate"/>` + tag + `<w:fldChar w:fldCharType="end"/>`
		}))
	}
}
