package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestCQHumanParityLayer1_UserDocxAllNodes(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow real-document diagnostic test in -short mode")
	}
	repoRoot := filepath.Join("..", "..")
	userDocx := filepath.Join(repoRoot, "uploads", "user.docx")
	cqTpl := filepath.Join(repoRoot, "uploads", "cq", "template.docx")
	if _, err := os.Stat(userDocx); err != nil {
		t.Skipf("user.docx unavailable: %v", err)
	}
	if _, err := os.Stat(cqTpl); err != nil {
		t.Skipf("cq template unavailable: %v", err)
	}

	ctx := context.Background()
	profile, err := templateprofile.Build(ctx, cqTpl, templateprofile.Options{PreferredSample: templateprofile.SampleScience})
	if err != nil {
		t.Fatalf("Build(cqTpl) error = %v", err)
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)

	if !profile.RulePack.ChapterBlankLineBefore || !profile.RulePack.ChapterBlankLineAfter {
		t.Errorf("expected ChapterBlankLineBefore/After = true, got before=%v after=%v", profile.RulePack.ChapterBlankLineBefore, profile.RulePack.ChapterBlankLineAfter)
	}
	if !profile.RulePack.DynamicChapterHeader || !strings.Contains(profile.RulePack.HeaderLeftText, "重庆工程学院") {
		t.Errorf("expected DynamicChapterHeader + HeaderLeftText, got dynamic=%v left=%q", profile.RulePack.DynamicChapterHeader, profile.RulePack.HeaderLeftText)
	}
	if profile.RulePack.DuplexPageThreshold != 50 {
		t.Errorf("expected DuplexPageThreshold=50, got %d", profile.RulePack.DuplexPageThreshold)
	}

	skel, err := roleclassify.AnalyzeDocumentSkeleton(userDocx, profile)
	if err != nil {
		t.Fatalf("AnalyzeDocumentSkeleton(user.docx) error = %v", err)
	}
	if len(skel.Nodes) != 174 {
		t.Fatalf("len(skel.Nodes) = %d, want 174 ([0..173])", len(skel.Nodes))
	}

	// 验证封面精确槽位抽取与缺失提示
	if skel.Cover.FullTitle != "社区2型糖尿病患者疾病知识认知现状及影响因素分析" || len(skel.Cover.TitleLines) != 2 {
		t.Errorf("unexpected Cover title: %+v", skel.Cover)
	}
	if skel.Cover.College != "护理学院" || skel.Cover.Major != "护理学" || skel.Cover.StudentName != "冉怡琴" || skel.Cover.StudentID != "20220152192" || skel.Cover.Advisor != "杨严政" {
		t.Errorf("unexpected Cover fields: %+v", skel.Cover)
	}
	if !strings.HasPrefix(skel.Cover.DateText, "2026年") {
		t.Errorf("unexpected Cover DateText = %q", skel.Cover.DateText)
	}

	hasMissingTitleWarn, hasDup13Warn, hasMissingFigCapWarn := false, false, false
	for _, w := range skel.Warnings {
		switch w.Kind {
		case "missing_cover_field":
			if w.Field == "职称" {
				hasMissingTitleWarn = true
			}
		case "duplicate_heading_number":
			if w.Index == 63 && w.Field == "1.3" {
				hasDup13Warn = true
			}
		case "missing_figure_caption":
			if w.Index == 85 {
				hasMissingFigCapWarn = true
			}
		}
	}
	if !hasMissingTitleWarn || !hasDup13Warn || !hasMissingFigCapWarn {
		t.Errorf("expected warnings (missing_title=%v, dup_1.3@63=%v, missing_figcap@85=%v); got %+v",
			hasMissingTitleWarn, hasDup13Warn, hasMissingFigCapWarn, skel.Warnings)
	}

	// 构建全篇 [0..173] 标准角色期望映射
	want := make([]string, 174)
	assignRange := func(lo, hi int, role string) {
		for i := lo; i <= hi; i++ {
			want[i] = role
		}
	}
	assignList := func(role string, idxs ...int) {
		for _, i := range idxs {
			want[i] = role
		}
	}
	assignRange(0, 14, "cover_region")
	want[15] = "redundant_abstract_doc_title"
	want[16] = "inline_abstract_cn"
	want[17] = "keywords_cn"
	want[18] = "inline_abstract_en"
	want[19] = "keywords_en"
	assignRange(20, 52, "wild_blank")
	want[53] = "toc_title"
	assignList("wild_blank", 54, 55, 99, 102, 114)
	assignRange(143, 148, "wild_blank")
	assignRange(171, 173, "wild_blank")
	assignList("heading_1", 56, 68, 91, 107, 121)
	assignList("heading_2", 57, 59, 61, 63, 69, 86, 92, 100, 105, 108, 115, 122, 127, 133, 139, 141)
	assignList("heading_3", 64, 66, 70, 72, 76, 80, 82, 84, 87, 89)
	assignList("body", 58, 60, 62, 65, 67, 71, 73, 74, 75, 77, 78, 79, 81, 83, 88, 90, 93, 94, 101, 106, 109, 116)
	assignRange(123, 126, "body")
	assignRange(128, 132, "body")
	assignRange(134, 138, "body")
	assignList("body", 140, 142)
	want[85] = "figure_canvas"
	assignList("table_caption", 95, 103, 110, 117)
	want[104] = "data_table"
	assignList("split_continuation_table", 96, 97, 98, 111, 112, 113, 118, 119, 120)
	want[149] = "references_title"
	assignRange(150, 165, "references")
	want[166] = "acknowledgements_title"
	assignRange(167, 170, "acknowledgements")

	for i, wRole := range want {
		if skel.Nodes[i].Role != wRole {
			t.Errorf("node[%d] (%q): got role=%q, want=%q", i, compactPreview(skel.Nodes[i].Text, 30), skel.Nodes[i].Role, wRole)
		}
	}
	if len(skel.ContinuationTables) != 3 {
		t.Errorf("len(ContinuationTables) = %d, want 3 (3-1, 4-1, 4-2)", len(skel.ContinuationTables))
	}
}

