package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestRolePlanBindsOnlyExplicitAboveCaptionToAdjacentTable(t *testing.T) {
	caption := `<w:p w14:paraId="ABC123"><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> SEQ Table </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>表5.1 代码</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	table := `<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>const value = 1;</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	for _, tc := range []struct {
		name, position, before, between, target string
		trusted                                 bool
		want                                    bool
	}{
		{name: "adjacent table", position: "above", target: table, trusted: true, want: true},
		{name: "unconfigured", target: table, trusted: true},
		{name: "below", position: "below", target: table, trusted: true},
		{name: "nonadjacent", position: "above", between: `<w:p><w:r><w:t>ordinary prose</w:t></w:r></w:p>`, target: table, trusted: true},
		{name: "image", position: "above", target: `<w:p><w:r><w:drawing/></w:r></w:p>`, trusted: true},
		{name: "untrusted", position: "above", target: table},
		{name: "wrapper boundary", position: "above", between: `<w:sdt><w:sdtContent/></w:sdt>`, target: table, trusted: true},
		{name: "blank paragraph boundary", position: "above", between: `<w:p/>`, target: table, trusted: true},
		{name: "ambiguous tables", position: "above", before: table, target: table, trusted: true},
		{name: "floating table", position: "above", target: strings.Replace(table, `<w:tblPr/>`, `<w:tblPr><w:tblpPr w:horzAnchor="margin"/></w:tblPr>`, 1), trusted: true},
		{name: "nested tables", position: "above", target: strings.Replace(table, `</w:tc>`, table+`</w:tc>`, 1), trusted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{TableCaptionPosition: tc.position}, Styles: map[string]templateprofile.StyleRule{"table_caption": {Alignment: "center"}}}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "table_caption", Text: "表5.1 代码", Trusted: tc.trusted, Index: 0}}
			xml := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + tc.before + caption + tc.between + tc.target + `</w:body></w:document>`
			got, _ := applyRoleFormatPlanToDocumentXML(xml, profile, assignments)
			if bound := strings.Contains(got, `<w:keepNext/>`); bound != tc.want {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s) keepNext = %v, want %v", tc.name, bound, tc.want)
			}
			if !strings.Contains(got, tc.target) || !strings.Contains(got, `<w:instrText> SEQ Table </w:instrText>`) || !strings.Contains(got, `<w:t>表5.1 代码</w:t>`) {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s) changed target, field or caption content", tc.name)
			}
			if _, n := applyRoleFormatPlanToDocumentXML(got, profile, assignments); n != 0 {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s, second pass) changed=%d, want 0", tc.name, n)
			}
		})
	}
}

