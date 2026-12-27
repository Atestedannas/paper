package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

type AdminSystemHandler struct {
	settingService service.SystemSettingService
}

func NewAdminSystemHandler() *AdminSystemHandler {
	return &AdminSystemHandler{
		settingService: service.GetSystemSettingService(),
	}
}

// UpdateSecuritySettings 更新安全设置
func (h *AdminSystemHandler) UpdateSecuritySettings(c *gin.Context) {
	var req struct {
		EncryptionKey string `json:"encryption_key" binding:"required,len=32"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	if err := h.settingService.UpdateEncryptionKey(req.EncryptionKey); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "更新安全设置失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "更新成功", nil)
}

// GetSecuritySettings 获取安全设置状态
func (h *AdminSystemHandler) GetSecuritySettings(c *gin.Context) {
	key := h.settingService.GetEncryptionKey()

	maskedKey := "******"
	if key == service.DefaultDevKey {
		maskedKey = "DEFAULT (UNSAFE)"
	} else if len(key) == 32 {
		maskedKey = key[:4] + "******" + key[28:]
	}

	utils.SuccessResponse(c, "获取成功", gin.H{
		"encryption_key_status": maskedKey,
		"is_default":            key == service.DefaultDevKey,
	})
}

// UpdatePaymentConfig 更新支付策略
func (h *AdminSystemHandler) UpdatePaymentConfig(c *gin.Context) {
	var req struct {
		IsCheckFree       *bool    `json:"is_check_free"`
		PaperDownload     *float64 `json:"paper_download"`
		FreeDownloadLimit *int     `json:"free_download_limit"`
		FormatCheck       *float64 `json:"format_check"`
		FormatFix         *float64 `json:"format_fix"`
		PaymentConfig     *struct {
			IsCheckFree       *bool    `json:"is_check_free"`
			PaperDownload     *float64 `json:"paper_download"`
			FreeDownloadLimit *int     `json:"free_download_limit"`
			FormatCheck       *float64 `json:"format_check"`
			FormatFix         *float64 `json:"format_fix"`
		} `json:"payment_config"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	var isCheckFree *bool
	var paperDownload, formatCheck, formatFix *float64
	var freeDownloadLimit *int

	if req.PaymentConfig != nil {
		isCheckFree = req.PaymentConfig.IsCheckFree
		paperDownload = req.PaymentConfig.PaperDownload
		freeDownloadLimit = req.PaymentConfig.FreeDownloadLimit
		formatCheck = req.PaymentConfig.FormatCheck
		formatFix = req.PaymentConfig.FormatFix
	} else {
		isCheckFree = req.IsCheckFree
		paperDownload = req.PaperDownload
		freeDownloadLimit = req.FreeDownloadLimit
		formatCheck = req.FormatCheck
		formatFix = req.FormatFix
	}

	if err := h.settingService.UpdateBillingConfig(isCheckFree, paperDownload, freeDownloadLimit, formatCheck, formatFix); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "更新支付配置失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "更新成功", nil)
}

// GetPaymentConfig 获取支付策略配置
func (h *AdminSystemHandler) GetPaymentConfig(c *gin.Context) {
	config, err := h.settingService.GetPaymentConfig()
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取支付配置失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", config)
}

// GetPaymentProviderSettings 获取指定渠道的支付设置
func (h *AdminSystemHandler) GetPaymentProviderSettings(c *gin.Context) {
	provider := c.Param("provider")
	if provider != "alipay" && provider != "wechat" {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的支付渠道", "")
		return
	}

	settings, err := h.settingService.GetPaymentProviderSettings(provider)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取配置失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", settings)
}

// UpdatePaymentProviderSettings 更新指定渠道的支付设置
func (h *AdminSystemHandler) UpdatePaymentProviderSettings(c *gin.Context) {
	provider := c.Param("provider")
	if provider != "alipay" && provider != "wechat" {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的支付渠道", "")
		return
	}

	var settings map[string]interface{}
	if err := c.ShouldBindJSON(&settings); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	if err := h.settingService.UpdatePaymentProviderSettings(provider, settings); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "更新配置失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "更新成功", nil)
}

// TestPaymentProviderSettings 真实校验支付渠道参数格式与必填完整性
func (h *AdminSystemHandler) TestPaymentProviderSettings(c *gin.Context) {
	provider := c.Param("provider")
	if provider != "alipay" && provider != "wechat" {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的支付渠道", "")
		return
	}

	raw, enabled, exists, err := h.settingService.GetRawPaymentProviderSettings(provider)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "读取配置失败", err.Error())
		return
	}

	checks := make([]gin.H, 0, 6)
	allPassed := true
	addCheck := func(name string, ok bool, detail string) {
		if !ok {
			allPassed = false
		}
		checks = append(checks, gin.H{"item": name, "passed": ok, "detail": detail})
	}

	addCheck("后台配置已保存", exists && raw != nil, func() string {
		if exists {
			return "已在数据库找到加密配置记录"
		}
		return "数据库暂无配置记录，当前可能依赖服务器环境变量"
	}())
	checks = append(checks, gin.H{
		"item":   "渠道启用状态",
		"passed": enabled,
		"detail": func() string {
			if enabled {
				return "已开启"
			}
			return "未开启（前台收银台将隐藏该渠道）"
		}(),
	})

	if provider == "alipay" && raw != nil {
		appID, _ := raw["app_id"].(string)
		privKey, _ := raw["private_key"].(string)
		pubKey, _ := raw["alipay_public_key"].(string)
		notifyURL, _ := raw["notify_url"].(string)

		addCheck("App ID", strings.TrimSpace(appID) != "", strings.TrimSpace(appID))
		if _, err := service.ParseRSAPrivateKeyFlexible(privKey); err != nil {
			addCheck("应用私钥 RSA 解析", false, err.Error())
		} else {
			addCheck("应用私钥 RSA 解析", true, "私钥格式合法")
		}
		if _, err := service.ParseRSAPublicKeyFlexible(pubKey); err != nil {
			addCheck("支付宝公钥解析", false, err.Error())
		} else {
			addCheck("支付宝公钥解析", true, "公钥格式合法")
		}
		urlOK := strings.HasPrefix(notifyURL, "https://") || strings.HasPrefix(notifyURL, "http://")
		addCheck("异步通知地址", urlOK, notifyURL)
	} else if provider == "wechat" && raw != nil {
		appID, _ := raw["app_id"].(string)
		mchID, _ := raw["mch_id"].(string)
		serialNo, _ := raw["serial_no"].(string)
		privKey, _ := raw["private_key"].(string)
		apiV3Key, _ := raw["api_v3_key"].(string)
		pubKey, _ := raw["platform_public_key"].(string)
		notifyURL, _ := raw["notify_url"].(string)

		addCheck("应用 AppID", strings.TrimSpace(appID) != "", strings.TrimSpace(appID))
		addCheck("商户号 MchID", strings.TrimSpace(mchID) != "", strings.TrimSpace(mchID))
		addCheck("商户证书序列号", strings.TrimSpace(serialNo) != "", strings.TrimSpace(serialNo))
		if _, err := service.ParseRSAPrivateKeyFlexible(privKey); err != nil {
			addCheck("商户 API 私钥解析", false, err.Error())
		} else {
			addCheck("商户 API 私钥解析", true, "apiclient_key 格式合法")
		}
		v3Len := len(strings.TrimSpace(apiV3Key))
		addCheck("APIv3 密钥长度 (32位)", v3Len == 32, fmt.Sprintf("当前长度 %d", v3Len))
		if strings.TrimSpace(pubKey) != "" {
			if _, err := service.ParseRSAPublicKeyFlexible(pubKey); err != nil {
				addCheck("微信支付公钥/平台证书", false, err.Error())
			} else {
				addCheck("微信支付公钥/平台证书", true, "公钥格式合法")
			}
		} else {
			checks = append(checks, gin.H{"item": "微信支付公钥/平台证书", "passed": false, "detail": "未填写，将跳过回调验签（建议补全）"})
		}
		urlOK := strings.HasPrefix(notifyURL, "https://") || strings.HasPrefix(notifyURL, "http://")
		addCheck("异步通知地址", urlOK, notifyURL)
	}

	statusStr := "success"
	msgStr := "参数格式校验通过"
	if !allPassed {
		statusStr = "warning"
		msgStr = "部分配置待完善，请查看检查明细"
	}

	utils.SuccessResponse(c, "校验完成", gin.H{
		"provider": provider,
		"enabled":  enabled,
		"status":   statusStr,
		"message":  msgStr,
		"checks":   checks,
	})
}

