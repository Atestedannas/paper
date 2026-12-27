package main

import (
	"context"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/handler"
	"github.com/paper-format-checker/backend/internal/logger"
	"github.com/paper-format-checker/backend/internal/middleware"
	"github.com/paper-format-checker/backend/internal/service"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	// Load configuration
	configPath := ".env"
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}
	// The visual client reads this value at call sites; keep the resolved
	// configuration (including the local default) visible to the whole process.
	_ = os.Setenv("PYTHON_SERVICE_URL", cfg.PythonServiceURL)
	log.Printf("[PYTHON_VISUAL] startup enabled=%t", service.PythonVisualServiceURL() != "")
	if err := logger.InitLogrusJSONFile(""); err != nil {
		log.Printf("Warning: logrus JSON file init failed: %v", err)
	}
	log.Printf("RBAC model: %s", cfg.RBAC.Model)

	// Initialize database.
	if err := database.InitDatabase(cfg); err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	// Fix foreign key constraint for orders table member_level_id field
	if err := database.ResetOrdersMemberLevel(); err != nil {
		log.Fatalf("Failed to reset member_level_id: %v", err)
	} else {
		log.Println("Successfully reset member_level_id constraint")
	}

	// Execute database migration and initialization (explicitly call at startup)
	if err := database.PerformMigration(); err != nil {
		log.Fatalf("Failed to perform database migration: %v", err)
	}
	if err := service.InitDefaultServices(); err != nil {
		log.Printf("WARNING: 初始化默认计费服务配置失败: %v", err)
	}

	casbinService := service.NewCasbinService()
	if err := casbinService.Init(); err != nil {
		log.Fatalf("Failed to initialize Casbin: %v", err)
	}

	// Create Gin router
	router := gin.Default()
	if err := router.SetTrustedProxies(nil); err != nil {
		log.Fatalf("Failed to disable forwarded-IP trust: %v", err)
	}

	// Configure CORS
	// 注意：AllowCredentials=true 时仅放行白名单来源（CORS_ALLOWED_ORIGINS / 前端及 OAuth 回调域名；非 release 模式允许 localhost/127.0.0.1）
	router.Use(cors.New(cors.Config{
		AllowOriginFunc:  buildAllowedOriginMatcher(cfg),
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
	}))

	// Add API rate limiting middleware
	router.Use(middleware.RateLimitMiddleware())

	// Initialize handlers
	authHandler := handler.NewAuthHandler(cfg, database.DB)
	memberHandler := handler.NewMemberHandler()
	orderHandler := handler.NewOrderHandler()
	paymentHandler := handler.NewPaymentHandler(cfg)
	paperHandler := handler.NewPaperHandler(cfg)
	contactHandler := handler.NewContactHandler()
	cmsHandler := handler.NewCmsHandler()
	adminHandler := handler.NewAdminHandler(cfg)
	adminSystemHandler := handler.NewAdminSystemHandler()
	universityHandler := handler.NewUniversityHandler()
	adminUniversityHandler := handler.NewAdminUniversityHandler()
	adminTemplateHandler := handler.NewAdminTemplateHandler()
	rbacHandler := handler.NewRBACHandler()
	configHandler := handler.NewConfigHandler()
	billingHandler := handler.NewBillingHandler()
	workflowSvc := service.NewPaperWorkflowService(database.DB)
	batchWorkflowSvc := service.NewBatchWorkflowService(database.DB, workflowSvc)
	paperWorkflowHandler := handler.NewPaperWorkflowHandler(workflowSvc)
	paperWorkflowHandler.SetPaymentConfig(cfg)
	batchWorkflowHandler := handler.NewBatchWorkflowHandler(batchWorkflowSvc)
	quotaHandler := handler.NewQuotaHandler(cfg)
	dataPermissionHandler := handler.NewDataPermissionHandler()
	permissionPackageHandler := handler.NewPermissionPackageHandler()

	// New handlers
	adminOrderHandler := handler.NewAdminOrderHandlerWithConfig(cfg)
	orderAppealHandler := handler.NewOrderAppealHandlerWithConfig(cfg)
	paperHistoryHandler := handler.NewPaperHistoryHandler()
	batchHandler := handler.NewBatchHandler()
	paymentCheckHandler := handler.NewPaymentCheckHandler()
	promoCodeHandler := handler.NewPromoCodeHandler()
	sandboxHandler := handler.NewSandboxHandler(cfg)

	// RBAC enhanced handlers
	menuHandler := handler.NewMenuHandler()
	casbinHandler := handler.NewCasbinHandler()

	// ACL handlers
	aclHandler := handler.NewACLHandler()

	// 静态文件仅白名单暴露公开图片与头像目录，学生原稿/修正稿/预览缓存/模板必须走鉴权业务接口
	// （在创建 apiV1 后通过 registerPublicUploadRoutes 统一注册）

	legacyParseUserLimiter := middleware.NewUserWindowRateLimiter(envIntOrDefault("LEGACY_PARSE_USER_HOURLY_LIMIT", 30), time.Hour)
	workflowRunUserLimiter := middleware.NewUserWindowRateLimiter(envIntOrDefault("WORKFLOW_RUN_USER_HOURLY_LIMIT", 30), time.Hour)

	// API routes - keep original route structure, add v1 version support
	api := router.Group("/api")
	{
		// Public routes (no authentication required)
		api.GET("/config/public/paper-check", configHandler.GetPaperCheckConfigPublic) // Publicly get paper format check config
		api.GET("/config/public/contact", configHandler.GetContactInfo)                // Publicly get contact info
		api.GET("/config/public/billing", billingHandler.GetServiceConfig)             // Publicly get billing config
		api.GET("/config/public/billing/check", billingHandler.CheckServicePricing)    // Publicly check service pricing

		// 支付异步通知（支付宝/微信回调不能走 JWT）与渠道状态
		api.POST("/payment/wechat/callback", paymentHandler.HandleWechatCallback)
		api.POST("/payment/alipay/callback", paymentHandler.HandleAlipayCallback)
		api.GET("/payment/channels", paymentHandler.GetEnabledChannels)

		api.PUT("/order/:id/status", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), orderHandler.UpdateOrderStatus)
		// Authentication routes
		auth := api.Group("/auth")
		{
			auth.POST("/register", middleware.RegisterRateLimitMiddleware(), authHandler.Register)
			auth.POST("/login", middleware.LoginRateLimitMiddleware(), authHandler.Login)
			auth.GET("/admin/captcha", middleware.LoginRateLimitMiddleware(), authHandler.GetAdminCaptcha)
			auth.POST("/admin/login", middleware.LoginRateLimitMiddleware(), authHandler.AdminLogin)
			auth.GET("/session-check", middleware.AuthMiddleware(cfg, database.DB), authHandler.SessionCheck)
			auth.POST("/refresh", authHandler.RefreshToken) // Add refresh token route
			auth.POST("/forgot-password", middleware.LoginRateLimitMiddleware(), authHandler.SendResetCode)
			auth.POST("/verify-reset-code", middleware.LoginRateLimitMiddleware(), authHandler.VerifyResetCode)
			auth.POST("/reset-password", middleware.LoginRateLimitMiddleware(), authHandler.ResetPasswordByCode)
			auth.POST("/logout", middleware.AuthMiddleware(cfg, database.DB), authHandler.Logout) // Add logout route
			auth.GET("/profile", middleware.AuthMiddleware(cfg, database.DB), authHandler.GetProfile)
			auth.PUT("/profile", middleware.AuthMiddleware(cfg, database.DB), authHandler.UpdateProfile)
			auth.PUT("/password", middleware.AuthMiddleware(cfg, database.DB), authHandler.ChangePassword)

			// Alipay login (GET for platform redirect, POST for API call)
			auth.GET("/wechat/login-url", authHandler.GetWechatAuthURL)
			auth.GET("/wechat/callback", authHandler.WechatAuthCallback)
			auth.POST("/wechat/callback", authHandler.WechatAuthCallback)
			auth.GET("/alipay/login-url", authHandler.GetAlipayAuthURL)
			auth.GET("/alipay/qr-session", authHandler.GetAlipayQRSession)
			auth.GET("/alipay/qr-session/status", authHandler.GetAlipayQRSessionStatus)
			auth.GET("/alipay/qr-session/:session_id", authHandler.GetAlipayQRSessionStatus)
			auth.GET("/alipay/qr-session/:session_id/status", authHandler.GetAlipayQRSessionStatus)
			auth.GET("/alipay/login", authHandler.RedirectAlipayLogin)
			auth.GET("/alipay/callback", authHandler.AlipayAuthCallback)
			auth.POST("/alipay/callback", authHandler.AlipayAuthCallback)
			auth.GET("/alipay/qr-callback", authHandler.AlipayAuthCallback)
			auth.POST("/alipay/qr-callback", authHandler.AlipayAuthCallback)

			// File download
			auth.GET("/papers/:id/file", middleware.AuthMiddleware(cfg, database.DB), middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetPaperFile)
			auth.GET("/papers/:id/corrected-file", middleware.AuthMiddleware(cfg, database.DB), middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetCorrectedPaperFile)

			// Payment check APIs
			auth.GET("/payment/check-paper", paymentCheckHandler.CheckPaperPaymentStatus)                                                  // Check paper service payment status
			auth.GET("/payment/check-service", middleware.AuthMiddleware(cfg, database.DB), paymentCheckHandler.CheckServicePaymentStatus) // Check general service payment status
			auth.GET("/payment/free-checks", middleware.AuthMiddleware(cfg, database.DB), paymentCheckHandler.GetUserFreeChecks)           // Get user remaining free check count

			// System config
			auth.GET("/config/system", middleware.AuthMiddleware(cfg, database.DB), configHandler.GetSystemConfig)          // Get system config
			auth.GET("/config/paper-check", middleware.AuthMiddleware(cfg, database.DB), configHandler.GetPaperCheckConfig) // Get paper format check config
		}

		// Member routes
		member := api.Group("/member", middleware.AuthMiddleware(cfg, database.DB))
		{
			member.GET("/levels", memberHandler.GetAllMemberLevels)
			member.GET("/levels/:id", memberHandler.GetMemberLevelByID)
			member.GET("/info", memberHandler.GetMemberInfo)
			member.GET("/status", memberHandler.CheckMemberStatus)
			member.GET("/remaining-checks", memberHandler.GetMemberRemainingChecks)

			// Admin routes
			admin := member.Group("/admin", middleware.AdminMiddleware())
			{
				admin.POST("/levels", memberHandler.CreateMemberLevel)
				admin.PUT("/levels/:id", memberHandler.UpdateMemberLevel)
			}
		}

		// Order routes
		order := api.Group("/order", middleware.AuthMiddleware(cfg, database.DB))
		{
			order.POST("", orderHandler.CreateOrder)
			order.GET("/appeals", orderAppealHandler.GetMyOrderAppeals)
			order.GET("/statistics", orderHandler.GetOrderStatistics)
			order.GET("/:id", orderHandler.GetOrderByID)
			order.GET("", orderHandler.GetOrdersByUserID)
			order.PUT("/:id/cancel", orderHandler.CancelOrder)
			order.POST("/:id/sync-payment", paymentHandler.SyncOrderPayment)
			order.POST("/:id/appeal", orderAppealHandler.CreateOrderAppeal)
		}

		// Payment routes
		payment := api.Group("/payment", middleware.AuthMiddleware(cfg, database.DB))
		{
			payment.POST("", paymentHandler.CreatePayment)
			payment.POST("/wechat", paymentHandler.GenerateWechatPayment)
			payment.POST("/alipay", paymentHandler.GenerateAlipayPayment)
			payment.GET("/:id", paymentHandler.GetPaymentByID)
		}

		// Sandbox test routes (admin only)
		sandbox := api.Group("/sandbox", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware())
		{
			sandbox.GET("/status", sandboxHandler.GetSandboxStatus)
			sandbox.GET("/config", sandboxHandler.GetSandboxConfig)
			sandbox.GET("/guide", sandboxHandler.GetSandboxTestGuide)
			sandbox.POST("/payment", sandboxHandler.CreateSandboxPayment)
			sandbox.POST("/query", sandboxHandler.QuerySandboxPayment)
			sandbox.POST("/simulate/wechat", sandboxHandler.SimulateWechatPayment)
			sandbox.POST("/simulate/alipay", sandboxHandler.SimulateAlipayPayment)
			sandbox.POST("/refund", sandboxHandler.CreateSandboxRefund)
		}

		// Paper routes
		paper := api.Group("/paper", middleware.AuthMiddleware(cfg, database.DB))
		{
			paper.POST("/parse-format-requirements", legacyParseUserLimiter.Limit(), paperHandler.ParseFormatRequirements)

			// Chongqing Institute of Technology format processing
			paper.POST("/cqcec-format", legacyParseUserLimiter.Limit(), paperHandler.HandleCQCECFormat)

			// Format standard related
			paper.GET("/standards", paperHandler.GetFormatStandards)

			// Upload and parse template file
			paper.POST("/upload-template", legacyParseUserLimiter.Limit(), paperHandler.UploadTemplate)

			// Paper upload and management
			// POST /upload → PaperHandler.UploadPaper：multipart 上传论文文件，付费门闸、校验、落库后异步格式检查/修正
			paper.POST("/upload", paperHandler.UploadPaper)

			paper.GET("", paperHandler.GetPapers)
			paper.GET("/:id", paperHandler.GetPaper)
			paper.DELETE("/:id", paperHandler.DeletePaper)

			// Format check and fix
			paper.POST("/:id/check-format", middleware.PaymentMiddleware(cfg, middleware.ServiceFormatCheck), paperHandler.CheckFormat)
			paper.GET("/:id/check-result", paperHandler.GetPaperCheckResults)
			paper.POST("/:id/apply-corrections", middleware.PaymentMiddleware(cfg, middleware.ServiceFormatFix), paperHandler.FixFormat)

			// Format comparison feature
			paper.GET("/:id/compare/:check_result_id", paperHandler.ComparePaperFormats)

			// Corrected file download
			paper.GET("/:id/corrected-file", middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetCorrectedPaperFile)
		}

		// Compatible with frontend plural form paper routes
		papers := api.Group("/papers", middleware.ConditionalAuthMiddleware(cfg, database.DB, middleware.ServiceFormatCheck))
		{
			papers.GET("", paperHandler.GetPapers)
			papers.GET("/:id", paperHandler.GetPaper)
			papers.DELETE("/:id", paperHandler.DeletePaper)
			papers.GET("/:id/check-result", paperHandler.GetPaperCheckResults)
			papers.GET("/:id/export-report", middleware.PaymentMiddleware(cfg, middleware.ServiceReportDownload), paperHandler.DownloadCheckReport)
			papers.GET("/:id/export-report-html", middleware.PaymentMiddleware(cfg, middleware.ServiceReportDownload), paperHandler.DownloadCheckReportHTML)
			papers.GET("/:id/corrected-file", middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetCorrectedPaperFile)
			papers.GET("/:id/review-diffs", paperHandler.ReviewDiffs)
			papers.POST("/:id/apply-diffs", paperHandler.ApplySelectedDiffs)
		}

		// Contact form routes
		contact := api.Group("/contact")
		{
			contact.POST("/messages", contactHandler.CreateContactMessage) // Create contact message (no authentication)
			// Add admin authentication middleware to following routes
			adminContact := contact.Group("", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
			{
				adminContact.GET("/messages", contactHandler.GetContactMessages)          // Get all contact messages
				adminContact.GET("/messages/:id", contactHandler.GetContactMessageByID)   // Get single contact message
				adminContact.PUT("/messages/:id", contactHandler.UpdateContactMessage)    // Update contact message
				adminContact.DELETE("/messages/:id", contactHandler.DeleteContactMessage) // Delete contact message
			}
		}

		// Admin routes
		admin := api.Group("/admin", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			// Dashboard
			admin.GET("/dashboard", adminHandler.GetDashboard) // Get admin dashboard data
			admin.GET("/stats", adminHandler.GetSystemStats)   // Get system statistics

			// User management
			admin.GET("/users", adminHandler.GetUsers)                                       // Get user list
			admin.POST("/users", adminHandler.CreateUser)                                    // Create user
			admin.PUT("/users/:id", adminHandler.UpdateUser)                                 // Update user
			admin.GET("/users/:id/roles", rbacHandler.GetUserRolesByID)                      // Get user role list
			admin.GET("/users/:id/permissions", rbacHandler.GetUserPermissionsByID)          // Get user permission list (all)
			admin.GET("/users/:id/direct-permissions", rbacHandler.GetUserDirectPermissions) // Get user direct permissions only
			admin.PUT("/users/:id/role", adminHandler.UpdateUserRole)                        // Update user role
			admin.PUT("/users/:id/status", adminHandler.UpdateUserStatus)                    // Update user status
			admin.DELETE("/users/:id", adminHandler.DeleteUser)                              // Delete user
			admin.POST("/users/set-super-admin", adminHandler.SetUserAsSuperAdmin)           // Set user as super admin

			// Paper management
			admin.GET("/users/:id/data-scope", dataPermissionHandler.GetUserDataScope)
			admin.PUT("/users/:id/data-scope", dataPermissionHandler.SetUserDataScope)
			admin.GET("/users/:id/data-filter", dataPermissionHandler.GetUserDataFilter)
			admin.GET("/users/:id/field-permissions", dataPermissionHandler.GetUserFieldPermissions)
			admin.GET("/data-rules", dataPermissionHandler.GetDataRules)
			admin.POST("/data-rules", dataPermissionHandler.CreateDataRule)
			admin.GET("/data-rules/check-access", dataPermissionHandler.CheckDataAccess)
			admin.GET("/data-rules/:id", dataPermissionHandler.GetDataRuleByID)
			admin.PUT("/data-rules/:id", dataPermissionHandler.UpdateDataRule)
			admin.DELETE("/data-rules/:id", dataPermissionHandler.DeleteDataRule)
			admin.GET("/permission-packages", permissionPackageHandler.GetPackages)
			admin.POST("/permission-packages", permissionPackageHandler.CreatePackage)
			admin.GET("/permission-packages/roles/:role_id/packages", permissionPackageHandler.GetRolePackages)
			admin.GET("/permission-packages/:id", permissionPackageHandler.GetPackageByID)
			admin.PUT("/permission-packages/:id", permissionPackageHandler.UpdatePackage)
			admin.DELETE("/permission-packages/:id", permissionPackageHandler.DeletePackage)
			admin.GET("/permission-packages/:id/permissions", permissionPackageHandler.GetPackagePermissions)
			admin.POST("/permission-packages/:id/permissions", permissionPackageHandler.AddPackagePermissions)
			admin.DELETE("/permission-packages/:id/permissions", permissionPackageHandler.RemovePackagePermissions)
			admin.POST("/permission-packages/:id/assign/:role_id", permissionPackageHandler.AssignPackageToRole)
			admin.POST("/permission-packages/:id/clone", permissionPackageHandler.ClonePackage)
			admin.GET("/papers", adminHandler.GetPapers)
			admin.DELETE("/papers/:id", adminHandler.DeletePaper)
			admin.POST("/papers/batch-delete", adminHandler.BatchDeletePapers)
			admin.POST("/papers/batch-force-delete", adminHandler.BatchForceDeletePapers)
			admin.POST("/papers/batch-check", adminHandler.BatchCheckPapers)
			admin.POST("/papers/:id/check-format", adminHandler.CheckPaperFormat)
			admin.GET("/papers/:id/file", adminHandler.DownloadPaperFile)

			// Paper restore endpoints (soft delete recovery)
			admin.POST("/papers/:id/restore", adminHandler.RestorePaper)
			admin.POST("/papers/batch-restore", adminHandler.BatchRestorePapers)

			// RBAC permission management
			admin.GET("/roles", rbacHandler.GetRoles)    // Get role list
			admin.POST("/roles", rbacHandler.CreateRole) // Create role

			// Enhanced RBAC routes - Menu management (must be before /roles/:id to avoid conflict)
			admin.GET("/roles/:id/menus", menuHandler.GetRoleMenus)
			admin.POST("/roles/:id/menus", menuHandler.AssignMenusToRole)
			admin.GET("/roles/:id/users", rbacHandler.GetUsersByRole)

			admin.GET("/roles/:id", rbacHandler.GetRoleByID)                                                      // Get role details
			admin.PUT("/roles/:id", rbacHandler.UpdateRole)                                                       // Update role
			admin.DELETE("/roles/:id", rbacHandler.DeleteRole)                                                    // Delete role
			admin.GET("/roles/:id/permissions", rbacHandler.GetRolePermissions)                                   // Get role permissions
			admin.GET("/permissions", rbacHandler.GetPermissions)                                                 // Get permission list
			admin.POST("/permissions", rbacHandler.CreatePermission)                                              // Create permission
			admin.GET("/permissions/:id", rbacHandler.GetPermissionByID)                                          // Get permission details
			admin.PUT("/permissions/:id", rbacHandler.UpdatePermission)                                           // Update permission
			admin.DELETE("/permissions/:id", rbacHandler.DeletePermission)                                        // Delete permission
			admin.PUT("/user-role-assign/:user_id/:role_id", rbacHandler.AssignRoleToUser)                        // Assign role to user
			admin.DELETE("/user-role-assign/:user_id/:role_id", rbacHandler.RemoveRoleFromUser)                   // Remove role from user
			admin.PUT("/role-permission-assign/:role_id/:permission_id", rbacHandler.AssignPermissionToRole)      // Assign permission to role
			admin.DELETE("/role-permission-assign/:role_id/:permission_id", rbacHandler.RemovePermissionFromRole) // Remove permission from role
			admin.PUT("/user-permission-assign/:user_id/:permission_id", rbacHandler.AssignPermissionToUser)      // Assign permission to user
			admin.DELETE("/user-permission-assign/:user_id/:permission_id", rbacHandler.RemovePermissionFromUser) // Remove permission from user

			// Enhanced RBAC routes - Menu management
			admin.GET("/menus/tree", menuHandler.GetMenuTree)
			admin.GET("/menus/user-tree", menuHandler.GetUserMenus) // 获取当前登录用户的菜单树
			admin.GET("/menus", menuHandler.GetAllMenus)
			admin.GET("/menus/user", menuHandler.GetUserMenus)
			admin.POST("/menus", menuHandler.CreateMenu)
			admin.PUT("/menus/:id", menuHandler.UpdateMenu)
			admin.DELETE("/menus/:id", menuHandler.DeleteMenu)
			admin.GET("/menus/:id", menuHandler.GetMenuByID)

			// Casbin strategy management
			admin.POST("/casbin/enforce", casbinHandler.Enforce)
			admin.POST("/casbin/policy", casbinHandler.AddPolicy)
			admin.DELETE("/casbin/policy", casbinHandler.RemovePolicy)
			admin.POST("/casbin/grouping-policy", casbinHandler.AddGroupingPolicy)
			admin.DELETE("/casbin/grouping-policy", casbinHandler.RemoveGroupingPolicy)
			admin.GET("/casbin/policy/all", casbinHandler.GetPolicy)
			admin.POST("/casbin/policy/load", casbinHandler.LoadPolicy)
			admin.POST("/casbin/policy/save", casbinHandler.SavePolicy)
			admin.GET("/casbin/user/permissions", casbinHandler.GetPermissionsForUser)
			admin.GET("/casbin/user/roles", casbinHandler.GetRolesForUser)

			// ACL 行级权限管理
			admin.POST("/acl/grant", aclHandler.GrantAccess)
			admin.POST("/acl/revoke", aclHandler.RevokeAccess)
			admin.GET("/acl/can-access/:user_id", aclHandler.CanAccess)
			admin.GET("/acl/accessible/:user_id", aclHandler.GetAccessibleResources)
			admin.GET("/acl/resource", aclHandler.GetResourceACL)
			admin.GET("/acl/user/:user_id", aclHandler.GetUserACLs)
			admin.DELETE("/acl/resource", aclHandler.DeleteResourceACL)

			// 订单申诉管理
			admin.GET("/order-appeals", orderAppealHandler.GetAdminOrderAppeals)
			admin.PUT("/order-appeals/:id", orderAppealHandler.HandleAdminOrderAppeal)
		}
	}

	// Add v1 version API routes - same as original routes, for future extension
	apiV1 := router.Group("/api/v1")
	{
		// Public routes (no authentication)
		registerPublicUploadRoutes(router, apiV1, "./uploads")
		apiV1.GET("/config/public/paper-check", configHandler.GetPaperCheckConfigPublic) // Publicly get paper format check config
		apiV1.GET("/config/public/contact", configHandler.GetContactInfo)                // Publicly get contact info
		apiV1.GET("/config/public/billing", billingHandler.GetServiceConfig)
		apiV1.GET("/config/public/billing/check", billingHandler.CheckServicePricing)

		apiV1.POST("/payment/wechat/callback", paymentHandler.HandleWechatCallback)
		apiV1.POST("/payment/alipay/callback", paymentHandler.HandleAlipayCallback)
		apiV1.GET("/payment/channels", paymentHandler.GetEnabledChannels)
		apiV1.POST("/promo-codes/redeem", middleware.AuthMiddleware(cfg, database.DB), middleware.RedeemRateLimitMiddleware(), promoCodeHandler.Redeem)

		// 账户次数余额、次卡包购买与充值卡密兑换（登录态）
		quota := apiV1.Group("/quota", middleware.AuthMiddleware(cfg, database.DB))
		{
			quota.GET("/overview", quotaHandler.GetOverview)
			quota.POST("/orders", quotaHandler.CreatePackageOrder)
			quota.POST("/redeem", middleware.RedeemRateLimitMiddleware(), quotaHandler.RedeemQuotaCode)
		}

		// Authentication routes
		auth := apiV1.Group("/auth")
		{
			auth.POST("/register", middleware.RegisterRateLimitMiddleware(), authHandler.Register)
			auth.POST("/login", middleware.LoginRateLimitMiddleware(), authHandler.Login)
			auth.GET("/admin/captcha", middleware.LoginRateLimitMiddleware(), authHandler.GetAdminCaptcha)
			auth.POST("/admin/login", middleware.LoginRateLimitMiddleware(), authHandler.AdminLogin)
			auth.GET("/session-check", middleware.AuthMiddleware(cfg, database.DB), authHandler.SessionCheck)
			auth.POST("/refresh", authHandler.RefreshToken)
			auth.POST("/forgot-password", middleware.LoginRateLimitMiddleware(), authHandler.SendResetCode)
			auth.POST("/verify-reset-code", middleware.LoginRateLimitMiddleware(), authHandler.VerifyResetCode)
			auth.POST("/reset-password", middleware.LoginRateLimitMiddleware(), authHandler.ResetPasswordByCode)
			auth.POST("/logout", middleware.AuthMiddleware(cfg, database.DB), authHandler.Logout)
			auth.GET("/profile", middleware.AuthMiddleware(cfg, database.DB), authHandler.GetProfile)
			auth.PUT("/profile", middleware.AuthMiddleware(cfg, database.DB), authHandler.UpdateProfile)
			auth.PUT("/password", middleware.AuthMiddleware(cfg, database.DB), authHandler.ChangePassword)

			// OAuth login (GET for platform redirect, POST for API call)
			auth.GET("/wechat/login-url", authHandler.GetWechatAuthURL)
			auth.GET("/wechat/callback", authHandler.WechatAuthCallback)
			auth.POST("/wechat/callback", authHandler.WechatAuthCallback)
			auth.GET("/alipay/login-url", authHandler.GetAlipayAuthURL)
			auth.GET("/alipay/qr-session", authHandler.GetAlipayQRSession)
			auth.GET("/alipay/qr-session/status", authHandler.GetAlipayQRSessionStatus)
			auth.GET("/alipay/qr-session/:session_id", authHandler.GetAlipayQRSessionStatus)
			auth.GET("/alipay/qr-session/:session_id/status", authHandler.GetAlipayQRSessionStatus)
			auth.GET("/alipay/login", authHandler.RedirectAlipayLogin)
			auth.GET("/alipay/callback", authHandler.AlipayAuthCallback)
			auth.POST("/alipay/callback", authHandler.AlipayAuthCallback)
			auth.GET("/alipay/qr-callback", authHandler.AlipayAuthCallback)
			auth.POST("/alipay/qr-callback", authHandler.AlipayAuthCallback)

			// File download
			auth.GET("/papers/:id/file", middleware.AuthMiddleware(cfg, database.DB), middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetPaperFile)
			auth.GET("/papers/:id/corrected-file", middleware.AuthMiddleware(cfg, database.DB), middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetCorrectedPaperFile)

			auth.GET("/payment/check-paper", paymentCheckHandler.CheckPaperPaymentStatus)
			auth.GET("/payment/check-service", middleware.AuthMiddleware(cfg, database.DB), paymentCheckHandler.CheckServicePaymentStatus)
			auth.GET("/payment/free-checks", middleware.AuthMiddleware(cfg, database.DB), paymentCheckHandler.GetUserFreeChecks)

			// System config
			auth.GET("/config/system", middleware.AuthMiddleware(cfg, database.DB), configHandler.GetSystemConfig)          // Get system config
			auth.GET("/config/paper-check", middleware.AuthMiddleware(cfg, database.DB), configHandler.GetPaperCheckConfig) // Get paper format check config
		}

		// Member routes
		member := apiV1.Group("/member", middleware.AuthMiddleware(cfg, database.DB))
		{
			member.GET("/levels", memberHandler.GetAllMemberLevels)
			member.GET("/levels/:id", memberHandler.GetMemberLevelByID)
			member.GET("/info", memberHandler.GetMemberInfo)
			member.GET("/status", memberHandler.CheckMemberStatus)
			member.GET("/remaining-checks", memberHandler.GetMemberRemainingChecks)

			// Admin routes
			admin := member.Group("/admin", middleware.AdminMiddleware())
			{
				admin.POST("/levels", memberHandler.CreateMemberLevel)
				admin.PUT("/levels/:id", memberHandler.UpdateMemberLevel)
			}
		}

		// Order routes
		order := apiV1.Group("/order", middleware.AuthMiddleware(cfg, database.DB))
		{
			order.POST("", orderHandler.CreateOrder)
			order.GET("/appeals", orderAppealHandler.GetMyOrderAppeals)
			order.GET("/statistics", orderHandler.GetOrderStatistics)
			order.GET("/:id", orderHandler.GetOrderByID)
			order.GET("", orderHandler.GetOrdersByUserID)
			order.PUT("/:id/cancel", orderHandler.CancelOrder)
			order.POST("/:id/sync-payment", paymentHandler.SyncOrderPayment)
			order.POST("/:id/appeal", orderAppealHandler.CreateOrderAppeal)
		}

		// Admin order routes
		adminOrder := apiV1.Group("/admin/orders", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			adminOrder.GET("", adminOrderHandler.GetOrders)
			adminOrder.GET("/statistics", adminOrderHandler.GetOrderStatisticsForAdmin)
			adminOrder.GET("/:id", adminOrderHandler.GetOrderByID)
			adminOrder.PUT("/:id", adminOrderHandler.UpdateOrderStatus)
			adminOrder.PUT("/:id/status", adminOrderHandler.UpdateOrderStatus)
			adminOrder.POST("/:id/refund", adminOrderHandler.RefundOrder)
			adminOrder.DELETE("/:id", adminOrderHandler.DeleteOrder)
			adminOrder.PUT("/batch-update-status", adminOrderHandler.BatchUpdateOrderStatus)
		}

		// Admin order appeals routes (RBAC)
		adminAppeals := apiV1.Group("/admin/order-appeals", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			adminAppeals.GET("", orderAppealHandler.GetAdminOrderAppeals)
			adminAppeals.PUT("/:id", orderAppealHandler.HandleAdminOrderAppeal)
		}

		// Payment routes
		payment := apiV1.Group("/payment", middleware.AuthMiddleware(cfg, database.DB))
		{
			payment.POST("", paymentHandler.CreatePayment)
			payment.POST("/wechat", paymentHandler.GenerateWechatPayment)
			payment.POST("/alipay", paymentHandler.GenerateAlipayPayment)
			payment.GET("/:id", paymentHandler.GetPaymentByID)
		}
		// Sandbox test routes (admin only)
		sandboxV1 := apiV1.Group("/sandbox", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware())
		{
			sandboxV1.GET("/status", sandboxHandler.GetSandboxStatus)
			sandboxV1.GET("/config", sandboxHandler.GetSandboxConfig)
			sandboxV1.GET("/guide", sandboxHandler.GetSandboxTestGuide)
			sandboxV1.POST("/payment", sandboxHandler.CreateSandboxPayment)
			sandboxV1.POST("/query", sandboxHandler.QuerySandboxPayment)
			sandboxV1.POST("/simulate/wechat", sandboxHandler.SimulateWechatPayment)
			sandboxV1.POST("/simulate/alipay", sandboxHandler.SimulateAlipayPayment)
			sandboxV1.POST("/refund", sandboxHandler.CreateSandboxRefund)
		}

		// Paper routes
		paper := apiV1.Group("/paper", middleware.AuthMiddleware(cfg, database.DB))
		{
			paper.POST("/parse-format-requirements", legacyParseUserLimiter.Limit(), paperHandler.ParseFormatRequirements)
			paper.POST("/cqcec-format", legacyParseUserLimiter.Limit(), paperHandler.HandleCQCECFormat)
			paper.GET("/standards", paperHandler.GetFormatStandards)

			// Upload and parse template file
			paper.POST("/upload-template", legacyParseUserLimiter.Limit(), paperHandler.UploadTemplate)

			// Paper upload and management
			// POST /upload → PaperHandler.UploadPaper：multipart 上传论文文件，付费门闸、校验、落库后异步格式检查/修正
			paper.POST("/upload", paperHandler.UploadPaper)
			paper.GET("", paperHandler.GetPapers)
			paper.GET("/:id", paperHandler.GetPaper)
			paper.DELETE("/:id", paperHandler.DeletePaper)
			paper.POST("/:id/check-format", middleware.PaymentMiddleware(cfg, middleware.ServiceFormatCheck), paperHandler.CheckFormat)
			paper.GET("/:id/check-result", paperHandler.GetPaperCheckResults)
			paper.POST("/:id/apply-corrections", middleware.PaymentMiddleware(cfg, middleware.ServiceFormatFix), paperHandler.FixFormat)
			paper.GET("/:id/compare/:check_result_id", paperHandler.ComparePaperFormats)
			paper.GET("/:id/corrected-file", middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetCorrectedPaperFile)
		}

		// Paper history record routes
		paperHistory := apiV1.Group("/paper-history", middleware.AuthMiddleware(cfg, database.DB))
		{
			paperHistory.GET("", paperHistoryHandler.GetPaperCheckRecords)
			paperHistory.GET("/:id", paperHistoryHandler.GetPaperCheckRecordByID)
		}

		// Admin paper history record routes
		adminPaperHistory := apiV1.Group("/admin/paper-history", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			adminPaperHistory.GET("", paperHistoryHandler.GetPaperCheckRecordsForAdmin)
			adminPaperHistory.GET("/:id", paperHistoryHandler.GetPaperCheckRecordByIDForAdmin)
			adminPaperHistory.DELETE("/:id", paperHistoryHandler.DeletePaperCheckRecord)
		}

		// Compatible with frontend plural form paper routes
		papers := apiV1.Group("/papers", middleware.AuthMiddleware(cfg, database.DB))
		{
			// POST /papers/upload → 与 /paper/upload 相同处理函数 UploadPaper
			papers.POST("/upload", paperHandler.UploadPaper)
			papers.GET("", paperHandler.GetPapers)
			papers.GET("/:id", paperHandler.GetPaper)
			papers.DELETE("/:id", paperHandler.DeletePaper)
			papers.GET("/:id/check-result", paperHandler.GetPaperCheckResults)
			papers.GET("/:id/compare/:check_result_id", paperHandler.ComparePaperFormats)
			papers.GET("/:id/export-report", middleware.PaymentMiddleware(cfg, middleware.ServiceReportDownload), paperHandler.DownloadCheckReport)
			papers.GET("/:id/export-report-html", middleware.PaymentMiddleware(cfg, middleware.ServiceReportDownload), paperHandler.DownloadCheckReportHTML)
			papers.GET("/:id/file", middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetPaperFile)
			papers.GET("/:id/corrected-file", middleware.PaymentMiddleware(cfg, middleware.ServicePaperDownload), paperHandler.GetCorrectedPaperFile)
			papers.POST("/:id/fix/by-template", paperHandler.FixByTemplate)
			papers.GET("/:id/review-diffs", paperHandler.ReviewDiffs)
			papers.POST("/:id/apply-diffs", paperHandler.ApplySelectedDiffs)
		}

		// Template import route (for admin template library)
		templates := apiV1.Group("/templates", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware())
		{
			templates.POST("/import", paperHandler.ImportTemplate)
		}

		// Contact form routes
		contact := apiV1.Group("/contact")
		{
			contact.POST("/messages", contactHandler.CreateContactMessage) // Create contact message (no authentication)
			// Add admin authentication middleware to following routes
			adminContact := contact.Group("", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
			{
				adminContact.GET("/messages", contactHandler.GetContactMessages)
				adminContact.GET("/messages/:id", contactHandler.GetContactMessageByID)
				adminContact.PUT("/messages/:id", contactHandler.UpdateContactMessage)
				adminContact.DELETE("/messages/:id", contactHandler.DeleteContactMessage)
			}
		}

		// CMS 帖子路由
		cmsPublic := apiV1.Group("/cms")
		{
			cmsPublic.GET("/posts", cmsHandler.ListPosts)
			cmsPublic.GET("/posts/:id", cmsHandler.GetPost)
		}
		cmsAuth := apiV1.Group("/cms", middleware.AuthMiddleware(cfg, database.DB))
		{
			cmsAuth.POST("/posts", cmsHandler.CreatePost)
			cmsAuth.POST("/posts/:id/replies", cmsHandler.CreateReply)
			cmsAuth.DELETE("/posts/:id", cmsHandler.DeletePost)
			cmsAuth.DELETE("/posts/:id/replies/:replyId", cmsHandler.DeleteReply)
		}

		// General upload routes (auth required, no admin needed)
		upload := apiV1.Group("/upload", middleware.AuthMiddleware(cfg, database.DB))
		{
			upload.POST("/image", adminSystemHandler.UploadImage)
		}

		// Batch operation routes
		batch := apiV1.Group("/batch", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			batch.PUT("/update-status", batchHandler.BatchUpdateStatus)
			batch.DELETE("/delete", batchHandler.BatchDelete)
			batch.POST("/quick-action", batchHandler.QuickAction)
		}

		adminCompat := apiV1.Group("/admin", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			adminCompat.GET("/users/:id/data-scope", dataPermissionHandler.GetUserDataScope)
			adminCompat.PUT("/users/:id/data-scope", dataPermissionHandler.SetUserDataScope)
			adminCompat.GET("/users/:id/data-filter", dataPermissionHandler.GetUserDataFilter)
			adminCompat.GET("/users/:id/field-permissions", dataPermissionHandler.GetUserFieldPermissions)
			adminCompat.GET("/data-rules", dataPermissionHandler.GetDataRules)
			adminCompat.POST("/data-rules", dataPermissionHandler.CreateDataRule)
			adminCompat.GET("/data-rules/check-access", dataPermissionHandler.CheckDataAccess)
			adminCompat.GET("/data-rules/:id", dataPermissionHandler.GetDataRuleByID)
			adminCompat.PUT("/data-rules/:id", dataPermissionHandler.UpdateDataRule)
			adminCompat.DELETE("/data-rules/:id", dataPermissionHandler.DeleteDataRule)
			adminCompat.GET("/permission-packages", permissionPackageHandler.GetPackages)
			adminCompat.POST("/permission-packages", permissionPackageHandler.CreatePackage)
			adminCompat.GET("/permission-packages/roles/:role_id/packages", permissionPackageHandler.GetRolePackages)
			adminCompat.GET("/permission-packages/:id", permissionPackageHandler.GetPackageByID)
			adminCompat.PUT("/permission-packages/:id", permissionPackageHandler.UpdatePackage)
			adminCompat.DELETE("/permission-packages/:id", permissionPackageHandler.DeletePackage)
			adminCompat.GET("/permission-packages/:id/permissions", permissionPackageHandler.GetPackagePermissions)
			adminCompat.POST("/permission-packages/:id/permissions", permissionPackageHandler.AddPackagePermissions)
			adminCompat.DELETE("/permission-packages/:id/permissions", permissionPackageHandler.RemovePackagePermissions)
			adminCompat.POST("/permission-packages/:id/assign/:role_id", permissionPackageHandler.AssignPackageToRole)
			adminCompat.POST("/permission-packages/:id/clone", permissionPackageHandler.ClonePackage)
		}

		// Admin routes
		admin := apiV1.Group("/admin", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			admin.GET("/dashboard", adminHandler.GetDashboard)
			admin.POST("/promo-codes", promoCodeHandler.Generate)
			admin.GET("/promo-codes", promoCodeHandler.List)
			admin.PATCH("/promo-codes/:id/status", promoCodeHandler.SetActive)
			admin.GET("/promo-codes/:id/grants", promoCodeHandler.ListGrants)
			admin.GET("/billing/quota-packages", quotaHandler.AdminListPackages)
			admin.POST("/billing/quota-packages", quotaHandler.AdminCreatePackage)
			admin.PUT("/billing/quota-packages/:id", quotaHandler.AdminUpdatePackage)
			admin.DELETE("/billing/quota-packages/:id", quotaHandler.AdminDeletePackage)
			admin.PUT("/billing/batch-config", quotaHandler.AdminUpdateBatchConfig)
			admin.GET("/stats", adminHandler.GetSystemStats)

			admin.GET("/users", adminHandler.GetUsers)
			admin.POST("/users/:id/quota-adjust", quotaHandler.AdminAdjustUserQuota)
			admin.GET("/users/:id/quota-ledger", quotaHandler.AdminGetUserQuotaLedger)
			admin.POST("/users", adminHandler.CreateUser)                                    // Create user
			admin.PUT("/users/:id", adminHandler.UpdateUser)                                 // Update user
			admin.GET("/users/:id/roles", rbacHandler.GetUserRolesByID)                      // 获取用户角色列表
			admin.GET("/users/:id/permissions", rbacHandler.GetUserPermissionsByID)          // 获取用户权限列表
			admin.GET("/users/:id/direct-permissions", rbacHandler.GetUserDirectPermissions) // 获取用户直接分配的权限
			admin.PUT("/users/:id/role", adminHandler.UpdateUserRole)                        // 更新用户角色
			admin.PUT("/users/:id/status", adminHandler.UpdateUserStatus)
			admin.DELETE("/users/:id", adminHandler.DeleteUser)
			admin.POST("/users/set-super-admin", adminHandler.SetUserAsSuperAdmin) // 设置用户为超级管理员
			admin.GET("/papers", adminHandler.GetPapers)
			admin.DELETE("/papers/:id", adminHandler.DeletePaper)
			admin.POST("/papers/batch-delete", adminHandler.BatchDeletePapers)
			admin.POST("/papers/batch-force-delete", adminHandler.BatchForceDeletePapers)
			admin.POST("/papers/batch-check", adminHandler.BatchCheckPapers)
			admin.POST("/papers/:id/check-format", adminHandler.CheckPaperFormat)

			admin.GET("/papers/:id/file", adminHandler.DownloadPaperFile)

			// Paper restore endpoints (soft delete recovery)
			admin.POST("/papers/:id/restore", adminHandler.RestorePaper)
			admin.POST("/papers/batch-restore", adminHandler.BatchRestorePapers)

			// Contact method management
			admin.GET("/support/contact", configHandler.GetContactInfo)    // Get contact info
			admin.PUT("/support/contact", configHandler.UpdateContactInfo) // Update contact info

			// Contact messages management (admin RBAC)
			admin.GET("/contact/messages", contactHandler.GetContactMessages)
			admin.GET("/contact/messages/:id", contactHandler.GetContactMessageByID)
			admin.PUT("/contact/messages/:id", contactHandler.UpdateContactMessage)
			admin.DELETE("/contact/messages/:id", contactHandler.DeleteContactMessage)

			// Payment strategy configuration
			admin.GET("/settings/payment-config", adminSystemHandler.GetPaymentConfig)
			admin.PUT("/settings/payment-config", adminSystemHandler.UpdatePaymentConfig)
			// Payment channel parameter configuration
			admin.GET("/settings/payment/:provider", adminSystemHandler.GetPaymentProviderSettings)
			admin.PUT("/settings/payment/:provider", adminSystemHandler.UpdatePaymentProviderSettings)
			admin.POST("/settings/payment/:provider/test", adminSystemHandler.TestPaymentProviderSettings)
			// QQ email SMTP delivery configuration
			admin.GET("/settings/email", adminSystemHandler.GetEmailSettings)
			admin.PUT("/settings/email", adminSystemHandler.UpdateEmailSettings)
			admin.POST("/settings/email/test", adminSystemHandler.TestEmailSettings)

			// Image upload (admin)
			admin.POST("/upload/image", adminSystemHandler.UploadImage)

			// Billing configuration management
			billing := admin.Group("/billing")
			{
				// Service pricing management
				billing.GET("/services", billingHandler.GetServicePricings)
				billing.GET("/services/:type", billingHandler.GetServicePricing)
				billing.POST("/services", billingHandler.CreateServicePricing)
				billing.PUT("/services/:id", billingHandler.UpdateServicePricing)
				billing.DELETE("/services/:id", billingHandler.DeleteServicePricing)
				billing.PUT("/services/:id/toggle", billingHandler.ToggleServicePricing)
				billing.PUT("/services/:id/free", billingHandler.SetServiceFree)

				// Package management
				billing.GET("/plans", billingHandler.GetPlans)
				billing.POST("/plans", billingHandler.CreatePlan)
				billing.PUT("/plans/:id", billingHandler.UpdatePlan)
				billing.DELETE("/plans/:id", billingHandler.DeletePlan)
			}

			// System security settings
			security := admin.Group("/settings/security")
			{
				security.GET("", adminSystemHandler.GetSecuritySettings)
				security.PUT("", adminSystemHandler.UpdateSecuritySettings)
			}

			// Template library management (as alias for standards)
			templates := admin.Group("/templates")
			{
				templates.GET("", adminTemplateHandler.GetTemplates)
				templates.POST("", adminTemplateHandler.CreateTemplate)
				templates.GET("/:id", adminTemplateHandler.GetTemplate)
				templates.PUT("/:id", adminTemplateHandler.UpdateTemplate)
				templates.DELETE("/:id", adminTemplateHandler.DeleteTemplate)
				templates.PUT("/:id/toggle", adminTemplateHandler.ToggleTemplate)
				templates.GET("/:id/versions", adminTemplateHandler.GetTemplateVersions)
				templates.POST("/:id/versions/:versionId/promote", adminTemplateHandler.PromoteTemplateVersion)
				templates.POST("/parse-paper", adminTemplateHandler.ParsePaperToTemplate)
				templates.GET("/:id/usage-stats", adminTemplateHandler.GetTemplateUsageStats)
				templates.POST("/upload-docx", adminTemplateHandler.UploadTemplateDOCX)

				// legacy aliases
				templates.GET("/:id/display", paperHandler.GetFormatStandardForDisplay)
			}

			// Format standard management
			standards := admin.Group("/standards")
			{
				standards.POST("", paperHandler.CreateFormatStandard)
				standards.PUT("/:id", paperHandler.UpdateFormatStandard)
				standards.DELETE("/:id", paperHandler.DeleteFormatStandard)
				standards.GET("/:id", paperHandler.GetFormatStandardByID)
				standards.GET("", paperHandler.GetFormatStandards)
			}

			// RBAC permission management
			admin.GET("/roles", rbacHandler.GetRoles)    // Get role list
			admin.POST("/roles", rbacHandler.CreateRole) // Create role

			// Enhanced RBAC routes - Menu management (must be before /roles/:id to avoid conflict)
			admin.GET("/roles/:id/menus", menuHandler.GetRoleMenus)
			admin.POST("/roles/:id/menus", menuHandler.AssignMenusToRole)
			admin.GET("/roles/:id/users", rbacHandler.GetUsersByRole)

			admin.GET("/roles/:id", rbacHandler.GetRoleByID)                                                      // Get role details
			admin.PUT("/roles/:id", rbacHandler.UpdateRole)                                                       // Update role
			admin.DELETE("/roles/:id", rbacHandler.DeleteRole)                                                    // Delete role
			admin.GET("/roles/:id/permissions", rbacHandler.GetRolePermissions)                                   // Get role permissions
			admin.GET("/permissions", rbacHandler.GetPermissions)                                                 // Get permission list
			admin.POST("/permissions", rbacHandler.CreatePermission)                                              // Create permission
			admin.GET("/permissions/:id", rbacHandler.GetPermissionByID)                                          // Get permission details
			admin.PUT("/permissions/:id", rbacHandler.UpdatePermission)                                           // Update permission
			admin.DELETE("/permissions/:id", rbacHandler.DeletePermission)                                        // Delete permission
			admin.PUT("/user-role-assign/:user_id/:role_id", rbacHandler.AssignRoleToUser)                        // Assign role to user
			admin.DELETE("/user-role-assign/:user_id/:role_id", rbacHandler.RemoveRoleFromUser)                   // Remove role from user
			admin.PUT("/role-permission-assign/:role_id/:permission_id", rbacHandler.AssignPermissionToRole)      // Assign permission to role
			admin.DELETE("/role-permission-assign/:role_id/:permission_id", rbacHandler.RemovePermissionFromRole) // Remove permission from role
			admin.PUT("/user-permission-assign/:user_id/:permission_id", rbacHandler.AssignPermissionToUser)      // Assign permission to user
			admin.DELETE("/user-permission-assign/:user_id/:permission_id", rbacHandler.RemovePermissionFromUser) // Remove permission from user

			// Enhanced RBAC routes - Menu management
			admin.GET("/menus", menuHandler.GetAllMenus)
			admin.GET("/menus/tree", menuHandler.GetMenuTree)
			admin.GET("/menus/user-tree", menuHandler.GetUserMenus)
			admin.GET("/menus/user", menuHandler.GetUserMenus)
			admin.POST("/menus", menuHandler.CreateMenu)
			admin.PUT("/menus/:id", menuHandler.UpdateMenu)
			admin.DELETE("/menus/:id", menuHandler.DeleteMenu)
			admin.GET("/menus/:id", menuHandler.GetMenuByID)

			// Casbin strategy management
			admin.POST("/casbin/enforce", casbinHandler.Enforce)
			admin.POST("/casbin/policy", casbinHandler.AddPolicy)
			admin.DELETE("/casbin/policy", casbinHandler.RemovePolicy)
			admin.POST("/casbin/grouping-policy", casbinHandler.AddGroupingPolicy)
			admin.DELETE("/casbin/grouping-policy", casbinHandler.RemoveGroupingPolicy)
			admin.GET("/casbin/policy/all", casbinHandler.GetPolicy)
			admin.POST("/casbin/policy/load", casbinHandler.LoadPolicy)
			admin.POST("/casbin/policy/save", casbinHandler.SavePolicy)
			admin.GET("/casbin/user/permissions", casbinHandler.GetPermissionsForUser)
			admin.GET("/casbin/user/roles", casbinHandler.GetRolesForUser)

			// ACL 行级权限管理
			admin.POST("/acl/grant", aclHandler.GrantAccess)
			admin.POST("/acl/revoke", aclHandler.RevokeAccess)
			admin.GET("/acl/can-access/:user_id", aclHandler.CanAccess)
			admin.GET("/acl/accessible/:user_id", aclHandler.GetAccessibleResources)
			admin.GET("/acl/resource", aclHandler.GetResourceACL)
			admin.GET("/acl/user/:user_id", aclHandler.GetUserACLs)
			admin.DELETE("/acl/resource", aclHandler.DeleteResourceACL)
		}

		// University related routes
		apiV1.GET("/universities", universityHandler.GetUniversities)
		apiV1.GET("/universities/tags", universityHandler.GetTags)
		apiV1.GET("/universities/:id", universityHandler.GetUniversityDetail)
		apiV1.GET("/universities/:id/download-template", middleware.AuthMiddleware(cfg, database.DB), universityHandler.DownloadTemplate)

		// Admin university management routes
		adminUniversities := apiV1.Group("/admin/universities", middleware.AuthMiddleware(cfg, database.DB), middleware.AdminMiddleware(), middleware.AdminRBACMiddleware())
		{
			adminUniversities.GET("", adminUniversityHandler.GetUniversities)
			adminUniversities.GET("/:id/template-file", adminUniversityHandler.DownloadTemplateFile)
			adminUniversities.GET("/:id", adminUniversityHandler.GetUniversity)
			adminUniversities.POST("", adminUniversityHandler.CreateUniversity)
			adminUniversities.POST("/parse-template", adminUniversityHandler.ParseTemplate) // Parse template
			adminUniversities.PUT("/:id", adminUniversityHandler.UpdateUniversity)
			adminUniversities.DELETE("/:id", adminUniversityHandler.DeleteUniversity)
			adminUniversities.PUT("", adminUniversityHandler.BatchUpdateUniversities) // Batch update
		}
	}

	apiV2 := router.Group("/api/v2", middleware.AuthMiddleware(cfg, database.DB))
	{
		apiV2.POST("/templates/compile", paperWorkflowHandler.CompileTemplate)
		apiV2.GET("/templates/:template_id/profile", paperWorkflowHandler.GetTemplateProfile)
		apiV2.PUT("/templates/:template_id/profile/confirm", paperWorkflowHandler.ConfirmTemplateProfile)
		apiV2.POST("/papers", paperWorkflowHandler.CreatePaperJob)
		apiV2.POST("/jobs/:job_id/run", workflowRunUserLimiter.Limit(), paperWorkflowHandler.RunJob)
		apiV2.GET("/jobs/:job_id", paperWorkflowHandler.GetJob)
		// 预览：原稿免费；修正稿未解锁时默认仅提供带水印 PDF 预览，禁止直出完整可编辑 .docx
		apiV2.GET("/jobs/:job_id/preview", paperWorkflowHandler.PreviewJob)
		// 差异明细：分页返回，数据源是 job 的 rule_audit（v2 不写 check_results）
		apiV2.GET("/jobs/:job_id/diff", paperWorkflowHandler.GetJobDiff)
		// 下载状态查询、统一解锁、邮箱附件投递与下载：30 分钟防断网有效期内不重复扣费
		apiV2.GET("/jobs/:job_id/download-status", paperWorkflowHandler.GetDownloadStatus)
		apiV2.POST("/jobs/:job_id/unlock", paperWorkflowHandler.UnlockDownload)
		apiV2.POST("/jobs/:job_id/send-email", paperWorkflowHandler.SendJobEmail)
		apiV2.GET("/jobs/:job_id/download", paperWorkflowHandler.DownloadJob)
		apiV2.PATCH("/jobs/:job_id/confirm", paperWorkflowHandler.ConfirmJob)

		// 批量论文排版（独立单路异步排队 + 流式 ZIP 打包下载）
		apiV2.POST("/batches", batchWorkflowHandler.CreateBatch)
		apiV2.GET("/batches", batchWorkflowHandler.ListBatches)
		apiV2.GET("/batches/:batch_id", batchWorkflowHandler.GetBatchDetail)
		apiV2.GET("/batches/:batch_id/download-zip", batchWorkflowHandler.DownloadBatchZIP)
	}

	// Health check route：仅返回最小存活信息，避免向公网暴露 RBAC 模型、数据库或内部表结构
	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":  "ok",
			"message": "服务正常",
		})
	})

	// Start server
	serverAddr := net.JoinHostPort(cfg.Server.Host, strconv.Itoa(cfg.Server.Port))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go service.StartOrderExpirationTask(ctx, time.Minute)
	batchWorkflowSvc.StartWorker(ctx)
	service.StartFileCleanupWorker(ctx, service.DefaultPaperCleanupDirs(), service.PaperFileRetentionDuration(), time.Hour)

	server := &http.Server{Addr: serverAddr, Handler: router}
	go func() {
		<-ctx.Done()
		middleware.GlobalTokenBlacklist.Stop()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("Server shutdown failed: %v", err)
		}
	}()
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Failed to start server: %v", err)
	}
}

