package templateprofile

import (
	"slices"
	"testing"
)

func TestFinalizeGuideRulesSyncPropertyEvidence(t *testing.T) {
	guidePara := func(text string) outerParagraphSpan {
		return outerParagraphSpan{raw: `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>`}
	}

	profile := &Profile{
		RulePack: RulePack{KeywordsPrefixBold: true},
		Styles: map[string]StyleRule{
			"body": {
				Label: "body", FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement:宋体"},
					"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement:Times New Roman"},
					"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "explicit_requirement:小四"},
				},
			},
			"abstract_body": {
				Label: "abstract_body",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontEastAsia":      {State: "unresolved", Source: "template_samples"},
					"FontSizeHalfPt":    {State: "unresolved", Source: "template_samples"},
					"ComplexSizeHalfPt": {State: "unresolved", Source: "template_samples"},
				},
			},
			"abstract_en_body": {
				Label: "abstract_en_body",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontASCII":         {State: "unresolved", Source: "template_samples"},
					"FontHAnsi":         {State: "unresolved", Source: "template_samples"},
					"FontSizeHalfPt":    {State: "unresolved", Source: "template_samples"},
					"ComplexSizeHalfPt": {State: "unresolved", Source: "template_samples"},
				},
			},
			"table_caption": {
				Label: "table_caption",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontASCII":   {State: "conflicting_samples", Source: "template_samples"},
					"FontCS":      {State: "conflicting_samples", Source: "template_samples"},
					"FontHAnsi":   {State: "unresolved", Source: "template_samples"},
					"BeforeTwips": {State: "conflicting_samples", Source: "template_samples"},
					"AfterLines":  {State: "conflicting_samples", Source: "template_samples"},
				},
			},
			"table_header": {
				Label: "table_header", Bold: true, BoldSet: true,
				PropertyEvidence: map[string]PropertyEvidence{
					"FontCS":            {State: "unresolved", Source: "template_samples"},
					"ComplexSizeHalfPt": {State: "unresolved", Source: "template_samples"},
					"BeforeLines":       {State: "conflicting_samples", Source: "template_samples"},
				},
			},
			"references_title": {
				Label: "references_title", ReviewRequired: true,
				PropertyEvidence: map[string]PropertyEvidence{
					"FontASCII":         {State: "unresolved", Source: "template_samples"},
					"FontHAnsi":         {State: "unresolved", Source: "template_samples"},
					"ComplexSizeHalfPt": {State: "unresolved", Source: "template_samples"},
					"BeforeLines":       {State: "conflicting_samples", Source: "template_samples"},
				},
			},
			"references": {
				Label: "references",
				PropertyEvidence: map[string]PropertyEvidence{
					// Alignment 真冲突必须继续保留拦截，FontCS 则应被 guide_references_rule 同步刷新
					"Alignment": {State: "conflicting_samples", Source: "template_samples"},
					"FontCS":    {State: "unresolved", Source: "template_samples"},
				},
			},
			"keywords_cn": {
				Label: "keywords_cn",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontEastAsia":      {State: "unresolved", Source: "template_samples"},
					"FontSizeHalfPt":    {State: "unresolved", Source: "template_samples"},
					"ComplexSizeHalfPt": {State: "unresolved", Source: "template_samples"},
				},
			},
			"heading_2": {
				Label: "heading_2",
				PropertyEvidence: map[string]PropertyEvidence{
					"BeforeLines":    {State: "conflicting_samples", Source: "template_samples"},
					"FontSizeHalfPt": {State: "conflicting_samples", Source: "template_samples"},
				},
			},
		},
	}

	rawParas := []outerParagraphSpan{
		guidePara("正文采用宋体小四号，首行缩进两字符。"),
		guidePara("摘要内容：宋体小四号。英文摘要内容：Times New Roman小四号。"),
		guidePara("“关键词：”用黑体小三号加粗。"),
		guidePara("参考文献标题黑体小三号居中段后2行。参考文献顶格五号。"),
		guidePara("表格表头及内容均使用宋体五号，表头在表格上方五号。"),
		guidePara("二级标题：顶格，不设置段前段后空行。"),
	}

	finalizeClusterRoleRefinements(profile, styleDefinitionSet{}, nil, rawParas)

	// 1. 覆写后全部字段已确定的角色，不应再有幽灵阻塞
	for _, role := range []string{"abstract_body", "abstract_en_body", "table_caption", "table_header", "references_title", "keywords_cn"} {
		rule := profile.Styles[role]
		_, blocked := ExecutableStyle(rule)
		if len(blocked) != 0 || rule.ReviewRequired {
			t.Fatalf("role %s should have no blocked properties and ReviewRequired=false, got blocked=%v review=%v ev=%v",
				role, blocked, rule.ReviewRequired, rule.PropertyEvidence)
		}
	}
	if ev := profile.Styles["abstract_body"].PropertyEvidence["ComplexSizeHalfPt"]; ev.State != "resolved" || ev.Value != "24" {
		t.Fatalf("abstract_body ComplexSizeHalfPt evidence = %#v, want resolved 24", ev)
	}
	if ev := profile.Styles["abstract_en_body"].PropertyEvidence["ComplexSizeHalfPt"]; ev.State != "resolved" || ev.Value != "24" {
		t.Fatalf("abstract_en_body ComplexSizeHalfPt evidence = %#v, want resolved 24", ev)
	}
	if ev := profile.Styles["table_caption"].PropertyEvidence["FontASCII"]; ev.State != "resolved" || ev.Value != "Times New Roman" {
		t.Fatalf("table_caption FontASCII evidence = %#v, want resolved Times New Roman", ev)
	}

	// 2. references 的 FontCS 已确定但未触及的 Alignment 真冲突必须继续拦截
	refRule := profile.Styles["references"]
	_, refBlocked := ExecutableStyle(refRule)
	if !slices.Equal(refBlocked, []string{"Alignment"}) || !refRule.ReviewRequired {
		t.Fatalf("references blocked=%v review=%v, want only [Alignment] and ReviewRequired=true", refBlocked, refRule.ReviewRequired)
	}

	// 3. heading_2 的 BeforeLines 旧冲突已被 BeforeTwips=0 替代清除，但 FontSizeHalfPt 真冲突必须继续拦截
	h2Rule := profile.Styles["heading_2"]
	_, h2Blocked := ExecutableStyle(h2Rule)
	if !slices.Equal(h2Blocked, []string{"FontSizeHalfPt"}) || !h2Rule.ReviewRequired {
		t.Fatalf("heading_2 blocked=%v review=%v, want only [FontSizeHalfPt] and ReviewRequired=true", h2Blocked, h2Rule.ReviewRequired)
	}
}

