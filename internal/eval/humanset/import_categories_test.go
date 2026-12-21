package humanset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportAllCategoriesIntoAnnotationAndValidateDataset(t *testing.T) {
	dir := copyExampleDataset(t)
	srcPath := filepath.Join(dir, "docs", "example-dev-01", "source.docx")
	tmpDir := t.TempDir()

	writeTempCSV := func(name, content string) string {
		p := filepath.Join(tmpDir, name)
		if err := os.WriteFile(p, []byte("\xEF\xBB\xBF"+content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	ruleCSV := writeTempCSV("rule.csv", "role,property,want,evidence_note\nbody,FontEastAsia,宋体,模板要求\nbody,FontSizeHalfPt,24,模板小四号\n")
	outputCSV := writeTempCSV("output.csv", "node_id,role,path,want,evidence_note\np:10000007,body,r/rPr/rFonts/@eastAsia,宋体,正文宋体\np:10000007,body,r/rPr/sz/@val,24,正文小四\n")
	protectedCSV := writeTempCSV("protected.csv", "node_id,role,path,want,evidence_note\np:10000001,cover_title,r/rPr/sz/@val,44,封面标题字号保护\n")
	pageCSV := writeTempCSV("page.csv", "section_id,property,want,evidence_note\nsect-1,pgSz/@w,11906,A4宽度\nsect-1,pgSz/@h,16838,A4高度\n")
	tableCSV := writeTempCSV("table.csv", "table_id,kind,property,want,evidence_note\nbody:table:1,data_table,semantic_kind,metrics,数据表\ncover:table:1,layout_table,semantic_kind,cover_info,封面布局表\n")
	hfCSV := writeTempCSV("hf.csv", "part,property,want,evidence_note\nword/header1.xml,text,示例高校,页眉文字\nword/footer1.xml,page_num_format,decimal,页码数字\n")
	tocCSV := writeTempCSV("toc.csv", "target_id,property,want,evidence_note\ntoc:title,text,目 录,目录标题\ntoc:field,max_levels,3,三级标题\n")

	for _, targetRel := range []string{
		filepath.Join("annotations", "example-dev-01", "annotator-a.json"),
		filepath.Join("annotations", "example-dev-01", "annotator-b.json"),
		filepath.Join("annotations", "example-dev-01", "adjudicated.json"),
	} {
		annPath := filepath.Join(dir, targetRel)
		cases := []struct {
			cat  string
			csv  string
			src  string
			want int
		}{
			{"rule", ruleCSV, "", 2},
			{"output", outputCSV, srcPath, 2},
			{"protected_output", protectedCSV, srcPath, 1},
			{"page", pageCSV, "", 2},
			{"table", tableCSV, "", 2},
			{"header_footer", hfCSV, "", 2},
			{"toc", tocCSV, "", 2},
		}
		for _, tc := range cases {
			cnt, err := ImportCategoryCSVIntoAnnotation(tc.cat, annPath, tc.csv, tc.src)
			if err != nil {
				t.Fatalf("import %s into %s failed: %v", tc.cat, targetRel, err)
			}
			if cnt != tc.want {
				t.Fatalf("import %s count=%d, want %d", tc.cat, cnt, tc.want)
			}
		}
	}

	summary, err := ValidateDataset(dir)
	if err != nil {
		t.Fatalf("ValidateDataset after full category import failed: %v", err)
	}
	if len(summary.IneligibleCategories) != 0 {
		t.Fatalf("unexpected ineligible categories: %v", summary.IneligibleCategories)
	}
}

func TestImportCategoryCSVRejectsInvalidInputs(t *testing.T) {
	dir := copyExampleDataset(t)
	annPath := filepath.Join(dir, "annotations", "example-dev-01", "annotator-a.json")
	srcPath := filepath.Join(dir, "docs", "example-dev-01", "source.docx")
	tmpDir := t.TempDir()

	writeTempCSV := func(name, content string) string {
		p := filepath.Join(tmpDir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	cases := []struct {
		name    string
		cat     string
		csv     string
		src     string
		wantErr string
	}{
		{
			name:    "不支持的类别",
			cat:     "unknown_cat",
			csv:     writeTempCSV("u.csv", "a,b\n1,2\n"),
			wantErr: "unsupported category",
		},
		{
			name:    "非法表格语义分类",
			cat:     "table",
			csv:     writeTempCSV("bad_table.csv", "table_id,kind,property,want,evidence_note\nt1,magic_table,semantic_kind,x,说明\n"),
			wantErr: "invalid table kind",
		},
		{
			name:    "重复page主键",
			cat:     "page",
			csv:     writeTempCSV("dup_page.csv", "section_id,property,want,evidence_note\ns1,pgSz/@w,11906,a\ns1,pgSz/@w,11906,b\n"),
			wantErr: "duplicate page annotation",
		},
		{
			name:    "output中NodeID不存在于源DOCX",
			cat:     "output",
			csv:     writeTempCSV("bad_node.csv", "node_id,role,path,want,evidence_note\np:NOPE9999,body,r/rPr/sz/@val,24,说明\n"),
			src:     srcPath,
			wantErr: "not found in source DOCX",
		},
		{
			name:    "rule中非法角色名",
			cat:     "rule",
			csv:     writeTempCSV("bad_rule.csv", "role,property,want,evidence_note\nnot_a_role,FontSizeHalfPt,24,说明\n"),
			wantErr: "invalid role",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ImportCategoryCSVIntoAnnotation(tc.cat, annPath, tc.csv, tc.src); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got err=%v, want contains %q", err, tc.wantErr)
			}
		})
	}
}
