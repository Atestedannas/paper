package handler

import (
	"encoding/json"
	"fmt"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
	"github.com/paper-format-checker/backend/pkg/formatchecker"
	"gorm.io/gorm"
)

// sanitizeUploadedFilename 清洗上传文件名，阻断路径分隔符与目录穿越字符。
func sanitizeUploadedFilename(raw string) (string, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if normalized == "" || strings.ContainsRune(normalized, '\x00') {
		return "", fmt.Errorf("invalid filename")
	}
	base := strings.TrimSpace(filepath.Base(normalized))
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
		return "", fmt.Errorf("invalid filename")
	}
	return base, nil
}

func (h *PaperHandler) saveUploadedFile(c *gin.Context, file *multipart.FileHeader, paperID string) (string, error) {
	if file == nil {
		return "", fmt.Errorf("file is required")
	}
	safePaperID, err := sanitizeUploadedFilename(paperID)
	if err != nil {
		return "", fmt.Errorf("invalid paper id: %w", err)
	}
	safeName, err := sanitizeUploadedFilename(file.Filename)
	if err != nil {
		return "", err
	}

	// 创建上传目录
	uploadDir := filepath.Join(h.config.File.UploadPath, safePaperID)
	if err := utils.CreateDirIfNotExists(uploadDir); err != nil {
		return "", err
	}

	absUploadDir, err := filepath.Abs(uploadDir)
	if err != nil {
		return "", err
	}
	filePath := filepath.Join(absUploadDir, uuid.New().String()+"_"+safeName)
	absFilePath, err := filepath.Abs(filePath)
	if err != nil || !pathWithinRoot(absFilePath, absUploadDir) {
		return "", fmt.Errorf("unsafe upload path")
	}

	// 保存文件
	if err := c.SaveUploadedFile(file, absFilePath); err != nil {
		return "", err
	}
	if strings.EqualFold(filepath.Ext(absFilePath), ".docx") {
		if err := ooxmlpkg.Validate(absFilePath); err != nil {
			_ = os.Remove(absFilePath)
			return "", err
		}
	}

	return absFilePath, nil
}

const templateCatalogueImportContextKey = "paper.template.catalogue-import"

// ImportTemplate publishes a new catalogue version on the admin-only import route.
func (h *PaperHandler) ImportTemplate(c *gin.Context) {
	c.Set(templateCatalogueImportContextKey, true)
	h.UploadTemplate(c)
}

