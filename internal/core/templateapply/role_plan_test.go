package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestFrozenRolePlanIsIdempotentAndUsesBodyRule(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", FirstLineChars: "200"},
	}}
	assignments := []roleclassify.Assignment{{
		NodeID: "p:ABC123", Role: "body", Confidence: 0.55, Trusted: true,
	}}
	documentXML := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body><w:p w14:paraId="ABC123"><w:r><w:t>正文</w:t></w:r></w:p></w:body></w:document>`
	plan := BuildRoleFormatPlan(profile, assignments)
	if len(plan) != 1 || !plan[0].Trusted || !plan[0].Apply {
		t.Fatalf("trusted deterministic assignment must remain applicable: %#v", plan)
	}
	updated, changed := applyRoleFormatPlanToDocumentXML(documentXML, profile, assignments)
	if changed != 1 {
		t.Fatalf("first pass changed=%d, want 1", changed)
	}
	for _, want := range []string{`w:eastAsia="宋体"`, `w:ascii="Times New Roman"`, `w:sz w:val="24"`, `w:firstLineChars="200"`} {
		if !strings.Contains(updated, want) {
			t.Fatalf("updated paragraph missing %s: %s", want, updated)
		}
	}
	_, changed = applyRoleFormatPlanToDocumentXML(updated, profile, assignments)
	if changed != 0 {
		t.Fatalf("second pass changed=%d, want idempotent 0", changed)
	}
}

func TestRolePlanEnglishAbstractStartsNewPage(t *testing.T) {
	profile := &templateprofile.Profile{
		Sections: map[string]templateprofile.SectionRule{"abstract_en": {PageBreakBefore: true, DetectedFrom: "template:abstract_en"}},
		Header:   templateprofile.HeaderFooterRule{Text: "重庆工程学院本科生毕业设计（论文）"},
		Styles: map[string]templateprofile.StyleRule{
			"abstract_en":      {FontEastAsia: "Times New Roman", FontSizeHalfPt: "32", Bold: true, BoldSet: true, Alignment: "center"},
			"abstract_en_body": {FontEastAsia: "Times New Roman", FontSizeHalfPt: "24", Alignment: "both"},
			"body":             {FontEastAsia: "宋体", FontSizeHalfPt: "24"},
		}}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:ABS001", Role: "abstract_cn", Confidence: 1, Trusted: true, Index: 0},
		{NodeID: "p:ABS002", Role: "abstract_en", Confidence: 1, Trusted: true, Index: 1},
	}
	documentXML := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body>` +
		`<w:p w14:paraId="ABS001"><w:r><w:t>摘要：随着…</w:t></w:r></w:p>` +
		`<w:p w14:paraId="ABS002"><w:r><w:t>Abstract: Objective…</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	updated, changed := applyRoleFormatPlanToDocumentXML(documentXML, profile, assignments)
	if changed != 1 {
		t.Fatalf("first pass changed=%d, want 1 (only English abstract)", changed)
	}
	if !strings.Contains(updated, `<w:pageBreakBefore/>`) {
		t.Fatalf("English abstract must start a new page: %s", updated)
	}
	if got := strings.Count(updated, `<w:pageBreakBefore/>`); got != 1 {
		t.Fatalf("exactly one page break expected, got %d: %s", got, updated)
	}
	if strings.Contains(strings.Split(updated, `<w:p w14:paraId="ABS002">`)[0], `<w:pageBreakBefore/>`) {
		t.Fatalf("Chinese abstract must NOT start a new page: %s", updated)
	}
	if _, secondChanged := applyRoleFormatPlanToDocumentXML(updated, profile, assignments); secondChanged != 0 {
		t.Fatalf("second pass changed=%d, want idempotent 0:\n%s", secondChanged, updated)
	}
}

// CQIE 学位论文要求中英文摘要分页。独立英文 Abstract 标签段（无内联正文）
// 同样必须另起新页，保证与中文摘要分离。
func TestRolePlanStandaloneAbstractLabelStartsNewPage(t *testing.T) {
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{"abstract_en": {PageBreakBefore: true, DetectedFrom: "template:abstract_en"}}, Styles: map[string]templateprofile.StyleRule{
		"abstract_en": {FontEastAsia: "Times New Roman", FontSizeHalfPt: "32", Bold: true, BoldSet: true, Alignment: "center"},
		"body":        {FontEastAsia: "宋体", FontSizeHalfPt: "24"},
	}}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:ABS001", Role: "abstract_cn", Confidence: 1, Trusted: true, Index: 0},
		{NodeID: "p:ABS002", Role: "abstract_en", Confidence: 1, Trusted: true, Index: 1},
	}
	documentXML := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body>` +
		`<w:p w14:paraId="ABS001"><w:r><w:t>摘要：随着…</w:t></w:r></w:p>` +
		`<w:p w14:paraId="ABS002"><w:r><w:t>Abstract</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	updated, changed := applyRoleFormatPlanToDocumentXML(documentXML, profile, assignments)
	if changed != 1 {
		t.Fatalf("first pass changed=%d, want 1", changed)
	}
	if !strings.Contains(updated, `<w:pageBreakBefore/>`) {
		t.Fatalf("standalone English Abstract label must start a new page: %s", updated)
	}
}

func TestRolePlanMapsAbstractBodiesToBodyRules(t *testing.T) {
	if got := roleToProfileKey("abstract_body"); got != "abstract_body" {
		t.Fatalf("abstract body mapped to %q", got)
	}
	if got := roleToProfileKey("abstract_en_body"); got != "abstract_en_body" {
		t.Fatalf("English abstract body mapped to %q", got)
	}
	if got := roleToProfileKey("table_caption"); got != "table_caption" {
		t.Fatalf("table caption mapped to %q", got)
	}
	if got := roleToProfileKey("cover_date"); got != "cover_date" {
		t.Fatalf("cover date mapped to %q", got)
	}
	if got := roleToProfileKey("appendix_title"); got != preferStyleKey("appendix_title", "heading_1") {
		t.Fatalf("appendix title mapped to %q", got)
	}
	if got := roleToProfileKey("appendix"); got != preferStyleKey("appendix", "body") {
		t.Fatalf("appendix body mapped to %q", got)
	}
}

func TestFrozenRolePlanAppliesTemplateFlowOnceAndIsIdempotent(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"heading_1":        {FontSizeHalfPt: "32", KeepNext: true, KeepNextSet: true},
			"references_title": {FontSizeHalfPt: "28"},
		},
		Sections: map[string]templateprofile.SectionRule{
			"body_start":       {PageBreakBefore: true, BlankParagraphsBefore: 1, DetectedFrom: "template:body_start"},
			"references_title": {PageBreakBefore: true, DetectedFrom: "template:references_title"},
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:AAA111", Role: "heading_1", Confidence: 1, Evidence: []string{"format_similarity:heading_1:0.95"}, Trusted: true, Index: 0},
		{NodeID: "p:BBB222", Role: "heading_1", Confidence: 1, Trusted: true, Index: 1},
		{NodeID: "p:CCC333", Role: "references_title", Confidence: 1, Trusted: true, Index: 2},
	}
	plan := BuildRoleFormatPlan(profile, assignments)
	if plan[0].Flow == nil || !plan[0].Flow.PageBreakBefore || plan[0].Flow.BlankParagraphsBefore != 1 {
		t.Fatalf("first body heading flow missing: %#v", plan[0].Flow)
	}
	if len(plan[0].Evidence) != 1 || plan[0].Evidence[0] != "format_similarity:heading_1:0.95" {
		t.Fatalf("classification evidence missing from plan: %#v", plan[0])
	}
	if plan[1].Flow != nil {
		t.Fatalf("later chapter must not reuse body_start flow: %#v", plan[1].Flow)
	}
	if plan[2].Flow == nil || !plan[2].Flow.PageBreakBefore {
		t.Fatalf("references flow missing: %#v", plan[2].Flow)
	}
	documentXML := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body>` +
		`<w:p w14:paraId="AAA111"><w:r><w:t>1 Intro</w:t></w:r></w:p>` +
		`<w:p w14:paraId="BBB222"><w:r><w:t>2 Method</w:t></w:r></w:p>` +
		`<w:p w14:paraId="CCC333"><w:r><w:t>References</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	updated, changed := applyRoleFormatPlanToDocumentXML(documentXML, profile, assignments)
	if changed != 3 {
		t.Fatalf("first pass changed=%d, want 3", changed)
	}
	// Only the two breaks explicitly requested by template flow are inserted.
	if got := strings.Count(updated, `<w:pageBreakBefore/>`); got != 2 {
		t.Fatalf("pageBreakBefore count=%d, want 2: %s", got, updated)
	}
	if got := strings.Count(updated, `<w:keepNext/>`); got != 2 {
		t.Fatalf("keepNext count=%d, want 2: %s", got, updated)
	}
	_, changed = applyRoleFormatPlanToDocumentXML(updated, profile, assignments)
	if changed != 0 {
		t.Fatalf("second pass changed=%d, want 0", changed)
	}
}

func TestRolePlanBreaksPagesBetweenChapterHeadings(t *testing.T) {
	profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{
		"body_start": {PageBreakBefore: false, DetectedFrom: "template:first_chapter"},
		"heading_1":  {PageBreakBefore: true, DetectedFrom: "template:later_chapters"},
	}, Styles: map[string]templateprofile.StyleRule{
		"heading_1": {FontSizeHalfPt: "32"},
	}}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:CH0001", Role: "heading_1", Confidence: 1, Trusted: true, Index: 0},
		{NodeID: "p:CH0002", Role: "heading_1", Confidence: 1, Trusted: true, Index: 1},
		{NodeID: "p:CH0003", Role: "heading_1", Confidence: 1, Trusted: true, Index: 2},
	}
	documentXML := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body>` +
		`<w:p w14:paraId="CH0001"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p w14:paraId="CH0002"><w:r><w:t>2 研究对象与方法</w:t></w:r></w:p>` +
		`<w:p w14:paraId="CH0003"><w:r><w:t>3 研究结果</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	updated, _ := applyRoleFormatPlanToDocumentXML(documentXML, profile, assignments)
	if got := strings.Count(updated, `<w:pageBreakBefore/>`); got != 2 {
		t.Fatalf("pageBreakBefore count=%d, want 2 (chapters 2 and 3): %s", got, updated)
	}
	first := updated[strings.Index(updated, `paraId="CH0001"`):strings.Index(updated, `paraId="CH0002"`)]
	if strings.Contains(first, "<w:pageBreakBefore") {
		t.Fatalf("first chapter must keep starting on the TOC section break: %s", first)
	}
	for _, id := range []string{"CH0002", "CH0003"} {
		seg := updated[strings.Index(updated, `paraId="`+id+`"`):]
		if end := strings.Index(seg, "</w:p>"); end >= 0 {
			seg = seg[:end]
		}
		if !strings.Contains(seg, "<w:pageBreakBefore") {
			t.Fatalf("chapter %s must start on a new page: %s", id, seg)
		}
	}
	if _, changed := applyRoleFormatPlanToDocumentXML(updated, profile, assignments); changed != 0 {
		t.Fatalf("second pass changed=%d, want idempotent 0", changed)
	}
}

func TestRolePlanSynthesizesRelationshipSafeSectionBreak(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{"references_title": {FontSizeHalfPt: "28"}},
		Sections: map[string]templateprofile.SectionRule{
			"references_title": {PageBreakBefore: true, SectionBreak: true, SectionBreakType: "nextPage"},
		},
	}
	assignments := []roleclassify.Assignment{{NodeID: "p:AAA111", Role: "references_title", Confidence: 1, Trusted: true}}
	plan := BuildRoleFormatPlan(profile, assignments)
	if plan[0].Flow == nil || plan[0].Flow.ReviewRequired || plan[0].Flow.SectionBreakType != "nextPage" {
		t.Fatalf("section flow must carry its type without deferral: %#v", plan)
	}
	documentXML := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body><w:p w14:paraId="BBB222"><w:r><w:t>正文内容</w:t></w:r></w:p><w:p w14:paraId="AAA111"><w:r><w:t>References</w:t></w:r></w:p></w:body></w:document>`
	updated, _ := applyRoleFormatPlanToDocumentXML(documentXML, profile, assignments)
	if !strings.Contains(updated, `<w:sectPr><w:type w:val="nextPage"/>`) {
		t.Fatalf("section break not synthesized: %s", updated)
	}
	if strings.Contains(updated, "headerReference") || strings.Contains(updated, "footerReference") {
		t.Fatalf("synthesized section must not reference header/footer parts: %s", updated)
	}
	if _, changed := applyRoleFormatPlanToDocumentXML(updated, profile, assignments); changed != 0 {
		t.Fatalf("second pass changed=%d, want idempotent 0", changed)
	}
}

