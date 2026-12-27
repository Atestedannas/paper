package handler

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/middleware"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"github.com/paper-format-checker/backend/internal/utils"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var passwordResetMu sync.Mutex
var passwordResetCodes = map[string]passwordResetCode{}
var passwordResetTokens = map[string]passwordResetToken{}

func (h *AuthHandler) setRefreshTokenCookie(c *gin.Context, token string, expiresAt time.Time) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 0 {
		maxAge = 0
	}
	secure := h.config != nil && strings.EqualFold(h.config.Server.Env, "production")
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("refresh_token", token, maxAge, "/", "", secure, true)
}

type passwordResetCode struct {
	Code      string
	ExpiresAt time.Time
}

type passwordResetToken struct {
	Email     string
	ExpiresAt time.Time
}

// AuthHandler 认证处理器
type AuthHandler struct {
	userService           service.UserService
	alipayService         *service.AlipayService
	alipayQRSessionStore  *service.AlipayQRLoginSessionStore
	wechatService         *service.WechatLoginService
	config                *config.Config
	db                    *gorm.DB
	tokenBlacklistService *service.TokenBlacklistService
	refreshTokenService   *service.RefreshTokenService
	loginGuard            *middleware.AdminLoginGuard
}

// NewAuthHandler 创建认证处理器实例
func NewAuthHandler(config *config.Config, db *gorm.DB) *AuthHandler {
	return &AuthHandler{
		userService:           service.NewUserService(),
		alipayService:         service.NewAlipayService(config),
		alipayQRSessionStore:  service.NewAlipayQRLoginSessionStore(),
		wechatService:         service.NewWechatLoginService(config),
		config:                config,
		db:                    db,
		tokenBlacklistService: service.NewTokenBlacklistService(db),
		refreshTokenService:   service.NewRefreshTokenService(db),
		loginGuard:            middleware.DefaultAdminLoginGuard(),
	}
}

func (h *AuthHandler) adminLoginGuard() *middleware.AdminLoginGuard {
	if h.loginGuard != nil {
		return h.loginGuard
	}
	return middleware.DefaultAdminLoginGuard()
}

func (h *AuthHandler) canUserAccessAdmin(c *gin.Context, user *model.User) bool {
	if user == nil {
		return false
	}
	if service.IsAdminRole(user.Role) {
		return true
	}
	for _, r := range user.Roles {
		if service.IsAdminRole(r.Code) {
			return true
		}
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	return service.UserCanAccessAdmin(ctx, h.db, user.ID, user.Role)
}

func (h *AuthHandler) buildAuthUserPayload(c *gin.Context, user *model.User) map[string]interface{} {
	if user == nil {
		return map[string]interface{}{}
	}
	raw, err := json.Marshal(user)
	if err != nil {
		return map[string]interface{}{
			"id":               user.ID,
			"username":         user.Username,
			"email":            user.Email,
			"role":             user.Role,
			"roles":            user.Roles,
			"can_access_admin": h.canUserAccessAdmin(c, user),
		}
	}
	payload := map[string]interface{}{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		payload = map[string]interface{}{}
	}
	payload["can_access_admin"] = h.canUserAccessAdmin(c, user)
	return payload
}

// GetAdminCaptcha 获取后台登录图形验证码（SVG data URL）。
func (h *AuthHandler) GetAdminCaptcha(c *gin.Context) {
	id, image, _ := h.adminLoginGuard().GenerateCaptcha()
	utils.Success(c, gin.H{
		"captcha_id":    id,
		"captcha_image": image,
		"expires_in":    300,
	})
}

// AdminLoginRequest 后台专用登录请求结构体（含一次性验证码）。
type AdminLoginRequest struct {
	Account     string `json:"email"`
	Username    string `json:"username"`
	Password    string `json:"password" binding:"required"`
	CaptchaID   string `json:"captcha_id" binding:"required"`
	CaptchaCode string `json:"captcha_code" binding:"required"`
}

// AdminLogin 后台专用登录接口（真实 IP + 账号双维度锁定 + 验证码校验 + 自定义角色准入判定）。
func (h *AuthHandler) AdminLogin(c *gin.Context) {
	var req AdminLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, "请填写完整的账号、密码和验证码")
		return
	}
	account := strings.TrimSpace(req.Account)
	if account == "" {
		account = strings.TrimSpace(req.Username)
	}
	if account == "" {
		utils.BadRequest(c, "请输入管理员账号")
		return
	}

	ip := middleware.ClientIP(c)
	guard := h.adminLoginGuard()
	if allowed, retryAfter := guard.CheckAllowed(ip, account); !allowed {
		mins := (retryAfter + 59) / 60
		utils.ErrorResponse(c, http.StatusTooManyRequests, fmt.Sprintf("连续登录失败次数过多，已锁定，请约 %d 分钟后再试", mins), "login_locked")
		return
	}

	if !guard.VerifyCaptcha(req.CaptchaID, req.CaptchaCode) {
		locked, rem, retryAfter := guard.RecordFailure(ip, account)
		if locked {
			mins := (retryAfter + 59) / 60
			utils.ErrorResponse(c, http.StatusTooManyRequests, fmt.Sprintf("连续失败次数过多，账号与IP已锁定 %d 分钟", mins), "login_locked")
			return
		}
		utils.ErrorResponse(c, http.StatusBadRequest, fmt.Sprintf("验证码错误或已过期（还可尝试 %d 次）", rem), "invalid_captcha")
		return
	}

	user, err := h.userService.Login(account, req.Password)
	if err != nil {
		locked, rem, retryAfter := guard.RecordFailure(ip, account)
		if locked {
			mins := (retryAfter + 59) / 60
			utils.ErrorResponse(c, http.StatusTooManyRequests, fmt.Sprintf("连续失败次数过多，账号与IP已锁定 %d 分钟", mins), "login_locked")
			return
		}
		utils.ErrorResponse(c, http.StatusUnauthorized, fmt.Sprintf("账号或密码错误（还可尝试 %d 次）", rem), "invalid_credentials")
		return
	}

	if !h.canUserAccessAdmin(c, user) {
		utils.ErrorResponse(c, http.StatusForbidden, "当前账号没有后台管理权限", "admin_access_denied")
		return
	}

	guard.RecordSuccess(ip, account)
	h.issueLoginSession(c, user)
}

