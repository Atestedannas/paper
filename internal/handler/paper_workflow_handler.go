package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/core/formatcheck"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/middleware"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
	"gorm.io/gorm"
)

const paperWorkflowDownloadNotReadyMessage = "job not ready for download"
const paperWorkflowNotConfirmedMessage = "请先预览并确认修改内容无误后再下载修正稿"
const defaultPaperWorkflowDownloadRoot = "uploads/workflow_outputs"
const (
	defaultWorkflowMaxUploadBytes  int64 = 50 * 1024 * 1024 // 50MB
	workflowMultipartOverheadBytes int64 = 2 * 1024 * 1024  // 2MB 表单字段及 multipart 边界预留
	maxWorkflowBatchBodyBytes      int64 = 500 * 1024 * 1024
)

func workflowMaxUploadBytes() int64 {
	raw := strings.TrimSpace(os.Getenv("MAX_WORKFLOW_UPLOAD_BYTES"))
	if raw == "" {
		return defaultWorkflowMaxUploadBytes
	}
	val, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || val <= 0 {
		return defaultWorkflowMaxUploadBytes
	}
	return val
}

func enforceWorkflowUploadBodyLimit(c *gin.Context, maxPayloadBytes int64) {
	if c == nil || c.Request == nil || c.Request.Body == nil || maxPayloadBytes <= 0 {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxPayloadBytes)
}

func isRequestBodyTooLarge(err error) bool {
	if err == nil {
		return false
	}
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

func formatUploadLimitMessage(prefix string, maxBytes int64) string {
	if maxBytes >= 1024*1024 && maxBytes%(1024*1024) == 0 {
		return fmt.Sprintf("%s，单文件不能超过 %dMB", prefix, maxBytes/(1024*1024))
	}
	return fmt.Sprintf("%s，单文件不能超过 %d 字节", prefix, maxBytes)
}

type PaperWorkflowHandler struct {
	svc          service.PaperWorkflowService
	downloadRoot string
	promoCodes   *service.PromoCodeService
	guard        *service.DownloadAccessGuard
	emailSvc     *service.EmailService
	paymentCfg   *config.Config
}

func NewPaperWorkflowHandler(svc service.PaperWorkflowService) *PaperWorkflowHandler {
	return NewPaperWorkflowHandlerWithDownloadRoot(svc, defaultPaperWorkflowDownloadRoot)
}

func NewPaperWorkflowHandlerWithDownloadRoot(svc service.PaperWorkflowService, root string) *PaperWorkflowHandler {
	return &PaperWorkflowHandler{
		svc:          svc,
		downloadRoot: root,
		promoCodes:   service.NewPromoCodeService(database.DB),
		guard:        service.NewDownloadAccessGuard(database.DB),
		emailSvc:     service.NewEmailService(),
	}
}

// SetPaymentConfig 注入启动配置以便支付渠道状态感知环境变量兜底。
func (h *PaperWorkflowHandler) SetPaymentConfig(cfg *config.Config) {
	if h != nil {
		h.paymentCfg = cfg
	}
}

func (h *PaperWorkflowHandler) emailService() *service.EmailService {
	if h.emailSvc == nil {
		h.emailSvc = service.NewEmailService()
	}
	return h.emailSvc
}

func (h *PaperWorkflowHandler) enabledChannels() map[string]bool {
	return service.NewPaymentService(h.paymentCfg).GetEnabledPaymentChannels()
}

// accessGuard 惰性初始化：测试里可能构造没有 database.DB 的 handler。
func (h *PaperWorkflowHandler) accessGuard() *service.DownloadAccessGuard {
	if h.guard == nil {
		h.guard = service.NewDownloadAccessGuard(database.DB)
	}
	return h.guard
}

// freeChecksRemaining 返回用户剩余免费额度，供前端展示「还剩 N 次免费下载」。
func (h *PaperWorkflowHandler) freeChecksRemaining(userID uuid.UUID) int {
	var user model.User
	if err := database.DB.Select("free_checks").First(&user, "id = ?", userID).Error; err != nil {
		return 0
	}
	return user.FreeChecks
}

func (h *PaperWorkflowHandler) CompileTemplate(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	if _, ok := authenticatedUserID(c); !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	maxBytes := workflowMaxUploadBytes()
	enforceWorkflowUploadBodyLimit(c, maxBytes+workflowMultipartOverheadBytes)

	file, err := c.FormFile("template")
	if err != nil {
		if isRequestBodyTooLarge(err) {
			utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage("上传模板文件过大", maxBytes), "")
			return
		}
		file, err = c.FormFile("file")
	}
	if err != nil {
		if isRequestBodyTooLarge(err) {
			utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage("上传模板文件过大", maxBytes), "")
			return
		}
		utils.ErrorResponse(c, http.StatusBadRequest, "请选择要上传的模板文件", err.Error())
		return
	}
	if file.Size <= 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "上传的模板文件为空，请重新选择", "")
		return
	}
	if file.Size > maxBytes {
		utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage("上传模板文件过大", maxBytes), "")
		return
	}
	if !strings.EqualFold(filepath.Ext(file.Filename), ".docx") {
		utils.ErrorResponse(c, http.StatusBadRequest, "仅支持上传 .docx 格式的模板文件，请先另存为 .docx", "")
		return
	}
	safeName := filepath.Base(file.Filename)
	inputDir := filepath.Join("uploads", "workflow_templates")
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建模板目录失败，请稍后重试", err.Error())
		return
	}
	inputPath := filepath.Join(inputDir, uuid.New().String()+"_"+safeName)
	if err := c.SaveUploadedFile(file, inputPath); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存模板文件失败，请稍后重试", err.Error())
		return
	}
	if err := ooxmlpkg.Validate(inputPath); err != nil {
		_ = os.Remove(inputPath)
		utils.ErrorResponse(c, http.StatusBadRequest, "模板文件格式无效或已损坏，请上传有效的 .docx 文件（若由 .doc/.wps 改名而来，请先用 Word 另存为 .docx）", err.Error())
		return
	}

	template, err := h.svc.CompileTemplate(c.Request.Context(), service.CompileTemplateInput{
		SchoolID:     strings.TrimSpace(c.PostForm("school_id")),
		TemplateName: strings.TrimSpace(c.PostForm("template_name")),
		Version:      strings.TrimSpace(c.PostForm("version")),
		FilePath:     inputPath,
	})
	if err != nil {
		_ = os.Remove(inputPath)
		h.respondWorkflowError(c, err)
		return
	}

	utils.CreatedResponse(c, "template compiled", gin.H{
		"template":    template,
		"template_id": template.ID.String(),
	})
}

