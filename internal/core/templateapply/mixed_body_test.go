package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestMixedBodyRepairsExplicitBaseFormatPreservingEmphasis(t *testing.T) {
	profile := mixedBodyTestProfile()
	const emphasis = `<w:i/><w:b/><w:color w:val="FF0000"/><w:u w:val="single"/><w:vertAlign w:val="superscript"/><w:strike/>`
	body := `<w:p w14:paraId="ABC123"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr>` + emphasis + `<w:rFonts w:ascii="Calibri" w:hint="eastAsia" w:cs="Arial"/><w:sz w:val="20"/></w:rPr><w:t>x</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>=1 中文</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := mixedBodyTestRoles()
	if count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(mixed body) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, marker := range []string{`<w:i/>`, `<w:b/>`, `<w:color w:val="FF0000"/>`, `<w:u w:val="single"/>`, `<w:vertAlign w:val="superscript"/>`, `<w:strike/>`, `w:ascii="Times New Roman"`, `w:eastAsia="宋体"`, `w:line="360"`, `w:hint="eastAsia"`, `w:cs="Arial"`} {
		if !strings.Contains(got, marker) {
			t.Errorf("ApplyRoleFormatPlan(mixed body) XML missing %s: %s", marker, got)
		}
	}
	if paragraphPlainText(got) != "x=1 中文" {
		t.Errorf("ApplyRoleFormatPlan(mixed body) text=%q, want x=1 中文", paragraphPlainText(got))
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(mixed body) = %v, %v, want no issues", issues, err)
	}
	if count, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 0 {
		t.Errorf("CheckRoleFormatPlan(mixed body) = %d, %v, want 0/nil", count, err)
	}
}

func TestMixedBodyComplexBoundariesPreserveOriginal(t *testing.T) {
	for _, boundary := range []string{`<w:bookmarkStart w:id="1" w:name="x"/>`, `<w:commentRangeStart w:id="1"/>`, `<w:fldChar w:fldCharType="begin"/>`, `<w:instrText>REF x</w:instrText>`, `<w:drawing/>`, `<w:ins w:id="1"/>`} {
		t.Run(boundary, func(t *testing.T) {
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123">`+boundary+`<w:r><w:t>正文 x</w:t></w:r></w:p>`)
			before := readCQRWSTDocumentXML(t, path)
			if count, err := ApplyRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || count != 0 {
				t.Errorf("ApplyRoleFormatPlan(boundary %s) = %d, %v, want preserved", boundary, count, err)
			}
			if got := readCQRWSTDocumentXML(t, path); got != before {
				t.Errorf("ApplyRoleFormatPlan(boundary %s) changed protected XML", boundary)
			}
			issues, err := ValidateRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles())
			verified := VerifiedFormatPlan(BuildRoleFormatPlan(mixedBodyTestProfile(), mixedBodyTestRoles()), issues)
			if len(verified[0].ReviewProperties) == 0 || verified[0].Reason == "resolved_properties_applied" {
				t.Error("unsafe mixed paragraph reported as resolved")
			}
			if err != nil || len(issues) == 0 {
				t.Errorf("ValidateRoleFormatPlan(boundary %s) = %v, %v, want review evidence", boundary, issues, err)
			}
		})
	}
}

func mixedBodyTestProfile() *templateprofile.Profile {
	return &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
		FontEastAsia: "宋体", FontASCII: "Times New Roman", FontHAnsi: "Times New Roman", FontSizeHalfPt: "24", Line: "360", LineRule: "auto", BoldSet: true, ItalicSet: true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement: 正文中文宋体"},
			"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement: 正文西文字体Times New Roman"},
			"FontHAnsi":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement: 正文西文字体Times New Roman"},
			"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "explicit_requirement: 正文小四号"},
			"Line":           {Value: "360", State: "resolved", Source: "explicit_requirement: 正文1.5倍行距"},
			"LineRule":       {Value: "auto", State: "resolved", Source: "explicit_requirement: 正文1.5倍行距"},
		},
	}}}
}

func mixedBodyTestRoles() []roleclassify.Assignment {
	return []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "body", Confidence: .55, ReviewReason: "mixed_body_emphasis_preserve_original"}}
}