func TestValidateRoleFormatPlanReportsAndClearsNodeProperties(t *testing.T) {
	path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:r><w:t>Body</w:t></w:r></w:p>`)
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"body": {FontEastAsia: "Song", FontASCII: "Times", FontSizeHalfPt: "24", FirstLineChars: "200"},
	}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "body", Confidence: 1, Trusted: true, Index: 0}}
	issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
	if err != nil || len(issues) == 0 {
		t.Fatalf("unformatted document issues=%#v err=%v", issues, err)
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatal(err)
	}
	issues, err = ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
	if err != nil || len(issues) != 0 {
		t.Fatalf("formatted document issues=%#v err=%v", issues, err)
	}
}

func TestRolePlanAddsOutlineOnlyForTrustedHeading(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"heading_1": {
			Alignment: "center", Bold: true, BoldSet: true, FontASCII: "黑体", FontCS: "Times New Roman",
			FontEastAsia: "黑体", FontHAnsi: "黑体", FontSizeHalfPt: "32", ComplexSizeHalfPt: "32", Line: "400", LineRule: "exact", BeforeTwips: "400", AfterTwips: "400", FirstLineChars: "0",
		},
	}}
	assignments := []roleclassify.Assignment{{NodeID: "p:AAA111", Role: "heading_1", Confidence: 1, Trusted: true, Index: 0}}
	input := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body><w:p w14:paraId="AAA111"><w:r><w:t>1 绪论</w:t></w:r></w:p></w:body></w:document>`
	updated, changed := applyRoleFormatPlanToDocumentXML(input, profile, assignments)
	if changed != 1 || strings.Contains(updated, `<w:pStyle w:val="Heading1"/>`) || !strings.Contains(updated, `<w:outlineLvl w:val="0"/>`) || !strings.Contains(updated, `w:before="400"`) || !strings.Contains(updated, `w:after="400"`) || !strings.Contains(updated, `w:firstLineChars="0"`) || strings.Contains(updated, `<w:numPr>`) {
		t.Fatalf("trusted heading did not preserve style and receive outline level: %s", updated)
	}
	if repeated, secondChanged := applyRoleFormatPlanToDocumentXML(updated, profile, assignments); secondChanged != 0 {
		t.Fatalf("second pass changed=%d, want 0:\nfirst:  %s\nsecond: %s", secondChanged, updated, repeated)
	}
}

