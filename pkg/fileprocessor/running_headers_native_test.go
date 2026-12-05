package fileprocessor

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This opt-in regression uses a real candidate and verifies every package part,
// rather than treating a successful PDF export as a formatting acceptance.
func TestNativeHeaderSelectorRepairOnActualCandidate(t *testing.T) {
	input, output := os.Getenv("PAPER_NATIVE_HEADER_INPUT"), os.Getenv("PAPER_NATIVE_HEADER_OUTPUT")
	if input == "" || output == "" {
		t.Skip("set PAPER_NATIVE_HEADER_INPUT and PAPER_NATIVE_HEADER_OUTPUT")
	}
	original, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(input) == filepath.Clean(output) {
		t.Fatal("input and output must differ")
	}
	if err := os.WriteFile(output, original, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := readDocxEntries(output)
	if err != nil {
		t.Fatal(err)
	}
	if err := RepairRunningHeaders(output); err != nil {
		t.Fatal(err)
	}
	after, err := readDocxEntries(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) {
		t.Errorf("package entries=%d, want %d", len(after), len(before))
	}
	var changed []string
	for name, content := range before {
		want := content
		if strings.HasPrefix(name, "word/header") && strings.HasSuffix(name, ".xml") {
			want = bytes.ReplaceAll(content, []byte(`STYLEREF &#34;heading 1&#34;`), []byte(`STYLEREF 1`))
		}
		if !bytes.Equal(want, after[name]) {
			t.Errorf("RepairRunningHeaders changed %s outside the authorized built-in field selector", name)
		}
		if !bytes.Equal(content, after[name]) {
			changed = append(changed, name)
		}
	}
	first, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if err := RepairRunningHeaders(output); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Error("second header repair changed the candidate")
	}
	sourceAfter, err := os.ReadFile(input)
	if err != nil || !bytes.Equal(sourceAfter, original) {
		t.Fatal("header repair changed source candidate")
	}
	hash := func(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
	report := map[string]any{
		"input": input, "input_sha256": hash(original), "output": output, "output_sha256": hash(first),
		"changed_parts": changed, "authorized_change": "built-in STYLEREF selector only",
		"all_other_package_bytes_equal": true, "second_repair_unchanged": true,
		"production_accuracy_claim": false,
	}
	if t.Failed() {
		return
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".header.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("repaired %d header parts; all other package bytes unchanged", len(changed))
}
