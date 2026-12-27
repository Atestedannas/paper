package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/database"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openDashboardPaymentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddls := []string{
		`CREATE TABLE users (
			id text PRIMARY KEY, username text, email text, full_name text, role text, status text,
			created_at datetime, updated_at datetime, deleted_at datetime
		)`,
		`CREATE TABLE papers (
			id text PRIMARY KEY, user_id text, title text, description text, file_path text, file_name text,
			file_size integer, file_type text, selected_template_id text, corrected_file_path text, latest_job_id text,
			status text, deleted_at datetime, created_at datetime, updated_at datetime
		)`,
		`CREATE TABLE check_results (
			id text PRIMARY KEY, paper_id text, created_at datetime
		)`,
		`CREATE TABLE payment_records (
			id text PRIMARY KEY, order_id text, transaction_id text, payment_amount real,
			payment_method text, payment_status text, refund_no text, refund_status text DEFAULT '',
			payment_time datetime, extra_data text,
			created_at datetime, updated_at datetime
		)`,
	}
	for _, stmt := range ddls {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("exec ddl: %v", err)
		}
	}
	return db
}

func TestAdminDashboardTodayPaymentTotals(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openDashboardPaymentTestDB(t)
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	now := time.Now()
	todayNoon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	yesterday := todayNoon.AddDate(0, 0, -1)

	records := []struct {
		method string
		status string
		amount float64
		at     time.Time
	}{
		{"wechat", "success", 19.90, todayNoon},
		{"wechat", "success", 10.10, todayNoon.Add(time.Minute)},
		{"wechat", "failed", 99.00, todayNoon.Add(2 * time.Minute)}, // 失败不计入
		{"wechat", "success", 50.00, yesterday},                    // 昨日不计入
		{"alipay", "success", 28.50, todayNoon.Add(3 * time.Minute)},
		{"alipay", "pending", 40.00, todayNoon.Add(4 * time.Minute)}, // 待支付不计入
	}
	for _, r := range records {
		if err := db.Exec(
			`INSERT INTO payment_records (id, order_id, payment_amount, payment_method, payment_status, payment_time, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			uuid.NewString(), uuid.NewString(), r.amount, r.method, r.status, r.at, r.at,
		).Error; err != nil {
			t.Fatalf("insert payment record: %v", err)
		}
	}

	h := &AdminHandler{}
	router := gin.New()
	router.GET("/api/v1/admin/dashboard", h.GetDashboard)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/dashboard", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
	var payload struct {
		Data struct {
			TodayWechatAmount float64 `json:"today_wechat_amount"`
			TodayWechatCount  int64   `json:"today_wechat_count"`
			TodayAlipayAmount float64 `json:"today_alipay_amount"`
			TodayAlipayCount  int64   `json:"today_alipay_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if payload.Data.TodayWechatAmount != 30.00 || payload.Data.TodayWechatCount != 2 {
		t.Fatalf("wechat summary = (%.2f, %d), want (30.00, 2)", payload.Data.TodayWechatAmount, payload.Data.TodayWechatCount)
	}
	if payload.Data.TodayAlipayAmount != 28.50 || payload.Data.TodayAlipayCount != 1 {
		t.Fatalf("alipay summary = (%.2f, %d), want (28.50, 1)", payload.Data.TodayAlipayAmount, payload.Data.TodayAlipayCount)
	}
}
