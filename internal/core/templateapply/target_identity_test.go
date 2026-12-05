package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTOCPageRefreshRetainsUniqueLinkIdentity(t *testing.T) {
	entry := `<w:p><w:hyperlink w:anchor="chapter1"><w:r><w:t>1 Introduction</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>2</w:t></w:r></w:hyperlink></w:p>`
	wrap := func(entries string) string {
		return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TOC </w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>` + entries + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:body></w:document>`
	}
	snapshot := paperast.ExtractDocumentXML(wrap(entry))
	var original []roleclassify.Assignment
	for _, a := range roleclassify.Freeze(snapshot.Nodes) {
		if a.TOCIdentity != "" {
			original = append(original, a)
		}
	}
	if len(original) != 1 {
		t.Fatalf("Freeze(TOC)=%+v, want one link identity", original)
	}
	for _, tc := range []struct {
		name, entries string
		found         bool
	}{
		{"page changed", strings.Replace(entry, ">2<", ">30<", 1), true},
		{"duplicate link", entry + entry, false},
		{"changed target", strings.Replace(entry, "chapter1", "chapter2", 1), false},
		{"changed title", strings.Replace(entry, "Introduction", "Methods", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := remapRoleAssignments(wrap(tc.entries), original)
			if (got[0].Index >= 0) != tc.found {
				t.Errorf("remap(%s)=%+v, want found=%v", tc.name, got[0], tc.found)
			}
		})
	}
}

func TestTargetContextCanDistinguishUntargetedDuplicatePlaceholder(t *testing.T) {
	raw := `<w:document><w:body>`
	for _, text := range []string{"致谢", "重复占位文字", "摘要", "重复占位文字", "关键词"} {
		raw += `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	raw += `</w:body></w:document>`
	snapshot := paperast.ExtractDocumentXML(raw)
	contexts := paperast.ParagraphContextKeys(snapshot.Nodes)
	n := snapshot.Nodes[3]
	a := roleclassify.Assignment{NodeID: n.NodeID, Role: "abstract_body", Text: n.Text, Index: n.Index, ContextKey: contexts[n.Index], Trusted: true}
	got := remapRoleAssignments(raw, []roleclassify.Assignment{a})
	if got[0].Index != 3 || got[0].ReviewReason != "" {
		t.Errorf("remapRoleAssignments(target plus untargeted duplicate)=%+v, want uniquely contextualized target at index3", got[0])
	}
}

func TestMissingTargetDoesNotFormatParagraphAtStaleIndex(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles:             map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "32"}},
		HeadingBlankBefore: &templateprofile.StyleRule{Line: "400", LineRule: "exact"},
	}
	assignments := []roleclassify.Assignment{{NodeID: "p:AAAA", Text: "1 绪论", Role: "heading_1", Trusted: true, Index: 0}}
	for _, paragraph := range []string{
		`<w:p w14:paraId="BBBB"><w:r><w:t>原标题已删除，这是另一段正文。</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>原标题已删除，这是另一段没有 ID 的正文。</w:t></w:r></w:p>`,
	} {
		doc := `<w:document><w:body>` + paragraph + `</w:body></w:document>`
		got, count := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
		if got != doc || count != 0 {
			t.Errorf("missing target modified another paragraph: count=%d XML=%s", count, got)
		}
	}
	if assignments[0].Index != 0 || !assignments[0].Trusted {
		t.Fatal("remapping mutated the caller's assignments")
	}
}

func TestRepeatedParagraphsUseUniqueBidirectionalContext(t *testing.T) {
	wrap := func(texts ...string) string {
		var body strings.Builder
		for _, text := range texts {
			body.WriteString(`<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`)
		}
		return `<w:document><w:body>` + body.String() + `</w:body></w:document>`
	}
	original := paperast.ExtractDocumentXML(wrap("A", "Results", "B", "C", "Results", "D"))
	for i := range original.Nodes {
		original.Nodes[i].SemanticRole, original.Nodes[i].SectionID = "body_paragraph", "body"
	}
	assignments := roleclassify.Freeze(original.Nodes)
	for _, tc := range []struct {
		name  string
		texts []string
		want  [2]int
	}{
		{"unchanged", []string{"A", "Results", "B", "C", "Results", "D"}, [2]int{1, 4}},
		{"insert layout blanks", []string{"A", "", "Results", "B", "C", "", "Results", "D"}, [2]int{2, 6}},
		{"move complete contexts", []string{"C", "Results", "D", "A", "Results", "B"}, [2]int{4, 1}},
		{"delete duplicate", []string{"A", "Results", "B", "C", "D"}, [2]int{-1, -1}},
		{"edit one neighbor", []string{"A changed", "Results", "B", "C", "Results", "D"}, [2]int{-1, 4}},
		{"ambiguous copied context", []string{"A", "Results", "B", "A", "Results", "B"}, [2]int{-1, -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := remapRoleAssignments(wrap(tc.texts...), assignments)
			for i, sourceIndex := range []int{1, 4} {
				if got[sourceIndex].Index != tc.want[i] {
					t.Errorf("remap(%s) repeat %d index=%d, want %d", tc.name, i, got[sourceIndex].Index, tc.want[i])
				}
			}
		})
	}
	if assignments[1].Index != 1 || strings.Contains(strings.Join(assignments[1].Evidence, ","), "identity:") {
		t.Fatal("context remapping mutated the original plan")
	}
}

func TestLostIDCanRemapOnlyToUniqueUnidentifiedText(t *testing.T) {
	assignment := roleclassify.Assignment{NodeID: "p:AAAA", Text: "目标正文", Role: "body", Trusted: true, Index: 0}
	for _, tc := range []struct {
		name, body string
		index      int
	}{
		{"unique", `<w:p></w:p><w:p><w:r><w:t>目标正文</w:t></w:r></w:p>`, 1},
		{"duplicate", `<w:p><w:r><w:t>目标正文</w:t></w:r></w:p><w:p><w:r><w:t>目标正文</w:t></w:r></w:p>`, -1},
		{"different stable id", `<w:p w14:paraId="BBBB"><w:r><w:t>目标正文</w:t></w:r></w:p>`, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := remapRoleAssignments(`<w:document><w:body>`+tc.body+`</w:body></w:document>`, []roleclassify.Assignment{assignment})
			if got[0].Index != tc.index {
				t.Errorf("remap(%s) index=%d, want %d", tc.name, got[0].Index, tc.index)
			}
		})
	}
}

func TestMissingTargetRemainsAValidationFailure(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="BBBB"><w:r><w:t>另一段正文</w:t></w:r></w:p>`)
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontSizeHalfPt: "24"}}}
	issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, []roleclassify.Assignment{{NodeID: "p:AAAA", Text: "目标正文", Role: "body", Trusted: true}})
	if err != nil || len(issues) != 1 || issues[0].Property != "targetNode" {
		t.Fatalf("ValidateRoleFormatPlan(missing target)=%#v %v, want explicit target failure", issues, err)
	}
}