func (h *PaperWorkflowHandler) CreatePaperJob(c *gin.Context) {
	log.Printf("[WORKFLOW_FLOW] create upload request path=%s method=%s python_url=%q", c.Request.URL.Path, c.Request.Method, service.PythonVisualServiceURL())
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	maxBytes := workflowMaxUploadBytes()
	enforceWorkflowUploadBodyLimit(c, maxBytes+workflowMultipartOverheadBytes)

	// 方案 A：创建任务不收费。
	// 用户可以先跑、先看对比、满意了再付——收费统一在下载环节（AccessGuard）。
	// 卡密/订单不再在此时核销，避免「付了钱却没生成出可用文件」的坏体验。
	file, err := c.FormFile("paper")
	if err != nil {
		if isRequestBodyTooLarge(err) {
			utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage("上传论文文件过大", maxBytes), "")
			return
		}
		file, err = c.FormFile("file")
	}
	if err != nil {
		if isRequestBodyTooLarge(err) {
			utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage("上传论文文件过大", maxBytes), "")
			return
		}
		utils.ErrorResponse(c, http.StatusBadRequest, "请选择要上传的论文文件", err.Error())
		return
	}
	if file.Size <= 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "上传的论文文件为空，请重新选择", "")
		return
	}
	if file.Size > maxBytes {
		utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage("上传论文文件过大", maxBytes), "")
		return
	}
	if !strings.EqualFold(filepath.Ext(file.Filename), ".docx") {
		utils.ErrorResponse(c, http.StatusBadRequest, "仅支持上传 .docx 格式的 Word 文档，请先在 Word/WPS 中另存为 .docx", "")
		return
	}

	complianceContext, err := formatcheck.DecodeContext(c.PostForm("compliance_context"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "合规上下文参数无效", err.Error())
		return
	}
	safeName := filepath.Base(file.Filename)
	storedName := uuid.New().String() + "_" + safeName
	inputDir := filepath.Join("uploads", "workflow_inputs", userID.String())
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "准备上传目录失败，请稍后重试", err.Error())
		return
	}
	inputPath := filepath.Join(inputDir, storedName)
	if err := c.SaveUploadedFile(file, inputPath); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存论文文件失败，请稍后重试", err.Error())
		return
	}
	if err := ooxmlpkg.Validate(inputPath); err != nil {
		_ = os.Remove(inputPath)
		utils.ErrorResponse(c, http.StatusBadRequest, "文件格式无效或已损坏：请上传有效的 .docx 文档（若由 .doc/.wps 直接改扩展名而来，请先另存为 .docx）", err.Error())
		return
	}
	var templateID uuid.UUID
	raw := strings.TrimSpace(c.PostForm("template_id"))
	if raw == "" {
		_ = os.Remove(inputPath)
		utils.ErrorResponse(c, http.StatusBadRequest, "请选择学校模板", "template_id is required")
		return
	}
	templateID, err = resolveWorkflowFormatTemplateID(raw, c.PostForm("document_type"))

	if err != nil {
		_ = os.Remove(inputPath)
		utils.ErrorResponse(c, http.StatusBadRequest, "所选学校模板无效，请重新选择模板", err.Error())
		return
	}

	job, err := h.svc.CreatePaperJob(c.Request.Context(), service.CreatePaperJobInput{
		ComplianceContext: complianceContext,
		UserID:            userID,
		FormatTemplateID:  templateID,
		Title:             strings.TrimSpace(c.PostForm("title")),
		FilePath:          inputPath,
		FileName:          safeName,
		FileSize:          file.Size,
		FileType:          "docx",
	})
	if err != nil {
		_ = os.Remove(inputPath)
		h.respondWorkflowError(c, err)
		return
	}
	log.Printf("[WORKFLOW_FLOW] create upload accepted job=%s paper=%s compiled_template=%s file=%s", job.ID, job.PaperID, job.CompiledTemplateID, inputPath)

	utils.CreatedResponse(c, "paper job created", h.jobResponse(job))
}

func resolveWorkflowFormatTemplateID(raw string, documentType string) (uuid.UUID, error) {
	if id, err := uuid.Parse(strings.TrimSpace(raw)); err == nil {
		if id == uuid.Nil {
			return uuid.Nil, fmt.Errorf("template_id must be a nonzero template UUID")
		}
		return id, nil
	}
	universityID, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || universityID <= 0 {
		return uuid.Nil, fmt.Errorf("template_id must be a template UUID or university ID")
	}

	query := database.DB.Where("university_id = ? AND is_active = ? AND is_public = ? AND owner_user_id IS NULL", universityID, true, true)
	if documentType = strings.TrimSpace(documentType); documentType != "" {
		query = query.Where("document_type = ?", documentType)
	} else {
		query = query.Where("document_type = ?", "本科论文")
	}
	var preferredTemplates []model.FormatTemplate
	if err := query.Order("updated_at DESC").Find(&preferredTemplates).Error; err != nil {
		return uuid.Nil, err
	}
	for _, template := range preferredTemplates {
		if service.WorkflowTemplatePath(template) != "" {
			return template.ID, nil
		}
	}
	var templates []model.FormatTemplate
	if err := database.DB.Where("university_id = ? AND is_active = ? AND is_public = ? AND owner_user_id IS NULL", universityID, true, true).
		Order("updated_at DESC").Find(&templates).Error; err != nil {
		return uuid.Nil, err
	}
	for _, template := range templates {
		if service.WorkflowTemplatePath(template) != "" {
			return template.ID, nil
		}
	}
	return uuid.Nil, fmt.Errorf("学校 %d 的模板文件缺失，请联系管理员上传模板", universityID)
}

