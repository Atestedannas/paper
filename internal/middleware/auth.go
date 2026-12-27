package middleware

import (
	"errors"
	"github.com/paper-format-checker/backend/internal/utils"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"gorm.io/gorm"
)

func resolveAdminResource(path string) string {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "/api/v1/admin/")
	p = strings.TrimPrefix(p, "/api/admin/")
	p = strings.TrimPrefix(p, "api/v1/admin/")
	p = strings.TrimPrefix(p, "api/admin/")
	if p == "" {
		return "system"
	}

	segments := strings.Split(strings.Trim(p, "/"), "/")
	segment := segments[0]
	if segment == "settings" && len(segments) > 1 {
		if strings.HasPrefix(segments[1], "payment") {
			return "payment"
		}
		if strings.HasPrefix(segments[1], "support") || strings.HasPrefix(segments[1], "contact") {
			return "support"
		}
	}
	switch segment {
	case "contact":
		return "support"
	case "users":
		return "user"
	case "papers", "paper-history", "batch":
		return "paper"
	case "orders", "order", "order-appeals":
		return "order"
	case "roles", "permissions", "permission-packages", "role-permission-assign", "user-role-assign", "user-permission-assign", "acl", "casbin", "data-rules":
		return "rbac"
	case "promo-codes":
		return "promo-code"
	case "billing":
		return "billing"
	case "support":
		return "support"
	case "menus", "settings", "stats", "dashboard", "upload":
		return "system"
	case "templates", "standards":
		return "template"
	case "universities":
		return "university"
	default:
		if strings.HasSuffix(segment, "s") && len(segment) > 1 {
			return strings.TrimSuffix(segment, "s")
		}
		return segment
	}
}

func abortSessionKicked(c *gin.Context) {
	if c != nil && c.Request != nil && c.Request.Body != nil && c.Request.ContentLength > 0 && c.Request.ContentLength <= 64*1024 {
		_, _ = io.CopyN(io.Discard, c.Request.Body, c.Request.ContentLength)
	}
	utils.ErrorResponse(c, http.StatusUnauthorized, "账号已在其他位置登录，当前会话已下线", "session_kicked")
	c.Abort()
}

func isAdminRBACSelfMenuPath(path string) bool {
	p := strings.Trim(strings.TrimSpace(path), "/")
	p = strings.TrimPrefix(p, "api/v1/admin/")
	p = strings.TrimPrefix(p, "api/admin/")
	return p == "menus/user-tree" || p == "menus/user"
}

// JWTClaims JWT声明结构体
type JWTClaims struct {
	UserID       uuid.UUID `json:"user_id"`
	Username     string    `json:"username"`
	TokenVersion int64     `json:"token_version"`
	jwt.RegisteredClaims
}

func effectiveUserRole(user *model.User) string {
	for _, role := range user.Roles {
		if strings.EqualFold(strings.TrimSpace(role.Code), "super_admin") {
			return "super_admin"
		}
	}
	for _, role := range user.Roles {
		if strings.EqualFold(strings.TrimSpace(role.Code), "admin") && !service.IsAdminRole(user.Role) {
			return "admin"
		}
	}
	return user.Role
}

func abortUnauthorized(c *gin.Context, message string) {
	if c != nil && c.Request != nil && c.Request.Body != nil && c.Request.ContentLength > 0 && c.Request.ContentLength <= 64*1024 {
		_, _ = io.CopyN(io.Discard, c.Request.Body, c.Request.ContentLength)
	}
	utils.Unauthorized(c, message)
	c.Abort()
}

