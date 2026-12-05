package templatecompile

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestPrepareSlotTemplateDerivesEmptySlotsWithoutChangingOriginal(t *testing.T) {
	path := writePreparedTemplateFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	profile := &templateprofile.Profile{TemplateSHA: fmt.Sprintf("%x", sha256.Sum256(before))}
	prepared, err := PrepareSlotTemplate(context.Background(), path, t.TempDir(), profile, []SlotSpec{{ID: "cover"}, {ID: "body", Required: true}})
	if err != nil {
		t.Fatalf("PrepareSlotTemplate(%q) error = %v, want nil", path, err)
	}
	pkg, err := ooxmlpkg.Open(prepared.SkeletonPath)
	if err != nil {
		t.Fatal(err)
	}
	document, _ := pkg.Get("word/document.xml")
	if strings.Contains(string(document), "SCHOOL SAMPLE") || strings.Count(string(document), "paper-slot:") != 2 || !strings.Contains(string(document), `<w:pgSz w:w="11906" w:h="16838"/>`) {
		t.Errorf("PrepareSlotTemplate(%q) document = %s, want two empty slots and template terminal section only", path, document)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("PrepareSlotTemplate(%q) changed original, want identical bytes", path)
	}
	if prepared.SourceSHA != profile.TemplateSHA || prepared.SkeletonSHA == "" {
		t.Errorf("PrepareSlotTemplate(%q) provenance = %#v, want source and skeleton SHA", path, prepared)
	}
}

func TestPrepareSlotTemplateRejectsUnboundProfileAndInvalidSlots(t *testing.T) {
	path := writePreparedTemplateFixture(t)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sha := fmt.Sprintf("%x", sha256.Sum256(content))
	for _, tc := range []struct {
		name, profileSHA string
		slots            []SlotSpec
	}{
		{name: "missing_hash", slots: []SlotSpec{{ID: "body"}}},
		{name: "wrong_hash", profileSHA: strings.Repeat("0", 64), slots: []SlotSpec{{ID: "body"}}},
		{name: "duplicate_slot", profileSHA: sha, slots: []SlotSpec{{ID: "body"}, {ID: "body"}}},
		{name: "unsafe_slot", profileSHA: sha, slots: []SlotSpec{{ID: `body\"/><w:r>`}}},
		{name: "empty_slots", profileSHA: sha},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := PrepareSlotTemplate(context.Background(), path, t.TempDir(), &templateprofile.Profile{TemplateSHA: tc.profileSHA}, tc.slots)
			if err == nil {
				t.Errorf("PrepareSlotTemplate(%s) error = nil, want rejection", tc.name)
			}
		})
	}
}

func writePreparedTemplateFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "template.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, content := range map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>SCHOOL SAMPLE</w:t></w:r></w:p><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`,
	} {
		e, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = e.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