// UploadTemplate 上传高校论文格式模板
// 支持格式：.docx .doc .pdf .txt .md .rtf .html .htm
// 表单字段 parse_mode: "auto"（默认）/ "sample"（格式范例）/ "description"（格式说明）
func (h *PaperHandler) UploadTemplate(c *gin.Context) {
	if actor, ok := authenticatedUserID(c); !ok || actor == uuid.Nil {
		utils.ErrorResponse(c, http.StatusUnauthorized, "user not authenticated", "")
		return
	}
	var formatText string

	// 优先从表单文本字段获取（纯文本模式）
	formatText = c.PostForm("format_text")
	if strings.TrimSpace(formatText) != "" {
		// 直接使用文本，跳过文件处理
		h.processTemplateText(c, formatText)
		return
	}

	// ── 文件上传模式 ──────────────────────────────────────────────
	file, err := c.FormFile("file")
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请提供格式文本或上传文件", "")
		return
	}

	parseMode := strings.TrimSpace(c.PostForm("parse_mode"))
	if parseMode == "" {
		parseMode = "auto"
	}

	// 支持的扩展名
	ext := strings.ToLower(filepath.Ext(file.Filename))
	allowedExts := map[string]bool{
		".txt": true, ".md": true,
		".doc": true, ".docx": true,
		".pdf":  true,
		".rtf":  true,
		".html": true, ".htm": true,
	}
	if !allowedExts[ext] {
		utils.ErrorResponse(c, http.StatusBadRequest,
			fmt.Sprintf("不支持的文件格式 %s，支持：TXT、MD、DOC、DOCX、PDF、RTF、HTML", ext), "")
		return
	}

	// 创建上传目录
	uploadDir := filepath.Join("private", "template_uploads", "incoming")
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建上传目录失败", err.Error())
		return
	}

	// 保存文件（保留原始扩展名，但用 UUID 命名避免冲突）
	tempFileName := fmt.Sprintf("%s_%d%s", uuid.New().String(), time.Now().Unix(), ext)
	tempFilePath := filepath.Join(uploadDir, tempFileName)
	if err := c.SaveUploadedFile(file, tempFilePath); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存文件失败", err.Error())
		return
	}
	defer os.Remove(tempFilePath)

	// 通过文件魔数检测真实格式，不只依赖扩展名
	realType, detectErr := h.detectFileType(tempFilePath)
	if detectErr == nil && realType != "" && realType != ext {
		ext = realType
	}
	if ext == ".docx" {
		if err := ooxmlpkg.Validate(tempFilePath); err != nil {
			utils.ErrorResponse(c, http.StatusBadRequest, "DOCX 文件不安全或已损坏", err.Error())
			return
		}
	}

	// 根据真实格式提取文本
	var extractErr error
	switch ext {
	case ".txt", ".md":
		formatText, extractErr = h.extractTextFromTXT(tempFilePath)
	case ".docx":
		formatText, extractErr = h.extractTextFromDOCXRobust(tempFilePath)
	case ".doc":
		formatText, extractErr = h.extractTextFromDOC(tempFilePath)
	case ".pdf":
		formatText, extractErr = h.extractTextFromPDF(tempFilePath)
	case ".rtf":
		formatText, extractErr = h.extractTextFromRTF(tempFilePath)
	case ".html", ".htm":
		formatText, extractErr = h.extractTextFromHTML(tempFilePath)
	default:
		extractErr = fmt.Errorf("不支持的文件格式: %s", ext)
	}

	// 提取失败时尝试纯文本兜底
	if extractErr != nil || strings.TrimSpace(formatText) == "" {
		fallback, fallbackErr := h.extractTextFallback(tempFilePath)
		if fallbackErr == nil && strings.TrimSpace(fallback) != "" {
			formatText = fallback
			extractErr = nil
		} else if extractErr != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError,
				"提取文件内容失败", fmt.Sprintf("格式: %s, 错误: %v", ext, extractErr))
			return
		}
	}

	if strings.TrimSpace(formatText) == "" {
		utils.ErrorResponse(c, http.StatusBadRequest, "文件内容为空，无法解析格式规范", "")
		return
	}

	// ── 格式范例模式检测 ──────────────────────────────────────────
	isSampleMode := false
	switch parseMode {
	case "sample":
		isSampleMode = true
	case "description":
		isSampleMode = false
	default:
		if ext == ".docx" {
			isSampleMode = true
			log.Printf("[上传模板] DOCX 默认使用 OOXML 分区格式解析")
		}
	}

	if isSampleMode && (ext == ".docx" || ext == ".doc") {
		h.processTemplateSample(c, tempFilePath, ext, formatText)
		return
	}

	if ext == ".docx" {
		h.processTemplateText(c, formatText, tempFilePath)
		return
	}
	h.processTemplateText(c, formatText)
}

