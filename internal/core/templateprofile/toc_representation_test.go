package templateprofile

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractManualTOCRepresentationDoesNotBecomePortableGeometry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literal-leader-layout.docx")
	row := `<w:p><w:pPr><w:jc w:val="distribute"/><w:ind w:leftChars="200"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">    1.1 课题背景…………1</w:t></w:r></w:p>`
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p>` + row + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["toc_entry_2"]
	if got.Alignment != "" || got.LeftChars != "" || got.PropertyEvidence["Alignment"].State != "unresolved" || got.PropertyEvidence["LeftChars"].State != "unresolved" {
		t.Errorf("Extract(literal leader plus padding).TOC2 = align:%q left:%q evidence:%+v, want representation-dependent geometry unresolved", got.Alignment, got.LeftChars, got.PropertyEvidence)
	}
	if got.FontEastAsia != "宋体" || got.FontSizeHalfPt != "24" || got.Line != "400" || got.LineRule != "exact" {
		t.Errorf("Extract(literal leader plus padding) lost independent font/line: %+v", got)
	}
	if len(got.Sources) != 1 || got.Sources[0].PropertyEvidence["Alignment"].Value != "distribute" || got.Sources[0].PropertyEvidence["LeftChars"].Value != "200" {
		t.Errorf("Extract(literal leader plus padding) lost original sample evidence: %+v", got.Sources)
	}
}

func TestExtractExplicitTOCGeometryCanResolveManualRepresentation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "explicit-leader-layout.docx")
	guide := "目录中的章标题行采用小三号黑体；其他内容采用小四号宋体，左对齐，左缩进4个字符。"
	row := `<w:p><w:pPr><w:jc w:val="distribute"/><w:ind w:leftChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">    1.1 课题背景…………1</w:t></w:r></w:p>`
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + guide + `</w:t></w:r></w:p><w:p><w:r><w:t>7-1.理工类毕业设计（论文）范本</w:t></w:r></w:p><w:p><w:r><w:t>目录</w:t></w:r></w:p>` + row + `</w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["toc_entry_2"]
	if got.Alignment != "left" || got.LeftChars != "400" || !strings.HasPrefix(got.PropertyEvidence["LeftChars"].Source, "explicit_requirement:") {
		t.Errorf("Extract(explicit TOC geometry) = align:%q left:%q evidence:%+v, want left/400 from guide instead of literal representation", got.Alignment, got.LeftChars, got.PropertyEvidence["LeftChars"])
	}
}

func TestExtractNativeTOCGeometryRemainsIndependentOfManualHeuristic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "native-leader-layout.docx")
	row := `<w:p><w:pPr><w:pStyle w:val="TOC2"/><w:jc w:val="distribute"/><w:ind w:leftChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">    1.1 课题背景…………1</w:t></w:r></w:p>`
	writeDocxEntries(t, path, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p>` + row + `</w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="TOC2"><w:name w:val="toc 2"/></w:style></w:styles>`,
	})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	got := profile.Styles["toc_entry_2"]
	if got.Alignment != "distribute" || got.LeftChars != "200" {
		t.Errorf("Extract(native TOC) = align:%q left:%q, want native evidence retained without manual-only inference", got.Alignment, got.LeftChars)
	}
}

func TestExtractManualTOCPaddingDoesNotFabricateUnrelatedIndentBlocks(t *testing.T) {
	t.Run("only_declared_leftChars_is_blocked", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "padded-leftchars-only.docx")
		row := `<w:p><w:pPr><w:ind w:leftChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">    1.1 课题背景…………1</w:t></w:r></w:p>`
		writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p>` + row + `</w:body></w:document>`})
		profile, err := Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		got := profile.Styles["toc_entry_2"]
		if got.PropertyEvidence["LeftChars"].State != "unresolved" {
			t.Fatalf("expected LeftChars unresolved, got %+v", got.PropertyEvidence["LeftChars"])
		}
		for _, undeclared := range []string{"HangingChars", "HangingTwips", "FirstLineChars", "FirstLineTwips", "LeftTwips"} {
			if st := got.PropertyEvidence[undeclared].State; st == "unresolved" {
				t.Errorf("undeclared property %s should not be marked unresolved: %+v", undeclared, got.PropertyEvidence[undeclared])
			}
		}
		_, blocked := ExecutableStyle(got)
		for _, b := range blocked {
			if b == "HangingChars" || b == "HangingTwips" || b == "FirstLineChars" || b == "FirstLineTwips" || b == "LeftTwips" {
				t.Errorf("unexpected blocked undeclared property %s in %v", b, blocked)
			}
		}
	})

	t.Run("dual_left_units_block_primary_and_supersede_partner", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "padded-dual-left.docx")
		row := `<w:p><w:pPr><w:ind w:leftChars="200" w:left="420"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">    1.1 课题背景…………1</w:t></w:r></w:p>`
		writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p>` + row + `</w:body></w:document>`})
		profile, err := Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		got := profile.Styles["toc_entry_2"]
		if got.PropertyEvidence["LeftChars"].State != "unresolved" {
			t.Fatalf("expected LeftChars unresolved, got %+v", got.PropertyEvidence["LeftChars"])
		}
		if got.LeftTwips != "" || got.PropertyEvidence["LeftTwips"].Source != "superseded_by_LeftChars" {
			t.Fatalf("expected LeftTwips cleared and superseded_by_LeftChars, got %q %+v", got.LeftTwips, got.PropertyEvidence["LeftTwips"])
		}
		_, blocked := ExecutableStyle(got)
		hasLeftChars, hasLeftTwips := false, false
		for _, b := range blocked {
			if b == "LeftChars" {
				hasLeftChars = true
			}
			if b == "LeftTwips" {
				hasLeftTwips = true
			}
		}
		if !hasLeftChars || hasLeftTwips {
			t.Errorf("blocked=%v, want LeftChars blocked without duplicate LeftTwips", blocked)
		}
	})

	t.Run("pure_whitespace_padding_without_ind_marks_leftChars", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "padded-no-ind.docx")
		row := `<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">    1.1 课题背景…………1</w:t></w:r></w:p>`
		writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>目录</w:t></w:r></w:p>` + row + `</w:body></w:document>`})
		profile, err := Extract(path)
		if err != nil {
			t.Fatal(err)
		}
		got := profile.Styles["toc_entry_2"]
		if got.PropertyEvidence["LeftChars"].State != "unresolved" || !got.ReviewRequired {
			t.Fatalf("expected LeftChars unresolved and ReviewRequired=true, got %+v", got)
		}
	})
}
