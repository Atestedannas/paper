package fileprocessor

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestHeaderLabelGapCoalescesRunFragments(t *testing.T) {
	for _, gap := range []string{
		`<w:r><w:t xml:space="preserve">            </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">       </w:t></w:r>`,
		`<w:r><w:tab/></w:r><w:r><w:rPr><w:b/></w:rPr><w:tab/></w:r><w:r><w:tab/><w:tab/></w:r>`,
		`<w:r><w:t>  </w:t></w:r><w:r><w:t>  </w:t></w:r>`,
		`<w:r><w:ptab w:alignment="right" w:relativeTo="margin" w:leader="none"/></w:r>`,
	} {
		left, right := `<w:r><w:rPr><w:i/></w:rPr><w:t>学校论文</w:t></w:r>`, `<w:r><w:rPr><w:b/></w:rPr><w:t>目录</w:t></w:r>`
		raw := `<w:p w:rsidR="1234"><w:pPr><w:tabs><w:tab w:val="right" w:pos="9070"/></w:tabs></w:pPr>` + left + gap + right + `</w:p>`
		got, safe := normalizeHeaderLabelGap(raw)
		if !safe || strings.Count(got, `<w:tab/>`) != 1 || !strings.Contains(got, left) || !strings.Contains(got, right) || !strings.Contains(got, `w:rsidR="1234"`) {
			t.Errorf("normalizeHeaderLabelGap(%s)=%s safe=%t, want one separator with labels and run properties preserved", gap, got, safe)
		}
		again, safe := normalizeHeaderLabelGap(got)
		if !safe || again != got {
			t.Errorf("normalizeHeaderLabelGap() is not idempotent: %s -> %s", got, again)
		}
	}
}

func TestHeaderLabelGapPreservesComplexAndMultipleColumns(t *testing.T) {
	for _, raw := range []string{
		`<w:p><w:r><w:t>left</w:t><w:tab/><w:t>middle</w:t><w:tab/><w:t>right</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>left</w:t><w:tab/><w:fldChar w:fldCharType="begin"/><w:instrText> STYLEREF 1 </w:instrText></w:r></w:p>`,
		`<w:p><w:r><w:t>left</w:t><w:tab/></w:r><w:ins><w:r><w:t>right</w:t></w:r></w:ins></w:p>`,
		`<w:p><w:r><w:t>left</w:t><w:tab/></w:r><w:hyperlink><w:r><w:t>right</w:t></w:r></w:hyperlink></w:p>`,
		`<w:p><w:r><w:t>left</w:t><w:tab/><w:drawing/><w:t>right</w:t></w:r></w:p>`,
		`<w:p xmlns:w="urn:wrong"><w:r><w:t>left</w:t><w:tab/><w:t>right</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>left</w:t><w:t>   </w:t><w:t>right</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>left</w:t><w:t><![CDATA[    ]]></w:t><w:t>right</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>left</w:t></w:r></w:p><w:p><w:r><w:tab/><w:t>right</w:t></w:r></w:p>`,
	} {
		if got, safe := normalizeHeaderLabelGap(raw); safe || got != raw {
			t.Errorf("normalizeHeaderLabelGap(unsupported)=%s safe=%t, want unchanged %s", got, safe, raw)
		}
	}
}

func TestRealCQIEHeaderGapRepair(t *testing.T) {
	input, output := os.Getenv("PAPER_HEADER_GAP_INPUT"), os.Getenv("PAPER_HEADER_GAP_OUTPUT")
	if input == "" && output == "" {
		t.Skip("set PAPER_HEADER_GAP_INPUT and OUTPUT for the existing CQIE engineering candidate")
	}
	if input == "" || output == "" || strings.EqualFold(filepath.Clean(input), filepath.Clean(output)) {
		t.Fatal("distinct input and new output paths are required")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("output must not exist")
	}
	before, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if got := sha256.Sum256(before); hex.EncodeToString(got[:]) != "b3e770930041a3c38ce9e60ecec676b7dbd2315606bd6aadef1fe3a08b798035" {
		t.Fatal("input is not the provenance-bound CQIE candidate")
	}
	z, err := zip.NewReader(bytes.NewReader(before), int64(len(before)))
	if err != nil {
		t.Fatal(err)
	}
	entries, originals := make(map[string][]byte), make(map[string][]byte)
	for _, file := range z.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		entries[file.Name], originals[file.Name] = data, append([]byte(nil), data...)
	}
	changed, err := repairLayoutBounds(entries)
	if err != nil || !changed {
		t.Fatalf("repairLayoutBounds(real CQIE) changed=%t error=%v, want header gap repair", changed, err)
	}
	var changedParts []string
	for name, data := range entries {
		if !bytes.Equal(data, originals[name]) {
			if !strings.HasPrefix(name, "word/header") {
				t.Fatalf("unexpected non-header write: %s", name)
			}
			changedParts = append(changedParts, name)
		}
	}
	sort.Strings(changedParts)
	if len(changedParts) == 0 || strings.Count(string(entries["word/header6.xml"]), `<w:tab/>`) != 1 {
		t.Fatalf("header changes=%v; expected one gap in header6", changedParts)
	}
	if changed, err := repairLayoutBounds(entries); err != nil || changed {
		t.Fatalf("second real repair changed=%t error=%v, want idempotent", changed, err)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, original := range z.File {
		h := original.FileHeader
		out, err := w.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write(entries[original.Name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(input)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("source artifact changed")
	}
	proof, err := json.MarshalIndent(map[string]any{"source_sha256": fmtHeaderGapSHA(before), "output": output, "changed_parts": changedParts, "all_other_parts_identical": true, "visual_acceptance": "pending", "production_accuracy_claim": false}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".proof.json", proof, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("changed header parts=%v; all other ZIP parts unchanged; no visual acceptance claim", changedParts)
}

func fmtHeaderGapSHA(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
