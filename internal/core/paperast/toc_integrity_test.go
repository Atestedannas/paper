package paperast

import (
	"os"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestValidateLinkedTOC(t *testing.T) {
	entry := Node{NodeID: "entry", NodeType: "paragraph", SectionID: "toc", SemanticRole: "toc_entry", TOCLinkText: "1.1 Methods", HyperlinkAnchors: []string{"methods"}}
	target := Node{NodeID: "heading", NodeType: "paragraph", SectionID: "body", SemanticRole: "heading", Text: "1.1 Methods", BookmarkNames: []string{"methods"}}
	for _, tc := range []struct {
		name, title, kind string
		targets           int
	}{
		{"matching", "1.1 Methods", "", 1},
		{"automatic numbering", "Methods", "", 1},
		{"stale explicit number", "2.1 Methods", "toc_title_target_mismatch", 1},
		{"punctuation matters", "1.1 Method-s", "toc_title_target_mismatch", 1},
		{"stale text", "1.1 Results", "toc_title_target_mismatch", 1},
		{"bilingual Chinese", "1.1 Methods（方法）", "", 1},
		{"missing bookmark", "1.1 Methods", "toc_target_missing_or_ambiguous", 0},
		{"duplicate bookmark", "1.1 Methods", "toc_target_missing_or_ambiguous", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes := []Node{entry}
			target.Text = tc.title
			for i := 0; i < tc.targets; i++ {
				nodes = append(nodes, target)
			}
			got := ValidateLinkedTOC(nodes)
			if tc.kind == "" {
				if len(got) != 0 {
					t.Errorf("ValidateLinkedTOC(%s)=%v, want no issues", tc.name, got)
				}
				return
			}
			if len(got) != 1 || got[0].Kind != tc.kind || got[0].NodeID != entry.NodeID {
				t.Errorf("ValidateLinkedTOC(%s)=%v, want %s on entry", tc.name, got, tc.kind)
			}
		})
	}
}

func TestMatchingTOCTitleBilingualEvidence(t *testing.T) {
	for _, tc := range []struct {
		link, target string
		want         bool
	}{
		{"1.1 方法", "方法（Methods）", true},
		{"1.1 Methods", "方法（Methods）", true},
		{"1.1 Methods", "方法 (Methods)", true},
		{"1.1 Methods", "1.1 方法（Methods）", true},
		{"1.2 Methods", "1.1 方法（Methods）", false},
		{"Methods", "Methods (Part I)", false},
		{"1.1 Methods", "2.1 Methods", false},
		{"Method", "方法（Methods）", false},
	} {
		if got := matchingTOCTitle(tc.link, tc.target); got != tc.want {
			t.Errorf("matchingTOCTitle(%q, %q)=%v, want %v", tc.link, tc.target, got, tc.want)
		}
	}
}

func TestValidateLinkedTOCSeparatesListsAndIgnoresExternalParts(t *testing.T) {
	entry := Node{NodeID: "entry", SectionID: "toc", SemanticRole: "toc_entry", TOCLinkText: "Methods", HyperlinkAnchors: []string{"methods"}}
	target := Node{NodeID: "heading", SectionID: "body", Text: "Methods", BookmarkNames: []string{"methods"}}
	for _, separate := range []bool{false, true} {
		nodes := []Node{entry}
		if separate {
			nodes = append(nodes, Node{SectionID: "toc", SemanticRole: "toc_title", Text: "Contents"})
		}
		nodes = append(nodes, entry, target)
		external := target
		external.SourcePart = "word/header1.xml"
		nodes = append(nodes, external)
		auxiliary := target
		auxiliary.NodeType = "instruction_textbox"
		nodes = append(nodes, auxiliary)
		got := ValidateLinkedTOC(nodes)
		want := 1
		if separate {
			want = 0
		}
		if len(got) != want || len(got) > 0 && got[0].Kind != "toc_duplicate_target" {
			t.Errorf("ValidateLinkedTOC(separate=%v)=%v, want %d duplicate issues", separate, got, want)
		}
	}
}

func TestLinkedTOCSeparatesAdjacentCompleteFields(t *testing.T) {
	const entry = `<w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="methods"><w:r><w:t>1 Methods</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>5</w:t></w:r></w:hyperlink></w:p>`
	field := func(entries string) string {
		return `<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TOC \h </w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>` + entries + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	}
	for _, tc := range []struct {
		name, contents string
		wantIssues     int
	}{
		{name: "adjacent fields", contents: field(entry) + field(entry), wantIssues: 0},
		{name: "same field", contents: field(entry + entry), wantIssues: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + tc.contents + `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="methods"/><w:r><w:t>1 Methods</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p></w:body></w:document>`
			nodes := ExtractDocumentXML(document).Nodes
			var entries []Node
			for _, node := range nodes {
				if node.SemanticRole == "toc_entry" {
					entries = append(entries, node)
				}
			}
			if len(entries) != 2 || entries[0].TOCFieldID == 0 || entries[1].TOCFieldID == 0 {
				t.Fatalf("ExtractDocumentXML(%s) entries=%+v, want two entries in complete TOC fields", tc.name, entries)
			}
			if sameField := entries[0].TOCFieldID == entries[1].TOCFieldID; sameField != (tc.wantIssues == 1) {
				t.Fatalf("ExtractDocumentXML(%s) same field=%t, want %t", tc.name, sameField, tc.wantIssues == 1)
			}
			issues := ValidateLinkedTOC(nodes)
			if len(issues) != tc.wantIssues || len(issues) > 0 && issues[0].Kind != "toc_duplicate_target" {
				t.Errorf("ValidateLinkedTOC(%s)=%v, want %d duplicate issues", tc.name, issues, tc.wantIssues)
			}
		})
	}
}

