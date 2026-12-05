package paperast

import "strings"

// TOCNumberRepair changes only a generated numeric prefix. Its authority is
// the source heading's list counter, not another cached TOC entry.
type TOCNumberRepair struct {
	NodeID       string `json:"node_id"`
	TargetNodeID string `json:"target_node_id"`
	Anchor       string `json:"anchor"`
	BeforeTitle  string `json:"before_title"`
	AfterTitle   string `json:"after_title"`
	Number       string `json:"number"`
}

// PlanTOCNumberRepairs requires a complete field result, a unique bookmark host,
// resolved source numbering, and a matching title in the heading itself.
func PlanTOCNumberRepairs(nodes []Node) []TOCNumberRepair {
	targets := map[string][]Node{}
	ids := map[string]int{}
	for _, n := range nodes {
		if n.NodeType != "paragraph" || n.SourcePart != "word/document.xml" {
			continue
		}
		ids[n.NodeID]++
		for _, anchor := range n.BookmarkNames {
			targets[anchor] = append(targets[anchor], n)
		}
	}
	var repairs []TOCNumberRepair
	for _, n := range nodes {
		if n.NodeType != "paragraph" || n.SourcePart != "word/document.xml" || n.SectionID != "toc" || n.SemanticRole != "toc_entry" || ids[n.NodeID] != 1 || !strings.HasPrefix(n.NodeID, "p:") || strings.Count(n.NodeID, ":") != 1 || len(n.HyperlinkAnchors) != 1 || len(n.HyperlinkIDs) != 0 {
			continue
		}
		complete := false
		for _, e := range n.Evidence {
			if e == "ooxml:toc_field_result" {
				complete = true
			}
		}
		if !complete {
			continue
		}
		hosts := targets[n.HyperlinkAnchors[0]]
		if len(hosts) != 1 {
			continue
		}
		target := hosts[0]
		if target.SemanticRole != "heading" || target.SectionID != "body" || target.Confidence < .9 || target.Numbering == nil || target.Numbering.State != "resolved" || tocTitleNumber.MatchString(target.Text) {
			continue
		}
		number := strings.TrimRight(strings.ReplaceAll(target.Numbering.Value, "．", "."), ".、")
		if !tocDecimalLabel.MatchString(number) || !matchingTOCTitle(strings.TrimSpace(n.TOCLinkText), strings.TrimSpace(target.Text)) {
			// A malformed comma is still repairable if the remaining title is
			// exactly supplied by this same bookmark host.
			prefix := tocCachedNumericPrefix.FindString(n.TOCLinkText)
			if !tocDecimalLabel.MatchString(number) || prefix == "" || !matchingTOCTitle(strings.TrimPrefix(n.TOCLinkText, prefix), strings.TrimSpace(target.Text)) {
				continue
			}
		}
		prefix := tocCachedNumericPrefix.FindString(n.TOCLinkText)
		if prefix == "" {
			continue
		}
		core := strings.TrimRight(prefix, " \t\r\n")
		if strings.TrimRight(strings.ReplaceAll(core, "．", "."), ".、") == number {
			continue
		}
		after := number + prefix[len(core):] + strings.TrimPrefix(n.TOCLinkText, prefix)
		repairs = append(repairs, TOCNumberRepair{NodeID: n.NodeID, TargetNodeID: target.NodeID, Anchor: n.HyperlinkAnchors[0], BeforeTitle: n.TOCLinkText, AfterTitle: after, Number: number})
	}
	return repairs
}
