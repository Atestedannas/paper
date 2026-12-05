package templateapply

import (
	"encoding/xml"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// TOCPageTabRepair clears competing left stops while retaining the explicitly
// declared right page-number stop and the complete original field content.
type TOCPageTabRepair struct {
	NodeID  string                  `json:"node_id"`
	Right   templateprofile.TabStop `json:"right_stop"`
	Cleared []int                   `json:"cleared_positions"`
}

var tocPageTabsElement = regexp.MustCompile(`(?s)<w:tabs\b[^>]*(?:/>|>.*?</w:tabs>)`)
var tocPageTabElement = regexp.MustCompile(`(?s)<w:tab\b[^>]*(?:/>|>\s*</w:tab>)`)
var tocPageTabPosition = regexp.MustCompile(`\bw:pos\s*=\s*["'](-?[0-9]+)["']`)
var tocPagePPr = regexp.MustCompile(`(?s)<w:pPr\b[^>]*(?:/>|>.*?</w:pPr>)`)
var tocPageFieldMarker = regexp.MustCompile(`<w:fldChar\b[^>]*>`)
var tocPageLabel = regexp.MustCompile(`^(?:[0-9]+|[IVXLCDMivxlcdm]+)$`)

func onePAGEREFPageTab(link string) bool {
	tabs := tocPageTabElement.FindAllStringIndex(link, -1)
	fields := tocPageFieldMarker.FindAllStringIndex(link, -1)
	if len(tabs) != 1 || len(fields) != 3 || tabs[0][1] > fields[0][0] {
		return false
	}
	return onePAGEREFPageField(link)
}

func onePAGEREFPageField(link string) bool {
	fields := tocPageFieldMarker.FindAllStringIndex(link, -1)
	if len(fields) != 3 {
		return false
	}
	for i, kind := range []string{"begin", "separate", "end"} {
		if pagerefFieldKind(link[fields[i][0]:fields[i][1]]) != kind {
			return false
		}
	}
	var value strings.Builder
	for _, text := range tocNumberText.FindAllStringSubmatch(link[fields[1][1]:fields[2][0]], -1) {
		value.WriteString(html.UnescapeString(text[1]))
	}
	return tocPageLabel.MatchString(strings.TrimSpace(value.String())) && len(tocNumberText.FindAllString(link[fields[2][1]:], -1)) == 0
}

func pagerefFieldKind(tag string) string {
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	decoder := xml.NewDecoder(strings.NewReader(`<root xmlns:w="` + wordNS + `">` + tag))
	if _, err := decoder.Token(); err != nil {
		return ""
	}
	token, err := decoder.Token()
	if err != nil {
		return ""
	}
	element, ok := token.(xml.StartElement)
	if !ok || element.Name.Space != wordNS || element.Name.Local != "fldChar" {
		return ""
	}
	kind, count := "", 0
	for _, attr := range element.Attr {
		if attr.Name.Space == wordNS && attr.Name.Local == "fldCharType" {
			kind, count = attr.Value, count+1
		}
	}
	if count != 1 {
		return ""
	}
	return kind
}

// NormalizeTOCPageTabs handles only complete linked TOC entries with one
// PAGEREF separator, one explicit right stop, and competing left stops.
func NormalizeTOCPageTabs(path string) ([]TOCPageTabRepair, error) {
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	doc, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	styles, _ := pkg.Get("word/styles.xml")
	sets := templateprofile.ResolveDocumentTabStops(string(doc), string(styles))
	snapshot := paperast.ExtractDocumentXML(string(doc))
	widths := map[string]int{}
	for _, section := range snapshot.Sections {
		width, e1 := strconv.Atoi(section.PageWidthTwips)
		left, e2 := strconv.Atoi(section.MarginLeftTwips)
		right, e3 := strconv.Atoi(section.MarginRightTwips)
		gutter, e4 := strconv.Atoi(section.GutterTwips)
		if e1 == nil && e2 == nil && e3 == nil && e4 == nil && width > 0 && left >= 0 && right >= 0 && gutter >= 0 {
			widths[section.ID] = width - left - right - gutter
		}
	}
	ids := map[string]int{}
	for _, n := range snapshot.Nodes {
		if n.NodeType == "paragraph" {
			ids[n.NodeID]++
		}
	}
	eligible := map[int]paperast.Node{}
	for _, n := range snapshot.Nodes {
		if n.NodeType != "paragraph" || ids[n.NodeID] != 1 || n.SectionID != "toc" || n.SemanticRole != "toc_entry" || len(n.HyperlinkAnchors) != 1 || len(n.HyperlinkIDs) != 0 || len(n.FieldCodes) != 1 {
			continue
		}
		complete, conflict := false, false
		for _, e := range n.Evidence {
			complete = complete || e == "ooxml:toc_field_result"
			conflict = conflict || strings.HasPrefix(e, "conflict:")
		}
		code := strings.Fields(n.FieldCodes[0])
		if !complete || conflict || len(code) < 2 || !strings.EqualFold(code[0], "PAGEREF") || strings.Trim(code[1], `"`) != n.HyperlinkAnchors[0] {
			continue
		}
		eligible[n.Index] = n
	}
	repairs := []TOCPageTabRepair{}
	var patchErr error
	index := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(string(doc), func(p string) string {
		index++
		n, ok := eligible[index]
		if !ok {
			return p
		}
		if strings.Contains(p, "<w:pPrChange") || strings.Contains(p, "<w:bidi") {
			return p
		}
		links := tocNumberHyperlink.FindAllString(p, -1)
		if len(links) != 1 || !onePAGEREFPageTab(links[0]) || len(tocPageTabElement.FindAllString(tocPagePPr.ReplaceAllString(p, ""), -1)) != 1 {
			return p
		}
		set := sets[index]
		if set.State != "resolved" {
			return p
		}
		right := templateprofile.TabStop{}
		rightCount := 0
		for _, tab := range set.Stops {
			if tab.Alignment == "right" {
				right = tab
				rightCount++
			}
		}
		if rightCount != 1 || right.Position <= 0 || right.Position > widths[n.PageSectionID] {
			return p
		}
		cleared := []int{}
		for _, tab := range set.Stops {
			if tab == right || tab.Position < 0 {
				continue
			}
			if tab.Alignment != "left" || tab.Position >= right.Position {
				return p
			}
			cleared = append(cleared, tab.Position)
		}
		if len(cleared) == 0 {
			return p
		}
		next, err := clearTOCPageTabPositions(p, cleared)
		if err != nil {
			patchErr = fmt.Errorf("clear TOC page stop %s: %w", n.NodeID, err)
			return p
		}
		repairs = append(repairs, TOCPageTabRepair{NodeID: n.NodeID, Right: right, Cleared: cleared})
		return next
	})
	if patchErr != nil {
		return nil, patchErr
	}
	if len(repairs) == 0 {
		return nil, nil
	}
	final := templateprofile.ResolveDocumentTabStops(updated, string(styles))
	byID := map[string]int{}
	for _, n := range paperast.ExtractDocumentXML(updated).Nodes {
		byID[n.NodeID] = n.Index
	}
	for _, repair := range repairs {
		idx, found := byID[repair.NodeID]
		if !found || !TOCPageTabsVerified(final[idx], repair) {
			return nil, fmt.Errorf("TOC page stop repair %s could not be verified", repair.NodeID)
		}
	}
	pkg.Set("word/document.xml", []byte(updated))
	if err := pkg.Write(path); err != nil {
		return nil, err
	}
	return repairs, nil
}

// TOCPageTabsVerified checks the retained right stop and the absence of every
// competing positive stop, using newly resolved final-file formatting.
func TOCPageTabsVerified(set templateprofile.TabStopSet, repair TOCPageTabRepair) bool {
	if set.State != "resolved" || repair.Right.Alignment != "right" || repair.Right.Position <= 0 || len(repair.Cleared) == 0 {
		return false
	}
	found := false
	for _, tab := range set.Stops {
		if tab == repair.Right {
			found = true
			continue
		}
		if tab.Position >= 0 {
			return false
		}
	}
	return found
}

func clearTOCPageTabPositions(p string, positions []int) (string, error) {
	ppr := tocPagePPr.FindString(p)
	if ppr == "" {
		ppr = "<w:pPr/>"
	}
	entries := map[int]string{}
	for _, tab := range tocPageTabElement.FindAllString(tocPageTabsElement.FindString(ppr), -1) {
		m := tocPageTabPosition.FindStringSubmatch(tab)
		if len(m) != 2 {
			return p, fmt.Errorf("unsupported direct tab position")
		}
		position, err := strconv.Atoi(m[1])
		if err != nil {
			return p, err
		}
		entries[position] = tab
	}
	for _, position := range positions {
		entries[position] = fmt.Sprintf(`<w:tab w:val="clear" w:pos="%d"/>`, position)
	}
	keys := []int{}
	for position := range entries {
		keys = append(keys, position)
	}
	sort.Ints(keys)
	var tabs strings.Builder
	tabs.WriteString("<w:tabs>")
	for _, position := range keys {
		tabs.WriteString(entries[position])
	}
	tabs.WriteString("</w:tabs>")
	var next string
	if tocPageTabsElement.MatchString(ppr) {
		next = tocPageTabsElement.ReplaceAllStringFunc(ppr, func(string) string { return tabs.String() })
	} else if strings.HasSuffix(ppr, "/>") {
		next = strings.TrimSuffix(ppr, "/>") + ">" + tabs.String() + "</w:pPr>"
	} else {
		next = strings.Replace(ppr, "</w:pPr>", tabs.String()+"</w:pPr>", 1)
	}
	ordered, _, err := ooxmlpkg.RepairPropertyBlock([]byte(next), "pPr")
	if err != nil {
		return p, err
	}
	if tocPagePPr.MatchString(p) {
		return tocPagePPr.ReplaceAllStringFunc(p, func(string) string { return string(ordered) }), nil
	}
	end := strings.Index(p, ">")
	if end < 0 {
		return p, fmt.Errorf("missing paragraph start")
	}
	return p[:end+1] + string(ordered) + p[end+1:], nil
}