// SessionCheck 轻量级会话存活探测，供后台定时检查或切回标签页时及时感知被挤下线。
func (h *AuthHandler) SessionCheck(c *gin.Context) {
	rawUserID, exists := c.Get("user_id")
	uid, ok := rawUserID.(uuid.UUID)
	if !exists || !ok || uid == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}
	canAdmin := false
	if rawUser, ok := c.Get("user"); ok {
		if user, ok := rawUser.(*model.User); ok && user != nil {
			canAdmin = h.canUserAccessAdmin(c, user)
		}
	}
	utils.Success(c, gin.H{
		"valid":            true,
		"user_id":          uid,
		"can_access_admin": canAdmin,
	})
}

func (h *AuthHandler) issueLoginSession(c *gin.Context, user *model.User) {
	// 每次登录递增会话版本，先前登录签发的 AccessToken / RefreshToken 立即失效
	tokenVersion, err := h.nextTokenVersion(user.ID)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "failed to start session", err.Error())
		return
	}
	if h.refreshTokenService != nil {
		_ = h.refreshTokenService.RevokeUserRefreshTokens(user.ID, "superseded_by_new_login")
	}

	// 生成JWT令牌
	token, err := middleware.GenerateToken(h.config, user.ID, user.Username, tokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate token")
		return
	}

	// 生成刷新令牌
	refreshToken, refreshExpiresAt, err := middleware.GenerateRefreshToken(h.config, user.ID, tokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate refresh token")
		return
	}

	// 保存刷新令牌到数据库
	_, err = h.refreshTokenService.CreateRefreshToken(refreshToken, user.ID, tokenVersion, refreshExpiresAt)
	if err != nil {
		utils.InternalServerError(c, "failed to save refresh token")
		return
	}

	// 返回响应
	h.setRefreshTokenCookie(c, refreshToken, refreshExpiresAt)
	utils.Success(c, gin.H{
		"access_token":  token,
		"refresh_token": refreshToken,
		"token_type":    "Bearer",
		"expires_in":    int64(h.config.JWT.AccessTokenExpiry.Seconds()),
		"user":          h.buildAuthUserPayload(c, user),
	})
}

// GetAlipayQRSession creates a pollable QR login session.
func (h *AuthHandler) GetAlipayQRSession(c *gin.Context) {
	session := service.NewAlipayQRLoginSession(10 * time.Minute)
	alipayAuthURL, err := h.alipayService.GenerateQRSessionURLWithState(session.State)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "failed to generate alipay auth url", err.Error())
		return
	}

	h.alipayQRSessionStore.SavePending(session, alipayAuthURL)
	resp := gin.H{
		"auth_url":   alipayAuthURL,
		"session_id": session.SessionID,
		"status":     service.AlipayQRLoginPending,
		"expires_at": session.ExpiresAt,
	}
	if qrDataURL, qrErr := service.GenerateQRCodeDataURL(alipayAuthURL, 220); qrErr == nil && qrDataURL != "" {
		resp["qr_code_data_url"] = qrDataURL
	} else if qrErr != nil {
		log.Printf("[AlipayQRSession] local qrcode generation failed: %v", qrErr)
	}
	utils.Success(c, resp)
}

// GetAlipayQRSessionStatus returns the current QR login status for frontend polling.
func (h *AuthHandler) GetAlipayQRSessionStatus(c *gin.Context) {
	sessionID := c.Param("session_id")
	if sessionID == "" {
		sessionID = c.Query("session_id")
	}
	if sessionID == "" {
		utils.BadRequest(c, "missing session_id")
		return
	}

	session, ok := h.alipayQRSessionStore.Get(sessionID)
	if !ok {
		utils.NotFound(c, "alipay qr session not found")
		return
	}
	utils.Success(c, session)
}

// RegisterRequest 注册请求结构体
type RegisterRequest struct {
	Username string `json:"username" binding:"required"`
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required,min=6"`
}

// LoginRequest 登录请求结构体
type LoginRequest struct {
	Account  string `json:"email" binding:"required"` // 支持邮箱或用户名登录
	Password string `json:"password" binding:"required"`
}

