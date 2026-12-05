package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const tocChapterGuide = "目录中的章标题行采用小四号字，中文采用黑体，英文和数字采用Arial体，固定行距20磅，段前6磅，段后0磅；其他内容采用宋体小四号字，英文和数字用Times New Roman体，行距20磅，段前、段后均为0磅。"

func TestQualifiedTOCGuideDoesNotExtrapolateChapterFonts(t *testing.T) {
	for _, guide := range []string{
		"目录中的章标题行采用小四号黑体，英文采用Arial。",
		"其他内容采用小四号宋体，英文采用Times New Roman。",
		"目录中的章标题行采用小四号黑体；正文采用五号宋体。其他内容采用三号黑体。",
	} {
		template := writeCQRWSTDocx(t, `<w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>`+guide+`</w:t></w:r></w:p>`)
		profile, err := templateprofile.Extract(template)
		if err != nil {
			t.Fatal(err)
		}
		profile = templatecontract.ExecutionProfile(profile, templatecontract.Build(profile))
		if rule, ok := RoleStyleRequirementForText(profile, "toc_entry", "1.1 Background2", 2); ok && (rule.FontEastAsia != "" || rule.FontSizeHalfPt != "" || rule.FontASCII != "") {
			t.Errorf("RoleStyleRequirementForText(level2, %q) = %+v, want no unbound/chapter-only values", guide, rule)
		}
	}
}

func TestQualifiedTOCGuideCompilesSeparateChapterAndOtherRequirements(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>`+tocChapterGuide+`</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	profile = templatecontract.ExecutionProfile(profile, templatecontract.Build(profile))
	for _, tc := range []struct {
		text            string
		level           int
		eastAsia, latin string
		before          string
	}{
		{"1 绪论1", 1, "黑体", "Arial", "120"},
		{"第2章 Methods 10", 1, "黑体", "Arial", "120"},
		{"Chapter 1 Methods 12", 1, "黑体", "Arial", "120"},
		{"CHAPTER IV Results 30", 1, "黑体", "Arial", "120"},
		{"Chapter 1 Methods 12", 2, "宋体", "Times New Roman", "0"},
		{"1.1 Background2", 2, "宋体", "Times New Roman", "0"},
		{"1.1.1 模型3", 3, "宋体", "Times New Roman", "0"},
		{"参考文献55", 1, "宋体", "Times New Roman", "0"},
		{"附录A 试验60", 1, "宋体", "Times New Roman", "0"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			rule, ok := RoleStyleRequirementForText(profile, "toc_entry", tc.text, tc.level)
			rule, _ = templateprofile.ExecutableStyle(rule)
			if !ok || rule.FontSizeHalfPt != "24" || rule.FontEastAsia != tc.eastAsia || rule.FontASCII != tc.latin || rule.FontHAnsi != tc.latin || rule.BeforeTwips != tc.before || rule.AfterTwips != "0" {
				t.Errorf("RoleStyleRequirementForText(%q, level %d) = %+v found:%t, want size24/%s/%s/before%s/after0", tc.text, tc.level, rule, ok, tc.eastAsia, tc.latin, tc.before)
			}
		})
	}
}

func TestQualifiedTOCGuideResolvesConflictingSampleFonts(t *testing.T) {
	var body strings.Builder
	for _, level := range []string{"1", "2"} {
		for _, size := range []string{"20", "28"} {
			body.WriteString(`<w:p><w:pPr><w:pStyle w:val="TOC` + level + `"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="` + size + `"/></w:rPr><w:t>参考文献55</w:t></w:r></w:p>`)
		}
	}
	body.WriteString(`<w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>` + tocChapterGuide + `</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(writeCQRWSTDocx(t, body.String()))
	if err != nil {
		t.Fatal(err)
	}
	profile = templatecontract.ExecutionProfile(profile, templatecontract.Build(profile))
	for _, level := range []int{1, 2} {
		rule, _ := RoleStyleRequirementForText(profile, "toc_entry", "参考文献55", level)
		rule, _ = templateprofile.ExecutableStyle(rule)
		if rule.FontSizeHalfPt != "24" || rule.FontASCII != "Times New Roman" || rule.FontHAnsi != "Times New Roman" {
			t.Errorf("qualified TOC with conflicting samples (level %d) = size %q fonts %q/%q, want 24/TNR/TNR", level, rule.FontSizeHalfPt, rule.FontASCII, rule.FontHAnsi)
		}
	}
}

func TestQualifiedTOCGuideSavedRepairKeepsFieldsAndIndent(t *testing.T) {
	template := writeCQRWSTDocx(t, `<w:p><w:r><w:t>论文格式要求</w:t></w:r></w:p><w:p><w:r><w:t>`+tocChapterGuide+`</w:t></w:r></w:p>`)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	profile = templatecontract.ExecutionProfile(profile, templatecontract.Build(profile))
	body := `<w:p w14:paraId="TC01"><w:pPr><w:pStyle w:val="TOC1"/><w:tabs><w:tab w:val="right" w:pos="9000" w:leader="dot"/></w:tabs></w:pPr><w:hyperlink w:anchor="chapter"><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Calibri"/><w:sz w:val="18"/></w:rPr><w:t>1 绪论</w:t></w:r></w:hyperlink><w:r><w:tab/></w:r><w:r><w:instrText>PAGEREF chapter</w:instrText></w:r><w:r><w:t>1</w:t></w:r></w:p>` +
		`<w:p w14:paraId="TC02"><w:pPr><w:pStyle w:val="TOC2"/><w:ind w:leftChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体" w:ascii="Arial"/><w:sz w:val="18"/></w:rPr><w:t>1.1 Background2</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter"/><w:r><w:t>1 绪论</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	assignments := []roleclassify.Assignment{{NodeID: "p:TC01", Role: "toc_entry", Text: "1 绪论1", LogicalLevel: 1, Trusted: true}, {NodeID: "p:TC02", Role: "toc_entry", Text: "1.1 Background2", LogicalLevel: 2, Trusted: true}}
	for _, legacy := range []bool{false, true} {
		path := writeCQRWSTDocx(t, body)
		if legacy {
			_, err = ApplyTemplateProfileTOCStyles(context.Background(), path, profile)
		} else {
			_, err = ApplyRoleFormatPlan(context.Background(), path, profile, assignments)
		}
		if err != nil {
			t.Fatal(err)
		}
		got := readCQRWSTDocumentXML(t, path)
		for _, token := range []string{`w:eastAsia="黑体"`, `w:ascii="Arial"`, `w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `w:sz w:val="24"`, `w:leftChars="200"`, `w:leader="dot"`, `w:anchor="chapter"`, `PAGEREF chapter`} {
			if !strings.Contains(got, token) {
				t.Errorf("saved TOC (legacy:%t) missing %s", legacy, token)
			}
		}
		if !legacy {
			if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
				t.Errorf("ValidateRoleFormatPlan(saved qualified TOC) = %v,%v, want no errors", issues, err)
			}
		}
	}
}
