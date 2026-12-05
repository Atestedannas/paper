package repaircontract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func TestPublicFormulaMutationDetection(t *testing.T) {
	path := os.Getenv("PAPER_MUTATION_MANIFEST")
	if path == "" {
		t.Skip("set PAPER_MUTATION_MANIFEST to public DOCX mutation manifest")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Cases []struct {
			Kind       string `json:"kind"`
			Source     string `json:"source"`
			Mutated    string `json:"mutated"`
			SourceSHA  string `json:"source_sha256"`
			MutatedSHA string `json:"mutated_sha256"`
			Expected   string `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Cases) == 0 {
		t.Fatal("mutation manifest is empty")
	}
	for _, tc := range manifest.Cases {
		t.Run(tc.Kind, func(t *testing.T) {
			for _, file := range []struct{ path, sha string }{{tc.Source, tc.SourceSHA}, {tc.Mutated, tc.MutatedSHA}} {
				data, err := os.ReadFile(file.path)
				if err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(data)
				if hex.EncodeToString(sum[:]) != file.sha {
					t.Fatalf("SHA256(%s) changed since injection", file.path)
				}
			}
			before, err := CaptureStructure(tc.Source)
			if err != nil {
				t.Fatal(err)
			}
			after, err := CaptureStructure(tc.Mutated)
			if err != nil {
				t.Fatal(err)
			}
			if before.Formulas == 0 || before.Formulas != after.Formulas {
				t.Fatalf("mutation formula count=%d -> %d, want same nonzero count", before.Formulas, after.Formulas)
			}
			issues := ValidateStructurePreserved(before, after)
			if !hasStructureIssue(issues, tc.Expected) {
				t.Errorf("ValidateStructurePreserved(%s)=%v, want %s", tc.Kind, issues, tc.Expected)
			}
			t.Logf("%s: formulas=%d expected damage detected=%t", tc.Kind, before.Formulas, hasStructureIssue(issues, tc.Expected))
		})
	}
}