// AuthResponse 认证响应结构体
type AuthResponse struct {
	Token string `json:"token"`
	User  any    `json:"user"`
}

// Register 用户注册
func (h *AuthHandler) Register(c *gin.Context) {
	var req RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// 密码复杂度验证
	if !h.isPasswordComplex(req.Password) {
		utils.BadRequest(c, "密码必须包含大小写字母、数字和特殊字符")
		return
	}

	// 注册用户
	user, err := h.userService.Register(req.Username, req.Email, req.Password)
	if err != nil {
		if err.Error() == "service unavailable" {
			utils.InternalServerError(c, "registration service unavailable")
			return
		}
		utils.BadRequest(c, err.Error())
		return
	}

	// 生成JWT令牌（新注册用户尚无其他会话，直接使用用户当前版本）
	token, err := middleware.GenerateToken(h.config, user.ID, user.Username, user.TokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate token")
		return
	}

	// 生成刷新令牌
	refreshToken, refreshExpiresAt, err := middleware.GenerateRefreshToken(h.config, user.ID, user.TokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate refresh token")
		return
	}

	// 保存刷新令牌到数据库
	_, err = h.refreshTokenService.CreateRefreshToken(refreshToken, user.ID, user.TokenVersion, refreshExpiresAt)
	if err != nil {
		utils.InternalServerError(c, "failed to save refresh token")
		return
	}
	h.setRefreshTokenCookie(c, refreshToken, refreshExpiresAt)

	// 返回响应
	utils.Created(c, gin.H{
		"access_token":  token,
		"refresh_token": refreshToken,
		"token_type":    "Bearer",
		"expires_in":    int64(h.config.JWT.AccessTokenExpiry.Seconds()),
		"user":          user,
	})
}

// Login 用户登录
func (h *AuthHandler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// 登录验证
	user, err := h.userService.Login(req.Account, req.Password)
	if err != nil {
		utils.Unauthorized(c, err.Error())
		return
	}

	h.issueLoginSession(c, user)
}

// GetProfile 获取用户资料
func (h *AuthHandler) GetProfile(c *gin.Context) {
	// 从上下文获取用户ID
	userID, _ := c.Get("user_id")

	// 获取用户信息
	user, err := h.userService.GetUserByID(userID.(uuid.UUID))
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取用户信息失败", err.Error())
		return
	}

	// 返回响应（附带 can_access_admin 以便前端动态判断是否放行自定义后台角色）
	utils.Success(c, h.buildAuthUserPayload(c, user))
}