func buildAllowedOriginMatcher(cfg *config.Config) func(string) bool {
	allowed := make(map[string]bool)
	if rawList := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS")); rawList != "" {
		for _, item := range strings.Split(rawList, ",") {
			if origin := extractNormalizedOrigin(item); origin != "" {
				allowed[origin] = true
			}
		}
	}
	for _, envKey := range []string{"FRONTEND_URL", "SITE_URL"} {
		if origin := extractNormalizedOrigin(os.Getenv(envKey)); origin != "" {
			allowed[origin] = true
		}
	}
	if cfg != nil {
		for _, candidate := range []string{
			cfg.Wechat.RedirectURL,
			cfg.Wechat.NotifyURL,
			cfg.Alipay.RedirectURL,
			cfg.Alipay.QRRedirectURL,
			cfg.Alipay.ReturnURL,
			// 支付宝异步通知地址通常是前端主站域名（如 https://liyian.top），
			// 前端页面从该域名跨子域调用 api 子域，必须一并放行，否则浏览器 CORS 拦截。
			cfg.Alipay.NotifyURL,
		} {
			if origin := extractNormalizedOrigin(candidate); origin != "" {
				allowed[origin] = true
			}
		}
	}

	allowLocalDev := true
	if cfg != nil {
		envMode := strings.ToLower(strings.TrimSpace(cfg.Server.Env))
		if envMode == "release" || envMode == "production" || envMode == "prod" {
			allowLocalDev = false
		}
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("GIN_MODE")), "release") {
		allowLocalDev = false
	}
	return func(origin string) bool {
		normalized := extractNormalizedOrigin(origin)
		if normalized == "" {
			return false
		}
		if allowed[normalized] {
			return true
		}
		if allowLocalDev {
			parsed, err := url.Parse(normalized)
			if err == nil && parsed != nil {
				host := strings.ToLower(parsed.Hostname())
				if host == "localhost" || host == "127.0.0.1" {
					return true
				}
			}
		}
		return false
	}
}

func envIntOrDefault(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if v, err := strconv.Atoi(raw); err == nil && v > 0 {
		return v
	}
	return fallback
}

func extractNormalizedOrigin(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	host := strings.ToLower(strings.TrimSpace(parsed.Host))
	if (scheme != "http" && scheme != "https") || host == "" {
		return ""
	}
	return scheme + "://" + host
}
