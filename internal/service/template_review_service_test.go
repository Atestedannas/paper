package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

func TestCollectTemplateReviewItemsAndApplyConfirmedOverrides(t *testing.T) {
	// 构造含缺失(references)、冲突(body.FontSizeHalfPt)和低置信(heading_2)的提取档案
	profile := &templateprofile.Profile{
		Confidence: 0.72,
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				FontEastAsia:   "宋体",
				FontSizeHalfPt: "24",
				ReviewRequired: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontEastAsia":   {Value: "宋体", State: "resolved", Source: "explicit_requirement: 宋体"},
					"FontSizeHalfPt": {Value: "24", State: "conflict", Source: "conflict_between_samples"},
				},
				Sources: []templateprofile.StyleSource{
					{Part: "word/document.xml", Text: "示例1", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontSizeHalfPt": {Value: "21"}}},
					{Part: "word/document.xml", Text: "示例2", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"FontSizeHalfPt": {Value: "24"}}},
				},
			},
			"heading_2": {
				FontEastAsia:   "黑体",
				FontSizeHalfPt: "28",
				Confidence:     0.65,
			},
		},
	}

	items := CollectTemplateReviewItems(profile)
	var hasConflict, hasMissingRef, hasLowConf bool
	for _, item := range items {
		if item.Key == "body" && item.Field == "FontSizeHalfPt" && item.Status == "conflict" {
			hasConflict = true
		}
		if item.Key == "references" && item.Status == "missing" {
			hasMissingRef = true
		}
		if item.Key == "heading_2" && item.Status == "low_confidence" {
			hasLowConf = true
		}
	}
	if !hasConflict || !hasMissingRef || !hasLowConf {
		t.Fatalf("expected conflict, missing, low_confidence review items; got=%+v", items)
	}

	// 用户审订确认 body=24 + references 规则 + TableStyle="three-line"
	userID := uuid.New()
	overrides := mergeConfirmedOverrides(storedConfirmedTemplateOverrides{}, false, ConfirmTemplateProfileInput{
		UserID: userID,
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				FontSizeHalfPt: "24",
				FontASCII:      "Times New Roman",
			},
			"references": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "21",
				Line:           "300",
				LineRule:       "auto",
			},
		},
		RulePack: &templateprofile.RulePack{
			TableStyle:    "three-line",
			PageNumbering: "front_roman_body_arabic_center",
		},
	})
	encoded, err := encodeFormatRulesWithOverrides(`{"legacy":true}`, overrides)
	if err != nil {
		t.Fatal(err)
	}
	if !applyConfirmedTemplateOverridesToProfile(encoded, profile) {
		t.Fatal("expected confirmed overrides to apply")
	}
	bodyRule := profile.Styles["body"]
	if bodyRule.ReviewRequired {
		t.Errorf("expected body ReviewRequired cleared after confirmation")
	}
	if !templateprofile.IsAuthoritativeRequirement(bodyRule.PropertyEvidence["FontSizeHalfPt"]) {
		t.Errorf("expected user_reviewed_requirement to be authoritative, got %+v", bodyRule.PropertyEvidence["FontSizeHalfPt"])
	}
	if profile.RulePack.TableStyle != "three-line" || profile.RulePack.PageNumbering != "front_roman_body_arabic_center" {
		t.Errorf("unexpected rulepack after confirmation: %+v", profile.RulePack)
	}
}

func TestBuildTemplateReviewSummary(t *testing.T) {
	tplID := uuid.New()
	profile := &templateprofile.Profile{
		Confidence: 0.72,
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				FontEastAsia:   "宋体",
				FontSizeHalfPt: "24",
				ReviewRequired: true,
				PropertyEvidence: map[string]templateprofile.PropertyEvidence{
					"FontSizeHalfPt": {Value: "24", State: "conflict", Source: "conflict_between_samples"},
				},
			},
			"heading_2": {
				FontEastAsia:   "黑体",
				FontSizeHalfPt: "28",
				Confidence:     0.65,
			},
		},
	}
	summary := BuildTemplateReviewSummary(tplID, profile)
	if summary.TemplateID != tplID || !summary.NeedsReview {
		t.Fatalf("unexpected summary header: %+v", summary)
	}
	if summary.MissingCount == 0 || summary.ConflictCount == 0 || summary.LowConfidenceCount == 0 {
		t.Fatalf("expected non-zero missing/conflict/low_confidence counts, got %+v", summary)
	}
	wantEndpoint := "/api/v2/paper/templates/" + tplID.String() + "/profile"
	if summary.ReviewEndpoint != wantEndpoint {
		t.Fatalf("ReviewEndpoint = %q, want %q", summary.ReviewEndpoint, wantEndpoint)
	}
}