// UpdateProfile 更新用户资料
func (h *AuthHandler) UpdateProfile(c *gin.Context) {
	// 从上下文获取用户ID
	userID, _ := c.Get("user_id")

	// 获取用户信息
	user, err := h.userService.GetUserByID(userID.(uuid.UUID))
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "获取用户信息失败", err.Error())
		return
	}

	// 解析请求数据（同时兼容 full_name 与前端 ProfileView 传递的 username）
	var req struct {
		FullName string  `json:"full_name"`
		Username string  `json:"username"`
		Avatar   *string `json:"avatar"`
		Email    string  `json:"email"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	req.FullName = strings.TrimSpace(req.FullName)
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)

	profileUpdates := make(map[string]interface{})

	if req.FullName != "" {
		nameLen := utf8.RuneCountInString(req.FullName)
		if nameLen < 1 || nameLen > 100 {
			utils.BadRequest(c, "昵称长度应在 1-100 个字符之间")
			return
		}
		user.FullName = req.FullName
		profileUpdates["full_name"] = req.FullName
	}

	if req.Username != "" {
		unameLen := utf8.RuneCountInString(req.Username)
		if unameLen < 2 || unameLen > 50 {
			utils.BadRequest(c, "用户名长度应在 2-50 个字符之间")
			return
		}
		if req.Username != user.Username && h.db != nil {
			var count int64
			if err := h.db.Model(&model.User{}).Where("username = ? AND id != ?", req.Username, user.ID).Count(&count).Error; err == nil && count > 0 {
				utils.BadRequest(c, "用户名已被占用")
				return
			}
		}
		user.Username = req.Username
		profileUpdates["username"] = req.Username
		if req.FullName == "" && strings.TrimSpace(user.FullName) == "" {
			user.FullName = req.Username
			profileUpdates["full_name"] = req.Username
		}
	}

	if req.Avatar != nil {
		validatedAvatar, avatarErr := utils.ValidateAvatarURL(*req.Avatar)
		if avatarErr != nil {
			utils.BadRequest(c, avatarErr.Error())
			return
		}
		user.Avatar = validatedAvatar
		profileUpdates["avatar"] = validatedAvatar
	}

	if req.Email != "" {
		if !utils.IsValidEmail(req.Email) {
			utils.BadRequest(c, "请输入有效的邮箱地址")
			return
		}
		normalizedEmail := strings.ToLower(req.Email)
		if !strings.EqualFold(normalizedEmail, user.Email) {
			if !service.UserHasAdminRole(c.Request.Context(), h.db, user.ID, user.Role) {
				utils.BadRequest(c, "为保障账号安全，暂不支持直接修改绑定邮箱")
				return
			}
			if h.db != nil {
				var count int64
				if err := h.db.Model(&model.User{}).Where("LOWER(email) = ? AND id != ?", normalizedEmail, user.ID).Count(&count).Error; err == nil && count > 0 {
					utils.BadRequest(c, "邮箱已被其他账号使用")
					return
				}
			}
			log.Printf("[AUTH_AUDIT] admin email changed user=%s old=%s new=%s", user.ID, user.Email, normalizedEmail)
			user.Email = normalizedEmail
			profileUpdates["email"] = normalizedEmail
		}
	}

	// 仅局部更新资料白名单字段，绝不覆盖 token_version / free_checks / role / status。
	if len(profileUpdates) > 0 {
		if err := h.userService.UpdateUserProfile(user.ID, profileUpdates); err != nil {
			utils.ErrorResponse(c, http.StatusInternalServerError, "更新用户资料失败", err.Error())
			return
		}
	}

	// 返回响应
	utils.Success(c, user)
}

// GetAlipayAuthURL 获取支付宝登录URL
func (h *AuthHandler) GetAlipayAuthURL(c *gin.Context) {
	// 初始化支付宝服务
	alipayService := service.NewAlipayService(h.config)

	// 生成支付宝扫码登录的二维码URL
	alipayAuthURL, state, err := alipayService.GenerateQRCodeURL()

	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "failed to generate alipay auth url", err.Error())
		return
	}

	setAlipayLoginStateCookie(c, state)
	resp := gin.H{
		"auth_url": alipayAuthURL,
		"state":    state,
	}
	if qrDataURL, qrErr := service.GenerateQRCodeDataURL(alipayAuthURL, 220); qrErr == nil && qrDataURL != "" {
		resp["qr_code_data_url"] = qrDataURL
	} else if qrErr != nil {
		log.Printf("[GetAlipayAuthURL] local qrcode generation failed: %v", qrErr)
	}
	utils.Success(c, resp)
}

// RedirectAlipayLogin redirects the browser to Alipay OAuth login.
func (h *AuthHandler) RedirectAlipayLogin(c *gin.Context) {
	alipayAuthURL, state, err := h.alipayService.GenerateQRCodeURL()
	if err != nil {
		utils.InternalServerError(c, "failed to generate alipay auth url")
		return
	}
	setAlipayLoginStateCookie(c, state)
	c.Redirect(http.StatusFound, alipayAuthURL)
}

// AlipayAuthCallback 支付宝登录回调（GET 重定向 / POST API 均支持）
func (h *AuthHandler) AlipayAuthCallback(c *gin.Context) {
	// GET: platform redirect appends auth_code as query param

	if c.Query("flow") != "" || c.Query("flowT") != "" || c.Query("flowSign") != "" {
		state := c.Query("state")
		if h.alipayQRSessionStore.HasState(state) {
			c.Header("Content-Type", "text/html; charset=utf-8")
			c.String(http.StatusOK, alipayQRLoginConfirmedHTML())
			return
		}
		c.String(http.StatusOK, "success")
		return
	}
	code := c.Query("auth_code")
	state := c.Query("state")
	// POST: frontend may send JSON body
	if code == "" {
		var body struct {
			AuthCode string `json:"auth_code"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			code = body.AuthCode
		}
	}

	if code == "" {
		if h.failAlipayQRSession(c, state, "missing authorization code") {
			return
		}
		utils.BadRequest(c, "missing authorization code")
		return
	}
	if state == "" || (!alipayLoginStateMatches(c, state) && !h.alipayQRSessionStore.HasState(state)) {
		if h.failAlipayQRSession(c, state, "invalid alipay login state") {
			return
		}
		utils.BadRequest(c, "invalid alipay login state")
		return
	}

	// 初始化支付宝服务
	alipayService := service.NewAlipayService(h.config)

	// 用授权码换取访问令牌
	redirectURL := h.config.Alipay.RedirectURL
	if h.alipayQRSessionStore.HasState(state) {
		redirectURL = alipayService.QRRedirectURL()
	}
	token, err := alipayService.ExchangeCodeForTokenWithRedirectURL(code, redirectURL)
	if err != nil {
		if h.failAlipayQRSession(c, state, "failed to exchange code for token: "+err.Error()) {
			return
		}
		utils.InternalServerError(c, "failed to exchange code for token")
		return
	}

	// 获取用户信息
	userInfo, err := alipayService.GetUserInfo(token.AccessToken)
	if err != nil {
		if h.failAlipayQRSession(c, state, "failed to get alipay user info: "+err.Error()) {
			return
		}
		utils.InternalServerError(c, "failed to get alipay user info")
		return
	}

	// 创建或更新用户
	user, err := h.userService.CreateOrUpdateAlipayUser(
		userInfo.UserID,
		userInfo.UserID, // 支付宝的user_id作为open_id
		userInfo.Nickname,
		userInfo.Avatar,
		userInfo.Gender,
	)
	if err != nil {
		if h.failAlipayQRSession(c, state, "failed to create or update alipay user: "+err.Error()) {
			return
		}
		utils.InternalServerError(c, "failed to create or update alipay user")
		return
	}

	// 第三方登录同样视为一次新登录，递增会话版本并显式吊销历史 refresh token
	tokenVersion, err := h.nextTokenVersion(user.ID)
	if err != nil {
		if h.failAlipayQRSession(c, state, "failed to start session: "+err.Error()) {
			return
		}
		utils.InternalServerError(c, "failed to start session")
		return
	}
	if h.refreshTokenService != nil {
		_ = h.refreshTokenService.RevokeUserRefreshTokens(user.ID, "superseded_by_new_login")
	}

	// 生成JWT令牌
	tokenStr, err := middleware.GenerateToken(h.config, user.ID, user.Username, tokenVersion)
	if err != nil {
		if h.failAlipayQRSession(c, state, "failed to generate token: "+err.Error()) {
			return
		}
		utils.InternalServerError(c, "failed to generate token")
		return
	}

	// 生成刷新令牌
	refreshToken, refreshExpiresAt, err := middleware.GenerateRefreshToken(h.config, user.ID, tokenVersion)
	if err != nil {
		if h.failAlipayQRSession(c, state, "failed to generate refresh token: "+err.Error()) {
			return
		}
		utils.InternalServerError(c, "failed to generate refresh token")
		return
	}

	// 保存刷新令牌到数据库
	_, err = h.refreshTokenService.CreateRefreshToken(refreshToken, user.ID, tokenVersion, refreshExpiresAt)
	if err != nil {
		if h.failAlipayQRSession(c, state, "failed to save refresh token: "+err.Error()) {
			return
		}
		utils.InternalServerError(c, "failed to save refresh token")
		return
	}

	if state != "" {
		if _, ok := h.alipayQRSessionStore.AuthorizeByState(
			state,
			tokenStr,
			refreshToken,
			"Bearer",
			int64(h.config.JWT.AccessTokenExpiry.Seconds()),
			user,
		); ok {
			c.Header("Content-Type", "text/html; charset=utf-8")
			c.String(http.StatusOK, alipayQRLoginConfirmedHTML())
			return
		}
	}

	utils.Success(c, gin.H{
		"access_token":  tokenStr,
		"refresh_token": refreshToken,
		"token_type":    "Bearer",
		"expires_in":    int64(h.config.JWT.AccessTokenExpiry.Seconds()),
		"user":          user,
	})
}