func TestMixedBodyRequiresExplicitCurrentTemplateEvidence(t *testing.T) {
	profile := mixedBodyTestProfile()
	profile.Styles["body"] = templateprofile.StyleRule{FontEastAsia: "宋体", FontSizeHalfPt: "24"}
	plan := BuildRoleFormatPlan(profile, mixedBodyTestRoles())
	if plan[0].Apply || plan[0].PreserveRunSemantics {
		t.Errorf("sample-only template authorized mixed repair: %+v", plan[0])
	}
	roles := mixedBodyTestRoles()
	roles[0].ReviewReason = "missing_or_ambiguous_target_preserve_original"
	if plan := BuildRoleFormatPlan(mixedBodyTestProfile(), roles); plan[0].Apply {
		t.Error("ambiguous identity authorized repair")
	}
}

func TestMixedBodyHandlesUnresolvedStyleAndHyperlinkTabSafely(t *testing.T) {
	profile := mixedBodyTestProfile()
	body := `<w:p w14:paraId="ABC124"><w:pPr><w:pStyle w:val="MissingStyle"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>重点</w:t><w:tab/></w:r><w:hyperlink r:id="rId9"><w:r><w:rPr><w:u w:val="single"/><w:rFonts w:ascii="Calibri"/></w:rPr><w:t>https://example.edu</w:t></w:r></w:hyperlink></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{
		NodeID:       "p:ABC124",
		Role:         "body",
		Confidence:   0.92,
		ReviewReason: "unresolved_body_style_preserve_original",
	}}
	if count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles); err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(unresolved style with hyperlink/tab) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, marker := range []string{`<w:b/>`, `<w:u w:val="single"/>`, `<w:tab/>`, `<w:hyperlink r:id="rId9">`, `w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `w:line="360"`} {
		if !strings.Contains(got, marker) {
			t.Errorf("missing expected marker %s in %s", marker, got)
		}
	}
	// 没有权威规则时，unresolved_body_style_preserve_original 必须继续保守跳过。
	sampleOnly := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {FontEastAsia: "宋体", FontSizeHalfPt: "24"}}}
	if plan := BuildRoleFormatPlan(sampleOnly, roles); plan[0].Apply || plan[0].PreserveRunSemantics {
		t.Errorf("sample-only template should not authorize unresolved body repair: %+v", plan[0])
	}
}

func TestMixedBodyRuleDoesNotDuplicateSupersededPartnerReview(t *testing.T) {
	rule := templateprofile.StyleRule{
		Label:          "body",
		FontEastAsia:   "宋体",
		FontSizeHalfPt: "24",
		FirstLineChars: "200",
		FirstLineTwips: "480",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {State: "resolved", Value: "宋体", Source: "explicit_requirement:正文小四宋体"},
			"FontSizeHalfPt": {State: "resolved", Value: "24", Source: "explicit_requirement:正文小四宋体"},
			"FirstLineChars": {State: "resolved", Value: "200", Source: "direct_paragraph"},
			"FirstLineTwips": {State: "observed", Value: "480", Source: "superseded_by_FirstLineChars"},
		},
	}

	mixed := mixedBodyRule(rule)
	if mixed.FirstLineTwips != "" {
		t.Fatalf("expected superseded FirstLineTwips cleared, got %q", mixed.FirstLineTwips)
	}
	exec, blocked := templateprofile.ExecutableStyle(mixed)
	if exec.FirstLineChars != "" || exec.FirstLineTwips != "" {
		t.Fatalf("expected both FirstLineChars and FirstLineTwips cleared in executable style, got %q / %q", exec.FirstLineChars, exec.FirstLineTwips)
	}
	hasChars, hasTwips := false, false
	for _, b := range blocked {
		if b == "FirstLineChars" {
			hasChars = true
		}
		if b == "FirstLineTwips" {
			hasTwips = true
		}
	}
	if !hasChars || hasTwips {
		t.Fatalf("blocked = %v, want FirstLineChars blocked without duplicate FirstLineTwips", blocked)
	}
}

