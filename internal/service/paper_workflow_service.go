package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/blockmap"
	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/paperparse"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecompile"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/templateskeleton"
	"github.com/paper-format-checker/backend/internal/core/transplant"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
	"gorm.io/gorm"
)

var (
	ErrInvalidJobID                = errors.New("invalid job id")
	ErrInvalidPaperUpload          = errors.New("invalid paper upload")
	ErrTemplateDOCXMissing         = errors.New("selected template has no readable DOCX file")
	ErrTemplateConfirmForbidden    = errors.New("forbidden to confirm rules for this template")
	ErrInvalidTemplateConfirmRules = errors.New("invalid template confirmation rules")
	ErrServiceUnavailable          = errors.New("paper workflow service unavailable")
	ErrJobNotReadyForConfirm       = errors.New("job is not ready for confirmation")
	ErrWorkflowInputsChanged       = errors.New("workflow source or template binding conflicts; create a new job with the intended files")
)

func workflowVisualSpec(templateID string, profile *templateprofile.Profile) map[string]interface{} {
	rules := make([]interface{}, 0)
	if profile == nil {
		return map[string]interface{}{"specVersion": "1.0", "templateId": templateID, "rules": rules}
	}
	roles := []string{"body", "heading_1", "heading_2", "heading_3", "heading_4"}
	for _, role := range roles {
		style, ok := profile.Styles[role]
		if !ok || style.Alignment != "center" {
			continue
		}
		target := role
		if role == "body" {
			target = "body_paragraph"
		}
		rules = append(rules, map[string]interface{}{
			"ruleId": "workflow-visual-alignment-" + role, "targetRole": target,
			"severity": "error", "property": "visual_horizontal_alignment",
			"expected":     map[string]interface{}{"offsetMm": 0},
			"tolerance":    map[string]interface{}{"offsetMm": 2},
			"verification": []string{"visual"},
		})
	}
	if margins, ok := workflowVisualMargins(profile.PageSetup); ok {
		for _, role := range roles {
			target := role
			if role == "body" {
				target = "body_paragraph"
			}
			rules = append(rules, map[string]interface{}{
				"ruleId": "workflow-content-boundary-" + role, "targetRole": target,
				"severity": "error", "property": "content_overflow",
				"expected":  map[string]interface{}{"marginsMm": margins},
				"tolerance": map[string]interface{}{}, "verification": []string{"visual"},
			})
		}
		for _, role := range []string{"table", "image"} {
			rules = append(rules, map[string]interface{}{
				"ruleId": "workflow-object-boundary-" + role, "targetRole": role,
				"severity": "error", "property": "table_image_boundary",
				"expected":  map[string]interface{}{"marginsMm": margins},
				"tolerance": map[string]interface{}{}, "verification": []string{"visual"},
			})
		}
	}
	if headerFooter, ok := workflowHeaderFooterVisualBounds(profile); ok {
		for role, expected := range headerFooter {
			rules = append(rules, map[string]interface{}{
				"ruleId": "workflow-" + role + "-position", "targetRole": role,
				"severity": "error", "property": "header_footer_position",
				"expected": expected, "tolerance": map[string]interface{}{}, "verification": []string{"visual"},
			})
		}
	}
	for _, captionRule := range []struct {
		role, objectRole, position string
	}{
		{"table_caption", "table", profile.RulePack.TableCaptionPosition},
		{"figure_caption", "image", profile.RulePack.FigureCaptionPosition},
	} {
		if captionRule.position != "above" && captionRule.position != "below" {
			continue
		}
		rules = append(rules, map[string]interface{}{
			"ruleId": "workflow-" + strings.ReplaceAll(captionRule.role, "_", "-") + "-position", "targetRole": captionRule.role,
			"severity": "error", "property": "caption_position",
			"expected":  map[string]interface{}{"position": captionRule.position, "relatedRole": captionRule.objectRole, "maxGapMm": 20, "minHorizontalOverlap": 0.6},
			"tolerance": map[string]interface{}{}, "verification": []string{"visual"},
		})
	}
	return map[string]interface{}{"specVersion": "1.0", "templateId": templateID, "rules": rules}
}

func workflowVisualMargins(page templateprofile.PageSetupRule) (map[string]interface{}, bool) {
	values := []struct {
		name string
		raw  string
	}{{"topMm", page.MarginTopTwips}, {"rightMm", page.MarginRightTwips}, {"bottomMm", page.MarginBottomTwips}, {"leftMm", page.MarginLeftTwips}}
	result := make(map[string]interface{}, len(values))
	for _, value := range values {
		twips, err := strconv.ParseFloat(strings.TrimSpace(value.raw), 64)
		if err != nil || twips <= 0 {
			return nil, false
		}
		result[value.name] = twips * 25.4 / 1440
	}
	return result, true
}

func workflowHeaderFooterVisualBounds(profile *templateprofile.Profile) (map[string]map[string]interface{}, bool) {
	if profile == nil {
		return nil, false
	}
	pageHeight, heightErr := strconv.ParseFloat(strings.TrimSpace(profile.PageSetup.PageHeightTwips), 64)
	header, headerErr := strconv.ParseFloat(strings.TrimSpace(profile.PageSetup.HeaderMarginTwips), 64)
	footer, footerErr := strconv.ParseFloat(strings.TrimSpace(profile.PageSetup.FooterMarginTwips), 64)
	if heightErr != nil || headerErr != nil || footerErr != nil || pageHeight <= 0 || header <= 0 || footer <= 0 {
		return nil, false
	}
	const twipToMM = 25.4 / 1440
	result := map[string]map[string]interface{}{}
	// A glyph's bounding box legitimately extends several millimetres from its
	// Word header/footer anchor. These bounds catch intrusion into the body,
	// not harmless renderer baseline differences.
	if profile.Header.Exists {
		result["header"] = map[string]interface{}{"maxBottomMm": header*twipToMM + 6}
	}
	if profile.Footer.Exists {
		result["footer"] = map[string]interface{}{"minTopMm": (pageHeight-footer)*twipToMM - 6}
	}
	return result, len(result) > 0
}

const defaultWorkflowOutputRoot = "uploads/workflow_outputs"
const defaultCQRWSTTemplatePath = "uploads/template.docx"
const cqrwstTemplatePathEnv = "CQRWST_TEMPLATE_PATH"
const cqrwstTemplateTransplantEnabledEnv = "CQRWST_TEMPLATE_TRANSPLANT_ENABLED"
const defaultPythonVisualTimeout = 15 * time.Minute

var renderedChineseTotalFooterPattern = regexp.MustCompile(`第(\d+)页共(\d+)页`)
var totalPagesFieldBlockPattern = regexp.MustCompile(`(?s)<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:fldChar\b[^>]*w:fldCharType="begin"[^>]*/></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:instrText\b[^>]*>\s*(?:NUMPAGES|SECTIONPAGES)\b.*?</w:instrText></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:fldChar\b[^>]*w:fldCharType="separate"[^>]*/></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:t\b[^>]*>.*?</w:t></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:fldChar\b[^>]*w:fldCharType="end"[^>]*/></w:r>`)
var sectionPagesCacheFieldPattern = regexp.MustCompile(`(?s)(<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:fldChar\b[^>]*w:fldCharType="begin")(\s+w:dirty="[^"]*")?([^>]*/></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:instrText\b[^>]*>\s*SECTIONPAGES\b.*?</w:instrText></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:fldChar\b[^>]*w:fldCharType="separate"[^>]*/></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:t\b[^>]*>)([^<]*)(</w:t></w:r>\s*<w:r(?:\s[^>]*)?>(?:<w:rPr>.*?</w:rPr>)?<w:fldChar\b[^>]*w:fldCharType="end"[^>]*/></w:r>)`)
var materializedTotalPagePattern = regexp.MustCompile(`(?s)(共\s*</w:t></w:r>\s*<w:r><w:t\b[^>]*>)\d+(</w:t>)`)
var manualCaptionLinePattern = regexp.MustCompile(`^\s*([图表])\s*(\d+)(?:[-.．](\d+))?\s+(.+)$`)
var captionReferencePattern = regexp.MustCompile(`([图表])\s*(\d+)(?:[-.．](\d+))?`)
var continuedTableCaptionLinePattern = regexp.MustCompile(`^\s*\x{7eed}\x{8868}\s*(\d+)[-.\x{ff0e}](\d+)\s+(.+)$`)
var workflowParagraphPattern = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
var workflowTablePattern = regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`)
var workflowRunPattern = regexp.MustCompile(`(?s)<w:r\b[^>]*>.*?</w:r>`)

// workflowPythonVisualTimeout leaves sufficient time for the first PaddleOCR
// execution, which may initialize models before it starts processing pages.
// Deployments with a known capacity can override it with a Go duration such as
// "20m" through PYTHON_VISUAL_TIMEOUT.
func workflowPythonVisualTimeout() time.Duration {
	if configured := strings.TrimSpace(os.Getenv("PYTHON_VISUAL_TIMEOUT")); configured != "" {
		if timeout, err := time.ParseDuration(configured); err == nil && timeout > 0 {
			return timeout
		}
		log.Printf("[PYTHON_VISUAL] invalid PYTHON_VISUAL_TIMEOUT=%q; using %s", configured, defaultPythonVisualTimeout)
	}
	return defaultPythonVisualTimeout
}

// ensureWorkflowTemplateBaseline keeps visual-template state independent from
// DeepSeek. Existing compiled templates predate the Python baseline store, so
// a 404 means the source DOCX must be registered once before visual checking.
func ensureWorkflowTemplateBaseline(ctx context.Context, pythonURL string, record model.CompiledTemplate, profile *templateprofile.Profile) error {
	if strings.TrimSpace(pythonURL) == "" {
		return nil
	}
	templatePath := strings.TrimSpace(record.SourceFilePath)
	if templatePath == "" {
		return fmt.Errorf("selected template has no DOCX source")
	}
	client := NewPythonVisualClient(pythonURL)
	if _, err := client.TemplateBaseline(ctx, record.TemplateName); err == nil {
		return nil
	} else if !isPythonVisualNotFound(err) {
		return err
	}
	metadata := map[string]interface{}{
		"templateId": record.TemplateName,
		"school":     record.SchoolID,
		"version":    record.TemplateVersion,
		"filename":   filepath.Base(templatePath),
	}
	spec := workflowVisualSpec(record.TemplateName, profile)
	log.Printf("[PYTHON_VISUAL] template baseline missing; registering selected template=%s rules=%d", record.TemplateName, workflowVisualRuleCount(spec))
	return client.RegisterTemplate(ctx, templatePath, record.TemplateName, metadata, spec)
}

var workflowTextRunPattern = regexp.MustCompile(`(?s)<w:t\b[^>]*>.*?</w:t>`)
var workflowTextValuePattern = regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
var workflowBookmarkStartIDPattern = regexp.MustCompile(`<w:bookmarkStart\b[^>]*\bw:id="(\d+)"`)
var workflowBookmarkStartPattern = regexp.MustCompile(`<w:bookmarkStart\b[^>]*\bw:name="([^"]+)"[^>]*/>`)
var workflowAlternateContentPattern = regexp.MustCompile(`(?s)<mc:AlternateContent\b.*?</mc:AlternateContent>`)
var workflowDrawingExtentPattern = regexp.MustCompile(`<(?:wp:extent|a:ext)\b[^>]*\bcx="(\d+)"[^>]*\bcy="(\d+)"[^>]*/>`)
var renderedHeadingPattern = regexp.MustCompile(`^(\d+(?:\.\d+){0,2})\s*(\S.*)$`)
var renderedTOCEntryWithPagePattern = regexp.MustCompile(`\s[1-9]\d*$`)
var formulaNumberLinePattern = regexp.MustCompile(`^\s*[\(（](\d+)[-.．](\d+)[\)）]\s*$`)
var workflowTemplateAnchorPattern = regexp.MustCompile(`\{\{[a-z][a-z0-9_]*\}\}`)
var workflowReviewMarkupPattern = regexp.MustCompile(`<w:(?:ins|del|moveFrom|moveTo|commentRangeStart|commentReference)\b`)

type WorkflowJobView struct {
	FormatCompliance   *formatcheck.Report `json:"format_compliance,omitempty"`
	ID                 uuid.UUID           `json:"id"`
	PaperID            uuid.UUID           `json:"paper_id"`
	UserID             uuid.UUID           `json:"user_id"`
	CompiledTemplateID uuid.UUID           `json:"compiled_template_id"`
	Status             string              `json:"status"`
	Stage              string              `json:"stage"`
	DownloadPath       string              `json:"download_path"`
	DownloadURL        string              `json:"download_url,omitempty"`
	DownloadReady      bool                `json:"download_ready"`
	// Confirmed 用户是否已确认修改内容（「确认后下载」的 UI 约束）
	Confirmed bool `json:"confirmed"`

	// 以下字段原先要前端二次请求 GET /api/v1/papers/:id 才能拼出来，
	// 现在由 job 视图一次带出，避免对比页发两次请求。
	PaperTitle      string    `json:"paper_title,omitempty"`
	FileName        string    `json:"file_name,omitempty"`
	FileSize        int64     `json:"file_size,omitempty"`
	FileType        string    `json:"file_type,omitempty"`
	PageCount       int       `json:"page_count,omitempty"`
	SchoolName      string    `json:"school_name,omitempty"`
	TemplateName    string    `json:"template_name,omitempty"`
	TemplateVersion string    `json:"template_version,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`

	// 预览地址：只校验登录+归属，永不收费；下载才走计费闸口。
	PreviewURL          string `json:"preview_url,omitempty"`
	PreviewCorrectedURL string `json:"preview_corrected_url,omitempty"`

	// 差异明细走独立的 /diff 分页接口；轮询接口只带聚合统计，不返回几百 KB 的原文。
	Summary      *WorkflowJobSummary `json:"summary,omitempty"`
	HasDiff      bool                `json:"has_diff"`
	VerifyPass   bool                `json:"verify_passed"`
	ErrorMessage string              `json:"error_message,omitempty"`
}

// WorkflowJobSummary 是后端聚合好的修正统计，前端直接展示，不做二次计算。
type WorkflowJobSummary struct {
	TotalChanges       int            `json:"total_changes"`
	ByCategory         map[string]int `json:"by_category"`
	RulesChecked       int            `json:"rules_checked"`
	RulesPassed        int            `json:"rules_passed"`
	RulesReview        int            `json:"rules_review"`
	RulesFailed        int            `json:"rules_failed"`
	Passed             bool           `json:"passed"`
	ComplianceStatus   string         `json:"compliance_status"`
	PageCount          int            `json:"page_count"`
	SkeletonActions    []string       `json:"skeleton_actions,omitempty"`
	MissingCoverFields []string       `json:"missing_cover_fields,omitempty"`
}

type CompiledTemplateView struct {
	ID              uuid.UUID `json:"id"`
	SchoolID        string    `json:"school_id"`
	TemplateName    string    `json:"template_name"`
	TemplateVersion string    `json:"template_version"`
	SkeletonPath    string    `json:"skeleton_path"`
	Status          string    `json:"status"`
}

type CompileTemplateInput struct {
	SchoolID     string
	TemplateName string
	Version      string
	FilePath     string
}

type CreatePaperJobInput struct {
	ComplianceContext formatcheck.Context
	UserID            uuid.UUID
	FormatTemplateID  uuid.UUID
	Title             string
	FilePath          string
	FileName          string
	FileSize          int64
	FileType          string
}

type PaperWorkflowService interface {
	CompileTemplate(ctx context.Context, input CompileTemplateInput) (*CompiledTemplateView, error)
	CreatePaperJob(ctx context.Context, input CreatePaperJobInput) (*WorkflowJobView, error)
	RunJob(ctx context.Context, id string, userID uuid.UUID) (*WorkflowJobView, error)
	GetJob(id string) (*WorkflowJobView, error)
	GetJobForUser(id string, userID uuid.UUID) (*WorkflowJobView, error)
	// GetJobDiffForUser 返回分页差异明细，数据源是 job 的 rule_audit，不碰 check_results。
	GetJobDiffForUser(id string, userID uuid.UUID, opts WorkflowDiffOptions) (*WorkflowDiffPage, error)
	// ConfirmJob 标记任务已由用户确认，仅在确认后才允许下载修正稿。
	ConfirmJob(id string, userID uuid.UUID, confirmed bool) (*WorkflowJobView, error)
	// GetTemplateProfileForReview 返回模板提取规则及待确认项清单（缺失/冲突/低置信）。
	GetTemplateProfileForReview(ctx context.Context, templateID string, userID uuid.UUID, isAdmin bool) (*TemplateProfileReviewView, error)
	// ConfirmTemplateProfile 持久化用户审订/补全后的模板规则。
	ConfirmTemplateProfile(ctx context.Context, input ConfirmTemplateProfileInput) (*TemplateProfileReviewView, error)
}

// WorkflowDiffOptions 差异明细的查询条件。
type WorkflowDiffOptions struct {
	Category string
	Severity string
	Page     int
	PageSize int
}

type paperWorkflowService struct {
	db         *gorm.DB
	outputRoot string
	jobGates   map[string]*workflowJobGate
	jobGatesMu sync.Mutex
}

type workflowJobGate struct {
	mu   sync.Mutex
	refs int
}

var (
	workflowSemOnce sync.Once
	workflowSem     chan struct{}
)

func getWorkflowSemaphore() chan struct{} {
	workflowSemOnce.Do(func() {
		concurrency := 3
		if raw := strings.TrimSpace(os.Getenv("PAPER_WORKFLOW_CONCURRENCY")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
				concurrency = parsed
			}
		}
		workflowSem = make(chan struct{}, concurrency)
	})
	return workflowSem
}

func NewPaperWorkflowService(db *gorm.DB) PaperWorkflowService {
	return NewPaperWorkflowServiceWithOutputRoot(db, defaultWorkflowOutputRoot)
}

func NewPaperWorkflowServiceWithOutputRoot(db *gorm.DB, outputRoot string) PaperWorkflowService {
	if strings.TrimSpace(outputRoot) == "" {
		outputRoot = defaultWorkflowOutputRoot
	}
	return &paperWorkflowService{db: db, outputRoot: outputRoot, jobGates: make(map[string]*workflowJobGate)}
}

func workflowVisualDiagnosticPath(outputPath, sourcePath string) string {
	if info, err := os.Stat(outputPath); err == nil && !info.IsDir() && info.Size() > 0 {
		return outputPath
	}
	return sourcePath
}

// lockJob serializes runs of one job because they share final.docx and its
// rollback backup. Different jobs remain concurrent.
func (s *paperWorkflowService) lockJob(id string) func() {
	s.jobGatesMu.Lock()
	gate := s.jobGates[id]
	if gate == nil {
		gate = &workflowJobGate{}
		s.jobGates[id] = gate
	}
	gate.refs++
	s.jobGatesMu.Unlock()

	gate.mu.Lock()
	return func() {
		gate.mu.Unlock()
		s.jobGatesMu.Lock()
		gate.refs--
		if gate.refs == 0 {
			delete(s.jobGates, id)
		}
		s.jobGatesMu.Unlock()
	}
}

func (s *paperWorkflowService) CompileTemplate(ctx context.Context, input CompileTemplateInput) (*CompiledTemplateView, error) {
	if err := s.validateReady(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureWorkflowTables(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.FilePath) == "" {
		return nil, ErrInvalidPaperUpload
	}
	if strings.TrimSpace(input.SchoolID) == "" {
		input.SchoolID = "single-template"
	}
	if strings.TrimSpace(input.TemplateName) == "" {
		input.TemplateName = filepath.Base(input.FilePath)
	}
	if strings.TrimSpace(input.Version) == "" {
		input.Version = "runtime"
	}

	compiled, err := templatecompile.NewCompiler().Compile(ctx, input.FilePath, templatecompile.CompileOptions{
		SchoolID:     input.SchoolID,
		TemplateName: input.TemplateName,
		Version:      input.Version,
		OutputDir:    filepath.Join(s.outputRoot, "_compiled_templates"),
	})
	if err != nil {
		return nil, err
	}
	manifestJSON, err := workflowJSON(compiled.Manifest)
	if err != nil {
		return nil, fmt.Errorf("marshal compiled template manifest: %w", err)
	}
	blockCatalogJSON, err := workflowJSON(compiled.BlockCatalog)
	if err != nil {
		return nil, fmt.Errorf("marshal compiled block catalog: %w", err)
	}
	styleProfilesJSON, err := workflowJSON(compiled.StyleProfiles)
	if err != nil {
		return nil, fmt.Errorf("marshal compiled style profiles: %w", err)
	}
	mappingContractJSON, err := workflowJSON(compiled.MappingContract)
	if err != nil {
		return nil, fmt.Errorf("marshal mapping contract: %w", err)
	}
	verificationRulesJSON, err := workflowJSON(compiled.VerificationRules)
	if err != nil {
		return nil, fmt.Errorf("marshal verification rules: %w", err)
	}
	patchTargetsJSON, err := workflowJSON(compiled.PatchTargets)
	if err != nil {
		return nil, fmt.Errorf("marshal patch targets: %w", err)
	}

	record := model.CompiledTemplate{
		ID:                    uuid.New(),
		SchoolID:              compiled.Manifest.SchoolID,
		TemplateName:          compiled.Manifest.TemplateName,
		TemplateVersion:       compiled.Manifest.Version,
		SourceFilePath:        input.FilePath,
		SkeletonPath:          compiled.SkeletonPath,
		ManifestJSON:          manifestJSON,
		BlockCatalogJSON:      blockCatalogJSON,
		StyleProfilesJSON:     styleProfilesJSON,
		MappingContractJSON:   mappingContractJSON,
		VerificationRulesJSON: verificationRulesJSON,
		PatchTargetsJSON:      patchTargetsJSON,
		Status:                "compiled",
	}
	if err := s.db.WithContext(ctx).Create(&record).Error; err != nil {
		return nil, err
	}
	if pythonURL := PythonVisualServiceURL(); pythonURL != "" {
		// Registering here gives Python the same template key used by RunJob.
		// The deterministic Go compiler remains authoritative if Python is unavailable.
		metadata := map[string]interface{}{
			"templateId": record.TemplateName,
			"school":     record.SchoolID,
			"version":    record.TemplateVersion,
			"filename":   filepath.Base(input.FilePath),
		}
		profile := buildWorkflowTemplateProfile(ctx, input.FilePath)
		if err := NewPythonVisualClient(pythonURL).RegisterTemplate(ctx, input.FilePath, record.TemplateName, metadata, workflowVisualSpec(record.TemplateName, profile)); err != nil {
			log.Printf("[PYTHON_VISUAL] v2 template registration failed template=%s err=%v", record.TemplateName, err)
		} else {
			log.Printf("[PYTHON_VISUAL] v2 template registered template=%s", record.TemplateName)
		}
	}
	return &CompiledTemplateView{
		ID:              record.ID,
		SchoolID:        record.SchoolID,
		TemplateName:    record.TemplateName,
		TemplateVersion: record.TemplateVersion,
		SkeletonPath:    record.SkeletonPath,
		Status:          record.Status,
	}, nil
}

func (s *paperWorkflowService) CreatePaperJob(ctx context.Context, input CreatePaperJobInput) (*WorkflowJobView, error) {
	if err := s.validateReady(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureWorkflowTables(ctx); err != nil {
		return nil, err
	}
	input.FileType = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(input.FileType)), ".")
	if input.UserID == uuid.Nil || strings.TrimSpace(input.FilePath) == "" || input.FileType != "docx" {
		return nil, ErrInvalidPaperUpload
	}
	if strings.TrimSpace(input.FileName) == "" {
		input.FileName = filepath.Base(input.FilePath)
	}
	if strings.TrimSpace(input.Title) == "" {
		input.Title = input.FileName
	}
	if err := formatcheck.ValidateContext(input.ComplianceContext); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPaperUpload, err)
	}

	paperID := uuid.New()
	templateID := uuid.New()
	jobID := uuid.New()
	var selectedTemplateID *uuid.UUID
	templateName := "single-template-runtime"
	templateVersion := "runtime"
	schoolID := "single-template"
	compiledSource := input.FilePath
	var profile *templateprofile.Profile

	if input.FormatTemplateID != uuid.Nil {
		var formatTemplate model.FormatTemplate
		if err := s.db.WithContext(ctx).Preload("University").First(&formatTemplate, "id = ? AND is_active = ?", input.FormatTemplateID, true).Error; err != nil {
			return nil, err
		}
		if !formatTemplate.AccessibleTo(input.UserID) {
			return nil, gorm.ErrRecordNotFound
		}
		selectedTemplateID = &formatTemplate.ID
		templateName = formatTemplate.Name
		templateVersion = formatTemplate.Version
		schoolID = formatTemplate.TemplateID
		templatePath := WorkflowTemplatePath(formatTemplate)
		if templatePath == "" {
			log.Printf("[WORKFLOW_TEMPLATE] template %s has no readable DOCX; rejecting paper job", formatTemplate.ID)
			return nil, ErrTemplateDOCXMissing
		}
		compiledSource = templatePath

		var extractErr error
		profile, extractErr = templateprofile.Build(ctx, templatePath, templateprofile.Options{})
		if extractErr != nil {
			return nil, fmt.Errorf("extract selected template DOCX: %w", extractErr)
		}
		if applyConfirmedTemplateOverridesToProfile(formatTemplate.FormatRules, profile) {
			log.Printf("[WORKFLOW_TEMPLATE] applied confirmed rule overrides template=%s", formatTemplate.ID)
		}

	} else {
		// No selected template: create the job, but RunJob will stop at manual
		// review. Never synthesize a school profile or use hardcoded defaults.
		profile = nil
	}

	sourceSHA, err := workflowTemplateSHA(input.FilePath)
	if err != nil {
		return nil, fmt.Errorf("bind source manuscript: %w", err)
	}
	templateSHA := ""
	if profile != nil {
		templateSHA, err = workflowTemplateSHA(compiledSource)
		if err != nil {
			return nil, fmt.Errorf("bind selected template: %w", err)
		}
	}
	diagnosis := formatcheck.Diagnose(input.ComplianceContext,
		formatcheck.Artifact{Name: input.FileName, SHA256: sourceSHA},
		formatcheck.Artifact{Name: templateName, Version: templateVersion, SHA256: templateSHA}, time.Now().UTC().Format(time.RFC3339))
	initialResult, err := json.Marshal(verify.Result{FormatCompliance: &diagnosis})
	if err != nil {
		return nil, fmt.Errorf("marshal format preflight: %w", err)
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		paper := model.Paper{
			ID:                    paperID,
			UserID:                input.UserID,
			Title:                 input.Title,
			FilePath:              input.FilePath,
			FileName:              input.FileName,
			FileSize:              input.FileSize,
			FileType:              input.FileType,
			ParsedInfo:            "{}",
			AutoDetectedTemplates: "[]",
			Status:                string(workflow.StatusUploaded),
			SelectedTemplateID:    selectedTemplateID,
			LatestJobID:           &jobID,
		}
		if err := tx.Create(&paper).Error; err != nil {
			return err
		}

		compiled := model.CompiledTemplate{
			ID:                    templateID,
			SchoolID:              schoolID,
			TemplateName:          templateName,
			TemplateVersion:       templateVersion,
			SourceFilePath:        compiledSource,
			SkeletonPath:          compiledSource,
			ManifestJSON:          "{}",
			BlockCatalogJSON:      "[]",
			StyleProfilesJSON:     templateprofile.Marshal(profile),
			MappingContractJSON:   "{}",
			VerificationRulesJSON: "{}",
			PatchTargetsJSON:      "[]",
			Status:                "compiled",
		}
		if err := tx.Create(&compiled).Error; err != nil {
			return err
		}

		job := model.PaperWorkflowJob{
			ID:                 jobID,
			PaperID:            paperID,
			UserID:             input.UserID,
			CompiledTemplateID: templateID,
			Status:             string(workflow.StatusUploaded),
			Stage:              "queued",
			VerifyResultJSON:   string(initialResult),
		}
		return tx.Create(&job).Error
	})
	if err != nil {
		return nil, err
	}

	return s.GetJobForUser(jobID.String(), input.UserID)
}

