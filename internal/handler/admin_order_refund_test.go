package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openAdminOrderRefundTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddls := []string{
		`CREATE TABLE users (id text PRIMARY KEY, username text, email text, password_hash text, full_name text, avatar text, status text, role text, token_version integer DEFAULT 0, free_checks integer DEFAULT 0, paper_quota integer DEFAULT 0, is_free_user integer DEFAULT 0, wechat_open_id text, alipay_open_id text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE orders (id text PRIMARY KEY, user_id text, member_level_id text, order_no text UNIQUE, total_amount real, payment_method text, payment_status text, order_status text, service_type text, paper_id text, quota_package_id text, used_at datetime, expired_at datetime, created_at datetime, updated_at datetime)`,
		`CREATE TABLE payment_records (id text PRIMARY KEY, order_id text UNIQUE, transaction_id text UNIQUE, payment_amount real, payment_method text, payment_status text, refund_no text, refund_status text DEFAULT '', payment_time datetime, extra_data text, created_at datetime, updated_at datetime)`,
		`CREATE TABLE download_grants (id text PRIMARY KEY, job_id text, user_id text, paper_id text, source text, ref_id text, expires_at datetime, download_count integer DEFAULT 0, created_at datetime, UNIQUE(job_id, user_id))`,
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

func TestAdminOrderStatusAndRefundEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openAdminOrderRefundTestDB(t)
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	adminID := uuid.New()
	userID := uuid.New()
	orderID := uuid.New()
	if err := db.Create(&model.User{ID: adminID, Username: "admin", Email: "admin@example.com", Role: "admin", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.User{ID: userID, Username: "stu", Email: "stu@example.com", Role: "user", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Order{
		ID:            orderID,
		UserID:        userID,
		MemberLevelID: uuid.Nil,
		OrderNo:       "ORD_ADMIN_TEST",
		TotalAmount:   9.9,
		PaymentMethod: "wechat",
		PaymentStatus: "pending",
		OrderStatus:   "created",
		ServiceType:   "paper_download",
		ExpiredAt:     time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatal(err)
	}

	h := NewAdminOrderHandlerWithConfig(&config.Config{})

	// 1. 仅传 payment_status="paid" 应自动补齐 order_status="completed"
	r := gin.New()
	r.PUT("/api/v1/admin/orders/:id/status", func(c *gin.Context) {
		c.Set("user_id", adminID)
		c.Set("role", "admin")
		h.UpdateOrderStatus(c)
	})
	r.POST("/api/v1/admin/orders/:id/refund", func(c *gin.Context) {
		c.Set("user_id", adminID)
		c.Set("role", "admin")
		h.RefundOrder(c)
	})

	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/orders/"+orderID.String()+"/status", bytes.NewBufferString(`{"payment_status":"paid"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for status update, got %d body=%s", rec.Code, rec.Body.String())
	}
	var updated model.Order
	if err := db.First(&updated, "id = ?", orderID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.PaymentStatus != "paid" || updated.OrderStatus != "completed" {
		t.Fatalf("expected completed/paid, got %s/%s", updated.OrderStatus, updated.PaymentStatus)
	}

	// 2. 人工标记已支付但无 payment_records 的订单发起退款应返回 400 并给出明确说明
	refundReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/orders/"+orderID.String()+"/refund", bytes.NewBufferString(`{}`))
	refundReq.Header.Set("Content-Type", "application/json")
	refundRec := httptest.NewRecorder()
	r.ServeHTTP(refundRec, refundReq)
	if refundRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when refunding order without payment record, got %d body=%s", refundRec.Code, refundRec.Body.String())
	}

	// 3. 普通用户无权访问退款接口应返回 403
	userRouter := gin.New()
	userRouter.POST("/api/v1/admin/orders/:id/refund", func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("role", "user")
		h.RefundOrder(c)
	})
	forbiddenReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/orders/"+orderID.String()+"/refund", bytes.NewBufferString(`{}`))
	forbiddenReq.Header.Set("Content-Type", "application/json")
	forbiddenRec := httptest.NewRecorder()
	userRouter.ServeHTTP(forbiddenRec, forbiddenReq)
	if forbiddenRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin refund, got %d body=%s", forbiddenRec.Code, forbiddenRec.Body.String())
	}
}
