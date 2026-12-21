package humanset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseNodesCSVValidAndRFC4180Escaping(t *testing.T) {
	csvData := "\xEF\xBB\xBF#,NodeID,部件,原文预览,role,apply,evidence_note\n" +
		"1,p:10000001,word/document.xml,\"含逗号,与\"\"引号\"\"的正文\",body,TRUE,\"说明A, 带逗号\"\n" +
		"2,p:10000002,word/document.xml,封面标题,cover_title,false,封面顶部\n" +
		"3,p:10000003,word/document.xml,未确定段落,unknown,,待复核\n"

	nodes, err := ParseNodesCSV([]byte(csvData))
	if err != nil {
		t.Fatalf("ParseNodesCSV failed: %v", err)
	}
	if len(nodes) != 3 {
		t.Fatalf("len(nodes) = %d, want 3", len(nodes))
	}
	if nodes[0].NodeID != "p:10000001" || nodes[0].Role != "body" || nodes[0].Apply == nil || !*nodes[0].Apply || nodes[0].EvidenceNote != "说明A, 带逗号" {
		t.Fatalf("unexpected node 0: %#v", nodes[0])
	}
	if nodes[1].Apply == nil || *nodes[1].Apply {
		t.Fatalf("unexpected node 1 apply: %#v", nodes[1])
	}
	if nodes[2].Apply != nil {
		t.Fatalf("node 2 empty apply should be nil, got %v", *nodes[2].Apply)
	}
}

func TestParseNodesCSVRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name    string
		csv     string
		wantErr string
	}{
		{
			name:    "非法角色名",
			csv:     "NodeID,role,apply,evidence_note\np:10000001,originality_declaration_body,TRUE,说明\n",
			wantErr: "invalid role",
		},
		{
			name:    "重复NodeID",
			csv:     "NodeID,role,apply,evidence_note\np:10000001,body,TRUE,a\np:10000001,title,TRUE,b\n",
			wantErr: "duplicate node_id",
		},
		{
			name:    "空evidence_note",
			csv:     "NodeID,role,apply,evidence_note\np:10000001,body,TRUE,   \n",
			wantErr: "evidence_note is empty",
		},
		{
			name:    "非法apply值",
			csv:     "NodeID,role,apply,evidence_note\np:10000001,body,maybe,说明\n",
			wantErr: "invalid apply",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseNodesCSV([]byte(tc.csv)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got err=%v, want contains %q", err, tc.wantErr)
			}
		})
	}
}

func TestImportNodesCSVIntoAnnotationPreservesMetadataAndChecksSource(t *testing.T) {
	dir := copyExampleDataset(t)
	annPath := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
	srcPath := filepath.Join(dir, "docs", "example-dev-01", "source.docx")

	goodCSV := filepath.Join(t.TempDir(), "good.csv")
	if err := os.WriteFile(goodCSV, []byte("NodeID,role,apply,evidence_note\np:10000001,cover_title,false,示例说明\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	count, err := ImportNodesCSVIntoAnnotation(annPath, goodCSV, srcPath)
	if err != nil {
		t.Fatalf("ImportNodesCSVIntoAnnotation failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
	loaded, err := LoadAnnotation(annPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DocID != "example-dev-01" || loaded.Role != "annotator_a" || len(loaded.Rules) == 0 {
		t.Fatalf("metadata or rules lost after import: %#v", loaded)
	}
	if len(loaded.Nodes) != 1 || loaded.Nodes[0].NodeID != "p:10000001" {
		t.Fatalf("imported nodes mismatch: %#v", loaded.Nodes)
	}

	badCSV := filepath.Join(t.TempDir(), "bad.csv")
	if err := os.WriteFile(badCSV, []byte("NodeID,role,apply,evidence_note\np:DEADBEEF,body,TRUE,不存在\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportNodesCSVIntoAnnotation(annPath, badCSV, srcPath); err == nil || !strings.Contains(err.Error(), "not found in source DOCX") {
		t.Fatalf("expected missing source node error, got %v", err)
	}
}