func TestCaptionBindingSavedDOCXIsVerifiedAndPreservesObjects(t *testing.T) {
	caption := `<w:p w14:paraId="ABC123"><w:bookmarkStart w:id="8" w:name="table5_1"/><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> SEQ Table </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>表5.1 关键代码</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:bookmarkEnd w:id="8"/></w:p>`
	table := `<w:tbl><w:tblPr/><w:tblGrid><w:gridCol w:w="7000"/></w:tblGrid><w:tr><w:tc><w:tcPr/><w:p><w:r><w:t>const result = value &lt; 10;</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + caption + table + `</w:body></w:document>`
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": doc, "customXml/retain.xml": `<data>original</data>`})
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{TableCaptionPosition: "above"}, Styles: map[string]templateprofile.StyleRule{"table_caption": {Alignment: "center"}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "table_caption", Text: "表5.1 关键代码", Trusted: true, Index: 0}}
	before, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments)
	if err != nil {
		t.Fatalf("ValidateRoleFormatPlan(before) error = %v, want nil", err)
	}
	found := false
	for _, issue := range before {
		found = found || issue.Property == "keepNext"
	}
	if !found {
		t.Errorf("ValidateRoleFormatPlan(before) issues = %+v, want missing keepNext", before)
	}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 1 {
		t.Fatalf("ApplyRoleFormatPlan(adjacent caption) changed/error = %d/%v, want 1/nil", n, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(saved caption) issues/error = %+v/%v, want none/nil", issues, err)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(saved caption) changed/error = %d/%v, want 0/nil", n, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	// Empty run properties are formatting; the field and bookmark sequence is content.
	captionContent := caption[strings.Index(caption, `<w:bookmarkStart`):strings.Index(caption, `</w:p>`)]
	if !strings.Contains(got, table) || !strings.Contains(strings.ReplaceAll(got, `<w:rPr></w:rPr>`, ""), captionContent) {
		t.Error("ApplyRoleFormatPlan(saved caption) altered code, field, bookmark or table XML, want preserved")
	}
	if got := readCQRWSTEntry(t, path, "customXml/retain.xml"); got != `<data>original</data>` {
		t.Errorf("ApplyRoleFormatPlan(saved caption) unrelated part = %q, want unchanged", got)
	}
}

func TestCaptionBindingFloatingFigureRemainsInPlaceAndUnderReview(t *testing.T) {
	caption := `<w:p w14:paraId="ABC123"><w:r><w:t>图4.4 用户表</w:t></w:r></w:p>`
	image := `<w:p><w:r><w:drawing><wp:anchor behindDoc="0"><wp:positionV relativeFrom="paragraph"><wp:posOffset>46990</wp:posOffset></wp:positionV><wp:wrapNone/></wp:anchor></w:drawing></w:r></w:p>`
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><w:body>` + caption + image + `</w:body></w:document>`
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}, Styles: map[string]templateprofile.StyleRule{"figure_caption": {Alignment: "center"}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: true, Index: 0}}
	got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
	if !strings.Contains(got, image) || strings.Index(got, `图4.4 用户表`) > strings.Index(got, `<wp:anchor`) {
		t.Error("applyRoleFormatPlanToDocumentXML(floating image) moved or changed its anchor, want preserved")
	}
	observations, err := InspectCaptionBindings(got, profile, assignments)
	if err != nil || len(observations) != 1 {
		t.Fatalf("InspectCaptionBindings(floating image) count/error = %d/%v, want 1/nil", len(observations), err)
	}
	if got := observations[0]; got.Verification != "review" || got.Actual != "above" || got.Expected != "below" || !got.Floating {
		t.Errorf("InspectCaptionBindings(floating image) = %+v, want above/below mismatch pending rendered review", got)
	}
}

