package templateapply

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

// TOCPageObservation must come from pagination of the exact input DOCX.
// PageLabel is the printed label, which can differ from PhysicalPage.
type TOCPageObservation struct {
	NodeID       string `json:"node_id"`
	Anchor       string `json:"anchor"`
	CachedText   string `json:"cached_text"`
	CachedPage   string `json:"cached_page"`
	PageLabel    string `json:"page_label"`
	PhysicalPage int    `json:"physical_page"`
}

type TOCPageEvidence struct {
	DocumentSHA256 string               `json:"document_sha256"`
	PDFSHA256      string               `json:"pdf_sha256"`
	Engine         string               `json:"engine"`
	PageCount      int                  `json:"page_count"`
	Observations   []TOCPageObservation `json:"observations"`
}

// ApplyObservedTOCPageCaches edits only one linked TOC page-result text, either
// PAGEREF or a native TOC's literal result. Invalid observations reject the batch.
// The caller must paginate the output again: changed label widths may repaginate.
func ApplyObservedTOCPageCaches(path string, evidence TOCPageEvidence) ([]TOCPageObservation, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read TOC input: %w", err)
	}
	hash := sha256.Sum256(data)
	pdfHash, hashErr := hex.DecodeString(evidence.PDFSHA256)
	if !strings.EqualFold(evidence.DocumentSHA256, hex.EncodeToString(hash[:])) || hashErr != nil || len(pdfHash) != sha256.Size || strings.TrimSpace(evidence.Engine) == "" || evidence.PageCount < 1 {
		return nil, fmt.Errorf("TOC page evidence does not bind the current document and rendered PDF")
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open TOC input: %w", err)
	}
	doc, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	links, paragraphIDs, bookmarks, err := readTOCPageBindings(string(doc))
	if err != nil {
		return nil, err
	}
	type edit struct {
		start, end  int
		observation TOCPageObservation
	}
	var edits []edit
	seen := map[string]bool{}
	for _, observation := range evidence.Observations {
		matches := links[observation.NodeID]
		if seen[observation.NodeID] || len(matches) != 1 {
			return nil, fmt.Errorf("TOC page target %s is missing, duplicated or ambiguous", observation.NodeID)
		}
		seen[observation.NodeID] = true
		link := matches[0]
		if err := validateTOCPageTarget(observation.NodeID, link, paragraphIDs[observation.NodeID], len(matches), bookmarks[link.anchor]); err != nil {
			return nil, err
		}
		if link.anchor != observation.Anchor || link.text != observation.CachedText || link.page != observation.CachedPage {
			return nil, fmt.Errorf("TOC page target %s cache or field scope is unsupported", observation.NodeID)
		}
		if !ValidTOCPageLabel(observation.PageLabel) || observation.PhysicalPage < 1 || observation.PhysicalPage > evidence.PageCount {
			return nil, fmt.Errorf("TOC page observation %s is invalid or not bound to its PAGEREF", observation.NodeID)
		}
		if observation.CachedPage != observation.PageLabel {
			edits = append(edits, edit{start: link.pageStart, end: link.pageEnd, observation: observation})
		}
	}
	if len(edits) == 0 {
		return nil, nil
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	updated := string(doc)
	for _, edit := range edits {
		updated = updated[:edit.start] + edit.observation.PageLabel + updated[edit.end:]
	}
	if err := pkg.Set("word/document.xml", []byte(updated)); err != nil {
		return nil, err
	}
	if err := pkg.Write(path); err != nil {
		return nil, fmt.Errorf("write TOC page caches: %w", err)
	}
	applied := make([]TOCPageObservation, 0, len(edits))
	for i := len(edits) - 1; i >= 0; i-- {
		applied = append(applied, edits[i].observation)
	}
	return applied, nil
}

type tocPageLink struct {
	anchor, text, page                string
	pageStart, pageEnd, pageTextCount int
	literalPageTextCount, tabs        int
	markers, codes                    []string
	inTOC, external, unsupported      bool
	fallbackID                        bool
	titleTexts                        []tocTitleTextSpan
}