func TestRolePlanHonorsExplicitTemplateOverSchoolDefaults(t *testing.T) {
	profile := &templateprofile.Profile{
		Header: templateprofile.HeaderFooterRule{Text: "重庆工程学院本科生毕业设计（论文）"},
		Styles: map[string]templateprofile.StyleRule{
			"title":     {FontEastAsia: "宋体", FontSizeHalfPt: "72", Bold: true, BoldSet: true},
			"body":      {FontEastAsia: "宋体", FontSizeHalfPt: "36", Bold: true, BoldSet: true, Line: "360", LineRule: "auto"},
			"heading_1": {FontEastAsia: "宋体", FontSizeHalfPt: "32", Bold: false, BoldSet: true, Alignment: "left", BeforeTwips: "0", AfterTwips: "0"},
		}}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:TITLE", Role: "title", Confidence: 1, Trusted: true, Index: 0},
		{NodeID: "p:BODY", Role: "body", Confidence: 1, Trusted: true, Index: 1},
		{NodeID: "p:H1", Role: "heading_1", Confidence: 1, Trusted: true, Index: 2},
	}
	input := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body>` +
		`<w:p w14:paraId="TITLE"><w:r><w:t>论文题名</w:t></w:r></w:p>` +
		`<w:p w14:paraId="BODY"><w:r><w:t>正文内容</w:t></w:r></w:p>` +
		`<w:p w14:paraId="H1"><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	updated, changed := applyRoleFormatPlanToDocumentXML(input, profile, assignments)
	if changed != 3 {
		t.Fatalf("changed=%d, want 3", changed)
	}
	title := paragraphContaining(updated, "论文题名")
	body := paragraphContaining(updated, "正文内容")
	h1 := paragraphContaining(updated, "1 绪论")
	if !strings.Contains(title, `w:val="72"`) || strings.Contains(title, `w:val="30"`) {
		t.Fatalf("title explicit template rule not preserved: %s", title)
	}
	if !strings.Contains(body, `<w:b/>`) || !strings.Contains(body, `w:val="36"`) || !strings.Contains(body, `w:line="360" w:lineRule="auto"`) {
		t.Fatalf("body explicit template rule not preserved: %s", body)
	}
	if !strings.Contains(h1, `w:eastAsia="宋体"`) || strings.Contains(h1, `w:before="400"`) || strings.Contains(h1, `w:after="400"`) {
		t.Fatalf("heading explicit template rule not preserved: %s", h1)
	}
}

