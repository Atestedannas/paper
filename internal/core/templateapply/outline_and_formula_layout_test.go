package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestFullOutlineHierarchyAndBodyLeakCleanup(t *testing.T) {
	rule := func(label, size string) templateprofile.StyleRule {
		return templateprofile.StyleRule{
			Label:          label,
			FontEastAsia:   "宋体",
			FontSizeHalfPt: size,
			Line:           "400",
			LineRule:       "exact",
			PropertyEvidence: map[string]templateprofile.PropertyEvidence{
				"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement:宋体"},
				"FontSizeHalfPt": {Value: size, State: "resolved", Source: "explicit_requirement:字号"},
				"Line":           {Value: "400", State: "resolved", Source: "explicit_requirement:固定20磅"},
				"LineRule":       {Value: "exact", State: "resolved", Source: "explicit_requirement:固定20磅"},
			},
		}
	}
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"heading_1":              rule("heading_1", "32"),
			"heading_2":              rule("heading_2", "30"),
			"heading_3":              rule("heading_3", "28"),
			"heading_4":              rule("heading_4", "24"),
			"references_title":       rule("references_title", "32"),
			"acknowledgements_title": rule("acknowledgements_title", "32"),
			"body":                   rule("body", "24"),
		},
	}

	bodyXML := "" +
		`<w:p w14:paraId="H1"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="H2"><w:r><w:t>1.1 研究背景</w:t></w:r></w:p>` +
		`<w:p w14:paraId="H3"><w:r><w:t>1.1.1 现状分析</w:t></w:r></w:p>` +
		`<w:p w14:paraId="H4"><w:r><w:t>1.1.1.1 细节说明</w:t></w:r></w:p>` +
		`<w:p w14:paraId="REF"><w:r><w:t>参考文献</w:t></w:r></w:p>` +
		`<w:p w14:paraId="ACK"><w:r><w:t>致谢</w:t></w:r></w:p>` +
		// 误带标题样式与大纲级别的正文段 -> 应清洗为 outlineLvl=9
		`<w:p w14:paraId="BLEAK"><w:pPr><w:pStyle w:val="Heading2"/><w:outlineLvl w:val="1"/></w:pPr><w:r><w:t>误带大纲级别的正文段落。</w:t></w:r></w:p>` +
		// 正常正文段 -> 不注入多余 outlineLvl
		`<w:p w14:paraId="BNORM"><w:r><w:t>正常普通正文段落。</w:t></w:r></w:p>` +
		// 含分式公式的正文段 -> exact 应自动放宽为 atLeast
		`<w:p w14:paraId="BMATH"><w:r><w:t>公式结果为</w:t></w:r><m:oMath><m:f><m:num><m:r><m:t>a</m:t></m:r></m:num><m:den><m:r><m:t>b</m:t></m:r></m:den></m:f></m:oMath></w:p>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:H1", Role: "heading_1", Index: 0, Trusted: true, Confidence: 0.95},
		{NodeID: "p:H2", Role: "heading_2", Index: 1, Trusted: true, Confidence: 0.95},
		{NodeID: "p:H3", Role: "heading_3", Index: 2, Trusted: true, Confidence: 0.95},
		{NodeID: "p:H4", Role: "heading_4", Index: 3, Trusted: true, Confidence: 0.95},
		{NodeID: "p:REF", Role: "references_title", Index: 4, Trusted: true, Confidence: 0.95},
		{NodeID: "p:ACK", Role: "acknowledgements_title", Index: 5, Trusted: true, Confidence: 0.95},
		{NodeID: "p:BLEAK", Role: "body", Index: 6, Trusted: true, Confidence: 0.95},
		{NodeID: "p:BNORM", Role: "body", Index: 7, Trusted: true, Confidence: 0.95},
		{NodeID: "p:BMATH", Role: "body", Index: 8, Trusted: true, Confidence: 0.95, Evidence: []string{"ooxml:inline_math_body_prose"}},
	}

	path := writeCQRWSTDocx(t, bodyXML)
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan() error = %v", err)
	}

	got := readCQRWSTDocumentXML(t, path)
	slicePara := func(id string) string {
		marker := `w14:paraId="` + id + `"`
		s := strings.Index(got, marker)
		if s < 0 {
			t.Fatalf("missing paragraph %s", id)
		}
		e := strings.Index(got[s:], "</w:p>")
		return got[s : s+e+len("</w:p>")]
	}

	for id, wantLvl := range map[string]string{
		"H1":    `w:val="0"`,
		"H2":    `w:val="1"`,
		"H3":    `w:val="2"`,
		"H4":    `w:val="3"`,
		"REF":   `w:val="0"`,
		"ACK":   `w:val="0"`,
		"BLEAK": `w:val="9"`,
	} {
		p := slicePara(id)
		if !strings.Contains(p, `<w:outlineLvl `+wantLvl+`/>`) {
			t.Errorf("para %s expected outlineLvl %s, got: %s", id, wantLvl, p)
		}
	}
	if strings.Contains(slicePara("BNORM"), "<w:outlineLvl") {
		t.Errorf("normal body BNORM should not receive unnecessary outlineLvl: %s", slicePara("BNORM"))
	}
	mathPara := slicePara("BMATH")
	if !strings.Contains(mathPara, `w:lineRule="atLeast"`) || strings.Contains(mathPara, `w:lineRule="exact"`) {
		t.Errorf("tall math paragraph expected lineRule=atLeast, got: %s", mathPara)
	}

	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
	}
}

func TestNormalizeDisplayFormulaTabStopsAndIdempotence(t *testing.T) {
	// A4 宽度 11906 - 左 1701 - 右 1701 = 8504，居中 = 4252
	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:  "11906",
			MarginLeftTwips: "1701",
			MarginRightTwips: "1701",
		},
	}
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="F1"><w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="200" w:firstLine="480"/></w:pPr><m:oMathPara><m:oMath><m:r><m:t>E=mc^2</m:t></m:r></m:oMath></m:oMathPara><w:r><w:t>(2-1)</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed := NormalizeDisplayFormulaTabStopsInDocumentXML(docXML, profile, nil)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	for _, want := range []string{
		`<w:tab w:val="center" w:pos="4252"/>`,
		`<w:tab w:val="right" w:pos="8504"/>`,
		`w:lineRule="atLeast"`,
		`w:firstLine="0"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if _, again := NormalizeDisplayFormulaTabStopsInDocumentXML(got, profile, nil); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}
}