func TestCaptionBindingConsecutiveAboveTablesDisambiguatesOwnedPreviousTable(t *testing.T) {
	cap1 := `<w:p w14:paraId="CAP001"><w:r><w:t>表3.2 表汇总</w:t></w:r></w:p>`
	tbl1 := `<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>t1</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	cap2 := `<w:p w14:paraId="CAP002"><w:r><w:t>表3.3 用户表</w:t></w:r></w:p>`
	tbl2 := `<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>t2</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	cap3 := `<w:p w14:paraId="CAP003"><w:r><w:t>表3.4 公告表</w:t></w:r></w:p>`
	tbl3 := `<w:tbl><w:tblPr/><w:tr><w:tc><w:p><w:r><w:t>t3</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{TableCaptionPosition: "above"},
		Styles:   map[string]templateprofile.StyleRule{"table_caption": {Alignment: "center"}},
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:CAP001", Role: "table_caption", Text: "表3.2 表汇总", Trusted: true, Index: 0},
		{NodeID: "p:CAP002", Role: "table_caption", Text: "表3.3 用户表", Trusted: true, Index: 2},
		{NodeID: "p:CAP003", Role: "table_caption", Text: "表3.4 公告表", Trusted: true, Index: 4},
	}
	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		cap1 + tbl1 + cap2 + tbl2 + cap3 + tbl3 + `</w:body></w:document>`

	got, _ := applyRoleFormatPlanToDocumentXML(doc, profile, assignments)
	if strings.Count(got, `<w:keepNext/>`) != 3 {
		t.Fatalf("expected all 3 consecutive table captions to receive <w:keepNext/>, got count=%d\n%s", strings.Count(got, `<w:keepNext/>`), got)
	}
	observations, err := InspectCaptionBindings(got, profile, assignments)
	if err != nil || len(observations) != 3 {
		t.Fatalf("InspectCaptionBindings = %d/%v, want 3/nil", len(observations), err)
	}
	for i, obs := range observations {
		if obs.Actual != "above" || obs.Verification != "pass" || !obs.KeepNext {
			t.Errorf("observation[%d] = %+v, want above/pass with keepNext=true", i, obs)
		}
	}

	// 前一张表无表题时（<table> + <cap> + <table>），必须继续严格拦截为 ambiguous
	ambiguousDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		tbl1 + cap2 + tbl2 + `</w:body></w:document>`
	ambAssigns := []roleclassify.Assignment{
		{NodeID: "p:CAP002", Role: "table_caption", Text: "表3.3 用户表", Trusted: true, Index: 1},
	}
	ambGot, _ := applyRoleFormatPlanToDocumentXML(ambiguousDoc, profile, ambAssigns)
	if strings.Contains(ambGot, `<w:keepNext/>`) {
		t.Fatalf("ambiguous caption between uncaptioned tables must not get keepNext")
	}
	ambObs, err := InspectCaptionBindings(ambGot, profile, ambAssigns)
	if err != nil || len(ambObs) != 1 || ambObs[0].Actual != "ambiguous" || ambObs[0].Verification != "review" {
		t.Fatalf("expected ambiguous/review when previous table is uncaptioned, got %+v err=%v", ambObs, err)
	}
}

func TestCaptionBindingConsecutiveBelowFiguresDisambiguatesOwnedNextImage(t *testing.T) {
	img1 := `<w:p w14:paraId="IMG001"><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>`
	cap1 := `<w:p w14:paraId="FCAP01"><w:r><w:t>图4.2 公告管理后台</w:t></w:r></w:p>`
	img2 := `<w:p w14:paraId="IMG002"><w:r><w:drawing><wp:inline/></w:drawing></w:r></w:p>`
	cap2 := `<w:p w14:paraId="FCAP02"><w:r><w:t>图4.3 公告管理后台</w:t></w:r></w:p>`
	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"},
		Styles:   map[string]templateprofile.StyleRule{"figure_caption": {Alignment: "center"}},
	}

	consecDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><w:body>` +
		img1 + cap1 + img2 + cap2 + `</w:body></w:document>`
	consecAssigns := []roleclassify.Assignment{
		{NodeID: "p:FCAP01", Role: "figure_caption", Text: "图4.2 公告管理后台", Trusted: true, Index: 1},
		{NodeID: "p:FCAP02", Role: "figure_caption", Text: "图4.3 公告管理后台", Trusted: true, Index: 3},
	}
	obs, err := InspectCaptionBindings(consecDoc, profile, consecAssigns)
	if err != nil || len(obs) != 2 {
		t.Fatalf("InspectCaptionBindings = %d/%v, want 2/nil", len(obs), err)
	}
	for i, o := range obs {
		if o.Actual != "below" || o.Verification != "review" {
			t.Errorf("observation[%d] = %+v, want xml_position=below and verification=review (unassessed rendered position)", i, o)
		}
	}

	// 下一张图片无自己图题时（<img1><figCap1><img2>），必须保留 ambiguous 拦截
	ambiguousDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><w:body>` +
		img1 + cap1 + img2 + `</w:body></w:document>`
	ambAssigns := []roleclassify.Assignment{
		{NodeID: "p:FCAP01", Role: "figure_caption", Text: "图4.2 公告管理后台", Trusted: true, Index: 1},
	}
	ambObs, err := InspectCaptionBindings(ambiguousDoc, profile, ambAssigns)
	if err != nil || len(ambObs) != 1 || ambObs[0].Actual != "ambiguous" || ambObs[0].Verification != "review" {
		t.Fatalf("expected ambiguous/review when next image lacks caption, got %+v err=%v", ambObs, err)
	}
}
