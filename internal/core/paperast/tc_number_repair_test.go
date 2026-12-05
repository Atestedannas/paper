package paperast

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestTCNumberRepairUsesBodyCounterEvenWhenCacheIsAlreadyCorrect(t *testing.T) {
	field, ok := parseTCInstruction(` TC "1.5 Conclusion" \f C \l "2" `)
	if !ok {
		t.Fatal("invalid TC test instruction")
	}
	field.Bookmarks = []string{"english"}
	cache := Node{NodeID: "p:ABC123", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "toc", SemanticRole: "toc_entry", LogicalLevel: 2, TOCIdentifier: "C", TOCFieldID: 1, TOCLinkText: "2.3 Conclusion", HyperlinkAnchors: []string{"english"}}
	target := Node{NodeID: "p:ABC456", NodeType: "paragraph", SourcePart: "word/document.xml", SectionID: "body", SemanticRole: "heading", LogicalLevel: 2, Confidence: .99, Text: "本章小结（Conclusion）", BookmarkNames: []string{"english"}, TCEntries: []TCEntry{field}, Numbering: &templateprofile.NumberingLabel{State: "resolved", Value: "2.3", NumID: 22, Level: 1}}
	for _, mode := range []string{"valid", "all TC classes", "untyped TC", "ambiguous source scope", "wrong class", "wrong bookmark scope", "unresolved counter", "wrong logical level", "unknown role", "no page field", "no TOC field"} {
		t.Run(mode, func(t *testing.T) {
			a, b := cache, target
			f := field
			wantInstruction := ` TC "2.3 Conclusion" \f C \l "2" `
			label := *target.Numbering
			b.Numbering = &label
			switch mode {
			case "all TC classes":
				a.TOCIdentifier = "*"
			case "untyped TC":
				a.TOCIdentifier = "*"
				f, _ = parseTCInstruction(` TC "1.5 Conclusion" \l "2" `)
				f.Bookmarks = []string{"english"}
				wantInstruction = ` TC "2.3 Conclusion" \l "2" `
			case "wrong class":
				a.TOCIdentifier = "D"
			case "wrong bookmark scope":
				f.Bookmarks = []string{"other"}
			case "unresolved counter":
				label.State = "unresolved"
			case "wrong logical level":
				f.Level = 1
			case "unknown role":
				b.SemanticRole = "unknown"
			case "no page field":
				f.NoPage = true
			case "no TOC field":
				a.TOCFieldID = 0
			}
			b.TCEntries = []TCEntry{f}
			if mode == "ambiguous source scope" {
				other, _ := parseTCInstruction(` TC "1.5 Other Conclusion" \f C \l "2" `)
				other.Bookmarks = []string{"english"}
				b.TCEntries = append(b.TCEntries, other)
			}
			got := PlanTCNumberRepairs([]Node{a, b})
			want := 0
			if mode == "valid" || mode == "all TC classes" || mode == "untyped TC" {
				want = 1
			}
			if len(got) != want {
				t.Errorf("PlanTCNumberRepairs(%s)=%+v, want %d", mode, got, want)
			}
			if len(got) > 0 && got[0].AfterInstruction != wantInstruction {
				t.Errorf("TC rewrite=%q, want exact instruction except number", got[0].AfterInstruction)
			}
		})
	}
}
