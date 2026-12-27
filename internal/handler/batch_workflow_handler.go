package handler

import (
	"archive/zip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

// BatchWorkflowHandler 处理多篇论文批量上传、实时进度查询与流式 ZIP 打包下载。
type BatchWorkflowHandler struct {
	batchSvc     *service.BatchWorkflowService
	downloadRoot string
}

func NewBatchWorkflowHandler(batchSvc *service.BatchWorkflowService) *BatchWorkflowHandler {
	return &BatchWorkflowHandler{
		batchSvc:     batchSvc,
		downloadRoot: defaultPaperWorkflowDownloadRoot,
	}
}

// CreateBatch POST /api/v2/batches
func (h *BatchWorkflowHandler) CreateBatch(c *gin.Context) {
	if h == nil || h.batchSvc == nil {
		utils.ErrorResponse(c, http.StatusServiceUnavailable, "批量排版服务未就绪", "")
		return
	}
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}

	maxFiles := service.NewQuotaService(database.DB).GetBatchMaxFiles(c.Request.Context())
	if maxFiles <= 0 {
		maxFiles = 10
	}
	maxSingle := workflowMaxUploadBytes()
	batchBodyLimit := int64(maxFiles)*maxSingle + 4*1024*1024
	if batchBodyLimit <= 0 || batchBodyLimit > maxWorkflowBatchBodyBytes {
		batchBodyLimit = maxWorkflowBatchBodyBytes
	}
	enforceWorkflowUploadBodyLimit(c, batchBodyLimit)

	rawTemplateID := strings.TrimSpace(c.PostForm("template_id"))
	if rawTemplateID == "" {
		utils.ErrorResponse(c, http.StatusBadRequest, "请选择学校模板或上传本校范例 .docx", "")
		return
	}
	formatTemplateID, err := resolveWorkflowFormatTemplateID(rawTemplateID, c.PostForm("document_type"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "所选学校模板无效，请重新选择", err.Error())
		return
	}

	templateName := strings.TrimSpace(c.PostForm("template_name"))
	if templateName == "" && database.DB != nil {
		var tpl model.FormatTemplate
		if err := database.DB.Select("name").First(&tpl, "id = ?", formatTemplateID).Error; err == nil {
			templateName = tpl.Name
		}
	}

	form, err := c.MultipartForm()
	if err != nil {
		if isRequestBodyTooLarge(err) {
			utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage("批量上传总大小超限", maxSingle), "")
			return
		}
		utils.ErrorResponse(c, http.StatusBadRequest, "解析上传文件失败，请重新选择论文文件", err.Error())
		return
	}
	fileHeaders := append([]*multipart.FileHeader{}, form.File["files"]...)
	if len(fileHeaders) == 0 {
		fileHeaders = append(fileHeaders, form.File["papers"]...)
	}
	if len(fileHeaders) == 0 {
		fileHeaders = append(fileHeaders, form.File["file"]...)
	}
	if len(fileHeaders) == 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "请至少选择 1 篇 .docx 论文文件", "")
		return
	}

	if len(fileHeaders) > maxFiles {
		utils.ErrorResponse(c, http.StatusBadRequest, fmt.Sprintf("单批最多上传 %d 篇论文，当前已选择 %d 篇", maxFiles, len(fileHeaders)), "")
		return
	}

	// 预先校验全部文件大小与后缀，避免部分落盘后才发现错误
	for _, fh := range fileHeaders {
		if fh.Size <= 0 {
			utils.ErrorResponse(c, http.StatusBadRequest, fmt.Sprintf("文件「%s」为空，请重新选择", filepath.Base(fh.Filename)), "")
			return
		}
		if fh.Size > maxSingle {
			utils.ErrorResponse(c, http.StatusRequestEntityTooLarge, formatUploadLimitMessage(fmt.Sprintf("文件「%s」过大", filepath.Base(fh.Filename)), maxSingle), "")
			return
		}
		if !strings.EqualFold(filepath.Ext(fh.Filename), ".docx") {
			utils.ErrorResponse(c, http.StatusBadRequest, fmt.Sprintf("文件「%s」不是 .docx 格式，请先另存为 .docx 后再上传", filepath.Base(fh.Filename)), "")
			return
		}
	}

	inputDir := filepath.Join("uploads", "workflow_inputs", userID.String())
	if err := os.MkdirAll(inputDir, 0755); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建上传目录失败", err.Error())
		return
	}

	uploaded := make([]service.BatchUploadedFile, 0, len(fileHeaders))
	cleanup := func() {
		for _, u := range uploaded {
			_ = os.Remove(u.FilePath)
		}
	}
	for _, fh := range fileHeaders {
		safeName := filepath.Base(fh.Filename)
		storedPath := filepath.Join(inputDir, uuid.New().String()+"_"+safeName)
		if err := c.SaveUploadedFile(fh, storedPath); err != nil {
			cleanup()
			utils.ErrorResponse(c, http.StatusInternalServerError, fmt.Sprintf("保存文件「%s」失败", safeName), err.Error())
			return
		}
		if err := ooxmlpkg.Validate(storedPath); err != nil {
			_ = os.Remove(storedPath)
			cleanup()
			utils.ErrorResponse(c, http.StatusBadRequest, fmt.Sprintf("文件「%s」不是有效的 .docx 文档或已损坏", safeName), err.Error())
			return
		}
		uploaded = append(uploaded, service.BatchUploadedFile{
			FileName: safeName,
			FilePath: storedPath,
			FileSize: fh.Size,
		})
	}

	detail, err := h.batchSvc.CreateBatch(c.Request.Context(), userID, formatTemplateID, rawTemplateID, templateName, uploaded)
	if err != nil {
		cleanup()
		if errors.Is(err, service.ErrInsufficientQuota) {
			utils.ErrorResponse(c, http.StatusPaymentRequired, err.Error(), "")
			return
		}
		utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
		return
	}

	utils.CreatedResponse(c, "批量排版批次已创建，正在后台排队处理", detail)
}

