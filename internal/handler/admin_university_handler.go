package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
	"github.com/paper-format-checker/backend/pkg/formatchecker"
	"gorm.io/gorm"
)

// AdminUniversityHandler 高校管理处理器
type AdminUniversityHandler struct{}

// NewAdminUniversityHandler 创建高校管理处理器实例
func NewAdminUniversityHandler() *AdminUniversityHandler {
	return &AdminUniversityHandler{}
}

func universityTemplateFilePath(template *model.FormatTemplate, fileType string) (string, bool) {
	var candidates []string
	for _, path := range []string{template.FilePath} {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == "."+fileType {
			candidates = append(candidates, path)
		} else if fileType == "pdf" && ext == ".docx" {
			candidates = append(candidates, strings.TrimSuffix(path, filepath.Ext(path))+".pdf")
		}
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, true
		}
	}
	return "", false
}

func populateUniversityTemplate(university *model.University, template *model.FormatTemplate) {
	university.FormatRequirements = json.RawMessage(template.FormatRules)
	university.FilePath = template.FilePath
	university.Subject = template.Subject
	university.DocumentType = template.DocumentType
	if _, ok := universityTemplateFilePath(template, "docx"); ok {
		university.DocxTemplateURL = fmt.Sprintf("/api/v1/admin/universities/%d/template-file?type=docx", university.ID)
	}
	if _, ok := universityTemplateFilePath(template, "pdf"); ok {
		university.PdfTemplateURL = fmt.Sprintf("/api/v1/admin/universities/%d/template-file?type=pdf", university.ID)
	}
}

func populateUniversityTemplateURLs(university *model.University) {
	for i := range university.Templates {
		if university.DocxTemplateURL == "" {
			if _, ok := universityTemplateFilePath(&university.Templates[i], "docx"); ok {
				university.DocxTemplateURL = fmt.Sprintf("/api/v1/admin/universities/%d/template-file?type=docx", university.ID)
			}
		}
		if university.PdfTemplateURL == "" {
			if _, ok := universityTemplateFilePath(&university.Templates[i], "pdf"); ok {
				university.PdfTemplateURL = fmt.Sprintf("/api/v1/admin/universities/%d/template-file?type=pdf", university.ID)
			}
		}
	}
}

// convertToFriendlyFormat 将格式规则转换为友好展示格式（与 adminConvertFormatRulesToChineseFriendly 一致）
func (h *AdminUniversityHandler) convertToFriendlyFormat(formatRules map[string]interface{}) map[string]interface{} {
	return adminConvertFormatRulesToChineseFriendly(formatRules)
}

// GetUniversities 获取高校列表（列表仅返回轻量字段；完整格式规则和预览链接在点击编辑时由 GetUniversity 按需加载）
func (h *AdminUniversityHandler) GetUniversities(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	subject := strings.TrimSpace(c.Query("subject"))

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	if pageSize > 100 {
		pageSize = 100
	}

	var universities []model.University
	var total int64

	db := database.DB.Model(&model.University{})

	if q != "" {
		if cond, args := database.BuildMultiColSearch(database.DB, []string{"name", "abbr"}, q); cond != "" {
			db = db.Where(cond, args...)
		}
	}
	if subject != "" {
		db = db.Where("EXISTS (SELECT 1 FROM format_templates ft WHERE ft.university_id = universities.id AND ft.subject = ?)", subject)
	}

	if err := db.Count(&total).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取高校总数失败", err.Error())
		return
	}

	offset := (page - 1) * pageSize
	// Preload 仅查轻量元数据，彻底排除 format_rules 大 JSONB，且不在列表循环做 os.Stat
	result := db.Preload("Templates", func(tx *gorm.DB) *gorm.DB {
		return tx.Select("id, university_id, name, document_type, subject, is_active, created_at").
			Order("is_active DESC, created_at DESC")
	}).Offset(offset).Limit(pageSize).Order("created_at DESC").Find(&universities)
	if result.Error != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取高校列表失败", result.Error.Error())
		return
	}

	for i := range universities {
		if len(universities[i].Templates) > 0 {
			var activeTemplate *model.FormatTemplate
			for j := range universities[i].Templates {
				if universities[i].Templates[j].IsActive {
					activeTemplate = &universities[i].Templates[j]
					break
				}
			}
			if activeTemplate == nil {
				activeTemplate = &universities[i].Templates[0]
			}
			universities[i].DocumentType = activeTemplate.DocumentType
			universities[i].Subject = activeTemplate.Subject
			idCopy := activeTemplate.ID
			universities[i].ActiveTemplateID = &idCopy
		}
		// 列表不透传 templates 数组与 format_requirements 大 JSON，避免响应体膨胀
		universities[i].Templates = nil
	}

	utils.SuccessResponse(c, "获取成功", gin.H{
		"page":      page,
		"page_size": pageSize,
		"total":     total,
		"items":     universities,
	})
}