func TestMixedBodyHighConsensusSampleUnlocksBaseFormatPreservingEmphasis(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
		SampleCount:    5,
		FontEastAsia:   "宋体",
		FontASCII:      "Times New Roman",
		FontHAnsi:      "Times New Roman",
		FontSizeHalfPt: "24",
		Line:           "360",
		LineRule:       "auto",
		BoldSet:        true,
		ItalicSet:      true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "sample_consensus"},
			"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "sample_consensus"},
			"FontHAnsi":      {Value: "Times New Roman", State: "resolved", Source: "sample_consensus"},
			"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "sample_consensus"},
			"Line":           {Value: "360", State: "resolved", Source: "sample_consensus"},
			"LineRule":       {Value: "auto", State: "resolved", Source: "sample_consensus"},
		},
	}}}
	body := `<w:p w14:paraId="ABC125"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>重点结论</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="仿宋"/><w:sz w:val="20"/></w:rPr><w:t>普通正文内容。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC125", Role: "body", Confidence: 0.90, ReviewReason: "mixed_body_emphasis_preserve_original"}}

	count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(high-consensus sample) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{`<w:b/>`, `w:eastAsia="宋体"`, `<w:sz w:val="24"/>`, `w:line="360"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan = %v, %v, want 0 issues", issues, err)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || pending != 0 {
		t.Errorf("CheckRoleFormatPlan = %d, %v, want 0/nil", pending, err)
	}
}

func TestMixedBodyPreservesFootnoteReferenceAndInlineOMath(t *testing.T) {
	profile := mixedBodyTestProfile()
	const fnRun = `<w:r><w:rPr><w:rFonts w:ascii="Calibri"/><w:vertAlign w:val="superscript"/></w:rPr><w:footnoteReference w:id="1"/></w:r>`
	const omath = `<m:oMath><m:r><m:t>α+β=1</m:t></m:r></m:oMath>`
	body := `<w:p w14:paraId="ABC126"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>参数满足</w:t></w:r>` + omath + `<w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>如图所示</w:t></w:r>` + fnRun + `</w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC126", Role: "body", Confidence: 0.90, ReviewReason: "mixed_body_emphasis_preserve_original"}}

	count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(footnote+oMath) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{fnRun, omath, `<w:b/>`, `w:eastAsia="宋体"`, `<w:sz w:val="24"/>`, `w:line="360"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan = %v, %v, want 0 issues", issues, err)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || pending != 0 {
		t.Errorf("CheckRoleFormatPlan = %d, %v, want 0/nil", pending, err)
	}
}

