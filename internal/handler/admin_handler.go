package handler

import (
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
	"gorm.io/gorm"
)

// AdminHandler 管理员处理器
type AdminHandler struct {
	userService   service.UserService
	orderService  service.OrderService
	memberService service.MemberService
	config        *config.Config
}

// NewAdminHandler 创建管理员处理器实例
func NewAdminHandler(config *config.Config) *AdminHandler {
	return &AdminHandler{
		userService:   service.NewUserService(),
		orderService:  service.NewOrderService(),
		memberService: service.NewMemberService(),
		config:        config,
	}
}

// GetDashboard 获取管理员控制台数据（合并区间聚合查询，消除循环 Count 并记录错误日志）
func (h *AdminHandler) GetDashboard(c *gin.Context) {
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayEnd := todayStart.AddDate(0, 0, 1)
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	thisMonthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	lastMonthStart := thisMonthStart.AddDate(0, -1, 0)

	type periodSummary struct {
		Total     int64 `gorm:"column:total"`
		LastMonth int64 `gorm:"column:last_month"`
		ThisMonth int64 `gorm:"column:this_month"`
	}

	var userSummary periodSummary
	if err := database.DB.Model(&model.User{}).
		Select(
			"COUNT(*) AS total, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS last_month, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS this_month",
			lastMonthStart, thisMonthStart, thisMonthStart,
		).Scan(&userSummary).Error; err != nil {
		log.Printf("[ADMIN_DASHBOARD] query user summary failed: %v", err)
	}
	totalUsers, lastMonthNewUsers, thisMonthNewUsers := userSummary.Total, userSummary.LastMonth, userSummary.ThisMonth

	var paperSummary periodSummary
	if err := database.DB.Model(&model.Paper{}).
		Select(
			"COUNT(*) AS total, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS last_month, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS this_month",
			lastMonthStart, thisMonthStart, thisMonthStart,
		).Scan(&paperSummary).Error; err != nil {
		log.Printf("[ADMIN_DASHBOARD] query paper summary failed: %v", err)
	}
	totalPapers, lastMonthNewPapers, thisMonthNewPapers := paperSummary.Total, paperSummary.LastMonth, paperSummary.ThisMonth

	type checkSummaryRow struct {
		Today     int64 `gorm:"column:today"`
		Yesterday int64 `gorm:"column:yesterday"`
	}
	var checkSummary checkSummaryRow
	if err := database.DB.Model(&model.CheckResult{}).
		Select(
			"COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS today, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS yesterday",
			todayStart, yesterdayStart, todayStart,
		).
		Where("created_at >= ?", yesterdayStart).
		Scan(&checkSummary).Error; err != nil {
		log.Printf("[ADMIN_DASHBOARD] query check summary failed: %v", err)
	}
	todayChecks, yesterdayChecks := checkSummary.Today, checkSummary.Yesterday

	// 近 7 天用户增长合并为单条条件聚合 SQL，消除循环内 7 次 Count
	sevenDayStart := todayStart.AddDate(0, 0, -6)
	type sevenDayGrowthRow struct {
		D0 int64 `gorm:"column:d0"`
		D1 int64 `gorm:"column:d1"`
		D2 int64 `gorm:"column:d2"`
		D3 int64 `gorm:"column:d3"`
		D4 int64 `gorm:"column:d4"`
		D5 int64 `gorm:"column:d5"`
		D6 int64 `gorm:"column:d6"`
	}
	var growthRow sevenDayGrowthRow
	dayArgs := make([]interface{}, 0, 14)
	for i := 0; i < 7; i++ {
		day := sevenDayStart.AddDate(0, 0, i)
		dayArgs = append(dayArgs, day, day.AddDate(0, 0, 1))
	}
	growthSelect := "COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS d0, " +
		"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS d1, " +
		"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS d2, " +
		"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS d3, " +
		"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS d4, " +
		"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS d5, " +
		"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN 1 ELSE 0 END), 0) AS d6"
	if err := database.DB.Model(&model.User{}).
		Select(growthSelect, dayArgs...).
		Where("created_at >= ? AND created_at < ?", sevenDayStart, todayEnd).
		Scan(&growthRow).Error; err != nil {
		log.Printf("[ADMIN_DASHBOARD] query 7d user growth failed: %v", err)
	}
	dayCounts := [7]int64{growthRow.D0, growthRow.D1, growthRow.D2, growthRow.D3, growthRow.D4, growthRow.D5, growthRow.D6}
	growthData := make([]map[string]interface{}, 7)
	for i := 0; i < 7; i++ {
		day := sevenDayStart.AddDate(0, 0, i)
		growthData[i] = map[string]interface{}{
			"date":  day.Format("01-02"),
			"count": dayCounts[i],
		}
	}

	var recentUserList []model.User
	if err := database.DB.Omit("password_hash").
		Order("created_at DESC").Limit(5).Find(&recentUserList).Error; err != nil {
		log.Printf("[ADMIN_DASHBOARD] query recent users failed: %v", err)
	}

	// 仪表盘只需展示论文列表概要，排除 parsed_info/auto_detected_templates 等大 JSONB 字段，
	// 否则每条论文可达数 MB，导致响应体膨胀、外网传输数十秒。
	var recentPapers []model.Paper
	if err := database.DB.
		Select("papers.id, papers.user_id, papers.title, papers.description, papers.file_path, papers.file_name, papers.file_size, papers.file_type, papers.selected_template_id, papers.corrected_file_path, papers.latest_job_id, papers.status, papers.deleted_at, papers.created_at, papers.updated_at").
		Preload("User", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, username, email, full_name")
		}).
		Order("papers.created_at DESC").Limit(5).Find(&recentPapers).Error; err != nil {
		log.Printf("[ADMIN_DASHBOARD] query recent papers failed: %v", err)
	}

	var usersIncrease, papersIncrease float64
	if lastMonthNewUsers > 0 {
		usersIncrease = float64(thisMonthNewUsers-lastMonthNewUsers) / float64(lastMonthNewUsers) * 100
	}
	if lastMonthNewPapers > 0 {
		papersIncrease = float64(thisMonthNewPapers-lastMonthNewPapers) / float64(lastMonthNewPapers) * 100
	}
	var checksChange float64
	if yesterdayChecks > 0 {
		checksChange = float64(todayChecks-yesterdayChecks) / float64(yesterdayChecks) * 100
	}

	// 今日各支付渠道成功收款统计（拆开 GROUP BY 避免 LOWER 函数阻断索引；按 payment_time 归属今日并兼容历史空时间回退 created_at）
	type channelPaySummary struct {
		PaymentMethod string  `gorm:"column:payment_method"`
		TotalAmount   float64 `gorm:"column:total_amount"`
		PayCount      int64   `gorm:"column:pay_count"`
	}
	var channelSummaries []channelPaySummary
	zeroTimeFloor := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := database.DB.Model(&model.PaymentRecord{}).
		Select("payment_method AS payment_method, COALESCE(SUM(payment_amount), 0) AS total_amount, COUNT(*) AS pay_count").
		Where(
			"payment_status = ? AND ((payment_time >= ? AND payment_time < ?) OR ((payment_time IS NULL OR payment_time < ?) AND created_at >= ? AND created_at < ?))",
			"success", todayStart, todayEnd, zeroTimeFloor, todayStart, todayEnd,
		).
		Group("payment_method").
		Scan(&channelSummaries).Error; err != nil {
		log.Printf("[ADMIN_DASHBOARD] query channel payment summary failed: %v", err)
	}

	var todayWechatAmount, todayAlipayAmount float64
	var todayWechatCount, todayAlipayCount int64
	for _, s := range channelSummaries {
		switch strings.ToLower(strings.TrimSpace(s.PaymentMethod)) {
		case "wechat":
			todayWechatAmount = math.Round((todayWechatAmount+s.TotalAmount)*100) / 100
			todayWechatCount += s.PayCount
		case "alipay":
			todayAlipayAmount = math.Round((todayAlipayAmount+s.TotalAmount)*100) / 100
			todayAlipayCount += s.PayCount
		}
	}

	utils.SuccessResponse(c, "获取成功", gin.H{
		"total_users":         totalUsers,
		"total_papers":        totalPapers,
		"today_checks":        todayChecks,
		"today_wechat_amount": todayWechatAmount,
		"today_wechat_count":  todayWechatCount,
		"today_alipay_amount": todayAlipayAmount,
		"today_alipay_count":  todayAlipayCount,
		"users_increase":      usersIncrease,
		"papers_increase":     papersIncrease,
		"checks_change":       checksChange,
		"user_growth":         growthData,
		"recent_users":        recentUserList,
		"recent_papers":       recentPapers,
		"system_status":       "正常",
	})
}