// GetUniversity 获取高校详情
func (h *AdminUniversityHandler) GetUniversity(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的高校ID", err.Error())
		return
	}

	var university model.University
	if err := database.DB.Preload("Templates", func(tx *gorm.DB) *gorm.DB {
		return tx.Order("is_active DESC, created_at DESC")
	}).First(&university, "id = ?", id).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "高校不存在", err.Error())
		return
	}

	// 填充虚拟字段与预览链接
	if len(university.Templates) > 0 {
		var activeTemplate *model.FormatTemplate
		for j := range university.Templates {
			if university.Templates[j].IsActive {
				activeTemplate = &university.Templates[j]
				break
			}
		}
		if activeTemplate == nil {
			activeTemplate = &university.Templates[0]
		}

		populateUniversityTemplate(&university, activeTemplate)
		populateUniversityTemplateURLs(&university)
	}

	utils.SuccessResponse(c, "获取成功", university)
}

// CreateUniversity 创建高校
func (h *AdminUniversityHandler) CreateUniversity(c *gin.Context) {
	var requestData struct {
		Name        string          `json:"name" binding:"required"`
		Abbr        string          `json:"abbr"`
		Subject     string          `json:"subject" binding:"required"`
		Description string          `json:"description"`
		Color       string          `json:"color"`
		Tags        string          `json:"tags"`
		FormatRules json.RawMessage `json:"format_rules"` // 可选：格式规则
	}

	if err := c.ShouldBindJSON(&requestData); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	// 1. 创建高校记录
	university := model.University{
		Name:        requestData.Name,
		Abbr:        requestData.Abbr,
		Description: requestData.Description,
		Color:       requestData.Color,
		Tags:        requestData.Tags,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	tx := database.DB.Begin()

	if err := tx.Create(&university).Error; err != nil {
		tx.Rollback()
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建高校失败", err.Error())
		return
	}

	// 2. 如果提供了格式规则，创建关联的格式模板
	if len(requestData.FormatRules) > 0 {
		template := model.FormatTemplate{
			TemplateID:   fmt.Sprintf("%s_default_%d", strings.ToLower(requestData.Abbr), time.Now().Unix()),
			Name:         fmt.Sprintf("%s默认格式标准", requestData.Name),
			UniversityID: &university.ID,
			DocumentType: "thesis", // 默认本科论文
			Subject:      requestData.Subject,
			Source:       "system",
			Version:      "1.0",
			IsPublic:     true,
			IsActive:     true,
			FormatRules:  string(requestData.FormatRules),
			Description:  fmt.Sprintf("%s默认格式标准", requestData.Name),
		}

		if err := tx.Create(&template).Error; err != nil {
			tx.Rollback()
			utils.ErrorResponse(c, http.StatusInternalServerError, "创建格式模板失败", err.Error())
			return
		}
	}

	tx.Commit()

	utils.SuccessResponse(c, "创建成功", university)
}

// UpdateUniversity 更新高校
func (h *AdminUniversityHandler) UpdateUniversity(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的高校ID", err.Error())
		return
	}

	var university model.University
	if err := database.DB.First(&university, "id = ?", id).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "高校不存在", err.Error())
		return
	}

	// 获取请求参数
	var requestData map[string]interface{}
	if err := c.ShouldBindJSON(&requestData); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	// 准备更新字段
	updates := make(map[string]interface{})

	// 检查是否有需要更新的字段
	if name, ok := requestData["name"].(string); ok && name != "" {
		updates["name"] = name
	}
	if abbr, ok := requestData["abbr"].(string); ok && abbr != "" {
		updates["abbr"] = abbr
	}
	if description, ok := requestData["description"].(string); ok {
		updates["description"] = description
	}
	if color, ok := requestData["color"].(string); ok && color != "" {
		updates["color"] = color
	}
	if tags, ok := requestData["tags"].(string); ok && tags != "" {
		updates["tags"] = tags
	}

	// 设置更新时间
	updates["updated_at"] = time.Now()

	// 开启事务
	tx := database.DB.Begin()

	// 执行更新高校基本信息
	if len(updates) > 0 {
		if err := tx.Model(&university).Updates(updates).Error; err != nil {
			tx.Rollback()
			utils.ErrorResponse(c, http.StatusInternalServerError, "更新高校失败", err.Error())
			return
		}
	}

	// 检查是否需要更新格式规则
	if formatRequirementsVal, ok := requestData["format_requirements"]; ok && formatRequirementsVal != nil {
		var formatRequirementsStr string

		// 处理不同类型的输入
		switch v := formatRequirementsVal.(type) {
		case string:
			formatRequirementsStr = v
		case map[string]interface{}:
			// 如果是JSON对象，序列化为字符串
			bytes, err := json.Marshal(v)
			if err != nil {
				utils.ErrorResponse(c, http.StatusBadRequest, "格式规则格式错误", err.Error())
				return
			}
			formatRequirementsStr = string(bytes)
		case []interface{}: // 可能是数组
			bytes, err := json.Marshal(v)
			if err != nil {
				utils.ErrorResponse(c, http.StatusBadRequest, "格式规则格式错误", err.Error())
				return
			}
			formatRequirementsStr = string(bytes)
		default:
			// 尝试作为通用JSON处理
			bytes, err := json.Marshal(v)
			if err == nil {
				formatRequirementsStr = string(bytes)
			}
		}

		if formatRequirementsStr != "" {
			// 查找关联的模板
			var templates []model.FormatTemplate
			if err := tx.Where("university_id = ?", id).Find(&templates).Error; err != nil {
				tx.Rollback()
				utils.ErrorResponse(c, http.StatusInternalServerError, "获取关联模板失败", err.Error())
				return
			}

			var activeTemplate *model.FormatTemplate
			// 找活跃的模板
			for i := range templates {
				if templates[i].IsActive {
					activeTemplate = &templates[i]
					break
				}
			}

			if activeTemplate != nil {
				// 更新现有模板
				if err := tx.Model(activeTemplate).Update("format_rules", formatRequirementsStr).Error; err != nil {
					tx.Rollback()
					utils.ErrorResponse(c, http.StatusInternalServerError, "更新格式规则失败", err.Error())
					return
				}
			} else {
				// 如果没有模板，创建一个新的
				newTemplate := model.FormatTemplate{
					TemplateID:   fmt.Sprintf("%s_default_%d", strings.ToLower(university.Abbr), time.Now().Unix()),
					Name:         fmt.Sprintf("%s默认格式标准", university.Name),
					UniversityID: &university.ID,
					DocumentType: "thesis",
					Subject:      "综合", // 默认
					Source:       "system",
					Version:      "1.0",
					IsPublic:     true,
					IsActive:     true,
					FormatRules:  formatRequirementsStr,
				}
				if err := tx.Create(&newTemplate).Error; err != nil {
					tx.Rollback()
					utils.ErrorResponse(c, http.StatusInternalServerError, "创建格式模板失败", err.Error())
					return
				}
			}
		}
	}

	tx.Commit()

	// 获取更新后的数据 (包含模板信息)
	var updatedUniversity model.University
	if err := database.DB.Preload("Templates").First(&updatedUniversity, "id = ?", id).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取更新后的数据失败", err.Error())
		return
	}

	// 填充虚拟字段
	if len(updatedUniversity.Templates) > 0 {
		var activeTemplate *model.FormatTemplate
		for j := range updatedUniversity.Templates {
			if updatedUniversity.Templates[j].IsActive {
				activeTemplate = &updatedUniversity.Templates[j]
				break
			}
		}
		if activeTemplate == nil {
			activeTemplate = &updatedUniversity.Templates[0]
		}
		updatedUniversity.FormatRequirements = json.RawMessage(activeTemplate.FormatRules)
		updatedUniversity.FilePath = activeTemplate.FilePath
	}

	utils.SuccessResponse(c, "更新成功", updatedUniversity)
}