func TestNormalizeDisplayFormulaFakeSpacesConvertedToTabsAndIdempotent(t *testing.T) {
	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1701",
			MarginRightTwips: "1701",
		},
	}
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="FS1"><w:pPr><w:jc w:val="center"/></w:pPr><m:oMathPara><m:oMath><m:r><m:t>y=ax+b</m:t></m:r></m:oMath></m:oMathPara><w:r><w:t xml:space="preserve">          (3-1)</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed, rewrites := NormalizeDisplayFormulaTabStopsInDocumentXMLWithRewrites(docXML, profile, nil)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	if strings.Count(got, "<w:tab/>") != 2 {
		t.Fatalf("expected 2 <w:tab/> (center + right), got: %s", got)
	}
	if !strings.Contains(got, `<w:jc w:val="left"/>`) || !strings.Contains(got, `<w:t>(3-1)</w:t>`) {
		t.Fatalf("expected left alignment for tab stops and clean (3-1), got: %s", got)
	}
	if len(rewrites) != 0 {
		t.Fatalf("expected no rewrite ledger when trimmed plain text is unchanged, got %+v", rewrites)
	}
	if paragraphPlainText(got) != "(3-1)" {
		t.Fatalf("expected visible formula number preserved as (3-1), got %q", paragraphPlainText(got))
	}
	// 幂等复检
	if got2, again, rewrites2 := NormalizeDisplayFormulaTabStopsInDocumentXMLWithRewrites(got, profile, nil); again != 0 || got2 != got || len(rewrites2) != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d / %v", again, rewrites2)
	}
}

func TestMathTypeOLEFormulaTabStopsAndExactLineRelaxation(t *testing.T) {
	profile := &templateprofile.Profile{
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips:   "11906",
			MarginLeftTwips:  "1701",
			MarginRightTwips: "1701", // printable = 8504, center = 4252
		},
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				Label:          "body",
				FontEastAsia:   "宋体",
				FontSizeHalfPt: "24",
				Line:           "400",
				LineRule:       "exact",
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement:宋体"},
					"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "explicit_requirement:小四"},
					"Line":           {Value: "400", State: "resolved", Source: "explicit_requirement:固定20磅"},
					"LineRule":       {Value: "exact", State: "resolved", Source: "explicit_requirement:固定20磅"},
				},
			},
		},
	}

	oleFormula := `<w:object><o:OLEObject Type="Embed" ProgID="Equation.DSMT4"/></w:object>`
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:o="urn:schemas-microsoft-com:office:office" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p w14:paraId="MT1"><w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="200" w:firstLine="480"/></w:pPr><w:r>` + oleFormula + `</w:r><w:r><w:t>(3-2)</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	got, changed := NormalizeDisplayFormulaTabStopsInDocumentXML(docXML, profile, nil)
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	for _, want := range []string{
		`<w:tab w:val="center" w:pos="4252"/>`,
		`<w:tab w:val="right" w:pos="8504"/>`,
		`w:lineRule="atLeast"`,
		`w:firstLine="0"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("MathType formula missing %q in %s", want, got)
		}
	}
	if _, again := NormalizeDisplayFormulaTabStopsInDocumentXML(got, profile, nil); again != 0 {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", again)
	}

	// Verify RoleFormatPlan Apply + Validate both relax exact -> atLeast for MathType prose paragraph
	bodyOLE := `<w:p w14:paraId="MT2"><w:r><w:t>将参数代入</w:t></w:r><w:r>` + oleFormula + `</w:r><w:r><w:t>得到最终结果。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, bodyOLE)
	roles := []roleclassify.Assignment{{NodeID: "p:MT2", Role: "body", Index: 0, Trusted: true, Confidence: 0.95}}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil {
		t.Fatalf("ApplyRoleFormatPlan() error = %v", err)
	}
	saved := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(saved, `w:lineRule="atLeast"`) || strings.Contains(saved, `w:lineRule="exact"`) {
		t.Errorf("expected MathType inline body paragraph to relax exact -> atLeast, got: %s", saved)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
	}
}