func (s *paperWorkflowService) RunJob(ctx context.Context, id string, userID uuid.UUID) (view *WorkflowJobView, retErr error) {
	return s.runJobInternal(ctx, id, userID, false)
}

// ErrUserJobAlreadyRunning 表示同一用户当前已有达到并发上限的 running 任务。
var ErrUserJobAlreadyRunning = errors.New("user already has a running workflow job")

// ErrJobRerunCooldown 表示已终态任务仍在重跑冷却期内。
var ErrJobRerunCooldown = errors.New("workflow job rerun cooldown active")

func workflowJobRerunCooldown() time.Duration {
	raw := strings.TrimSpace(os.Getenv("WORKFLOW_JOB_RERUN_COOLDOWN_SECONDS"))
	if raw == "" {
		return 60 * time.Second
	}
	secs, err := strconv.Atoi(raw)
	if err != nil {
		return 60 * time.Second
	}
	if secs <= 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}

func ensureJobRerunCooldown(job model.PaperWorkflowJob) error {
	cooldown := workflowJobRerunCooldown()
	if cooldown <= 0 {
		return nil
	}
	if job.Status != string(workflow.StatusVerifiedPass) && job.Status != string(workflow.StatusManualReview) {
		return nil
	}
	if strings.TrimSpace(job.DownloadPath) == "" || job.UpdatedAt.IsZero() {
		return nil
	}
	if time.Since(job.UpdatedAt) < cooldown {
		return ErrJobRerunCooldown
	}
	return nil
}

func workflowUserMaxConcurrent() int {
	raw := strings.TrimSpace(os.Getenv("WORKFLOW_USER_MAX_CONCURRENT"))
	if raw == "" {
		return 1
	}
	if v, err := strconv.Atoi(raw); err == nil && v > 0 {
		return v
	}
	return 1
}

func (s *paperWorkflowService) ensureUserConcurrencyLimit(ctx context.Context, userID, currentJobID uuid.UUID) error {
	if s == nil || s.db == nil || userID == uuid.Nil {
		return nil
	}
	var running int64
	if err := s.db.WithContext(ctx).
		Model(&model.PaperWorkflowJob{}).
		Where("user_id = ? AND status = ? AND id != ?", userID, string(workflow.StatusRunning), currentJobID).
		Count(&running).Error; err != nil {
		return err
	}
	if running >= int64(workflowUserMaxConcurrent()) {
		return ErrUserJobAlreadyRunning
	}
	return nil
}

// RunJobAsync 原子抢占 running 状态后立即返回视图，在后台 goroutine 中异步执行完整排版与校验流程。
// 若任务已在 running 态，幂等返回当前轻量任务视图，不重复启动并发执行。
func (s *paperWorkflowService) RunJobAsync(ctx context.Context, id string, userID uuid.UUID) (*WorkflowJobView, error) {
	if err := s.validateReady(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureWorkflowTables(ctx); err != nil {
		return nil, err
	}
	jobID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobID, err)
	}
	var job model.PaperWorkflowJob
	if err := s.db.WithContext(ctx).
		Select("id", "paper_id", "user_id", "compiled_template_id", "status", "stage", "download_path", "confirmed", "created_at", "updated_at").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return nil, err
	}
	if job.Status == string(workflow.StatusRunning) {
		return s.GetJobMetaForUser(id, userID)
	}
	var paper model.Paper
	if err := s.db.WithContext(ctx).Select("id", "file_path").First(&paper, "id = ?", job.PaperID).Error; err != nil {
		return nil, err
	}
	if strings.TrimSpace(paper.FilePath) == "" {
		return nil, ErrInvalidPaperUpload
	}
	if err := ensureJobRerunCooldown(job); err != nil {
		return nil, err
	}
	if err := s.ensureUserConcurrencyLimit(ctx, userID, job.ID); err != nil {
		return nil, err
	}
	if _, claimErr := workflow.NewStore(s.db).ClaimJobRunning(ctx, job.ID, userID); claimErr != nil {
		if errors.Is(claimErr, workflow.ErrJobStateConflict) {
			return s.GetJobMetaForUser(id, userID)
		}
		return nil, claimErr
	}
	go func() {
		markAsyncFailed := func(reason string) {
			var latest model.PaperWorkflowJob
			existingJSON := ""
			if loadErr := s.db.Select("verify_result_json").First(&latest, "id = ?", job.ID).Error; loadErr == nil {
				existingJSON = latest.VerifyResultJSON
			}
			if markErr := workflow.NewStore(s.db).MarkJobFailed(context.Background(), job.ID, job.PaperID, existingJSON, reason); markErr != nil {
				log.Printf("[WORKFLOW_ASYNC] mark failed error job=%s user=%s err=%v", job.ID, userID, markErr)
			}
		}
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[WORKFLOW_ASYNC] panic job=%s user=%s err=%v", job.ID, userID, r)
				markAsyncFailed(fmt.Sprintf("panic: %v", r))
			}
		}()
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if _, runErr := s.runJobInternal(bgCtx, id, userID, true); runErr != nil {
			log.Printf("[WORKFLOW_ASYNC] run failed job=%s user=%s err=%v", job.ID, userID, runErr)
			if !errors.Is(runErr, workflow.ErrJobStateConflict) {
				markAsyncFailed(runErr.Error())
			}
		}
	}()
	return s.GetJobMetaForUser(id, userID)
}

