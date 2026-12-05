package paperast

import (
	"fmt"
	"strings"
)

// TOCTargetRelation records link identity separately from title translation and
// cached page numbers. Only a resolved body heading can supply chapter scope.
type TOCTargetRelation struct {
	Anchor       string   `json:"anchor,omitempty"`
	NodeID       string   `json:"node_id,omitempty"`
	SemanticRole string   `json:"semantic_role,omitempty"`
	LogicalLevel int      `json:"logical_level,omitempty"`
	SectionID    string   `json:"section_id,omitempty"`
	ScopeID      string   `json:"scope_id"`
	State        string   `json:"state"`
	Reason       string   `json:"reason,omitempty"`
	Evidence     []string `json:"evidence,omitempty"`
}

// ResolveTOCTargetRelations rechecks target semantics after local recognition or
// whole-document arbitration. It does not rewrite a title or number.
func ResolveTOCTargetRelations(nodes []Node) []Node {
	result := append([]Node(nil), nodes...)
	targets := map[string][]Node{}
	identities := map[string]int{}
	for _, node := range result {
		if node.SourcePart != "word/document.xml" || node.NodeType != "paragraph" {
			continue
		}
		identities[node.NodeID]++
		for _, anchor := range node.BookmarkNames {
			targets[anchor] = append(targets[anchor], node)
		}
	}
	scopes := tocRelationScopes(result)
	links := map[string]int{}
	for i, node := range result {
		if node.SectionID == "toc" && node.SemanticRole == "toc_entry" && len(node.HyperlinkAnchors) == 1 {
			links[scopes[i]+"\x00"+node.HyperlinkAnchors[0]]++
		}
	}
	for i := range result {
		node := &result[i]
		node.TOCTarget = nil
		if node.SectionID != "toc" || len(node.HyperlinkAnchors) == 0 {
			continue
		}
		relation := &TOCTargetRelation{ScopeID: scopes[i], State: "unresolved"}
		node.TOCTarget = relation
		if node.NodeID == "" || identities[node.NodeID] != 1 {
			relation.Reason = "missing_or_ambiguous_source_identity"
			continue
		}
		if len(node.HyperlinkAnchors) != 1 || tocRelationConflict(*node) {
			relation.State, relation.Reason = "conflict", "ambiguous_link_or_toc_scope"
			continue
		}
		relation.Anchor = node.HyperlinkAnchors[0]
		matches := targets[relation.Anchor]
		if len(matches) != 1 {
			relation.Reason = "missing_or_ambiguous_bookmark_target"
			continue
		}
		target := matches[0]
		relation.NodeID, relation.SemanticRole = target.NodeID, target.SemanticRole
		relation.LogicalLevel, relation.SectionID = target.LogicalLevel, target.SectionID
		if target.NodeID == "" || identities[target.NodeID] != 1 {
			relation.Reason = "missing_or_ambiguous_target_identity"
			continue
		}
		if node.SemanticRole != "toc_entry" || target.SectionID == "toc" || tocRelationConflict(target) || target.Confidence < .9 {
			relation.Reason = "target_semantics_unresolved"
			continue
		}
		if links[relation.ScopeID+"\x00"+relation.Anchor] != 1 {
			relation.State, relation.Reason = "conflict", "duplicate_target_in_toc_scope"
			continue
		}
		if target.SemanticRole == "heading" && node.LogicalLevel > 0 && node.LogicalLevel != target.LogicalLevel {
			relation.State, relation.Reason = "conflict", "toc_target_level_conflict"
			continue
		}
		relation.State = "resolved"
		relation.Evidence = []string{"ooxml:unique_bookmark_target", "context:target_" + target.SectionID + "_" + target.SemanticRole}
		if node.LogicalLevel == 0 && target.SectionID == "body" && target.SemanticRole == "heading" && target.LogicalLevel > 0 {
			node.LogicalLevel = target.LogicalLevel
			node.Evidence = append(append([]string(nil), node.Evidence...), "toc:unique_bookmark_target_level")
		}
		if hasHan(node.TOCLinkText) != hasHan(target.Text) && !matchingTOCTitle(strings.Join(strings.Fields(node.TOCLinkText), " "), strings.Join(strings.Fields(target.Text), " ")) {
			relation.Evidence = append(relation.Evidence, "review:toc_title_translation_unverified")
		}
	}
	return result
}

func tocRelationScopes(nodes []Node) []string {
	scopes := make([]string, len(nodes))
	current := ""
	for i, node := range nodes {
		if node.SourcePart != "word/document.xml" || node.SectionID != "toc" {
			current = ""
			continue
		}
		if node.SemanticRole == "toc_title" || current == "" {
			current = "toc:region:" + node.NodeID
		}
		scopes[i] = current
		if node.TOCFieldID != 0 {
			scopes[i] = fmt.Sprintf("toc:field:%d", node.TOCFieldID)
		}
	}
	return scopes
}

func tocRelationConflict(node Node) bool {
	for _, item := range node.Evidence {
		if strings.HasPrefix(item, "conflict:") || strings.HasPrefix(item, "tree:") || strings.HasPrefix(item, "deepseek_uncertainty:") {
			return true
		}
	}
	return false
}
