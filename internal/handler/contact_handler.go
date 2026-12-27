package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
)

// ContactHandler 联系处理器
type ContactHandler struct {
	contactService service.ContactService
}

// NewContactHandler 创建联系处理器实例
func NewContactHandler() *ContactHandler {
	return &ContactHandler{
		contactService: service.NewContactService(),
	}
}

func (h *ContactHandler) requireAdminAccess(c *gin.Context) bool {
	if roleVal, ok := c.Get("role"); ok {
		if roleStr, _ := roleVal.(string); service.IsAdminRole(roleStr) {
			return true
		}
	}

	rawUserID, exists := c.Get("user_id")
	if !exists {
		utils.ErrorResponse(c, http.StatusUnauthorized, "未授权访问", "")
		return false
	}

	userUUID, ok := rawUserID.(uuid.UUID)
	if !ok {
		idStr, isStr := rawUserID.(string)
		if !isStr {
			utils.ErrorResponse(c, http.StatusUnauthorized, "无效的用户身份", "")
			return false
		}
		parsed, err := uuid.Parse(strings.TrimSpace(idStr))
		if err != nil {
			utils.ErrorResponse(c, http.StatusUnauthorized, "无效的用户身份", "")
			return false
		}
		userUUID = parsed
	}

	var user model.User
	if err := database.DB.Preload("Roles").Select("id, role").First(&user, "id = ?", userUUID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusUnauthorized, "用户不存在", err.Error())
		return false
	}

	if service.UserCanAccessAdmin(c.Request.Context(), database.DB, userUUID, user.Role) {
		return true
	}

	utils.ErrorResponse(c, http.StatusForbidden, "需要管理员权限", "用户角色: "+user.Role)
	return false
}