func (s *paperWorkflowService) runJobInternal(ctx context.Context, id string, userID uuid.UUID, alreadyClaimed bool) (view *WorkflowJobView, retErr error) {
	outputPath := ""
	pythonVisualURL := PythonVisualServiceURL()
	var visual *PythonVisualReport
	var visualSHA string
	if pythonVisualURL != "" {
		log.Printf("[PYTHON_VISUAL] v2 workflow enabled url=%s job=%s", pythonVisualURL, id)
	}
	if diagnosticPath := strings.TrimSpace(os.Getenv("PAPER_DIAG_LOG_PATH")); diagnosticPath != "" {
		if err := fileprocessor.InitDiagLog(diagnosticPath); err != nil {
			log.Printf("[DIAG] 初始化诊断日志失败（继续执行）: %v", err) // 初始化失败不阻塞主流程
		} else {
			defer fileprocessor.CloseDiagLog() // 确保函数退出时关闭日志文件
		}
	}

	// ── 阶段 0.5：前置校验 ──
	// 校验上下文有效性、服务实例可用性、数据库表是否存在
	if err := s.validateReady(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureWorkflowTables(ctx); err != nil {
		return nil, err
	}
	// 全局工作流并发上限（默认 3，可通过 PAPER_WORKFLOW_CONCURRENCY 配置）
	sem := getWorkflowSemaphore()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// 解析前端传入的任务 ID 为 UUID
	jobID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobID, err)
	}
	unlock := s.lockJob(jobID.String())
	defer unlock()

	// ── 阶段 1：加载任务数据 ──
	// 从数据库加载工作流任务，并预加载关联的论文和编译模板记录
	var job model.PaperWorkflowJob
	if err := s.db.WithContext(ctx).Preload("Paper").Preload("CompiledTemplate").First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return nil, err
	}
	log.Printf("[WORKFLOW_FLOW] job loaded job=%s paper=%s template=%s input=%s", job.ID, job.PaperID, job.CompiledTemplateID, job.Paper.FilePath)
	// 论文文件路径为空 → 用户未上传文件，拒绝执行
	if strings.TrimSpace(job.Paper.FilePath) == "" {
		return nil, ErrInvalidPaperUpload
	}
	// 先做重跑冷却与用户并发校验，避免被拒绝的重跑误调用 preflight 覆盖原终态与下载路径。
	if !alreadyClaimed {
		if err := ensureJobRerunCooldown(job); err != nil {
			return nil, err
		}
		if err := s.ensureUserConcurrencyLimit(ctx, userID, job.ID); err != nil {
			return nil, err
		}
	}
	// Persist a read-only diagnosis before any formatter or renderer can write.
	diagnosis, err := s.preflightWorkflowFormatCompliance(ctx, &job)
	if err != nil {
		return nil, err
	}
	// 数据库级原子认领 running 状态，防止多实例并发双跑同一 job。
	// 异步入口已完成原子认领时跳过重复 Claim，避免误报 ErrJobStateConflict。
	if !alreadyClaimed {
		if _, claimErr := workflow.NewStore(s.db).ClaimJobRunning(ctx, job.ID, userID); claimErr != nil {
			return nil, claimErr
		}
	}
	failureAlreadyPersisted := false
	defer func() {
		if recovered := recover(); recovered != nil {
			msg := fmt.Sprintf("panic: %v", recovered)
			var latest model.PaperWorkflowJob
			existingJSON := job.VerifyResultJSON
			if loadErr := s.db.Select("verify_result_json").First(&latest, "id = ?", job.ID).Error; loadErr == nil && latest.VerifyResultJSON != "" {
				existingJSON = latest.VerifyResultJSON
			}
			_ = workflow.NewStore(s.db).MarkJobFailed(context.Background(), job.ID, job.PaperID, existingJSON, msg)
			panic(recovered)
		}
		if retErr != nil && !failureAlreadyPersisted && !errors.Is(retErr, ErrWorkflowInputsChanged) && !errors.Is(retErr, workflow.ErrJobStateConflict) && !errors.Is(retErr, ErrUserJobAlreadyRunning) && !errors.Is(retErr, ErrJobRerunCooldown) {
			var latest model.PaperWorkflowJob
			existingJSON := job.VerifyResultJSON
			if loadErr := s.db.Select("verify_result_json").First(&latest, "id = ?", job.ID).Error; loadErr == nil && latest.VerifyResultJSON != "" {
				existingJSON = latest.VerifyResultJSON
			}
			if markErr := workflow.NewStore(s.db).MarkJobFailed(context.Background(), job.ID, job.PaperID, existingJSON, retErr.Error()); markErr != nil {
				log.Printf("[WORKFLOW_FLOW] mark job failed DB writeback error job=%s err=%v", job.ID, markErr)
			}
		}
	}()

	// ── 阶段 1.5：创建格式运行日志（format run log） ──
	// 每次 RunJob 调用都生成独立的诊断日志，记录格式化全过程的输入输出
	runCtx, runLogPath, runLogErr := fileprocessor.BeginFormatRunLog(
		ctx, job.Paper.FilePath, job.CompiledTemplate.SourceFilePath, job.ID.String(),
	)
	if runLogErr != nil {
		// 格式日志创建失败是硬错误，因为后续步骤依赖日志记录
		return nil, fmt.Errorf("create required format diagnostic log: %w", runLogErr)
	}
	ctx = runCtx   // 将日志注入的上下文替换原 ctx
	defer func() { // defer 确保日志在函数结束时正确关闭
		if recovered := recover(); recovered != nil { // 捕获 panic，记录到日志后重新抛出
			fileprocessor.FinishFormatRunLog(ctx, fmt.Errorf("panic: %v", recovered))
			panic(recovered)
		}
		fileprocessor.FinishFormatRunLog(ctx, retErr) // 正常/错误返回都写入日志
	}()
	log.Printf("[格式诊断日志] job=%s path=%s", job.ID, runLogPath)
	pythonVisualDiagnosticAttempted := false
	var visualProfile *templateprofile.Profile
	structuredComplianceLogged := false
	defer func() {
		if retErr != nil && !structuredComplianceLogged {
			log.Printf("[STRUCTURED_COMPLIANCE] skipped job=%s reason=workflow_failed_before_final_compliance err=%v", job.ID, retErr)
		}
	}()
	defer func() {
		if retErr == nil || pythonVisualDiagnosticAttempted || pythonVisualURL == "" {
			return
		}
		diagnosticPath := workflowVisualDiagnosticPath(outputPath, job.Paper.FilePath)
		log.Printf("[PYTHON_VISUAL] failure diagnostic request job=%s file=%s reason=%v", job.ID, diagnosticPath, retErr)
		visualCtx, cancel := context.WithTimeout(context.Background(), workflowPythonVisualTimeout())
		_, visualErr := NewPythonVisualClient(pythonVisualURL).CheckStudentPaperWithContext(
			visualCtx, diagnosticPath, job.CompiledTemplate.TemplateName, 1, job.ID.String()+"-failure",
			workflowVisualSpec(job.CompiledTemplate.TemplateName, visualProfile), nil,
		)
		cancel()
		if visualErr != nil {
			log.Printf("[PYTHON_VISUAL] failure diagnostic failed job=%s err=%v", job.ID, visualErr)
		} else {
			log.Printf("[PYTHON_VISUAL] failure diagnostic completed job=%s", job.ID)
		}
	}()
	fileprocessor.FormatLogSection(ctx, "真实 POST /api/v2/jobs/:job_id/run 工作流入口")
	fileprocessor.FormatLogPrintf(ctx, "任务编号：%s", job.ID)
	fileprocessor.FormatLogPrintf(ctx, "学生论文：%s", job.Paper.FilePath)
	fileprocessor.FormatLogPrintf(ctx, "学校模板：%s", job.CompiledTemplate.SourceFilePath)

	// ── 阶段 2：确定输出路径并解析模板 Profile ──
	outputPath, err = s.workflowOutputPath(job.ID)
	if err != nil {
		return nil, err
	}
	fileprocessor.FormatLogPrintf(ctx, "输出文件：%s", outputPath)
	// Always use the selected source DOCX; persisted profiles are diagnostic data.
	profile, err := templateprofile.Build(ctx, job.CompiledTemplate.SourceFilePath, templateprofile.Options{})
	if err != nil {
		return nil, fmt.Errorf("extract selected template DOCX: %w", err)
	}
	fileprocessor.FormatLogPrintf(ctx, "模板规则直接读取所选 DOCX：%s", job.CompiledTemplate.SourceFilePath)
	confirmedOverridesApplied := false
	var confirmedFormatRulesRaw string
	if job.Paper.SelectedTemplateID != nil && *job.Paper.SelectedTemplateID != uuid.Nil {
		var formatTemplate model.FormatTemplate
		if tplErr := s.db.WithContext(ctx).Select("id", "format_rules").First(&formatTemplate, "id = ?", *job.Paper.SelectedTemplateID).Error; tplErr != nil {
			if !errors.Is(tplErr, gorm.ErrRecordNotFound) {
				log.Printf("[WORKFLOW_TEMPLATE] load confirmed overrides failed job=%s template=%s err=%v", job.ID, *job.Paper.SelectedTemplateID, tplErr)
				fileprocessor.FormatLogPrintf(ctx, "读取模板确认覆盖规则失败（安全降级保留原始提取结果）：%v", tplErr)
			}
		} else {
			confirmedFormatRulesRaw = formatTemplate.FormatRules
			if applyConfirmedTemplateOverridesToProfile(confirmedFormatRulesRaw, profile) {
				confirmedOverridesApplied = true
				log.Printf("[WORKFLOW_TEMPLATE] RunJob applied confirmed rule overrides job=%s template=%s", job.ID, formatTemplate.ID)
				fileprocessor.FormatLogPrintf(ctx, "已应用用户确认的模板覆盖规则（v2_confirmed_profile）：template=%s", formatTemplate.ID)
			}
		}
	}
	visualProfile = profile
	fileprocessor.FormatLogProfile(ctx, profile, "第1步：学校模板 Profile")
	fileprocessor.DiagPrintf("========== [Node 1] Template Profile Parsed ==========\n")
	if profile != nil {
		if data, err := json.MarshalIndent(profile, "", "  "); err == nil {
			fileprocessor.DiagPrintf("%s\n", string(data))
		}
	}

	// ── 阶段 3：学生论文结构识别 ──
	// AST 提取：将学生论文解析为抽象语法树（段落类型、层级、样式等）

	ast, err := paperast.Extract(job.Paper.FilePath)

	if err != nil {
		return nil, err
	}
	// Role recognition intentionally precedes all compliance/format decisions.
	// A malformed heading must remain a heading so the later format plan can
	// repair it; do not infer a role from the student's current font or size.
	// P0: DeepSeek classifies semantic roles by stable paraId/NodeID. The model
	// returns candidates only; deterministic state/format rules remain the gate.
	var roleAssignments []roleclassify.Assignment
	var roleFormatPlan []templateapply.FormatPlanItem
	if client := newDeepSeekSemanticBlockClient(); client != nil {
		rolePDFEvidence := map[string][]evidence.Item{}
		if pythonVisualURL != "" && strings.TrimSpace(job.CompiledTemplate.TemplateName) != "" {
			visualClient := NewPythonVisualClient(pythonVisualURL)
			evidencePath, prepareErr := prepareRoleEvidenceDOCX(job.Paper.FilePath)
			if prepareErr != nil {
				log.Printf("[ROLE_PDF_EVIDENCE] skipped job=%s reason=prepare_copy err=%v", job.ID, prepareErr)
				fileprocessor.FormatLogPrintf(ctx, "Role PDF evidence skipped: prepare renderable copy: %v", prepareErr)
			} else {
				mapped, evidenceErr := visualClient.CollectStudentPDFEvidence(ctx, evidencePath, job.CompiledTemplate.TemplateName, 1, job.ID.String(), ast)
				if evidenceErr != nil {
					log.Printf("[ROLE_PDF_EVIDENCE] skipped job=%s reason=python_service err=%v", job.ID, evidenceErr)
					fileprocessor.FormatLogPrintf(ctx, "Role PDF evidence skipped: %v", evidenceErr)
				} else {
					rolePDFEvidence = mapped
					log.Printf("[ROLE_PDF_EVIDENCE] mapped job=%s nodes=%d items=%d", job.ID, len(rolePDFEvidence), evidenceItemCount(rolePDFEvidence))
					fileprocessor.FormatLogPrintf(ctx, "Role PDF evidence mapped nodes=%d", len(rolePDFEvidence))
				}
			}
		}
		candidates, classifyErr := roleclassify.ClassifyStructuredWithEvidence(ctx, client, ast.Nodes, rolePDFEvidence)
		if classifyErr != nil {
			// 非致命 LLM 失败（如 SSE 空响应/超时）已完成 per-node 降级：
			// 失败节点保留确定性角色，其余成功候选仍继续合并，而非整批丢弃。
			fileprocessor.FormatLogPrintf(ctx, "DeepSeek 段落角色分类部分失败 %v；保留失败节点确定性分类，继续合并成功候选", classifyErr)
		}
		ast.Nodes = roleclassify.Merge(ast.Nodes, candidates, 0.85)
		for _, candidate := range candidates {
			if candidate.Confidence < 0.85 || candidate.Role == "unknown" {
				fileprocessor.FormatLogPrintf(ctx, "低置信度角色：node=%s role=%s confidence=%.2f evidence=%s",
					candidate.NodeID, candidate.Role, candidate.Confidence, strings.Join(candidate.Evidence, "; "))
			}
		}
		if data, marshalErr := json.Marshal(candidates); marshalErr == nil {
			fileprocessor.FormatLogPrintf(ctx, "DeepSeek 角色分类结果（稳定 NodeID）：%s", string(data))
		}
	}
	ast.Nodes = roleclassify.EnforceDocumentTree(ast.Nodes)
	// Freeze exactly one semantic plan after deterministic/DeepSeek arbitration.
	// Formatting code consumes this plan and must not reclassify paragraphs.
	roleAssignments = roleclassify.Freeze(ast.Nodes)
	if data, marshalErr := json.Marshal(roleAssignments); marshalErr == nil {
		log.Printf("[STRUCTURED_ROLE_PLAN] job=%s nodes=%d decisions=%s", job.ID, len(roleAssignments), string(data))
		fileprocessor.FormatLogPrintf(ctx, "结构化角色计划：%s", string(data))
	}
	// OOXML 结构快照：捕获书签、域、公式、图片等受保护对象清单
	sourceStructure, err := repaircontract.CaptureStructure(job.Paper.FilePath)

	if err != nil {
		return nil, fmt.Errorf("capture source OOXML structure: %w", err)
	}
	fileprocessor.FormatLogSection(ctx, "第2步：学生论文结构识别")
	fileprocessor.FormatLogPrintf(ctx, "段落=%d；空段落=%d；表格=%d；标题=%d",
		ast.Stats.Paragraphs, ast.Stats.BlankParagraphs, ast.Stats.Tables, ast.Stats.Headings)
	for _, node := range ast.Nodes {
		if node.NodeType == "paragraph" {
			fileprocessor.FormatLogPrintf(ctx, "段落 #%04d -> %s（层级=%d，置信度=%.2f，样式=%s）| %q",
				node.Index+1, node.SemanticRole, node.LogicalLevel, node.Confidence,
				node.CurrentStyle, compactWorkflowLogText(node.Text, 160))
		}
	}

	// ── 阶段 4：构建模板规则与修复合同 ──
	// 按学生原稿章节体系自动对齐范例中的理工/文科区间，并执行浮动批注框绑定、多样本(>=70%)聚类与四级优先级裁决
	if profile != nil && strings.TrimSpace(job.CompiledTemplate.SourceFilePath) != "" {
		var studentHeadingSamples []string
		for _, node := range ast.Nodes {
			if node.SemanticRole == "heading_1" || node.SemanticRole == "heading_2" || node.SemanticRole == "body_start" {
				studentHeadingSamples = append(studentHeadingSamples, node.Text)
			}
		}
		coverMajor := ""
		if skel, skelErr := roleclassify.AnalyzeDocumentSkeleton(job.Paper.FilePath, nil); skelErr == nil {
			coverMajor = skel.Cover.Major
		}
		preferredSample := templateprofile.DetectStudentPreferredSampleWithMajor(coverMajor, studentHeadingSamples)
		templateprofile.ApplyExemplarClusterAndPrecedence(profile, job.CompiledTemplate.SourceFilePath, preferredSample)
		if confirmedFormatRulesRaw != "" {
			// 确保用户显式确认覆盖始终保持最高优先级（第 1 优先级）
			_ = applyConfirmedTemplateOverridesToProfile(confirmedFormatRulesRaw, profile)
		}
	}
	// rules：从 Profile 推导出的格式规则集（样式映射、区段规则）
	rules := templatecontract.Build(profile)
	if confirmedOverridesApplied {
		rules.Confirmed = true
	}
	if err := ensureWorkflowTemplateBaseline(ctx, pythonVisualURL, job.CompiledTemplate, profile); err != nil {
		log.Printf("[PYTHON_VISUAL] template baseline unavailable template=%s err=%v", job.CompiledTemplate.TemplateName, err)
		fileprocessor.FormatLogPrintf(ctx, "Python 模板视觉基线不可用: %v", err)
	}
	// The LLM may only compile bounded, per-role proposals from typed template
	// evidence. Deterministic OOXML rules remain authoritative: conflicts are
	// recorded for review and never overwrite them.
	if client := newDeepSeekSemanticBlockClient(); client != nil {
		templatePath := strings.TrimSpace(job.CompiledTemplate.SourceFilePath)
		if templatePath == "" {
			fileprocessor.FormatLogPrintf(ctx, "Structured rule compiler skipped: selected template has no DOCX source")
		} else if templateAST, templateErr := paperast.Extract(templatePath); templateErr != nil {
			fileprocessor.FormatLogPrintf(ctx, "Structured rule compiler skipped: extract template AST failed: %v", templateErr)
		} else {
			var outcomes []templatecontract.CandidateOutcome
			pdfEvidence, pdfErr := NewPythonVisualClient(pythonVisualURL).TemplatePDFEvidence(ctx, job.CompiledTemplate.TemplateName, templateAST.Nodes)
			if pdfErr != nil {
				fileprocessor.FormatLogPrintf(ctx, "Structured rule compiler: template PDF evidence unavailable: %v", pdfErr)
			}
			rules, outcomes = templatecontract.CompileStructuredCandidates(ctx, client, job.CompiledTemplate.TemplateName, templateAST, rules, pdfEvidence)
			applied, conflicts, rejected := 0, 0, 0
			for _, outcome := range outcomes {
				if outcome.Applied {
					applied++
				}
				if strings.HasPrefix(outcome.Reason, "conflict:") {
					conflicts++
				}
				if strings.HasPrefix(outcome.Reason, "rejected:") {
					rejected++
				}
			}
			log.Printf("[STRUCTURED_RULE_COMPILER] job=%s candidates=%d applied=%d conflicts=%d rejected=%d", job.ID, len(outcomes), applied, conflicts, rejected)
			if data, marshalErr := json.Marshal(outcomes); marshalErr == nil {
				fileprocessor.FormatLogPrintf(ctx, "Structured rule candidates (bounded evidence): %s", string(data))
			}
		}
	}
	// Compile first: the writer and verifier consume the same completed rules.
	profile = templatecontract.ExecutionProfile(profile, rules)
	visualProfile = profile
	roleFormatPlan = templateapply.BuildRoleFormatPlan(profile, roleAssignments)
	for _, item := range roleFormatPlan {
		if !roleFormatPlanRequiresReview(item) {
			continue
		}
		fileprocessor.FormatLogPrintf(ctx, "FormatPlan review: node=%s role=%s confidence=%.2f apply=%t reason=%s evidence=%s",
			item.NodeID, item.Role, item.Confidence, item.Apply, item.Reason, strings.Join(item.Evidence, "; "))
	}
	if data, marshalErr := json.Marshal(roleFormatPlan); marshalErr == nil {
		fileprocessor.FormatLogPrintf(ctx, "冻结后的模板 Profile FormatPlan：%s", string(data))
	}
	// contract：修复合同，定义哪些段落需要修复、修复步骤是什么
	contract := repaircontract.Build(rules, ast)
	fileprocessor.FormatLogSection(ctx, "第3步：模板规则与修复合同")
	fileprocessor.FormatLogPrintf(ctx, "模板样式=%d；区段规则=%d；修复步骤=%d；受保护内容节点=%d",
		len(rules.Styles), len(rules.Sections), len(contract.Steps), len(contract.Targets))

	// ── 阶段 5：分支决策 ──
	// 判断是否可以走模板移植路径（分支 A）：
	//   1. templateTransplantEnabled：检查模板是否支持移植（有 CQRWST 规范化器或映射锚点）
	//   2. structureRequiresInPlaceRepair：检查学生论文是否含受保护对象（书签/域/公式/图片等）
	//      如果学生论文含受保护对象，即使模板支持移植也必须降级为就地修复，
	//      因为模板骨架重建会丢失书签、域代码、公式等 OOXML 精细结构
	// Strict mode has one output authority: the selected template skeleton.
	// Never silently fall back to in-place repair, because that is the path
	// where later format passes can overwrite a previously corrected layout.
	templateCanTransplant := templateTransplantEnabled(job.CompiledTemplate.SourceFilePath, profile)
	isNativeTemplateTransplant := templateUsesNativeTransplant(job.CompiledTemplate.SourceFilePath)
	isAutoSlotTransplant := !isNativeTemplateTransplant && autoSlotTransplantEnabled(job.CompiledTemplate.SourceFilePath, profile)

	var requiresInPlaceRepair bool
	if isAutoSlotTransplant {
		// 自动建槽配合 MergeSourcePackageResources 可无损迁入图片、公式、脚注、尾注、书签、域与超链接，
		// 仅在包含无法安全覆盖的批注、修订或未支持嵌入对象(OLE/Chart/SmartArt)时回退就地修复。
		requiresInPlaceRepair = structureBlocksAutoTransplantForSource(sourceStructure, job.Paper.FilePath)
	} else {
		requiresInPlaceRepair = structureRequiresInPlaceRepair(sourceStructure)
	}
	strictTransplantOnly := workflowStrictTemplateTransplantEnabled()
	transplantEnabled := (templateCanTransplant || isAutoSlotTransplant) && !requiresInPlaceRepair
	if strictTransplantOnly && !templateCanTransplant && !isAutoSlotTransplant {
		fileprocessor.FormatLogPrintf(ctx, "严格模板移植不可用：模板缺少受控槽位；自动使用内容保全修复链路，不中断任务。")
	}
	if strictTransplantOnly && requiresInPlaceRepair {
		fileprocessor.FormatLogPrintf(ctx, "当前文档包含批注或未支持受保护部件，自动使用内容保全修复链路，不中断任务。")
	}
	if !transplantEnabled {
		fileprocessor.FormatLogPrintf(ctx, "模板移植未启用或当前文档回退至强化就地修复路径（混排修复+三线表+多节页眉页码）。")
	}
	fileprocessor.FormatLogPrintf(ctx, "模板移植决策：原生槽位=%t；自动建槽=%t；需回退就地=%t；最终使用装配=%t；书签=%d；域=%d；公式=%d；图片/绘图=%d；脚注/尾注=%d",
		isNativeTemplateTransplant, isAutoSlotTransplant, requiresInPlaceRepair, transplantEnabled,
		len(sourceStructure.Bookmarks), len(sourceStructure.Fields), sourceStructure.Formulas,
		sourceStructure.Drawings+sourceStructure.Pictures, sourceStructure.FootnoteReferences+sourceStructure.EndnoteReferences)

	var usedAutoSlotAssembly bool
	var graftReport *templateskeleton.GraftReport
	var sourceParsedForGate *paperparse.ParsedPaper
	var postCoverGraftStructure *repaircontract.StructureSnapshot
	profile, usedAutoSlotAssembly, graftReport, sourceParsedForGate, postCoverGraftStructure, err = s.buildWorkflowOutputWithSkeleton(ctx, job.Paper.FilePath, outputPath, job.CompiledTemplate, job.Paper.Title, profile, transplantEnabled, isAutoSlotTransplant)
	if transplantEnabled && !usedAutoSlotAssembly && isAutoSlotTransplant {
		// 自动建槽装配平滑回退到了就地修复
		transplantEnabled = false
	}
	if err != nil {
		log.Printf("[WORKFLOW_FLOW] Go format stage failed job=%s err=%v", job.ID, err)
		fileprocessor.FormatLogPrintf(ctx, "Go 格式修复阶段失败：%v", err)
		// Keep the visual pipeline observable even when the deterministic OOXML
		// repair gate rejects the generated output. This is diagnostic-only: the
		// job still returns the original Go repair error and is not downloadable.
		if pythonVisualURL != "" {
			diagnosticPath := workflowVisualDiagnosticPath(outputPath, job.Paper.FilePath)
			log.Printf("[PYTHON_VISUAL] fallback diagnostic request job=%s file=%s reason=Go format stage failed", job.ID, diagnosticPath)
			visualCtx, cancel := context.WithTimeout(ctx, workflowPythonVisualTimeout())
			_, visualErr := NewPythonVisualClient(pythonVisualURL).CheckStudentPaperWithContext(
				visualCtx, diagnosticPath, job.CompiledTemplate.TemplateName, 1, job.ID.String()+"-go-failure",
				workflowVisualSpec(job.CompiledTemplate.TemplateName, profile), nil,
			)
			cancel()
			if visualErr != nil {
				log.Printf("[PYTHON_VISUAL] fallback diagnostic failed job=%s err=%v", job.ID, visualErr)
			} else {
				log.Printf("[PYTHON_VISUAL] fallback diagnostic completed job=%s", job.ID)
			}
		} else {
			log.Printf("[PYTHON_VISUAL] fallback diagnostic skipped job=%s reason=PYTHON_SERVICE_URL is empty", job.ID)
		}
		return nil, err
	}
	// ── 阶段 7：持久化中间产物 ──
	// 将 Profile、Rules、AST、Contract 写入数据库，供前端查询展示
	if err := s.persistWorkflowContracts(ctx, job, profile, rules, ast, contract); err != nil {
		return nil, err
	}

	// ── 阶段 8：分支 B 专属后处理 ──
	// Profile 为 nil：无模板 Profile 可参照，标记为需人工审核并直接返回
	if profile == nil {
		result := verify.Result{
			FormatCompliance: diagnosis,
			Passed:           false,
			ComplianceStatus: "review_required",
			ComplianceReason: "no template profile is configured for this workflow; school-specific compliance cannot be proven",
			Warnings: []verify.Issue{{
				Kind:     "missing_template_profile",
				Severity: "warning",
				Message:  "upload or configure a school template before claiming format compliance",
				Target:   job.Paper.FilePath,
			}},
		}
		if err := workflow.NewStore(s.db).UpdateJobResultCAS(ctx, job.ID, workflow.StatusRunning, workflow.StatusManualReview, workflow.StageManualReview, outputPath, result); err != nil {
			return nil, err
		}
		fileprocessor.SetFormatRunLogResult(ctx, string(workflow.StatusManualReview), string(workflow.StageManualReview))
		return s.GetJobForUser(id, userID)
	}

	// ── 阶段 8.5：内容保全备份 ──
	// 如果修复合同涉及"可见内容重写"，在执行后续修复前先备份输出文件
	// 用于修复失败时回滚，确保学生原文内容不丢失
	// 若分区无损嫁接改写了前置骨架（封面/校徽/声明/摘要重排/目录），需基于嫁接后的输出刷新 AST、
	// 结构保全基线与 RoleAssignments，并冻结保护嫁接区不被后续 FormatPlan 用单一样式覆盖。
	applyInPlacePostStages := !transplantEnabled || usedAutoSlotAssembly
	mutationLedger := repaircontract.NewMutationLedger()
	prePhase2AST := ast
	phase2LayoutPolished := false
	if applyInPlacePostStages && graftReport != nil && graftReport.Changed {
		postGraftAST, postASTErr := paperast.Extract(outputPath)
		if postASTErr != nil {
			return nil, fmt.Errorf("extract post-graft AST: %w", postASTErr)
		}
		ast = postGraftAST
		prePhase2AST = postGraftAST
		if postCoverGraftStructure != nil {
			sourceStructure = *postCoverGraftStructure
		}
		contract = repaircontract.Build(rules, ast)
		ast.Nodes = roleclassify.EnforceDocumentTree(ast.Nodes)
		roleAssignments = protectGraftedFrontMatterAssignments(ast.Nodes, roleclassify.Freeze(ast.Nodes), outputPath, graftReport)
		roleFormatPlan = templateapply.BuildRoleFormatPlan(profile, roleAssignments)
		fileprocessor.FormatLogPrintf(ctx, "前置骨架分区嫁接完成：动作=%v；缺失字段=%v；已同步更新 AST 与保护前置双样式段落。",
			graftReport.AppliedActions, graftReport.MissingCoverFields)
	}
	// Phase 2 拓扑锁定：在 RoleFreeze 与 ApplyRoleFormatPlan 之前执行纯结构手术（合并手工续表 + 清理野生空行），
	// 并登记到全局 MutationLedger；后续阶段 14/15 与终态门禁统一消费该账本，避免后置删空行破坏角色保护状态。
	if applyInPlacePostStages && !transplantEnabled {
		phase2Polish, phase2Err := templateapply.PolishPostValidationLayoutInPlaceWithReport(ctx, outputPath, profile)
		if phase2Err != nil {
			return nil, fmt.Errorf("phase2 layout polish before role freeze: %w", phase2Err)
		}
		phase2LayoutPolished = true
		if phase2Polish.RemovedBlanks > 0 || phase2Polish.MergedTables > 0 {
			if phase2Polish.RemovedBlanks > 0 {
				mutationLedger.RecordRemovedWildBlanks(phase2Polish.RemovedBlanks)
			}
			if phase2Polish.MergedTables > 0 {
				mutationLedger.RecordMergedContinuationTable(phase2Polish.MergedTables, phase2Polish.RemovedContinuationHeaders)
			}
			if postPhase2AST, astErr := paperast.Extract(outputPath); astErr == nil {
				ast = postPhase2AST
				contract = repaircontract.Build(rules, ast)
				if graftReport != nil && graftReport.Changed {
					ast.Nodes = roleclassify.EnforceDocumentTree(ast.Nodes)
					roleAssignments = protectGraftedFrontMatterAssignments(ast.Nodes, roleclassify.Freeze(ast.Nodes), outputPath, graftReport)
				} else {
					roleAssignments = syncRoleAssignmentsAfterLayoutPolish(postPhase2AST, roleAssignments)
				}
				roleFormatPlan = templateapply.BuildRoleFormatPlan(profile, roleAssignments)
			}
			fileprocessor.FormatLogPrintf(ctx, "Phase 2 拓扑前置结构净化：清理野生空行=%d；合并手工续表=%d；已登记 MutationLedger 并同步冻结角色。",
				phase2Polish.RemovedBlanks, phase2Polish.MergedTables)
		}
	}
	contractBackup := outputPath + ".contract-backup"
	if applyInPlacePostStages && contract.Blocks("visible_content_rewrite") {
		if err := copyFile(outputPath, contractBackup); err != nil {
			return nil, err
		}
		defer os.Remove(contractBackup) // 函数正常结束时清理备份
	}

	// Page setup is independent from paragraph semantics. Paragraph properties
	// have exactly one writer below: the frozen role plan.
	if applyInPlacePostStages {
		pageChanges, applyErr := templateapply.ApplyTemplateProfilePageSetup(ctx, outputPath, profile)
		if applyErr != nil {
			return nil, fmt.Errorf("apply selected template page setup: %w", applyErr)
		}
		fileprocessor.FormatLogPrintf(ctx, "模板页面设置：实际修改=%d", pageChanges)
		headerChanges, applyErr := templateapply.ApplyTemplateProfileRunningFormatting(ctx, outputPath, profile)
		if applyErr != nil {
			return nil, fmt.Errorf("apply selected template header formatting: %w", applyErr)
		}
		fileprocessor.FormatLogPrintf(ctx, "模板页眉格式：实际修改=%d", headerChanges)
	}

	// ── 阶段 10：OOXML 最终清理 ──
	// 归一化：移除多余的 XML 命名空间、空白节点等冗余部件
	// Apply the frozen semantic plan after the single profile baseline pass.
	// No later document-wide formatter runs after this point.
	var numberedMathSplits []templateapply.NumberedMathSplit
	var authorizedTextRewrites []repaircontract.AuthorizedTextRewrite
	if applyInPlacePostStages && len(roleAssignments) > 0 {
		beforeAlignAST, alignASTErr := paperast.Extract(outputPath)
		dirtyCleaned, dirtyRewrites, cleanErr := templateapply.CleanDirtyFormattingWithRewrites(ctx, outputPath, profile, roleAssignments)
		if cleanErr != nil {
			return nil, fmt.Errorf("clean manual leading indent spaces: %w", cleanErr)
		}
		if len(dirtyRewrites) > 0 {
			for _, rw := range dirtyRewrites {
				authorizedTextRewrites = append(authorizedTextRewrites, repaircontract.AuthorizedTextRewrite{
					Before: rw.Before,
					After:  rw.After,
					Reason: rw.Reason,
				})
			}
		}
		if dirtyCleaned > 0 {
			fileprocessor.FormatLogPrintf(ctx, "原稿段首伪缩进空格/隐形毒瘤字符/尾部悬空软回车清洗：实际清理段落=%d", dirtyCleaned)
		}
		alignedRewrites, alignErr := templateapply.ApplyTemplateNumberingAndCaptionAlignment(ctx, outputPath, profile, roleAssignments)
		if alignErr != nil {
			return nil, fmt.Errorf("align template numbering and captions: %w", alignErr)
		}
		if len(alignedRewrites) > 0 {
			for _, rw := range alignedRewrites {
				authorizedTextRewrites = append(authorizedTextRewrites, repaircontract.AuthorizedTextRewrite{
					Before: rw.Before,
					After:  rw.After,
					Reason: rw.Reason,
				})
			}
			fileprocessor.FormatLogPrintf(ctx, "按模板规范对齐标题/题注编号及正文交叉引用：实际对齐=%d", len(alignedRewrites))
		}
		microRewrites, microErr := templateapply.ApplyAcademicTextMicroNormalization(ctx, outputPath, profile, roleAssignments)
		if microErr != nil {
			return nil, fmt.Errorf("apply academic text micro normalization: %w", microErr)
		}
		if len(microRewrites) > 0 {
			for _, rw := range microRewrites {
				authorizedTextRewrites = append(authorizedTextRewrites, repaircontract.AuthorizedTextRewrite{
					Before: rw.Before,
					After:  rw.After,
					Reason: rw.Reason,
				})
			}
			fileprocessor.FormatLogPrintf(ctx, "学术文本微规范化（标题间距/关键词分隔符/参考文献标点）：实际规范=%d", len(microRewrites))
		}
		if (dirtyCleaned > 0 || len(alignedRewrites) > 0 || len(microRewrites) > 0) && alignASTErr == nil {
			if afterAlignAST, afterErr := paperast.Extract(outputPath); afterErr == nil {
				roleAssignments = syncRoleAssignmentsAcrossInPlaceTextRewrite(beforeAlignAST, afterAlignAST, roleAssignments)
			}
		}
		roleAssignments, numberedMathSplits, err = repairWorkflowNumberedMath(ctx, outputPath, roleAssignments)
		if err != nil {
			return nil, fmt.Errorf("separate terminal numbered equations from prose: %w", err)
		}
		roleFormatPlan = templateapply.BuildRoleFormatPlan(profile, roleAssignments)
		fileprocessor.FormatLogPrintf(ctx, "正文末尾编号公式独立成段：%d；原段落ID、正文run与公式OMML保留；新增公式布局待渲染复核", len(numberedMathSplits))
		applied, planErr := templateapply.ApplyRoleFormatPlan(ctx, outputPath, profile, roleAssignments)
		if planErr != nil {
			return nil, fmt.Errorf("apply stable-node role format plan: %w", planErr)
		}
		fileprocessor.FormatLogPrintf(ctx, "stable-node FormatPlan: candidates=%d applied=%d; unknown/low-confidence nodes preserved",
			len(roleAssignments), applied)
		pending, checkErr := templateapply.CheckRoleFormatPlan(ctx, outputPath, profile, roleAssignments)
		if checkErr != nil {
			return nil, fmt.Errorf("check stable-node role format plan: %w", checkErr)
		}
		if pending != 0 {
			return nil, fmt.Errorf("stable-node role format plan is not idempotent: %d paragraph(s) still differ", pending)
		}
		fileprocessor.FormatLogPrintf(ctx, "stable-node FormatPlan 幂等复检：通过；再次应用修改=0")

		circledChanges, circledErr := templateapply.ApplyInlineCircledNoteSuperscripts(ctx, outputPath, roleAssignments)
		if circledErr != nil {
			return nil, fmt.Errorf("apply circled note superscripts: %w", circledErr)
		}
		if circledChanges > 0 {
			fileprocessor.FormatLogPrintf(ctx, "正文带圈注释序号上标规范化：处理段落=%d", circledChanges)
		}
		citationChanges, citationErr := templateapply.ApplyInlineBracketCitationSuperscripts(ctx, outputPath, profile, roleAssignments)
		if citationErr != nil {
			return nil, fmt.Errorf("apply bracket citation superscripts: %w", citationErr)
		}
		if citationChanges > 0 {
			fileprocessor.FormatLogPrintf(ctx, "正文方括号文献引用上标规范化（GB/T 7714）：处理段落=%d", citationChanges)
		}

		beforePolishAST, polishASTErr := paperast.Extract(outputPath)
		if polishRewrites, polishErr := templateapply.PolishInPlaceParagraphsPreservingCount(ctx, outputPath, profile); polishErr != nil {
			return nil, fmt.Errorf("polish in-place structure preserving count: %w", polishErr)
		} else if len(polishRewrites) > 0 {
			for _, rw := range polishRewrites {
				authorizedTextRewrites = append(authorizedTextRewrites, repaircontract.AuthorizedTextRewrite{
					Before: rw.Before,
					After:  rw.After,
					Reason: rw.Reason,
				})
			}
			fileprocessor.FormatLogPrintf(ctx, "就地结构微调（封面分节/校徽画布居中/标题题注表面微调）：实际修改=%d", len(polishRewrites))
			if polishASTErr == nil {
				if afterPolishAST, afterErr := paperast.Extract(outputPath); afterErr == nil {
					roleAssignments = syncRoleAssignmentsAcrossInPlaceTextRewrite(beforePolishAST, afterPolishAST, roleAssignments)
					roleFormatPlan = templateapply.BuildRoleFormatPlan(profile, roleAssignments)
				}
			}
		}

		tableReport, tableErr := templateapply.ApplyTableFormattingWithReport(ctx, outputPath, profile)
		if tableErr != nil {
			return nil, fmt.Errorf("apply table formatting: %w", tableErr)
		}
		for _, ws := range tableReport.WideTableShrinks {
			mutationLedger.RecordWideTableShrink(ws.TableIndex, ws.ApprovedHalfPt, ws.Reason)
		}
		fileprocessor.FormatLogPrintf(ctx, "模板表格格式化（三线表/列宽/表头/字号）：实际修改=%d；宽表降档授权=%d", tableReport.Changed, len(tableReport.WideTableShrinks))

		figChanges, figErr := templateapply.NormalizeStandaloneFigureParagraphs(ctx, outputPath, roleAssignments, profile)
		if figErr != nil {
			return nil, fmt.Errorf("normalize standalone figure paragraphs: %w", figErr)
		}
		if figChanges > 0 {
			fileprocessor.FormatLogPrintf(ctx, "正文纯图片段落居中/清缩进/单倍行距/前置版心缩放：实际修改=%d", figChanges)
		}

		sectionHFChanges, hfErr := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, outputPath, profile, roleAssignments)
		if hfErr != nil {
			return nil, fmt.Errorf("apply multi-section header/footer/page numbering: %w", hfErr)
		}
		fileprocessor.FormatLogPrintf(ctx, "多节页眉页脚与页码映射：实际修改=%d", sectionHFChanges)

		formulaTabChanges, formulaRewrites, formulaTabErr := templateapply.NormalizeDisplayFormulaTabStopsWithRewrites(ctx, outputPath, profile, roleAssignments)
		if formulaTabErr != nil {
			return nil, fmt.Errorf("normalize display formula tab stops: %w", formulaTabErr)
		}
		if len(formulaRewrites) > 0 {
			for _, rw := range formulaRewrites {
				authorizedTextRewrites = append(authorizedTextRewrites, repaircontract.AuthorizedTextRewrite{
					Before: rw.Before,
					After:  rw.After,
					Reason: rw.Reason,
				})
			}
		}
		if formulaTabChanges > 0 {
			fileprocessor.FormatLogPrintf(ctx, "独立编号公式双制表位与防裁切归一化：实际修改=%d", formulaTabChanges)
		}

		physicalChanges, physicalErr := templateapply.NormalizeDocumentPhysicalLayer(ctx, outputPath, profile, roleAssignments)
		if physicalErr != nil {
			return nil, fmt.Errorf("normalize document physical layer: %w", physicalErr)
		}
		if physicalChanges > 0 {
			fileprocessor.FormatLogPrintf(ctx, "文档底层物理排版层（全节页边距/网格对齐/奇偶页开关/默认字体底座）：实际修改=%d", physicalChanges)
		}

		footnoteChanges, footnoteErr := templateapply.FormatFootnotesInDOCX(ctx, outputPath, profile)
		if footnoteErr != nil {
			return nil, fmt.Errorf("format footnotes: %w", footnoteErr)
		}
		if footnoteChanges > 0 {
			fileprocessor.FormatLogPrintf(ctx, "原生脚注格式统一（word/footnotes.xml）：实际修改=%d", footnoteChanges)
		}
	}

	writtenAST, err := paperast.Extract(outputPath)
	if err != nil {
		return nil, fmt.Errorf("capture post-write rule observations: %w", err)
	}

	normalized, err := transplant.NormalizeFinalDOCX(outputPath)
	if err != nil {
		return nil, fmt.Errorf("normalize final OOXML: %w", err)
	}
	if applyInPlacePostStages {
		if tableReport, tableErr := templateapply.ApplyTableFormattingWithReport(ctx, outputPath, profile); tableErr != nil {
			return nil, fmt.Errorf("re-apply table formatting after normalize: %w", tableErr)
		} else {
			for _, ws := range tableReport.WideTableShrinks {
				mutationLedger.RecordWideTableShrink(ws.TableIndex, ws.ApprovedHalfPt, ws.Reason)
			}
		}
	}
	// 属性顺序修复：确保 OOXML 元素属性按规范顺序排列（兼容不同解析器的序列化差异）
	coverNormalized, err := templateapply.NormalizeCoverTitleFormat(ctx, outputPath)
	if err != nil {
		return nil, fmt.Errorf("normalize cover title format: %w", err)
	}
	coverInfoNormalized, err := templateapply.NormalizeCoverInfoTableAndDateFormat(ctx, outputPath, profile)
	if err != nil {
		return nil, fmt.Errorf("normalize cover info table and date format: %w", err)
	}
	coverNormalized += coverInfoNormalized
	reordered, err := ooxmlpkg.RepairPropertyOrder(outputPath)
	if err != nil {
		return nil, fmt.Errorf("repair final OOXML property order: %w", err)
	}
	fileprocessor.FormatLogPrintf(ctx, "最终 OOXML 清理：归一化部件=%d；封面规范化=%d；属性顺序修复=%d。", normalized, coverNormalized, reordered)

	// ── 阶段 11：确定性验证 ──
	if err := fileprocessor.RepairRunningHeaders(outputPath); err != nil {
		return nil, fmt.Errorf("resolve running-header styles: %w", err)
	}
	// 构建验证器：基于模板 Profile、规则集、AST、修复合同与统一变更账本
	verifier := verify.NewVerifierWithTemplateProfileAndClosure(profile, rules, ast, contract).WithMutationLedger(mutationLedger)
	// The role plan is applied and re-read by stable NodeID below.  Its exact
	// per-node validation is authoritative; the legacy whole-document profile
	// heuristic otherwise reclassifies untouched cover fields and creates a
	// false template_profile_rule failure.
	if transplantEnabled || len(roleAssignments) > 0 {
		verifier.WithoutTemplateProfileCheck()
	}
	// 分支 A（模板移植）不需要 CQRWST 规则验证（因为走的是骨架重建，规则已经内置）
	if transplantEnabled {
		verifier.WithoutSchoolSpecificRules()
	}
	var patchWriter workflow.PatchWriter
	if !transplantEnabled && profile != nil && isWorkflowSelfHealEnabled() {
		patchWriter = newWorkflowSelfHealPatchWriter(profile, roleAssignments)
	}
	// 首次确定性验证门：挂载白名单安全自愈 PatchWriter（带 LoopController 快照与无退化自动回滚）；
	// 仅在问题命中可安全幂等修复的白名单且不破坏表/图/节结构时执行，否则保持只读或自动回滚转 manual_review。
	result, err := workflow.NewLoopController(nil, patchWriter, verifier).Run(ctx, workflow.RunInput{OutputPath: outputPath})
	if err != nil {
		return nil, err
	}
	if result.Attempts > 0 || result.RolledBack {
		fileprocessor.FormatLogPrintf(ctx, "验证闭环自愈：attempts=%d, rolled_back=%v, rollback_reason=%s, summary=%v", result.Attempts, result.RolledBack, result.RollbackReason, result.PatchSummary)
	}
	fileprocessor.FormatLogSection(ctx, "第5步：确定性验证")
	logWorkflowVerifyResult(ctx, "首次验证", result.VerifyResult)

	// ── 阶段 12：修复验证中发现的特定问题 ──
	// 12a：修复手动题注编号（如"图1-1"、"表2-3"等）；仅当文档一级标题绑定内置 Heading1 时启用，避免 \s 1 未按章复位导致跨章错号
	if !transplantEnabled && documentUsesBuiltInHeading1(outputPath) {
		if repaired, repairErr := repairManualCaptionFields(outputPath, result.VerifyResult); repairErr != nil {
			return nil, repairErr
		} else if repaired {
			// 修复后需要重新验证，确保修复没有引入新问题
			result, err = workflow.NewLoopController(nil, nil, verifier).Run(ctx, workflow.RunInput{OutputPath: outputPath})
			if err != nil {
				return nil, err
			}
		}
	}
	// 12b：修复手动公式编号（如"(1-1)"、"(2-3)"等）
	if repaired, repairErr := repairManualFormulaNumberFields(outputPath, result.VerifyResult); repairErr != nil {
		return nil, repairErr
	} else if repaired {
		result, err = workflow.NewLoopController(nil, nil, verifier).Run(ctx, workflow.RunInput{OutputPath: outputPath})
		if err != nil {
			return nil, err
		}
	}
	// 12c：修复手动交叉引用（如"见第X章"、"如表X所示"等）
	if repaired, repairErr := repairManualCrossReferenceFields(outputPath, result.VerifyResult); repairErr != nil {
		return nil, repairErr
	} else if repaired {
		result, err = workflow.NewLoopController(nil, nil, verifier).Run(ctx, workflow.RunInput{OutputPath: outputPath})
		if err != nil {
			return nil, err
		}
	}

	// ── 阶段 13：验证不通过时的兜底修复（仅分支 B） ──
	// 首次验证未通过 + 非移植路径 → 再次执行 CQRWST 完整修复
	// 这是二阶修复：第一次修复在阶段 9，这里是验证不通过后的补修

	// ── 阶段 14：内容保全验证 ──
	// 当修复合同标记了"visible_content_rewrite"时，校验修复是否意外删改学生原文内容
	if transplantEnabled {
		sourceParsed, parseErr := paperparse.NewParser().Parse(ctx, job.Paper.FilePath)
		if parseErr != nil {
			return nil, fmt.Errorf("parse source content for template transplant gate: %w", parseErr)
		}
		if missing := missingGeneratedSourceContent(ctx, sourceParsed, outputPath); len(missing) > 0 {
			return nil, fmt.Errorf("template transplant content gate failed: %s", missing[0])
		}
		fileprocessor.FormatLogPrintf(ctx, "模板移植内容门禁：通过；学生正文已迁移到模板骨架。")
	} else if contract.Blocks("visible_content_rewrite") {
		// 对输出文件重新做 AST 提取
		finalAST, extractErr := paperast.Extract(outputPath)
		if extractErr != nil {
			// 提取失败时尝试从备份恢复
			if restoreErr := copyFile(contractBackup, outputPath); restoreErr != nil {
				return nil, fmt.Errorf("extract final paper: %v; restore backup: %w", extractErr, restoreErr)
			}
			return nil, extractErr
		}
		// 对比原始 AST 与最终 AST，检查可见内容是否被删除或改写（仅放行经 MutationLedger 授权的续表标题与编号/引用重写）
		beforeGateAST := filterSnapshotNodes(prePhase2AST, false, mutationLedger.MergedTables, mutationLedger.RemovedContinuationHeaders)
		afterGateAST := filterSnapshotNodes(finalAST, false, mutationLedger.MergedTables, nil)
		contentIssues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeGateAST, afterGateAST, authorizedTextRewrites)
		if mutationLedger.MergedTables {
			if missingTokens := validateMergedTableTokensPreserved(prePhase2AST.Nodes, finalAST.Nodes); len(missingTokens) > 0 {
				contentIssues = append(contentIssues, repaircontract.ValidationIssue{
					Kind:    "merged_table_content_loss",
					Message: fmt.Sprintf("merged table lost cell content token(s): %s", strings.Join(missingTokens, ", ")),
				})
			}
		}
		if transplantEnabled {
			// 分支 A 额外检查：确保模板自身内容也未丢失
			templateAST, templateErr := paperast.Extract(job.CompiledTemplate.SourceFilePath)
			if templateErr != nil {
				return nil, fmt.Errorf("extract selected template content contract: %w", templateErr)
			}
			contentIssues = repaircontract.ValidateVisibleContentPreservedWithTemplate(ast, finalAST, templateAST)
		}
		if len(contentIssues) > 0 {
			// 内容不完整 → 从备份恢复输出文件，并报错
			if restoreErr := copyFile(contractBackup, outputPath); restoreErr != nil {
				return nil, fmt.Errorf("repair contract violation: %s; restore backup: %w", contentIssues[0].Message, restoreErr)
			}
			return nil, fmt.Errorf("repair contract violation: %s", contentIssues[0].Message)
		}
		if graftReport != nil && graftReport.Changed && sourceParsedForGate != nil {
			graftAuthorized := append([]repaircontract.AuthorizedTextRewrite(nil), authorizedTextRewrites...)
			for _, hdr := range mutationLedger.RemovedContinuationHeaders {
				graftAuthorized = append(graftAuthorized, repaircontract.AuthorizedTextRewrite{
					Before: hdr,
					After:  "",
					Reason: "merge_continued_table",
				})
			}
			if missing := missingSourceContentAfterFrontMatterGraft(ctx, sourceParsedForGate, outputPath, graftAuthorized); len(missing) > 0 {
				return nil, fmt.Errorf("front-matter skeleton graft lost source content: %s", missing[0])
			}
		}
		fileprocessor.FormatLogPrintf(ctx, "内容保全检查：通过；输出可见内容未删除、重排或改写。")
	}

	// ── 阶段 15：OOXML 结构保全验证 ──
	// 对比修复前后 OOXML 结构快照，确保节、书签等受保护对象未减少
	var structureErr error
	if !transplantEnabled {
		finalStructure, captureErr := repaircontract.CaptureStructure(outputPath)
		structureErr = captureErr
		if structureErr == nil {
			if issues := repaircontract.ValidateStructurePreserved(sourceStructure, finalStructure); len(issues) > 0 {
				for _, iss := range issues {
					if mutationLedger.MergedTables && (iss.Kind == "structure_table_topology" || iss.Kind == "structure_table_content") {
						continue
					}
					structureErr = fmt.Errorf("repair contract violation: %s", iss.Message)
					break
				}
			}
		}
	}
	if structureErr != nil {
		// 结构不完整 → 尝试从备份恢复
		if _, statErr := os.Stat(contractBackup); statErr == nil {
			if restoreErr := copyFile(contractBackup, outputPath); restoreErr != nil {
				return nil, fmt.Errorf("%v; restore backup: %w", structureErr, restoreErr)
			}
		}
		return nil, structureErr
	}
	fileprocessor.FormatLogPrintf(ctx, "OOXML 结构保全检查：通过；节和受保护对象均未减少。")
	var roleValidationAST *paperast.Snapshot
	if len(roleAssignments) > 0 {
		finalAST, astErr := paperast.Extract(outputPath)
		if astErr != nil {
			return nil, fmt.Errorf("extract final AST for role validation: %w", astErr)
		}
		roleValidationAST = &finalAST
		roleIssues := roleclassify.Validate(finalAST.Nodes, roleAssignments)
		for _, issue := range roleIssues {
			// Missing paraId after a legacy OOXML serializer is an advisory
			// mapping issue, not proof that visible content or structure was lost.
			// The independent structure/content gates remain blocking.
			result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{
				Kind: "role_node_validation", Severity: "warning", Message: issue.Message, Target: issue.NodeID,
			})
		}
		fileprocessor.FormatLogPrintf(ctx, "稳定 NodeID 逐节点验证：计划=%d；错误=%d", len(roleAssignments), len(roleIssues))
	}

	if len(roleAssignments) > 0 {
		formatIssues, formatErr := templateapply.ValidateRoleFormatPlan(ctx, outputPath, profile, roleAssignments)
		if formatErr != nil {
			return nil, fmt.Errorf("validate final role format plan: %w", formatErr)
		}
		for _, issue := range formatIssues {
			result.VerifyResult.RepairableIssues = append(result.VerifyResult.RepairableIssues, verify.Issue{
				Kind: "role_format_validation", Severity: "error",
				Message: fmt.Sprintf("%s expected %s, actual %s", issue.Property, issue.Expected, issue.Actual), Target: issue.NodeID,
			})
		}
		if len(formatIssues) > 0 {
			result.Status = workflow.StatusManualReview
			result.VerifyResult.Passed = false
			result.VerifyResult.ComplianceStatus = "review_required"
			result.VerifyResult.ComplianceReason = "one or more stable-node template properties did not survive final serialization"
		}
		fileprocessor.FormatLogPrintf(ctx, "stable NodeID format validation: plan=%d property_errors=%d", len(roleAssignments), len(formatIssues))
		roleDiffDetails := buildWorkflowRoleFormatLogDetails(ast.Nodes, roleFormatPlan, formatIssues, roleAssignments, profile)
		fileprocessor.FormatLogRoleParaDiffs(ctx, "第5步：段落级格式差异明细（模板要求→修改后，供人工核查）", roleDiffDetails)
	}
	for _, item := range roleFormatPlan {
		if !roleFormatPlanRequiresReview(item) {
			continue
		}
		if item.Apply && (item.Flow == nil || !item.Flow.ReviewRequired) && len(item.ReviewProperties) > 0 && roleValidationAST != nil {
			if node := auditNode(*roleValidationAST, ast, item.NodeID); node != nil && len(templateapply.EffectiveReviewProperties(profile, item, node)) == 0 {
				continue
			}
		}
		result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{
			Kind: "role_review_required", Severity: "warning",
			Message: strings.Trim(strings.Join([]string{item.Reason, strings.Join(item.Evidence, "; ")}, "; "), "; "), Target: item.NodeID,
		})
	}

	// Compliance remains entirely deterministic. A former end-of-job DeepSeek
	// review serialized every issue in one prompt, which violates the one
	// subject/typed-evidence boundary and could not alter this decision anyway.
	log.Printf("[DEEPSEEK_POLICY] aggregate compliance review disabled job=%s", job.ID)

	// ── 阶段 16：确定最终状态并更新数据库 ──
	stage := workflow.StageManualReview // 默认状态：需人工审核
	downloadPath := outputPath
	if result.Status == workflow.StatusVerifiedPass { // 验证全部通过 → 状态升级为已验证
		stage = workflow.StageVerified
	}
	logWorkflowVerifyResult(ctx, "OOXML阶段验证（尚非最终结论）", result.VerifyResult)
	if pythonVisualURL != "" {
		pythonVisualDiagnosticAttempted = true
		visualSpec := workflowVisualSpec(job.CompiledTemplate.TemplateName, profile)
		log.Printf("[PYTHON_VISUAL] v2 request job=%s template=%s rules=%d output=%s", job.ID, job.CompiledTemplate.TemplateName, workflowVisualRuleCount(visualSpec), outputPath)
		visualInputSHA, hashErr := workflowTemplateSHA(outputPath)
		if hashErr != nil {
			return nil, hashErr
		}
		visualCtx, cancel := context.WithTimeout(ctx, workflowPythonVisualTimeout())
		var visualErr error
		visual, visualErr = NewPythonVisualClient(pythonVisualURL).CheckStudentPaperWithContext(
			visualCtx, outputPath, job.CompiledTemplate.TemplateName, 1, job.ID.String()+"-workflow",
			visualSpec, nil,
		)
		cancel()
		if visualErr != nil {
			log.Printf("[PYTHON_VISUAL] v2 workflow failed job=%s err=%v", job.ID, visualErr)
			fileprocessor.FormatLogPrintf(ctx, "Python视觉复核失败：%v", visualErr)
		} else if visual != nil {
			visualSHA = visualInputSHA
			log.Printf("[PYTHON_VISUAL] v2 workflow completed job=%s verdict=%s violations=%d reviews=%d", job.ID, visual.VisualVerdict, len(visual.Violations), len(visual.ReviewItems))
			fileprocessor.FormatLogPrintf(ctx, "Python视觉复核：verdict=%s violations=%d reviews=%d", visual.VisualVerdict, len(visual.Violations), len(visual.ReviewItems))
			repairs := pythonVisualRepairs(visual)
			log.Printf("[PYTHON_VISUAL] v2 repair candidates job=%s violations=%d candidates=%d", job.ID, len(visual.Violations), len(repairs))
			if len(repairs) > 0 {
				guardRes, repairErr := applyVisualRepairsWithGuards(ctx, outputPath, profile, roleAssignments, repairs, fileprocessor.ApplyVisualRepairsToFile)
				if repairErr != nil {
					log.Printf("[PYTHON_VISUAL] v2 repair failed job=%s err=%v", job.ID, repairErr)
					fileprocessor.FormatLogPrintf(ctx, "Python视觉反馈修复失败：%v", repairErr)
					if guardRes.RolledBack {
						log.Printf("[PYTHON_VISUAL] v2 repair rolled back job=%s reason=%s", job.ID, guardRes.RollbackReason)
						result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{
							Kind: "python_visual_repair_rolled_back", Severity: "warning",
							Message: guardRes.RollbackReason, Target: outputPath,
						})
					}
				} else if guardRes.RolledBack {
					log.Printf("[PYTHON_VISUAL] v2 repair rolled back job=%s reason=%s", job.ID, guardRes.RollbackReason)
					fileprocessor.FormatLogPrintf(ctx, "Python视觉反馈修复已回滚：%s", guardRes.RollbackReason)
					result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{
						Kind: "python_visual_repair_rolled_back", Severity: "warning",
						Message: guardRes.RollbackReason, Target: outputPath,
					})
				} else if guardRes.Accepted && guardRes.Applied > 0 {
					roleAssignments = guardRes.Assignments
					if len(guardRes.RoleFormatPlan) > 0 {
						roleFormatPlan = guardRes.RoleFormatPlan
					}
					log.Printf("[PYTHON_VISUAL] v2 repairs applied and guarded job=%s count=%d; rechecking", job.ID, guardRes.Applied)
					fileprocessor.FormatLogPrintf(ctx, "Python视觉反馈已应用并通过结构/角色重压校验：%d 处；开始二次确定性验证", guardRes.Applied)
					result, err = workflow.NewLoopController(nil, nil, verifier).Run(ctx, workflow.RunInput{OutputPath: outputPath})
					if err != nil {
						return nil, err
					}
					visualSHA = "" // repairs invalidate the previous rendered evidence
					postRepairSHA, hashErr := workflowTemplateSHA(outputPath)
					if hashErr != nil {
						return nil, hashErr
					}
					visualCtx2, cancel2 := context.WithTimeout(ctx, workflowPythonVisualTimeout())
					visual2, visualErr2 := NewPythonVisualClient(pythonVisualURL).CheckStudentPaperWithContext(
						visualCtx2, outputPath, job.CompiledTemplate.TemplateName, 1, job.ID.String()+"-workflow-postfix",
						workflowVisualSpec(job.CompiledTemplate.TemplateName, profile), nil,
					)
					cancel2()
					if visualErr2 != nil {
						log.Printf("[PYTHON_VISUAL] v2 post-fix verification failed job=%s err=%v", job.ID, visualErr2)
					} else if visual2 != nil {
						visual = visual2
						visualSHA = postRepairSHA
						log.Printf("[PYTHON_VISUAL] v2 post-fix completed job=%s verdict=%s violations=%d reviews=%d", job.ID, visual.VisualVerdict, len(visual.Violations), len(visual.ReviewItems))
						fileprocessor.FormatLogPrintf(ctx, "Python视觉二次复核：verdict=%s violations=%d reviews=%d", visual.VisualVerdict, len(visual.Violations), len(visual.ReviewItems))
					}
				}
			}
			if visual.VisualVerdict != "pass" {
				// A rendered document with remaining visual violations cannot be
				// advertised as verified. It remains downloadable for inspection.
				result.Status = workflow.StatusManualReview
				stage = workflow.StageManualReview
				log.Printf("[WORKFLOW_FLOW] visual gate requires manual review job=%s verdict=%s violations=%d", job.ID, visual.VisualVerdict, len(visual.Violations))
				result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{Kind: "python_visual_review", Severity: "warning", Message: fmt.Sprintf("Python视觉结果：%s，违规=%d，复核=%d", visual.VisualVerdict, len(visual.Violations), len(visual.ReviewItems)), Target: outputPath})
			}
		}
	}
	// 将最终状态、阶段、下载路径、验证结果写入数据库
	structuredComplianceLogged = true
	// OOXML compliance remains useful even if the optional visual service is
	// unavailable. Visual observations supplement, but never gate, deterministic
	// style decisions.
	if finalAST, astErr := paperast.Extract(outputPath); astErr != nil {
		result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{Kind: "structured_compliance_unavailable", Severity: "warning", Message: astErr.Error(), Target: outputPath})
		log.Printf("[STRUCTURED_COMPLIANCE] skipped job=%s reason=extract_final_ast err=%v", job.ID, astErr)
	} else {
		decisions := evaluateStructuredComplianceWithPlan(job.ID.String(), finalAST, rules, visual, roleFormatPlan)
		appendStructuredComplianceWarnings(&result.VerifyResult, decisions)
		if structuredComplianceHasFix(decisions) {
			result.Status = workflow.StatusManualReview
			stage = workflow.StageManualReview
			log.Printf("[WORKFLOW_FLOW] structured compliance requires manual review job=%s", job.ID)
		}
		log.Printf("[STRUCTURED_COMPLIANCE] job=%s nodes=%d decisions=%d visual_evidence=%t", job.ID, len(finalAST.Nodes), len(decisions), visual != nil)
	}
	// CQIE 规范：摘要页不使用模板手动空段推页的残留。role plan 已给
	// 英文摘要另起页，此处删除摘要节内纯空段（分节符/目录节不受影响）。
	// 必须放在所有确定性校验（角色格式校验、结构化合规）之后，因为删除
	// 空段会前移后续段落索引，任何依赖 assignment.Index 的定位都会错位；
	// 放在这里则只影响最终展示层，且幂等（无空段时原样返回）。
	if !transplantEnabled && profileUsesCQIEHardRules(profile) {
		cleaned, cleanErr := templateapply.CleanAbstractSectionBlankParagraphsInFile(outputPath)
		if cleanErr != nil {
			return nil, fmt.Errorf("clean abstract section blank paragraphs: %w", cleanErr)
		}
		fileprocessor.FormatLogPrintf(ctx, "摘要节空段清理：删除 %d 段", cleaned)
		// These final display-layer edits are still document mutations. Re-run
		// the deterministic loop and stable-node gate so the file being offered
		// for download is the file that was actually verified.
		if cleaned > 0 {
			result, err = workflow.NewLoopController(nil, nil, verifier).Run(ctx, workflow.RunInput{OutputPath: outputPath})
			if err != nil {
				return nil, fmt.Errorf("revalidate final display-layer edits: %w", err)
			}
			if len(roleAssignments) > 0 {
				formatIssues, formatErr := templateapply.ValidateRoleFormatPlan(ctx, outputPath, profile, roleAssignments)
				if formatErr != nil {
					return nil, fmt.Errorf("revalidate final role format plan: %w", formatErr)
				}
				if len(formatIssues) > 0 {
					result.Status = workflow.StatusManualReview
					result.VerifyResult.Passed = false
					result.VerifyResult.ComplianceStatus = "review_required"
					result.VerifyResult.ComplianceReason = "final display-layer edits did not preserve the role format plan"
				}
			}
			if finalAST, astErr := paperast.Extract(outputPath); astErr != nil {
				return nil, fmt.Errorf("revalidate final structured compliance: %w", astErr)
			} else {
				decisions := evaluateStructuredComplianceWithPlan(job.ID.String(), finalAST, rules, visual, roleFormatPlan)
				appendStructuredComplianceWarnings(&result.VerifyResult, decisions)
				if structuredComplianceHasFix(decisions) {
					result.Status = workflow.StatusManualReview
					result.VerifyResult.Passed = false
					result.VerifyResult.ComplianceStatus = "review_required"
					result.VerifyResult.ComplianceReason = "final display-layer edits still have structured compliance findings"
				}
			}
			fileprocessor.FormatLogPrintf(ctx, "最终展示层修改已重新全量校验：通过门禁=%t", result.VerifyResult.Passed)
		}
	}
	// Local pagination is independent from the optional OCR/visual service.
	// 在所有后置修改（目录/封面/净化/分节页眉/本地分页/在线渲染门禁）之前留存基准快照，
	// 结束后统一运行终态三重校验（角色格式 + OOXML 结构保全 + 可见内容保全）。
	prePostMutationStructure, prePostStructErr := repaircontract.CaptureStructure(outputPath)
	prePostMutationAST, prePostASTErr := paperast.Extract(outputPath)
	postDocMutated := false
	postRolesUpdated := false
	tocRewrittenNodeIDs := map[string]bool{}
	postLedger := repaircontract.NewMutationLedger()
	for _, rw := range authorizedTextRewrites {
		mutationLedger.RecordTextRewrite(rw)
	}

	var tocNumberRepairs []paperast.TOCNumberRepair
	if !transplantEnabled && len(paperast.PlanTOCNumberRepairs(ast.Nodes)) > 0 {
		updatedRoles, numericRepairs, repairErr := repairWorkflowTOCNumbers(outputPath, sourceStructure, ast.Nodes, roleAssignments)
		if repairErr != nil {
			return nil, fmt.Errorf("repair derived TOC numbers: %w", repairErr)
		}
		roleAssignments = updatedRoles
		tocNumberRepairs = numericRepairs
		if len(numericRepairs) > 0 {
			postDocMutated = true
			postLedger.RecordTOCNumberRepairs(numericRepairs)
			mutationLedger.RecordTOCNumberRepairs(numericRepairs)
			for _, nr := range numericRepairs {
				tocRewrittenNodeIDs[nr.NodeID] = true
			}
		}
		fileprocessor.FormatLogPrintf(ctx, "目录数字前缀修复：依据正文编号修复 %d 项；标题文字和链接目标不变", len(numericRepairs))
	}
	var tcSourceRepairs []paperast.TCNumberRepair
	if !transplantEnabled {
		tcSourceRepairs, err = repairWorkflowTCNumbers(outputPath, ast.Nodes)
		if err != nil {
			return nil, fmt.Errorf("repair source TC numbers: %w", err)
		}
		if len(tcSourceRepairs) > 0 {
			postDocMutated = true
			postLedger.RecordTCNumberRepairs(tcSourceRepairs)
			mutationLedger.RecordTCNumberRepairs(tcSourceRepairs)
		}
		fileprocessor.FormatLogPrintf(ctx, "目录TC源域数字修复：依据原稿正文编号修复 %d 项，避免目录重建恢复旧数字", len(tcSourceRepairs))
	}
	var tocTitleRepairs []paperast.TOCTitleRepair
	if !transplantEnabled {
		updatedRoles, titleRepairs, titleErr := repairWorkflowTOCTitles(outputPath, roleAssignments)
		if titleErr != nil {
			fileprocessor.FormatLogPrintf(ctx, "目录标题标点同步已跳过（已回滚并交由终验复核）：%v", titleErr)
		} else {
			roleAssignments = updatedRoles
			tocTitleRepairs = titleRepairs
			if len(titleRepairs) > 0 {
				postDocMutated = true
				postLedger.RecordTOCTitleRepairs(titleRepairs)
				mutationLedger.RecordTOCTitleRepairs(titleRepairs)
				for _, tr := range titleRepairs {
					tocRewrittenNodeIDs[tr.NodeID] = true
				}
			}
			fileprocessor.FormatLogPrintf(ctx, "目录标题标点同步：依据正文标题同步 %d 项；词素、编号与链接目标不变", len(titleRepairs))
		}
	}
	if !transplantEnabled && len(tocRewrittenNodeIDs) > 0 && prePostASTErr == nil {
		if postTOCSyncAST, astErr := paperast.Extract(outputPath); astErr == nil {
			preTextByID := make(map[string]string, len(prePostMutationAST.Nodes))
			for _, n := range prePostMutationAST.Nodes {
				if n.NodeID != "" && tocRewrittenNodeIDs[n.NodeID] {
					preTextByID[n.NodeID] = n.Text
				}
			}
			for _, n := range postTOCSyncAST.Nodes {
				if !tocRewrittenNodeIDs[n.NodeID] {
					continue
				}
				preText := preTextByID[n.NodeID]
				if preText != "" && n.Text != "" && preText != n.Text {
					rw := repaircontract.AuthorizedTextRewrite{
						Before: preText,
						After:  n.Text,
						Reason: "toc_text_sync",
					}
					postLedger.RecordTextRewrite(rw)
					mutationLedger.RecordTextRewrite(rw)
				}
			}
		}
	}
	var coverTitlePlan []templateapply.CoverThesisTitlePlan
	if !transplantEnabled {
		coverTitlePlan, err = repairWorkflowCoverThesisTitles(outputPath, job.Paper.FilePath, profile)
		if err != nil {
			return nil, fmt.Errorf("repair cover thesis titles: %w", err)
		}
		if len(coverTitlePlan) > 0 {
			postDocMutated = true
		}
		fileprocessor.FormatLogPrintf(ctx, "封面真实题名独立计划：%d 项；横幅、表单题名与段落布局保留独立复核", len(coverTitlePlan))
	}
	if !transplantEnabled {
		if !phase2LayoutPolished {
			if polishReport, polishErr := templateapply.PolishPostValidationLayoutInPlaceWithReport(ctx, outputPath, profile); polishErr != nil {
				return nil, fmt.Errorf("polish post-validation layout: %w", polishErr)
			} else if polishReport.RemovedBlanks > 0 || polishReport.MergedTables > 0 {
				postDocMutated = true
				if polishReport.RemovedBlanks > 0 {
					postLedger.RecordRemovedWildBlanks(polishReport.RemovedBlanks)
					mutationLedger.RecordRemovedWildBlanks(polishReport.RemovedBlanks)
				}
				if polishReport.MergedTables > 0 {
					postLedger.RecordMergedContinuationTable(polishReport.MergedTables, polishReport.RemovedContinuationHeaders)
					mutationLedger.RecordMergedContinuationTable(polishReport.MergedTables, polishReport.RemovedContinuationHeaders)
				}
				fileprocessor.FormatLogPrintf(ctx, "后置布局净化：清理野生空行=%d；合并手工续表=%d", polishReport.RemovedBlanks, polishReport.MergedTables)
				if postAST, astErr := paperast.Extract(outputPath); astErr == nil {
					roleAssignments = syncRoleAssignmentsAfterLayoutPolish(postAST, roleAssignments)
					postRolesUpdated = true
				}
			}
		}
		builtTOCEntries, updatedAssigns, rebuildTOCErr := templateapply.RebuildManualTOCToNativeField(ctx, outputPath, profile, roleAssignments)
		if rebuildTOCErr != nil {
			return nil, fmt.Errorf("rebuild manual TOC to native field: %w", rebuildTOCErr)
		}
		roleAssignments = updatedAssigns
		if builtTOCEntries > 0 {
			postDocMutated = true
			postLedger.RecordTOCRebuild(builtTOCEntries)
			mutationLedger.RecordTOCRebuild(builtTOCEntries)
			postRolesUpdated = true
			if postTOCAST, astErr := paperast.Extract(outputPath); astErr == nil {
				roleAssignments = syncRoleAssignmentsAfterLayoutPolish(postTOCAST, roleAssignments)
			}
			fileprocessor.FormatLogPrintf(ctx, "手敲目录已转换为标准原生 Word TOC 域：生成条目=%d；已启用 updateFields 双重兜底", builtTOCEntries)
		}
		if profile != nil && profile.RulePack.DynamicChapterHeader {
			sbChanged, sbErr := templateapply.ApplyChapterSectionBreaksAndBlankLines(ctx, outputPath, profile)
			if sbErr != nil {
				return nil, fmt.Errorf("apply chapter section breaks and blank lines: %w", sbErr)
			}
			stChanged, stErr := templateapply.InjectCleanRoleStyles(ctx, outputPath, profile)
			if stErr != nil {
				return nil, fmt.Errorf("inject clean role styles: %w", stErr)
			}
			dhChanged, dhErr := templateapply.ApplyDynamicPerChapterHeadersAndFooters(ctx, outputPath, profile, 0)
			if dhErr != nil {
				return nil, fmt.Errorf("apply dynamic per-chapter headers: %w", dhErr)
			}
			if sbChanged > 0 || stChanged > 0 || dhChanged > 0 {
				postDocMutated = true
			}
		}
	}
	tocTabRepairs, tocTabErr := repairWorkflowTOCPageTabs(outputPath)
	if tocTabErr != nil {
		return nil, fmt.Errorf("repair TOC page tabs: %w", tocTabErr)
	}
	if len(tocTabRepairs) > 0 {
		postDocMutated = true
	}
	fileprocessor.FormatLogPrintf(ctx, "目录页码制表位修复：清理 %d 项页码前的冲突制表位；保留原右制表位", len(tocTabRepairs))
	tocReport, tocErr := refreshLocalTOC(ctx, outputPath)
	if tocErr != nil || tocReport.Reason != "" {
		reason := tocReport.Reason
		if len(tocReport.Unverified) > 0 {
			reason += "; unverified entries: " + strings.Join(tocReport.Unverified, " | ")
		}
		if tocErr != nil {
			reason = tocErr.Error()
		}
		result.VerifyResult.RepairableIssues = append(result.VerifyResult.RepairableIssues, verify.Issue{Kind: "toc_page_cache_unverified", Severity: "warning", Message: reason, Target: outputPath})
		result.VerifyResult.Passed = false
		result.Status = workflow.StatusManualReview
		result.VerifyResult.ComplianceStatus = "review_required"
	}
	if tocReport.Changed {
		postDocMutated = true
		postLedger.RecordTOCPageCacheRefresh()
		mutationLedger.RecordTOCPageCacheRefresh()
	}
	logReason := tocReport.Reason
	if logReason == "" && tocErr != nil {
		logReason = tocErr.Error()
	}
	fileprocessor.FormatLogPrintf(ctx, "本地目录页码：条目=%d 已验证=%d 缓存修改=%t 复核原因=%s", tocReport.Entries, tocReport.Verified, tocReport.Changed, logReason)
	if !transplantEnabled && profile != nil && profile.RulePack.DynamicChapterHeader && profile.RulePack.DuplexPageThreshold > 0 && tocReport.PageCount >= profile.RulePack.DuplexPageThreshold {
		if dhChanged, dhErr := templateapply.ApplyDynamicPerChapterHeadersAndFooters(ctx, outputPath, profile, tocReport.PageCount); dhErr != nil {
			return nil, fmt.Errorf("switch duplex headers for >=%d pages: %w", profile.RulePack.DuplexPageThreshold, dhErr)
		} else if dhChanged > 0 {
			postDocMutated = true
		}
	}
	if gateRepaired, gateErr := runOnlineRenderLayoutGate(ctx, outputPath, profile, roleAssignments, &result); gateErr != nil {
		return nil, fmt.Errorf("online render layout gate: %w", gateErr)
	} else if gateRepaired {
		postDocMutated = true
		if postGateAST, astErr := paperast.Extract(outputPath); astErr == nil {
			writtenAST = postGateAST
		}
	}
	if !transplantEnabled && postDocMutated {
		verifyFinalPostMutationDeliverable(ctx, postMutationGuardInput{
			OutputPath:      outputPath,
			Profile:         profile,
			Contract:        contract,
			Ledger:          postLedger,
			RoleAssignments: roleAssignments,
			PreStruct:       prePostMutationStructure,
			PreStructErr:    prePostStructErr,
			PreAST:          prePostMutationAST,
			PreASTErr:       prePostASTErr,
		}, &result)
	}
	fileprocessor.FormatLogPrintf(ctx, "授权变更账本（MutationLedger SSOT）：%s", mutationLedger.SummaryJSON())
	// No document mutations are allowed beyond this point. Bind all final
	// evidence to the exact bytes offered for download.
	if err := collectWorkflowFinalPDF(ctx, outputPath, &result); err != nil {
		return nil, err
	}
	finalSHA, hashErr := workflowTemplateSHA(outputPath)
	if hashErr != nil {
		return nil, hashErr
	}
	if pythonVisualURL != "" && visualSHA != finalSHA {
		visual = nil
		visualSHA = ""
		visualCtx, cancel := context.WithTimeout(ctx, workflowPythonVisualTimeout())
		fresh, visualErr := NewPythonVisualClient(pythonVisualURL).CheckStudentPaperWithContext(
			visualCtx, outputPath, job.CompiledTemplate.TemplateName, 1, job.ID.String()+"-final-audit",
			workflowVisualSpec(job.CompiledTemplate.TemplateName, profile), nil)
		cancel()
		if visualErr != nil {
			fileprocessor.FormatLogPrintf(ctx, "最终文件视觉验证未完成：%v", visualErr)
		} else if fresh != nil {
			visual, visualSHA = fresh, finalSHA
		}
	}
	// A renderer must not silently change the artifact it was asked to inspect.
	// If it does, the hash mismatch below leaves its observations untrusted.
	finalSHA, hashErr = workflowTemplateSHA(outputPath)
	if hashErr != nil {
		return nil, hashErr
	}
	if err := s.verifyWorkflowFormatBindings(ctx, &job, diagnosis); err != nil {
		failureAlreadyPersisted = true
		return nil, err
	}
	finalAST, finalErr := paperast.Extract(outputPath)
	if finalErr != nil {
		return nil, fmt.Errorf("extract final rule audit: %w", finalErr)
	}
	fileprocessor.FormatLogPrintf(ctx, "最终目录链接与标题核验：问题=%d", applyTOCIntegrityGate(&result, finalAST.Nodes))
	if !transplantEnabled && postRolesUpdated && profile != nil && len(roleAssignments) > 0 {
		roleFormatPlan = templateapply.BuildRoleFormatPlan(profile, roleAssignments)
	}
	audit := buildWorkflowRuleAuditWithTOCRepairs(profile, rules, roleFormatPlan, ast, writtenAST, finalAST, finalSHA, visualSHA, visual, tocTitleRepairs)
	appendCaptionBindingAudit(&audit, outputPath, profile, roleAssignments, finalAST)
	appendTOCNumberRepairAudit(&audit, tocNumberRepairs, finalAST.Nodes)
	appendTOCPageTabAudit(&audit, tocTabRepairs, finalAST.Nodes)
	appendTCNumberRepairAudit(&audit, tcSourceRepairs, finalAST.Nodes)
	appendTOCTitleRepairAudit(&audit, tocTitleRepairs, finalAST.Nodes)
	appendCoverThesisTitleAudit(&audit, outputPath, coverTitlePlan)
	appendNumberedMathSplitAudit(&audit, outputPath, numberedMathSplits)
	verifyRunningRequirements(&audit, outputPath, job.CompiledTemplate.SourceFilePath, finalAST)
	audit.Writer = "in_place_role_plan"
	if transplantEnabled {
		audit.Writer = "template_transplant"
	}
	if err := attachWorkflowRuleAudit(&result, audit); err != nil {
		return nil, err
	}
	var matrixRenderAudit *renderverify.LayoutAuditReport
	if result.VerifyResult.RenderResult != nil {
		matrixRenderAudit = result.VerifyResult.RenderResult.LayoutAudit
	}
	if matrix, matrixErr := verify.EvaluateComplianceMatrix(ctx, outputPath, profile, roleAssignments, matrixRenderAudit); matrixErr != nil {
		fileprocessor.FormatLogPrintf(ctx, "量化合规矩阵计算跳过：%v", matrixErr)
	} else if matrix != nil {
		result.VerifyResult.ComplianceMatrix = matrix
		fileprocessor.FormatLogPrintf(ctx, "量化合规矩阵（%s）：总通过率=%.1f%% (%d/%d) 必过全满=%t",
			matrix.Version, matrix.OverallPassRate, matrix.TotalPassed, matrix.TotalChecks, matrix.AllRequiredPassed)
	}
	completeWorkflowFormatCompliance(diagnosis, audit, result.VerifyResult, finalSHA)
	if diagnosis.PDFDiagnostics != nil && diagnosis.PDFDiagnostics.Status == formatcheck.Conflict {
		markWorkflowPDFReview(&result, "pdf_preflight_stale", diagnosis.PDFDiagnostics.Reason, outputPath)
	}
	result.VerifyResult.FormatCompliance = diagnosis
	stage = workflow.StageManualReview
	if result.Status == workflow.StatusVerifiedPass && result.VerifyResult.Passed {
		stage = workflow.StageVerified
	}
	fileprocessor.FormatLogPrintf(ctx, "最终规则审计：文件SHA=%s；规则记录=%d；视觉状态=%s；需复核=%t", finalSHA, len(audit.Entries), audit.VisualStatus, audit.NeedsReview)
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PAPER_DIAG_LOG_FULL_RULE_AUDIT")), "true") {
		fileprocessor.FormatLogPrintf(ctx, "规则来源→执行→最终验证：%s", string(result.VerifyResult.RuleAudit))
	} else {
		fileprocessor.FormatLogPrintf(ctx, "规则来源→执行→最终验证（摘要）：%s", summarizeRuleAuditForLog(audit))
	}
	if err := workflow.NewStore(s.db).UpdateJobResultCAS(ctx, job.ID, workflow.StatusRunning, result.Status, stage, downloadPath, result.VerifyResult); err != nil {
		return nil, err
	}

	// ── 阶段 16.2：聚合修正统计 ──
	// 「23 处修改 / 47 项规则 / 分类占比」由后端算一次存库，
	// 不让前端从几百 KB 的 rule_audit.entries 里硬算。
	summary := buildWorkflowJobSummaryWithSkeleton(audit, result.VerifyResult, graftReport)
	if err := s.db.WithContext(ctx).Model(&model.PaperWorkflowJob{}).Where("id = ?", job.ID).
		Update("result_summary_json", mustWorkflowJSON(summary)).Error; err != nil {
		return nil, fmt.Errorf("persist result summary: %w", err)
	}

	// ── 阶段 16.5：回写 paper 层 ──
	// v2 只写 paper_workflow_jobs，历史页与 v1 兼容接口读的是 paper 表；
	// 不回写会让 corrected_file_path 恒为空、status 永远停在 uploaded。
	// 这里是 v2 产物对外的唯一权威出口，不回退到 v1 引擎。
	if err := s.db.WithContext(ctx).Model(&model.Paper{}).Where("id = ?", job.PaperID).
		Updates(map[string]any{
			"corrected_file_path": downloadPath,
			"status":              string(result.Status),
			"latest_job_id":       job.ID,
			"updated_at":          time.Now().UTC(),
		}).Error; err != nil {
		return nil, fmt.Errorf("write back paper result: %w", err)
	}

	// ── 阶段 17：SHA256 完整性校验 ──
	// 对比源文件和输出文件的 SHA256，确认格式化确实修改了文件
	if sourceSHA, sourceErr := workflowTemplateSHA(job.Paper.FilePath); sourceErr == nil {
		if outputSHA, outputErr := workflowTemplateSHA(outputPath); outputErr == nil {
			fileprocessor.FormatLogPrintf(ctx, "源文件 SHA256：%s", sourceSHA)
			fileprocessor.FormatLogPrintf(ctx, "输出文件 SHA256：%s", outputSHA)
			fileprocessor.FormatLogPrintf(ctx, "输出是否仍是原稿逐字节副本：%t", sourceSHA == outputSHA)
		}
	}
	fileprocessor.FormatLogPrintf(ctx, "最终状态=%s；下载阶段=%s；下载路径=%s", result.Status, stage, downloadPath)
	fileprocessor.SetFormatRunLogResult(ctx, string(result.Status), string(stage))

	// ── 阶段 18：返回最终任务视图 ──
	// 重新查询数据库返回最新的任务状态（包含验证结果、下载路径等）
	return s.GetJobForUser(id, userID)
}