// GetSystemStats 获取系统统计数据
func (h *AdminHandler) GetSystemStats(c *gin.Context) {
	var totalUsers, totalPapers, totalChecks int64
	database.DB.Model(&model.User{}).Count(&totalUsers)
	database.DB.Model(&model.Paper{}).Count(&totalPapers)
	database.DB.Model(&model.CheckResult{}).Count(&totalChecks)

	utils.SuccessResponse(c, "获取成功", gin.H{
		"total_users":  totalUsers,
		"total_papers": totalPapers,
		"total_checks": totalChecks,
	})
}

// GetUsers 获取用户列表
func (h *AdminHandler) GetUsers(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))

	users, total, err := h.userService.GetAllUsers(page, pageSize)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取用户列表失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", gin.H{
		"users":       users,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
		"total_pages": (total + int64(pageSize) - 1) / int64(pageSize),
	})
}

// UpdateUserRole 更新用户角色
func (h *AdminHandler) UpdateUserRole(c *gin.Context) {
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的用户ID", err.Error())
		return
	}

	var req struct {
		Role string `json:"role" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	if err := h.userService.UpdateUserRole(userID, req.Role); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "更新用户角色失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "更新成功", nil)
}

// UpdateUserStatus 更新用户状态
func (h *AdminHandler) UpdateUserStatus(c *gin.Context) {
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的用户ID", err.Error())
		return
	}

	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	if err := h.userService.UpdateUserStatus(userID, req.Status); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "更新用户状态失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "更新成功", nil)
}

// DeleteUser 删除用户
func (h *AdminHandler) DeleteUser(c *gin.Context) {
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的用户ID", err.Error())
		return
	}

	if err := h.userService.DeleteUser(userID); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "删除用户失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "删除成功", nil)
}

// GetPapers 获取论文列表
func (h *AdminHandler) GetPapers(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 10
	}
	q := strings.TrimSpace(c.Query("q"))
	status := strings.TrimSpace(c.Query("status"))
	deleted := strings.ToLower(strings.TrimSpace(c.Query("deleted")))
	date := strings.TrimSpace(c.Query("date"))

	var papers []model.Paper
	var total int64

	// 默认仅查未删除；当 deleted 为空（前端“全部”）时，包含已删除数据。
	query := database.DB.Model(&model.Paper{})
	if deleted == "" || deleted == "true" {
		query = query.Unscoped()
	}
	if deleted == "true" {
		query = query.Where("papers.deleted_at IS NOT NULL")
	} else if deleted == "false" {
		query = query.Where("papers.deleted_at IS NULL")
	}
	if q != "" {
		userCond, userArgs := database.BuildMultiColSearch(database.DB, []string{"users.username"}, q)
		titleCond, titleArgs := database.BuildMultiColSearch(database.DB, []string{"papers.title"}, q)
		if titleCond != "" && userCond != "" {
			args := make([]interface{}, 0, len(titleArgs)+len(userArgs))
			args = append(args, titleArgs...)
			args = append(args, userArgs...)
			query = query.Where("("+titleCond+" OR EXISTS (SELECT 1 FROM users WHERE users.id = papers.user_id AND "+userCond+"))", args...)
		}
	}
	if status != "" {
		query = query.Where("papers.status = ?", status)
	}
	if date != "" {
		now := time.Now()
		switch date {
		case "today":
			start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			query = query.Where("papers.created_at >= ?", start)
		case "7d":
			query = query.Where("papers.created_at >= ?", now.AddDate(0, 0, -7))
		case "30d":
			query = query.Where("papers.created_at >= ?", now.AddDate(0, 0, -30))
		case "90d":
			query = query.Where("papers.created_at >= ?", now.AddDate(0, 0, -90))
		}
	}

	if err := query.Count(&total).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取论文总数失败", err.Error())
		return
	}
	offset := (page - 1) * pageSize
	// 列表页裁剪 papers.parsed_info / auto_detected_templates 及关联模板 format_rules 大 JSONB
	if err := query.
		Select("papers.id, papers.user_id, papers.title, papers.description, papers.file_path, papers.file_name, papers.file_size, papers.file_type, papers.selected_template_id, papers.corrected_file_path, papers.latest_job_id, papers.status, papers.deleted_at, papers.created_at, papers.updated_at").
		Preload("User", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, username, email, full_name")
		}).
		Preload("SelectedTemplate", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, name, university_id, document_type, subject")
		}).
		Offset(offset).Limit(pageSize).Order("papers.created_at DESC, papers.id DESC").Find(&papers).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取论文列表失败", err.Error())
		return
	}

	// 构造前端友好的响应结构，补充检查时间和问题统计
	latestResults := map[uuid.UUID]model.CheckResult{}
	if len(papers) > 0 {
		paperIDs := make([]uuid.UUID, 0, len(papers))
		for _, p := range papers {
			paperIDs = append(paperIDs, p.ID)
		}
		var results []model.CheckResult
		if err := database.DB.Raw(`
			SELECT id, paper_id, total_issues, created_at
			FROM (
				SELECT id, paper_id, total_issues, created_at,
				       ROW_NUMBER() OVER (PARTITION BY paper_id ORDER BY created_at DESC, id DESC) AS rn
				FROM check_results
				WHERE paper_id IN ?
			) latest
			WHERE rn = 1
		`, paperIDs).Scan(&results).Error; err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "获取论文检查结果失败", err.Error())
			return
		}
		for _, result := range results {
			latestResults[result.PaperID] = result
		}
	}

	type PaperRow struct {
		model.Paper
		DisplayTitle  string     `json:"display_title"`
		FormatName    string     `json:"format_name"`
		SubmitterName string     `json:"submitter_name"`
		CheckTime     *time.Time `json:"check_time"`
		FormatIssues  int        `json:"format_issues"`
	}
	rows := make([]PaperRow, 0, len(papers))
	for _, p := range papers {
		row := PaperRow{Paper: p}
		// display title: prefer Title, fallback to FileName
		if p.Title != "" {
			row.DisplayTitle = p.Title
		} else {
			row.DisplayTitle = p.FileName
		}
		// format template name
		if p.SelectedTemplate != nil {
			row.FormatName = p.SelectedTemplate.Name
		}
		// submitter name
		row.SubmitterName = p.User.Username
		// check time and issues from latest check result
		if latest, ok := latestResults[p.ID]; ok {
			row.CheckTime = &latest.CreatedAt
			row.FormatIssues = latest.TotalIssues
		}
		rows = append(rows, row)
	}
	utils.SuccessResponse(c, "获取成功", gin.H{
		"papers":      rows,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
		"total_pages": (total + int64(pageSize) - 1) / int64(pageSize),
	})
}

// GetOrders 获取订单列表
func (h *AdminHandler) GetOrders(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))

	var orders []model.Order
	var total int64

	database.DB.Model(&model.Order{}).Count(&total)
	offset := (page - 1) * pageSize
	if err := database.DB.Offset(offset).Limit(pageSize).Order("created_at DESC").Find(&orders).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取订单列表失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "获取成功", gin.H{
		"orders":      orders,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
		"total_pages": (total + int64(pageSize) - 1) / int64(pageSize),
	})
}

// SetUserAsSuperAdmin 将指定邮箱的用户设置为超级管理员
func (h *AdminHandler) SetUserAsSuperAdmin(c *gin.Context) {
	var req struct {
		Email string `json:"email" binding:"required,email"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的邮箱地址", err.Error())
		return
	}

	// 查找用户
	var user model.User
	if err := database.DB.Where("email = ?", req.Email).First(&user).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "用户不存在", err.Error())
		return
	}

	// 查找超级管理员角色
	var superAdminRole model.Role
	if err := database.DB.Where("code = ?", "super_admin").First(&superAdminRole).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "超级管理员角色不存在", err.Error())
		return
	}

	// 检查用户是否已经是超级管理员
	var userRole model.UserRole
	if err := database.DB.Where("user_id = ? AND role_id = ?", user.ID, superAdminRole.ID).First(&userRole).Error; err == nil {
		utils.SuccessResponse(c, "用户已经是超级管理员", gin.H{
			"user_id":   user.ID,
			"email":     user.Email,
			"role_id":   superAdminRole.ID,
			"role_name": superAdminRole.Name,
		})
		return
	}

	// 分配超级管理员角色
	userRole = model.UserRole{
		UserID: user.ID,
		RoleID: superAdminRole.ID,
	}
	if err := database.DB.Create(&userRole).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "分配角色失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "设置成功", gin.H{
		"user_id":   user.ID,
		"email":     user.Email,
		"role_id":   superAdminRole.ID,
		"role_name": superAdminRole.Name,
	})
}