// DeleteUniversity 删除高校
func (h *AdminUniversityHandler) DeleteUniversity(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的高校ID", err.Error())
		return
	}

	tx := database.DB.Begin()
	if tx.Error != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建删除事务失败", tx.Error.Error())
		return
	}

	var templates []model.FormatTemplate
	if err := tx.Unscoped().Where("university_id = ?", id).Find(&templates).Error; err != nil {
		tx.Rollback()
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取关联模板失败", err.Error())
		return
	}

	if len(templates) > 0 {
		templateIDs := make([]uuid.UUID, 0, len(templates))
		for i := range templates {
			templateIDs = append(templateIDs, templates[i].ID)
		}
		if err := tx.Unscoped().Where("check_result_id IN (SELECT id FROM check_results WHERE template_id IN ?)", templateIDs).Delete(&model.FormatCorrection{}).Error; err != nil {
			tx.Rollback()
			utils.ErrorResponse(c, http.StatusInternalServerError, "删除修正记录失败", err.Error())
			return
		}
		if err := tx.Unscoped().Where("template_id IN ?", templateIDs).Delete(&model.CheckResult{}).Error; err != nil {
			tx.Rollback()
			utils.ErrorResponse(c, http.StatusInternalServerError, "删除检查结果失败", err.Error())
			return
		}
		if err := tx.Model(&model.Paper{}).Where("selected_template_id IN ?", templateIDs).Update("selected_template_id", nil).Error; err != nil {
			tx.Rollback()
			utils.ErrorResponse(c, http.StatusInternalServerError, "解除论文模板关联失败", err.Error())
			return
		}
	}

	if err := tx.Unscoped().Where("university_id = ?", id).Delete(&model.FormatTemplate{}).Error; err != nil {
		tx.Rollback()
		utils.ErrorResponse(c, http.StatusInternalServerError, "删除关联模板失败", err.Error())
		return
	}
	if err := tx.Unscoped().Delete(&model.University{}, id).Error; err != nil {
		tx.Rollback()
		utils.ErrorResponse(c, http.StatusInternalServerError, "删除高校失败", err.Error())
		return
	}
	if err := tx.Commit().Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "提交删除事务失败", err.Error())
		return
	}

	for i := range templates {
		for _, path := range []string{templates[i].FilePath} {
			if path != "" {
				_ = os.Remove(path)
			}
		}
	}

	utils.SuccessResponse(c, "删除成功", nil)
}