// buildWorkflowRoleFormatLogDetails 汇总稳定 NodeID 计划与逐属性校验残留差异，
// 生成供人工核查使用的段落级中文明细（位置 + 模板要求→修改后值 + 判定理由）。
// 对已应用模板规则的段落附带其命中规则的模板要求值（TemplateRule），使
// residual=0（应用后完全达标）时日志仍能展示"模板要求值"供人工核查。
func buildWorkflowRoleFormatLogDetails(
	nodes []paperast.Node,
	plan []templateapply.FormatPlanItem,
	issues []templateapply.RolePlanValidationIssue,
	assignments []roleclassify.Assignment,
	profile *templateprofile.Profile,
) []fileprocessor.RoleParaDetail {
	nodeByID := map[string]paperast.Node{}
	for _, node := range nodes {
		nodeByID[node.NodeID] = node
	}
	planByID := map[string]templateapply.FormatPlanItem{}
	for _, item := range plan {
		planByID[item.NodeID] = item
	}
	residualByID := map[string][]fileprocessor.RolePropDiff{}
	for _, issue := range issues {
		residualByID[issue.NodeID] = append(residualByID[issue.NodeID], fileprocessor.RolePropDiff{
			Property: issue.Property, Expected: issue.Expected, Actual: issue.Actual,
		})
	}
	details := make([]fileprocessor.RoleParaDetail, 0, len(assignments))
	for _, assignment := range assignments {
		detail := fileprocessor.RoleParaDetail{
			NodeID: assignment.NodeID, ParaIndex: assignment.Index, Role: assignment.Role,
		}
		if node, ok := nodeByID[assignment.NodeID]; ok {
			detail.Text = node.Text
		}
		if item, ok := planByID[assignment.NodeID]; ok {
			detail.Applied = item.Apply
			detail.RuleKey = item.RuleKey
			detail.Reason = item.Reason
			detail.ReviewRequired = item.Flow != nil && item.Flow.ReviewRequired
			detail.Residual = append([]fileprocessor.RolePropDiff(nil), residualByID[assignment.NodeID]...)
			if detail.Applied && item.RuleKey != "" && profile != nil {
				if rule, found := templateapply.RoleStyleRequirement(profile, item.Role, item.RuleKey); found {
					ruleCopy := rule
					detail.TemplateRule = &ruleCopy
				}
			}
		}
		details = append(details, detail)
	}
	return details
}

