package roleclassify

import (
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"testing"
)

func TestHeadingHierarchyLinksActualParentsAndRejectsConflicts(t *testing.T) {
	h := func(id, text string, level int) paperast.Node {
		return paperast.Node{NodeID: id, Text: text, NodeType: "paragraph", SemanticRole: "heading", LogicalLevel: level, Confidence: 0.9}
	}
	nodes := []paperast.Node{h("h1", "1 绪论", 1), h("h11", "1.1 背景", 2), h("wrong", "2.1.1 错误章节", 3), h("h111", "1.1.1 方法", 3),
		{NodeID: "body", NodeType: "paragraph", SemanticRole: "body_paragraph", Text: "在实验1.2中使用相同的方法。", Confidence: 0.9}, h("depth", "1.1.2 错误深度", 2), h("h2", "2 结果", 1), h("jump", "2.1.1 缺少父级", 3)}
	got := EnforceDocumentTree(nodes)
	for index, parent := range map[int]string{1: "h1", 3: "h11", 4: "h111"} {
		if got[index].ParentNodeID != parent {
			t.Errorf("node %s parent=%q want %q", got[index].NodeID, got[index].ParentNodeID, parent)
		}
	}
	for _, i := range []int{2, 5, 7} {
		if got[i].SemanticRole != "unknown" {
			t.Errorf("conflicting node accepted: %#v", got[i])
		}
	}
	if got[4].SemanticRole != "body_paragraph" {
		t.Fatal("number inside body promoted to heading")
	}
	if nodes[1].ParentNodeID != "" {
		t.Fatal("hierarchy mutated caller nodes")
	}
}

func TestHierarchyAcceptsUnnumberedHeadingsWithoutInventingNumbers(t *testing.T) {
	nodes := []paperast.Node{{NodeID: "h1", NodeType: "paragraph", SemanticRole: "heading", LogicalLevel: 1, Text: "研究方法"}, {NodeID: "h2", NodeType: "paragraph", SemanticRole: "heading", LogicalLevel: 2, Text: "样本选择"}}
	got := EnforceDocumentTree(nodes)
	if got[1].ParentNodeID != "h1" || got[1].Text != "样本选择" {
		t.Fatalf("unnumbered heading=%#v", got[1])
	}
}

func TestLocalParenthesizedOrdinalIsNotAChapterPath(t *testing.T) {
	nodes := []paperast.Node{{NodeID: "h1", NodeType: "paragraph", SemanticRole: "heading", LogicalLevel: 1, Text: "第二章 研究方法"}, {NodeID: "h2", NodeType: "paragraph", SemanticRole: "heading", LogicalLevel: 2, Text: "（1）样本选择"}}
	got := EnforceDocumentTree(nodes)
	if got[1].ParentNodeID != "h1" || got[1].SemanticRole != "heading" {
		t.Fatalf("local ordinal=%#v, want heading child of chapter 2", got[1])
	}
}

func TestChineseNumeralsNeverInventChapterOne(t *testing.T) {
	for text, want := range map[string]int{"十一": 11, "九十九": 99, "二十": 20, "十十": 0, "一百": 0, "二十三十": 0} {
		if got := chineseNumeralToInt(text); got != want {
			t.Errorf("chineseNumeralToInt(%q)=%d want %d", text, got, want)
		}
	}
}