func (h *PaperWorkflowHandler) authorizePaperJob(c *gin.Context, userID uuid.UUID) (uuid.UUID, uuid.UUID, error) {
	if config, err := service.GetSystemSettingService().GetPaymentConfig(); err == nil {
		if free, _ := config["is_check_free"].(bool); free {
			return uuid.Nil, uuid.Nil, nil
		}
	}
	var user model.User
	if err := database.DB.Select("role", "is_free_user").First(&user, "id = ?", userID).Error; err == nil && (user.IsFreeUser || service.UserHasAdminRole(c.Request.Context(), database.DB, userID, user.Role) || service.IsAdminRole(c.GetString("role"))) {
		return uuid.Nil, uuid.Nil, nil
	}

	if value := strings.TrimSpace(c.PostForm("promo_grant_id")); value != "" {
		grantID, err := uuid.Parse(value)
		if err != nil {
			return uuid.Nil, uuid.Nil, service.ErrPromoGrantInvalid
		}
		if _, err := h.promoCodes.ValidateGrant(c.Request.Context(), grantID, userID, "check_and_fix"); err != nil {
			return uuid.Nil, uuid.Nil, err
		}
		return grantID, uuid.Nil, nil
	}

	if value := strings.TrimSpace(c.PostForm("order_id")); value != "" {
		orderID, err := uuid.Parse(value)
		if err != nil {
			return uuid.Nil, uuid.Nil, errors.New("支付订单无效")
		}
		var order model.Order
		if err := database.DB.Where("id = ? AND user_id = ? AND payment_status = ? AND used_at IS NULL", orderID, userID, "paid").First(&order).Error; err == nil {
			if order.ServiceType == "" || order.ServiceType == "check_and_fix" {
				return uuid.Nil, orderID, nil
			}
		}
	}
	return uuid.Nil, uuid.Nil, errors.New("请先完成支付或使用体验卡密")
}

func (h *PaperWorkflowHandler) consumePaperJobAccess(c *gin.Context, userID, paperID, grantID, orderID uuid.UUID) error {
	if grantID != uuid.Nil {
		return h.promoCodes.BindGrant(c.Request.Context(), grantID, userID, paperID)
	}
	if orderID != uuid.Nil {
		now := time.Now()
		result := database.DB.Model(&model.Order{}).
			Where("id = ? AND user_id = ? AND payment_status = ? AND used_at IS NULL", orderID, userID, "paid").
			Updates(map[string]interface{}{"paper_id": paperID, "used_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("支付订单已使用")
		}
	}
	return nil
}

type workflowJobMetaLoader interface {
	GetJobMetaForUser(id string, userID uuid.UUID) (*service.WorkflowJobView, error)
}

type workflowAsyncRunner interface {
	RunJobAsync(ctx context.Context, id string, userID uuid.UUID) (*service.WorkflowJobView, error)
}

func (h *PaperWorkflowHandler) loadJobMetaForUser(jobID string, userID uuid.UUID) (*service.WorkflowJobView, error) {
	if loader, ok := h.svc.(workflowJobMetaLoader); ok {
		return loader.GetJobMetaForUser(jobID, userID)
	}
	return h.svc.GetJobForUser(jobID, userID)
}

func shouldRunWorkflowAsync(c *gin.Context) bool {
	if q := strings.ToLower(strings.TrimSpace(c.Query("async"))); q != "" {
		return q == "true" || q == "1"
	}
	return strings.EqualFold(strings.TrimSpace(os.Getenv("WORKFLOW_RUN_ASYNC")), "true")
}

func (h *PaperWorkflowHandler) RunJob(c *gin.Context) {
	log.Printf("[WORKFLOW_FLOW] run request job=%s python_url=%q", c.Param("job_id"), service.PythonVisualServiceURL())
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	if shouldRunWorkflowAsync(c) {
		if asyncSvc, ok := h.svc.(workflowAsyncRunner); ok {
			job, err := asyncSvc.RunJobAsync(c.Request.Context(), c.Param("job_id"), userID)
			if err != nil {
				log.Printf("[WORKFLOW_FLOW] async run failed job=%s err=%v", c.Param("job_id"), err)
				h.respondWorkflowError(c, err)
				return
			}
			c.JSON(http.StatusAccepted, gin.H{
				"code": http.StatusAccepted,
				"msg":  "job run accepted",
				"data": h.jobResponse(job),
			})
			return
		}
	}

	job, err := h.svc.RunJob(c.Request.Context(), c.Param("job_id"), userID)
	if err != nil {
		log.Printf("[WORKFLOW_FLOW] run failed job=%s err=%v", c.Param("job_id"), err)
		h.respondWorkflowError(c, err)
		return
	}
	log.Printf("[WORKFLOW_FLOW] run completed job=%s status=%s stage=%s download=%q ready=%t", job.ID, job.Status, job.Stage, job.DownloadPath, job.DownloadReady)

	utils.SuccessResponse(c, "job run completed", h.jobResponse(job))
}

func (h *PaperWorkflowHandler) GetJob(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	job, err := h.svc.GetJobForUser(c.Param("job_id"), userID)
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}

	utils.SuccessResponse(c, "job found", job)
}