func roleFormatPlanRequiresReview(item templateapply.FormatPlanItem) bool {
	return !item.Apply || len(item.ReviewProperties) > 0 || (item.Flow != nil && item.Flow.ReviewRequired) || (!item.Trusted && item.Confidence < 0.85)
}

func profileUsesCQIEHardRules(profile *templateprofile.Profile) bool {
	if profile == nil {
		return false
	}
	text := strings.Join([]string{
		profile.Source,
		profile.Header.Text,
		profile.HeaderFirst.Text,
		profile.HeaderEven.Text,
		profile.RulePack.HeaderPolicy,
		profile.RulePack.OddHeaderText,
		profile.RulePack.EvenHeaderText,
	}, " ")
	return strings.Contains(text, "重庆工程学院")
}

func pythonVisualRepairs(report *PythonVisualReport) []map[string]interface{} {
	if report == nil {
		return nil
	}
	repairs := make([]map[string]interface{}, 0)
	for _, issue := range report.Violations {
		repair, ok := issue["suggestedRepair"].(map[string]interface{})
		if !ok || repair["action"] != "set_paragraph_alignment" || repair["value"] == nil {
			continue
		}
		confidence, _ := issue["confidence"].(float64)
		nodeID, _ := issue["nodeId"].(string)
		if confidence < 0.85 || nodeID == "" {
			continue
		}
		repairs = append(repairs, map[string]interface{}{
			"node_id": nodeID, "action": repair["action"], "value": repair["value"],
		})
	}
	return repairs
}

func workflowVisualRuleCount(spec map[string]interface{}) int {
	if rules, ok := spec["rules"].([]interface{}); ok {
		return len(rules)
	}
	return 0
}

