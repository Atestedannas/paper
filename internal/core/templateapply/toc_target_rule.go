package templateapply

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func roleStyleKeyForAssignment(profile *templateprofile.Profile, assignment roleclassify.Assignment) string {
	if key := reviewedStyleKeyForAssignment(profile, assignment); key != "" {
		return key
	}
	if assignment.Role != "toc_entry" || assignment.TOCTarget == nil {
		return roleStyleKeyForProfile(profile, assignment.Role, assignment.Text, assignment.LogicalLevel)
	}
	target := assignment.TOCTarget
	if profile != nil && target.State == "resolved" && target.SectionID == "body" && target.SemanticRole == "heading" && target.LogicalLevel == 1 {
		if _, exists := profile.Styles["toc_entry_chapter"]; exists {
			return "toc_entry_chapter"
		}
	}
	// A linked row is governed by its actual target, even when a numeric title
	// prefix would otherwise resemble a chapter.
	return RoleStyleKey(assignment.Role, assignment.Text, assignment.LogicalLevel)
}

// RoleStyleRequirementForAssignment resolves the same target-aware rule used
// by the writer and saved-document validation without changing visible text.
func RoleStyleRequirementForAssignment(profile *templateprofile.Profile, assignment roleclassify.Assignment) (templateprofile.StyleRule, bool) {
	return RoleStyleRequirementForKey(profile, roleStyleKeyForAssignment(profile, assignment))
}

func legacyTOCEntryAssignments(path, documentXML string, levels map[string]int) (map[string]roleclassify.Assignment, error) {
	snapshot, err := paperast.Extract(path)
	if err != nil {
		return nil, err
	}
	for i := range snapshot.Nodes {
		node := &snapshot.Nodes[i]
		level := templateprofile.TOCStyleLevel(node.CurrentStyle)
		if declared, found := levels[node.CurrentStyle]; found {
			level = declared
		}
		if node.SourcePart == "word/document.xml" && node.NodeType == "paragraph" && level > 0 && node.SemanticRole != "unknown" {
			node.SemanticRole, node.SectionID, node.LogicalLevel = "toc_entry", "toc", level
		}
	}
	elements := templateProfileDocElementPattern.FindAllString(documentXML, -1)
	result := map[string]roleclassify.Assignment{}
	for _, assignment := range roleclassify.Freeze(snapshot.Nodes) {
		if (assignment.Role == "toc_entry" || assignment.TOCTarget != nil) && assignment.Index >= 0 && assignment.Index < len(elements) && strings.HasPrefix(elements[assignment.Index], "<w:p") {
			result[elements[assignment.Index]] = assignment
		}
	}
	return result, nil
}
