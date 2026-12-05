package fileprocessor

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// repairLayoutBounds constrains tables and paired header labels to the actual
// section text area, without changing their contents or table borders.
func repairLayoutBounds(entries map[string][]byte) (bool, error) {
	doc := string(entries["word/document.xml"])
	sections := regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>`).FindAllStringIndex(doc, -1)
	widths := map[string]int{}
	widthFor := func(sec string) int { return extractDocxMinimumContentWidth(sec) }
	for _, loc := range sections {
		sec := doc[loc[0]:loc[1]]
		width := widthFor(sec)
		if width <= 0 {
			continue
		}
		for _, part := range resolveDocumentHeaderFooterPartNames(entries, extractHeaderFooterReferenceTags(sec)) {
			if widths[part] == 0 || width < widths[part] {
				widths[part] = width
			}
		}
	}
	changed := false
	tables := regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`).FindAllStringIndex(doc, -1)
	for i := len(tables) - 1; i >= 0; i-- {
		loc := tables[i]
		table := doc[loc[0]:loc[1]]
		if strings.Count(table, "<w:tbl>") > 1 {
			continue
		}
		width := 0
		for _, sec := range sections {
			if sec[0] >= loc[1] {
				width = widthFor(doc[sec[0]:sec[1]])
				break
			}
		}
		if width <= 0 {
			continue
		}
		indent := regexp.MustCompile(`<w:tblInd\b[^>]*/>`)
		tag := indent.FindString(table)
		n, _ := extractDocxTagAttrInt(tag, "w:w")
		if n < 0 {
			table = indent.ReplaceAllString(table, `<w:tblInd w:w="0" w:type="dxa"/>`)
			n = 0
		}
		width -= n
		if width <= 0 {
			return false, fmt.Errorf("table indent exceeds section text area")
		}
		updated, err := normalizeDocxTableToMaxWidth(table, width)
		if err != nil {
			return false, err
		}
		if updated != doc[loc[0]:loc[1]] {
			doc = doc[:loc[0]] + updated + doc[loc[1]:]
			changed = true
		}
		// Earlier tables retain original offsets; section offsets must track edits.
		delta := len(updated) - (loc[1] - loc[0])
		for j := range sections {
			if sections[j][0] >= loc[1] {
				sections[j][0] += delta
				sections[j][1] += delta
			}
		}
	}
	entries["word/document.xml"] = []byte(doc)
	paras := regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	spaces := regexp.MustCompile(`<w:t(?: [^>]*)?>[ ]{4,}</w:t>`)
	ptab := regexp.MustCompile(`<w:ptab\b[^>]*/>`)
	tabs := regexp.MustCompile(`(?s)<w:tabs\b[^>]*>.*?</w:tabs>`)
	for part, width := range widths {
		if !strings.HasPrefix(part, "word/header") {
			continue
		}
		raw := string(entries[part])
		updated := paras.ReplaceAllStringFunc(raw, func(p string) string {
			if strings.Contains(p, "STYLEREF") {
				if (!spaces.MatchString(p) && !ptab.MatchString(p)) || len(extractDocxTextNodes(p)) < 2 {
					return p
				}
				p = spaces.ReplaceAllString(p, `<w:tab/>`)
				p = ptab.ReplaceAllString(p, `<w:tab/>`)
			} else {
				normalized, safe := normalizeHeaderLabelGap(p)
				if !safe {
					return p
				}
				p = normalized
			}
			stop := `<w:tabs><w:tab w:val="right" w:pos="` + strconv.Itoa(width) + `"/></w:tabs>`
			if tabs.MatchString(p) {
				return tabs.ReplaceAllString(p, stop)
			}
			if strings.Contains(p, "<w:pPr>") {
				return strings.Replace(p, "<w:pPr>", "<w:pPr>"+stop, 1)
			}
			end := strings.Index(p, ">") + 1
			return p[:end] + "<w:pPr>" + stop + "</w:pPr>" + p[end:]
		})
		// WPS positions STYLEREF text after tab calculation. A borderless
		// fixed-width two-cell header keeps evaluated titles inside the margin.
		updated = paras.ReplaceAllStringFunc(updated, func(p string) string {
			if !strings.Contains(p, "STYLEREF") || !strings.Contains(p, "<w:tab/>") {
				return p
			}
			runs := regexp.MustCompile(`(?s)<w:r\b[^>]*>.*?</w:r>`)
			prPattern := regexp.MustCompile(`(?s)<w:rPr\b[^>]*>.*?</w:rPr>`)
			left, right := "", ""
			seen := false
			for _, run := range runs.FindAllString(p, -1) {
				if at := strings.Index(run, "<w:tab/>"); at >= 0 {
					pr := prPattern.FindString(run)
					prefix := run[:at]
					suffix := run[at+len("<w:tab/>"):]
					left += prefix + "</w:r>"
					right += "<w:r>" + pr + suffix
					seen = true
				} else if seen {
					right += run
				} else {
					left += run
				}
			}
			if !seen {
				return p
			}
			cell := func(body string, w int, align string) string {
				return `<w:tc><w:tcPr><w:tcW w:type="dxa" w:w="` + strconv.Itoa(w) + `"/></w:tcPr><w:p><w:pPr><w:jc w:val="` + align + `"/><w:spacing w:before="0" w:after="0"/></w:pPr>` + body + `</w:p></w:tc>`
			}
			first := width * 3 / 5
			last := width - first
			return `<w:tbl><w:tblPr><w:tblW w:type="dxa" w:w="` + strconv.Itoa(width) + `"/><w:tblBorders><w:top w:val="nil"/><w:left w:val="nil"/><w:bottom w:val="single" w:sz="4"/><w:right w:val="nil"/><w:insideH w:val="nil"/><w:insideV w:val="nil"/></w:tblBorders><w:tblLayout w:type="fixed"/><w:tblCellMar><w:top w:w="0" w:type="dxa"/><w:left w:w="0" w:type="dxa"/><w:bottom w:w="0" w:type="dxa"/><w:right w:w="0" w:type="dxa"/></w:tblCellMar></w:tblPr><w:tblGrid><w:gridCol w:w="` + strconv.Itoa(first) + `"/><w:gridCol w:w="` + strconv.Itoa(last) + `"/></w:tblGrid><w:tr>` + cell(left, first, "left") + cell(right, last, "right") + `</w:tr></w:tbl><w:p/>`
		})
		if updated != raw {
			entries[part] = []byte(updated)
			changed = true
		}
	}
	return changed, nil
}