// persistWorkflowContracts 将工作流中间产物持久化到数据库。
// 数据流向：内存中的 AST 快照 → paper 表的 parsed_info 字段；
// Profile / Rules / Contract → compiled_template 表的 JSON 字段。
// 这些数据供后续查询（GetJobForUser）返回给前端展示。
func (s *paperWorkflowService) persistWorkflowContracts(ctx context.Context, job model.PaperWorkflowJob, profile *templateprofile.Profile, rules templatecontract.RuleSet, ast paperast.Snapshot, contract repaircontract.Contract) error {
	// 将论文的 AST 解析结果（段落结构、标题层级等）写入 paper 表
	if err := s.db.WithContext(ctx).Model(&model.Paper{}).
		Where("id = ?", job.PaperID).
		Updates(map[string]any{
			"parsed_info": paperast.Marshal(ast), // AST 快照序列化为 JSON
			"updated_at":  time.Now().UTC(),
		}).Error; err != nil {
		return err
	}
	// 将模板 Profile、校验规则、修复合同写入 compiled_template 表
	return s.db.WithContext(ctx).Model(&model.CompiledTemplate{}).
		Where("id = ?", job.CompiledTemplateID).
		Updates(map[string]any{
			"style_profiles_json":     templateprofile.Marshal(profile), // 样式画像 JSON
			"verification_rules_json": templatecontract.Marshal(rules),  // 验证规则 JSON
			"mapping_contract_json":   repaircontract.Marshal(contract), // 修复合同 JSON
			"updated_at":              time.Now().UTC(),
		}).Error
}

func replaceSectionPagesCache(src, totalStr string) string {
	return sectionPagesCacheFieldPattern.ReplaceAllStringFunc(src, func(match string) string {
		sub := sectionPagesCacheFieldPattern.FindStringSubmatch(match)
		if len(sub) != 6 {
			return match
		}
		dirtyAttr := sub[2]
		if !strings.Contains(sub[1], "w:dirty=") && !strings.Contains(sub[3], "w:dirty=") {
			dirtyAttr = ` w:dirty="true"`
		}
		return sub[1] + dirtyAttr + sub[3] + totalStr + sub[5]
	})
}

// updateFooterSectionPagesCache 仅刷新 word/footer*.xml 中 SECTIONPAGES 动态域的缓存文本为真实正文总页数，
// 并确保 begin 节点带有 w:dirty="true"，同时完整保留动态域指令与 <w:rPr> 字体字号格式。
func updateFooterSectionPagesCache(outputPath string, total int) (bool, error) {
	if total <= 0 {
		return false, nil
	}
	pkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return false, err
	}
	totalStr := strconv.Itoa(total)
	changed := false
	for _, name := range pkg.Names() {
		if !strings.HasPrefix(name, "word/footer") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		content, ok := pkg.Get(name)
		if !ok {
			continue
		}
		src := string(content)
		if !strings.Contains(src, "SECTIONPAGES") {
			continue
		}
		updated := replaceSectionPagesCache(src, totalStr)
		if updated == src {
			continue
		}
		if err := pkg.Set(name, []byte(updated)); err != nil {
			return false, err
		}
		changed = true
	}
	if !changed {
		return false, nil
	}
	return true, pkg.Write(outputPath)
}

func repairRenderedPageFooterTotal(outputPath string, result verify.Result) (bool, error) {
	if !hasWorkflowIssue(result.RepairableIssues, "render_page_footer_total_mismatch") || result.RenderResult == nil {
		return false, nil
	}
	total := renderedBodyPageTotal(result.RenderResult.PageTexts)
	if total <= 0 {
		return false, nil
	}
	pkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return false, err
	}
	totalStr := strconv.Itoa(total)
	changed := false
	for _, name := range pkg.Names() {
		if !strings.HasPrefix(name, "word/footer") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		content, ok := pkg.Get(name)
		if !ok {
			continue
		}
		updated := string(content)
		if strings.Contains(updated, "SECTIONPAGES") {
			// SECTIONPAGES 语义精确等同正文节总页数：刷新缓存并标记 dirty，保留动态域本身。
			updated = replaceSectionPagesCache(updated, totalStr)
		} else if strings.Contains(updated, "NUMPAGES") {
			// NUMPAGES 会连带统计封面/目录，无法直接作为正文页数，故替换为已测得的正文总页数。
			updated = totalPagesFieldBlockPattern.ReplaceAllString(updated, `<w:r><w:t>`+totalStr+`</w:t></w:r>`)
		} else {
			updated = materializedTotalPagePattern.ReplaceAllString(updated, `${1}`+totalStr+`${2}`)
		}
		if updated == string(content) {
			continue
		}
		pkg.Set(name, []byte(updated))
		changed = true
	}
	if !changed {
		return false, nil
	}
	return true, pkg.Write(outputPath)
}

func replaceFirstWorkflowText(paragraph string, text string) string {
	if strings.Contains(paragraph, "<w:tab") {
		return replaceTOCTabbedWorkflowText(paragraph, text)
	}
	match := workflowTextValuePattern.FindStringSubmatchIndex(paragraph)
	if len(match) < 4 {
		return paragraph
	}
	return paragraph[:match[2]] + html.EscapeString(text) + paragraph[match[3]:]
}

func replaceTOCTabbedWorkflowText(paragraph string, text string) string {
	fields := strings.Fields(text)
	if len(fields) < 2 {
		return paragraph
	}
	page := fields[len(fields)-1]
	heading := strings.Join(fields[:len(fields)-1], " ")
	matches := workflowTextValuePattern.FindAllStringSubmatchIndex(paragraph, -1)
	if len(matches) < 2 {
		return paragraph
	}
	first := matches[0]
	last := matches[len(matches)-1]
	updated := paragraph[:last[2]] + html.EscapeString(page) + paragraph[last[3]:]
	first = workflowTextValuePattern.FindAllStringSubmatchIndex(updated, -1)[0]
	return updated[:first[2]] + html.EscapeString(heading) + updated[first[3]:]
}

func documentUsesBuiltInHeading1(outputPath string) bool {
	pkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return false
	}
	content, ok := pkg.Get("word/document.xml")
	if !ok {
		return false
	}
	s := string(content)
	return strings.Contains(s, `w:pStyle w:val="Heading1"`) || strings.Contains(s, `w:pStyle w:val="heading 1"`)
}

func repairManualCaptionFields(outputPath string, result verify.Result) (bool, error) {
	if !hasWorkflowIssue(result.Warnings, "manual_caption_not_dynamic") {
		return false, nil
	}
	pkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return false, err
	}
	content, ok := pkg.Get("word/document.xml")
	if !ok {
		return false, nil
	}
	updated, changed := replaceManualCaptionFields(string(content))
	if !changed {
		return false, nil
	}
	pkg.Set("word/document.xml", []byte(updated))
	return true, pkg.Write(outputPath)
}

func replaceManualCaptionFields(documentXML string) (string, bool) {
	changed := false
	nextBookmarkID := nextWorkflowBookmarkID(documentXML)
	lastTableBookmark := ""
	updated := workflowParagraphPattern.ReplaceAllStringFunc(documentXML, func(paragraph string) string {
		if replaced, ok := replaceContinuedTableCaptionParagraph(paragraph, lastTableBookmark); ok {
			changed = true
			return replaced
		}
		replaced, ok := replaceManualCaptionParagraph(paragraph, nextBookmarkID)
		if ok {
			changed = true
			text := strings.TrimSpace(workflowParagraphText(paragraph))
			if match := manualCaptionLinePattern.FindStringSubmatch(text); len(match) == 5 && match[1] == "\u8868" {
				lastTableBookmark = workflowCaptionBookmarkName(match[1], match[2], match[3])
			}
			nextBookmarkID++
			return replaced
		}
		return paragraph
	})
	return updated, changed
}

func replaceContinuedTableCaptionParagraph(paragraph string, bookmark string) (string, bool) {
	if bookmark == "" || strings.Contains(paragraph, "<w:instrText") {
		return paragraph, false
	}
	textRun := workflowTextRunPattern.FindStringIndex(paragraph)
	if textRun == nil {
		return paragraph, false
	}
	firstText := workflowTextValue(paragraph[textRun[0]:textRun[1]])
	match := continuedTableCaptionLinePattern.FindStringSubmatch(strings.TrimSpace(firstText))
	if len(match) != 4 {
		return paragraph, false
	}
	runStart, runEnd, ok := workflowRunBoundsContaining(paragraph, textRun[0], textRun[1])
	if !ok {
		return paragraph, false
	}
	rPr := firstRunProperties(paragraph[runStart:runEnd])
	replacement := workflowTextRun("\u7eed", rPr) +
		workflowRefFieldRuns(bookmark, "\u8868"+match[1]+"-"+match[2], rPr) +
		workflowTextRun(" "+match[3], rPr)
	return paragraph[:runStart] + replacement + paragraph[runEnd:], true
}

func replaceManualCaptionParagraph(paragraph string, bookmarkID int) (string, bool) {
	if strings.Contains(paragraph, "<w:instrText") && strings.Contains(paragraph, "SEQ") {
		return paragraph, false
	}
	textRun := workflowTextRunPattern.FindStringIndex(paragraph)
	if textRun == nil {
		return paragraph, false
	}
	firstText := workflowTextValue(paragraph[textRun[0]:textRun[1]])
	match := manualCaptionLinePattern.FindStringSubmatch(strings.TrimSpace(firstText))
	if len(match) != 5 {
		return paragraph, false
	}
	runStart, runEnd, ok := workflowRunBoundsContaining(paragraph, textRun[0], textRun[1])
	if !ok {
		return paragraph, false
	}
	rPr := firstRunProperties(paragraph[runStart:runEnd])
	bookmarkName := workflowCaptionBookmarkName(match[1], match[2], match[3])
	replacement := fmt.Sprintf(`<w:bookmarkStart w:id="%d" w:name="%s"/>`, bookmarkID, bookmarkName) +
		captionFieldRuns(match[1], match[2], match[3], "", rPr) +
		fmt.Sprintf(`<w:bookmarkEnd w:id="%d"/>`, bookmarkID) +
		workflowTextRun(" "+match[4], rPr)
	replaced := paragraph[:runStart] + replacement + paragraph[runEnd:]
	return replaced, true
}

func workflowRunBoundsContaining(paragraph string, start int, end int) (int, int, bool) {
	for _, bounds := range workflowRunPattern.FindAllStringIndex(paragraph, -1) {
		if len(bounds) == 2 && bounds[0] <= start && bounds[1] >= end {
			return bounds[0], bounds[1], true
		}
	}
	return 0, 0, false
}

func workflowTextValue(textRun string) string {
	match := workflowTextValuePattern.FindStringSubmatch(textRun)
	if len(match) != 2 {
		return ""
	}
	return html.UnescapeString(match[1])
}

func workflowParagraphText(paragraph string) string {
	var builder strings.Builder
	for _, match := range workflowTextValuePattern.FindAllStringSubmatch(paragraph, -1) {
		if len(match) == 2 {
			builder.WriteString(html.UnescapeString(match[1]))
		}
	}
	return builder.String()
}

func firstRunProperties(run string) string {
	start := strings.Index(run, "<w:rPr>")
	end := strings.Index(run, "</w:rPr>")
	if start < 0 || end < start {
		return ""
	}
	return run[start : end+len("</w:rPr>")]
}

func captionFieldRuns(label string, chapter string, ordinal string, title string, rPr string) string {
	prefix := label
	instruction := " SEQ " + label + ` \* ARABIC `
	if chapter != "" {
		prefix += chapter + "-"
		instruction = " SEQ " + label + ` \* ARABIC \s 1 `
	}
	result := workflowTextRun(prefix, rPr) +
		workflowFieldCharRun("begin", rPr) +
		workflowInstrRun(instruction, rPr) +
		workflowFieldCharRun("separate", rPr) +
		workflowTextRun(ordinal, rPr) +
		workflowFieldCharRun("end", rPr)
	if title != "" {
		result += workflowTextRun(" "+title, rPr)
	}
	return result
}

func workflowTextRun(text string, rPr string) string {
	return `<w:r>` + rPr + `<w:t xml:space="preserve">` + html.EscapeString(text) + `</w:t></w:r>`
}

func workflowInstrRun(instruction string, rPr string) string {
	return `<w:r>` + rPr + `<w:instrText xml:space="preserve">` + html.EscapeString(instruction) + `</w:instrText></w:r>`
}

func workflowFieldCharRun(fieldType string, rPr string) string {
	return `<w:r>` + rPr + `<w:fldChar w:fldCharType="` + fieldType + `"/></w:r>`
}

func repairManualCrossReferenceFields(outputPath string, result verify.Result) (bool, error) {
	if !hasWorkflowIssue(result.Warnings, "manual_cross_reference") {
		return false, nil
	}
	pkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return false, err
	}
	content, ok := pkg.Get("word/document.xml")
	if !ok {
		return false, nil
	}
	updated, changed := replaceManualCrossReferenceFields(string(content))
	if !changed {
		return false, nil
	}
	pkg.Set("word/document.xml", []byte(updated))
	return true, pkg.Write(outputPath)
}

func repairManualFormulaNumberFields(outputPath string, result verify.Result) (bool, error) {
	if !hasWorkflowIssue(result.RepairableIssues, "manual_formula_number_not_dynamic") {
		return false, nil
	}
	pkg, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return false, err
	}
	content, ok := pkg.Get("word/document.xml")
	if !ok {
		return false, nil
	}
	updated, changed := replaceManualFormulaNumberFields(string(content))
	if !changed {
		return false, nil
	}
	pkg.Set("word/document.xml", []byte(updated))
	return true, pkg.Write(outputPath)
}

func replaceManualFormulaNumberFields(documentXML string) (string, bool) {
	changed := false
	updated := workflowTablePattern.ReplaceAllStringFunc(documentXML, func(table string) string {
		if (!strings.Contains(table, "<m:oMath") && !strings.Contains(table, "<m:oMathPara")) || strings.Contains(table, " SEQ 公式 ") {
			return table
		}
		return workflowRunPattern.ReplaceAllStringFunc(table, func(run string) string {
			match := formulaNumberLinePattern.FindStringSubmatch(workflowTextValue(run))
			if len(match) != 3 {
				return run
			}
			rPr := firstRunProperties(run)
			changed = true
			return workflowTextRun("("+match[1]+"-", rPr) +
				workflowFieldCharRun("begin", rPr) +
				workflowInstrRun(" SEQ 公式 \\* ARABIC \\s 1 ", rPr) +
				workflowFieldCharRun("separate", rPr) +
				workflowTextRun(match[2], rPr) +
				workflowFieldCharRun("end", rPr) +
				workflowTextRun(")", rPr)
		})
	})
	return updated, changed
}

func finalizeGeneratedPaperDOCX(ctx context.Context, outputPath string) error {
	if strings.TrimSpace(outputPath) == "" {
		return nil
	}
	if err := fileprocessor.RepairRunningHeaders(outputPath); err != nil {
		return err
	}
	verifier := verify.NewVerifier().WithoutSchoolSpecificRules()
	for _, repair := range []func(string, verify.Result) (bool, error){
		repairManualCaptionFields,
		repairManualFormulaNumberFields,
		repairManualCrossReferenceFields,
	} {
		result, err := verifier.Verify(ctx, outputPath)
		if err != nil {
			return err
		}
		if _, err := repair(outputPath, result); err != nil {
			return err
		}
	}
	return nil
}

func replaceManualCrossReferenceFields(documentXML string) (string, bool) {
	bookmarks := workflowCaptionBookmarks(documentXML)
	if len(bookmarks) == 0 {
		return documentXML, false
	}
	changed := false
	updated := workflowParagraphPattern.ReplaceAllStringFunc(documentXML, func(paragraph string) string {
		if paragraphHasWorkflowReferenceField(paragraph) {
			return paragraph
		}
		text := strings.TrimSpace(workflowParagraphText(paragraph))
		if manualCaptionLinePattern.MatchString(text) || strings.HasPrefix(text, "续表") {
			return paragraph
		}
		replaced := workflowRunPattern.ReplaceAllStringFunc(paragraph, func(run string) string {
			runText := workflowTextValue(run)
			if runText == "" {
				return run
			}
			rPr := firstRunProperties(run)
			converted, ok := replaceCaptionReferencesInText(runText, rPr, bookmarks)
			if !ok {
				return run
			}
			changed = true
			return converted
		})
		return replaced
	})
	return updated, changed
}

func workflowCaptionBookmarks(documentXML string) map[string]string {
	bookmarks := map[string]string{}
	for _, paragraph := range workflowParagraphPattern.FindAllString(documentXML, -1) {
		text := strings.TrimSpace(workflowParagraphText(paragraph))
		match := captionReferencePattern.FindStringSubmatch(text)
		if len(match) != 4 || !strings.HasPrefix(text, match[0]) {
			continue
		}
		nameMatch := workflowBookmarkStartPattern.FindStringSubmatch(paragraph)
		if len(nameMatch) != 2 {
			continue
		}
		bookmarks[workflowCaptionReferenceKey(match[1], match[2], match[3])] = nameMatch[1]
	}
	return bookmarks
}

func replaceCaptionReferencesInText(text string, rPr string, bookmarks map[string]string) (string, bool) {
	matches := captionReferencePattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return "", false
	}
	var builder strings.Builder
	position := 0
	changed := false
	for _, match := range matches {
		if len(match) < 8 {
			continue
		}
		label := text[match[2]:match[3]]
		chapter := text[match[4]:match[5]]
		ordinal := ""
		if match[6] >= 0 && match[7] >= 0 {
			ordinal = text[match[6]:match[7]]
		}
		key := workflowCaptionReferenceKey(label, chapter, ordinal)
		bookmark := bookmarks[key]
		if bookmark == "" {
			continue
		}
		builder.WriteString(workflowTextRun(text[position:match[0]], rPr))
		display := text[match[0]:match[1]]
		builder.WriteString(workflowRefFieldRuns(bookmark, display, rPr))
		position = match[1]
		changed = true
	}
	if !changed {
		return "", false
	}
	builder.WriteString(workflowTextRun(text[position:], rPr))
	return builder.String(), true
}

func workflowRefFieldRuns(bookmark string, display string, rPr string) string {
	return workflowFieldCharRun("begin", rPr) +
		workflowInstrRun(" REF "+bookmark+` \h `, rPr) +
		workflowFieldCharRun("separate", rPr) +
		workflowTextRun(display, rPr) +
		workflowFieldCharRun("end", rPr)
}

func paragraphHasWorkflowReferenceField(paragraph string) bool {
	return strings.Contains(paragraph, " REF ") || strings.Contains(paragraph, " PAGEREF ")
}

func nextWorkflowBookmarkID(documentXML string) int {
	next := 1
	for _, match := range workflowBookmarkStartIDPattern.FindAllStringSubmatch(documentXML, -1) {
		if len(match) != 2 {
			continue
		}
		id, err := strconv.Atoi(match[1])
		if err == nil && id >= next {
			next = id + 1
		}
	}
	return next
}

func workflowCaptionBookmarkName(label string, chapter string, ordinal string) string {
	prefix := "Template_Fig"
	if label == "表" {
		prefix = "Template_Tbl"
	}
	return "_" + prefix + "_" + chapter + "_" + ordinal
}

func workflowCaptionReferenceKey(label string, chapter string, ordinal string) string {
	if ordinal == "" {
		return label + chapter
	}
	return label + chapter + "-" + ordinal
}

func renderedBodyPageTotal(pageTexts []string) int {
	maxPage := 0
	totalPDFPages := len(pageTexts)
	for _, text := range pageTexts {
		matches := renderedChineseTotalFooterPattern.FindAllStringSubmatch(strings.Join(strings.Fields(text), ""), -1)
		if len(matches) == 0 {
			continue
		}
		// 优先取页面末尾（页脚区）的最后一个合法匹配，并限制不超过 PDF 物理总页数以防正文误匹配。
		for i := len(matches) - 1; i >= 0; i-- {
			match := matches[i]
			if len(match) != 3 {
				continue
			}
			current, err := strconv.Atoi(match[1])
			if err != nil || current <= 0 || current > totalPDFPages {
				continue
			}
			if current > maxPage {
				maxPage = current
			}
			break
		}
	}
	return maxPage
}

func hasWorkflowIssue(issues []verify.Issue, kind string) bool {
	for _, issue := range issues {
		if issue.Kind == kind {
			return true
		}
	}
	return false
}

func (s *paperWorkflowService) GetJob(id string) (*WorkflowJobView, error) {
	if err := s.validateReady(context.Background()); err != nil {
		return nil, err
	}

	jobID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobID, err)
	}

	return s.getJobView("id = ?", jobID)
}

func (s *paperWorkflowService) GetJobForUser(id string, userID uuid.UUID) (*WorkflowJobView, error) {
	if err := s.validateReady(context.Background()); err != nil {
		return nil, err
	}

	jobID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobID, err)
	}

	return s.getJobView("id = ? AND user_id = ?", jobID, userID)
}

// GetJobMetaForUser 轻量查询任务元数据（不读取 verify_result_json / result_summary_json 大字段与模板全文），
// 供 /download-status、/unlock、/download、/preview 等高频接口毫秒级校验归属与产物状态。
func (s *paperWorkflowService) GetJobMetaForUser(id string, userID uuid.UUID) (*WorkflowJobView, error) {
	if err := s.validateReady(context.Background()); err != nil {
		return nil, err
	}
	jobID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobID, err)
	}
	var job model.PaperWorkflowJob
	if err := s.db.
		Select("id", "paper_id", "user_id", "compiled_template_id", "status", "stage", "download_path", "confirmed", "created_at", "updated_at").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return nil, err
	}
	view := &WorkflowJobView{
		ID:                 job.ID,
		PaperID:            job.PaperID,
		UserID:             job.UserID,
		CompiledTemplateID: job.CompiledTemplateID,
		Status:             job.Status,
		Stage:              job.Stage,
		DownloadPath:       job.DownloadPath,
		Confirmed:          job.Confirmed,
		CreatedAt:          job.CreatedAt,
		UpdatedAt:          job.UpdatedAt,
	}
	view.DownloadReady = workflowDownloadReady(job)
	if strings.TrimSpace(view.DownloadPath) != "" {
		view.DownloadURL = workflowJobDownloadURL(view.ID)
	}
	view.PreviewURL = workflowJobPreviewURL(view.ID, workflowPreviewSideOriginal)
	if view.DownloadReady {
		view.PreviewCorrectedURL = workflowJobPreviewURL(view.ID, workflowPreviewSideCorrected)
	}
	return view, nil
}

func (s *paperWorkflowService) ConfirmJob(id string, userID uuid.UUID, confirmed bool) (*WorkflowJobView, error) {
	if err := s.validateReady(context.Background()); err != nil {
		return nil, err
	}

	jobID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobID, err)
	}

	// 先校验归属（仅取状态校验所需轻量列，避免拉取巨型 verify_result_json）
	var job model.PaperWorkflowJob
	if err := s.db.Select("id", "status", "stage", "download_path", "confirmed").
		First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return nil, err
	}

	// 状态机闸口：仅终态且存在可交付修正稿（.docx）的任务才允许确认下载
	if confirmed && !WorkflowJobHasDeliverableArtifact(job.Status, job.Stage, job.DownloadPath) {
		return nil, fmt.Errorf("%w: status=%s stage=%s", ErrJobNotReadyForConfirm, job.Status, job.Stage)
	}

	// 更新确认标记（带状态 CAS 防止确认瞬间任务状态已变更）
	res := s.db.Model(&model.PaperWorkflowJob{}).
		Where("id = ? AND user_id = ? AND status = ?", jobID, userID, job.Status).
		Update("confirmed", confirmed)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, workflow.ErrJobStateConflict
	}

	return s.getJobView("id = ? AND user_id = ?", jobID, userID)
}

// GetJobDiffForUser 返回该 job 的分页差异明细。
//
// 数据源是 job 自己的 verify_result_json.rule_audit —— 不是 check_results。
// v2 闭环从不写 check_results，所以 v1 的 /papers/:id/review-diffs 对 v2 任务
// 永远是「暂无差异报告」，这也是为什么必须另开这条接口。
func (s *paperWorkflowService) GetJobDiffForUser(id string, userID uuid.UUID, opts WorkflowDiffOptions) (*WorkflowDiffPage, error) {
	if err := s.validateReady(context.Background()); err != nil {
		return nil, err
	}

	jobID, err := uuid.Parse(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobID, err)
	}

	var job model.PaperWorkflowJob
	if err := s.db.First(&job, "id = ? AND user_id = ?", jobID, userID).Error; err != nil {
		return nil, err
	}

	summary, _, _ := workflowJobSummaryFromJSON(job.ResultSummaryJSON, job.VerifyResultJSON)
	ruleAuditJSON := ""
	if raw := strings.TrimSpace(job.VerifyResultJSON); raw != "" && raw != "{}" {
		var onlyAudit struct {
			RuleAudit json.RawMessage `json:"rule_audit"`
		}
		if err := json.Unmarshal([]byte(raw), &onlyAudit); err == nil {
			ruleAuditJSON = string(onlyAudit.RuleAudit)
		}
	}

	page := BuildWorkflowDiffPage(job.ID.String(), ruleAuditJSON, summary, opts.Category, opts.Severity, opts.Page, opts.PageSize)
	return &page, nil
}