// Token offsets address live XML text only. Regex matches in comments, CDATA,
// attributes or revision ancestors cannot authorize a cached-result edit.
func readTOCPageBindings(raw string) (map[string][]*tocPageLink, map[string]int, map[string]int, error) {
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	const word2010NS = "http://schemas.microsoft.com/office/word/2010/wordml"
	const relNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	links, paragraphIDs, bookmarks := map[string][]*tocPageLink{}, map[string]int{}, map[string]int{}
	invalidBookmarks := map[string]bool{}
	type field struct {
		code                   string
		result, simple, unsafe bool
		owner                  *tocPageLink
	}
	type paragraph struct {
		id            string
		allowFallback bool
		links         []*tocPageLink
		nativeText    string
		ordinal       int
	}
	var fields []field
	var paragraphs []paragraph
	var elements []xml.Name
	var active *tocPageLink
	var textLink *tocPageLink
	text, textStart, textDepth, instructionDepth := "", 0, 0, 0
	nativeTextDepth, paragraphOrdinal := 0, 0
	textIsResult, textIsLiteral, textPreserveSpace := false, false, false
	depth, unsafeAncestors, foreignAncestors, hyperlinkDepth, roots := 0, 0, 0, 0, 0
	unsafeElement := func(name xml.Name) bool {
		return name.Space == wordNS && (name.Local == "del" || name.Local == "ins" || name.Local == "moveFrom" || name.Local == "moveTo" || name.Local == "txbxContent")
	}
	attribute := func(element xml.StartElement, namespace, local string) string {
		value, count := "", 0
		for _, attr := range element.Attr {
			if attr.Name.Space == namespace && attr.Name.Local == local {
				value, count = attr.Value, count+1
			}
		}
		if count != 1 {
			return ""
		}
		return value
	}
	decoder := xml.NewDecoder(strings.NewReader(raw))
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			if roots != 1 || depth != 0 || len(fields) != 0 || active != nil {
				return nil, nil, nil, fmt.Errorf("TOC page document or field scopes are unbalanced")
			}
			anchors := map[string]int{}
			for _, matches := range links {
				for _, link := range matches {
					if link.inTOC {
						anchors[link.anchor]++
					}
				}
			}
			for _, matches := range links {
				for _, link := range matches {
					if (link.fallbackID || link.literalPageTextCount > 0) && anchors[link.anchor] != 1 {
						link.unsupported = true
					}
				}
			}
			for name := range invalidBookmarks {
				bookmarks[name] = 0
			}
			return links, paragraphIDs, bookmarks, nil
		}
		if err != nil {
			return nil, nil, nil, fmt.Errorf("parse TOC page document XML: %w", err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			attributeNames := map[xml.Name]bool{}
			for _, attr := range element.Attr {
				if attributeNames[attr.Name] {
					return nil, nil, nil, fmt.Errorf("TOC page XML has duplicate expanded attributes")
				}
				attributeNames[attr.Name] = true
			}
			parent := xml.Name{}
			if len(elements) > 0 {
				parent = elements[len(elements)-1]
			}
			elements = append(elements, element.Name)
			depth++
			if depth == 1 {
				roots++
				if element.Name.Space != wordNS || element.Name.Local != "document" {
					return nil, nil, nil, fmt.Errorf("TOC page input is not a Word document")
				}
			}
			if strings.HasPrefix(raw[offset:], "<w:") != (element.Name.Space == wordNS) {
				return nil, nil, nil, fmt.Errorf("TOC page cache writer requires canonical Word namespaces")
			}
			if textDepth > 0 && textLink != nil {
				textLink.unsupported = true
			}
			if unsafeElement(element.Name) {
				unsafeAncestors++
				if len(fields) > 0 {
					fields[len(fields)-1].unsafe = true
				}
				if active != nil {
					active.unsupported = true
				}
			}
			if element.Name.Space != wordNS {
				foreignAncestors++
				continue
			}
			outsideRun := parent.Space != wordNS || parent.Local != "r"
			if (element.Name.Local == "fldChar" || element.Name.Local == "instrText" || element.Name.Local == "t") && (outsideRun || foreignAncestors > 0) {
				// Math runs can contain Word fields elsewhere in the document.
				// Such a field cannot authorize a linked TOC cache edit here.
				if active != nil {
					active.unsupported = true
				}
				if len(fields) > 0 {
					fields[len(fields)-1].unsafe = true
				}
			}
			switch element.Name.Local {
			case "p":
				id := attribute(element, word2010NS, "paraId")
				legacyID := attribute(element, wordNS, "paraId")
				if id != "" && legacyID != "" {
					id = ""
				} else if id == "" {
					id = legacyID
				}
				idAttributes := 0
				for _, attr := range element.Attr {
					if attr.Name.Local == "paraId" {
						idAttributes++
					}
				}
				valid := id != "" && idAttributes == 1
				for _, c := range id {
					valid = valid && (c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')
				}
				if valid {
					id = "p:" + id
					paragraphIDs[id]++
				} else {
					id = ""
				}
				paragraphOrdinal++
				paragraphs = append(paragraphs, paragraph{id: id, allowFallback: idAttributes == 0, ordinal: paragraphOrdinal})
			case "bookmarkStart":
				inTOC := false
				for _, field := range fields {
					code := strings.Fields(field.code)
					inTOC = inTOC || field.result && len(code) > 0 && strings.EqualFold(code[0], "TOC")
				}
				if name := attribute(element, wordNS, "name"); name != "" {
					bookmarks[name]++
					if inTOC || foreignAncestors > 0 || unsafeAncestors > 0 {
						invalidBookmarks[name] = true
					}
				}
			case "hyperlink":
				hyperlinkDepth++
				if active != nil {
					active.unsupported = true
					continue
				}
				active = &tocPageLink{anchor: attribute(element, wordNS, "anchor"), unsupported: unsafeAncestors > 0 || foreignAncestors > 0 || parent.Space != wordNS || parent.Local != "p"}
				for _, attr := range element.Attr {
					active.external = active.external || attr.Name.Space == relNS && attr.Name.Local == "id"
				}
				for _, field := range fields {
					code := strings.Fields(field.code)
					active.inTOC = active.inTOC || field.result && len(code) > 0 && strings.EqualFold(code[0], "TOC")
					active.unsupported = active.unsupported || field.unsafe
				}
				if len(paragraphs) > 0 {
					paragraph := &paragraphs[len(paragraphs)-1]
					paragraph.links = append(paragraph.links, active)
				}
			case "fldSimple":
				fields = append(fields, field{code: attribute(element, wordNS, "instr"), result: true, simple: true, unsafe: unsafeAncestors > 0 || foreignAncestors > 0, owner: active})
				if active != nil {
					active.unsupported = true
				}
			case "fldChar":
				kind := attribute(element, wordNS, "fldCharType")
				if active != nil {
					active.markers = append(active.markers, kind)
				}
				switch kind {
				case "begin":
					fields = append(fields, field{owner: active, unsafe: unsafeAncestors > 0 || foreignAncestors > 0 || outsideRun})
				case "separate":
					if len(fields) == 0 || fields[len(fields)-1].result || fields[len(fields)-1].simple {
						return nil, nil, nil, fmt.Errorf("TOC page field separator is outside its instruction")
					}
					fields[len(fields)-1].result = true
				case "end":
					if len(fields) == 0 || fields[len(fields)-1].simple {
						return nil, nil, nil, fmt.Errorf("TOC page field end is outside its scope")
					}
					last := fields[len(fields)-1]
					if last.owner != nil {
						last.owner.codes = append(last.owner.codes, last.code)
					}
					fields = fields[:len(fields)-1]
				default:
					return nil, nil, nil, fmt.Errorf("TOC page field marker is invalid")
				}
			case "instrText":
				instructionDepth = depth
			case "tab":
				if active != nil && !outsideRun {
					active.tabs++
				}
			case "t":
				for _, field := range fields {
					code := strings.Fields(field.code)
					if field.result && len(code) > 0 && strings.EqualFold(code[0], "TOC") {
						nativeTextDepth = depth
					}
				}
				if active != nil {
					text, textStart, textDepth, textLink = "", int(decoder.InputOffset()), depth, active
					textPreserveSpace = attribute(element, "http://www.w3.org/XML/1998/namespace", "space") == "preserve"
					textIsResult = len(fields) > 0 && fields[len(fields)-1].result && fields[len(fields)-1].owner == active
					textIsLiteral = false
					if len(fields) == 1 && fields[0].result && !fields[0].simple && fields[0].owner == nil && active.tabs == 1 && len(active.markers) == 0 {
						code := strings.Fields(fields[0].code)
						textIsLiteral = len(code) > 0 && strings.EqualFold(code[0], "TOC")
					}
					if len(active.markers) >= 3 {
						active.unsupported = true
					}
				}
			}
		case xml.CharData:
			if nativeTextDepth > 0 && len(paragraphs) > 0 {
				paragraphs[len(paragraphs)-1].nativeText += string(element)
			}
			if active != nil && strings.HasPrefix(raw[offset:], "<![CDATA[") {
				active.unsupported = true
			}
			if instructionDepth > 0 && len(fields) > 0 && !fields[len(fields)-1].result {
				fields[len(fields)-1].code += string(element)
			}
			if textDepth > 0 {
				text += string(element)
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			if active != nil {
				active.unsupported = true
			}
		case xml.EndElement:
			if element.Name.Space != wordNS {
				foreignAncestors--
			}
			if element.Name.Space == wordNS {
				switch element.Name.Local {
				case "p":
					paragraph := paragraphs[len(paragraphs)-1]
					id := paragraph.id
					// A missing link is an unsupported row, never permission to
					// shrink the native TOC cohort before pagination verification.
					if len(paragraph.links) == 0 && strings.TrimSpace(paragraph.nativeText) != "" {
						id = fmt.Sprintf("toc-unlinked:%d", paragraph.ordinal)
						paragraphIDs[id]++
						paragraph.links = append(paragraph.links, &tocPageLink{text: paragraph.nativeText, inTOC: true, unsupported: true})
					}
					if id == "" && paragraph.allowFallback && len(paragraph.links) == 1 && paragraph.links[0].inTOC && paragraph.links[0].anchor != "" {
						id = "toc:" + paragraph.links[0].anchor
						paragraphIDs[id]++
						paragraph.links[0].fallbackID = true
					}
					for _, link := range paragraph.links {
						links[id] = append(links[id], link)
					}
					paragraphs = paragraphs[:len(paragraphs)-1]
				case "hyperlink":
					hyperlinkDepth--
					if hyperlinkDepth == 0 {
						active = nil
					}
				case "fldSimple":
					if len(fields) == 0 || !fields[len(fields)-1].simple {
						return nil, nil, nil, fmt.Errorf("TOC page simple field is unbalanced")
					}
					fields = fields[:len(fields)-1]
				case "instrText":
					instructionDepth = 0
				case "t":
					if nativeTextDepth == depth {
						nativeTextDepth = 0
					}
					if depth == textDepth && textLink != nil {
						textLink.text += text
						if textLink.tabs == 0 && len(textLink.markers) == 0 {
							textLink.titleTexts = append(textLink.titleTexts, tocTitleTextSpan{start: textStart, end: offset, text: text, preserveSpace: textPreserveSpace})
						}
						if textIsResult {
							textLink.pageTextCount++
							textLink.page, textLink.pageStart, textLink.pageEnd = text, textStart, offset
						}
						if textIsLiteral && strings.TrimSpace(text) != "" {
							textLink.literalPageTextCount++
							textLink.page, textLink.pageStart, textLink.pageEnd = text, textStart, offset
						}
						text, textDepth, textLink = "", 0, nil
					}
				}
			}
			if unsafeElement(element.Name) {
				unsafeAncestors--
			}
			depth--
			elements = elements[:len(elements)-1]
		}
	}
}

// ValidTOCPageLabel accepts positive decimal or canonical Roman printed labels.
func ValidTOCPageLabel(value string) bool {
	if number, err := strconv.Atoi(value); err == nil {
		return number > 0 && strconv.Itoa(number) == value
	}
	if value == "" || (value != strings.ToUpper(value) && value != strings.ToLower(value)) {
		return false
	}
	upper := strings.ToUpper(value)
	values := []struct {
		number int
		digits string
	}{{1000, "M"}, {900, "CM"}, {500, "D"}, {400, "CD"}, {100, "C"}, {90, "XC"}, {50, "L"}, {40, "XL"}, {10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"}}
	number, rest := 0, upper
	for _, item := range values {
		for strings.HasPrefix(rest, item.digits) {
			number += item.number
			rest = strings.TrimPrefix(rest, item.digits)
		}
	}
	if rest != "" || number < 1 || number > 3999 {
		return false
	}
	var canonical strings.Builder
	for _, item := range values {
		for number >= item.number {
			canonical.WriteString(item.digits)
			number -= item.number
		}
	}
	return canonical.String() == upper
}