func (h *AuthHandler) failAlipayQRSession(c *gin.Context, state, message string) bool {
	if state == "" {
		return false
	}
	if _, ok := h.alipayQRSessionStore.FailByState(state, message); !ok {
		return false
	}
	log.Printf("[AlipayQRCallback] session failed state=%s error=%s", state, message)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, alipayQRLoginFailedHTML())
	return true
}

func alipayQRLoginConfirmedHTML() string {
	return `<!doctype html><html><head><meta charset="utf-8"><title>支付宝登录确认</title></head><body>支付宝登录已确认，请回到电脑页面。<script>function closeAlipay(){if(window.AlipayJSBridge){AlipayJSBridge.call('closeWebview')}else{document.addEventListener('AlipayJSBridgeReady',function(){AlipayJSBridge.call('closeWebview')},false)}}closeAlipay();</script></body></html>`
}

func alipayQRLoginFailedHTML() string {
	return `<!doctype html><html><head><meta charset="utf-8"><title>支付宝登录失败</title></head><body>支付宝登录失败，请回到电脑页面重试。<script>function closeAlipay(){if(window.AlipayJSBridge){AlipayJSBridge.call('closeWebview')}else{document.addEventListener('AlipayJSBridgeReady',function(){AlipayJSBridge.call('closeWebview')},false)}}closeAlipay();</script></body></html>`
}

func setAlipayLoginStateCookie(c *gin.Context, state string) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("alipay_login_state", state, 600, "/", "", false, true)
}

func alipayLoginStateMatches(c *gin.Context, state string) bool {
	expected, err := c.Cookie("alipay_login_state")
	if err != nil {
		return false
	}
	c.SetCookie("alipay_login_state", "", -1, "/", "", false, true)
	return expected == state
}

// GetWechatAuthURL 获取微信登录URL
func (h *AuthHandler) GetWechatAuthURL(c *gin.Context) {
	wechatService := service.NewWechatLoginService(h.config)

	wechatAuthURL, state, err := wechatService.GenerateQRCodeURL()
	if err != nil {
		if errors.Is(err, service.ErrWechatConfigMissing) {
			utils.ErrorResponse(c, http.StatusServiceUnavailable, service.ErrWechatConfigMissing.Error(), err.Error())
			return
		}
		utils.InternalServerError(c, "生成微信登录链接失败")
		return
	}

	setWechatLoginStateCookie(c, state)
	resp := gin.H{
		"auth_url": wechatAuthURL,
		"state":    state,
	}
	if qrDataURL, qrErr := service.GenerateQRCodeDataURL(wechatAuthURL, 220); qrErr == nil && qrDataURL != "" {
		resp["qr_code_data_url"] = qrDataURL
	} else if qrErr != nil {
		log.Printf("[GetWechatAuthURL] local qrcode generation failed: %v", qrErr)
	}
	utils.Success(c, resp)
}