// validateReady 在执行工作流前做基础环境校验，确保上下文有效、服务实例可用。
func (s *paperWorkflowService) validateReady(ctx context.Context) error {
	// 上下文不能为空，后续数据库操作依赖有效 ctx 做超时控制与取消传播
	if ctx == nil {
		return fmt.Errorf("context is nil")
	}
	// 如果 ctx 已被取消（如客户端断开），提前终止避免无效工作
	if err := ctx.Err(); err != nil {
		return err
	}
	// 服务实例或数据库连接为空时拒绝执行，避免 nil panic
	if s == nil || s.db == nil {
		return ErrServiceUnavailable
	}
	return nil
}

// ensureWorkflowTables 确保工作流所需的数据库表已存在。
// 先修复旧版模板表的约束，再检查核心表是否存在；不存在则自动建表。
func (s *paperWorkflowService) ensureWorkflowTables(ctx context.Context) error {
	// 修复旧版 format_template（原 V1 表）的数据库约束，兼容历史数据
	if err := database.RepairLegacyFormatTemplateConstraints(s.db.WithContext(ctx)); err != nil {
		return err
	}
	// 如果三张核心工作流表均已存在，无需重复建表，直接返回
	if s.db.Migrator().HasTable(&model.CompiledTemplate{}) &&
		s.db.Migrator().HasTable(&model.PaperWorkflowJob{}) &&
		s.db.Migrator().HasTable(&model.PaperWorkflowIssue{}) {
		return nil
	}
	// 自动创建缺失的工作流表：编译模板、工作流任务、格式问题记录
	return s.db.WithContext(ctx).AutoMigrate(
		&model.CompiledTemplate{},
		&model.PaperWorkflowJob{},
		&model.PaperWorkflowIssue{},
	)
}

// workflowOutputPath 根据任务 ID 构造输出文件路径：{outputRoot}/{jobID}/final.docx。
// 每个工作流任务有独立子目录，避免多任务输出冲突。
func (s *paperWorkflowService) workflowOutputPath(jobID uuid.UUID) (string, error) {
	// 清理并解析输出根目录为绝对路径
	root, err := filepath.Abs(filepath.Clean(s.outputRoot))
	if err != nil {
		return "", err
	}
	// 输出到以 jobID 命名的子目录，文件固定命名为 final.docx
	return filepath.Join(root, jobID.String(), "final.docx"), nil
}

// buildWorkflowOutput creates the structure-preserving base document. It does
// not write paragraph formatting; RunJob's frozen FormatPlan is the sole writer.
func (s *paperWorkflowService) buildWorkflowOutput(ctx context.Context, sourcePath string, outputPath string, record model.CompiledTemplate, profile *templateprofile.Profile, transplantEnabled bool) (*templateprofile.Profile, error) {
	p, _, err := s.buildWorkflowOutputWithMode(ctx, sourcePath, outputPath, record, profile, transplantEnabled, false)
	return p, err
}

func (s *paperWorkflowService) buildWorkflowOutputWithMode(ctx context.Context, sourcePath string, outputPath string, record model.CompiledTemplate, profile *templateprofile.Profile, transplantEnabled bool, allowAutoSlot bool) (*templateprofile.Profile, bool, error) {
	p, autoSlotUsed, _, _, _, err := s.buildWorkflowOutputWithSkeleton(ctx, sourcePath, outputPath, record, "", profile, transplantEnabled, allowAutoSlot)
	return p, autoSlotUsed, err
}

func (s *paperWorkflowService) buildWorkflowOutputWithSkeleton(ctx context.Context, sourcePath string, outputPath string, record model.CompiledTemplate, paperTitle string, profile *templateprofile.Profile, transplantEnabled bool, allowAutoSlot bool) (*templateprofile.Profile, bool, *templateskeleton.GraftReport, *paperparse.ParsedPaper, *repaircontract.StructureSnapshot, error) {
	// 提取模板文件路径，用于后续分支操作
	templatePath := strings.TrimSpace(record.SourceFilePath)
	// Profile 为空时无格式参照，直接复制原文作为输出
	if profile == nil {
		return nil, false, nil, nil, nil, copyFile(sourcePath, outputPath)
	}
	// 模板路径为空 → 无法进行任何格式参照，报错
	if templatePath == "" {
		return profile, false, nil, nil, nil, fmt.Errorf("selected template path is empty")
	}
	// 防御：模板路径等于学生论文路径 → 配置错误，报错防止丢失原文
	if templatePath == sourcePath {
		return profile, false, nil, nil, nil, fmt.Errorf("selected template path incorrectly points to the student paper")
	}
	coverParsed, err := paperparse.NewParser().Parse(ctx, sourcePath)
	if err != nil {
		return profile, false, nil, nil, nil, fmt.Errorf("parse student paper for template transplant: %w", err)
	}
	if transplantEnabled && allowAutoSlot && templatecompile.IsPureCompletedThesisExemplar(templatePath) && len(coverParsed.CoverFields) >= 2 {
		fileprocessor.FormatLogPrintf(ctx, "检测到上传模板为纯往届成稿范例论文且学生原稿已有封面信息，启用分区混合重构以保护学生封面零串味。")
		transplantEnabled = false
	}
	if transplantEnabled {
		preferredSample := ""
		if profile != nil && profile.Scope != nil {
			preferredSample = profile.Scope.SelectedSample
		}
		compileOpts := templatecompile.CompileOptions{
			SchoolID:        record.SchoolID,
			TemplateName:    record.TemplateName,
			Version:         record.TemplateVersion,
			OutputDir:       filepath.Join(filepath.Dir(outputPath), "_compiled_template"),
			PreferredSample: preferredSample,
		}
		var (
			compiled        *templatecompile.CompiledTemplatePackage
			autoSlottedUsed bool
			compileErr      error
		)
		if allowAutoSlot {
			compiled, autoSlottedUsed, compileErr = templatecompile.NewCompiler().CompileAutoSlotted(ctx, templatePath, compileOpts)
		} else {
			compiled, compileErr = templatecompile.NewCompiler().Compile(ctx, templatePath, compileOpts)
		}
		if compileErr == nil && (!allowAutoSlot || autoSlottedUsed) {
			mapping, mapErr := blockmap.NewMapper().Map(compiled, coverParsed)
			if mapErr == nil && len(mapping.AmbiguousBlocks) == 0 && len(mapping.UnmappedBlocks) == 0 {
				genErr := transplant.NewTransplanter().Generate(ctx, transplant.GenerateInput{
					CompiledTemplate: compiled,
					Mapping:          mapping,
					OutputPath:       outputPath,
					SourcePath:       sourcePath,
					TemplateProfile:  profile,
				})
				if genErr == nil && (!autoSlottedUsed || generatedOutputPreservesSourceContent(ctx, coverParsed, outputPath)) {
					fileprocessor.FormatLogPrintf(ctx, "模板装配生成成功（autoSlotted=%t）；绑定=%d，生成块=%d。", autoSlottedUsed, len(mapping.Bindings), len(mapping.GeneratedBlocks))
					return profile, autoSlottedUsed, nil, coverParsed, nil, nil
				}
				if autoSlottedUsed {
					_ = os.Remove(outputPath)
					fileprocessor.FormatLogPrintf(ctx, "自动建槽装配未完整覆盖原稿或生成失败(%v)，安全回退至就地修复。", genErr)
				} else if genErr != nil {
					return profile, false, nil, nil, nil, fmt.Errorf("generate document from template skeleton: %w", genErr)
				}
			} else if autoSlottedUsed {
				fileprocessor.FormatLogPrintf(ctx, "自动建槽映射含未决块(%v)，安全回退至就地修复。", mapErr)
			} else if mapErr != nil {
				return profile, false, nil, nil, nil, fmt.Errorf("map student content to template slots: %w", mapErr)
			} else {
				return profile, false, nil, nil, nil, fmt.Errorf("template transplant requires review: ambiguous=%v unmapped=%v", mapping.AmbiguousBlocks, mapping.UnmappedBlocks)
			}
		} else if !allowAutoSlot && compileErr != nil {
			return profile, false, nil, nil, nil, fmt.Errorf("compile selected template skeleton: %w", compileErr)
		}
	}
	if err := copyFile(sourcePath, outputPath); err != nil {
		return profile, false, nil, nil, nil, err
	}
	graftReport, graftErr := templateskeleton.GraftFrontMatter(ctx, templatePath, outputPath, paperTitle, coverParsed)
	if graftErr != nil {
		fileprocessor.FormatLogPrintf(ctx, "前置骨架分区嫁接未执行(%v)，继续执行页眉与样式修复。", graftErr)
	}
	var postCoverGraftStructure *repaircontract.StructureSnapshot
	if graftReport != nil && graftReport.Changed && graftReport.CoverAction == templateskeleton.CoverActionGrafted {
		if snap, snapErr := repaircontract.CaptureStructure(outputPath); snapErr == nil {
			postCoverGraftStructure = &snap
		} else {
			return profile, false, graftReport, coverParsed, nil, fmt.Errorf("capture post-cover-graft structure: %w", snapErr)
		}
	}
	mergedFields := mergeCoverAndHeaderFields(coverParsed, paperTitle, outputPath)
	if err := fileprocessor.CopyTemplateHeaderFooter(templatePath, outputPath, mergedFields); err != nil {
		return profile, false, graftReport, coverParsed, postCoverGraftStructure, fmt.Errorf("copy template header/footer: %w", err)
	}
	if _, err := templateskeleton.FillHeaderFooterPlaceholders(outputPath, mergedFields); err != nil {
		fileprocessor.FormatLogPrintf(ctx, "页眉动态占位符填充跳过：%v", err)
	}
	fileprocessor.FormatLogPrintf(ctx, "selected DOCX copied with partitioned front-matter grafting; profile application proceeds to RunJob format stage")
	return profile, false, graftReport, coverParsed, postCoverGraftStructure, nil
}

func WorkflowTemplatePath(template model.FormatTemplate) string {
	// Only the DOCX uploaded/selected as the template is authoritative. The
	// legacy GoldenTemplatePath field is intentionally ignored.
	candidates := []string{template.FilePath}
	if template.ID != uuid.Nil {
		candidates = append(candidates, filepath.Join("uploads", "templates", template.ID.String(), "template.docx"))
	}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || !strings.EqualFold(filepath.Ext(candidate), ".docx") {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func workflowTemplateSHA(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read selected template for hash: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(content)), nil
}

// templateTransplantEnabled 判断是否可以使用「模板移植」分支（分支 A）。
// 分支 A：用模板骨架重建论文结构（Compile → Transplanter.Generate），保留模板的全部 OOXML 结构。
// 分支 B：就地修复（copyFile → ApplyTemplateProfileStylesAndPageSetup → CopyTemplateHeaderFooter），保留学生原文结构。
// 决策依据：
//   - 模板路径或 Profile 为空 → 禁用移植（无模板可参照）
//   - 模板含审阅标记（批注/修订） → 禁用移植（审阅状态会污染输出）
//   - 环境变量显式置 0/false/no/off → 强制禁用移植
//   - 模板使用了 CQRWST 规范化器或含映射锚点 → 启用移植（模板有结构化槽位）
func templateUsesNativeTransplant(templatePath string) bool {
	if strings.TrimSpace(templatePath) == "" || templateContainsReviewMarkup(templatePath) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(cqrwstTemplateTransplantEnabledEnv))) {
	case "0", "false", "no", "off":
		return false
	default:
		return transplant.UsesCQRWSTNormalizers(templatePath) || templateHasMappingAnchors(templatePath)
	}
}

func autoSlotTransplantEnabled(templatePath string, profile *templateprofile.Profile) bool {
	if strings.TrimSpace(templatePath) == "" || profile == nil || templateContainsReviewMarkup(templatePath) {
		return false
	}
	// 普通非原生锚点模板默认优先走「分区无损嫁接 + 正文原地强保真」链路，
	// 仅在显式开启 PAPER_LEGACY_AUTO_SLOT=1 时启用旧版整篇自动建槽重装。
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PAPER_LEGACY_AUTO_SLOT"))) {
	case "1", "true", "yes", "on":
	default:
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(cqrwstTemplateTransplantEnabledEnv))) {
	case "0", "false", "no", "off":
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PAPER_AUTO_SLOT_TRANSPLANT"))) {
	case "0", "false", "no", "off":
		return false
	}
	return templatecompile.SupportsAutoSlotting(templatePath)
}

func structureBlocksAutoTransplant(snapshot repaircontract.StructureSnapshot) bool {
	return snapshot.CommentReferences > 0 ||
		snapshot.CommentRangeStarts > 0 ||
		snapshot.CommentRangeEnds > 0 ||
		snapshot.CommentDefinitions > 0 ||
		len(snapshot.ProtectedPartHashes) > 0
}

func structureBlocksAutoTransplantForSource(snapshot repaircontract.StructureSnapshot, sourceDocxPath string) bool {
	return snapshot.CommentReferences > 0 ||
		snapshot.CommentRangeStarts > 0 ||
		snapshot.CommentRangeEnds > 0 ||
		snapshot.CommentDefinitions > 0 ||
		repaircontract.HasUnsupportedAutoTransplantParts(sourceDocxPath)
}

func templateTransplantEnabled(templatePath string, profile *templateprofile.Profile) bool {
	// 模板路径为空或 Profile 未配置 → 无法进行模板移植，返回 false
	if strings.TrimSpace(templatePath) == "" || profile == nil {
		return false
	}
	return templateUsesNativeTransplant(templatePath)
}

func workflowStrictTemplateTransplantEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PAPER_TEMPLATE_TRANSPLANT_ONLY"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// templateContainsReviewMarkup 检测模板是否包含审阅标记（批注/修订痕迹）。
// 含审阅标记的模板不能用作移植骨架，因为 Word 的修订/批注在 OOXML 层面
// 会生成额外的 run/段落，移植时会污染输出文档。
func templateContainsReviewMarkup(templatePath string) bool {
	// 以 ZIP 方式打开 docx 文件，解析 OOXML 包
	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		// 打不开文件视为有风险，保守返回 true 禁用移植
		return true
	}
	// 检查是否存在 word/comments.xml（批注文件），有则说明模板含批注
	if _, ok := pkg.Get("word/comments.xml"); ok {
		return true
	}
	// 遍历 word/ 下所有 XML 文件，检测修订标记
	for _, name := range pkg.Names() {
		if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		content, ok := pkg.Get(name)
		// 用正则匹配 w:ins（插入修订）、w:del（删除修订）等标记
		if ok && workflowReviewMarkupPattern.Match(content) {
			return true
		}
	}
	return false
}

// structureRequiresInPlaceRepair 判断学生论文是否包含模板移植无法保留的 OOXML 结构。
// 当学生论文含以下任一结构时，必须降级为「就地修复」分支（分支 B），
// 因为模板骨架重建（分支 A）会丢弃这些精细的 OOXML 元素。
// 每个 OR 条件代表一类无法通过模板移植保留的受保护对象：
func structureRequiresInPlaceRepair(snapshot repaircontract.StructureSnapshot) bool {
	return len(snapshot.Bookmarks) > 0 || // 书签起始标记：Word 文档内的跳转锚点，模板移植无法重建
		len(snapshot.BookmarkEnds) > 0 || // 书签结束标记：与书签起始配对，移植会丢失书签范围
		len(snapshot.Fields) > 0 || // 域代码：如自动页码 {PAGE}、目录 {TOC}、交叉引用等，移植无法保留
		snapshot.Formulas > 0 || // 公式（MathML/OMML）：数学公式对象，重建骨架会丢失公式
		snapshot.Drawings > 0 || // 绘图对象：Word 内嵌形状/图表，移植不可迁移
		snapshot.Pictures > 0 || // 图片：文档中的图片引用，模板重建可能丢失或错位
		snapshot.FootnoteReferences > 0 || // 脚注引用：正文中的脚注编号标记，移植会断连
		snapshot.EndnoteReferences > 0 || // 尾注引用：正文中的尾注编号标记，移植会断连
		snapshot.CommentReferences > 0 || // 批注引用：正文中的批注编号标记，移植会断连
		snapshot.CommentRangeStarts > 0 || // 批注范围起始：标记批注覆盖的文本起始位置
		snapshot.CommentRangeEnds > 0 || // 批注范围结束：标记批注覆盖的文本结束位置
		snapshot.FootnoteDefinitions > 0 || // 脚注定义：脚注的具体内容，移植无法迁移
		snapshot.EndnoteDefinitions > 0 || // 尾注定义：尾注的具体内容，移植无法迁移
		snapshot.CommentDefinitions > 0 || // 批注定义：批注的具体内容，移植无法迁移
		len(snapshot.Hyperlinks) > 0 || // 超链接：文档内的外部/内部链接，移植可能丢失
		len(snapshot.VerticalAlignments) > 0 || // 垂直对齐：单元格/文本的纵向对齐设置
		len(snapshot.MediaHashes) > 0 || // 媒体文件指纹：文档内嵌图片/视频的唯一标识
		len(snapshot.ReferencedImageHashes) > 0 || // 引用图片指纹：通过 rId 引用的图片资源
		len(snapshot.RelationshipTargets) > 0 || // 关系目标：OOXML .rels 文件中的外部资源引用
		len(snapshot.ProtectedPartHashes) > 0 // 受保护区域：文档保护范围内不可编辑的部分
}

// templateHasMappingAnchors 检测模板 document.xml 是否包含内容映射锚点标记。
// 锚点标记是模板中预设的占位符（如 {{title}}、{{abstract}} 等），
// 表示模板有明确的"内容槽位"，可以用移植的方式将学生内容填入对应位置。
// 有锚点的模板走分支 A（模板骨架重建）；无锚点的模板走分支 B（就地修复）。
func templateHasMappingAnchors(path string) bool {
	// 以 ZIP 方式打开 docx，获取 word/document.xml
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return false
	}
	documentXML, ok := pkg.Get("word/document.xml")
	// 用预编译正则匹配锚点标记模式（如 {{...}} 占位符）
	return ok && workflowTemplateAnchorPattern.Match(documentXML)
}

func preserveSourceDrawingGroups(sourcePath string, outputPath string, profile *templateprofile.Profile) error {
	source, err := ooxmlpkg.Open(sourcePath)
	if err != nil {
		return err
	}
	output, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return err
	}
	sourceXML, sourceOK := source.Get("word/document.xml")
	outputXML, outputOK := output.Get("word/document.xml")
	if !sourceOK || !outputOK {
		return nil
	}
	updated := string(outputXML)
	figureOrdinals := map[string]int{}
	maxWidth := templateUsableWidthEMU(profile)
	for _, bounds := range workflowAlternateContentPattern.FindAllStringIndex(string(sourceXML), -1) {
		block := normalizeWorkflowDrawingWidth(string(sourceXML)[bounds[0]:bounds[1]], maxWidth)
		if !strings.Contains(block, "<w:drawing") {
			continue
		}
		heading := precedingWorkflowHeading(string(sourceXML)[:bounds[0]])
		if heading == "" {
			continue
		}
		headingMatch := renderedHeadingPattern.FindStringSubmatch(heading)
		if len(headingMatch) != 3 {
			continue
		}
		chapter := strings.Split(headingMatch[1], ".")[0]
		figureOrdinals[chapter]++
		caption := fmt.Sprintf("\u56fe%s-%d %s", chapter, figureOrdinals[chapter], headingMatch[2])
		drawingText := compactWorkflowText(workflowParagraphText(block))
		updated = workflowParagraphPattern.ReplaceAllStringFunc(updated, func(paragraph string) string {
			text := compactWorkflowText(workflowParagraphText(paragraph))
			if drawingText != "" && text == drawingText {
				return ""
			}
			if compactWorkflowText(heading) != text {
				return paragraph
			}
			return paragraph +
				`<w:p><w:r>` + block + `</w:r></w:p>` +
				`<w:p>` + workflowTextRun(caption, "") + `</w:p>`
		})
	}
	if updated == string(outputXML) {
		return nil
	}
	output.Set("word/document.xml", []byte(updated))
	return output.Write(outputPath)
}

func normalizeWorkflowDrawingWidth(block string, maxWidth int) string {
	if maxWidth <= 0 {
		return block
	}
	extentIndex := 0
	return workflowDrawingExtentPattern.ReplaceAllStringFunc(block, func(extent string) string {
		extentIndex++
		if extentIndex > 3 {
			return extent
		}
		match := workflowDrawingExtentPattern.FindStringSubmatch(extent)
		if len(match) != 3 {
			return extent
		}
		width, widthErr := strconv.Atoi(match[1])
		height, heightErr := strconv.Atoi(match[2])
		if widthErr != nil || heightErr != nil || width <= maxWidth {
			return extent
		}
		scaledHeight := height * maxWidth / width
		extent = strings.Replace(extent, `cx="`+match[1]+`"`, fmt.Sprintf(`cx="%d"`, maxWidth), 1)
		return strings.Replace(extent, `cy="`+match[2]+`"`, fmt.Sprintf(`cy="%d"`, scaledHeight), 1)
	})
}

func templateUsableWidthEMU(profile *templateprofile.Profile) int {
	if profile == nil {
		return 0
	}
	width, widthErr := strconv.Atoi(profile.PageSetup.PageWidthTwips)
	left, leftErr := strconv.Atoi(profile.PageSetup.MarginLeftTwips)
	right, rightErr := strconv.Atoi(profile.PageSetup.MarginRightTwips)
	if widthErr != nil || leftErr != nil || rightErr != nil || width <= left+right {
		return 0
	}
	return (width - left - right) * 635
}

func precedingWorkflowHeading(prefix string) string {
	paragraphs := workflowParagraphPattern.FindAllString(prefix, -1)
	for index := len(paragraphs) - 1; index >= 0; index-- {
		text := strings.TrimSpace(workflowParagraphText(paragraphs[index]))
		if renderedHeadingPattern.MatchString(text) {
			return text
		}
	}
	return ""
}

func compactWorkflowText(text string) string {
	return strings.Join(strings.Fields(text), "")
}

func compactWorkflowLogText(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > max {
		return string(runes[:max]) + "…"
	}
	return text
}

func logWorkflowVerifyResult(ctx context.Context, label string, result verify.Result) {
	fileprocessor.FormatLogPrintf(ctx, "%s：通过=%t；合规状态=%s；原因=%s；可修复=%d；阻断=%d；警告=%d",
		label, result.Passed, result.ComplianceStatus, result.ComplianceReason,
		len(result.RepairableIssues), len(result.FatalIssues), len(result.Warnings))
	for _, issue := range result.FatalIssues {
		fileprocessor.FormatLogPrintf(ctx, "  [阻断] %s | %s | %s", issue.Kind, issue.Target, issue.Message)
	}
	for _, issue := range result.RepairableIssues {
		fileprocessor.FormatLogPrintf(ctx, "  [可修复] %s | %s | %s", issue.Kind, issue.Target, issue.Message)
	}
	for _, issue := range result.Warnings {
		fileprocessor.FormatLogPrintf(ctx, "  [警告] %s | %s | %s", issue.Kind, issue.Target, issue.Message)
	}
}

func cqrwstTemplateTransplantEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(cqrwstTemplateTransplantEnabledEnv))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return resolveCQRWSTTemplatePath() != ""
	}
}

func resolveCQRWSTTemplatePath() string {
	if configured := strings.TrimSpace(os.Getenv(cqrwstTemplatePathEnv)); configured != "" {
		return configured
	}
	if info, err := os.Stat(defaultCQRWSTTemplatePath); err == nil && !info.IsDir() {
		return defaultCQRWSTTemplatePath
	}
	return ""
}

func shouldRunCQRWSTPostFix() bool {
	return !cqrwstTemplateTransplantEnabled()
}

