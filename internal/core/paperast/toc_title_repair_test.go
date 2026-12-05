package paperast

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCTitleRepairRequiresExactLexicalAndNumericIdentity(t *testing.T) {
	entry := Node{NodeID: "p:ABC123", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "toc", SemanticRole: "toc_entry", TOCFieldID: 1, TOCLinkText: "2.2.1 技术方面的可行性分析：", HyperlinkAnchors: []string{"target"}, Evidence: []string{"ooxml:toc_field_result"}}
	target := Node{NodeID: "p:ABC456", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", SemanticRole: "heading", Confidence: .99, Text: "2.2.1 技术方面的可行性分析", BookmarkNames: []string{"target"}}
	for _, mode := range []string{"valid", "different word", "different number", "numeric separator", "signed number", "leading decimal", "unicode numeric separator", "wrong case", "manual TOC", "missing field id", "missing anchor", "duplicate anchor", "duplicate cache anchor", "external link", "wrong target role", "target in cache", "low confidence", "conflict", "source TC field", "foreign part", "already matches", "spacing only", "automatic numbering"} {
		t.Run(mode, func(t *testing.T) {
			nodes := []Node{entry, target}
			want := 0
			switch mode {
			case "valid":
				want = 1
			case "different word":
				nodes[0].TOCLinkText = "2.2.1 经济方面的可行性分析："
			case "different number":
				nodes[0].TOCLinkText = "2.2.2 技术方面的可行性分析："
			case "numeric separator":
				nodes[0].TOCLinkText = "2.21 技术方面的可行性分析："
			case "signed number":
				nodes[0].TOCLinkText, nodes[1].Text = "Value 5:", "Value -5"
			case "leading decimal":
				nodes[0].TOCLinkText, nodes[1].Text = "Value 5:", "Value .5"
			case "unicode numeric separator":
				nodes[0].TOCLinkText, nodes[1].Text = "Value １２:", "Value １．２"
			case "wrong case":
				nodes[0].TOCLinkText, nodes[1].Text = "2.2.1 Methods:", "2.2.1 methods"
			case "manual TOC":
				nodes[0].Evidence = nil
			case "missing field id":
				nodes[0].TOCFieldID = 0
			case "missing anchor":
				nodes[0].HyperlinkAnchors = nil
			case "duplicate anchor":
				nodes = append(nodes, target)
			case "duplicate cache anchor":
				duplicate := entry
				duplicate.NodeID = "p:ABC124"
				nodes = append(nodes, duplicate)
			case "external link":
				nodes[0].HyperlinkIDs = []string{"rId1"}
			case "wrong target role":
				nodes[1].SemanticRole = "body_paragraph"
			case "target in cache":
				nodes[1].SectionID = "toc"
			case "low confidence":
				nodes[1].Confidence = .5
			case "conflict":
				nodes[1].Evidence = []string{"conflict:revision"}
			case "source TC field":
				nodes[1].TCEntries = []TCEntry{{Label: entry.TOCLinkText}}
			case "foreign part":
				nodes[1].SourcePart = "word/header1.xml"
			case "already matches":
				nodes[0].TOCLinkText = target.Text
			case "spacing only":
				nodes[0].TOCLinkText = "2.2.1  技术方面的可行性分析"
				want = 1
			case "automatic numbering":
				nodes[1].Text = "技术方面的可行性分析"
				nodes[1].Numbering = &templateprofile.NumberingLabel{State: "resolved", Value: "2.2.1"}
				want = 1
			}
			got := PlanTOCTitleRepairs(nodes)
			if len(got) != want {
				t.Errorf("PlanTOCTitleRepairs(%s) = %+v, want %d repairs", mode, got, want)
			}
			if len(got) == 1 && got[0].SourceTitle != nodes[1].Text {
				t.Errorf("PlanTOCTitleRepairs(%s).SourceTitle = %q, want unchanged heading %q", mode, got[0].SourceTitle, nodes[1].Text)
			}
		})
	}
}
