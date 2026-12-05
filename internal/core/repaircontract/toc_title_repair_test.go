package repaircontract

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCTitleRepairContractRejectsMissingDuplicatedOrForgedAuthority(t *testing.T) {
	source := []paperast.Node{
		{NodeID: "p:ABC123", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "toc", SemanticRole: "toc_entry", TOCFieldID: 1, TOCLinkText: "2.2.1 技术方面的可行性分析：", HyperlinkAnchors: []string{"target"}, Evidence: []string{"ooxml:toc_field_result"}},
		{NodeID: "p:ABC456", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", SemanticRole: "heading", Confidence: .99, Text: "2.2.1 技术方面的可行性分析", BookmarkNames: []string{"target"}},
	}
	repairs := paperast.PlanTOCTitleRepairs(source)
	if len(repairs) != 1 {
		t.Fatalf("PlanTOCTitleRepairs(source) = %+v, want one authorized repair", repairs)
	}
	before := StructureSnapshot{LinkBindings: map[string]int{"2.2.1 技术方面的可行性分析：\x1fanchor=target": 1}}
	after := StructureSnapshot{LinkBindings: map[string]int{"2.2.1 技术方面的可行性分析\x1fanchor=target": 1}}
	if issues := ValidateStructureWithTOCTitleRepairs(before, after, source, repairs); len(issues) != 0 {
		t.Errorf("ValidateStructureWithTOCTitleRepairs(valid) = %+v, want none", issues)
	}
	for _, mode := range []string{"missing", "duplicate", "new word", "new number", "new target", "changed source title", "empty source", "duplicated binding", "removed field"} {
		t.Run(mode, func(t *testing.T) {
			proof := append([]paperast.TOCTitleRepair(nil), repairs...)
			nodes := append([]paperast.Node(nil), source...)
			left, right := before, after
			switch mode {
			case "missing":
				proof = nil
			case "duplicate":
				proof = append(proof, proof[0])
			case "new word":
				proof[0].AfterTitle = "2.2.1 经济方面的可行性分析"
			case "new number":
				proof[0].AfterTitle = "2.2.2 技术方面的可行性分析"
			case "new target":
				proof[0].Anchor = "other"
			case "changed source title":
				nodes[1].Text += "："
			case "empty source":
				nodes = nil
			case "duplicated binding":
				left.LinkBindings = map[string]int{"2.2.1 技术方面的可行性分析：\x1fanchor=target": 2}
			case "removed field":
				left.Fields = map[string]int{"TOC \\o 1-3": 1}
			}
			if issues := ValidateStructureWithTOCTitleRepairs(left, right, nodes, proof); len(issues) == 0 {
				t.Errorf("ValidateStructureWithTOCTitleRepairs(%s) accepted invalid authorization or a protected structure loss", mode)
			}
		})
	}
}

func TestTOCRepairContractCombinesIndependentNumberAndTitleChanges(t *testing.T) {
	source := []paperast.Node{
		{NodeID: "p:ABC123", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "toc", SemanticRole: "toc_entry", TOCFieldID: 1, TOCLinkText: "2.2.1 技术：", HyperlinkAnchors: []string{"title"}, Evidence: []string{"ooxml:toc_field_result"}},
		{NodeID: "p:ABC456", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", SemanticRole: "heading", Confidence: .99, Text: "2.2.1 技术", BookmarkNames: []string{"title"}},
		{NodeID: "p:ABC124", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "toc", SemanticRole: "toc_entry", TOCFieldID: 1, TOCLinkText: "1.5 Methods", HyperlinkAnchors: []string{"number"}, Evidence: []string{"ooxml:toc_field_result"}},
		{NodeID: "p:ABC457", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", SemanticRole: "heading", Confidence: .99, Text: "Methods", BookmarkNames: []string{"number"}, Numbering: &templateprofile.NumberingLabel{State: "resolved", Value: "2.3"}},
	}
	numbers, titles := paperast.PlanTOCNumberRepairs(source), paperast.PlanTOCTitleRepairs(source)
	if len(numbers) != 1 || len(titles) != 1 {
		t.Fatalf("source authorization = %+v, %+v, want one numeric and one independent title repair", numbers, titles)
	}
	before := StructureSnapshot{LinkBindings: map[string]int{"2.2.1 技术：\x1fanchor=title": 1, "1.5 Methods\x1fanchor=number": 1}}
	after := StructureSnapshot{LinkBindings: map[string]int{"2.2.1 技术\x1fanchor=title": 1, "2.3 Methods\x1fanchor=number": 1}}
	if issues := ValidateStructureWithTOCRepairs(before, after, source, numbers, titles); len(issues) != 0 {
		t.Errorf("ValidateStructureWithTOCRepairs(both) = %+v, want none", issues)
	}
	if issues := ValidateStructureWithTOCRepairs(before, after, source, nil, titles); len(issues) == 0 {
		t.Error("combined contract accepted numeric edits without numeric source authorization")
	}
}