// CreateUser 创建用户（支持角色/权限一并分配）
func (h *AdminHandler) CreateUser(c *gin.Context) {
	var req struct {
		Username      string   `json:"username" binding:"required"`
		Email         string   `json:"email" binding:"required,email"`
		Password      string   `json:"password" binding:"required,min=6"`
		Role          string   `json:"role"`
		Status        string   `json:"status"`
		FullName      string   `json:"full_name"`
		IsFreeUser    *bool    `json:"is_free_user"`
		RoleIDs       []string `json:"role_ids"`
		PermissionIDs []string `json:"permission_ids"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	if req.Role == "" {
		req.Role = "user"
	}
	if req.Status == "" {
		req.Status = "active"
	}

	resolvedRoleIDs := make([]uuid.UUID, 0, len(req.RoleIDs))
	seenRoleIDs := make(map[uuid.UUID]struct{})
	for _, roleValue := range req.RoleIDs {
		if roleValue == "" {
			continue
		}

		var roleID uuid.UUID
		if parsed, err := uuid.Parse(roleValue); err == nil {
			roleID = parsed
		} else {
			var role model.Role
			if err := database.DB.Where("code = ?", roleValue).First(&role).Error; err != nil {
				utils.ErrorResponse(c, http.StatusBadRequest, "角色不存在", roleValue)
				return
			}
			roleID = role.ID
		}

		if _, ok := seenRoleIDs[roleID]; ok {
			continue
		}
		seenRoleIDs[roleID] = struct{}{}
		resolvedRoleIDs = append(resolvedRoleIDs, roleID)
	}

	if len(resolvedRoleIDs) > 0 {
		var primaryRole model.Role
		if err := database.DB.First(&primaryRole, resolvedRoleIDs[0]).Error; err == nil && primaryRole.Code != "" {
			req.Role = primaryRole.Code
		}
	}

	user, err := h.userService.CreateUser(req.Username, req.Email, req.Password, req.Role, req.Status, req.FullName)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "创建用户失败", err.Error())
		return
	}

	// 设置免费用户标记（原子单列更新，不覆盖其他字段）
	if req.IsFreeUser != nil && *req.IsFreeUser {
		if err := h.userService.SetUserFreeFlag(user.ID, true); err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "设置免费用户标记失败", err.Error())
			return
		}
		user.IsFreeUser = true
	}

	for _, roleID := range resolvedRoleIDs {
		if err := database.DB.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?) ON CONFLICT DO NOTHING", user.ID, roleID).Error; err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "分配角色失败", err.Error())
			return
		}
	}

	resolvedPermissionIDs := make([]uuid.UUID, 0, len(req.PermissionIDs))
	seenPermissionIDs := make(map[uuid.UUID]struct{})
	for _, permissionValue := range req.PermissionIDs {
		if permissionValue == "" {
			continue
		}

		var permissionID uuid.UUID
		if parsed, err := uuid.Parse(permissionValue); err == nil {
			permissionID = parsed
		} else {
			var permission model.Permission
			if err := database.DB.Where("code = ?", permissionValue).First(&permission).Error; err != nil {
				utils.ErrorResponse(c, http.StatusBadRequest, "权限不存在", permissionValue)
				return
			}
			permissionID = permission.ID
		}

		if _, ok := seenPermissionIDs[permissionID]; ok {
			continue
		}
		seenPermissionIDs[permissionID] = struct{}{}
		resolvedPermissionIDs = append(resolvedPermissionIDs, permissionID)
	}

	for _, permissionID := range resolvedPermissionIDs {
		if err := database.DB.Exec("INSERT INTO user_permissions (user_id, permission_id) VALUES (?, ?) ON CONFLICT DO NOTHING", user.ID, permissionID).Error; err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "分配权限失败", err.Error())
			return
		}
	}

	utils.SuccessResponse(c, "创建成功", gin.H{
		"user":           user,
		"role_ids":       resolvedRoleIDs,
		"permission_ids": resolvedPermissionIDs,
	})
}

// UpdateUser 更新用户信息
func (h *AdminHandler) UpdateUser(c *gin.Context) {
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的用户ID", err.Error())
		return
	}

	var req struct {
		Username   *string `json:"username"`
		Email      *string `json:"email"`
		FullName   *string `json:"full_name"`
		Role       *string `json:"role"`
		Status     *string `json:"status"`
		IsFreeUser *bool   `json:"is_free_user"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	updates := make(map[string]interface{})
	if req.Username != nil {
		updates["username"] = *req.Username
	}
	if req.Email != nil {
		updates["email"] = strings.ToLower(strings.TrimSpace(*req.Email))
	}
	if req.FullName != nil {
		updates["full_name"] = *req.FullName
	}
	if req.Role != nil {
		updates["role"] = *req.Role
	}
	if req.Status != nil {
		updates["status"] = *req.Status
	}
	if req.IsFreeUser != nil {
		updates["is_free_user"] = *req.IsFreeUser
	}

	if len(updates) > 0 {
		updates["updated_at"] = time.Now()
		if err := database.DB.Model(&model.User{}).Where("id = ?", userID).Updates(updates).Error; err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "更新用户失败", err.Error())
			return
		}
	}

	user, err := h.userService.GetUserByID(userID)
	if err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "用户不存在", err.Error())
		return
	}

	utils.SuccessResponse(c, "更新成功", gin.H{
		"user": user,
	})
}