func TestRemoveHeading1AutoNumbering(t *testing.T) {
	styles := `<w:styles><w:style w:type="paragraph" w:styleId="Heading1"><w:pPr><w:numPr><w:numId w:val="1"/></w:numPr></w:pPr></w:style><w:style w:type="paragraph" w:styleId="Heading2"><w:pPr><w:numPr><w:numId w:val="1"/></w:numPr></w:pPr></w:style></w:styles>`
	updated := removeHeading1AutoNumbering(styles)
	if strings.Contains(updated, `w:styleId="Heading1"><w:pPr><w:numPr`) || !strings.Contains(updated, `w:styleId="Heading2"><w:pPr><w:numPr`) {
		t.Fatalf("Heading1 numbering removal touched the wrong style: %s", updated)
	}
}

func TestApplyHeading1StyleNormalizesPairedStyleElement(t *testing.T) {
	input := `<w:p><w:pPr><w:pStyle w:val="OldStyle"></w:pStyle></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p>`
	updated := applyHeading1Style(input)
	if got := strings.Count(updated, `<w:pStyle`); got != 1 || !strings.Contains(updated, `<w:pStyle w:val="Heading1"/>`) {
		t.Fatalf("Heading 1 style was not normalized: %s", updated)
	}
	if again := applyHeading1Style(updated); again != updated {
		t.Fatalf("Heading 1 style is not idempotent:\nfirst:  %s\nsecond: %s", updated, again)
	}
}

func TestSectionReviewDoesNotHideRequiredPagination(t *testing.T) {
	for _, role := range []string{"references_title", "acknowledgements_title", "appendix_title"} {
		t.Run(role, func(t *testing.T) {
			path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123"><w:r><w:t>Section title</w:t></w:r></w:p>`)
			profile := &templateprofile.Profile{Sections: map[string]templateprofile.SectionRule{role: {PageBreakBefore: true, SectionBreak: true, SectionBreakType: "nextPage"}}}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: role, Trusted: true, Confidence: 1, Index: 0}}
			issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
			if err != nil || len(issues) != 1 || issues[0].Property != "pageBreakBefore" {
				t.Fatalf("missing pagination must be reported: issues=%v err=%v", issues, err)
			}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
				t.Fatal(err)
			}
			issues, err = ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
			if err != nil || len(issues) != 0 {
				t.Fatalf("repaired pagination: issues=%v err=%v", issues, err)
			}
			if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
				t.Fatalf("not idempotent: %d %v", n, err)
			}
		})
	}
}