// processTemplateSample 处理格式范例文档：直接从DOCX解析格式属性，
// 与AI/正则解析结果合并后保存。
func (h *PaperHandler) processTemplateSample(c *gin.Context, filePath, ext, extractedText string) {
	if ext == ".doc" {
		utils.ErrorResponse(c, http.StatusBadRequest, "格式范例必须使用 DOCX 文件", "服务器不再转换旧版 .doc")
		return
	}
	docxPath := filePath

	parser := formatchecker.NewTemplateParser()
	docxRules, err := parser.ParseTemplateToFormatRules(docxPath)
	if err != nil {
		log.Printf("[格式范例] DOCX格式解析失败: %v，回退到文本解析模式", err)
		h.processTemplateText(c, extractedText, docxPath)
		return
	}
	var extractedProfile *templateprofile.Profile
	if prof, profErr := templateprofile.Build(c.Request.Context(), docxPath, templateprofile.Options{}); profErr == nil && prof != nil {
		extractedProfile = prof
		annotations, _ := templateprofile.ExtractAllTemplateAnnotations(docxPath)
		mergeTemplateProfileAndCalloutsIntoFormatRules(docxRules, prof, annotations)
	}

	log.Printf("[格式范例] DOCX直接解析成功，提取到 %d 个顶层规则", len(docxRules))

	universityName := c.PostForm("university_name")
	documentType := c.PostForm("document_type")
	subject := c.PostForm("subject")
	description := c.PostForm("description")

	// 从 DOCX 解析结果中提取大学名称
	if universityName == "" {
		if uniName, ok := docxRules["_university_name"].(string); ok && uniName != "" {
			universityName = uniName
		}
	}
	delete(docxRules, "_university_name")

	// 仍然尝试从文本中提取大学名称
	if universityName == "" {
		universityInfo := h.formatParserService.ExtractUniversityInfo(extractedText)
		if name, ok := universityInfo["name"]; ok {
			universityName = name
		}
		if docType, ok := universityInfo["document_type"]; ok && documentType == "" {
			documentType = docType
		}
	}
	if universityName == "" {
		aiInfo := h.formatParserService.ExtractUniversityInfoWithAI(extractedText)
		if name, ok := aiInfo["name"]; ok && name != "" {
			universityName = name
		}
		if docType, ok := aiInfo["document_type"]; ok && docType != "" && documentType == "" {
			documentType = docType
		}
	}

	if universityName == "" {
		utils.ErrorResponse(c, http.StatusBadRequest, "高校名称不能为空，请通过 university_name 参数提供", "")
		return
	}
	if documentType == "" {
		documentType = "本科论文"
	}
	if subject == "" {
		subject = "综合"
	}

	formatRulesJSON, err := json.Marshal(docxRules)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "序列化格式规则失败", err.Error())
		return
	}

	var university model.University
	if res := database.DB.Where("name = ?", universityName).First(&university); res.Error != nil {
		university = model.University{
			Name:        universityName,
			Abbr:        universityName,
			Description: description,
			Tags:        "[]",
		}
		if err := database.DB.Create(&university).Error; err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "创建高校记录失败", err.Error())
			return
		}
	}

	newTemplateID := uuid.New()
	stablePath, err := persistUploadedTemplateDOCX(c, newTemplateID, docxPath)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存模板文件失败", err.Error())
		return
	}
	newTemplate := model.FormatTemplate{
		ID:                 newTemplateID,
		TemplateID:         uuid.New().String(),
		Name:               fmt.Sprintf("%s%s格式标准", universityName, documentType),
		UniversityID:       &university.ID,
		DocumentType:       documentType,
		Subject:            subject,
		Source:             "sample_upload",
		IsActive:           true,
		FilePath:           stablePath,
		GoldenTemplatePath: stablePath,
		FormatRules:        string(formatRulesJSON),
		Description:        description,
	}
	if extractedProfile != nil {
		newTemplate.ParseConfidence = extractedProfile.Confidence
	}
	if err := createUploadedTemplate(c, &newTemplate); err != nil {
		_ = os.Remove(stablePath)
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建格式模板失败", err.Error())
		return
	}

	resp := templateUploadResponse("格式模板已创建（格式范例模式）", newTemplate.ID, "sample", university, documentType, subject)
	if extractedProfile != nil {
		resp["parse_confidence"] = extractedProfile.Confidence
		resp["review_summary"] = service.BuildTemplateReviewSummary(newTemplate.ID, extractedProfile)
	}
	utils.Created(c, resp)
}