// DeletePaper 删除论文（软删除）
func (h *AdminHandler) DeletePaper(c *gin.Context) {
	paperID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的论文 ID", err.Error())
		return
	}

	// 查找论文
	var paper model.Paper
	if err := database.DB.First(&paper, paperID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "论文不存在", err.Error())
		return
	}

	// 检查是否已删除
	if paper.DeletedAt.Time.Year() > 2000 {
		utils.ErrorResponse(c, http.StatusBadRequest, "论文已被删除", "")
		return
	}

	// 架构调整：仅对 papers 做软删除，不在该事务中手动级联删子表。
	// 这样可避免外键链导致批量删除回滚，也保留恢复所需的检查历史数据。
	if err := database.DB.Delete(&model.Paper{}, paperID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "删除论文失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "删除成功", nil)
}

// BatchDeletePapers 批量删除论文（软删除）
func (h *AdminHandler) BatchDeletePapers(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	if len(req.IDs) == 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "论文 ID 列表不能为空", "")
		return
	}

	validIDs := make([]uuid.UUID, 0, len(req.IDs))
	invalidCount := 0
	for _, idStr := range req.IDs {
		paperID, err := uuid.Parse(idStr)
		if err != nil {
			invalidCount++
			continue
		}
		validIDs = append(validIDs, paperID)
	}

	if len(validIDs) == 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "无有效的论文 ID", "")
		return
	}

	// 架构调整：批量删除仅做 papers 软删除，避免手动级联删除造成外键冲突与全量回滚。
	result := database.DB.Where("id IN ?", validIDs).Delete(&model.Paper{})
	if result.Error != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "批量删除失败", result.Error.Error())
		return
	}

	deletedCount := int(result.RowsAffected)
	skippedCount := len(validIDs) - deletedCount

	utils.SuccessResponse(c, "批量删除成功", gin.H{
		"deleted_count": deletedCount,
		"failed_count":  0,
		"invalid_count": invalidCount,
		"skipped_count": skippedCount,
		"total_count":   len(req.IDs),
	})
}