func TestCQHumanParityLayer2_OutputMatchesLuThesisAndTemplate(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow real-document diagnostic test in -short mode")
	}
	repoRoot := filepath.Join("..", "..")
	userDocx := filepath.Join(repoRoot, "uploads", "user.docx")
	cqTpl := filepath.Join(repoRoot, "uploads", "cq", "template.docx")
	luDocx := filepath.Join(repoRoot, "uploads", "cq", "19软工9半卢堰鑫.docx")
	if _, err := os.Stat(userDocx); err != nil {
		t.Skipf("user.docx unavailable: %v", err)
	}
	if _, err := os.Stat(cqTpl); err != nil {
		t.Skipf("cq template unavailable: %v", err)
	}
	outPath := filepath.Join(repoRoot, "output", "user_cq_human_parity.docx")

	ctx := context.Background()
	res, err := ExecuteHumanParityFormatPipeline(ctx, userDocx, cqTpl, outPath, HumanParityOptions{
		EnableLocalPagination: true,
	})
	if err != nil {
		t.Fatalf("ExecuteHumanParityFormatPipeline() error = %v", err)
	}

	t.Logf("HumanParity summary: TOCEntries=%d TOCVerified=%d TOCReason=%q RenderedPages=%d RoleIssues=%d Norm=%+v",
		res.TOCEntries, res.TOCVerified, res.TOCReason, res.RenderedPages, len(res.RoleIssues), res.NormReport)
	for ii, iss := range res.RoleIssues {
		if ii < 25 {
			t.Logf("RoleIssue[%d]: %+v", ii, iss)
		}
	}
	if len(res.RoleIssues) != 0 {
		t.Errorf("expected 0 RoleIssues, got %d", len(res.RoleIssues))
	}
	if res.TOCEntries != 33 || res.TOCVerified != 33 {
		t.Errorf("expected TOCEntries=33 TOCVerified=33, got entries=%d verified=%d reason=%q", res.TOCEntries, res.TOCVerified, res.TOCReason)
	}
	if res.RenderedPages <= 0 || res.RenderedPages >= 50 {
		t.Errorf("expected RenderedPages in 1..49 (single-sided CQIE rule), got %d", res.RenderedPages)
	}

	// 读取模板 logo 与卢堰鑫参考样式
	tplPkg, err := ooxmlpkg.Open(cqTpl)
	if err != nil {
		t.Fatal(err)
	}
	cqLogoBytes, ok := tplPkg.Get("word/media/image1.png")
	if !ok {
		t.Fatal("cq template missing word/media/image1.png")
	}
	cqLogoSum := sha256.Sum256(cqLogoBytes)
	cqLogoHex := hex.EncodeToString(cqLogoSum[:])

	userPkg, err := ooxmlpkg.Open(userDocx)
	if err != nil {
		t.Fatal(err)
	}
	userOldLogoBytes, _ := userPkg.Get("word/media/image1.png")
	userOldLogoSum := sha256.Sum256(userOldLogoBytes)
	userOldLogoHex := hex.EncodeToString(userOldLogoSum[:])

	outPkg, err := ooxmlpkg.Open(outPath)
	if err != nil {
		t.Fatal(err)
	}
	docRaw, ok := outPkg.Get("word/document.xml")
	if !ok {
		t.Fatal("output missing word/document.xml")
	}
	docXML := string(docRaw)
	stylesRaw, ok := outPkg.Get("word/styles.xml")
	if !ok {
		t.Fatal("output missing word/styles.xml")
	}
	stylesXML := string(stylesRaw)

	// 1. 封面克隆检验：含重工校徽、无外校旧 logo、含“毕业设计（论文）”、含《原创性声明》、填入 2 行题目与学生字段
	foundCQLogo, foundForeignLogo := false, false
	for _, name := range outPkg.Names() {
		if strings.HasPrefix(name, "word/media/") {
			b, _ := outPkg.Get(name)
			h := sha256.Sum256(b)
			s := hex.EncodeToString(h[:])
			if s == cqLogoHex {
				foundCQLogo = true
			}
			if len(userOldLogoBytes) > 0 && s == userOldLogoHex {
				foundForeignLogo = true
			}
		}
	}
	if !foundCQLogo {
		t.Errorf("output media missing CQIE school logo SHA256=%s", cqLogoHex)
	}
	if foundForeignLogo {
		t.Errorf("output still contains foreign school logo from user.docx")
	}
	for _, wantText := range []string{
		"毕业设计（论文）",
		"学生毕业设计（论文）原创性声明",
		"社区2型糖尿病患者疾病知识",
		"认知现状及影响因素分析",
		"护理学院",
		"护理学",
		"冉怡琴",
		"20220152192",
		"杨严政",
		"摘  要",
		"ABSTRACT",
		"目  录",
		"3 研究结果",
		"1.2 研究目的",
		"1.3 国内外研究现状",
		"5.2 多因素分析的关键结论：核心影响因素的筛选与验证",
		"表3.1",
		"表3.2",
		"表4.1",
		"表4.2",
		"致  谢",
	} {
		if !strings.Contains(docXML, wantText) {
			t.Errorf("output missing expected normalized text %q", wantText)
		}
	}
	for _, badText := range []string{"本科毕业论文/设计", "续表3-1", "续表4-1", "续表4-2", "1.3国内外研究现状：", "1.3.2国外研究现状："} {
		if strings.Contains(docXML, badText) {
			t.Errorf("output still contains uncleaned text %q", badText)
		}
	}

	// 2. 表格数量与合并行数校验（封面 1 表 + 4 张正文三线表：37行/4行/37行/13行）
	tblPat := regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`)
	rowPat := regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	tables := tblPat.FindAllString(docXML, -1)
	if len(tables) != 5 {
		t.Errorf("output table count = %d, want 5 (1 cover + 4 data tables)", len(tables))
	} else {
		wantRows := []int{8, 37, 4, 37, 13}
		for ti, tbl := range tables {
			rows := rowPat.FindAllString(tbl, -1)
			if len(rows) != wantRows[ti] {
				t.Errorf("table[%d] rows = %d, want %d", ti, len(rows), wantRows[ti])
			}
			if ti >= 1 {
				if !strings.Contains(tbl, `<w:tblHeader/>`) || !strings.Contains(tbl, `<w:cantSplit/>`) {
					t.Errorf("data table[%d] missing <w:tblHeader/> or <w:cantSplit/>", ti)
				}
				if !strings.Contains(tbl, `w:insideV w:val="nil"`) {
					t.Errorf("data table[%d] not formatted as three-line table", ti)
				}
			}
		}
	}

	// 3. 干净命名样式集存在校验
	for _, sid := range []string{"0zw", "0bt1", "0bt2", "0bt3", "0tbw", "TOC1", "TOC2", "TOC3"} {
		if !strings.Contains(stylesXML, `w:styleId="`+sid+`"`) {
			t.Errorf("styles.xml missing clean named style %q", sid)
		}
	}

	// 4. 分节动态页眉 & 罗马/阿拉伯页码检验
	slots, err := templateprofile.ReadHeaderFooterSlots(outPath)
	if err != nil {
		t.Fatalf("ReadHeaderFooterSlots(outPath) error = %v", err)
	}
	wantRightHeaders := []string{"摘要", "ABSTRACT", "目录", "1 绪论", "2 研究对象与方法", "3 研究结果", "4 认知水平影响因素分析", "5 结论/总结", "参考文献", "致谢"}
	foundHdr := map[string]bool{}
	for _, s := range slots {
		if s.Kind == "header" && s.Section == 0 && (s.Rule.Exists || strings.TrimSpace(s.Rule.Text) != "") {
			t.Errorf("cover section[0] should have no header, got %+v", s)
		}
		if s.Kind == "footer" && s.Section == 0 && (s.Rule.Exists || s.Rule.HasPageField) {
			t.Errorf("cover section[0] should have no footer, got %+v", s)
		}
		if s.Kind == "header" {
			txt := strings.TrimSpace(s.Rule.Text)
			if strings.Contains(txt, "重庆工程学院本科生毕业设计（论文）") {
				for _, wt := range wantRightHeaders {
					if strings.HasSuffix(txt, wt) {
						foundHdr[wt] = true
					}
				}
			}
		}
	}
	for _, wt := range wantRightHeaders {
		if !foundHdr[wt] {
			t.Errorf("missing dynamic section header ending with %q", wt)
		}
	}

	// 5. 角色有效样式对标卢堰鑫稿 + 重工模板规范（与 ResolveDocumentEffectiveStyles 使用完全一致的扁平节点索引）
	effStyles, err := templateprofile.ResolveDocumentEffectiveStyles(outPath)
	if err != nil {
		t.Fatalf("ResolveDocumentEffectiveStyles(outPath) error = %v", err)
	}
	docBodyNodePat := regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	flatElems := docBodyNodePat.FindAllString(docXML, -1)
	checkedH1, checkedH2, checkedH3, checkedBody, checkedRef := false, false, false, false, false
	for elemIdx, rawElem := range flatElems {
		if !strings.HasPrefix(rawElem, "<w:p") {
			continue
		}
		st := effStyles[elemIdx]
		plain := strings.TrimSpace(skelTextQuickLocal(rawElem))
		switch {
		case plain == "1 绪论" || plain == "3 研究结果":
			checkedH1 = true
			if st.FontEastAsia != "黑体" || st.FontSizeHalfPt != "32" || st.Alignment != "center" || st.Line != "400" || st.LineRule != "exact" {
				t.Errorf("heading_1 %q style mismatch: %+v", plain, st)
			}
		case plain == "1.2 研究目的" || plain == "1.3 国内外研究现状":
			checkedH2 = true
			if st.FontEastAsia != "黑体" || st.FontSizeHalfPt != "30" || st.Alignment != "left" || st.Line != "400" || st.LineRule != "exact" {
				t.Errorf("heading_2 %q style mismatch: %+v", plain, st)
			}
		case plain == "1.3.1 国内现状" || plain == "2.1.5 统计方法":
			checkedH3 = true
			if st.FontEastAsia != "黑体" || st.FontSizeHalfPt != "28" || st.LeftChars != "200" || st.Line != "400" || st.LineRule != "exact" {
				t.Errorf("heading_3 %q style mismatch: %+v", plain, st)
			}
		case strings.HasPrefix(plain, "糖尿病是一组以高血糖为主要特征的慢性代谢性疾病"):
			checkedBody = true
			if st.FontEastAsia != "宋体" || st.FontASCII != "Times New Roman" || st.FontSizeHalfPt != "24" || st.Alignment != "both" || st.FirstLineChars != "200" || st.Line != "400" || st.LineRule != "exact" {
				t.Errorf("body style mismatch: %+v", st)
			}
		case strings.HasPrefix(plain, "[1] 刘娟娟"):
			checkedRef = true
			if st.FontEastAsia != "宋体" || st.FontSizeHalfPt != "21" || st.Line != "400" || st.LineRule != "exact" || st.HangingChars != "200" {
				t.Errorf("references style mismatch: %+v", st)
			}
		}
	}
	// 使用 ExtractBodyChildSpans 精确定位顶层 [85] 流程图画布段落，校验外层居中与内部文案保护
	topSpans, err := roleclassify.ExtractBodyChildSpans(docXML)
	if err != nil {
		t.Fatal(err)
	}
	checkedCanvas := false
	for _, sp := range topSpans {
		if sp.LocalName == "p" && strings.Contains(sp.RawXML, "<mc:AlternateContent") && strings.Contains(sp.RawXML, "设计调查问卷，确定研究工具") {
			checkedCanvas = true
			acPos := strings.Index(sp.RawXML, "<mc:AlternateContent")
			outerHead := sp.RawXML[:acPos]
			if !strings.Contains(outerHead, `<w:jc w:val="center"/>`) {
				t.Errorf("figure_canvas outer <w:pPr> missing center alignment: %s", outerHead)
			}
		}
	}
	if !checkedCanvas {
		t.Errorf("missing protected figure_canvas paragraph containing 设计调查问卷，确定研究工具")
	}
	if !checkedH1 || !checkedH2 || !checkedH3 || !checkedBody || !checkedRef {
		t.Errorf("missing style checks: h1=%v h2=%v h3=%v body=%v ref=%v", checkedH1, checkedH2, checkedH3, checkedBody, checkedRef)
	}

	// 确认卢堰鑫稿存在且能读取对照
	if _, err := os.Stat(luDocx); err == nil {
		luProf, err := templateprofile.Build(ctx, luDocx, templateprofile.Options{})
		if err == nil && luProf.Styles["body"].FontSizeHalfPt != effStylesMatchBody(effStyles) && effStylesMatchBody(effStyles) == "" {
			t.Errorf("could not verify body font size parity with Lu thesis")
		}
	}
}

func effStylesMatchBody(m map[int]templateprofile.StyleRule) string {
	for _, v := range m {
		if v.FirstLineChars == "200" && v.FontEastAsia == "宋体" && v.Line == "400" {
			return v.FontSizeHalfPt
		}
	}
	return ""
}

func compactPreview(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}

func skelTextQuickLocal(frag string) string {
	noTxbx := regexp.MustCompile(`(?s)<w:txbxContent\b[^>]*>.*?</w:txbxContent>`).ReplaceAllString(frag, "")
	pat := regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
	var b strings.Builder
	for _, m := range pat.FindAllStringSubmatch(noTxbx, -1) {
		if len(m) == 2 {
			b.WriteString(m[1])
		}
	}
	return b.String()
}