func TestReconcileClusterReviewFlagsEliminatesStaleFlagAndPreservesLegacy(t *testing.T) {
	styles := map[string]StyleRule{
		"stale_true": {
			Label:          "stale_true",
			ReviewRequired: true,
			FontASCII:      "Times New Roman",
			PropertyEvidence: map[string]PropertyEvidence{
				"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement"},
				"FontASCIITheme": {State: "unresolved", Source: "unresolved_font_theme"},
			},
		},
		"missing_flag_on_conflict": {
			Label:          "missing_flag_on_conflict",
			ReviewRequired: false,
			PropertyEvidence: map[string]PropertyEvidence{
				"Alignment": {State: "conflicting_samples", Source: "template_samples"},
			},
		},
		"legacy_no_evidence": {
			Label:          "legacy_no_evidence",
			ReviewRequired: true,
		},
	}

	reconcileClusterReviewFlags(styles)

	if styles["stale_true"].ReviewRequired {
		t.Fatalf("stale_true ReviewRequired = true, want false after clearing superseded theme")
	}
	if !styles["missing_flag_on_conflict"].ReviewRequired {
		t.Fatalf("missing_flag_on_conflict ReviewRequired = false, want true")
	}
	if !styles["legacy_no_evidence"].ReviewRequired {
		t.Fatalf("legacy_no_evidence ReviewRequired = false, want legacy protection preserved")
	}
}

func TestFinalizeClusterRoleRefinementsMapsManualDistributedTOCAlignmentToBoth(t *testing.T) {
	profile := &Profile{
		Styles: map[string]StyleRule{
			"toc_entry_2": {
				Label:          "toc_entry_2",
				ReviewRequired: true,
				PropertyEvidence: map[string]PropertyEvidence{
					"Alignment": {Value: "distribute", State: "unresolved", Source: "manual_toc_representation: literal leader uses distributed alignment"},
				},
			},
			"toc_entry_3": {
				Label:          "toc_entry_3",
				ReviewRequired: true,
				PropertyEvidence: map[string]PropertyEvidence{
					"Alignment": {Value: "distribute", State: "unresolved", Source: "manual_toc_representation: literal leader uses distributed alignment"},
				},
			},
			"toc_1": {
				Label:          "toc_1",
				ReviewRequired: true,
				PropertyEvidence: map[string]PropertyEvidence{
					"Alignment": {Value: "right", State: "conflicting_samples", Source: "template_samples"},
				},
			},
		},
	}

	finalizeClusterRoleRefinements(profile, styleDefinitionSet{}, nil, nil)

	for _, role := range []string{"toc_entry_2", "toc_entry_3"} {
		rule := profile.Styles[role]
		if rule.Alignment != "both" || rule.ReviewRequired {
			t.Fatalf("%s got Alignment=%q ReviewRequired=%v, want both/false", role, rule.Alignment, rule.ReviewRequired)
		}
		ev := rule.PropertyEvidence["Alignment"]
		if ev.State != "resolved" || ev.Source != "native_toc_tab_alignment" {
			t.Fatalf("%s Alignment evidence = %#v, want resolved/native_toc_tab_alignment", role, ev)
		}
		_, blocked := ExecutableStyle(rule)
		if len(blocked) != 0 {
			t.Fatalf("%s blocked = %v, want empty", role, blocked)
		}
	}

	// 非 manual_toc_representation distribute 的真冲突不得被误覆盖
	toc1 := profile.Styles["toc_1"]
	if toc1.Alignment != "" || !toc1.ReviewRequired {
		t.Fatalf("toc_1 conflicting Alignment was unexpectedly overwritten: %+v", toc1)
	}
}