// GetJobDiff GET /api/v2/jobs/:job_id/diff
//
// 返回分页差异明细。为什么必须分页：一次 RunJob 的 rule_audit 是
// 「规则 × 节点」，真实论文上轻松上千条，整包返回会有几百 KB。
// ConfirmJob PATCH /api/v2/jobs/:job_id/confirm
//
// 前端「我已确认修改内容无误」勾选后调用，仅校验登录+归属，永不收费。
// 确认后 DownloadJob 才会放行下载修正稿。
func (h *PaperWorkflowHandler) ConfirmJob(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	var req struct {
		Confirmed bool `json:"confirmed"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}

	job, err := h.svc.ConfirmJob(c.Param("job_id"), userID, req.Confirmed)
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}

	utils.SuccessResponse(c, "job confirmation updated", gin.H{
		"job":       job,
		"confirmed": job != nil && job.Confirmed,
	})
}

// GetTemplateProfile 返回模板提取规则与待审核清单（缺失/冲突/低置信），用于前端确认弹窗展示。
func (h *PaperWorkflowHandler) GetTemplateProfile(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}
	view, err := h.svc.GetTemplateProfileForReview(c.Request.Context(), c.Param("template_id"), userID, h.isRequestAdmin(c, userID))
	if err != nil {
		h.respondTemplateWorkflowError(c, err)
		return
	}
	utils.SuccessResponse(c, "success", view)
}

// ConfirmTemplateProfile 保存用户核对补全后的模板权威规则，供后续论文格式化任务优先使用。
func (h *PaperWorkflowHandler) ConfirmTemplateProfile(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}
	if c.Request == nil || c.Request.Body == nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid template profile confirmation payload", "request body is empty")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, "request body too large", err.Error())
			return
		}
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid template profile confirmation payload", err.Error())
		return
	}
	trimmed := bytes.TrimSpace(rawBody)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] != '{' {
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid template profile confirmation payload", "request body must be a non-null JSON object")
		return
	}
	var req service.ConfirmTemplateProfileInput
	if err := json.Unmarshal(trimmed, &req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid template profile confirmation payload", err.Error())
		return
	}
	req.TemplateID = c.Param("template_id")
	req.UserID = userID
	req.IsAdmin = h.isRequestAdmin(c, userID)
	view, err := h.svc.ConfirmTemplateProfile(c.Request.Context(), req)
	if err != nil {
		h.respondTemplateWorkflowError(c, err)
		return
	}
	utils.SuccessResponse(c, "template profile confirmed", view)
}

func (h *PaperWorkflowHandler) GetJobDiff(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	diff, err := h.svc.GetJobDiffForUser(c.Param("job_id"), userID, service.WorkflowDiffOptions{
		Category: strings.TrimSpace(c.Query("category")),
		Severity: strings.TrimSpace(c.Query("severity")),
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}

	utils.SuccessResponse(c, "job diff", diff)
}

func (h *PaperWorkflowHandler) DownloadJob(c *gin.Context) {
	log.Printf("[WORKFLOW_FLOW] download request job=%s", c.Param("job_id"))
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	job, err := h.loadJobMetaForUser(c.Param("job_id"), userID)
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}
	if job == nil || !jobDownloadReady(job) {
		detail := "generated DOCX is not available"
		if job != nil {
			detail = fmt.Sprintf("status=%s stage=%s download_path=%q download_ready=%t", job.Status, job.Stage, job.DownloadPath, job.DownloadReady)
		}
		log.Printf("[WORKFLOW_DOWNLOAD] not ready job=%s %s", c.Param("job_id"), detail)
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, detail)
		return
	}
	if !jobConfirmedForDownload(job) {
		autoConfirmed := false
		if database.DB != nil {
			if st, stErr := h.accessGuard().GetDownloadStatus(c.Request.Context(), job.ID, userID); stErr == nil && st.Unlocked {
				if confirmedJob, confirmErr := h.svc.ConfirmJob(c.Param("job_id"), userID, true); confirmErr == nil {
					if confirmedJob != nil {
						job = confirmedJob
					}
					autoConfirmed = true
					log.Printf("[WORKFLOW_DOWNLOAD] auto-confirmed already-unlocked job=%s user=%s", c.Param("job_id"), userID)
				} else {
					log.Printf("[WORKFLOW_DOWNLOAD] auto-confirm failed for unlocked job=%s err=%v", c.Param("job_id"), confirmErr)
				}
			}
		}
		if !autoConfirmed {
			log.Printf("[WORKFLOW_DOWNLOAD] rejected unconfirmed job=%s status=%s stage=%s", c.Param("job_id"), job.Status, job.Stage)
			utils.ErrorResponse(c, http.StatusConflict, paperWorkflowNotConfirmedMessage, "job_not_confirmed")
			return
		}
	}

	safePath, ok := h.safeDownloadPath(job.DownloadPath)
	if !ok {
		log.Printf("[WORKFLOW_DOWNLOAD] unsafe or missing path job=%s path=%q root=%q", c.Param("job_id"), job.DownloadPath, h.downloadRoot)
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "download path is missing, outside the download root, or the file does not exist")
		return
	}

	// 计费闸口：订单 / 卡密 / 免费额度 / 会员 / 管理员。
	// 同一个 job 在 30 分钟防断网有效期内不重复扣费，过期或重新上传需重新获取授权。
	if database.DB == nil {
		log.Printf("[WORKFLOW_DOWNLOAD] database unavailable; billing check skipped job=%s", c.Param("job_id"))
		c.FileAttachment(safePath, filepath.Base(safePath))
		return
	}

	var access service.DownloadAccessResult
	if rawPromoCode := strings.TrimSpace(c.Query("promo_code")); rawPromoCode != "" {
		if !middleware.AllowRedeemAttempt(c) {
			return
		}
		access, err = h.accessGuard().UnlockWithPromoCode(c.Request.Context(), job.ID, userID, rawPromoCode)
		if err != nil {
			respondPromoRedeemError(c, userID, err)
			return
		}
	} else if rawGrantID := strings.TrimSpace(c.Query("promo_grant_id")); rawGrantID != "" {
		grantID, parseErr := uuid.Parse(rawGrantID)
		if parseErr != nil {
			utils.ErrorResponse(c, http.StatusBadRequest, service.ErrPromoGrantInvalid.Error(), "")
			return
		}
		access, err = h.accessGuard().AuthorizeWithPromoGrant(c.Request.Context(), job.ID, userID, grantID)
		if err != nil {
			if errors.Is(err, service.ErrPromoGrantInvalid) {
				utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
				return
			}
			utils.ErrorResponse(c, http.StatusInternalServerError, "download access check failed", err.Error())
			return
		}
	} else {
		access, err = h.accessGuard().Authorize(c.Request.Context(), job.ID, userID)
		if err != nil {
			log.Printf("[WORKFLOW_DOWNLOAD] access check failed job=%s err=%v", c.Param("job_id"), err)
			utils.ErrorResponse(c, http.StatusInternalServerError, "download access check failed", err.Error())
			return
		}
	}

	if !access.Granted {
		channels := h.enabledChannels()
		accepts := []string{"promo_code", "free_quota"}
		if channels["wechat"] {
			accepts = append(accepts, "wechat")
		}
		if channels["alipay"] {
			accepts = append(accepts, "alipay")
		}
		// 402 带上价格与可用方式，前端据此弹支付/卡密/免费额度入口。
		c.JSON(http.StatusPaymentRequired, gin.H{
			"code":           http.StatusPaymentRequired,
			"msg":            access.Reason,
			"error":          "payment_required",
			"service_type":   "paper_download",
			"price":          access.Price,
			"job_id":         job.ID.String(),
			"free_remaining": h.accessGuard().EffectiveFreeQuotaRemaining(c.Request.Context(), userID),
			"channels":       channels,
			"accepts":        accepts,
		})
		return
	}
	_ = h.accessGuard().RecordDownloadHit(c.Request.Context(), job.ID, userID)
	log.Printf("[WORKFLOW_DOWNLOAD] access granted job=%s source=%s idempotent=%t", c.Param("job_id"), access.Source, access.Idempotent)

	c.FileAttachment(safePath, filepath.Base(safePath))
	log.Printf("[WORKFLOW_FLOW] download served job=%s path=%s", c.Param("job_id"), safePath)
}

// GetDownloadStatus GET /api/v2/jobs/:job_id/download-status
// 只读查询该任务在 30 分钟窗口内是否已解锁、售价、用户剩余免费次数、可用支付渠道及邮箱投递能力。
func (h *PaperWorkflowHandler) GetDownloadStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	c.Header("Pragma", "no-cache")
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	job, err := h.loadJobMetaForUser(c.Param("job_id"), userID)
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}
	if job == nil || !jobDownloadReady(job) {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	_, fileExists := h.safeDownloadPath(job.DownloadPath)
	channels := h.enabledChannels()
	emailEnabled := h.emailService().IsEnabled()

	var userEmail string
	if database.DB != nil {
		var user model.User
		if err := database.DB.Select("email").First(&user, "id = ?", userID).Error; err == nil {
			if !strings.HasSuffix(strings.ToLower(user.Email), "@example.com") {
				userEmail = user.Email
			}
		}
	}

	if database.DB == nil {
		utils.SuccessResponse(c, "获取成功", gin.H{
			"unlocked":             true,
			"confirmed":            job.Confirmed,
			"file_expired":         !fileExists,
			"is_free_service":      true,
			"is_privileged":         false,
			"free_quota_remaining":  0,
			"paper_quota_remaining": 0,
			"price":                 0,
			"has_unused_paid_order": false,
			"channels":              channels,
			"email_enabled":        emailEnabled,
			"default_email":        userEmail,
		})
		return
	}

	status, err := h.accessGuard().GetDownloadStatus(c.Request.Context(), job.ID, userID)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取下载状态失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", gin.H{
		"unlocked":             status.Unlocked,
		"confirmed":            job.Confirmed,
		"source":               status.Source,
		"expires_at":           status.ExpiresAt,
		"remaining_seconds":    status.RemainingSeconds,
		"file_expired":         !fileExists,
		"is_free_service":      status.IsFreeService,
		"is_privileged":         status.IsPrivileged,
		"free_quota_remaining":  status.FreeQuotaRemaining,
		"paper_quota_remaining": status.PaperQuotaRemaining,
		"price":                 status.Price,
		"has_unused_paid_order": status.HasUnusedPaidOrder,
		"channels":              channels,
		"email_enabled":        emailEnabled,
		"default_email":        userEmail,
	})
}

// UnlockDownload POST /api/v2/jobs/:job_id/unlock
// 统一下载解锁入口：支持 free_quota / promo_code / order / direct（限免或特权），并支持同时发附件到 QQ 邮箱。
func (h *PaperWorkflowHandler) UnlockDownload(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	var req struct {
		Mode      string `json:"mode" binding:"required"`
		PromoCode string `json:"promo_code"`
		OrderID   string `json:"order_id"`
		SendEmail bool   `json:"send_email"`
		Email     string `json:"email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数不正确", err.Error())
		return
	}

	job, err := h.loadJobMetaForUser(c.Param("job_id"), userID)
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}
	if job == nil || !jobDownloadReady(job) {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}
	safePath, fileOK := h.safeDownloadPath(job.DownloadPath)
	if !fileOK {
		utils.ErrorResponse(c, http.StatusGone, "该修正稿文件已超过保存期限并被系统清理，请重新上传论文生成", "")
		return
	}
	if !jobConfirmedForDownload(job) {
		confirmedJob, confirmErr := h.svc.ConfirmJob(c.Param("job_id"), userID, true)
		if confirmErr != nil {
			h.respondJobLookupError(c, confirmErr)
			return
		}
		if confirmedJob != nil {
			job = confirmedJob
		}
		log.Printf("[WORKFLOW_UNLOCK] auto-confirmed deliverable job=%s user=%s", c.Param("job_id"), userID)
	}

	var recipientEmail string
	if req.SendEmail {
		if !h.emailService().IsEnabled() {
			utils.ErrorResponse(c, http.StatusBadRequest, "系统尚未启用邮箱投递功能，请先直接下载", "")
			return
		}
		recipientEmail, err = service.ValidateRecipientEmail(req.Email)
		if err != nil {
			utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
			return
		}
	}

	if database.DB == nil {
		utils.SuccessResponse(c, "解锁成功", gin.H{
			"unlocked": true,
			"source":   model.DownloadSourceFreeService,
		})
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	var access service.DownloadAccessResult
	switch mode {
	case "free_quota", "direct":
		access, err = h.accessGuard().UnlockWithFreeQuota(c.Request.Context(), job.ID, userID)
	case "quota_balance":
		access, err = h.accessGuard().UnlockWithQuotaBalance(c.Request.Context(), job.ID, userID)
	case "promo_code":
		if !middleware.AllowRedeemAttempt(c) {
			return
		}
		access, err = h.accessGuard().UnlockWithPromoCode(c.Request.Context(), job.ID, userID, req.PromoCode)
	case "order":
		var orderUUID uuid.UUID
		if strings.TrimSpace(req.OrderID) != "" {
			orderUUID, err = uuid.Parse(strings.TrimSpace(req.OrderID))
			if err != nil {
				utils.ErrorResponse(c, http.StatusBadRequest, "无效的订单 ID", "")
				return
			}
		}
		access, err = h.accessGuard().UnlockWithOrder(c.Request.Context(), job.ID, userID, orderUUID)
	default:
		utils.ErrorResponse(c, http.StatusBadRequest, "不支持的解锁方式", mode)
		return
	}

	if err != nil {
		if errors.Is(err, service.ErrPromoCodeInvalid) || errors.Is(err, service.ErrPromoCodeLimit) {
			respondPromoRedeemError(c, userID, err)
			return
		}
		if errors.Is(err, service.ErrInsufficientQuota) ||
			strings.Contains(err.Error(), "订单") || strings.Contains(err.Error(), "支付") {
			utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
			return
		}
		utils.ErrorResponse(c, http.StatusInternalServerError, "服务器处理失败，请稍后重试", err.Error())
		return
	}

	if !access.Granted {
		c.JSON(http.StatusPaymentRequired, gin.H{
			"code":           http.StatusPaymentRequired,
			"msg":            access.Reason,
			"error":          "payment_required",
			"price":          access.Price,
			"free_remaining": h.freeChecksRemaining(userID),
			"channels":       h.enabledChannels(),
		})
		return
	}

	emailQueued := false
	emailMessage := ""
	if req.SendEmail && recipientEmail != "" {
		emailQueued = true
		emailMessage = fmt.Sprintf("修正稿正在发送至 %s，请注意查收", recipientEmail)
		paperTitle := h.lookupPaperTitle(job.PaperID)
		targetJobID := job.ID.String()
		emailSvc := h.emailService()
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[WORKFLOW_EMAIL] async send panic recovered job=%s to=%s panic=%v\n%s", targetJobID, recipientEmail, r, debug.Stack())
				}
			}()
			if emailSvc == nil {
				log.Printf("[WORKFLOW_EMAIL] async send skipped job=%s to=%s reason=email_service_nil", targetJobID, recipientEmail)
				return
			}
			sendCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if sendErr := emailSvc.SendPaperAttachment(sendCtx, recipientEmail, paperTitle, safePath); sendErr != nil {
				log.Printf("[WORKFLOW_EMAIL] async send failed job=%s to=%s err=%v", targetJobID, recipientEmail, sendErr)
				return
			}
			log.Printf("[WORKFLOW_EMAIL] async send ok job=%s to=%s", targetJobID, recipientEmail)
		}()
	}

	utils.SuccessResponse(c, "解锁成功", gin.H{
		"unlocked":      true,
		"source":        access.Source,
		"expires_at":    access.ExpiresAt,
		"idempotent":    access.Idempotent,
		"email_queued":  emailQueued,
		"email_message": emailMessage,
	})
}