// BatchForceDeletePapers 批量永久删除论文（硬删除 + 删除服务器文件）
func (h *AdminHandler) BatchForceDeletePapers(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}
	if len(req.IDs) == 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "ID列表不能为空", "")
		return
	}

	validIDs := make([]uuid.UUID, 0, len(req.IDs))
	for _, idStr := range req.IDs {
		if id, err := uuid.Parse(idStr); err == nil {
			validIDs = append(validIDs, id)
		}
	}
	if len(validIDs) == 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "没有有效的论文ID", "")
		return
	}

	// 1. 查询论文信息（包含软删除记录，用于后续删除文件）
	var papers []model.Paper
	if err := database.DB.Unscoped().Where("id IN ?", validIDs).Find(&papers).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "查询论文失败", err.Error())
		return
	}

	// 2. 在事务中按正确顺序硬删除（子表 -> 父表）
	var deletedCount int
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().Where("resource_type = ? AND resource_id IN ?", "paper", validIDs).Delete(&model.PaymentResourceLink{}).Error; err != nil {
			return fmt.Errorf("删除支付资源关联失败: %w", err)
		}

		if err := tx.Unscoped().Exec(
			"DELETE FROM paper_workflow_issues WHERE job_id IN (SELECT id FROM paper_workflow_jobs WHERE paper_id IN ?)",
			validIDs,
		).Error; err != nil {
			return fmt.Errorf("删除论文工作流问题失败: %w", err)
		}

		if err := tx.Unscoped().Where("paper_id IN ?", validIDs).Delete(&model.PaperWorkflowJob{}).Error; err != nil {
			return fmt.Errorf("删除论文工作流任务失败: %w", err)
		}

		// 2a. 删除格式修正记录（子查询批量删除）
		if err := tx.Unscoped().Exec(
			"DELETE FROM format_corrections WHERE check_result_id IN (SELECT id FROM check_results WHERE paper_id IN ?)",
			validIDs,
		).Error; err != nil {
			return fmt.Errorf("删除格式修正记录失败: %w", err)
		}

		// 2b. 删除检查结果
		if err := tx.Unscoped().Where("paper_id IN ?", validIDs).Delete(&model.CheckResult{}).Error; err != nil {
			return fmt.Errorf("删除检查记录失败: %w", err)
		}

		// 2c. 硬删除论文
		res := tx.Unscoped().Where("id IN ?", validIDs).Delete(&model.Paper{})
		if res.Error != nil {
			return fmt.Errorf("删除论文失败: %w", res.Error)
		}
		deletedCount = int(res.RowsAffected)
		return nil
	})
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "永久删除失败", err.Error())
		return
	}

	// 3. 事务成功后删除服务器文件（文件删除失败不影响响应成功）
	var fileErrors []string
	for _, p := range papers {
		if p.FilePath != "" {
			if e := os.Remove(p.FilePath); e != nil && !os.IsNotExist(e) {
				fileErrors = append(fileErrors, p.FilePath+": "+e.Error())
			}
		}
		if p.CorrectedFilePath != "" {
			if e := os.Remove(p.CorrectedFilePath); e != nil && !os.IsNotExist(e) {
				fileErrors = append(fileErrors, p.CorrectedFilePath+": "+e.Error())
			}
		}
	}

	utils.SuccessResponse(c, "永久删除成功", gin.H{
		"deleted_count": deletedCount,
		"file_errors":   fileErrors,
		"total_count":   len(req.IDs),
	})
}