// mergeTemplateProfileAndCalloutsIntoFormatRules 将新版标注气泡与范例聚类提取的权威格式规范同步并入上传展示 JSON，
// 防止旧版 TemplateParser 忽略蓝色标注气泡或被模板说明污染导致规则与真实执行引擎不一致。
func mergeTemplateProfileAndCalloutsIntoFormatRules(
	rules map[string]interface{},
	profile *templateprofile.Profile,
	annotations []templateprofile.TemplateAnnotation,
) {
	if rules == nil || profile == nil {
		return
	}
	toMap := func(sr templateprofile.StyleRule) map[string]interface{} {
		m := map[string]interface{}{}
		if sr.FontEastAsia != "" {
			m["font_name"] = sr.FontEastAsia
		}
		if sr.FontASCII != "" {
			m["font_name_latin"] = sr.FontASCII
		}
		if sr.FontSizeHalfPt != "" {
			m["font_size_half_pt"] = sr.FontSizeHalfPt
		}
		if sr.BoldSet {
			m["bold"] = sr.Bold
		}
		if sr.Alignment != "" {
			m["alignment"] = sr.Alignment
		}
		if sr.Line != "" {
			m["line_twips"] = sr.Line
			m["line_rule"] = sr.LineRule
		}
		if sr.FirstLineChars != "" {
			m["first_line_chars"] = sr.FirstLineChars
		}
		if sr.HangingChars != "" {
			m["hanging_chars"] = sr.HangingChars
		}
		if sr.AfterLines != "" {
			m["after_lines"] = sr.AfterLines
		}
		return m
	}
	roleMap := map[string]string{
		"body":                   "body",
		"abstract_body":          "abstract_body",
		"abstract_en_body":       "abstract_en_body",
		"table_body":             "table_body",
		"table_caption":          "table_caption",
		"figure_caption":         "figure_caption",
		"references_title":       "references_title",
		"references":             "references",
		"acknowledgements_title": "acknowledgements_title",
		"acknowledgements":       "acknowledgements",
	}
	profileStyles := map[string]interface{}{}
	for rk, jsonKey := range roleMap {
		if sr, ok := profile.Styles[rk]; ok {
			profileStyles[jsonKey] = toMap(sr)
		}
	}
	if len(profileStyles) > 0 {
		rules["template_profile_styles"] = profileStyles
	}
	if len(annotations) > 0 {
		rules["callout_annotations"] = annotations
	}
	rules["rule_pack"] = profile.RulePack
}

func persistTemplateDOCX(templateID uuid.UUID, sourcePath string) (string, error) {
	targetDir := filepath.Join("uploads", "templates", templateID.String())
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return "", err
	}
	targetPath := filepath.Join(targetDir, "template.docx")
	content, err := os.ReadFile(sourcePath)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(targetPath, content, 0644); err != nil {
		return "", err
	}
	return targetPath, nil
}

func persistStudentTemplateDOCX(templateID uuid.UUID, sourcePath string) (string, error) {
	content, err := os.ReadFile(sourcePath)
	if err != nil {
		return "", err
	}
	targetDir := filepath.Join("private", "template_uploads", templateID.String())
	if err := os.MkdirAll(targetDir, 0700); err != nil {
		return "", err
	}
	targetPath := filepath.Join(targetDir, "template.docx")
	file, err := os.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		_ = os.Remove(targetPath)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(targetPath)
		return "", err
	}
	return targetPath, nil
}

func persistUploadedTemplateDOCX(c *gin.Context, templateID uuid.UUID, sourcePath string) (string, error) {
	if c.GetBool(templateCatalogueImportContextKey) {
		return persistTemplateDOCX(templateID, sourcePath)
	}
	return persistStudentTemplateDOCX(templateID, sourcePath)
}

func createUploadedTemplate(c *gin.Context, template *model.FormatTemplate) error {
	owner, ok := authenticatedUserID(c)
	if !ok || owner == uuid.Nil {
		return fmt.Errorf("authenticated template owner is required")
	}
	public := c.GetBool(templateCatalogueImportContextKey)
	template.OwnerUserID = &owner
	if public {
		template.OwnerUserID = nil
	}
	template.IsPublic = public
	return database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(template).Error; err != nil {
			return err
		}
		// GORM's legacy default:true replaces zero-value false during Create.
		if err := tx.Model(template).Update("is_public", public).Error; err != nil {
			return err
		}
		template.IsPublic = public
		return nil
	})
}