// SendJobEmail POST /api/v2/jobs/:job_id/send-email
// 为已在 30 分钟窗口内解锁的任务补发修正稿附件到指定邮箱。
func (h *PaperWorkflowHandler) SendJobEmail(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	var req struct {
		Email string `json:"email" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请输入接收邮箱地址", err.Error())
		return
	}
	recipient, err := service.ValidateRecipientEmail(req.Email)
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
		return
	}

	job, err := h.svc.GetJobForUser(c.Param("job_id"), userID)
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}
	if job == nil || !jobDownloadReady(job) {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}
	if !jobConfirmedForDownload(job) {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowNotConfirmedMessage, "job_not_confirmed")
		return
	}
	safePath, fileOK := h.safeDownloadPath(job.DownloadPath)
	if !fileOK {
		utils.ErrorResponse(c, http.StatusGone, "该修正稿文件已超过保存期限并被系统清理，请重新上传生成", "")
		return
	}

	if database.DB != nil {
		status, err := h.accessGuard().GetDownloadStatus(c.Request.Context(), job.ID, userID)
		if err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "校验下载授权失败", err.Error())
			return
		}
		if !status.Unlocked {
			utils.ErrorResponse(c, http.StatusPaymentRequired, "请先完成下载解锁后再发送到邮箱", "")
			return
		}
	}

	paperTitle := h.lookupPaperTitle(job.PaperID)
	if err := h.emailService().SendPaperAttachment(c.Request.Context(), recipient, paperTitle, safePath); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
		return
	}
	utils.SuccessResponse(c, fmt.Sprintf("修正稿已成功发送至 %s", recipient), gin.H{"email": recipient})
}

func (h *PaperWorkflowHandler) lookupPaperTitle(paperID uuid.UUID) string {
	if database.DB == nil || paperID == uuid.Nil {
		return ""
	}
	var paper model.Paper
	if err := database.DB.Select("title", "file_name").First(&paper, "id = ?", paperID).Error; err == nil {
		if strings.TrimSpace(paper.Title) != "" {
			return paper.Title
		}
		return strings.TrimSuffix(paper.FileName, filepath.Ext(paper.FileName))
	}
	return ""
}

// PreviewJob GET /api/v2/jobs/:job_id/preview?side=original|corrected
//
// 预览只校验「登录 + 归属」，永不收费；下载才走计费闸口。
// 与 DownloadJob 的关键差异：
//   - Content-Disposition 用 inline（不是 attachment），浏览器直接渲染
//   - 不加 Cache-Control: public，避免修正稿被中间缓存
// canPreviewCorrectedDocx 只读校验当前用户是否已解锁修正稿（不扣次数、不核销订单）。
// database.DB == nil 的无库单测/纯本地模式与 DownloadJob 保持一致默认放行。
func (h *PaperWorkflowHandler) canPreviewCorrectedDocx(ctx context.Context, job *service.WorkflowJobView, userID uuid.UUID) (bool, float64) {
	if database.DB == nil || job == nil {
		return true, 0
	}
	st, err := h.accessGuard().GetDownloadStatus(ctx, job.ID, userID)
	if err != nil || st == nil {
		if err != nil {
			log.Printf("[WORKFLOW_PREVIEW] access status check failed job=%s err=%v", job.ID, err)
		}
		return false, 0
	}
	return st.Unlocked || st.IsFreeService || st.IsPrivileged, st.Price
}

func (h *PaperWorkflowHandler) PreviewJob(c *gin.Context) {
	if h == nil || h.svc == nil {
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "")
		return
	}

	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}

	job, err := h.loadJobMetaForUser(c.Param("job_id"), userID)
	if err != nil {
		h.respondJobLookupError(c, err)
		return
	}
	if job == nil {
		utils.ErrorResponse(c, http.StatusNotFound, "job not found", "")
		return
	}

	side := strings.ToLower(strings.TrimSpace(c.DefaultQuery("side", "original")))
	var sourcePath string
	switch side {
	case "original":
		// 原稿路径不在 job 视图里，回查 paper 表。
		sourcePath, err = h.originalPaperPath(job.PaperID)
		if err != nil {
			utils.ErrorResponse(c, http.StatusNotFound, "original paper not found", err.Error())
			return
		}
	case "corrected":
		if !jobDownloadReady(job) {
			utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, "corrected file is not ready")
			return
		}
		sourcePath = job.DownloadPath
	default:
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid side", "side must be original or corrected")
		return
	}

	safePath, ok := h.safePreviewPath(sourcePath)
	if !ok {
		utils.ErrorResponse(c, http.StatusNotFound, "preview file not found", "")
		return
	}

	// 修正稿默认走 PDF 预览（防止未解锁用户抓包直接保存完整可编辑 .docx）；原稿保持默认 docx。
	defaultFormat := "docx"
	if side == "corrected" {
		defaultFormat = "pdf"
	}
	previewFormat := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", defaultFormat)))
	switch previewFormat {
	case "", "docx":
		if side == "corrected" {
			allowed, price := h.canPreviewCorrectedDocx(c.Request.Context(), job, userID)
			if !allowed {
				c.JSON(http.StatusPaymentRequired, gin.H{
					"code":            http.StatusPaymentRequired,
					"msg":             "未解锁修正稿仅支持 PDF 预览，解锁后可预览或下载 Word 成品",
					"error":           "docx_preview_requires_unlock",
					"job_id":          job.ID.String(),
					"price":           price,
					"preview_pdf_url": fmt.Sprintf("/api/v2/jobs/%s/preview?side=corrected&format=pdf", job.ID.String()),
				})
				return
			}
		}
		c.Header("Content-Disposition", formatPreviewContentDispositionWithExt(safePath, ".docx"))
		c.Header("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
		c.Header("Cache-Control", "private, no-store")
		c.File(safePath)
		log.Printf("[WORKFLOW_PREVIEW] served job=%s side=%s format=docx path=%s", c.Param("job_id"), side, safePath)
	case "pdf":
		needWatermark := false
		if side == "corrected" {
			allowed, _ := h.canPreviewCorrectedDocx(c.Request.Context(), job, userID)
			needWatermark = !allowed
		}
		h.servePreviewPDF(c, safePath, side, needWatermark)
		log.Printf("[WORKFLOW_PREVIEW] served job=%s side=%s format=pdf watermark=%t path=%s", c.Param("job_id"), side, needWatermark, safePath)
	default:
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid format", "format must be docx or pdf")
	}
}

// originalPaperPath 只读 paper 表拿原稿路径，不做任何写操作。
func (h *PaperWorkflowHandler) originalPaperPath(paperID uuid.UUID) (string, error) {
	var paper model.Paper
	if err := database.DB.Select("id", "file_path").First(&paper, "id = ?", paperID).Error; err != nil {
		return "", err
	}
	if strings.TrimSpace(paper.FilePath) == "" {
		return "", errors.New("paper has no source file")
	}
	return paper.FilePath, nil
}

// safePreviewPath 允许原稿位于 uploads/workflow_inputs，因此不能复用只认
// workflow_outputs 的 safeDownloadPath；这里改为「必须是 .docx 且位于 uploads 下」。
func (h *PaperWorkflowHandler) safePreviewPath(sourcePath string) (string, bool) {
	cleaned := strings.TrimSpace(sourcePath)
	if cleaned == "" || !strings.EqualFold(filepath.Ext(cleaned), ".docx") {
		return "", false
	}
	candidate, err := filepath.Abs(filepath.Clean(cleaned))
	if err != nil {
		return "", false
	}
	uploadsRoot, err := filepath.Abs("uploads")
	if err != nil {
		return "", false
	}
	if !pathWithinRoot(candidate, uploadsRoot) {
		return "", false
	}
	info, err := os.Lstat(candidate)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", false
	}
	return candidate, true
}

func jobDownloadReady(job *service.WorkflowJobView) bool {
	if job == nil {
		return false
	}
	return service.WorkflowJobHasDeliverableArtifact(job.Status, job.Stage, job.DownloadPath)
}

func jobConfirmedForDownload(job *service.WorkflowJobView) bool {
	return job != nil && job.Confirmed
}

func (h *PaperWorkflowHandler) respondJobLookupError(c *gin.Context, err error) {
	h.respondWorkflowError(c, err)
}

func (h *PaperWorkflowHandler) respondTemplateWorkflowError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		utils.ErrorResponse(c, http.StatusNotFound, "template not found", err.Error())
		return
	}
	h.respondWorkflowError(c, err)
}

func (h *PaperWorkflowHandler) respondWorkflowError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrTemplateConfirmForbidden):
		utils.ErrorResponse(c, http.StatusForbidden, "forbidden to confirm rules for this template", err.Error())
	case errors.Is(err, service.ErrInvalidTemplateConfirmRules):
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid template profile confirmation rules", err.Error())
	case errors.Is(err, service.ErrJobNotReadyForConfirm):
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, err.Error())
	case errors.Is(err, service.ErrJobRerunCooldown):
		utils.ErrorResponse(c, http.StatusTooManyRequests, "该任务刚完成排版，请稍后再重新运行", "")
	case errors.Is(err, service.ErrUserJobAlreadyRunning):
		utils.ErrorResponse(c, http.StatusTooManyRequests, "您当前已有正在排版的任务，请等待完成后再发起新任务", "")
	case errors.Is(err, service.ErrWorkflowInputsChanged):
		utils.ErrorResponse(c, http.StatusConflict, "源稿或模板与任务绑定不一致，请使用预期文件新建任务", "")
	case errors.Is(err, service.ErrInvalidJobID):
		utils.ErrorResponse(c, http.StatusBadRequest, "invalid job id", err.Error())
	case errors.Is(err, service.ErrInvalidPaperUpload):
		utils.ErrorResponse(c, http.StatusBadRequest, "论文文件上传无效，请确认是有效的 .docx 文档", err.Error())
	case errors.Is(err, service.ErrTemplateDOCXMissing):
		utils.ErrorResponse(c, http.StatusUnprocessableEntity, "所选模板暂不可用，请重新选择或上传有效模板", err.Error())
	case errors.Is(err, service.ErrServiceUnavailable):
		utils.ErrorResponse(c, http.StatusConflict, paperWorkflowDownloadNotReadyMessage, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		utils.ErrorResponse(c, http.StatusNotFound, "job not found", err.Error())
	default:
		utils.ErrorResponse(c, http.StatusInternalServerError, "paper workflow failed", err.Error())
	}
}

func (h *PaperWorkflowHandler) jobResponse(job *service.WorkflowJobView) gin.H {
	payload := gin.H{
		"job": job,
	}
	if job == nil {
		return payload
	}
	payload["job_id"] = job.ID.String()
	if strings.TrimSpace(job.DownloadURL) != "" {
		payload["download_url"] = job.DownloadURL
	}
	return payload
}

func authenticatedUserID(c *gin.Context) (uuid.UUID, bool) {
	userIDValue, exists := c.Get("user_id")
	if !exists {
		return uuid.UUID{}, false
	}

	userID, ok := userIDValue.(uuid.UUID)
	return userID, ok
}

func (h *PaperWorkflowHandler) safeDownloadPath(downloadPath string) (string, bool) {
	root := h.downloadRoot
	if strings.TrimSpace(root) == "" || strings.TrimSpace(downloadPath) == "" {
		return "", false
	}
	if !strings.EqualFold(filepath.Ext(downloadPath), ".docx") {
		return "", false
	}

	cleanRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", false
	}

	var candidate string
	if filepath.IsAbs(downloadPath) {
		candidate = filepath.Clean(downloadPath)
	} else {
		candidate = filepath.Join(cleanRoot, filepath.Clean(downloadPath))
	}
	candidate, err = filepath.Abs(candidate)
	if err != nil {
		return "", false
	}

	if !pathWithinRoot(candidate, cleanRoot) {
		return "", false
	}

	info, err := os.Lstat(candidate)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", false
	}

	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", false
	}
	realCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", false
	}
	realRoot, err = filepath.Abs(realRoot)
	if err != nil {
		return "", false
	}
	realCandidate, err = filepath.Abs(realCandidate)
	if err != nil {
		return "", false
	}
	if !pathWithinRoot(realCandidate, realRoot) {
		return "", false
	}

	return candidate, true
}

func pathWithinRoot(path string, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel))
}

func isWorkflowAdminRole(role string) bool {
	return service.IsAdminRole(role)
}

func (h *PaperWorkflowHandler) isRequestAdmin(c *gin.Context, userID uuid.UUID) bool {
	if isWorkflowAdminRole(c.GetString("role")) {
		return true
	}
	if userVal, exists := c.Get("user"); exists {
		if user, ok := userVal.(*model.User); ok && user != nil {
			if service.IsAdminRole(user.Role) {
				return true
			}
			for _, role := range user.Roles {
				if service.IsAdminRole(role.Code) {
					return true
				}
			}
		}
	}
	if database.DB != nil && userID != uuid.Nil {
		primaryRole := ""
		if database.DB.Migrator().HasTable(&model.User{}) {
			var user model.User
			if err := database.DB.WithContext(c.Request.Context()).Select("role").First(&user, "id = ?", userID).Error; err == nil {
				primaryRole = user.Role
			}
		}
		if service.UserHasAdminRole(c.Request.Context(), database.DB, userID, primaryRole) {
			return true
		}
	}
	return false
}