func TestRolePlanAppliesBlankParagraphsBeforeSection(t *testing.T) {
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{"references_title": {FontSizeHalfPt: "28"}},
		Sections: map[string]templateprofile.SectionRule{
			"references_title": {BlankParagraphsBefore: 2},
		},
	}
	assignments := []roleclassify.Assignment{{NodeID: "p:AAA111", Role: "references_title", Confidence: 1, Trusted: true}}
	documentXML := `<w:document xmlns:w="w" xmlns:w14="w14"><w:body><w:p w14:paraId="BBB222"><w:r><w:t>正文内容</w:t></w:r></w:p><w:p w14:paraId="AAA111"><w:r><w:t>References</w:t></w:r></w:p></w:body></w:document>`
	updated, _ := applyRoleFormatPlanToDocumentXML(documentXML, profile, assignments)
	if got := strings.Count(updated, "<w:p><w:r><w:t></w:t></w:r></w:p>"); got != 2 {
		t.Fatalf("blank paragraph count=%d, want 2: %s", got, updated)
	}
	if _, changed := applyRoleFormatPlanToDocumentXML(updated, profile, assignments); changed != 0 {
		t.Fatalf("second pass changed=%d, want idempotent 0", changed)
	}
}

func TestActiveListNumberingPreservesIndentWhileFormattingTypography(t *testing.T) {
	bodyXML := "" +
		`<w:p w14:paraId="LIST1"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="5"/></w:numPr><w:ind w:left="420" w:hanging="420"/></w:pPr><w:r><w:t>第一条列表项内容。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="NOLIST"><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="0"/></w:numPr></w:pPr><w:r><w:t>取消编号后的普通正文段落。</w:t></w:r></w:p>`

	path := writeCQRWSTDocx(t, bodyXML)
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				Label:          "body",
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "24",
				Line:           "360",
				LineRule:       "auto",
				FirstLineChars: "200",
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement:宋体"},
					"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement:TNR"},
					"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "explicit_requirement:小四"},
					"Line":           {Value: "360", State: "resolved", Source: "explicit_requirement:1.5倍"},
					"LineRule":       {Value: "auto", State: "resolved", Source: "explicit_requirement:1.5倍"},
					"FirstLineChars": {Value: "200", State: "resolved", Source: "explicit_requirement:首行缩进2字符"},
				},
			},
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:LIST1", Role: "body", Index: 0, Trusted: true, Confidence: 0.95},
		{NodeID: "p:NOLIST", Role: "body", Index: 1, Trusted: true, Confidence: 0.95},
	}

	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan() error = %v", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	listPara := paragraphContaining(got, "第一条列表项内容。")
	if !strings.Contains(listPara, `w:left="420"`) || !strings.Contains(listPara, `w:hanging="420"`) || strings.Contains(listPara, `w:firstLineChars="200"`) {
		t.Errorf("active list paragraph indent was corrupted: %s", listPara)
	}
	if !strings.Contains(listPara, `w:eastAsia="宋体"`) || !strings.Contains(listPara, `w:val="24"`) || !strings.Contains(listPara, `w:line="360"`) {
		t.Errorf("active list paragraph did not receive body typography: %s", listPara)
	}
	noListPara := paragraphContaining(got, "取消编号后的普通正文段落。")
	if !strings.Contains(noListPara, `w:firstLineChars="200"`) {
		t.Errorf("paragraph with numId=0 should receive firstLineChars=200: %s", noListPara)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
	}
}