func TestConfirmTemplateProfilePermissions(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE universities (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, abbr TEXT, description TEXT, color TEXT, tags TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (id TEXT PRIMARY KEY, owner_user_id TEXT, template_id TEXT, name TEXT, university_id INTEGER, document_type TEXT, subject TEXT, file_path TEXT, source TEXT, version TEXT, is_public INTEGER, is_active INTEGER, format_rules TEXT, parsed_from_paper_id TEXT, parse_confidence REAL, usage_count INTEGER, success_rate REAL, golden_template_path TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'测试大学','TEST','描述','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("uploads", 0755); err != nil {
		t.Fatal(err)
	}
	tplPath := filepath.Join("uploads", "review_tpl.docx")
	if err := writeMinimalReviewTemplateDOCX(tplPath); err != nil {
		t.Fatal(err)
	}

	publicID := uuid.New()
	privateID := uuid.New()
	ownerID := uuid.New()
	otherID := uuid.New()

	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,golden_template_path,version) VALUES (?,NULL,'pub-svc-001','公开模板',1,'本科论文','综合',1,1,'{}',?,?,'1.0')`,
		publicID.String(), tplPath, tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,golden_template_path,version) VALUES (?,?,'priv-svc-001','私有模板',1,'本科论文','综合',0,1,'{}',?,?,'1.0')`,
		privateID.String(), ownerID.String(), tplPath, tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewPaperWorkflowService(db)
	ctx := context.Background()

	cases := []struct {
		name      string
		input     ConfirmTemplateProfileInput
		wantErr   error
		wantSaved bool
	}{
		{
			name: "admin confirms public template",
			input: ConfirmTemplateProfileInput{
				TemplateID: publicID.String(),
				UserID:     otherID,
				IsAdmin:    true,
				Note:       "admin ok",
			},
			wantSaved: true,
		},
		{
			name: "non-admin rejected for public template",
			input: ConfirmTemplateProfileInput{
				TemplateID: publicID.String(),
				UserID:     otherID,
				IsAdmin:    false,
				Note:       "user forbidden",
			},
			wantErr: ErrTemplateConfirmForbidden,
		},
		{
			name: "owner confirms own private template",
			input: ConfirmTemplateProfileInput{
				TemplateID: privateID.String(),
				UserID:     ownerID,
				IsAdmin:    false,
				Note:       "owner ok",
			},
			wantSaved: true,
		},
		{
			name: "other user gets record not found on private template",
			input: ConfirmTemplateProfileInput{
				TemplateID: privateID.String(),
				UserID:     otherID,
				IsAdmin:    false,
			},
			wantErr: gorm.ErrRecordNotFound,
		},
		{
			name: "admin cannot access other user private template",
			input: ConfirmTemplateProfileInput{
				TemplateID: privateID.String(),
				UserID:     otherID,
				IsAdmin:    true,
			},
			wantErr: gorm.ErrRecordNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view, err := svc.ConfirmTemplateProfile(ctx, tc.input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ConfirmTemplateProfile err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ConfirmTemplateProfile unexpected err: %v", err)
			}
			if view == nil || view.HasConfirmedOverrides != tc.wantSaved {
				t.Fatalf("HasConfirmedOverrides = %v, want %t", view, tc.wantSaved)
			}
		})
	}
}