// AuthMiddleware 认证中间件
func AuthMiddleware(config *config.Config, db *gorm.DB) gin.HandlerFunc {
	tokenBlacklistService := service.NewTokenBlacklistService(db)
	userService := service.NewUserService()

	return func(c *gin.Context) {
		// 获取Authorization头
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			abortUnauthorized(c, "缺少认证信息，请先登录")
			return
		}

		// 解析Bearer令牌
		parts := strings.SplitN(authHeader, " ", 2)
		if !(len(parts) == 2 && parts[0] == "Bearer") {
			abortUnauthorized(c, "认证格式无效")
			return
		}

		tokenString := parts[1]

		// 先解析 JWT 签名与有效期，再做单次黑名单/整用户吊销合并查询
		claims := &JWTClaims{}
		token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
			// 验证签名算法
			if token.Method != jwt.SigningMethodHS256 {
				return nil, errors.New("unexpected signing method")
			}
			return []byte(config.JWT.Secret), nil
		}, jwt.WithExpirationRequired())

		if err != nil || !token.Valid {
			abortUnauthorized(c, "登录已过期，请重新登录")
			return
		}

		// 检查令牌是否过期
		if claims.ExpiresAt == nil || claims.ExpiresAt.Before(time.Now()) {
			abortUnauthorized(c, "登录已过期，请重新登录")
			return
		}
		if claims.IssuedAt == nil || tokenBlacklistService.IsAccessTokenRevoked(tokenString, claims.UserID, claims.IssuedAt.Time) {
			abortUnauthorized(c, "登录已失效，请重新登录")
			return
		}

		// 获取用户信息
		user, err := userService.GetUserByID(claims.UserID)
		if err != nil {
			abortUnauthorized(c, "用户不存在")
			return
		}

		// 检查用户状态
		if user.Status != "active" {
			abortUnauthorized(c, "账号已被禁用")
			return
		}

		// 会话版本校验：后一次登录（或登出/改密）递增用户版本后，
		// 之前签发的 JWT 即使签名与有效期都正常也必须失效。
		if claims.TokenVersion != user.TokenVersion {
			abortSessionKicked(c)
			return
		}

		// 将用户信息存储到上下文
		c.Set("user_id", claims.UserID)
		c.Set("username", claims.Username)
		c.Set("user", user)
		c.Set("role", effectiveUserRole(user))

		c.Next()
	}
}

// GenerateToken 生成JWT令牌
func GenerateToken(config *config.Config, userID uuid.UUID, username string, tokenVersion int64) (string, error) {
	// 使用配置中的access_token_expiry，如果没有则使用默认值1小时
	expiry := config.JWT.AccessTokenExpiry
	if expiry == 0 {
		expiry = 1 * time.Hour
	}

	now := time.Now()
	// 设置JWT声明
	claims := JWTClaims{
		UserID:       userID,
		Username:     username,
		TokenVersion: tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(now.Add(expiry)),
			IssuedAt:  jwt.NewNumericDate(now),
			Issuer:    "paper-format-checker",
			NotBefore: jwt.NewNumericDate(now),
		},
	}

	// 创建令牌
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	// 签名令牌
	tokenString, err := token.SignedString([]byte(config.JWT.Secret))
	if err != nil {
		return "", err
	}

	return tokenString, nil
}

// GenerateRefreshToken 生成刷新令牌
func GenerateRefreshToken(config *config.Config, userID uuid.UUID, tokenVersion int64) (string, time.Time, error) {
	// 使用配置中的refresh_token_expiry，如果没有则使用默认值30天
	expiry := config.JWT.RefreshTokenExpiry
	if expiry == 0 {
		expiry = 30 * 24 * time.Hour
	}

	now := time.Now()
	expiresAt := now.Add(expiry)

	// 刷新令牌有效期更长
	claims := JWTClaims{
		UserID:       userID,
		TokenVersion: tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(now),
			Issuer:    "paper-format-checker-refresh",
			NotBefore: jwt.NewNumericDate(now),
		},
	}

	// 创建令牌
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	// 签名令牌
	tokenString, err := token.SignedString([]byte(config.JWT.Secret))
	if err != nil {
		return "", time.Time{}, err
	}

	return tokenString, expiresAt, nil
}

// RequireMemberMiddleware 会员权限中间件
func RequireMemberMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 获取用户ID
		userID, exists := c.Get("user_id")
		if !exists {
			utils.Unauthorized(c, "请先登录")
			c.Abort()
			return
		}

		// 检查会员状态
		memberService := service.NewMemberService()
		isActive, err := memberService.CheckMemberStatus(userID.(uuid.UUID))
		if err != nil || !isActive {
			utils.ErrorResponse(c, 403, "权限不足", "需要会员权限")
			c.Abort()
			return
		}

		c.Next()
	}
}