// processTemplateText 用提取的文本解析并保存格式模板（公共逻辑）
func (h *PaperHandler) processTemplateText(c *gin.Context, formatText string, uploadedDOCX ...string) {
	if strings.TrimSpace(formatText) == "" {
		utils.ErrorResponse(c, http.StatusBadRequest, "格式文本不能为空", "")
		return
	}

	// 安全上限：防止正则/AI处理超时（200K chars → 正则 <1s）
	const maxTemplateRunes = 200000
	runes := []rune(formatText)
	if len(runes) > maxTemplateRunes {
		log.Printf("[上传模板] 文本过长 (%d 字符)，截断到 %d 字符", len(runes), maxTemplateRunes)
		formatText = string(runes[:maxTemplateRunes])
		runes = runes[:maxTemplateRunes]
	}

	universityName := c.PostForm("university_name")
	documentType := c.PostForm("document_type")
	subject := c.PostForm("subject")
	description := c.PostForm("description")
	docxPath := ""
	if len(uploadedDOCX) > 0 && strings.EqualFold(filepath.Ext(uploadedDOCX[0]), ".docx") {
		docxPath = uploadedDOCX[0]
	}

	preview := string(runes)
	if len(runes) > 500 {
		preview = string(runes[:500])
	}
	log.Printf("[上传模板] 提取文本预览 (%d 字符):\n%s", len(runes), preview)

	if universityName == "" {
		universityInfo := h.formatParserService.ExtractUniversityInfo(formatText)
		log.Printf("[上传模板] 正则提取结果: %v", universityInfo)
		if name, ok := universityInfo["name"]; ok {
			universityName = name
		}
		if docType, ok := universityInfo["document_type"]; ok && documentType == "" {
			documentType = docType
		}
	}

	if universityName == "" {
		log.Println("[上传模板] 正则未识别到高校名称，尝试 AI 提取...")
		aiInfo := h.formatParserService.ExtractUniversityInfoWithAI(formatText)
		if name, ok := aiInfo["name"]; ok && name != "" {
			universityName = name
			log.Printf("[上传模板] AI 识别到高校: %s", universityName)
		}
		if docType, ok := aiInfo["document_type"]; ok && docType != "" && documentType == "" {
			documentType = docType
		}
	}

	if universityName == "" {
		utils.ErrorResponse(c, http.StatusBadRequest, "高校名称不能为空，请通过 university_name 参数提供", "")
		return
	}
	if documentType == "" {
		documentType = "本科论文"
	}
	if subject == "" {
		subject = "综合"
	}

	parseResult, err := h.formatParserService.ParseFormatFromTextDetailed(formatText)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "解析格式失败", err.Error())
		return
	}

	formatRulesJSON, err := json.Marshal(parseResult.Rules)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "序列化格式规则失败", err.Error())
		return
	}

	var university model.University
	if res := database.DB.Where("name = ?", universityName).First(&university); res.Error != nil {
		university = model.University{
			Name:        universityName,
			Abbr:        universityName,
			Description: description,
			Tags:        "[]",
		}
		if err := database.DB.Create(&university).Error; err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "创建高校记录失败", err.Error())
			return
		}
	}

	newTemplateID := uuid.New()
	stablePath := ""
	if docxPath != "" {
		stablePath, err = persistUploadedTemplateDOCX(c, newTemplateID, docxPath)
		if err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "保存模板文件失败", err.Error())
			return
		}
	}
	newTemplate := model.FormatTemplate{
		ID:                 newTemplateID,
		TemplateID:         uuid.New().String(),
		Name:               fmt.Sprintf("%s%s格式标准", universityName, documentType),
		UniversityID:       &university.ID,
		DocumentType:       documentType,
		Subject:            subject,
		Source:             "university_upload",
		IsActive:           true,
		FilePath:           stablePath,
		GoldenTemplatePath: stablePath,
		FormatRules:        string(formatRulesJSON),
		ParseConfidence:    parseResult.Quality.QualityScore,
		Description:        description,
	}
	if err := createUploadedTemplate(c, &newTemplate); err != nil {
		if stablePath != "" {
			_ = os.Remove(stablePath)
		}
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建格式模板失败", err.Error())
		return
	}

	response := templateUploadResponse("格式模板已创建", newTemplate.ID, "", university, documentType, subject)
	response["parse_quality"] = parseResult.Quality
	utils.Created(c, response)
}

func templateUploadResponse(message string, templateID uuid.UUID, parseMode string, university model.University, documentType, subject string) gin.H {
	resp := gin.H{
		"message":         message,
		"id":              templateID,
		"university_id":   university.ID,
		"university_name": university.Name,
		"university":      university,
		"document_type":   documentType,
		"subject":         subject,
	}
	if parseMode != "" {
		resp["parse_mode"] = parseMode
	}
	return resp
}
