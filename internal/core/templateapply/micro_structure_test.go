package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestMicroStructureProtectsCodeBlocksAndFormatsCaptionNotes(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontHAnsi:      "Times New Roman",
				FontSizeHalfPt: "24",
				Line:           "360",
				LineRule:       "auto",
				Alignment:      "both",
				FirstLineChars: "200",
				BoldSet:        true,
				ItalicSet:      true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement:正文宋体"},
					"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement:正文TNR"},
					"FontHAnsi":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement:正文TNR"},
					"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "explicit_requirement:正文小四"},
					"Line":           {Value: "360", State: "resolved", Source: "explicit_requirement:1.5倍行距"},
					"LineRule":       {Value: "auto", State: "resolved", Source: "explicit_requirement:1.5倍行距"},
					"Alignment":      {Value: "both", State: "resolved", Source: "explicit_requirement:两端对齐"},
					"FirstLineChars": {Value: "200", State: "resolved", Source: "explicit_requirement:首行缩进2字符"},
				},
			},
			"table_body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontHAnsi:      "Times New Roman",
				FontSizeHalfPt: "21",
			},
		},
	}

	bodyXML := "" +
		// 0: 表格
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>指标</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		// 1: 紧邻表格的表注（应按五号左对齐无首行缩进单倍行距处理）
		`<w:p w14:paraId="N1"><w:pPr><w:ind w:firstLineChars="200"/><w:jc w:val="both"/></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t>数据来源：国家统计局 2025 年年鉴。</w:t></w:r></w:p>` +
		// 2: 普通正文
		`<w:p w14:paraId="B1"><w:r><w:t>这是普通正文段落，用于检验正文排版正常执行。</w:t></w:r></w:p>` +
		// 3: 代码块首行（Consolas）
		`<w:p w14:paraId="C1"><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Consolas"/><w:sz w:val="20"/></w:rPr><w:t>func main() {</w:t></w:r></w:p>` +
		// 4: 代码块延续行
		`<w:p w14:paraId="C2"><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:sz w:val="20"/></w:rPr><w:t>    fmt.Println("ok");</w:t></w:r></w:p>` +
		// 5: 远离图表的普通“注：”正文，不应被误判为表注
		`<w:p w14:paraId="B2"><w:r><w:t>注：这一段离上面的表格很远，属于普通正文说明。</w:t></w:r></w:p>` +
		// 6: 图题 + 紧邻图注
		`<w:p w14:paraId="FC1"><w:r><w:t>图1.1 系统架构</w:t></w:r></w:p>` +
		`<w:p w14:paraId="N2"><w:r><w:rPr><w:sz w:val="24"/></w:rPr><w:t>注：虚线表示异步消息。</w:t></w:r></w:p>`

	assignments := []roleclassify.Assignment{
		{NodeID: "p:N1", Role: "body", Index: 1, Trusted: true, Confidence: 0.95},
		{NodeID: "p:B1", Role: "body", Index: 2, Trusted: true, Confidence: 0.95},
		{NodeID: "p:C1", Role: "body", Index: 3, Trusted: true, Confidence: 0.95},
		{NodeID: "p:C2", Role: "body", Index: 4, Trusted: true, Confidence: 0.95},
		{NodeID: "p:B2", Role: "body", Index: 5, Trusted: true, Confidence: 0.95},
		{NodeID: "p:FC1", Role: "figure_caption", Index: 6, Trusted: true, Confidence: 0.95},
		{NodeID: "p:N2", Role: "body", Index: 7, Trusted: true, Confidence: 0.95},
	}

	path := writeCQRWSTDocx(t, bodyXML)
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan() error = %v", err)
	}

	got := readCQRWSTDocumentXML(t, path)
	sliceBetween := func(startID, endID string) string {
		s := strings.Index(got, `w14:paraId="`+startID+`"`)
		if s < 0 {
			t.Fatalf("missing %s", startID)
		}
		if endID == "" {
			return got[s:]
		}
		e := strings.Index(got, `w14:paraId="`+endID+`"`)
		if e < 0 {
			t.Fatalf("missing %s", endID)
		}
		return got[s:e]
	}

	// 表注 N1 应为五号(21)、左对齐、无首行缩进、单倍行距(240)
	n1 := sliceBetween("N1", "B1")
	for _, want := range []string{`w:sz w:val="21"`, `w:jc w:val="left"`, `w:firstLineChars="0"`, `w:line="240"`} {
		if !strings.Contains(n1, want) {
			t.Errorf("table note N1 missing %q: %s", want, n1)
		}
	}

	// 代码块 C1/C2 必须保留等宽字体与原字号 20
	c1 := sliceBetween("C1", "C2")
	c2 := sliceBetween("C2", "B2")
	if !strings.Contains(c1, `Consolas`) || !strings.Contains(c1, `w:sz w:val="20"`) {
		t.Errorf("code block C1 was corrupted: %s", c1)
	}
	if !strings.Contains(c2, `w:sz w:val="20"`) || strings.Contains(c2, `w:firstLineChars="200"`) {
		t.Errorf("code continuation C2 was corrupted: %s", c2)
	}

	// 远离图表的 B2 仍按普通正文格式化（小四 24、首行缩进 200）
	b2 := sliceBetween("B2", "FC1")
	if !strings.Contains(b2, `w:sz w:val="24"`) || !strings.Contains(b2, `w:firstLineChars="200"`) {
		t.Errorf("normal body B2 was misclassified as note: %s", b2)
	}

	// 图注 N2 应按五号(21)、左对齐处理
	n2 := sliceBetween("N2", "")
	if !strings.Contains(n2, `w:sz w:val="21"`) || !strings.Contains(n2, `w:jc w:val="left"`) {
		t.Errorf("figure note N2 missing note formatting: %s", n2)
	}

	// 幂等与验证必须全部通过
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
	}
}

func TestResolveCaptionNoteStyle_ExplicitAndRulePackNotesStyle(t *testing.T) {
	t.Run("explicit table_note style overrides table_body", func(t *testing.T) {
		profile := &templateprofile.Profile{
			Styles: map[string]templateprofile.StyleRule{
				"table_body": {
					FontEastAsia:   "宋体",
					FontSizeHalfPt: "21",
				},
				"table_note": {
					FontEastAsia:   "楷体",
					FontASCII:      "Arial",
					FontSizeHalfPt: "18",
					Alignment:      "center",
				},
			},
		}
		got := resolveCaptionNoteStyle(profile)
		if got.eastAsiaFont != "楷体" || got.asciiFont != "Arial" || got.fontSize != "18" || got.alignment != "center" {
			t.Fatalf("unexpected explicit table_note style: %+v", got)
		}
	})

	t.Run("RulePack.NotesStyle text spec parsed when explicit style absent", func(t *testing.T) {
		profile := &templateprofile.Profile{
			Styles: map[string]templateprofile.StyleRule{
				"table_body": {
					FontEastAsia:   "宋体",
					FontSizeHalfPt: "21",
				},
			},
			RulePack: templateprofile.RulePack{
				NotesStyle: "仿宋小五号左对齐",
			},
		}
		got := resolveCaptionNoteStyle(profile)
		if got.eastAsiaFont != "仿宋" || got.fontSize != "18" || got.alignment != "left" {
			t.Fatalf("unexpected NotesStyle parsed result: %+v", got)
		}
	})
}