// RequireCheckPermissionMiddleware 检查权限中间件
func RequireCheckPermissionMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 获取用户ID
		userID, exists := c.Get("user_id")
		if !exists {
			utils.Unauthorized(c, "请先登录")
			c.Abort()
			return
		}

		// 检查会员状态和剩余检查次数
		memberService := service.NewMemberService()
		isActive, err := memberService.CheckMemberStatus(userID.(uuid.UUID))
		if err != nil || !isActive {
			utils.ErrorResponse(c, 403, "权限不足", "需要会员权限")
			c.Abort()
			return
		}

		// 检查剩余检查次数
		remaining, err := memberService.GetMemberRemainingChecks(userID.(uuid.UUID))
		if err != nil {
			utils.ErrorResponse(c, 500, "服务器错误", "检查剩余次数失败")
			c.Abort()
			return
		}

		if remaining <= 0 {
			utils.ErrorResponse(c, 403, "检查次数已用完", "请升级会员或购买更多次数")
			c.Abort()
			return
		}

		c.Next()
	}
}

// ConditionalAuthMiddleware 条件认证中间件 - 根据系统设置决定是否需要认证
func ConditionalAuthMiddleware(config *config.Config, db *gorm.DB, serviceType ServiceType) gin.HandlerFunc {
	// 历史版本在免费配置下会注入 uuid.Nil/anonymous，导致未登录用户仍可上传或下载。
	// 现在统一收口：所有论文资源接口先登录，是否免费只交给 PaymentMiddleware 判断。
	_ = serviceType
	return AuthMiddleware(config, db)
}

// AdminMiddleware 管理员权限中间件（支持 admin/super_admin 及任意已分配后台菜单或权限的自定义角色）
func AdminMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 检查用户是否已认证
		rawUserID, exists := c.Get("user_id")
		if !exists {
			utils.Unauthorized(c, "请先登录")
			c.Abort()
			return
		}

		// 检查用户角色 - 允许获取自身菜单树
		if isAdminRBACSelfMenuPath(c.Request.URL.Path) {
			c.Next()
			return
		}

		role, exists := c.Get("role")
		roleStr, _ := role.(string)
		if exists && service.IsAdminRole(roleStr) {
			c.Next()
			return
		}

		if uid, ok := rawUserID.(uuid.UUID); ok && uid != uuid.Nil {
			if service.UserCanAccessAdmin(c.Request.Context(), database.DB, uid, roleStr) {
				c.Next()
				return
			}
		}

		utils.ErrorResponse(c, 403, "权限不足", "需要管理员权限")
		c.Abort()
	}
}

// AdminRBACMiddleware 管理端细粒度权限校验（super_admin 直通，其他 admin 按权限码匹配）
func AdminRBACMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		role, _ := c.Get("role")
		roleStr, _ := role.(string)
		if strings.EqualFold(strings.TrimSpace(roleStr), "super_admin") {
			c.Next()
			return
		}

		if isAdminRBACSelfMenuPath(c.Request.URL.Path) {
			c.Next()
			return
		}

		userIDValue, exists := c.Get("user_id")
		if !exists {
			utils.Unauthorized(c, "请先登录")
			c.Abort()
			return
		}

		userID, ok := userIDValue.(uuid.UUID)
		if !ok {
			utils.Unauthorized(c, "用户ID无效")
			c.Abort()
			return
		}

		rbacService, err := service.NewRBACService()
		if err != nil {
			utils.ErrorResponse(c, 500, "服务器错误", "权限服务初始化失败")
			c.Abort()
			return
		}

		resource := resolveAdminResource(c.Request.URL.Path)
		action := c.Request.Method
		allowed, err := rbacService.HasPermission(userID, resource, action)
		if err != nil {
			utils.ErrorResponse(c, 500, "服务器错误", "权限检查失败")
			c.Abort()
			return
		}
		if !allowed {
			c.JSON(http.StatusForbidden, gin.H{
				"code":     403,
				"msg":      "权限不足",
				"error":    "permission denied",
				"resource": resource,
				"action":   action,
			})
			c.Abort()
			return
		}

		c.Next()
	}
}