func writeMinimalReviewTemplateDOCX(path string) error {
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	parts := [][2]string{
		{"[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>正文宋体小四号</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`},
		{"word/_rels/document.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`},
	}
	for _, part := range parts {
		f, err := w.Create(part[0])
		if err != nil {
			return err
		}
		if _, err := f.Write([]byte(part[1])); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, data.Bytes(), 0644)
}

func TestNormalizeConfirmedStyleRuleBooleanEvidence(t *testing.T) {
	base := templateprofile.StyleRule{
		FontEastAsia:   "宋体",
		FontSizeHalfPt: "24",
		Bold:           true,
		BoldSet:        true,
		Italic:         true,
		ItalicSet:      true,
		PropertyEvidence: map[string]templateprofile.PropertyEvidence{
			"FontEastAsia": {Value: "宋体", State: "resolved", Source: "explicit_requirement: 宋体"},
			"Bold":         {Value: "true", State: "conflict", Source: "conflict_between_samples"},
			"Italic":       {Value: "true", State: "conflict", Source: "conflict_between_samples"},
		},
	}

	// 1. 显式传入 bold=false, bold_set=true 与 italic=false, italic_set=true 与 keep_next=false, keep_next_set=true
	updated := normalizeConfirmedStyleRule(base, templateprofile.StyleRule{
		Bold:        false,
		BoldSet:     true,
		Italic:      false,
		ItalicSet:   true,
		KeepNext:    false,
		KeepNextSet: true,
	})
	if updated.Bold || !updated.BoldSet {
		t.Fatalf("expected Bold=false BoldSet=true, got Bold=%t BoldSet=%t", updated.Bold, updated.BoldSet)
	}
	if updated.Italic || !updated.ItalicSet {
		t.Fatalf("expected Italic=false ItalicSet=true, got Italic=%t ItalicSet=%t", updated.Italic, updated.ItalicSet)
	}
	if updated.KeepNext || !updated.KeepNextSet {
		t.Fatalf("expected KeepNext=false KeepNextSet=true, got KeepNext=%t KeepNextSet=%t", updated.KeepNext, updated.KeepNextSet)
	}
	if got := updated.PropertyEvidence["Bold"]; got.Value != "false" || got.State != "resolved" || got.Source != "user_reviewed_requirement:user_confirmed" {
		t.Fatalf("unexpected PropertyEvidence[Bold] = %+v", got)
	}
	if got := updated.PropertyEvidence["Italic"]; got.Value != "false" || got.State != "resolved" || got.Source != "user_reviewed_requirement:user_confirmed" {
		t.Fatalf("unexpected PropertyEvidence[Italic] = %+v", got)
	}
	if got := updated.PropertyEvidence["KeepNext"]; got.Value != "false" || got.State != "resolved" || got.Source != "user_reviewed_requirement:user_confirmed" {
		t.Fatalf("unexpected PropertyEvidence[KeepNext] = %+v", got)
	}
	if updated.BoldEvidence != "user_reviewed_requirement:user_confirmed" || updated.ItalicEvidence != "user_reviewed_requirement:user_confirmed" {
		t.Fatalf("unexpected BoldEvidence=%q ItalicEvidence=%q", updated.BoldEvidence, updated.ItalicEvidence)
	}
	if got := updated.PropertyEvidence["FontEastAsia"]; got.Value != "宋体" {
		t.Fatalf("unrelated PropertyEvidence[FontEastAsia] mutated: %+v", got)
	}

	// 2. 未置位 bold_set=false / italic_set=false 时，保留既有 true
	preserved := normalizeConfirmedStyleRule(base, templateprofile.StyleRule{
		FontSizeHalfPt: "28",
	})
	if !preserved.Bold || !preserved.BoldSet || !preserved.Italic || !preserved.ItalicSet {
		t.Fatalf("expected existing Bold/Italic preserved when *Set=false, got Bold=%t(%t) Italic=%t(%t)",
			preserved.Bold, preserved.BoldSet, preserved.Italic, preserved.ItalicSet)
	}
}

func TestRunJobConsumesConfirmedTemplateOverrides(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DEEPSEEK_ENABLED", "false")
	t.Setenv("OCR_ENABLED", "false")
	t.Setenv("PYTHON_SERVICE_URL", "")

	db := openPaperWorkflowServiceTestDB(t)
	if err := db.Exec(`CREATE TABLE universities (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, abbr TEXT, description TEXT, color TEXT, tags TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (id TEXT PRIMARY KEY, owner_user_id TEXT, template_id TEXT, name TEXT, university_id INTEGER, document_type TEXT, subject TEXT, file_path TEXT, source TEXT, version TEXT, is_public INTEGER, is_active INTEGER, format_rules TEXT, parsed_from_paper_id TEXT, parse_confidence REAL, usage_count INTEGER, success_rate REAL, golden_template_path TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'测试大学','TEST','描述','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("uploads", 0755); err != nil {
		t.Fatal(err)
	}

	// 模板 DOCX 仅含宋体 24（小四），未包含仿宋 30（小三）
	tplPath := filepath.Join("uploads", "confirm_run_tpl.docx")
	if err := writeMinimalReviewTemplateDOCX(tplPath); err != nil {
		t.Fatal(err)
	}
	paperPath := filepath.Join("uploads", "student_paper.docx")
	writeWorkflowDocxParagraphs(t, paperPath, []string{
		"1 绪论",
		"这是用于验证用户确认的模板覆盖规则在 RunJob 中真实生效的正文测试段落内容，长度足够被识别为正文段落。",
	})

	tplUUID := uuid.New()
	adminID := uuid.New()
	studentID := uuid.New()
	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,version) VALUES (?,NULL,'pub-confirm-run','测试模板',1,'本科论文','综合',1,1,'{}',?,'1.0')`,
		tplUUID.String(), tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewPaperWorkflowService(db)
	ctx := context.Background()

	// 1. 管理员先确认覆盖 body 样式为 仿宋 + 30 半磅 + bold=false
	confirmView, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplUUID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				FontEastAsia:   "仿宋",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "30",
				Bold:           false,
				BoldSet:        true,
			},
		},
		Note: "override body font to FangSong 15pt",
	})
	if err != nil {
		t.Fatalf("ConfirmTemplateProfile: %v", err)
	}
	if !confirmView.HasConfirmedOverrides {
		t.Fatal("expected HasConfirmedOverrides=true")
	}

	// 2. 学生创建任务并运行 RunJob
	created, err := svc.CreatePaperJob(ctx, CreatePaperJobInput{
		UserID:           studentID,
		FormatTemplateID: tplUUID,
		Title:            "确认规则闭环测试论文",
		FilePath:         paperPath,
		FileName:         "student_paper.docx",
		FileSize:         1024,
		FileType:         "docx",
	})
	if err != nil {
		t.Fatalf("CreatePaperJob: %v", err)
	}

	runView, err := svc.RunJob(ctx, created.ID.String(), studentID)
	if err != nil {
		t.Fatalf("RunJob: %v", err)
	}
	if strings.TrimSpace(runView.DownloadPath) == "" {
		t.Fatal("expected non-empty DownloadPath after RunJob")
	}

	// 3. 验证生成的 DOCX (word/document.xml / word/styles.xml) 真实应用了 仿宋 与 w:val="30"
	pkg, err := ooxmlpkg.Open(runView.DownloadPath)
	if err != nil {
		t.Fatalf("open output docx %s: %v", runView.DownloadPath, err)
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("output docx missing word/document.xml")
	}
	stylesBytes, _ := pkg.Get("word/styles.xml")
	combinedXML := string(docBytes) + "\n" + string(stylesBytes)
	if !strings.Contains(combinedXML, "仿宋") {
		t.Fatalf("expected output DOCX to contain confirmed font 仿宋, document.xml=%s", string(docBytes))
	}
	if !strings.Contains(combinedXML, `w:val="30"`) {
		t.Fatalf("expected output DOCX to contain confirmed size w:val=\"30\", document.xml=%s", string(docBytes))
	}

	// 4. 验证持久化规则摘要与 rule_audit 中的 confirmed=true 和覆盖规则一致
	jobRecord := loadWorkflowJob(t, db, created.ID)
	var verifyResult verify.Result
	if err := json.Unmarshal([]byte(jobRecord.VerifyResultJSON), &verifyResult); err != nil {
		t.Fatalf("unmarshal VerifyResultJSON: %v", err)
	}
	var audit struct {
		Rules struct {
			Confirmed bool                                 `json:"confirmed"`
			Styles    map[string]templateprofile.StyleRule `json:"styles"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(verifyResult.RuleAudit, &audit); err != nil {
		t.Fatalf("unmarshal RuleAudit: %v; raw=%s", err, string(verifyResult.RuleAudit))
	}
	if !audit.Rules.Confirmed {
		t.Fatalf("expected audit.rules.confirmed=true, got false")
	}
	if body := audit.Rules.Styles["body"]; body.FontEastAsia != "仿宋" || body.FontSizeHalfPt != "30" {
		t.Fatalf("unexpected audit body rule = %+v, want FontEastAsia=仿宋 FontSizeHalfPt=30", body)
	}

	// 5. 安全降级：删除 format_templates 记录后，新建同类任务（直接写 DB 模拟）RunJob 仍不崩溃
	var compiled model.CompiledTemplate
	if err := db.First(&compiled, "id = ?", created.CompiledTemplateID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DELETE FROM format_templates WHERE id = ?`, tplUUID.String()).Error; err != nil {
		t.Fatal(err)
	}
	fallbackPaperPath := filepath.Join("uploads", "student_paper_fallback.docx")
	if err := copyFile(paperPath, fallbackPaperPath); err != nil {
		t.Fatal(err)
	}
	fallbackPaperID := uuid.New()
	fallbackJobID := uuid.New()
	if err := db.Create(&model.Paper{
		ID:                    fallbackPaperID,
		UserID:                studentID,
		Title:                 "降级测试",
		FilePath:              fallbackPaperPath,
		FileName:              "student_paper_fallback.docx",
		FileSize:              1024,
		FileType:              "docx",
		ParsedInfo:            "{}",
		AutoDetectedTemplates: "[]",
		Status:                "uploaded",
		SelectedTemplateID:    &tplUUID,
		LatestJobID:           &fallbackJobID,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.PaperWorkflowJob{
		ID:                 fallbackJobID,
		PaperID:            fallbackPaperID,
		UserID:             studentID,
		CompiledTemplateID: compiled.ID,
		Status:             "uploaded",
		Stage:              "queued",
		VerifyResultJSON:   "{}",
		ResultSummaryJSON:  "{}",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunJob(ctx, fallbackJobID.String(), studentID); err != nil {
		t.Fatalf("RunJob should degrade safely when format_templates record is missing, got err: %v", err)
	}
	_ = io.Discard
}

func TestTemplateProfileReviewViewMarshalJSONExplicitFalseFlags(t *testing.T) {
	view := TemplateProfileReviewView{
		TemplateID:   uuid.New(),
		TemplateCode: "tpl-flag-test",
		TemplateName: "布尔置位测试模板",
		Version:      "1.0",
		Confidence:   0.95,
		Profile: &templateprofile.Profile{
			Version: templateprofile.Version,
			Styles: map[string]templateprofile.StyleRule{
				"heading_1": {
					Label:           "一级标题",
					Bold:            false,
					BoldSet:         true,
					Italic:          false,
					ItalicSet:       true,
					KeepNext:        false,
					KeepNextSet:     true,
					KeepLines:       false,
					KeepLinesSet:    true,
					WidowControl:    false,
					WidowControlSet: true,
				},
				"body": {
					Label:           "正文",
					Bold:            false,
					BoldSet:         false,
					Italic:          false,
					ItalicSet:       false,
					KeepNext:        false,
					KeepNextSet:     false,
					KeepLines:       false,
					KeepLinesSet:    false,
					WidowControl:    false,
					WidowControlSet: false,
				},
				"heading_2": {
					Label:   "二级标题",
					Bold:    true,
					BoldSet: true,
				},
			},
			SectionFormats: templateprofile.SectionFormatMap{
				"abstract_cn": {
					Label:   "中文摘要",
					Bold:    false,
					BoldSet: true,
				},
				"appendix": {
					Label:   "附录",
					Bold:    false,
					BoldSet: false,
				},
			},
		},
		ReviewItems: []TemplateReviewItem{},
	}

	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("json.Marshal(view): %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(raw): %v", err)
	}
	profileObj, ok := decoded["profile"].(map[string]any)
	if !ok {
		t.Fatalf("missing profile object in %s", string(raw))
	}
	stylesObj, ok := profileObj["styles"].(map[string]any)
	if !ok {
		t.Fatalf("missing styles object in %s", string(raw))
	}

	h1, ok := stylesObj["heading_1"].(map[string]any)
	if !ok {
		t.Fatalf("missing heading_1 in %s", string(raw))
	}
	for _, flag := range []string{"bold", "italic", "keep_next", "keep_lines", "widow_control"} {
		val, exists := h1[flag]
		if !exists {
			t.Fatalf("heading_1 missing explicit false key %q: %v", flag, h1)
		}
		boolVal, isBool := val.(bool)
		if !isBool || boolVal {
			t.Fatalf("heading_1[%q] = %#v, want false", flag, val)
		}
	}

	body, ok := stylesObj["body"].(map[string]any)
	if !ok {
		t.Fatalf("missing body in %s", string(raw))
	}
	for _, flag := range []string{"bold", "italic", "keep_next", "keep_lines", "widow_control"} {
		if _, exists := body[flag]; exists {
			t.Fatalf("body should omit unset false key %q: %v", flag, body)
		}
	}

	h2, ok := stylesObj["heading_2"].(map[string]any)
	if !ok {
		t.Fatalf("missing heading_2 in %s", string(raw))
	}
	if val, exists := h2["bold"]; !exists || val != true {
		t.Fatalf("heading_2[bold] = %#v (exists=%t), want true", val, exists)
	}

	sectionFormatsObj, ok := profileObj["section_formats"].(map[string]any)
	if !ok {
		t.Fatalf("missing section_formats in %s", string(raw))
	}
	absCN := sectionFormatsObj["abstract_cn"].(map[string]any)
	if val, exists := absCN["bold"]; !exists || val != false {
		t.Fatalf("section_formats.abstract_cn[bold] = %#v (exists=%t), want false", val, exists)
	}
	appendix := sectionFormatsObj["appendix"].(map[string]any)
	if _, exists := appendix["bold"]; exists {
		t.Fatalf("section_formats.appendix should omit unset bold: %v", appendix)
	}
}

func TestConfirmTemplateProfileIncrementalMergeAndBlindReviewRevert(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE universities (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, abbr TEXT, description TEXT, color TEXT, tags TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (id TEXT PRIMARY KEY, owner_user_id TEXT, template_id TEXT, name TEXT, university_id INTEGER, document_type TEXT, subject TEXT, file_path TEXT, source TEXT, version TEXT, is_public INTEGER, is_active INTEGER, format_rules TEXT, parsed_from_paper_id TEXT, parse_confidence REAL, usage_count INTEGER, success_rate REAL, golden_template_path TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'测试大学','TEST','描述','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("uploads", 0755); err != nil {
		t.Fatal(err)
	}
	tplPath := filepath.Join("uploads", "merge_tpl.docx")
	if err := writeMinimalReviewTemplateDOCX(tplPath); err != nil {
		t.Fatal(err)
	}

	tplID := uuid.New()
	adminID := uuid.New()
	corruptLegacy := `{"legacy_key":123`
	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,version) VALUES (?,NULL,'merge-tpl-001','增量合并模板',1,'本科论文','综合',1,1,?,?,'1.0')`,
		tplID.String(), corruptLegacy, tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewPaperWorkflowService(db)
	ctx := context.Background()

	// Round 1: 设置 PageSetup Top/Left, RulePack TableStyle/BlindReview=true, Section BlankParagraphsBefore=2
	r1, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		PageSetup: &templateprofile.PageSetupRule{
			MarginTopTwips:  "1418",
			MarginLeftTwips: "1701",
		},
		RulePack: &templateprofile.RulePack{
			TableStyle:     "three-line",
			BlindReview:    true,
			BlindReviewSet: true,
		},
		Sections: map[string]templateprofile.SectionRule{
			"body_start": {
				Label:                    "正文起始",
				PageBreakBefore:          true,
				PageBreakBeforeSet:       true,
				BlankParagraphsBefore:    2,
				BlankParagraphsBeforeSet: true,
			},
		},
	})
	if err != nil {
		t.Fatalf("Round 1 ConfirmTemplateProfile: %v", err)
	}
	if !r1.Profile.RulePack.BlindReview || r1.Profile.Sections["body_start"].BlankParagraphsBefore != 2 {
		t.Fatalf("Round 1 unexpected state: rule_pack=%+v body_start=%+v", r1.Profile.RulePack, r1.Profile.Sections["body_start"])
	}

	// 验证损坏的 { 开头的历史 format_rules 被保留到 legacy_format_rules
	var savedRules string
	if err := db.Raw(`SELECT format_rules FROM format_templates WHERE id = ?`, tplID.String()).Scan(&savedRules).Error; err != nil {
		t.Fatal(err)
	}
	var savedObj map[string]any
	if err := json.Unmarshal([]byte(savedRules), &savedObj); err != nil {
		t.Fatalf("saved format_rules invalid json: %v", err)
	}
	if savedObj["legacy_format_rules"] != corruptLegacy {
		t.Fatalf("legacy_format_rules = %#v, want %q", savedObj["legacy_format_rules"], corruptLegacy)
	}

	// Round 2: 增量追加 Bottom/PageNumbering，并显式将 BlindReview 置回 false、BlankParagraphsBefore 置回 0
	r2, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		PageSetup: &templateprofile.PageSetupRule{
			MarginBottomTwips: "1418",
		},
		RulePack: &templateprofile.RulePack{
			PageNumbering:  "chinese_page_total",
			BlindReview:    false,
			BlindReviewSet: true,
		},
		Sections: map[string]templateprofile.SectionRule{
			"body_start": {
				BlankParagraphsBefore:    0,
				BlankParagraphsBeforeSet: true,
			},
		},
	})
	if err != nil {
		t.Fatalf("Round 2 ConfirmTemplateProfile: %v", err)
	}
	if r2.Profile.PageSetup.MarginTopTwips != "1418" ||
		r2.Profile.PageSetup.MarginLeftTwips != "1701" ||
		r2.Profile.PageSetup.MarginBottomTwips != "1418" {
		t.Fatalf("Round 2 PageSetup wiped previous fields: %+v", r2.Profile.PageSetup)
	}
	if r2.Profile.RulePack.TableStyle != "three-line" ||
		r2.Profile.RulePack.PageNumbering != "chinese_page_total" ||
		r2.Profile.RulePack.BlindReview {
		t.Fatalf("Round 2 RulePack mismatch: %+v", r2.Profile.RulePack)
	}
	if sec := r2.Profile.Sections["body_start"]; !sec.PageBreakBefore || sec.BlankParagraphsBefore != 0 {
		t.Fatalf("Round 2 SectionRule mismatch: %+v", sec)
	}

	// Round 3: 通过 JSON 兼容路径（不传 blind_review_set，仅传 {"rule_pack":{"blind_review":false}}）也应支持回退
	var jsonInput ConfirmTemplateProfileInput
	if err := json.Unmarshal([]byte(`{"rule_pack":{"blind_review":true}}`), &jsonInput); err != nil {
		t.Fatal(err)
	}
	jsonInput.TemplateID = tplID.String()
	jsonInput.UserID = adminID
	jsonInput.IsAdmin = true
	r3a, err := svc.ConfirmTemplateProfile(ctx, jsonInput)
	if err != nil || !r3a.Profile.RulePack.BlindReview {
		t.Fatalf("Round 3a set blind_review=true failed: err=%v rp=%+v", err, r3a)
	}

	var jsonRevert ConfirmTemplateProfileInput
	if err := json.Unmarshal([]byte(`{"rule_pack":{"blind_review":false}}`), &jsonRevert); err != nil {
		t.Fatal(err)
	}
	jsonRevert.TemplateID = tplID.String()
	jsonRevert.UserID = adminID
	jsonRevert.IsAdmin = true
	r3b, err := svc.ConfirmTemplateProfile(ctx, jsonRevert)
	if err != nil {
		t.Fatalf("Round 3b JSON blind_review=false failed: %v", err)
	}
	if r3b.Profile.RulePack.BlindReview || r3b.Profile.RulePack.TableStyle != "three-line" {
		t.Fatalf("Round 3b expected BlindReview=false and TableStyle preserved, got %+v", r3b.Profile.RulePack)
	}

	// 验证修订记录表插入失败时不再静默吞错
	if err := db.Exec(`CREATE TRIGGER deny_revision_insert BEFORE INSERT ON format_template_rule_revisions BEGIN SELECT RAISE(ABORT, 'simulated revision failure'); END;`).Error; err != nil {
		t.Fatal(err)
	}
	_, revErr := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		Note:       "should fail on revision insert",
	})
	if revErr == nil || !strings.Contains(revErr.Error(), "simulated revision failure") {
		t.Fatalf("expected revision insert error to propagate, got %v", revErr)
	}
}

func TestConfirmTemplateProfileHeaderDisableAndPartialMerge(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE universities (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, abbr TEXT, description TEXT, color TEXT, tags TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_templates (id TEXT PRIMARY KEY, owner_user_id TEXT, template_id TEXT, name TEXT, university_id INTEGER, document_type TEXT, subject TEXT, file_path TEXT, source TEXT, version TEXT, is_public INTEGER, is_active INTEGER, format_rules TEXT, parsed_from_paper_id TEXT, parse_confidence REAL, usage_count INTEGER, success_rate REAL, golden_template_path TEXT, description TEXT, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE format_template_rule_revisions (id TEXT PRIMARY KEY, format_template_id TEXT, format_rules TEXT, template_version TEXT, changed_by TEXT, created_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO universities (id,name,abbr,description,tags) VALUES (1,'测试大学','TEST','描述','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("uploads", 0755); err != nil {
		t.Fatal(err)
	}

	// 构造含页眉（带文本与下边框）与页脚（带 PAGE 域）的 DOCX
	tplPath := filepath.Join("uploads", "hf_tpl.docx")
	var data bytes.Buffer
	zw := zip.NewWriter(&data)
	parts := [][2]string{
		{"[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/><Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:p><w:r><w:t>正文</w:t></w:r></w:p><w:sectPr><w:headerReference w:type="default" r:id="rIdHeader"/><w:footerReference w:type="default" r:id="rIdFooter"/></w:sectPr></w:body></w:document>`},
		{"word/_rels/document.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rIdHeader" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/><Relationship Id="rIdFooter" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/></Relationships>`},
		{"word/header1.xml", `<?xml version="1.0"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:pBdr><w:bottom w:val="double" w:sz="6"/></w:pBdr></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="18"/><w:u w:val="single"/></w:rPr><w:t>测试大学本科毕业论文</w:t></w:r></w:p></w:hdr>`},
		{"word/footer1.xml", `<?xml version="1.0"?><w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:instrText> PAGE </w:instrText></w:r></w:p></w:ftr>`},
	}
	for _, p := range parts {
		f, createErr := zw.Create(p[0])
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := f.Write([]byte(p[1])); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tplPath, data.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	tplID := uuid.New()
	adminID := uuid.New()
	if err := db.Exec(
		`INSERT INTO format_templates (id,owner_user_id,template_id,name,university_id,document_type,subject,is_public,is_active,format_rules,file_path,version) VALUES (?,NULL,'hf-tpl-001','页眉页脚模板',1,'本科论文','综合',1,1,'{}',?,'1.0')`,
		tplID.String(), tplPath,
	).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewPaperWorkflowService(db)
	ctx := context.Background()

	// 1. 仅传部分字段（FontEastAsia="黑体"，未传 Exists/ExistsSet）：不误关 Exists，且保留原提取 Text/HasUnderline
	partialView, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		Header: &templateprofile.HeaderFooterRule{
			FontEastAsia: "黑体",
		},
		Footer: &templateprofile.HeaderFooterRule{
			FontSizeHalfPt: "18",
		},
	})
	if err != nil {
		t.Fatalf("partial ConfirmTemplateProfile: %v", err)
	}
	if !partialView.Profile.Header.Exists ||
		partialView.Profile.Header.FontEastAsia != "黑体" ||
		partialView.Profile.Header.Text != "测试大学本科毕业论文" ||
		!partialView.Profile.Header.HasUnderline ||
		!partialView.Profile.Header.HasDoubleLine {
		t.Fatalf("partial header merge corrupted fields: %+v", partialView.Profile.Header)
	}
	// 1b. 显式使用 HasUnderlineSet=true 关闭 HasUnderline，仍保留 Text/Exists/HasDoubleLine
	clearUnderlineView, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		Header: &templateprofile.HeaderFooterRule{
			HasUnderline:    false,
			HasUnderlineSet: true,
		},
	})
	if err != nil {
		t.Fatalf("clear underline ConfirmTemplateProfile: %v", err)
	}
	if !clearUnderlineView.Profile.Header.Exists ||
		clearUnderlineView.Profile.Header.HasUnderline ||
		!clearUnderlineView.Profile.Header.HasDoubleLine ||
		clearUnderlineView.Profile.Header.Text != "测试大学本科毕业论文" {
		t.Fatalf("clear underline corrupted fields: %+v", clearUnderlineView.Profile.Header)
	}
	if !partialView.Profile.Footer.Exists ||
		!partialView.Profile.Footer.HasPageField ||
		partialView.Profile.Footer.FontSizeHalfPt != "18" {
		t.Fatalf("partial footer merge corrupted fields: %+v", partialView.Profile.Footer)
	}

	// 2. 显式关闭 Header（{"header":{"exists":false}} 或 Exists:false, ExistsSet:true）
	disableView, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		Header: &templateprofile.HeaderFooterRule{
			Exists:    false,
			ExistsSet: true,
		},
	})
	if err != nil {
		t.Fatalf("disable header ConfirmTemplateProfile: %v", err)
	}
	if disableView.Profile.Header.Exists {
		t.Fatalf("expected Header.Exists=false after explicit disable, got %+v", disableView.Profile.Header)
	}
	if !disableView.Profile.Footer.Exists {
		t.Fatalf("footer should remain enabled: %+v", disableView.Profile.Footer)
	}

	// 3. 再次通过不带 exists_set 的 {"header":{"exists":false}}（无其他字段）在重新启用后仍可关闭
	if _, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		Header: &templateprofile.HeaderFooterRule{
			Exists:    true,
			ExistsSet: true,
			Text:      "恢复页眉",
		},
	}); err != nil {
		t.Fatalf("re-enable header: %v", err)
	}
	reDisableView, err := svc.ConfirmTemplateProfile(ctx, ConfirmTemplateProfileInput{
		TemplateID: tplID.String(),
		UserID:     adminID,
		IsAdmin:    true,
		Header: &templateprofile.HeaderFooterRule{
			Exists: false,
		},
	})
	if err != nil {
		t.Fatalf("re-disable header without exists_set: %v", err)
	}
	if reDisableView.Profile.Header.Exists {
		t.Fatalf("expected Header.Exists=false when passing {Exists:false} with no other fields, got %+v", reDisableView.Profile.Header)
	}
}

func TestValidateConfirmTemplateProfileInputAllowsOOXMLStartEndAlignment(t *testing.T) {
	in := ConfirmTemplateProfileInput{
		Styles: map[string]templateprofile.StyleRule{
			"body":      {Alignment: "start"},
			"reference": {Alignment: "end"},
		},
	}
	if err := validateConfirmTemplateProfileInput(in); err != nil {
		t.Fatalf("expected OOXML start/end alignments to be accepted, got %v", err)
	}
	bad := ConfirmTemplateProfileInput{
		Styles: map[string]templateprofile.StyleRule{
			"body": {Alignment: "bogus"},
		},
	}
	if err := validateConfirmTemplateProfileInput(bad); err == nil {
		t.Fatalf("expected bogus alignment to be rejected")
	}
}