func TestDuplicateOriginalParagraphsCannotRecoverToOneTarget(t *testing.T) {
	paragraph := `<w:p><w:r><w:t>相同正文</w:t></w:r></w:p>`
	original := paperast.ExtractDocumentXML(`<w:document><w:body>` + paragraph + paragraph + `</w:body></w:document>`)
	generated := []roleclassify.Assignment{}
	for _, node := range original.Nodes {
		generated = append(generated, roleclassify.Assignment{NodeID: node.NodeID, Text: node.Text, Index: node.Index, Role: "body", Trusted: true})
	}
	explicit := []roleclassify.Assignment{
		{NodeID: "p:AAAA", Text: "相同正文", Role: "body", Trusted: true},
		{NodeID: "p:BBBB", Text: "相同正文", Role: "references", Trusted: true, Index: 1},
	}
	for _, assignments := range [][]roleclassify.Assignment{generated, explicit} {
		got := remapRoleAssignments(`<w:document><w:body>`+paragraph+`</w:body></w:document>`, assignments)
		for _, a := range got {
			if a.Index != -1 || a.Trusted || a.ReviewReason == "" {
				t.Errorf("ambiguous original mapped to surviving paragraph: %#v", a)
			}
		}
	}
}

func TestUnnumberedHeadingRetainsSemanticLevelAfterFormatting(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"heading_1": {FontSizeHalfPt: "32"}}}
	doc := `<w:document><w:body><w:p w14:paraId="AAAA"><w:pPr><w:pStyle w:val="CustomChapter"/></w:pPr><w:r><w:t>研究方法</w:t></w:r></w:p></w:body></w:document>`
	assignments := []roleclassify.Assignment{{NodeID: "p:AAAA", Role: "heading_1", Text: "研究方法", Trusted: true}}
	got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
	nodes := paperast.ExtractDocumentXML(got).Nodes
	if len(nodes) != 1 || nodes[0].SemanticRole != "heading" || nodes[0].LogicalLevel != 1 {
		t.Fatalf("reparsed formatted unnumbered heading=%#v, want heading level 1", nodes)
	}
}
