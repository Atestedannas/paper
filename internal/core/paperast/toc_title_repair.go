package paperast

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// TOCTitleRepair synchronizes only generated punctuation and spacing with an
// unchanged unique source heading. It does not authorize editing that heading.
type TOCTitleRepair struct {
	NodeID       string `json:"node_id"`
	TargetNodeID string `json:"target_node_id"`
	Anchor       string `json:"anchor"`
	BeforeTitle  string `json:"before_title"`
	AfterTitle   string `json:"after_title"`
	SourceTitle  string `json:"source_title"`
}

var tocTitleNumericIdentity = regexp.MustCompile(`[+−-]?(?:\p{N}+(?:[.,．]\p{N}+)*|[.,．]\p{N}+)`)

// PlanTOCTitleRepairs requires a complete native result and a unique trusted body
// heading. Every letter, symbol, digit and numeric separator must remain exact.
func PlanTOCTitleRepairs(nodes []Node) []TOCTitleRepair {
	targets := map[string][]Node{}
	ids, links := map[string]int{}, map[string]int{}
	for _, node := range nodes {
		if node.NodeType != "paragraph" || node.SourcePart != "word/document.xml" {
			continue
		}
		ids[node.NodeID]++
		for _, anchor := range node.BookmarkNames {
			targets[anchor] = append(targets[anchor], node)
		}
		if node.SectionID == "toc" && len(node.HyperlinkAnchors) == 1 {
			links[node.HyperlinkAnchors[0]]++
		}
	}
	var repairs []TOCTitleRepair
	for _, node := range nodes {
		if node.NodeType != "paragraph" || node.SourcePart != "word/document.xml" || node.SectionID != "toc" || node.SemanticRole != "toc_entry" || ids[node.NodeID] != 1 || node.TOCFieldID == 0 || !slices.Contains(node.Evidence, "ooxml:toc_field_result") || tocRelationConflict(node) || len(node.HyperlinkAnchors) != 1 || len(node.HyperlinkIDs) != 0 {
			continue
		}
		anchor := node.HyperlinkAnchors[0]
		hosts := targets[anchor]
		if anchor == "" || len(hosts) != 1 || links[anchor] != 1 {
			continue
		}
		target := hosts[0]
		if ids[target.NodeID] != 1 || target.NodeID == "" || target.SectionID != "body" || target.SemanticRole != "heading" || target.Confidence < .9 || tocRelationConflict(target) || len(target.TCEntries) != 0 {
			continue
		}
		before, after := node.TOCLinkText, strings.TrimSpace(target.Text)
		cacheNumber, sourceNumber := tocTitleNumber.FindString(before), tocTitleNumber.FindString(after)
		if cacheNumber != "" && sourceNumber == "" {
			if target.Numbering == nil || target.Numbering.State != "resolved" || strings.TrimSpace(cacheNumber) != target.Numbering.Value {
				continue
			}
			after = cacheNumber + after
		}
		if before == after || tocTitleLexicalText(before) == "" || tocTitleLexicalText(before) != tocTitleLexicalText(after) || !slices.Equal(tocTitleNumericIdentity.FindAllString(before, -1), tocTitleNumericIdentity.FindAllString(after, -1)) {
			continue
		}
		repairs = append(repairs, TOCTitleRepair{NodeID: node.NodeID, TargetNodeID: target.NodeID, Anchor: anchor, BeforeTitle: before, AfterTitle: after, SourceTitle: target.Text})
	}
	return repairs
}

func tocTitleLexicalText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
}
