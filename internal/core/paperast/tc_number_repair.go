package paperast

import "strings"

// TCNumberRepair updates the source numeric prefix so a later field rebuild
// cannot restore the stale number. Every other instruction character is retained.
type TCNumberRepair struct {
	NodeID            string `json:"node_id"`
	CacheNodeID       string `json:"cache_node_id"`
	Ordinal           int    `json:"ordinal"`
	Anchor            string `json:"anchor"`
	BeforeInstruction string `json:"before_instruction"`
	AfterInstruction  string `json:"after_instruction"`
	Number            string `json:"number"`
}

func tcLabelText(label string) string {
	return strings.Join(strings.Fields(tocCachedNumericPrefix.ReplaceAllString(strings.TrimSpace(label), "")), " ")
}

// matchingTCScope counts candidates before examining labels, so a matching title
// cannot hide another TC field covered by the same selector and bookmark.
func matchingTCScope(cache, target Node) (TCEntry, int, int) {
	if cache.TOCIdentifier == "" || cache.TOCFieldID == 0 || len(cache.HyperlinkAnchors) != 1 {
		return TCEntry{}, 0, 0
	}
	var match TCEntry
	ordinal, count := 0, 0
	for i, field := range target.TCEntries {
		if cache.TOCIdentifier != "*" && field.Identifier != cache.TOCIdentifier || cache.LogicalLevel > 0 && field.Level != cache.LogicalLevel {
			continue
		}
		for _, bookmark := range field.Bookmarks {
			if bookmark == cache.HyperlinkAnchors[0] {
				match = field
				ordinal = i
				count++
				break
			}
		}
	}
	return match, ordinal, count
}

func matchingTCEntry(cache, target Node) (TCEntry, int, bool) {
	field, ordinal, count := matchingTCScope(cache, target)
	return field, ordinal, count == 1 && tcLabelText(field.Label) == tcLabelText(cache.TOCLinkText)
}

// PlanTCNumberRepairs authorizes only a source TC attached to a trusted native
// heading, referenced by the corresponding TOC class and bookmark, with an
// exact matching visible bilingual title and list level.
func PlanTCNumberRepairs(nodes []Node) []TCNumberRepair {
	targets := map[string][]Node{}
	ids := map[string]int{}
	for _, node := range nodes {
		if node.NodeType != "paragraph" || node.SourcePart != "word/document.xml" {
			continue
		}
		ids[node.NodeID]++
		for _, anchor := range node.BookmarkNames {
			targets[anchor] = append(targets[anchor], node)
		}
	}
	result := []TCNumberRepair{}
	used := map[string]bool{}
	for _, cache := range nodes {
		if cache.SemanticRole != "toc_entry" || cache.SectionID != "toc" || ids[cache.NodeID] != 1 || len(cache.HyperlinkAnchors) != 1 || len(cache.HyperlinkIDs) != 0 {
			continue
		}
		hosts := targets[cache.HyperlinkAnchors[0]]
		if len(hosts) != 1 {
			continue
		}
		target := hosts[0]
		if target.SemanticRole != "heading" || target.SectionID != "body" || target.Confidence < .9 || ids[target.NodeID] != 1 || target.Numbering == nil || target.Numbering.State != "resolved" || tocTitleNumber.MatchString(target.Text) {
			continue
		}
		field, ordinal, ok := matchingTCEntry(cache, target)
		if !ok || field.NoPage || field.Level != target.LogicalLevel || !matchingTOCTitle(tcLabelText(field.Label), strings.TrimSpace(target.Text)) {
			continue
		}
		number := strings.TrimRight(strings.ReplaceAll(target.Numbering.Value, "．", "."), ".、")
		if !tocDecimalLabel.MatchString(number) {
			continue
		}
		prefix := tocCachedNumericPrefix.FindString(field.Label)
		if prefix == "" {
			continue
		}
		core := strings.TrimRight(prefix, " \t\r\n")
		if strings.TrimRight(strings.ReplaceAll(core, "．", "."), ".、") == number {
			continue
		}
		key := target.NodeID + "\x00" + field.Instruction
		if used[key] {
			continue
		}
		used[key] = true
		start := field.LabelStart
		if start < 0 || start+len(core) > len(field.Instruction) || field.Instruction[start:start+len(core)] != core {
			continue
		}
		after := field.Instruction[:start] + number + field.Instruction[start+len(core):]
		result = append(result, TCNumberRepair{NodeID: target.NodeID, CacheNodeID: cache.NodeID, Ordinal: ordinal, Anchor: cache.HyperlinkAnchors[0], BeforeInstruction: field.Instruction, AfterInstruction: after, Number: number})
	}
	return result
}