// GetEmailSettings 获取 QQ 邮箱 SMTP 配置（授权码脱敏）
func (h *AdminSystemHandler) GetEmailSettings(c *gin.Context) {
	settings, err := h.settingService.GetEmailSettings()
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取邮箱配置失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "获取成功", settings)
}

// UpdateEmailSettings 保存 QQ 邮箱 SMTP 配置
func (h *AdminSystemHandler) UpdateEmailSettings(c *gin.Context) {
	var settings map[string]interface{}
	if err := c.ShouldBindJSON(&settings); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}
	if err := h.settingService.UpdateEmailSettings(settings); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存邮箱配置失败", err.Error())
		return
	}
	utils.SuccessResponse(c, "邮箱配置已保存", nil)
}

// TestEmailSettings 发送测试邮件验证 QQ 邮箱 SMTP 连通性
func (h *AdminSystemHandler) TestEmailSettings(c *gin.Context) {
	var req struct {
		TestEmail string `json:"test_email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数格式错误", err.Error())
		return
	}
	emailSvc := service.NewEmailService()
	if err := emailSvc.SendTestEmail(c.Request.Context(), req.TestEmail); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, err.Error(), "")
		return
	}
	utils.SuccessResponse(c, "测试邮件已发送，请检查收件箱", nil)
}

// UploadImage 上传图片（支持 WebP/GIF 格式并在压缩失败时回退原图）
func (h *AdminSystemHandler) UploadImage(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		file, err = c.FormFile("image")
	}
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请选择要上传的文件", err.Error())
		return
	}

	// 验证文件类型（兼容带参数或缺失 MIME 的客户端上传，结合扩展名双重兜底）
	allowedTypes := map[string]bool{
		"image/jpeg": true,
		"image/jpg":  true,
		"image/png":  true,
		"image/gif":  true,
		"image/webp": true,
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(file.Header.Get("Content-Type"), ";")[0]))
	ext := strings.ToLower(filepath.Ext(file.Filename))
	allowedExts := map[string]bool{
		".jpg":  true,
		".jpeg": true,
		".png":  true,
		".gif":  true,
		".webp": true,
	}
	if !allowedExts[ext] {
		utils.ErrorResponse(c, http.StatusBadRequest, "只支持 JPG/PNG/GIF/WebP 格式的图片", "")
		return
	}
	if contentType != "" && contentType != "application/octet-stream" && !allowedTypes[contentType] {
		utils.ErrorResponse(c, http.StatusBadRequest, "只支持 JPG/PNG/GIF/WebP 格式的图片", "")
		return
	}

	// 验证文件大小 (5MB)
	if file.Size <= 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "上传的图片文件为空", "")
		return
	}
	if file.Size > 5*1024*1024 {
		utils.ErrorResponse(c, http.StatusBadRequest, "图片大小不能超过 5MB", "")
		return
	}

	// 创建上传目录
	uploadDir := filepath.Join("uploads", "images")
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建上传目录失败", err.Error())
		return
	}

	// 临时保存原始文件
	tempPath := filepath.Join(uploadDir, fmt.Sprintf("temp_%s%s", uuid.New().String(), ext))
	if err := c.SaveUploadedFile(file, tempPath); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存文件失败", err.Error())
		return
	}
	defer os.Remove(tempPath) // 清理临时文件

	// 压缩和转换图片；动图 GIF 或 WebP 等不支持压缩的格式直接保留原文件字节与原扩展名
	var compressedData []byte
	newExt := ext
	if ext != ".gif" && ext != ".webp" {
		if data, outExt, compressErr := utils.CompressImage(tempPath, utils.DefaultImageQuality); compressErr == nil && len(data) > 0 && outExt != "" {
			compressedData = data
			newExt = outExt
		}
	}
	if len(compressedData) == 0 {
		rawBytes, readErr := os.ReadFile(tempPath)
		if readErr != nil || len(rawBytes) == 0 {
			utils.ErrorResponse(c, http.StatusInternalServerError, "读取上传图片失败", "")
			return
		}
		compressedData = rawBytes
		newExt = ext
	}

	// 生成唯一的文件名（确保带合法扩展名）
	uniqueName := fmt.Sprintf("%s_%d%s", uuid.New().String(), time.Now().UnixNano(), newExt)
	filePath := filepath.Join(uploadDir, uniqueName)

	// 保存图片文件
	if err := os.WriteFile(filePath, compressedData, 0644); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "保存图片文件失败", err.Error())
		return
	}

	// 计算压缩比例（避免除零）
	originalSizeKB := float64(file.Size) / 1024
	compressedSizeKB := float64(len(compressedData)) / 1024
	compressionRatio := 0.0
	if originalSizeKB > 0 {
		compressionRatio = (1 - compressedSizeKB/originalSizeKB) * 100
	}

	// 返回走 /api/v1 代理前缀的相对路径，确保线上 Nginx 仅反代 /api 时图片也能直接访问
	relativePath := fmt.Sprintf("/api/v1/uploads/images/%s", uniqueName)

	utils.SuccessResponse(c, "上传成功", gin.H{
		"url":               relativePath,
		"path":              filepath.Join("uploads", "images", uniqueName),
		"format":            strings.TrimPrefix(newExt, "."),
		"original_size":     fmt.Sprintf("%.2f KB", originalSizeKB),
		"compressed_size":   fmt.Sprintf("%.2f KB", compressedSizeKB),
		"compression_ratio": fmt.Sprintf("%.2f%%", compressionRatio),
	})
}