// DownloadTemplateFile 通过管理员鉴权接口返回模板文件。
func (h *AdminUniversityHandler) DownloadTemplateFile(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的高校ID", err.Error())
		return
	}
	fileType := strings.ToLower(c.DefaultQuery("type", "docx"))
	if fileType != "docx" && fileType != "pdf" {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的文件类型", fileType)
		return
	}

	var templates []model.FormatTemplate
	if err := database.DB.Where("university_id = ?", id).Order("is_active DESC, created_at DESC").Find(&templates).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "该高校暂无可用模板", err.Error())
		return
	}
	var path string
	for i := range templates {
		if candidate, ok := universityTemplateFilePath(&templates[i], fileType); ok {
			path = candidate
			break
		}
	}
	if path == "" {
		utils.ErrorResponse(c, http.StatusNotFound, "模板预览文件不存在", fileType)
		return
	}

	contentType := "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	if fileType == "pdf" {
		contentType = "application/pdf"
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", fmt.Sprintf("inline; filename=%q", filepath.Base(path)))
	c.File(path)
}

// BatchUpdateUniversities 批量更新高校
func (h *AdminUniversityHandler) BatchUpdateUniversities(c *gin.Context) {
	utils.ErrorResponse(c, http.StatusNotImplemented, "此功能尚未实现", "")
}

// ParseTemplate 解析上传的模板文件
func (h *AdminUniversityHandler) ParseTemplate(c *gin.Context) {
	// 1. 获取上传的文件
	file, err := c.FormFile("file")
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请上传文件", err.Error())
		return
	}

	// 2. 检查文件类型
	safeName, nameErr := sanitizeUploadedFilename(file.Filename)
	if nameErr != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的文件名", "文件名包含非法路径字符")
		return
	}
	ext := strings.ToLower(filepath.Ext(safeName))
	if ext != ".docx" {
		utils.ErrorResponse(c, http.StatusBadRequest, "不支持的文件类型", "仅支持 .docx 文件")
		return
	}

	// 3. 保存文件到临时目录
	tempDir := "temp/uploads"
	if err := os.MkdirAll(tempDir, 0755); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建临时目录失败", err.Error())
		return
	}
	absTempDir, err := filepath.Abs(tempDir)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "解析临时目录失败", err.Error())
		return
	}

	filename := fmt.Sprintf("%s_%s", uuid.New().String(), safeName)
	filePath := filepath.Join(absTempDir, filename)
	absFilePath, err := filepath.Abs(filePath)
	if err != nil || !pathWithinRoot(absFilePath, absTempDir) {
		utils.ErrorResponse(c, http.StatusBadRequest, "非法的文件路径", "")
		return
	}

	if err := c.SaveUploadedFile(file, absFilePath); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存文件失败", err.Error())
		return
	}
	// 解析完成后删除临时文件
	defer os.Remove(absFilePath)

	if err := ooxmlpkg.Validate(absFilePath); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "模板文件无效或已损坏", err.Error())
		return
	}

	// 4. 调用服务解析模板
	svc := service.NewTemplateParserService()
	standard, err := svc.ParseTemplateFromFile(absFilePath)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "解析模板失败", err.Error())
		return
	}
	formatRules, err := formatchecker.NewTemplateParser().ParseTemplateToFormatRules(filePath)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "转换格式配置失败", err.Error())
		return
	}

	// 5. 返回解析结果
	// 返回 university_info (如果有) 和 format_rules
	utils.SuccessResponse(c, "解析成功", gin.H{
		"university_name": standard.Name, // TemplateParser 可能会从页眉提取学校名称
		"format_rules":    formatRules,
	})
}