func TestMajorityConsensusDoesNotOverwriteSupersededPartnerIndent(t *testing.T) {
	profile := &Profile{
		Styles: map[string]StyleRule{
			"references": {
				Label:          "references",
				FirstLineTwips: "480",
				PropertyEvidence: map[string]PropertyEvidence{
					"FirstLineTwips": {Value: "480", State: "resolved", Source: "style:a"},
				},
			},
		},
	}

	applyCalloutBindingsToStyles(profile, []CalloutRoleBinding{
		{
			Role:        "references",
			CalloutText: "顶格，宋体5号。",
			Parsed: CalloutParsedRule{
				FontEastAsia:   "宋体",
				FontSizeHalfPt: "21",
				FirstLineChars: "0",
			},
		},
	})

	rule := profile.Styles["references"]
	if rule.FirstLineChars != "0" || rule.FirstLineTwips != "" {
		t.Fatalf("after callout FirstLineChars=0: got FirstLineChars=%q FirstLineTwips=%q, want 0 and empty", rule.FirstLineChars, rule.FirstLineTwips)
	}

	// 即使样本中全部带 FirstLineTwips="480"，多数投票也不得回写已标记 superseded_by_FirstLineChars 的伴随字段
	sample := StyleRule{
		FirstLineTwips: "480",
		PropertyEvidence: map[string]PropertyEvidence{
			"FirstLineTwips": {Value: "480", State: "resolved", Source: "direct_paragraph"},
		},
	}
	mergeMajorityConsensusIntoRole(&rule, []StyleRule{sample})
	if rule.FirstLineChars != "0" || rule.FirstLineTwips != "" {
		t.Fatalf("after majority consensus: got FirstLineChars=%q FirstLineTwips=%q, want 0 and empty", rule.FirstLineChars, rule.FirstLineTwips)
	}
	if ev := rule.PropertyEvidence["FirstLineTwips"]; ev.Source != "superseded_by_FirstLineChars" {
		t.Fatalf("FirstLineTwips evidence = %#v, want superseded_by_FirstLineChars", ev)
	}
}

func TestExtractSectionPageNumberingFromExemplar(t *testing.T) {
	rawParas := []outerParagraphSpan{
		{raw: `<w:p><w:pPr><w:sectPr><w:pgNumType w:fmt="upperRoman" w:start="1"/></w:sectPr></w:pPr><w:r><w:t>摘 要</w:t></w:r></w:p>`},
		{raw: `<w:p><w:pPr><w:sectPr><w:pgNumType w:start="1"/></w:sectPr></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>`},
	}
	p1 := &Profile{}
	extractSectionPageNumberingFromExemplar(rawParas, 0, len(rawParas), "", p1)
	if p1.RulePack.FrontPageFormat != "upperRoman" || p1.RulePack.BodyPageFormat != "decimal" || p1.RulePack.BodyPageStart != 1 {
		t.Fatalf("expected upperRoman + decimal start=1, got %+v", p1.RulePack)
	}

	// 反向用例：无罗马页码声明的模板不猜测 FrontPageFormat
	plainParas := []outerParagraphSpan{
		{raw: `<w:p><w:pPr><w:sectPr><w:pgNumType w:start="1"/></w:sectPr></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>`},
	}
	p2 := &Profile{}
	extractSectionPageNumberingFromExemplar(plainParas, 0, len(plainParas), "", p2)
	if p2.RulePack.FrontPageFormat != "" || p2.RulePack.BodyPageFormat != "" || p2.RulePack.BodyPageStart != 0 {
		t.Fatalf("template without roman front matter must remain empty, got %+v", p2.RulePack)
	}
}

func TestIsCoverInfoExemplarTableSkipsAdminForms(t *testing.T) {
	for _, txt := range []string{
		"河北师范大学本科生毕业论文（设计）开题报告书 课题论证 进度计划",
		"列出参阅的外文文献资料的篇目，注明原文出处",
		"答辩委员会评语 导师职称 研究方向",
		"学生学号与学生姓名汇总栏",
	} {
		if !isCoverInfoExemplarTable(txt) {
			t.Fatalf("expected admin/cover form table text %q to be excluded from table_body sampling", txt)
		}
	}
	if isCoverInfoExemplarTable("实验组 样本量 均值 标准差 P值") {
		t.Fatalf("ordinary data table should not be treated as cover/admin form")
	}
}