func buildWorkflowTemplateProfile(ctx context.Context, templatePath string) *templateprofile.Profile {
	// A template profile is deterministic OOXML evidence. Do not submit the
	// complete template profile to DeepSeek here: semantic calls are made later
	// with one bounded evidence packet per subject.
	profile, err := templateprofile.Build(ctx, templatePath, templateprofile.Options{})
	if err != nil {
		log.Printf("[WORKFLOW_TEMPLATE_PROFILE] build failed: %v", err)
		return nil
	}
	log.Printf("[WORKFLOW_TEMPLATE_PROFILE] built source=%s confidence=%.2f sections=%d styles=%d",
		profile.Source, profile.Confidence, len(profile.Sections), len(profile.Styles))
	logWorkflowTemplateProfile(filepath.Base(templatePath), templatePath, profile)
	return profile
}

func logWorkflowTemplateProfile(templateName, templatePath string, profile *templateprofile.Profile) {
	if !formatRulesDebugEnabled() || profile == nil {
		return
	}
	data, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		log.Printf("[WORKFLOW_TEMPLATE_RULES] marshal failed: %v", err)
		return
	}
	log.Printf("[WORKFLOW_TEMPLATE_RULES] template=%q path=%q final_rules=\n%s", templateName, templatePath, data)
}

// newDeepSeekSemanticBlockClient 按产品策略固定返回 nil：角色仲裁与规则候选编译
// 不再使用 AI 辅助判断，只走可测量的确定性路径。DEEPSEEK_ENABLED / cookie
// 等配置即使存在也不会重新启用；恢复前必须先通过官方 API、明确规则一致性
// 与人工留出集 A/B 三道闸门（见 docs/adr/0005-human-annotation-heldout-split.md）。
func newDeepSeekSemanticBlockClient() templateapply.SemanticAIClient {
	if creds := deepSeekCredentialsFromEnvOrFile(); creds.Enabled && creds.Cookie != "" {
		log.Printf("[DEEPSEEK_POLICY] AI-assisted judgement is disabled by policy; ignoring DEEPSEEK_ENABLED=true")
	}
	return nil
}

func generatedOutputPreservesSourceContent(ctx context.Context, source *paperparse.ParsedPaper, outputPath string) bool {
	return len(missingGeneratedSourceContent(ctx, source, outputPath)) == 0
}

var (
	graftCompareCaptionNormRegex = regexp.MustCompile(`([图表])\s*(\d+)\s*[-.．—–]\s*(\d+)`)
	sectionLabelPrefixPattern    = regexp.MustCompile(`^(?i)(?:中文摘要|摘要|关键词|abstract|key\s*words?)\s*[:：]\s*`)
)

func canonicalGraftCompareText(text string) string {
	norm := graftCompareCaptionNormRegex.ReplaceAllString(text, "${1}${2}.${3}")
	norm = strings.ToLower(norm)
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n', '\u00a0', '\u3000', ',', ';', '，', '；', '、', ':', '：':
			return -1
		}
		return r
	}, norm)
}

func missingSourceContentAfterFrontMatterGraft(ctx context.Context, source *paperparse.ParsedPaper, outputPath string, authorizedRewrites []repaircontract.AuthorizedTextRewrite) []string {
	if source == nil || len(source.ContentBlocks) == 0 {
		return nil
	}

	generated, err := paperparse.NewParser().Parse(ctx, outputPath)
	if err != nil {
		return []string{"parse generated output: " + err.Error()}
	}

	generatedText := normalizeContentText(joinContentBlockText(generated.ContentBlocks))
	if generatedText == "" {
		return []string{"generated output has no body content"}
	}
	canonicalGen := canonicalGraftCompareText(generatedText)

	authorizedAfterByCompact := make(map[string]string, len(authorizedRewrites))
	for _, rw := range authorizedRewrites {
		beforeKey := canonicalGraftCompareText(rw.Before)
		if beforeKey != "" {
			authorizedAfterByCompact[beforeKey] = normalizeContentText(rw.After)
		}
	}

	missing := make([]string, 0)
	for _, block := range source.ContentBlocks {
		if shouldSkipContentPreservationBlock(block) {
			continue
		}
		sourceText := normalizeContentText(block.Text)
		if sourceText == "" {
			continue
		}
		if afterText, ok := authorizedAfterByCompact[canonicalGraftCompareText(sourceText)]; ok {
			if afterText == "" {
				continue
			}
			sourceText = afterText
		}
		if block.Kind == "section_label" {
			remainder := stripSectionLabelPrefix(sourceText)
			if remainder == "" {
				continue
			}
			sourceText = remainder
		}
		preserved := strings.Contains(generatedText, sourceText)
		if !preserved {
			preserved = strings.Contains(canonicalGen, canonicalGraftCompareText(sourceText))
		}
		if !preserved {
			missing = append(missing, sourceText)
			if len(missing) >= 10 {
				break
			}
		}
	}
	return missing
}

func stripSectionLabelPrefix(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	loc := sectionLabelPrefixPattern.FindStringIndex(trimmed)
	if loc != nil && loc[0] == 0 {
		return strings.TrimSpace(trimmed[loc[1]:])
	}
	compact := strings.Join(strings.Fields(trimmed), "")
	switch strings.ToLower(compact) {
	case "摘要", "中文摘要", "关键词", "abstract", "keywords", "参考文献", "致谢":
		return ""
	}
	return trimmed
}

func missingGeneratedSourceContent(ctx context.Context, source *paperparse.ParsedPaper, outputPath string) []string {
	if source == nil || len(source.ContentBlocks) == 0 {
		return nil
	}

	generated, err := paperparse.NewParser().Parse(ctx, outputPath)
	if err != nil {
		return []string{"parse generated output: " + err.Error()}
	}

	generatedText := normalizeContentText(joinContentBlockText(generated.ContentBlocks))
	if generatedText == "" {
		return []string{"generated output has no body content"}
	}
	missing := make([]string, 0)
	for _, block := range source.ContentBlocks {
		if shouldSkipContentPreservationBlock(block) {
			continue
		}
		sourceText := normalizeContentText(block.Text)
		if sourceText == "" {
			continue
		}
		preserved := strings.Contains(generatedText, sourceText)
		if !preserved && isEnglishKeywordsText(sourceText) {
			preserved = strings.Contains(canonicalEnglishKeywords(generatedText), canonicalEnglishKeywords(sourceText))
		}
		if !preserved {
			missing = append(missing, sourceText)
			if len(missing) >= 10 {
				break
			}
		}
	}
	return missing
}

func isEnglishKeywordsText(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	return strings.HasPrefix(lower, "key words") || strings.HasPrefix(lower, "keywords")
}

func canonicalEnglishKeywords(text string) string {
	text = strings.ToLower(text)
	return strings.Map(func(r rune) rune {
		if r == ',' || r == ';' || r == '，' || r == '；' || r == '、' || r == ':' || r == '：' || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, text)
}

func shouldSkipContentPreservationBlock(block paperparse.ContentBlock) bool {
	text := strings.TrimSpace(block.Text)
	if text == "" {
		return true
	}
	if block.Kind == "table" {
		return true
	}
	normalized := strings.Join(strings.Fields(text), " ")
	compact := strings.Join(strings.Fields(text), "")
	if compact == "目录" {
		return true
	}
	if regexp.MustCompile(`^(摘要|关键词|Abstract|Keywords?)[:：]?[IVXLCDM\d]+$`).MatchString(compact) {
		return true
	}
	if regexp.MustCompile(`^\d+(?:\.\d+)*\S*.*\s+\d+$`).MatchString(normalized) {
		return true
	}
	if regexp.MustCompile(`^(参考文献|致谢)\s*\d+$`).MatchString(compact) {
		return true
	}
	return false
}

func joinContentBlockText(blocks []paperparse.ContentBlock) string {
	texts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		texts = append(texts, block.Text)
	}
	return strings.Join(texts, "\n")
}

func normalizeContentText(text string) string {
	normalized := strings.Join(strings.Fields(text), " ")
	return normalizeHeadingNumberSpacing(normalized)
}

func normalizeHeadingNumberSpacing(text string) string {
	var out strings.Builder
	out.Grow(len(text) + 8)
	for i := 0; i < len(text); {
		if (i == 0 || isASCIIWhitespace(text[i-1])) && text[i] >= '1' && text[i] <= '9' {
			j := i + 1
			dots := 0
			lastDot := false
			for j < len(text) && ((text[j] >= '0' && text[j] <= '9') || text[j] == '.') {
				if text[j] == '.' {
					dots++
					lastDot = true
				} else {
					lastDot = false
				}
				j++
			}
			validHeadingNumber := (dots == 0 && j-i == 1) || (dots > 0 && dots <= 2 && !lastDot)
			if validHeadingNumber {
				out.WriteString(text[i:j])
				if j < len(text) && !isASCIIWhitespace(text[j]) && !(text[j] >= '0' && text[j] <= '9') {
					out.WriteByte(' ')
				}
				i = j
				continue
			}
		}
		out.WriteByte(text[i])
		i++
	}
	return out.String()
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func (s *paperWorkflowService) getJobView(query any, args ...any) (*WorkflowJobView, error) {
	var job model.PaperWorkflowJob
	conds := append([]any{query}, args...)
	// Preload 论文与编译模板轻量列：避免拉取无关大字段，同时减少二次查询。
	if err := s.db.
		Preload("Paper", func(db *gorm.DB) *gorm.DB {
			return db.Select("id", "title", "file_name", "file_size", "file_type")
		}).
		Preload("CompiledTemplate", func(db *gorm.DB) *gorm.DB {
			return db.Select("id", "school_id", "template_name", "template_version")
		}).
		First(&job, conds...).Error; err != nil {
		return nil, err
	}

	view := &WorkflowJobView{
		ID:                 job.ID,
		PaperID:            job.PaperID,
		UserID:             job.UserID,
		CompiledTemplateID: job.CompiledTemplateID,
		Status:             job.Status,
		Stage:              job.Stage,
		DownloadPath:       job.DownloadPath,
		Confirmed:          job.Confirmed,
		PaperTitle:         job.Paper.Title,
		FileName:           job.Paper.FileName,
		FileSize:           job.Paper.FileSize,
		FileType:           job.Paper.FileType,
		SchoolName:         job.CompiledTemplate.SchoolID,
		TemplateName:       job.CompiledTemplate.TemplateName,
		TemplateVersion:    job.CompiledTemplate.TemplateVersion,
		CreatedAt:          job.CreatedAt,
		UpdatedAt:          job.UpdatedAt,
	}
	view.DownloadReady = workflowDownloadReady(job)
	if strings.TrimSpace(view.DownloadPath) != "" {
		view.DownloadURL = workflowJobDownloadURL(view.ID)
	}
	view.PreviewURL = workflowJobPreviewURL(view.ID, workflowPreviewSideOriginal)
	if view.DownloadReady {
		view.PreviewCorrectedURL = workflowJobPreviewURL(view.ID, workflowPreviewSideCorrected)
	}
	view.Summary, view.HasDiff, view.VerifyPass, view.FormatCompliance, view.ErrorMessage = projectJobViewVerifyResult(job.Status, job.ResultSummaryJSON, job.VerifyResultJSON)
	if view.Summary != nil && view.PageCount == 0 {
		view.PageCount = view.Summary.PageCount
	}
	return view, nil
}

// verifyResultViewProjection 仅解码任务视图所需的标量/诊断字段，跳过巨型 rule_audit 字节拷贝。
type verifyResultViewProjection struct {
	Passed           bool                `json:"passed"`
	ComplianceReason string              `json:"compliance_reason,omitempty"`
	RepairableIssues []json.RawMessage   `json:"repairable_issues,omitempty"`
	FatalIssues      []verify.Issue      `json:"fatal_issues,omitempty"`
	Warnings         []json.RawMessage   `json:"warnings,omitempty"`
	FormatCompliance *formatcheck.Report `json:"format_compliance,omitempty"`
	RenderResult     *struct {
		PageCount int `json:"page_count"`
	} `json:"render_result,omitempty"`
}

func projectJobViewVerifyResult(status, summaryJSON, verifyJSON string) (*WorkflowJobSummary, bool, bool, *formatcheck.Report, string) {
	var summary WorkflowJobSummary
	hasSummary := false
	if raw := strings.TrimSpace(summaryJSON); raw != "" && raw != "{}" {
		if err := json.Unmarshal([]byte(raw), &summary); err == nil {
			hasSummary = true
		}
	}
	var (
		hasDiff    bool
		verifyPass bool
		compliance *formatcheck.Report
		errMsg     string
	)
	if raw := strings.TrimSpace(verifyJSON); raw != "" && raw != "{}" {
		var proj verifyResultViewProjection
		if err := json.Unmarshal([]byte(raw), &proj); err == nil {
			verifyPass = proj.Passed
			hasDiff = len(proj.RepairableIssues) > 0 || len(proj.FatalIssues) > 0 || len(proj.Warnings) > 0
			compliance = proj.FormatCompliance
			if proj.RenderResult != nil && summary.PageCount == 0 {
				summary.PageCount = proj.RenderResult.PageCount
			}
			if status == string(workflow.StatusFailed) {
				if msg := strings.TrimSpace(proj.ComplianceReason); msg != "" {
					errMsg = msg
				} else if len(proj.FatalIssues) > 0 {
					errMsg = strings.TrimSpace(proj.FatalIssues[0].Message)
				}
			}
		}
	}
	if summary.Passed {
		verifyPass = true
	}
	if !hasSummary && summary.PageCount == 0 && !verifyPass {
		return nil, hasDiff, verifyPass, compliance, errMsg
	}
	return &summary, hasDiff, verifyPass, compliance, errMsg
}

// WorkflowJobHasDeliverableArtifact 统一判定工作流任务是否已进入可交付终态且产物路径为 .docx。
// 允许 verified_pass/verified 与 manual_review/manual_review 两种终态，拒绝上传中/补丁中/失败等中间状态。
func WorkflowJobHasDeliverableArtifact(status, stage, downloadPath string) bool {
	cleanedPath := strings.TrimSpace(downloadPath)
	if cleanedPath == "" || !strings.EqualFold(filepath.Ext(cleanedPath), ".docx") {
		return false
	}
	switch workflow.Status(strings.TrimSpace(status)) {
	case workflow.StatusVerifiedPass:
		return strings.TrimSpace(stage) == workflow.StageVerified
	case workflow.StatusManualReview:
		return strings.TrimSpace(stage) == workflow.StageManualReview
	default:
		return false
	}
}

// workflowDownloadReady 检查任务是否具备可下载的终态 .docx 产物文件。
func workflowDownloadReady(job model.PaperWorkflowJob) bool {
	if !WorkflowJobHasDeliverableArtifact(job.Status, job.Stage, job.DownloadPath) {
		return false
	}
	info, err := os.Stat(job.DownloadPath)
	return err == nil && !info.IsDir()
}

func workflowJobDownloadURL(id uuid.UUID) string {
	return "/api/v2/jobs/" + id.String() + "/download"
}

const (
	workflowPreviewSideOriginal  = "original"
	workflowPreviewSideCorrected = "corrected"
)

// workflowJobPreviewURL 指向只读预览接口。预览只校验登录与归属，不参与计费。
func workflowJobPreviewURL(id uuid.UUID, side string) string {
	return "/api/v2/jobs/" + id.String() + "/preview?side=" + side
}

// workflowJobSummaryFromJSON 读取聚合统计；老任务没有 result_summary_json，
// 退化为只从 verify_result_json 里取 page_count / passed，绝不现场重算统计。
func workflowJobSummaryFromJSON(summaryJSON, verifyJSON string) (*WorkflowJobSummary, bool, bool) {
	summary, hasDiff, verifyPass, _, _ := projectJobViewVerifyResult("", summaryJSON, verifyJSON)
	return summary, hasDiff, verifyPass
}

func workflowJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func copyFile(src string, dst string) error {
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return ErrInvalidPaperUpload
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}

	in, err := os.Open(filepath.Clean(src))
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(filepath.Clean(dst))
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// prepareRoleEvidenceDOCX deliberately returns the original upload. PDF
// coordinates are evidence about the student's current layout, so a "safe"
// normalization copy would still be the wrong rendered document.
func prepareRoleEvidenceDOCX(sourcePath string) (string, error) {
	info, err := os.Stat(sourcePath)
	if err != nil {
		return "", fmt.Errorf("stat source DOCX: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("source DOCX is not a regular file")
	}
	return sourcePath, nil
}

// syncRoleAssignmentsAcrossInPlaceTextRewrite 在保持段落总数不变的原地文本改写（如清洗伪缩进、编号/交叉引用改写）前后，
// 通过同位段落映射同步刷新无 w14:paraId 段落的新 NodeID/Text/ContextKey，防止后续 FormatPlan 因文本哈希变化而漏刷格式。
func syncRoleAssignmentsAcrossInPlaceTextRewrite(beforeAST, afterAST paperast.Snapshot, assignments []roleclassify.Assignment) []roleclassify.Assignment {
	if len(assignments) == 0 {
		return assignments
	}
	collectParas := func(nodes []paperast.Node) []paperast.Node {
		var paras []paperast.Node
		for _, n := range nodes {
			if n.NodeType == "paragraph" && (n.SourcePart == "" || n.SourcePart == "word/document.xml") {
				paras = append(paras, n)
			}
		}
		return paras
	}
	beforeParas := collectParas(beforeAST.Nodes)
	afterParas := collectParas(afterAST.Nodes)
	if len(beforeParas) == 0 || len(beforeParas) != len(afterParas) {
		return assignments
	}

	afterCtxKeys := paperast.ParagraphContextKeys(afterAST.Nodes)
	byOldNodeID := make(map[string]paperast.Node, len(beforeParas))
	byOldIndex := make(map[int]paperast.Node, len(beforeParas))
	for i := range beforeParas {
		afterNode := afterParas[i]
		byOldNodeID[strings.ToUpper(beforeParas[i].NodeID)] = afterNode
		byOldIndex[beforeParas[i].Index] = afterNode
	}

	updated := append([]roleclassify.Assignment(nil), assignments...)
	for i := range updated {
		nextNode, ok := byOldNodeID[strings.ToUpper(updated[i].NodeID)]
		if !ok && updated[i].Index >= 0 {
			nextNode, ok = byOldIndex[updated[i].Index]
		}
		if !ok {
			continue
		}
		updated[i].NodeID = nextNode.NodeID
		updated[i].Text = nextNode.Text
		updated[i].Index = nextNode.Index
		if ck, hasCK := afterCtxKeys[nextNode.Index]; hasCK {
			updated[i].ContextKey = ck
		}
	}
	return updated
}

// syncRoleAssignmentsAfterLayoutPolish 在后置布局净化（删空行/合并续表）或原生 TOC 重建后，
// 按稳定 NodeID（非 P: 前缀兜底 ID 时按顺序匹配同文本）保留原有 roleAssignments 的语义角色与保护决策，
// 仅更新 Index、Text 与 ContextKey，并丢弃已被合法删除的段落。
func syncRoleAssignmentsAfterLayoutPolish(postAST paperast.Snapshot, prev []roleclassify.Assignment) []roleclassify.Assignment {
	if len(prev) == 0 {
		return prev
	}
	afterCtxKeys := paperast.ParagraphContextKeys(postAST.Nodes)
	byNodeID := make(map[string]paperast.Node, len(postAST.Nodes))
	byText := make(map[string][]paperast.Node)
	for _, n := range postAST.Nodes {
		if n.NodeType != "paragraph" || (n.SourcePart != "" && n.SourcePart != "word/document.xml") {
			continue
		}
		upperID := strings.ToUpper(strings.TrimSpace(n.NodeID))
		if upperID != "" {
			byNodeID[upperID] = n
		}
		if !strings.HasPrefix(upperID, "P:") {
			byText[n.Text] = append(byText[n.Text], n)
		}
	}
	usedIDs := make(map[string]bool, len(prev))
	updated := make([]roleclassify.Assignment, 0, len(prev))
	for _, a := range prev {
		upperID := strings.ToUpper(strings.TrimSpace(a.NodeID))
		var nextNode paperast.Node
		ok := false
		if upperID != "" {
			if candidate, found := byNodeID[upperID]; found && !usedIDs[upperID] {
				nextNode = candidate
				ok = true
			}
		}
		if !ok && !strings.HasPrefix(upperID, "P:") {
			if queue := byText[a.Text]; len(queue) > 0 {
				nextNode = queue[0]
				byText[a.Text] = queue[1:]
				ok = true
			}
		}
		if !ok {
			continue
		}
		if idKey := strings.ToUpper(strings.TrimSpace(nextNode.NodeID)); idKey != "" {
			usedIDs[idKey] = true
		}
		a.NodeID = nextNode.NodeID
		a.Index = nextNode.Index
		a.Text = nextNode.Text
		if ck, hasCK := afterCtxKeys[nextNode.Index]; hasCK {
			a.ContextKey = ck
		}
		updated = append(updated, a)
	}
	return updated
}

func mergeCoverAndHeaderFields(parsed *paperparse.ParsedPaper, paperTitle string, outputPath string) map[string]string {
	merged := map[string]string{}
	if parsed != nil {
		for k, v := range parsed.CoverFields {
			if strings.TrimSpace(v) != "" {
				merged[k] = v
			}
		}
	}
	if detected, err := templateskeleton.DetectStudentFrontMatter(context.Background(), outputPath, paperTitle, parsed, nil); err == nil && detected != nil {
		for k, v := range detected.ExtractedFields {
			if strings.TrimSpace(v) != "" {
				if _, exists := merged[k]; !exists {
					merged[k] = v
				}
			}
		}
	}
	// 同时补充常见中文别名供 CopyTemplateHeaderFooter 兼容读取
	aliasMap := map[string]string{
		"title":   "题目",
		"major":   "专业",
		"college": "学院",
		"author":  "姓名",
		"year":    "届",
	}
	for canon, cnKey := range aliasMap {
		if v := strings.TrimSpace(merged[canon]); v != "" {
			if _, exists := merged[cnKey]; !exists {
				merged[cnKey] = v
			}
		} else if v := strings.TrimSpace(merged[cnKey]); v != "" {
			merged[canon] = v
		}
	}
	return merged
}

// protectGraftedFrontMatterAssignments 将分区嫁接生成的封面、声明、补齐标题/目录及同段双样式摘要/关键词节点标记为受保护骨架，
// 避免被后续单一样式 FormatPlan 覆盖，并确保 CheckRoleFormatPlan 幂等复检差异为 0。
func protectGraftedFrontMatterAssignments(nodes []paperast.Node, assignments []roleclassify.Assignment, outputPath string, graftReport *templateskeleton.GraftReport) []roleclassify.Assignment {
	if graftReport == nil || !graftReport.Changed || len(assignments) == 0 {
		return assignments
	}
	frontTopLevelParas := 0
	if graftReport.ProtectedFrontElementCount > 0 {
		if pkg, err := ooxmlpkg.Open(outputPath); err == nil {
			if rawDoc, ok := pkg.Get("word/document.xml"); ok {
				if spans, spanErr := roleclassify.ExtractBodyChildSpans(string(rawDoc)); spanErr == nil {
					countedElems := 0
					for _, sp := range spans {
						if sp.LocalName != "p" && sp.LocalName != "tbl" && sp.LocalName != "sdt" {
							continue
						}
						if countedElems >= graftReport.ProtectedFrontElementCount {
							break
						}
						countedElems++
						if sp.LocalName == "p" {
							frontTopLevelParas++
						}
					}
				}
			}
		}
	}

	preservedTexts := map[string]bool{}
	for _, txt := range graftReport.PreservedInlinePrefixes {
		key := strings.Join(strings.Fields(strings.TrimSpace(txt)), "")
		if key != "" {
			preservedTexts[key] = true
		}
	}

	paraOrdinalByID := make(map[string]int, len(nodes))
	nodeByID := make(map[string]paperast.Node, len(nodes))
	ordinal := 0
	for _, n := range nodes {
		nodeByID[strings.ToUpper(n.NodeID)] = n
		if n.NodeType == "paragraph" && (n.SourcePart == "" || n.SourcePart == "word/document.xml") {
			paraOrdinalByID[strings.ToUpper(n.NodeID)] = ordinal
			ordinal++
		}
	}

	out := append([]roleclassify.Assignment(nil), assignments...)
	for i := range out {
		upperID := strings.ToUpper(out[i].NodeID)
		node, ok := nodeByID[upperID]
		if !ok {
			continue
		}
		if node.NodeType != "paragraph" || (node.SourcePart != "" && node.SourcePart != "word/document.xml") {
			continue
		}
		ord, hasOrd := paraOrdinalByID[upperID]
		compactText := strings.Join(strings.Fields(strings.TrimSpace(node.Text)), "")
		protect := false
		if hasOrd && ord < frontTopLevelParas {
			protect = true
		} else if compactText != "" && preservedTexts[compactText] {
			protect = true
		}
		if protect {
			out[i].ReviewReason = "template_skeleton_preserved"
			out[i].Trusted = false
			out[i].Confidence = 0
		}
	}
	return out
}