func TestRoleFormatPlanProtectsStyleInheritedListNumberingIndent(t *testing.T) {
	stylesXML := `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="paragraph" w:styleId="ListBulletCustom"><w:name w:val="List Bullet Custom"/>` +
		`<w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="7"/></w:numPr><w:ind w:left="420" w:hanging="420"/></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="ListBulletSub"><w:name w:val="List Bullet Sub"/>` +
		`<w:basedOn w:val="ListBulletCustom"/></w:style>` +
		`</w:styles>`
	bodyXML := "" +
		`<w:p w14:paraId="SLIST"><w:pPr><w:pStyle w:val="ListBulletSub"/></w:pPr><w:r><w:t>样式链继承编号的列表项。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="SDIS"><w:pPr><w:pStyle w:val="ListBulletCustom"/><w:numPr><w:numId w:val="0"/></w:numPr></w:pPr><w:r><w:t>显式取消编号的普通段。</w:t></w:r></w:p>` +
		`<w:p w14:paraId="PLAIN"><w:pPr><w:pStyle w:val="Normal"/></w:pPr><w:r><w:t>普通无编号正文段。</w:t></w:r></w:p>`

	path := writeCQRWSTDocxWithEntries(t, bodyXML, map[string]string{
		"word/styles.xml": stylesXML,
	})
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				Label:          "body",
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "24",
				Line:           "360",
				LineRule:       "auto",
				FirstLineChars: "200",
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement:宋体"},
					"FontASCII":      {Value: "Times New Roman", State: "resolved", Source: "explicit_requirement:TNR"},
					"FontSizeHalfPt": {Value: "24", State: "resolved", Source: "explicit_requirement:小四"},
					"Line":           {Value: "360", State: "resolved", Source: "explicit_requirement:1.5倍"},
					"LineRule":       {Value: "auto", State: "resolved", Source: "explicit_requirement:1.5倍"},
					"FirstLineChars": {Value: "200", State: "resolved", Source: "explicit_requirement:首行缩进2字符"},
				},
			},
		},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:SLIST", Role: "body", Index: 0, Trusted: true, Confidence: 0.95},
		{NodeID: "p:SDIS", Role: "body", Index: 1, Trusted: true, Confidence: 0.95},
		{NodeID: "p:PLAIN", Role: "body", Index: 2, Trusted: true, Confidence: 0.95},
	}

	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan() error = %v", err)
	}
	got := readCQRWSTDocumentXML(t, path)

	sListPara := paragraphContaining(got, "样式链继承编号的列表项。")
	if strings.Contains(sListPara, `w:firstLineChars="200"`) {
		t.Errorf("style-inherited list paragraph must NOT receive firstLineChars=200: %s", sListPara)
	}
	if !strings.Contains(sListPara, `w:eastAsia="宋体"`) || !strings.Contains(sListPara, `w:val="24"`) {
		t.Errorf("style-inherited list paragraph should still receive body typography: %s", sListPara)
	}

	sDisPara := paragraphContaining(got, "显式取消编号的普通段。")
	if !strings.Contains(sDisPara, `w:firstLineChars="200"`) {
		t.Errorf("paragraph explicitly disabling numbering (numId=0) should receive firstLineChars=200: %s", sDisPara)
	}

	plainPara := paragraphContaining(got, "普通无编号正文段。")
	if !strings.Contains(plainPara, `w:firstLineChars="200"`) {
		t.Errorf("plain body paragraph should receive firstLineChars=200: %s", plainPara)
	}

	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
	}
}

func TestInlineLabelVariantsApplyAndValidateSymmetry(t *testing.T) {
	ev := func(v, src string) templateprofile.PropertyEvidence {
		return templateprofile.PropertyEvidence{Value: v, State: "resolved", Source: src}
	}
	boldRule := func(ea, ascii, sz string) templateprofile.StyleRule {
		return templateprofile.StyleRule{
			FontEastAsia:   ea,
			FontASCII:      ascii,
			FontSizeHalfPt: sz,
			Bold:           true,
			BoldSet:        true,
			BoldEvidence:   "explicit_requirement",
			PropertyEvidence: map[string]templateprofile.PropertyEvidence{
				"FontEastAsia":   ev(ea, "explicit_requirement"),
				"FontASCII":      ev(ascii, "explicit_requirement"),
				"FontSizeHalfPt": ev(sz, "explicit_requirement"),
				"Bold":           ev("true", "explicit_requirement"),
			},
		}
	}
	bodyRule := func(ea, ascii, sz string) templateprofile.StyleRule {
		return templateprofile.StyleRule{
			FontEastAsia:   ea,
			FontASCII:      ascii,
			FontSizeHalfPt: sz,
			Bold:           false,
			BoldSet:        true,
			BoldEvidence:   "explicit_requirement",
			PropertyEvidence: map[string]templateprofile.PropertyEvidence{
				"FontEastAsia":   ev(ea, "explicit_requirement"),
				"FontASCII":      ev(ascii, "explicit_requirement"),
				"FontSizeHalfPt": ev(sz, "explicit_requirement"),
				"Bold":           ev("false", "explicit_requirement"),
			},
		}
	}
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"abstract_cn":      boldRule("黑体", "Times New Roman", "24"),
			"abstract_body":    bodyRule("宋体", "Times New Roman", "24"),
			"keywords_cn":      boldRule("黑体", "Times New Roman", "24"),
			"keywords_cn_body": bodyRule("宋体", "Times New Roman", "24"),
			"keywords_en":      boldRule("Times New Roman", "Times New Roman", "24"),
			"keywords_en_body": bodyRule("Times New Roman", "Times New Roman", "24"),
			"abstract_en":      boldRule("Times New Roman", "Times New Roman", "32"),
			"abstract_en_body": bodyRule("Times New Roman", "Times New Roman", "24"),
		},
	}

	cases := []struct {
		id    string
		role  string
		text  string
		label string
		body  string
	}{
		{"CN1", "abstract_cn", "中文摘要：本文研究文档排版。", "中文摘要：", "本文研究文档排版。"},
		{"KW1", "keywords_cn", "关键字：深度学习；格式检查", "关键字：", "深度学习；格式检查"},
		{"KE1", "keywords_en", "KEY WORDS: Deep Learning, Format Check", "KEY WORDS:", " Deep Learning, Format Check"},
		{"KE2", "keywords_en", "Keywords：Machine Learning; NLP", "Keywords：", "Machine Learning; NLP"},
		{"EN1", "abstract_en", "ABSTRACT  This thesis studies automated formatting.", "ABSTRACT", "  This thesis studies automated formatting."},
		{"EN2", "abstract_en", "Abstract：With the rapid development of AI...", "Abstract：", "With the rapid development of AI..."},
	}

	var bodyXML strings.Builder
	assignments := make([]roleclassify.Assignment, 0, len(cases))
	for i, tc := range cases {
		bodyXML.WriteString(`<w:p w14:paraId="` + tc.id + `"><w:r><w:t>` + tc.text + `</w:t></w:r></w:p>`)
		assignments = append(assignments, roleclassify.Assignment{
			NodeID: "p:" + tc.id, Role: tc.role, Text: tc.text, Index: i, Trusted: true, Confidence: 0.95,
		})
	}
	// 非内联变体（独立标题、讨论词开头）不得触发误拆分。
	negativeCases := []struct {
		role string
		text string
	}{
		{"abstract_cn", "摘 要"},
		{"abstract_cn", "摘要："},
		{"abstract_cn", "摘要 的格式要求如下"},
		{"keywords_cn", "关键词 数量一般为3至5个"},
		{"keywords_en", "Keywords are separated by semicolons"},
		{"abstract_en", "Abstract classes in Java cannot be instantiated."},
	}
	for _, neg := range negativeCases {
		if label, ok := matchInlineLabelForRole(neg.role, neg.text); ok {
			t.Errorf("matchInlineLabelForRole(%q, %q) = (%q, true), want false", neg.role, neg.text, label)
		}
	}

	path := writeCQRWSTDocxWithEntries(t, bodyXML.String(), nil)
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan() error = %v", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, tc := range cases {
		para := paragraphContaining(got, tc.label)
		if para == "" {
			t.Fatalf("case %s: missing paragraph for label %q", tc.id, tc.label)
		}
		runs := runPattern.FindAllString(para, -1)
		if len(runs) != 2 {
			t.Fatalf("case %s: got %d runs, want 2 (label + body): %s", tc.id, len(runs), para)
		}
		if !strings.Contains(runs[0], tc.label) || !strings.Contains(runs[0], "<w:b/>") {
			t.Errorf("case %s: label run should contain %q and be bold: %s", tc.id, tc.label, runs[0])
		}
		if !strings.Contains(runs[1], strings.TrimSpace(tc.body)) || strings.Contains(runs[1], "<w:b/>") {
			t.Errorf("case %s: body run should contain %q and not be bold: %s", tc.id, strings.TrimSpace(tc.body), runs[1])
		}
	}

	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
	}
}