// ListBatches GET /api/v2/batches
func (h *BatchWorkflowHandler) ListBatches(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	items, total, err := h.batchSvc.ListBatches(c.Request.Context(), userID, page, pageSize)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取批量任务列表失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "获取成功", gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetBatchDetail GET /api/v2/batches/:batch_id
func (h *BatchWorkflowHandler) GetBatchDetail(c *gin.Context) {
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}
	batchID, err := uuid.Parse(strings.TrimSpace(c.Param("batch_id")))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的批次 ID", "")
		return
	}
	detail, err := h.batchSvc.GetBatchDetail(c.Request.Context(), userID, batchID)
	if err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "批量任务不存在", "")
		return
	}
	utils.SuccessResponse(c, "获取成功", detail)
}

// DownloadBatchZIP GET /api/v2/batches/:batch_id/download-zip?item_ids=a,b
// 实时流式输出修正稿 .docx + UTF-8 BOM 处理汇总清单.csv，不在服务器落地大 .zip 占用磁盘。
func (h *BatchWorkflowHandler) DownloadBatchZIP(c *gin.Context) {
	userID, ok := authenticatedUserID(c)
	if !ok {
		utils.ErrorResponse(c, http.StatusUnauthorized, "请先登录", "")
		return
	}
	batchID, err := uuid.Parse(strings.TrimSpace(c.Param("batch_id")))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的批次 ID", "")
		return
	}
	detail, err := h.batchSvc.GetBatchDetail(c.Request.Context(), userID, batchID)
	if err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "批量任务不存在", "")
		return
	}
	if detail.Expired {
		utils.ErrorResponse(c, http.StatusGone, "该批次文件已超过 24 小时保存期并被系统清理", "")
		return
	}

	selectedSet := map[uuid.UUID]bool{}
	if rawIDs := strings.TrimSpace(c.Query("item_ids")); rawIDs != "" {
		for _, part := range strings.Split(rawIDs, ",") {
			if id, pErr := uuid.Parse(strings.TrimSpace(part)); pErr == nil {
				selectedSet[id] = true
			}
		}
	}

	zipItems := make([]service.BatchItemView, 0, len(detail.Items))
	for _, it := range detail.Items {
		if len(selectedSet) > 0 && !selectedSet[it.ID] && !selectedSet[it.JobID] {
			continue
		}
		if (it.Status == model.BatchItemCompleted || it.Status == model.BatchItemManualReview) && !it.FileExpired && strings.TrimSpace(it.DownloadPath) != "" {
			if _, statErr := os.Stat(it.DownloadPath); statErr == nil {
				zipItems = append(zipItems, it)
			}
		}
	}
	if len(zipItems) == 0 {
		utils.ErrorResponse(c, http.StatusConflict, "当前批次暂无可打包下载的已完成修正稿", "")
		return
	}

	zipName := fmt.Sprintf("批量修正稿_%s_%d篇.zip", detail.CreatedAt.Format("20060102_1504"), len(zipItems))
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"batch_%s.zip\"; filename*=UTF-8''%s", batchID.String()[:8], url.PathEscape(zipName)))
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)

	writeBatchZipStream(c.Writer, detail.Items, selectedSet)
}