// CheckPaperFormat 检查论文格式
func (h *AdminHandler) CheckPaperFormat(c *gin.Context) {
	paperID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的论文 ID", err.Error())
		return
	}

	var paper model.Paper
	if err := database.DB.First(&paper, paperID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "论文不存在", err.Error())
		return
	}

	utils.SuccessResponse(c, "格式检查已启动", gin.H{
		"paper_id": paperID,
		"status":   "checking",
	})
}

// BatchCheckPapers 批量检查论文
func (h *AdminHandler) BatchCheckPapers(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	utils.SuccessResponse(c, "批量检查已启动", gin.H{
		"count": len(req.IDs),
	})
}

// DownloadPaperFile 下载论文文件
func (h *AdminHandler) DownloadPaperFile(c *gin.Context) {
	paperID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的论文 ID", err.Error())
		return
	}

	var paper model.Paper
	if err := database.DB.First(&paper, paperID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "论文不存在", err.Error())
		return
	}

	c.File(paper.FilePath)
}

// RestorePaper 恢复已删除的论文
func (h *AdminHandler) RestorePaper(c *gin.Context) {
	paperID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "无效的论文 ID", err.Error())
		return
	}

	// 查找已删除的论文（使用 Unscoped 包含已删除的记录）
	var paper model.Paper
	if err := database.DB.Unscoped().First(&paper, paperID).Error; err != nil {
		utils.ErrorResponse(c, http.StatusNotFound, "论文不存在", err.Error())
		return
	}

	// 检查是否真的被删除了
	if paper.DeletedAt.Time.Year() <= 2000 {
		utils.ErrorResponse(c, http.StatusBadRequest, "论文未被删除", "")
		return
	}

	// 恢复论文（将 deleted_at 设置为 nil）
	if err := database.DB.Unscoped().Model(&paper).Update("deleted_at", nil).Error; err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "恢复论文失败", err.Error())
		return
	}

	utils.SuccessResponse(c, "恢复成功", nil)
}

