package paperast

import (
	"slices"
	"strings"
)

// TOCEntryIdentity excludes the generated page cache while retaining both the
// link target and title. Callers must still require uniqueness on both sides.
func TOCEntryIdentity(node Node) string {
	if node.SectionID != "toc" || len(node.HyperlinkAnchors) != 1 || strings.TrimSpace(node.TOCLinkText) == "" {
		return ""
	}
	return node.HyperlinkAnchors[0] + "\x00" + strings.Join(strings.Fields(node.TOCLinkText), " ")
}

// resolveLinkedTOCLevels requires a unique internal bookmark target and a
// matching title. Font appearance and numbering alone are not identity.
func resolveLinkedTOCLevels(snapshot *Snapshot, nativeOutlineLevels map[int]int) {
	targets := map[string][]int{}
	titles := map[string][]int{}
	type fieldLink struct {
		field  int
		anchor string
	}
	links := map[fieldLink]int{}
	for i, node := range snapshot.Nodes {
		if node.SemanticRole == "heading" && node.SectionID == "body" && node.Confidence >= .9 {
			key := strings.Join(strings.Fields(node.Text), " ")
			titles[key] = append(titles[key], i)
		}
		for _, name := range node.BookmarkNames {
			targets[name] = append(targets[name], i)
		}
		if node.TOCFieldID > 0 && len(node.HyperlinkAnchors) == 1 {
			links[fieldLink{node.TOCFieldID, node.HyperlinkAnchors[0]}]++
		}
	}
	for i := range snapshot.Nodes {
		node := &snapshot.Nodes[i]
		if node.SectionID != "toc" || node.SemanticRole == "toc_title" || node.LogicalLevel > 0 {
			continue
		}
		conflicted := false
		for _, e := range node.Evidence {
			conflicted = conflicted || strings.HasPrefix(e, "conflict:")
		}
		if conflicted {
			continue
		}
		title := strings.TrimSpace(node.Text)
		var indices []int
		source := "toc:unique_bookmark_heading_target"
		if len(node.HyperlinkAnchors) == 1 {
			indices = targets[node.HyperlinkAnchors[0]]
			title = node.TOCLinkText
		} else if len(node.HyperlinkAnchors) == 0 && tocEntryPattern.MatchString(title) {
			title = strings.TrimSpace(tocEntryPattern.ReplaceAllString(title, ""))
			indices = titles[strings.Join(strings.Fields(title), " ")]
			source = "toc:unique_exact_body_heading"
		}
		if len(indices) != 1 {
			continue
		}
		target := snapshot.Nodes[indices[0]]
		if target.Confidence < .9 || tocRelationConflict(target) {
			continue
		}
		level := target.LogicalLevel
		if target.SemanticRole != "heading" || target.SectionID != "body" {
			// A native target's outline survives section-title classification.
			// Manual entries still require the existing body-heading evidence.
			if node.SemanticRole != "toc_entry" || node.TOCFieldID == 0 || len(node.HyperlinkAnchors) != 1 ||
				!slices.Contains(node.Evidence, "ooxml:toc_field_result") || target.SectionID == "toc" ||
				target.NodeType != "paragraph" || target.SourcePart != "word/document.xml" ||
				links[fieldLink{node.TOCFieldID, node.HyperlinkAnchors[0]}] != 1 {
				continue
			}
			level = nativeOutlineLevels[target.Index]
			source = "toc:unique_bookmark_target_native_outline"
		}
		if level < 1 || level > 9 {
			continue
		}
		if strings.Join(strings.Fields(title), " ") != strings.Join(strings.Fields(target.Text), " ") {
			continue
		}
		node.SemanticRole = "toc_entry"
		node.LogicalLevel = level
		node.Confidence = .99
		node.Evidence = append(node.Evidence, source)
	}
}