func writeBatchZipStream(w io.Writer, allItems []service.BatchItemView, selectedSet map[uuid.UUID]bool) {
	zw := zip.NewWriter(w)
	defer zw.Close()

	usedNames := map[string]int{}
	outputNameByItem := map[uuid.UUID]string{}

	for _, it := range allItems {
		if len(selectedSet) > 0 && !selectedSet[it.ID] && !selectedSet[it.JobID] {
			continue
		}
		if (it.Status != model.BatchItemCompleted && it.Status != model.BatchItemManualReview) || it.FileExpired || strings.TrimSpace(it.DownloadPath) == "" {
			continue
		}
		f, err := os.Open(it.DownloadPath)
		if err != nil {
			continue
		}
		entryName := uniqueCorrectedZipEntryName(it.OriginalFilename, usedNames)
		entryWriter, err := zw.Create(entryName)
		if err != nil {
			_ = f.Close()
			continue
		}
		_, _ = io.Copy(entryWriter, f)
		_ = f.Close()
		outputNameByItem[it.ID] = entryName
	}

	// 写入 UTF-8 BOM 的处理汇总清单.csv，确保 Excel/WPS 直接双击打开不乱码
	csvWriterEntry, err := zw.Create("处理汇总清单.csv")
	if err == nil {
		_, _ = csvWriterEntry.Write([]byte{0xEF, 0xBB, 0xBF})
		cw := csv.NewWriter(csvWriterEntry)
		_ = cw.Write([]string{"序号", "原文件名", "输出文件名", "状态", "是否需人工复核", "自动修复项数", "提示/失败原因", "是否已退次"})
		for _, it := range allItems {
			statusText := mapBatchItemStatusLabel(it.Status)
			needReviewText := "否"
			if it.NeedsReview {
				needReviewText = "是"
			}
			refundText := "否"
			if it.QuotaRefunded {
				refundText = "是"
			}
			_ = cw.Write([]string{
				strconv.Itoa(it.Sequence),
				it.OriginalFilename,
				outputNameByItem[it.ID],
				statusText,
				needReviewText,
				strconv.Itoa(it.AutoFixedCount),
				it.ErrorMessage,
				refundText,
			})
		}
		cw.Flush()
	}
}

func uniqueCorrectedZipEntryName(originalFilename string, used map[string]int) string {
	base := filepath.Base(strings.TrimSpace(originalFilename))
	ext := filepath.Ext(base)
	if ext == "" {
		ext = ".docx"
	}
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = "paper"
	}
	candidate := fmt.Sprintf("修正稿_%s%s", stem, ext)
	count := used[candidate]
	if count == 0 {
		used[candidate] = 1
		return candidate
	}
	for {
		count++
		alt := fmt.Sprintf("修正稿_%s_(%d)%s", stem, count, ext)
		if used[alt] == 0 {
			used[candidate] = count
			used[alt] = 1
			return alt
		}
	}
}

func mapBatchItemStatusLabel(status string) string {
	switch status {
	case model.BatchItemCompleted:
		return "已完成"
	case model.BatchItemManualReview:
		return "已完成（建议人工复核）"
	case model.BatchItemFailed:
		return "处理失败"
	case model.BatchItemRunning:
		return "排版中"
	default:
		return "排队中"
	}
}
