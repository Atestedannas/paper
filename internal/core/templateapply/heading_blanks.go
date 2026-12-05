package templateapply

import (
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var headingPageBreakPattern = regexp.MustCompile(`<w:pageBreakBefore\b[^>]*(?:/>|>\s*</w:pageBreakBefore>)`)
var stableRoleNodeID = regexp.MustCompile(`(?i)^p:[0-9a-f]+(?::[0-9]+)?$`)

// remapRoleAssignments keeps content-derived node IDs usable after blank
// paragraphs are inserted or removed. The original plan remains immutable.
func remapRoleAssignments(xml string, assignments []roleclassify.Assignment) []roleclassify.Assignment {
	indices := map[string]int{}
	textIndices := map[string]int{}
	currentTextCounts, originalTextCounts := map[string]int{}, map[string]int{}
	originalContextCounts, contextIndices := map[string]int{}, map[string]int{}
	originalTOCCounts, tocIndices := map[string]int{}, map[string]int{}
	for _, assignment := range assignments {
		originalTOCCounts[assignment.TOCIdentity]++
		originalTextCounts[strings.Join(strings.Fields(assignment.Text), " ")]++
		originalContextCounts[assignment.ContextKey]++
	}
	nodes := paperast.ExtractDocumentXML(xml).Nodes
	contexts := paperast.ParagraphContextKeys(nodes)
	for _, node := range nodes {
		if node.NodeType != "paragraph" {
			continue
		}
		id := strings.ToUpper(node.NodeID)
		if key := paperast.TOCEntryIdentity(node); key != "" {
			if _, found := tocIndices[key]; found {
				tocIndices[key] = -1
			} else {
				tocIndices[key] = node.Index
			}
		}
		if _, exists := indices[id]; exists {
			indices[id] = -1
		} else {
			indices[id] = node.Index
		}
		text := strings.TrimSpace(node.Text)
		if key := contexts[node.Index]; key != "" {
			if _, exists := contextIndices[key]; exists || node.ParaID != "" {
				contextIndices[key] = -1
			} else {
				contextIndices[key] = node.Index
			}
		}
		currentTextCounts[strings.Join(strings.Fields(text), " ")]++
		if _, exists := textIndices[text]; exists || node.ParaID != "" {
			textIndices[text] = -1
		} else {
			textIndices[text] = node.Index
		}
	}
	result := append([]roleclassify.Assignment(nil), assignments...)
	for i := range result {
		if key := result[i].TOCIdentity; key != "" {
			if index, found := tocIndices[key]; found && index >= 0 && originalTOCCounts[key] == 1 {
				result[i].Index = index
				continue
			}
			result[i].Index = -1
			result[i].Trusted = false
			result[i].ReviewReason = "missing_or_ambiguous_toc_link_preserve_original"
			continue
		}
		text := strings.TrimSpace(result[i].Text)
		identity := strings.Join(strings.Fields(text), " ")
		// Assignments can omit metadata containing the same text. Require at
		// least all targeted occurrences plus a unique bidirectional context.
		if strings.Count(result[i].NodeID, ":") == 2 && text != "" &&
			originalTextCounts[identity] <= currentTextCounts[identity] &&
			result[i].ContextKey != "" && originalContextCounts[result[i].ContextKey] == 1 {
			if index, found := contextIndices[result[i].ContextKey]; found && index >= 0 {
				result[i].Index = index
				result[i].Evidence = append(append([]string(nil), result[i].Evidence...), "identity:unique_bidirectional_context")
				continue
			}
		}
		if index, ok := indices[strings.ToUpper(result[i].NodeID)]; ok {
			result[i].Index = index
			// A hash + occurrence ID is not stable when equal paragraphs are
			// deleted/reordered. Require uniqueness on both sides of the repair.
			generated := strings.Count(result[i].NodeID, ":") == 2
			if index >= 0 && (!generated || text != "" && originalTextCounts[identity] == 1 && currentTextCounts[identity] == 1) {
				continue
			}
		} else if text != "" {
			// A legacy serializer may remove paraId. Recover only by unique
			// exact text without a conflicting stable ID, never by old position.
			if index, found := textIndices[text]; found && index >= 0 && originalTextCounts[identity] == 1 && currentTextCounts[identity] == 1 {
				result[i].Index = index
				continue
			}
		} else if !stableRoleNodeID.MatchString(result[i].NodeID) {
			continue // Compatibility for callers supplying synthetic positional IDs.
		}
		result[i].Index = -1
		result[i].Trusted = false
		result[i].ReviewReason = "missing_or_ambiguous_target_preserve_original"
	}
	return result
}

func headingBlankParagraph(rule *templateprofile.StyleRule, pageBreak bool) string {
	style, _ := paragraphStyleFromTemplateProfile(*rule)
	blank := applyParagraphStyle(`<w:p><w:r><w:t></w:t></w:r></w:p>`, style)
	blank, _ = applyLegacyParagraphSpec(blank, ooxmlpatch.ParagraphPropertiesSpec{
		PageBreakBefore: pageBreak, KeepNext: true, KeepNextSet: true,
	})
	return blank
}

// isHeadingBlank excludes section boundaries and protected objects. A direct
// pageBreakBefore is allowed because the blank may own a chapter's page break.
func isHeadingBlank(xml string) bool {
	if !strings.HasPrefix(xml, "<w:p") || strings.TrimSpace(paragraphPlainText(xml)) != "" {
		return false
	}
	for _, marker := range []string{"<w:sectPr", "<w:br", "<w:drawing", "<w:pict", "<w:object", "<w:fld", "<w:instrText", "<w:tab", "<w:bookmark", "<w:comment", "<w:sdt", "<w:footnote", "<w:endnote", "<m:", "<w:sym", "<w:del", "<w:ins"} {
		if strings.Contains(xml, marker) {
			return false
		}
	}
	return true
}

func applyHeadingBlanks(xml string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) string {
	if profile == nil || (profile.HeadingBlankBefore == nil && profile.HeadingBlankAfter == nil) {
		return xml
	}
	spans := templateProfileDocElementPattern.FindAllStringIndex(xml, -1)
	parts := make([]string, len(spans))
	for i, span := range spans {
		parts[i] = xml[span[0]:span[1]]
	}
	before, after := map[int]string{}, map[int]string{}
	drop := map[int]bool{}
	for _, assignment := range remapRoleAssignments(xml, assignments) {
		i := assignment.Index
		if assignment.Role != "heading_1" || !assignment.Trusted || i < 0 || i >= len(parts) {
			continue
		}
		if profile.HeadingBlankBefore != nil && chapterGroupFirst(assignment) {
			pageBreak := ooxmlpatch.ParagraphPageBreakBefore(parts[i])
			for j := i - 1; j >= 0 && isHeadingBlank(parts[j]); j-- {
				pageBreak = pageBreak || ooxmlpatch.ParagraphPageBreakBefore(parts[j])
				drop[j] = true
			}
			// Place the blank on the chapter's new page, not on the previous page.
			parts[i] = headingPageBreakPattern.ReplaceAllString(parts[i], `<w:pageBreakBefore w:val="0"/>`)
			before[i] = headingBlankParagraph(profile.HeadingBlankBefore, pageBreak)
		}
		if profile.HeadingBlankAfter != nil && chapterGroupLast(assignment) {
			for j := i + 1; j < len(parts) && isHeadingBlank(parts[j]) && !ooxmlpatch.ParagraphPageBreakBefore(parts[j]); j++ {
				drop[j] = true
			}
			after[i] = headingBlankParagraph(profile.HeadingBlankAfter, false)
		}
	}
	var out strings.Builder
	last := 0
	for i, span := range spans {
		out.WriteString(xml[last:span[0]])
		if !drop[i] {
			out.WriteString(before[i])
			out.WriteString(parts[i])
			out.WriteString(after[i])
		}
		last = span[1]
	}
	out.WriteString(xml[last:])
	return out.String()
}