// CreateContactMessage 创建联系消息
func (h *ContactHandler) CreateContactMessage(c *gin.Context) {
	var req struct {
		Name    string `json:"name"`
		Email   string `json:"email"`
		Phone   string `json:"phone"`
		Subject string `json:"subject"`
		Message string `json:"message"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数格式错误", err.Error())
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.TrimSpace(req.Email)
	req.Phone = strings.TrimSpace(req.Phone)
	req.Subject = strings.TrimSpace(req.Subject)
	req.Message = strings.TrimSpace(req.Message)

	nameLen := utf8.RuneCountInString(req.Name)
	if nameLen < 1 || nameLen > 50 {
		utils.ErrorResponse(c, http.StatusBadRequest, "姓名长度应为 1-50 个字符", "")
		return
	}
	if !utils.IsValidEmail(req.Email) {
		utils.ErrorResponse(c, http.StatusBadRequest, "请输入正确的邮箱地址", "")
		return
	}
	if req.Phone != "" && !utils.IsValidContactPhone(req.Phone) {
		utils.ErrorResponse(c, http.StatusBadRequest, "联系电话格式不正确", "")
		return
	}
	msgLen := utf8.RuneCountInString(req.Message)
	if msgLen < 5 || msgLen > 2000 {
		utils.ErrorResponse(c, http.StatusBadRequest, "留言内容应为 5-2000 个字符", "")
		return
	}
	if req.Subject == "" {
		req.Subject = "在线留言"
	} else if utf8.RuneCountInString(req.Subject) > 100 {
		utils.ErrorResponse(c, http.StatusBadRequest, "主题不能超过 100 个字符", "")
		return
	}

	contactMessage := &model.ContactMessage{
		Name:    req.Name,
		Email:   req.Email,
		Phone:   req.Phone,
		Subject: req.Subject,
		Message: req.Message,
		Status:  "pending",
	}

	if err := h.contactService.CreateContactMessage(contactMessage); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "提交留言失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "留言提交成功", contactMessage)
}

// GetContactMessages 获取联系消息列表
func (h *ContactHandler) GetContactMessages(c *gin.Context) {
	if !h.requireAdminAccess(c) {
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	statusFilter := strings.TrimSpace(c.Query("status"))
	queryText := strings.TrimSpace(c.Query("q"))

	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	if pageSize > 100 {
		pageSize = 100
	}

	messages := make([]model.ContactMessage, 0)
	var total int64
	offset := (page - 1) * pageSize

	dbQuery := database.DB.Model(&model.ContactMessage{})
	if statusFilter != "" {
		dbQuery = dbQuery.Where("status = ?", statusFilter)
	}
	if queryText != "" {
		if cond, args := database.BuildMultiColSearch(database.DB, []string{"name", "email", "subject", "message"}, queryText); cond != "" {
			dbQuery = dbQuery.Where(cond, args...)
		}
	}

	if err := dbQuery.Count(&total).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取记录总数失败", err.Error())
		return
	}

	if err := dbQuery.Order("created_at DESC").
		Offset(offset).Limit(pageSize).
		Find(&messages).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取记录列表失败", err.Error())
		return
	}

	type statusCountRow struct {
		Status string
		Count  int64
	}
	var statusRows []statusCountRow
	database.DB.Model(&model.ContactMessage{}).Select("status, COUNT(*) AS count").Group("status").Scan(&statusRows)

	stats := gin.H{
		"total":      int64(0),
		"pending":    int64(0),
		"processing": int64(0),
		"resolved":   int64(0),
		"closed":     int64(0),
	}
	var allTotal int64
	for _, row := range statusRows {
		allTotal += row.Count
		switch row.Status {
		case "pending", "processing", "resolved", "closed":
			stats[row.Status] = row.Count
		}
	}
	stats["total"] = allTotal

	utils.SuccessResponse(c, "获取成功", gin.H{
		"page":      page,
		"page_size": pageSize,
		"total":     total,
		"items":     messages,
		"stats":     stats,
	})
}

// GetContactMessageByID 获取联系消息详情
func (h *ContactHandler) GetContactMessageByID(c *gin.Context) {
	if !h.requireAdminAccess(c) {
		return
	}

	messageID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的消息ID", err.Error())
		return
	}

	var message model.ContactMessage
	if err := database.DB.First(&message, "id = ?", messageID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "消息不存在", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", message)
}

// UpdateContactMessage 更新联系消息
func (h *ContactHandler) UpdateContactMessage(c *gin.Context) {
	if !h.requireAdminAccess(c) {
		return
	}

	messageID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的消息ID", err.Error())
		return
	}

	var req struct {
		Status string `json:"status" binding:"required,oneof=pending processing resolved closed"`
		Reply  string `json:"reply" binding:"omitempty,max=2000"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	var message model.ContactMessage
	if err := database.DB.First(&message, "id = ?", messageID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "消息不存在", err.Error())
		return
	}

	trimmedReply := strings.TrimSpace(req.Reply)
	updates := map[string]interface{}{
		"status":     req.Status,
		"reply":      trimmedReply,
		"updated_at": time.Now(),
	}
	if trimmedReply != "" {
		now := time.Now()
		updates["replied_at"] = &now
	}

	if err := database.DB.Model(&message).Updates(updates).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "更新消息失败", err.Error())
		return
	}

	if err := database.DB.First(&message, "id = ?", messageID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "读取更新结果失败", err.Error())
		return
	}

	msg := "更新成功"
	if trimmedReply != "" {
		subject := "【论文格式修正系统】客服已回复您的留言：" + message.Subject
		body := "您好！\r\n\r\n您在「联系我们」提交的留言（主题：" + message.Subject + "）已收到客服回复：\r\n\r\n" +
			trimmedReply + "\r\n\r\n如有其他问题，欢迎继续留言或登录系统联系我们。\r\n"
		if service.NotifyUserEmailAsync("CONTACT_REPLY_EMAIL", message.Email, subject, body) {
			msg = "回复已保存并已异步发送邮件通知用户"
		} else {
			msg = "回复已保存（当前未配置 SMTP 发件或邮箱不可用，请通过其他方式联系用户）"
		}
	}

	utils.SuccessResponse(c, msg, message)
}

// DeleteContactMessage 删除联系消息
func (h *ContactHandler) DeleteContactMessage(c *gin.Context) {
	if !h.requireAdminAccess(c) {
		return
	}

	messageID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的消息ID", err.Error())
		return
	}

	var message model.ContactMessage
	if err := database.DB.First(&message, "id = ?", messageID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "消息不存在", err.Error())
		return
	}

	if err := database.DB.Delete(&message).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "删除消息失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "删除成功", nil)
}