// RedirectWechatLogin redirects the browser to Wechat OAuth login.
func (h *AuthHandler) RedirectWechatLogin(c *gin.Context) {
	wechatAuthURL, state, err := h.wechatService.GenerateQRCodeURL()
	if err != nil {
		if errors.Is(err, service.ErrWechatConfigMissing) {
			utils.ErrorResponse(c, http.StatusServiceUnavailable, service.ErrWechatConfigMissing.Error(), err.Error())
			return
		}
		utils.InternalServerError(c, "生成微信登录链接失败")
		return
	}
	setWechatLoginStateCookie(c, state)
	c.Redirect(http.StatusFound, wechatAuthURL)
}

// WechatAuthCallback 微信登录回调（GET 重定向 / POST API 均支持）
func (h *AuthHandler) WechatAuthCallback(c *gin.Context) {
	code := c.Query("code")
	state := c.Query("state")

	if code == "" {
		var body struct {
			Code string `json:"code"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			code = body.Code
		}
	}

	if code == "" {
		utils.BadRequest(c, "missing authorization code")
		return
	}
	if state == "" || !wechatLoginStateMatches(c, state) {
		utils.BadRequest(c, "invalid wechat login state")
		return
	}

	wechatService := service.NewWechatLoginService(h.config)

	token, err := wechatService.ExchangeCodeForToken(code)
	if err != nil {
		utils.InternalServerError(c, "failed to exchange code for token")
		return
	}

	userInfo, err := wechatService.GetUserInfo(token.AccessToken, token.OpenID)
	if err != nil {
		utils.InternalServerError(c, "failed to get wechat user info")
		return
	}

	user, err := h.userService.CreateOrUpdateWechatUser(
		userInfo.OpenID,
		userInfo.Nickname,
		userInfo.UnionID,
		userInfo.HeadimgURL,
		userInfo.Sex,
	)
	if err != nil {
		utils.InternalServerError(c, "failed to create or update wechat user")
		return
	}

	// 微信登录同样视为一次新登录，递增会话版本并显式吊销历史 refresh token
	tokenVersion, err := h.nextTokenVersion(user.ID)
	if err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "failed to start session", err.Error())
		return
	}
	if h.refreshTokenService != nil {
		_ = h.refreshTokenService.RevokeUserRefreshTokens(user.ID, "superseded_by_new_login")
	}

	tokenStr, err := middleware.GenerateToken(h.config, user.ID, user.Username, tokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate token")
		return
	}

	refreshToken, refreshExpiresAt, err := middleware.GenerateRefreshToken(h.config, user.ID, tokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate refresh token")
		return
	}

	_, err = h.refreshTokenService.CreateRefreshToken(refreshToken, user.ID, tokenVersion, refreshExpiresAt)
	if err != nil {
		utils.InternalServerError(c, "failed to save refresh token")
		return
	}

	utils.Success(c, gin.H{
		"access_token":  tokenStr,
		"refresh_token": refreshToken,
		"token_type":    "Bearer",
		"expires_in":    int64(h.config.JWT.AccessTokenExpiry.Seconds()),
		"user":          user,
	})
}

func setWechatLoginStateCookie(c *gin.Context, state string) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("wechat_login_state", state, 600, "/", "", false, true)
}

func wechatLoginStateMatches(c *gin.Context, state string) bool {
	expected, err := c.Cookie("wechat_login_state")
	if err != nil {
		return false
	}
	c.SetCookie("wechat_login_state", "", -1, "/", "", false, true)
	return expected == state
}

// ChangePassword 修改密码
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	// 从上下文获取用户ID
	rawUserID, exists := c.Get("user_id")
	uid, ok := rawUserID.(uuid.UUID)
	if !exists || !ok || uid == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}

	// 解析请求数据
	var req struct {
		OldPassword string `json:"old_password" binding:"required"`
		NewPassword string `json:"new_password" binding:"required,min=8,max=20"` // 增强密码复杂度要求
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// 密码复杂度验证
	if !h.isPasswordComplex(req.NewPassword) {
		utils.BadRequest(c, "密码必须包含大小写字母、数字和特殊字符")
		return
	}

	// 修改密码
	if err := h.userService.ChangePassword(uid, req.OldPassword, req.NewPassword); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// 改密成功后强制撤销该用户已有 AccessToken 与 RefreshToken，踢出旧会话
	if err := h.revokeAllUserSessions(c, uid, "password changed"); err != nil {
		utils.InternalServerError(c, "failed to revoke existing sessions")
		return
	}

	// 返回响应
	utils.Success(c, gin.H{"message": "password changed successfully"})
}

func (h *AuthHandler) SendResetCode(c *gin.Context) {
	var req struct {
		Email string `json:"email" binding:"required,email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	// Fail closed until a real out-of-band delivery channel is configured.
	// Returning the code in the API response lets anyone reset any account.
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "password reset delivery is not configured"})
}