func TestMixedBodyFormattingPureExemplarHighConsensusRepairsSafely(t *testing.T) {
	pureProfile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
		SampleCount:    8,
		FontEastAsia:   "宋体",
		FontASCII:      "Times New Roman",
		FontHAnsi:      "Times New Roman",
		FontSizeHalfPt: "24",
		Line:           "360",
		LineRule:       "auto",
		BoldSet:        true,
		ItalicSet:      true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "style:Normal"},
			"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "style:Normal"},
			"FontHAnsi":      {Value: "Times New Roman", State: "resolved", Source: "style:Normal"},
			"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "style:Normal"},
			"Line":           {Value: "360", State: "resolved", Source: "direct_paragraph"},
			"LineRule":       {Value: "auto", State: "resolved", Source: "direct_paragraph"},
		},
	}}}
	body := `<w:p w14:paraId="ABC127"><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>加粗术语</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="仿宋"/><w:sz w:val="20"/></w:rPr><w:t>普通正文内容。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC127", Role: "body", Confidence: 0.90, ReviewReason: "mixed_body_formatting_preserve_original"}}

	count, err := ApplyRoleFormatPlan(context.Background(), path, pureProfile, roles)
	if err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(pure exemplar mixed formatting) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{`<w:b/>`, `w:eastAsia="宋体"`, `<w:sz w:val="24"/>`, `w:line="360"`, `w:lineRule="auto"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, pureProfile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan = %v, %v, want 0 issues", issues, err)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, pureProfile, roles); err != nil || pending != 0 {
		t.Errorf("CheckRoleFormatPlan = %d, %v, want 0/nil", pending, err)
	}

	// SampleCount < 3 时必须仍保守拦截
	lowRule := pureProfile.Styles["body"]
	lowRule.SampleCount = 2
	lowSample := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": lowRule}}
	if plan := BuildRoleFormatPlan(lowSample, roles); plan[0].Apply || plan[0].PreserveRunSemantics {
		t.Errorf("low-sample pure exemplar should stay blocked: %+v", plan[0])
	}

	// 一旦存在 explicit_requirement，非显式采样属性仍必须被拦截
	mixedAuth := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
		SampleCount:    8,
		FontEastAsia:   "宋体",
		FontSizeHalfPt: "24",
		Line:           "360",
		LineRule:       "auto",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement:正文宋体"},
			"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "style:Normal"},
			"Line":           {Value: "360", State: "resolved", Source: "direct_paragraph"},
			"LineRule":       {Value: "auto", State: "resolved", Source: "direct_paragraph"},
		},
	}}}
	authPlan := BuildRoleFormatPlan(mixedAuth, roles)
	if !authPlan[0].Apply || !containsScopeProperty(authPlan[0].ReviewProperties, "Line") {
		t.Errorf("when explicit_requirement exists, sampled Line must stay blocked: %+v", authPlan[0])
	}

	// 纯范例包含 exemplar_majority + direct_paragraph（无显式/气泡/用户审订规则）时仍允许安全修复 Line 并保留加粗
	majorityPlusDirect := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {
		SampleCount:    10,
		FontEastAsia:   "宋体",
		FontSizeHalfPt: "24",
		FirstLineChars: "200",
		Line:           "360",
		LineRule:       "auto",
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "style:Normal"},
			"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "style:Normal"},
			"FirstLineChars": {Value: "200", State: "resolved", Source: "exemplar_majority:10/10"},
			"Line":           {Value: "360", State: "resolved", Source: "direct_paragraph"},
			"LineRule":       {Value: "auto", State: "resolved", Source: "direct_paragraph"},
		},
	}}}
	majPath := writeCQRWSTDocx(t, body)
	majCount, err := ApplyRoleFormatPlan(context.Background(), majPath, majorityPlusDirect, roles)
	if err != nil || majCount != 1 {
		t.Fatalf("ApplyRoleFormatPlan(exemplar_majority + direct_paragraph) = %d, %v, want 1/nil", majCount, err)
	}
	majGot := readCQRWSTDocumentXML(t, majPath)
	for _, want := range []string{`<w:b/>`, `w:line="360"`, `w:lineRule="auto"`} {
		if !strings.Contains(majGot, want) {
			t.Errorf("majority+direct missing %s in %s", want, majGot)
		}
	}
}

func TestMixedBodyPreservesW14LigaturesInRunProperties(t *testing.T) {
	profile := mixedBodyTestProfile()
	body := `<w:p w14:paraId="ABC128"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/><w14:ligatures w14:val="standardContextual"/></w:rPr><w:t>fi连字与</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="仿宋"/><w:sz w:val="20"/></w:rPr><w:t>普通正文。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC128", Role: "body", Confidence: 0.90, ReviewReason: "mixed_body_formatting_preserve_original"}}

	count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(w14:ligatures) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{`<w14:ligatures w14:val="standardContextual"/>`, `<w:b/>`, `w:eastAsia="宋体"`, `w:line="360"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan = %v, %v, want 0 issues", issues, err)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || pending != 0 {
		t.Errorf("CheckRoleFormatPlan = %d, %v, want 0/nil", pending, err)
	}
}

func TestMixedBodyPreservesW14OpenTypeAttributesWithoutRollback(t *testing.T) {
	profile := mixedBodyTestProfile()
	body := `<w:p w14:paraId="ABC129"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:b/><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/><w14:ligatures w14:val="standardContextual"/></w:rPr><w:t>fi与</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>正文测试。</w:t></w:r></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{NodeID: "p:ABC129", Role: "body", Confidence: 0.90, ReviewReason: "mixed_body_formatting_preserve_original"}}

	count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(w14 OpenType) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, want := range []string{`<w14:ligatures w14:val="standardContextual"/>`, `<w:b/>`, `w:eastAsia="宋体"`, `<w:sz w:val="24"/>`, `w:line="360"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan = %v, %v, want 0 issues", issues, err)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, roles); err != nil || pending != 0 {
		t.Errorf("CheckRoleFormatPlan = %d, %v, want 0/nil", pending, err)
	}
}


