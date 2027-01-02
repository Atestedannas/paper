package service

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func seedProductionFormatTemplate(t *testing.T, db *gorm.DB, code, name, version, filePath string) uuid.UUID {
	t.Helper()
	_ = db.Exec(`CREATE TABLE IF NOT EXISTS format_templates (
		id text PRIMARY KEY, template_id text, name text, university_id integer,
		document_type text, subject text, file_path text, source text, version text,
		is_public integer, is_active integer, format_rules text,
		parsed_from_paper_id text, parse_confidence real, usage_count integer,
		success_rate real, golden_template_path text, description text,
		created_at datetime, updated_at datetime
	)`).Error
	tplID := uuid.New()
	if err := db.Exec(`INSERT INTO format_templates
		(id, template_id, name, file_path, golden_template_path, version, is_active, is_public, format_rules)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tplID, code, name, filePath, filePath, version, true, true, "",
	).Error; err != nil {
		t.Fatalf("insert format_template: %v", err)
	}
	return tplID
}

func TestProductionRunJobPersistsFailedStatusOnExecutionError(t *testing.T) {
	t.Setenv("DEEPSEEK_ENABLED", "false")
	db := openPaperWorkflowServiceTestDB(t)
	tmpDir := t.TempDir()
	paperPath := filepath.Join(tmpDir, "paper.docx")
	writeMinimalWorkflowDocx(t, paperPath, "学生论文章节正文测试内容")

	tplID := seedProductionFormatTemplate(t, db, "TEST_SELF", "自指向失败测试模板", "1.0", paperPath)
	svc := NewPaperWorkflowServiceWithOutputRoot(db, filepath.Join(tmpDir, "outputs"))
	userID := uuid.New()
	ctx := context.Background()

	created, err := svc.CreatePaperJob(ctx, CreatePaperJobInput{
		UserID:           userID,
		FormatTemplateID: tplID,
		Title:            "失败状态落库测试",
		FilePath:         paperPath,
		FileName:         "paper.docx",
		FileSize:         128,
		FileType:         "docx",
	})
	if err != nil {
		t.Fatalf("CreatePaperJob() error = %v", err)
	}

	_, runErr := svc.RunJob(ctx, created.ID.String(), userID)
	if runErr == nil {
		t.Fatal("RunJob() expected error when template path equals student paper")
	}

	var storedJob model.PaperWorkflowJob
	if err := db.First(&storedJob, "id = ?", created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if storedJob.Status != string(workflow.StatusFailed) || storedJob.Stage != workflow.StageFailed {
		t.Fatalf("stored job status/stage = (%q, %q), want (%q, %q)", storedJob.Status, storedJob.Stage, workflow.StatusFailed, workflow.StageFailed)
	}

	var storedPaper model.Paper
	if err := db.First(&storedPaper, "id = ?", created.PaperID).Error; err != nil {
		t.Fatal(err)
	}
	if storedPaper.Status != string(workflow.StatusFailed) {
		t.Fatalf("stored paper status = %q, want %q", storedPaper.Status, workflow.StatusFailed)
	}

	view, err := svc.GetJobForUser(created.ID.String(), userID)
	if err != nil {
		t.Fatalf("GetJobForUser() error = %v", err)
	}
	if view.Status != string(workflow.StatusFailed) || strings.TrimSpace(view.ErrorMessage) == "" {
		t.Fatalf("job view = %+v, want status=failed and non-empty ErrorMessage", view)
	}
	if view.FormatCompliance == nil {
		t.Errorf("expected preflight FormatCompliance to be preserved on failed job")
	}
}

func TestProductionRunJob_CQRWST_UserDocxMatchesTemplate(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow real-document diagnostic test in -short mode")
	}
	t.Setenv("DEEPSEEK_ENABLED", "false")
	repoRoot := filepath.Join("..", "..")
	userDocx := filepath.Join(repoRoot, "uploads", "user.docx")
	tplDocx := filepath.Join(repoRoot, "uploads", "template.docx")
	if _, err := os.Stat(userDocx); err != nil {
		t.Skipf("uploads/user.docx unavailable: %v", err)
	}
	if _, err := os.Stat(tplDocx); err != nil {
		t.Skipf("uploads/template.docx unavailable: %v", err)
	}

	db := openPaperWorkflowServiceTestDB(t)
	tmpDir := t.TempDir()
	tplID := seedProductionFormatTemplate(t, db, "CQRWST", "重庆人文科技学院本科毕业设计模板", "2026", tplDocx)
	svc := NewPaperWorkflowServiceWithOutputRoot(db, filepath.Join(tmpDir, "outputs"))
	userID := uuid.New()
	ctx := context.Background()

	created, err := svc.CreatePaperJob(ctx, CreatePaperJobInput{
		UserID:           userID,
		FormatTemplateID: tplID,
		Title:            "社区2型糖尿病患者疾病知识认知现状及影响因素分析",
		FilePath:         userDocx,
		FileName:         "user.docx",
		FileSize:         1024,
		FileType:         "docx",
	})
	if err != nil {
		t.Fatalf("CreatePaperJob() error = %v", err)
	}

	view, err := svc.RunJob(ctx, created.ID.String(), userID)
	if err != nil {
		t.Fatalf("RunJob(CQRWST) failed: %v", err)
	}
	if view.Status == string(workflow.StatusFailed) || !view.DownloadReady {
		t.Fatalf("RunJob(CQRWST) status=%q ready=%v err=%q", view.Status, view.DownloadReady, view.ErrorMessage)
	}
	t.Logf("CQRWST RunJob summary: status=%s stage=%s download=%s summary=%+v", view.Status, view.Stage, view.DownloadPath, view.Summary)

	pkg, err := ooxmlpkg.Open(view.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("missing word/document.xml")
	}
	docXML := string(docBytes)

	// 1. 绝无 STYLEREF 报错、绝无 表4-3 错号、绝无遗留 续表 拆分段、绝无time字体残留
	for _, bad := range []string{"错误: 引用源未找到", "表4- SEQ", "续表3-1", "续表4-1", "续表4-2", `w:ascii="time"`} {
		if strings.Contains(docXML, bad) {
			t.Errorf("document.xml still contains forbidden content %q", bad)
		}
	}
	for _, want := range []string{"表3.1", "表3.2", "表4.1", "表4.2", "1.2 研究目的", "1.3 国内外研究现状", "见表4.1"} {
		if !strings.Contains(docXML, want) {
			t.Errorf("document.xml missing expected text %q", want)
		}
	}
	if strings.Contains(docXML, "见表 4-1") || strings.Contains(docXML, "见表4-1") {
		t.Errorf("document.xml still contains unnormalized table ref 见表4-1")
	}
	nodePatCheck := regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	sawTOCTitleSpaced, sawAckTitleSpaced, sawWPGFigure := false, false, false
	for _, raw := range nodePatCheck.FindAllString(docXML, -1) {
		if !strings.HasPrefix(raw, "<w:p") {
			continue
		}
		plain := strings.TrimSpace(skelTextQuickLocal(raw))
		if plain == "目      录" {
			sawTOCTitleSpaced = true
			if strings.Contains(raw, "<w:sectPr") {
				t.Errorf("目      录 paragraph unexpectedly carries <w:sectPr> which isolates it on its own page")
			}
		}
		if plain == "致      谢" {
			sawAckTitleSpaced = true
		}
		if strings.Contains(raw, "<wpg:wgp") {
			sawWPGFigure = true
			if !strings.Contains(raw, "<w:keepLines") || !strings.Contains(raw, `w:line="240"`) {
				t.Errorf("figure paragraph missing <w:keepLines/> or single line spacing")
			}
			wpExt := regexp.MustCompile(`<wp:extent\b[^>]*cx="(\d+)"[^>]*cy="(\d+)"`).FindStringSubmatch(raw)
			grpExt := regexp.MustCompile(`(?s)<wpg:grpSpPr\b[^>]*>.*?<a:xfrm\b[^>]*>.*?<a:ext\b[^>]*cx="(\d+)"[^>]*cy="(\d+)"`).FindStringSubmatch(raw)
			if len(wpExt) == 3 && len(grpExt) == 3 && (wpExt[1] != grpExt[1] || wpExt[2] != grpExt[2]) {
				t.Errorf("WPG figure container mismatch: wp:extent=(%s,%s) vs grpSpPr/a:ext=(%s,%s)", wpExt[1], wpExt[2], grpExt[1], grpExt[2])
			}
		}
	}
	if !sawTOCTitleSpaced {
		t.Errorf(`document.xml missing expected paragraph text "目      录"`)
	}
	if !sawAckTitleSpaced {
		t.Errorf(`document.xml missing expected paragraph text "致      谢"`)
	}
	if !sawWPGFigure {
		t.Errorf(`document.xml missing expected grouped flowchart figure (<wpg:wgp>)`)
	}

	// 2. 表格数量与合并（封面2表 + 4张正文三线表 = 6表）+ tblHeader + cantSplit
	tblPat := regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`)
	rowPat := regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	tables := tblPat.FindAllString(docXML, -1)
	if len(tables) != 6 {
		t.Errorf("table count = %d, want 6 (2 cover + 4 merged data tables)", len(tables))
	} else {
		wantRows := []int{2, 6, 37, 4, 37, 13}
		for i, tbl := range tables {
			rows := rowPat.FindAllString(tbl, -1)
			if len(rows) != wantRows[i] {
				t.Errorf("table[%d] rows = %d, want %d", i, len(rows), wantRows[i])
			}
			if i >= 2 {
				if !strings.Contains(tbl, `<w:tblHeader/>`) || !strings.Contains(tbl, `<w:cantSplit/>`) {
					t.Errorf("data table[%d] missing <w:tblHeader/> or <w:cantSplit/>", i)
				}
				if strings.Contains(tbl, `w:val="36"`) {
					t.Errorf("data table[%d] still contains polluted sz=36 font size", i)
				}
				if strings.Contains(tbl, `w:firstLine="480"`) || strings.Contains(tbl, `w:firstLineChars="200"`) {
					t.Errorf("data table[%d] cells unexpectedly carry firstLine indent", i)
				}
				if len(rows) >= 2 {
					if !strings.Contains(rows[0], `<w:b/>`) {
						t.Errorf("data table[%d] header row[0] missing template <w:b/> bold styling", i)
					}
					if strings.Contains(rows[1], `<w:b/>`) || strings.Contains(rows[1], `<w:b w:val="1"`) {
						t.Errorf("data table[%d] body row[1] unexpectedly bold: %s", i, rows[1])
					}
				}
			}
		}
	}

	// 3. 页眉页脚检查：封面无页眉页脚，摘要有静态页眉+罗马页脚，目录有静态页眉+无页脚，正文有静态页眉+第X页 共Y页
	for _, n := range pkg.Names() {
		if strings.HasPrefix(n, "word/header") && strings.HasSuffix(n, ".xml") {
			b, _ := pkg.Get(n)
			if strings.Contains(string(b), "STYLEREF") {
				t.Errorf("header %s unexpectedly contains STYLEREF: %s", n, string(b))
			}
		}
	}
	slots, err := templateprofile.ReadHeaderFooterSlots(view.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	sawBodyHeader, sawChineseTotalFooter := false, false
	for _, s := range slots {
		if s.Section == 0 && (s.Rule.Exists || s.Rule.HasPageField || strings.TrimSpace(s.Rule.Text) != "") {
			t.Errorf("cover section[0] must have no header/footer, got %+v", s)
		}
		if s.Section == 2 && s.Kind == "footer" && (s.Rule.HasPageField || strings.TrimSpace(s.Rule.Text) != "") {
			t.Errorf("toc section[2] must have an empty non-inherited footer without page number, got %+v", s)
		}
		if s.Kind == "header" && strings.Contains(s.Rule.Text, "重庆人文科技学院2026届护理学专业本科毕业论文") {
			sawBodyHeader = true
		}
		if s.Kind == "footer" && strings.Contains(s.Rule.Text, "第") && strings.Contains(s.Rule.Text, "共") {
			sawChineseTotalFooter = true
		}
	}
	if !sawBodyHeader || !sawChineseTotalFooter {
		t.Errorf("missing expected CQRWST header=%v or 第X页共Y页 footer=%v; slots=%+v", sawBodyHeader, sawChineseTotalFooter, slots)
	}

	// 4. 关键段落样式检查（正文不加粗、小四宋体、段前0；致谢不加粗五号；英文摘要正文 Times New Roman）
	effStyles, err := templateprofile.ResolveDocumentEffectiveStyles(view.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	nodePat := regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	checkedBody, checkedAck, checkedAbsCN, checkedAbsEN := false, false, false, false
	for idx, raw := range nodePat.FindAllString(docXML, -1) {
		if !strings.HasPrefix(raw, "<w:p") {
			continue
		}
		plain := strings.TrimSpace(skelTextQuickLocal(raw))
		st := effStyles[idx]
		switch {
		case strings.HasPrefix(plain, "糖尿病是一组以高血糖为主要特征的慢性代谢性疾病"):
			checkedBody = true
			if (st.BoldSet && st.Bold) || st.FontEastAsia != "宋体" || st.FontSizeHalfPt != "24" || (st.BeforeLines != "" && st.BeforeLines != "0") {
				t.Errorf("body style regression: bold=%v font=%s sz=%s beforeLines=%s", st.Bold, st.FontEastAsia, st.FontSizeHalfPt, st.BeforeLines)
			}
		case strings.HasPrefix(plain, "患者病程在3-9年占比最高为44.7%") || strings.HasPrefix(plain, "在190例调查对象中") || strings.HasPrefix(plain, "年龄是重要独立保护因素"):
			if (st.BoldSet && st.Bold) || strings.Contains(raw, `<w:b/>`) {
				t.Errorf("in-place cross-ref body paragraph leaked bold styling: plain=%q bold=%v", plain, st.Bold)
			}
		case strings.HasPrefix(plain, "行文至此，感激将尽"):
			checkedAck = true
			if (st.BoldSet && st.Bold) || st.FontEastAsia != "宋体" || st.FontSizeHalfPt != "21" || strings.Contains(raw, `w:afterLines="50"`) {
				t.Errorf("acknowledgements style regression: bold=%v font=%s sz=%s rawHasAfterLines50=%v", st.Bold, st.FontEastAsia, st.FontSizeHalfPt, strings.Contains(raw, `w:afterLines="50"`))
			}
		case strings.HasPrefix(plain, "摘要：目的"):
			checkedAbsCN = true
			if st.FontEastAsia != "宋体" && !strings.Contains(raw, "宋体") {
				t.Errorf("abstract_body did not switch to 宋体: %+v", st)
			}
			if !strings.Contains(raw, `黑体`) || !strings.Contains(raw, `w:val="30"`) {
				t.Errorf("abstract_cn label 摘要： missing 黑体 小三(30): %s", raw)
			}
		case plain == "参考文献":
			if strings.Contains(raw, `w:before="312"`) {
				t.Errorf("references_title still carries stray before=312: %s", raw)
			}
		case strings.HasPrefix(plain, "[1] "):
			if strings.Contains(raw, `w:afterLines="20"`) || st.FontSizeHalfPt != "21" {
				t.Errorf("references item style regression: sz=%s hasAfterLines20=%v", st.FontSizeHalfPt, strings.Contains(raw, `w:afterLines="20"`))
			}
		case strings.HasPrefix(plain, "表4.1 "):
			if st.Alignment != "center" || st.FontSizeHalfPt != "21" {
				t.Errorf("表4.1 caption style regression: align=%s sz=%s", st.Alignment, st.FontSizeHalfPt)
			}
		case strings.HasPrefix(plain, "Abstract: Objective"):
			checkedAbsEN = true
			if st.FontASCII != "Times New Roman" {
				t.Errorf("abstract_en_body FontASCII = %q, want Times New Roman", st.FontASCII)
			}
		}
	}
	if !checkedBody || !checkedAck || !checkedAbsCN || !checkedAbsEN {
		t.Errorf("missing style checks: body=%v ack=%v absCN=%v absEN=%v", checkedBody, checkedAck, checkedAbsCN, checkedAbsEN)
	}

	// 5. 本地 LibreOffice 实测渲染：零 引用源未找到、零空白页
	if hasLocalLibreOfficeBinary() {
		artifact, renderErr := (renderverify.LibreOfficeRenderer{}).RenderPDF(ctx, view.DownloadPath, t.TempDir())
		if renderErr != nil {
			t.Fatalf("LibreOffice RenderPDF failed: %v", renderErr)
		}
		pyScript := `
import pymupdf as fitz, json
doc = fitz.open(r'''` + artifact.Path + `''')
blanks, ref_errors = [], 0
toc_page_has_entries, toc_footer_has_page_num, toc_footer_text = False, False, ""
flow_top_page, flow_bottom_page = -1, -1
for i, p in enumerate(doc):
    txt = p.get_text()
    compact = ''.join(txt.split())
    if '引用源未找到' in txt:
        ref_errors += 1
    mid = [b[4].strip() for b in p.get_text('blocks') if 80 <= b[1] <= p.rect.height - 55 and b[4].strip()]
    if not mid:
        blanks.append(i + 1)
    mid_compact = ''.join(mid).replace(' ', '').replace('\n', '')
    if '目录' in mid_compact and ('1绪论' in mid_compact or '研究目的' in mid_compact):
        toc_page_has_entries = True
        foot_blocks = [(round(b[1], 1), b[4].strip()) for b in p.get_text('blocks') if b[1] > p.rect.height - 60 and b[4].strip()]
        toc_footer_text = repr(foot_blocks)
        if any(any(ch.isdigit() or ch in 'IVXLCDMivxlcdm' for ch in t) for _, t in foot_blocks):
            toc_footer_has_page_num = True
    if '查阅文献' in mid_compact and '设计调查问卷' in mid_compact:
        flow_top_page = i + 1
    if '结果讨论' in mid_compact and '发放和回收问卷' in mid_compact:
        flow_bottom_page = i + 1
res = {
    "pages": len(doc),
    "blanks": blanks,
    "ref_errors": ref_errors,
    "toc_page_has_entries": toc_page_has_entries,
    "toc_footer_has_page_num": toc_footer_has_page_num,
    "toc_footer_text": toc_footer_text,
    "flow_top_page": flow_top_page,
    "flow_bottom_page": flow_bottom_page,
}
doc.close()
print(json.dumps(res))
`
		pyBin := strings.TrimSpace(os.Getenv("PDF_TEXT_PYTHON"))
		if pyBin == "" {
			if p, lookErr := exec.LookPath("python3"); lookErr == nil {
				pyBin = p
			} else if p, lookErr := exec.LookPath("python"); lookErr == nil {
				pyBin = p
			}
		}
		if pyBin == "" {
			t.Fatalf("no python3/python executable found for PyMuPDF render audit")
		}
		var stdoutBuf, stderrBuf bytes.Buffer
		cmd := exec.Command(pyBin, "-c", pyScript)
		cmd.Stdout = &stdoutBuf
		cmd.Stderr = &stderrBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("render audit failed (%s): %v (stderr=%s stdout=%s)", pyBin, err, stderrBuf.String(), stdoutBuf.String())
		}
		out := stdoutBuf.Bytes()
		var rr struct {
			Pages               int   `json:"pages"`
			Blanks              []int `json:"blanks"`
			RefErrors           int   `json:"ref_errors"`
			TOCPageHasEntries   bool  `json:"toc_page_has_entries"`
			TOCFooterHasPageNum bool  `json:"toc_footer_has_page_num"`
			FlowTopPage         int   `json:"flow_top_page"`
			FlowBottomPage      int   `json:"flow_bottom_page"`
		}
		if err := json.Unmarshal(out, &rr); err != nil {
			t.Fatalf("decode render audit %q: %v", string(out), err)
		}
		t.Logf("LibreOffice render audit: %+v", rr)
		if rr.RefErrors != 0 {
			t.Errorf("rendered PDF has %d STYLEREF errors", rr.RefErrors)
		}
		if len(rr.Blanks) != 0 {
			t.Errorf("rendered PDF has blank pages: %v", rr.Blanks)
		}
		if !rr.TOCPageHasEntries {
			t.Errorf("rendered TOC title is isolated or missing TOC entries on the same page")
		}
		if rr.TOCFooterHasPageNum {
			t.Errorf("rendered TOC footer still displays a page number")
		}
		if rr.FlowTopPage <= 0 || rr.FlowTopPage != rr.FlowBottomPage {
			t.Errorf("rendered flowchart split or missing across pages: top=%d bottom=%d", rr.FlowTopPage, rr.FlowBottomPage)
		}
		var jobRow model.PaperWorkflowJob
		if err := db.Where("id = ?", created.ID).First(&jobRow).Error; err != nil {
			t.Fatalf("load persisted workflow job: %v", err)
		}
		var vr verify.Result
		if err := json.Unmarshal([]byte(jobRow.VerifyResultJSON), &vr); err != nil {
			t.Fatalf("decode persisted verify_result_json: %v", err)
		}
		if vr.RenderResult == nil || vr.RenderResult.LayoutAudit == nil {
			t.Errorf("expected online render layout gate audit persisted in verify_result_json")
		} else {
			t.Logf("persisted LayoutAudit: extractor=%s pages=%d passed=%v defects=%d",
				vr.RenderResult.LayoutAudit.Extractor,
				vr.RenderResult.LayoutAudit.PageCount,
				vr.RenderResult.LayoutAudit.Passed,
				len(vr.RenderResult.LayoutAudit.Defects),
			)
			if !vr.RenderResult.LayoutAudit.Passed || len(vr.RenderResult.LayoutAudit.Defects) != 0 {
				t.Errorf("expected online LayoutAudit to pass with 0 defects, got %+v", vr.RenderResult.LayoutAudit)
			}
		}
	}
}

func TestProductionRunJob_CQIE_UserDocxPassesStructurePreservation(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow real-document diagnostic test in -short mode")
	}
	t.Setenv("DEEPSEEK_ENABLED", "false")
	repoRoot := filepath.Join("..", "..")
	userDocx := filepath.Join(repoRoot, "uploads", "user.docx")
	cqTpl := filepath.Join(repoRoot, "uploads", "cq", "template.docx")
	if _, err := os.Stat(userDocx); err != nil {
		t.Skipf("uploads/user.docx unavailable: %v", err)
	}
	if _, err := os.Stat(cqTpl); err != nil {
		t.Skipf("uploads/cq/template.docx unavailable: %v", err)
	}

	db := openPaperWorkflowServiceTestDB(t)
	tmpDir := t.TempDir()
	tplID := seedProductionFormatTemplate(t, db, "CQIE", "重庆工程学院本科毕业论文模板", "2026", cqTpl)
	svc := NewPaperWorkflowServiceWithOutputRoot(db, filepath.Join(tmpDir, "outputs"))
	userID := uuid.New()
	ctx := context.Background()

	created, err := svc.CreatePaperJob(ctx, CreatePaperJobInput{
		UserID:           userID,
		FormatTemplateID: tplID,
		Title:            "社区2型糖尿病患者疾病知识认知现状及影响因素分析",
		FilePath:         userDocx,
		FileName:         "user.docx",
		FileSize:         1024,
		FileType:         "docx",
	})
	if err != nil {
		t.Fatalf("CreatePaperJob() error = %v", err)
	}

	view, err := svc.RunJob(ctx, created.ID.String(), userID)
	if err != nil {
		t.Fatalf("RunJob(CQIE) failed (expected PAGE consolidation to pass structure preservation): %v", err)
	}
	if view.Status == string(workflow.StatusFailed) || !view.DownloadReady {
		t.Fatalf("RunJob(CQIE) status=%q ready=%v err=%q", view.Status, view.DownloadReady, view.ErrorMessage)
	}
	slots, err := templateprofile.ReadHeaderFooterSlots(view.DownloadPath)
	if err != nil {
		t.Fatal(err)
	}
	sawDynHdr := false
	for _, s := range slots {
		if s.Kind == "header" && strings.Contains(s.Rule.Text, "重庆工程学院本科生毕业设计（论文）") {
			sawDynHdr = true
			break
		}
	}
	if !sawDynHdr {
		t.Errorf("expected CQIE dynamic chapter header in output, got slots=%+v", slots)
	}

	var jobRow model.PaperWorkflowJob
	if err := db.Where("id = ?", created.ID).First(&jobRow).Error; err != nil {
		t.Fatalf("load persisted CQIE workflow job: %v", err)
	}
	var vr verify.Result
	if err := json.Unmarshal([]byte(jobRow.VerifyResultJSON), &vr); err != nil {
		t.Fatalf("decode persisted CQIE verify_result_json: %v", err)
	}
	for _, iss := range vr.RepairableIssues {
		if iss.Kind == "bookmark_pair_missing" || iss.Kind == "table_cell_style_mismatch" {
			t.Errorf("CQIE unexpected repairable issue after R41 fix: kind=%s msg=%s", iss.Kind, iss.Message)
		}
	}
	if hasLocalLibreOfficeBinary() {
		if vr.RenderResult == nil || vr.RenderResult.LayoutAudit == nil {
			t.Errorf("expected CQIE online render layout gate audit persisted in verify_result_json")
		} else {
			t.Logf("CQIE persisted LayoutAudit: extractor=%s pages=%d passed=%v defects=%d",
				vr.RenderResult.LayoutAudit.Extractor,
				vr.RenderResult.LayoutAudit.PageCount,
				vr.RenderResult.LayoutAudit.Passed,
				len(vr.RenderResult.LayoutAudit.Defects),
			)
			if !vr.RenderResult.LayoutAudit.Passed || len(vr.RenderResult.LayoutAudit.Defects) != 0 {
				t.Errorf("expected CQIE online LayoutAudit to pass with 0 defects, got %+v", vr.RenderResult.LayoutAudit)
			}
		}
	}
}