func TestInlineLabelAbstractTitleFallbackSymmetry(t *testing.T) {
	ev := func(v, src string) templateprofile.PropertyEvidence {
		return templateprofile.PropertyEvidence{Value: v, State: "resolved", Source: src}
	}
	profile := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			// 刻意只提供 abstract_title，不提供 abstract_cn，验证写入端与校验端回退完全对称
			"abstract_title": {
				FontEastAsia:   "黑体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "24",
				Bold:           true,
				BoldSet:        true,
				BoldEvidence:   "explicit_requirement",
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontEastAsia":   ev("黑体", "explicit_requirement"),
					"FontASCII":      ev("Times New Roman", "explicit_requirement"),
					"FontSizeHalfPt": ev("24", "explicit_requirement"),
					"Bold":           ev("true", "explicit_requirement"),
				},
			},
			"abstract_body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "24",
				Bold:           false,
				BoldSet:        true,
				BoldEvidence:   "explicit_requirement",
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontEastAsia":   ev("宋体", "explicit_requirement"),
					"FontASCII":      ev("Times New Roman", "explicit_requirement"),
					"FontSizeHalfPt": ev("24", "explicit_requirement"),
					"Bold":           ev("false", "explicit_requirement"),
				},
			},
		},
	}
	bodyXML := `<w:p w14:paraId="ABSFB"><w:r><w:t>摘要：验证仅有 abstract_title 规则时的回退对称性。</w:t></w:r></w:p>`
	assignments := []roleclassify.Assignment{
		{NodeID: "p:ABSFB", Role: "abstract_cn", Text: "摘要：验证仅有 abstract_title 规则时的回退对称性。", Index: 0, Trusted: true, Confidence: 0.95},
	}
	path := writeCQRWSTDocxWithEntries(t, bodyXML, nil)
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan() error = %v", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	para := paragraphContaining(got, "摘要：")
	runs := runPattern.FindAllString(para, -1)
	if len(runs) != 2 {
		t.Fatalf("expected label/body split into 2 runs, got %d: %s", len(runs), para)
	}
	if !strings.Contains(runs[0], "<w:b/>") || strings.Contains(runs[1], "<w:b/>") {
		t.Fatalf("expected bold label run and non-bold body run, got: %s", para)
	}
	if pending, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || pending != 0 {
		t.Fatalf("CheckRoleFormatPlan() = %d, %v, want 0/nil", pending, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Fatalf("ValidateRoleFormatPlan() = %v, %v, want clean", issues, err)
	}
}