// BatchRestorePapers 批量恢复已删除的论文
func (h *AdminHandler) BatchRestorePapers(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ErrorResponse(c, http.StatusBadRequest, "请求参数错误", err.Error())
		return
	}

	if len(req.IDs) == 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "论文 ID 列表不能为空", "")
		return
	}

	validIDs := make([]uuid.UUID, 0, len(req.IDs))
	invalidCount := 0
	for _, idStr := range req.IDs {
		paperID, err := uuid.Parse(idStr)
		if err != nil {
			invalidCount++
			continue
		}
		validIDs = append(validIDs, paperID)
	}

	if len(validIDs) == 0 {
		utils.ErrorResponse(c, http.StatusBadRequest, "无有效的论文 ID", "")
		return
	}

	result := database.DB.Unscoped().
		Model(&model.Paper{}).
		Where("id IN ?", validIDs).
		Where("deleted_at IS NOT NULL").
		Update("deleted_at", nil)
	if result.Error != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "批量恢复失败", result.Error.Error())
		return
	}

	restoredCount := int(result.RowsAffected)
	skippedCount := len(validIDs) - restoredCount

	utils.SuccessResponse(c, "批量恢复成功", gin.H{
		"restored_count": restoredCount,
		"failed_count":   0,
		"invalid_count":  invalidCount,
		"skipped_count":  skippedCount,
		"total_count":    len(req.IDs),
	})
}