func (h *AuthHandler) VerifyResetCode(c *gin.Context) {
	var req struct {
		Email string `json:"email" binding:"required,email"`
		Code  string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	passwordResetMu.Lock()
	entry, ok := passwordResetCodes[email]
	if !ok || entry.Code != req.Code || time.Now().After(entry.ExpiresAt) {
		passwordResetMu.Unlock()
		utils.BadRequest(c, "invalid or expired reset code")
		return
	}
	delete(passwordResetCodes, email)
	token := uuid.NewString()
	passwordResetTokens[token] = passwordResetToken{Email: email, ExpiresAt: time.Now().Add(10 * time.Minute)}
	passwordResetMu.Unlock()

	utils.Success(c, gin.H{"reset_token": token, "expires_in": 600})
}

func (h *AuthHandler) ResetPasswordByCode(c *gin.Context) {
	var req struct {
		ResetToken  string `json:"reset_token" binding:"required"`
		NewPassword string `json:"new_password" binding:"required,min=8,max=20"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.BadRequest(c, err.Error())
		return
	}
	if !h.isPasswordComplex(req.NewPassword) {
		utils.BadRequest(c, "password must contain uppercase, lowercase, digit, and special character")
		return
	}

	passwordResetMu.Lock()
	entry, ok := passwordResetTokens[req.ResetToken]
	if !ok || time.Now().After(entry.ExpiresAt) {
		passwordResetMu.Unlock()
		utils.BadRequest(c, "invalid or expired reset token")
		return
	}
	delete(passwordResetTokens, req.ResetToken)
	passwordResetMu.Unlock()

	var targetUser model.User
	if err := h.db.Where("email = ?", entry.Email).First(&targetUser).Error; err != nil {
		utils.InternalServerError(c, "failed to locate account")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), 12)
	if err != nil {
		utils.InternalServerError(c, "failed to hash password")
		return
	}
	if err := h.db.Model(&model.User{}).Where("id = ?", targetUser.ID).Updates(map[string]interface{}{
		"password_hash": string(hash),
		"updated_at":    time.Now(),
	}).Error; err != nil {
		utils.InternalServerError(c, "failed to reset password")
		return
	}

	// 重置密码后同样强制撤销所有已有会话令牌
	if err := h.revokeAllUserSessions(c, targetUser.ID, "password reset"); err != nil {
		utils.InternalServerError(c, "failed to revoke existing sessions")
		return
	}

	utils.Success(c, gin.H{"message": "password reset successfully"})
}

// RefreshToken 刷新访问令牌
func (h *AuthHandler) RefreshToken(c *gin.Context) {
	// 解析请求数据
	var req struct {
		RefreshToken string `json:"refresh_token"`
		AccessToken  string `json:"access_token"`
	}

	if cookie, err := c.Cookie("refresh_token"); err == nil {
		req.RefreshToken = cookie
	}
	if req.RefreshToken == "" && c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			utils.BadRequest(c, err.Error())
			return
		}
	}
	if req.RefreshToken == "" {
		utils.Unauthorized(c, "refresh session required")
		return
	}

	// 验证刷新令牌
	oldRefreshToken, err := h.refreshTokenService.ValidateRefreshToken(
		req.RefreshToken,
		h.config.JWT.MaxRefreshCount,
	)
	if err != nil {
		switch err {
		case service.ErrRefreshTokenNotFound:
			utils.Unauthorized(c, "invalid refresh token")
		case service.ErrRefreshTokenExpired:
			utils.Unauthorized(c, "refresh token expired")
		case service.ErrRefreshTokenRevoked:
			utils.Unauthorized(c, "refresh token revoked")
		case service.ErrMaxRefreshExceeded:
			utils.Unauthorized(c, "maximum refresh count exceeded, please login again")
		default:
			utils.Unauthorized(c, "invalid refresh token")
		}
		return
	}

	// 获取用户信息
	user, err := h.userService.GetUserByID(oldRefreshToken.UserID)
	if err != nil {
		utils.Unauthorized(c, "user not found")
		return
	}

	// 旧会话的 refresh token 不能用来续命：版本不一致即拒绝刷新并返回明确被挤下线错误码
	if oldRefreshToken.TokenVersion != user.TokenVersion {
		utils.ErrorResponse(c, http.StatusUnauthorized, "账号已在其他位置登录，当前会话已下线", "session_kicked")
		return
	}

	var oldAccessClaims *middleware.JWTClaims
	if req.AccessToken != "" {
		oldAccessClaims, err = h.parseAccessToken(req.AccessToken)
		if err != nil || oldAccessClaims.UserID != user.ID {
			utils.Unauthorized(c, "invalid access token")
			return
		}
	}

	// 生成新的访问令牌（延续当前会话版本）
	newAccessToken, err := middleware.GenerateToken(h.config, user.ID, user.Username, user.TokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate new access token")
		return
	}

	// 生成新的刷新令牌
	newRefreshToken, newRefreshExpiresAt, err := middleware.GenerateRefreshToken(h.config, user.ID, user.TokenVersion)
	if err != nil {
		utils.InternalServerError(c, "failed to generate new refresh token")
		return
	}

	// 更新刷新令牌记录（滚动刷新，保留会话版本）
	_, err = h.refreshTokenService.RefreshToken(
		req.RefreshToken,
		newRefreshToken,
		newRefreshExpiresAt,
		user.TokenVersion,
		h.config.JWT.MaxRefreshCount,
	)
	if err != nil {
		utils.InternalServerError(c, "failed to update refresh token")
		return
	}
	h.setRefreshTokenCookie(c, newRefreshToken, newRefreshExpiresAt)

	if oldAccessClaims != nil {
		if err := h.tokenBlacklistService.AddToken(req.AccessToken, model.TokenTypeAccess, user.ID, oldAccessClaims.ExpiresAt.Time, "token refreshed"); err != nil {
			utils.InternalServerError(c, "failed to invalidate old access token")
			return
		}
	}

	// 返回响应
	utils.Success(c, gin.H{
		"access_token":  newAccessToken,
		"refresh_token": newRefreshToken,
		"token_type":    "Bearer",
		"expires_in":    int64(h.config.JWT.AccessTokenExpiry.Seconds()),
		"user":          h.buildAuthUserPayload(c, user),
	})
}

// Logout 退出登录
func (h *AuthHandler) Logout(c *gin.Context) {
	// 从上下文获取用户ID
	rawUserID, exists := c.Get("user_id")
	uid, ok := rawUserID.(uuid.UUID)
	if !exists || !ok || uid == uuid.Nil {
		utils.Unauthorized(c, "user not authenticated")
		return
	}

	if err := h.revokeAllUserSessions(c, uid, "user logout"); err != nil {
		utils.ErrorResponse(c, http.StatusInternalServerError, "注销会话失败", err.Error())
		return
	}

	// 返回响应
	utils.Success(c, gin.H{"message": "logged out successfully"})
}

// nextTokenVersion 递增用户会话版本并返回新版本。
// 使用 CAS（compare-and-swap）避免并发登录时两个请求拿到同一个版本。
func (h *AuthHandler) nextTokenVersion(userID uuid.UUID) (int64, error) {
	if h.db == nil {
		return 0, errors.New("database unavailable")
	}
	for attempt := 0; attempt < 5; attempt++ {
		var user model.User
		if err := h.db.Select("token_version").Where("id = ?", userID).First(&user).Error; err != nil {
			return 0, err
		}
		next := user.TokenVersion + 1
		result := h.db.Model(&model.User{}).
			Where("id = ? AND token_version = ?", userID, user.TokenVersion).
			Update("token_version", next)
		if result.Error != nil {
			return 0, result.Error
		}
		if result.RowsAffected == 1 {
			return next, nil
		}
	}
	return 0, errors.New("token version conflict after retries")
}

func (h *AuthHandler) revokeAllUserSessions(c *gin.Context, userID uuid.UUID, reason string) error {
	// 版本递增会让该用户此前所有 AccessToken 立即失效，避免只依赖按秒精度的
	// iat/revoked_at 比较（同秒签发的令牌可能绕过吊销）。
	if _, err := h.nextTokenVersion(userID); err != nil {
		return fmt.Errorf("failed to advance token version: %w", err)
	}

	accessExpiry := time.Hour
	if h.config != nil && h.config.JWT.AccessTokenExpiry > 0 {
		accessExpiry = h.config.JWT.AccessTokenExpiry
	}
	if h.tokenBlacklistService != nil {
		if err := h.tokenBlacklistService.RevokeUserAccessTokens(userID, time.Now().Add(accessExpiry), reason); err != nil {
			return fmt.Errorf("failed to revoke access tokens: %w", err)
		}
	}
	if h.refreshTokenService != nil {
		if err := h.refreshTokenService.RevokeUserRefreshTokens(userID, reason); err != nil {
			return fmt.Errorf("failed to revoke refresh tokens: %w", err)
		}
	}
	if c != nil {
		c.SetCookie("refresh_token", "", -1, "/", "", false, true)
	}
	return nil
}

func (h *AuthHandler) parseAccessToken(tokenString string) (*middleware.JWTClaims, error) {
	claims := &middleware.JWTClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(h.config.JWT.Secret), nil
	})
	if err != nil || !token.Valid || claims.ExpiresAt == nil {
		return nil, fmt.Errorf("invalid access token")
	}
	return claims, nil
}

// isPasswordComplex 检查密码复杂度
func (h *AuthHandler) isPasswordComplex(password string) bool {
	// 密码必须包含至少8个字符，包含大小写字母、数字和特殊字符
	var (
		lower   = false
		upper   = false
		digit   = false
		special = false
	)

	for _, char := range password {
		switch {
		case char >= 'a' && char <= 'z':
			lower = true
		case char >= 'A' && char <= 'Z':
			upper = true
		case char >= '0' && char <= '9':
			digit = true
		case char == '!' || char == '@' || char == '#' || char == '$' || char == '%' || char == '^' || char == '&' || char == '*' || char == '(' || char == ')' || char == '-' || char == '_' || char == '+' || char == '=' || char == '{' || char == '}' || char == '[' || char == ']' || char == '|' || char == '\\' || char == ':' || char == ';' || char == '"' || char == '\'' || char == '<' || char == '>' || char == ',' || char == '.' || char == '?' || char == '/':
			special = true
		}
	}

	return lower && upper && digit && special
}

func randomSixDigitCode() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "000000"
	}
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(b[:])%1000000)
}
