package paperast

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode"
)

// ChapterHeadingGroup retains the source identities and structural evidence
// that two translated heading paragraphs belong to one chapter boundary.
type ChapterHeadingGroup struct {
	ID            string   `json:"id"`
	PrimaryNodeID string   `json:"primary_node_id"`
	MemberNodeIDs []string `json:"member_node_ids"`
	Evidence      []string `json:"evidence"`
}

// ResolveChapterHeadingGroups groups only adjacent trusted chapter headings
// with corroborating numbering or linked-label and shared-style evidence.
func ResolveChapterHeadingGroups(nodes []Node) []Node {
	result := append([]Node(nil), nodes...)
	identities := map[string]int{}
	for i := range result {
		result[i].ChapterGroup = nil
		identities[result[i].NodeID]++
	}
	for i := 1; i < len(result); i++ {
		left, right := result[i-1], result[i]
		if left.NodeID == "" || right.NodeID == "" || identities[left.NodeID] != 1 || identities[right.NodeID] != 1 || left.ChapterGroup != nil || !trustedChapterHeading(left) || !trustedChapterHeading(right) || left.Index+1 != right.Index || headingGroupScript(left.Text) == 0 || headingGroupScript(left.Text)+headingGroupScript(right.Text) != 3 {
			continue
		}
		leftNumber, leftEvidence, leftOK := chapterGroupNumber(left)
		rightNumber, rightEvidence, rightOK := chapterGroupNumber(right)
		if !leftOK || !rightOK || leftNumber != "" && rightNumber != "" && leftNumber != rightNumber {
			continue
		}
		var evidence []string
		if leftNumber != "" && leftNumber == rightNumber {
			evidence = append(evidence, leftEvidence...)
			evidence = append(evidence, rightEvidence...)
			evidence = append(evidence, "numbering:shared_chapter:"+leftNumber)
		} else if sharedChapterStyle(left, right) {
			evidence = chapterLinkedLabelEvidence(result, left, right)
		}
		if len(evidence) == 0 {
			continue
		}
		digest := sha256.Sum256([]byte(left.NodeID + "\x00" + right.NodeID))
		group := &ChapterHeadingGroup{ID: fmt.Sprintf("chapter-group:%x", digest[:6]), PrimaryNodeID: left.NodeID,
			MemberNodeIDs: []string{left.NodeID, right.NodeID}, Evidence: append([]string{"context:adjacent_trusted_heading_1", "context:complementary_title_scripts"}, evidence...)}
		result[i-1].ChapterGroup, result[i].ChapterGroup = group, group
	}
	return result
}

func trustedChapterHeading(node Node) bool {
	return node.SourcePart == "word/document.xml" && node.NodeType == "paragraph" && node.SemanticRole == "heading" && node.LogicalLevel == 1 && node.SectionID == "body" && node.Confidence >= .9 && !tocRelationConflict(node)
}

func headingGroupScript(text string) int {
	latin := false
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return 1
		}
		latin = latin || unicode.Is(unicode.Latin, r)
	}
	if latin {
		return 2
	}
	return 0
}

func chapterGroupNumber(node Node) (string, []string, bool) {
	value := ""
	var evidence []string
	add := func(number, source string) bool {
		number = strings.TrimRight(strings.TrimSpace(number), ".．、")
		if !tocDecimalLabel.MatchString(number) || strings.Contains(number, ".") || value != "" && value != number {
			return false
		}
		value = number
		evidence = append(evidence, source+":"+node.NodeID)
		return true
	}
	if node.Numbering != nil {
		if node.Numbering.State != "resolved" || !add(node.Numbering.Value, "ooxml:native_chapter_number") {
			return "", nil, false
		}
	}
	if match := headingPattern.FindStringSubmatch(strings.TrimSpace(node.Text)); len(match) == 3 {
		if !add(match[1], "text:explicit_chapter_number") {
			return "", nil, false
		}
	}
	for _, entry := range node.TCEntries {
		if entry.Level != 1 || !chapterTCBoundToNode(entry, node) {
			continue
		}
		if prefix := tocCachedNumericPrefix.FindString(strings.TrimSpace(entry.Label)); prefix != "" && !add(prefix, "ooxml:scoped_tc_chapter_number") {
			return "", nil, false
		}
	}
	return value, evidence, true
}

func chapterTCBoundToNode(entry TCEntry, node Node) bool {
	for _, anchor := range entry.Bookmarks {
		for _, name := range node.BookmarkNames {
			if anchor == name {
				return true
			}
		}
	}
	return false
}

func sharedChapterStyle(left, right Node) bool {
	if left.EffectiveStyle == nil || right.EffectiveStyle == nil {
		return false
	}
	if left.CurrentStyle != "" && left.CurrentStyle == right.CurrentStyle && resolvedHeadingStyle(left) && resolvedHeadingStyle(right) {
		return true
	}
	a, b := left.EffectiveStyle.PropertyEvidence["OutlineLevel"], right.EffectiveStyle.PropertyEvidence["OutlineLevel"]
	return a.State == "resolved" && b.State == "resolved" && a.Source == b.Source && strings.HasPrefix(a.Source, "style:")
}

// The emphasis resolver validates the full paragraph-style inheritance chain
// before observing runs. A repeated but missing style ID is not shared evidence.
func resolvedHeadingStyle(node Node) bool {
	return node.EffectiveStyle.BoldEvidence == "resolved_run_styles" || node.EffectiveStyle.BoldEvidence == "mixed_run_emphasis"
}

func chapterLinkedLabelEvidence(nodes []Node, left, right Node) []string {
	for _, node := range nodes {
		if node.TOCTarget == nil || node.TOCTarget.State != "resolved" {
			continue
		}
		companion := ""
		if node.TOCTarget.NodeID == left.NodeID {
			companion = right.Text
		} else if node.TOCTarget.NodeID == right.NodeID {
			companion = left.Text
		}
		if companion != "" && matchingTOCTitle(strings.Join(strings.Fields(node.TOCLinkText), " "), strings.Join(strings.Fields(companion), " ")) {
			return []string{"ooxml:toc_companion_label:" + node.NodeID, "ooxml:shared_chapter_style"}
		}
	}
	return nil
}