func TestCompareRoleStyleSkipsOrphanLineRuleWithoutLineValue(t *testing.T) {
	item := FormatPlanItem{NodeID: "p:H2TEST", Role: "heading_2"}
	expectedOrphan := templateprofile.StyleRule{Line: "", LineRule: "auto"}
	actual := templateprofile.StyleRule{Line: "400", LineRule: "exact"}
	if issues := compareRoleStyle(item, expectedOrphan, actual); len(issues) != 0 {
		t.Fatalf("orphan LineRule without Line value should produce 0 issues, got %+v", issues)
	}

	expectedPaired := templateprofile.StyleRule{Line: "360", LineRule: "auto"}
	issues := compareRoleStyle(item, expectedPaired, actual)
	if len(issues) != 2 {
		t.Fatalf("paired Line+LineRule mismatch should report 2 issues, got %+v", issues)
	}
}

func TestValidateRoleFormatPlanExemptsFigureKeepNextCarrierBodyFromSampledKeepNextFalse(t *testing.T) {
	bodyXML := `<w:p w14:paraId="B1"><w:pPr><w:keepNext/><w:jc w:val="left"/></w:pPr><w:r><w:t>① 实现界面</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B2"><w:pPr><w:keepNext/><w:jc w:val="center"/></w:pPr><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>` +
		`<w:p w14:paraId="B3"><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>图4.1 登录界面</w:t></w:r></w:p>` +
		`<w:p w14:paraId="B4"><w:pPr><w:keepNext/><w:jc w:val="left"/></w:pPr><w:r><w:t>这是一段普通的长正文段落，不应该携带 keepNext 标记，否则会导致分页异常。</w:t></w:r></w:p>`
	assigns := []roleclassify.Assignment{
		{NodeID: "P:B1", Index: 0, Role: "body", Trusted: true, Confidence: 1},
		{NodeID: "P:B2", Index: 1, Role: "body", Trusted: true, Confidence: 1},
		{NodeID: "P:B4", Index: 3, Role: "body", Trusted: true, Confidence: 1},
	}
	prof := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {KeepNextSet: true, KeepNext: false},
		},
	}
	path := writeCQRWSTDocx(t, bodyXML)
	issues, err := ValidateRoleFormatPlan(context.Background(), path, prof, assigns)
	if err != nil {
		t.Fatalf("ValidateRoleFormatPlan error = %v", err)
	}
	for _, iss := range issues {
		if iss.NodeID == "P:B1" || iss.NodeID == "P:B2" {
			t.Errorf("expected carrier node %s exempted, got issue %+v", iss.NodeID, iss)
		}
	}
	foundB4 := false
	for _, iss := range issues {
		if iss.NodeID == "P:B4" && iss.Property == "keepNext" {
			foundB4 = true
		}
	}
	if !foundB4 {
		t.Errorf("expected ordinary body P:B4 to still report keepNext violation, got %+v", issues)
	}
}

func TestShouldDefaultHeadingKeepNextAppliesWithoutRuleAndOverridesSampledFalse(t *testing.T) {
	assigns := []roleclassify.Assignment{
		{NodeID: "P:R1", Index: 0, Role: "references_title", Text: "参考文献", Trusted: true},
		{NodeID: "P:R2", Index: 1, Role: "references", Text: "[1] 示例文献", Trusted: true},
		{NodeID: "P:A1", Index: 2, Role: "acknowledgements_title", Text: "致谢", Trusted: true},
		{NodeID: "P:A2", Index: 3, Role: "acknowledgements", Text: "感谢导师。", Trusted: true},
	}
	prof := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"acknowledgements_title": {
				FontEastAsia: "黑体", FontSizeHalfPt: "32", Alignment: "center",
				KeepNext: false, KeepNextSet: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"KeepNext": {Value: "false", State: "resolved", Source: "exemplar_majority:1/1"},
				},
			},
		},
	}
	refItem := FormatPlanItem{NodeID: "P:R1", Role: "references_title", Trusted: true, Apply: false}
	if shouldDefaultHeadingKeepNext(prof, assigns, 0, refItem) {
		t.Errorf("expected role plan keepNext to preserve item.Apply=false boundary (backmatter keepNext handled in layout binding)")
	}
	ackItem := FormatPlanItem{NodeID: "P:A1", Role: "acknowledgements_title", RuleKey: "acknowledgements_title", Trusted: true, Apply: true}
	if !shouldDefaultHeadingKeepNext(prof, assigns, 2, ackItem) {
		t.Errorf("expected acknowledgements_title to enforce keepNext when KeepNext=false is only non-authoritative sample")
	}
	// 当模板存在显式权威条款要求 KeepNext=false 时，必须尊重模板
	profAuth := &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"acknowledgements_title": {
				KeepNext: false, KeepNextSet: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"KeepNext": {Value: "false", State: "resolved", Source: "explicit_requirement:致谢标题可独立成页"},
				},
			},
		},
	}
	if shouldDefaultHeadingKeepNext(profAuth, assigns, 2, ackItem) {
		t.Errorf("expected authoritative explicit KeepNext=false to be respected")
	}
}