func TestLinkedTOCChecksSourceTCScopeBeforeLabels(t *testing.T) {
	for _, tc := range []struct {
		name, identifier, cacheTitle, wantKind string
		instructions                           []string
	}{
		{name: "untyped alias in all fields", identifier: "*", cacheTitle: "2.3 Alias", instructions: []string{`TC "2.3 Alias" \l 2`}},
		{name: "classified alias in all fields", identifier: "*", cacheTitle: "2.3 Alias", instructions: []string{`TC "2.3 Alias" \f C \l 2`}},
		{name: "ordinary heading TOC", cacheTitle: "2.3 Alias", instructions: []string{`TC "2.3 Alias" \l 2`}, wantKind: "toc_title_target_mismatch"},
		{name: "stale source label behind correct cache", identifier: "C", cacheTitle: "2.3 Conclusion", instructions: []string{`TC "2.3 Old Conclusion" \f C \l 2`}, wantKind: "toc_tc_source_label_mismatch"},
		{name: "ambiguous class source", identifier: "C", cacheTitle: "2.3 Conclusion", instructions: []string{`TC "2.3 Conclusion" \f C \l 2`, `TC "2.3 Other Conclusion" \f C \l 2`}, wantKind: "toc_tc_source_ambiguous"},
		{name: "ambiguous all fields source", identifier: "*", cacheTitle: "2.3 Conclusion", instructions: []string{`TC "2.3 Conclusion" \f C \l 2`, `TC "2.3 Other Conclusion" \f D \l 2`}, wantKind: "toc_tc_source_ambiguous"},
		{name: "other class stays independent", identifier: "C", cacheTitle: "2.3 Alias", instructions: []string{`TC "2.3 Alias" \f C \l 2`, `TC "2.3 Other Conclusion" \f D \l 2`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := Node{NodeID: "cache", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "toc", SemanticRole: "toc_entry", LogicalLevel: 2, TOCIdentifier: tc.identifier, TOCFieldID: 1, TOCLinkText: tc.cacheTitle, HyperlinkAnchors: []string{"english"}}
			target := Node{NodeID: "heading", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", SemanticRole: "heading", LogicalLevel: 2, Confidence: .99, Text: "Conclusion", BookmarkNames: []string{"english"}, Numbering: &templateprofile.NumberingLabel{State: "resolved", Value: "2.3", NumID: 22, Level: 1}}
			for _, instruction := range tc.instructions {
				field, ok := parseTCInstruction(instruction)
				if !ok {
					t.Fatalf("parseTCInstruction(%q) unsupported, want valid fixture", instruction)
				}
				field.Bookmarks = []string{"english"}
				target.TCEntries = append(target.TCEntries, field)
			}
			issues := ValidateLinkedTOC([]Node{cache, target})
			wantCount := 0
			if tc.wantKind != "" {
				wantCount = 1
			}
			if len(issues) != wantCount || len(issues) > 0 && issues[0].Kind != tc.wantKind {
				t.Errorf("ValidateLinkedTOC(%s)=%v, want %d %s issues", tc.name, issues, wantCount, tc.wantKind)
			}
		})
	}
}

func TestLocalTCSourceIntegrityAfterRepairs(t *testing.T) {
	path := os.Getenv("PAPER_TC_FINAL_DOCX")
	if path == "" {
		t.Skip("set PAPER_TC_FINAL_DOCX to the local TC source repair result")
	}
	snapshot, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if repairs := PlanTCNumberRepairs(snapshot.Nodes); len(repairs) != 0 {
		t.Errorf("PlanTCNumberRepairs(%q)=%+v, want no remaining stale source numbers", path, repairs)
	}
	issues := ValidateLinkedTOC(snapshot.Nodes)
	if len(issues) != 1 || issues[0].Kind != "toc_duplicate_tc_heading_label" {
		t.Errorf("ValidateLinkedTOC(%q)=%+v, want only the known duplicate TC heading label", path, issues)
	}
}

func TestLinkedTOCIntegritySurvivesNativeExtraction(t *testing.T) {
	xml := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="methods"><w:r><w:t>1 Methods</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>5</w:t></w:r></w:hyperlink></w:p><w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="methods"/><w:r><w:t>1 Results</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p></w:body></w:document>`
	got := ValidateLinkedTOC(ExtractDocumentXML(xml).Nodes)
	if len(got) != 1 || got[0].Kind != "toc_title_target_mismatch" {
		t.Errorf("ValidateLinkedTOC(native XML)=%v, want stale title detected", got)
	}
}

func TestLinkedTOCSelfTitleAndCacheTargets(t *testing.T) {
	for _, role := range []string{"toc_title", "toc_entry"} {
		nodes := []Node{
			{NodeID: "title", SectionID: "toc", SemanticRole: role, Text: "Contents", BookmarkNames: []string{"contents"}},
			{NodeID: "entry", SectionID: "toc", SemanticRole: "toc_entry", TOCLinkText: "Contents", HyperlinkAnchors: []string{"contents"}},
		}
		got := ValidateLinkedTOC(nodes)
		want := 0
		if role == "toc_entry" {
			want = 1
		}
		if len(got) != want {
			t.Errorf("ValidateLinkedTOC(target role=%s)=%v, want %d issues", role, got, want)
		}
		if role == "toc_title" {
			nodes[1].TOCLinkText = "Wrong title"
			got = ValidateLinkedTOC(nodes)
			if len(got) != 1 || got[0].Kind != "toc_title_target_mismatch" {
				t.Errorf("ValidateLinkedTOC(stale self title)=%v, want mismatch", got)
			}
		}
	}
}

func TestLinkedTOCBilingualNumbersMustAgreeOnSameHeading(t *testing.T) {
	for _, number := range []string{"2.3", "1.5"} {
		nodes := []Node{
			{NodeID: "cn", SectionID: "toc", SemanticRole: "toc_entry", TOCLinkText: "2.3 本章小结", HyperlinkAnchors: []string{"cn"}},
			{NodeID: "en-title", SectionID: "toc", SemanticRole: "toc_title", Text: "Contents"},
			{NodeID: "en", SectionID: "toc", SemanticRole: "toc_entry", TOCLinkText: number + " Conclusion", HyperlinkAnchors: []string{"en"}},
			{NodeID: "heading", SectionID: "body", Text: "本章小结（Conclusion）", BookmarkNames: []string{"cn", "en"}},
		}
		got := ValidateLinkedTOC(nodes)
		want := 0
		if number == "1.5" {
			want = 1
		}
		if len(got) != want || len(got) > 0 && got[0].Kind != "toc_number_conflict" {
			t.Errorf("ValidateLinkedTOC(EN number=%s)=%v, want %d number conflicts", number, got, want)
		}
	}
}

func TestMatchingTOCTitleAllowsSpacedChineseTwoCharTitles(t *testing.T) {
	for _, tc := range []struct {
		link, target string
		want         bool
	}{
		{"摘要", "摘 要", true},
		{"目录", "目 录", true},
		{"致谢", "致 谢", true},
		{"1 绪论", "1 绪 论", true},
		{"1 绪论", "2 绪 论", false},
		{"摘要：", "摘 要", false},
		{"引言与背景", "引言 与背景", false},
		{"1.1 Methods", "1.1 Method-s", false},
	} {
		if got := matchingTOCTitle(tc.link, tc.target); got != tc.want {
			t.Errorf("matchingTOCTitle(%q, %q) = %v, want %v", tc.link, tc.target, got, tc.want)
		}
	}
}

func TestPlanTOCTitleRepairsEquivalentChapterPrefix(t *testing.T) {
	makeNodes := func(tocTitle, headingTitle string) []Node {
		return []Node{
			{
				NodeID:           "p:toc1",
				NodeType:         "paragraph",
				SourcePart:       "word/document.xml",
				SectionID:        "toc",
				SemanticRole:     "toc_entry",
				TOCFieldID:       1,
				TOCLinkText:      tocTitle,
				HyperlinkAnchors: []string{"_Toc1"},
				Evidence:         []string{"ooxml:toc_field_result"},
			},
			{
				NodeID:        "p:h1",
				NodeType:      "paragraph",
				SourcePart:    "word/document.xml",
				SectionID:     "body",
				SemanticRole:  "heading",
				Confidence:    0.95,
				Text:          headingTitle,
				BookmarkNames: []string{"_Toc1"},
			},
		}
	}
	// 等价章号：应生成同步修复
	repairs := PlanTOCTitleRepairs(makeNodes("1 绪 论", "第一章 绪 论"))
	if len(repairs) != 1 || repairs[0].AfterTitle != "第一章 绪 论" {
		t.Fatalf("expected equivalent chapter prefix repair, got %+v", repairs)
	}
	// 不同章号：严禁同步
	if bad := PlanTOCTitleRepairs(makeNodes("1 绪 论", "第二章 绪 论")); len(bad) != 0 {
		t.Fatalf("different chapter number must not repair, got %+v", bad)
	}
	// 核心标题不同：严禁同步
	if bad := PlanTOCTitleRepairs(makeNodes("1 绪 论", "第一章 背景介绍")); len(bad) != 0 {
		t.Fatalf("different heading text must not repair, got %+v", bad)
	}
}
