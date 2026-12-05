package templateapply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestValidateTOCCacheOnlyChangeProtectsFormattingAndOtherParts(t *testing.T) {
	for _, change := range []string{"page only", "font", "title", "media", "new part", "bookmark"} {
		t.Run(change, func(t *testing.T) {
			before, raw := literalTOCTestDocument(t, "", "")
			data, err := os.ReadFile(before)
			if err != nil {
				t.Fatal(err)
			}
			after := filepath.Join(t.TempDir(), "after.docx")
			if err := os.WriteFile(after, data, 0600); err != nil {
				t.Fatal(err)
			}
			targets, err := InspectTOCPageCaches(raw)
			if err != nil || len(targets) != 1 {
				t.Fatalf("InspectTOCPageCaches(fixture) = %v/%v, want one", targets, err)
			}
			if _, err := ApplyObservedTOCPageCaches(after, literalTOCEvidence(t, after, targets[0])); err != nil {
				t.Fatal(err)
			}
			pkg, err := ooxmlpkg.Open(after)
			if err != nil {
				t.Fatal(err)
			}
			part, _ := pkg.Get("word/document.xml")
			switch change {
			case "font":
				part = []byte(strings.Replace(string(part), `w:val="false"`, `w:val="true"`, 1))
			case "title":
				part = []byte(strings.Replace(string(part), "参考文献", "内容改写", 1))
			case "bookmark":
				part = []byte(strings.ReplaceAll(string(part), "__RefHeading___Toc14716", "different"))
			case "media", "new part":
				name := "word/media/protected.bin"
				if change == "new part" {
					name = "word/added.xml"
				}
				if err := pkg.Set(name, []byte("changed")); err != nil {
					t.Fatal(err)
				}
			}
			if err := pkg.Set("word/document.xml", part); err != nil {
				t.Fatal(err)
			}
			if err := pkg.Write(after); err != nil {
				t.Fatal(err)
			}
			err = ValidateTOCCacheOnlyChange(before, after)
			if (err == nil) != (change == "page only") {
				t.Errorf("ValidateTOCCacheOnlyChange(%s) = %v, want allowed only for page-only edits", change, err)
			}
		})
	}
}