func TestMixedBodyRepairsBalancedInlineRefFieldAndOLELinkBookmarkPreservingFieldBytes(t *testing.T) {
	profile := mixedBodyTestProfile()
	const refBegin = `<w:r><w:fldChar w:fldCharType="begin"/></w:r>`
	const refInstr = `<w:r><w:instrText xml:space="preserve"> REF _Ref166852502 \r \h </w:instrText></w:r>`
	const refSep = `<w:r><w:fldChar w:fldCharType="separate"/></w:r>`
	const refDisp = `<w:r><w:rPr><w:rFonts w:ascii="Calibri"/><w:sz w:val="20"/></w:rPr><w:t>[3]</w:t></w:r>`
	const refEnd = `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	body := `<w:p w14:paraId="REF101"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr>` +
		`<w:bookmarkStart w:id="27" w:name="OLE_LINK2"/>` +
		`<w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="20"/></w:rPr><w:t>如图</w:t></w:r>` +
		refBegin + refInstr + refSep + refDisp + refEnd +
		`<w:r><w:rPr><w:i/><w:vertAlign w:val="subscript"/><w:rFonts w:ascii="Calibri"/><w:sz w:val="20"/></w:rPr><w:t>sm</w:t></w:r>` +
		`<w:bookmarkEnd w:id="27"/></w:p>`
	path := writeCQRWSTDocx(t, body)
	roles := []roleclassify.Assignment{{
		NodeID: "p:REF101", Role: "body", Confidence: 0.9, Trusted: true,
		ReviewReason: "mixed_body_emphasis_preserve_original",
	}}
	count, err := ApplyRoleFormatPlan(context.Background(), path, profile, roles)
	if err != nil || count != 1 {
		t.Fatalf("ApplyRoleFormatPlan(balanced REF) = %d, %v, want 1/nil", count, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, exact := range []string{
		refBegin, refInstr, refSep, refEnd,
		`<w:bookmarkStart w:id="27" w:name="OLE_LINK2"/>`,
		`<w:bookmarkEnd w:id="27"/>`,
		`<w:i/>`, `<w:vertAlign w:val="subscript"/>`,
		`w:eastAsia="宋体"`, `<w:sz w:val="24"/>`, `w:line="360"`,
	} {
		if !strings.Contains(got, exact) {
			t.Errorf("missing %s in %s", exact, got)
		}
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, roles); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(balanced REF) = %v, %v, want 0 issues", issues, err)
	}

	// 反例：非引用域（TOC / PAGE / STYLEREF）、未闭合 begin、未配对 OLE_LINK2 均必须严格拒绝并原样保留
	for name, bad := range map[string]string{
		"TOC_field":      `<w:p w14:paraId="BAD1"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1 绪论</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`,
		"PAGE_field":     `<w:p w14:paraId="BAD2"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGE </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`,
		"STYLEREF_field": `<w:p w14:paraId="BAD3"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> STYLEREF 1 </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>绪论</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`,
		"unclosed_begin": `<w:p w14:paraId="BAD4"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> REF _Ref1 </w:instrText></w:r></w:p>`,
		"orphan_ole_bm":  `<w:p w14:paraId="BAD5"><w:pPr><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:bookmarkStart w:id="27" w:name="OLE_LINK2"/><w:r><w:t>正文</w:t></w:r></w:p>`,
	} {
		t.Run(name, func(t *testing.T) {
			p := writeCQRWSTDocx(t, bad)
			before := readCQRWSTDocumentXML(t, p)
			r := []roleclassify.Assignment{{
				NodeID: "p:" + map[string]string{
					"TOC_field": "BAD1", "PAGE_field": "BAD2", "STYLEREF_field": "BAD3", "unclosed_begin": "BAD4", "orphan_ole_bm": "BAD5",
				}[name],
				Role: "body", Confidence: 0.9, Trusted: true,
				ReviewReason: "mixed_body_emphasis_preserve_original",
			}}
			if _, err := ApplyRoleFormatPlan(context.Background(), p, profile, r); err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if after := readCQRWSTDocumentXML(t, p); after != before {
				t.Errorf("%s must preserve original XML untouched:\nbefore=%s\nafter=%s", name, before, after)
			}
		})
	}
}
