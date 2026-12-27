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
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestAdminDashboardSevenDayGrowthAggregated(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openDashboardPaymentTestDB(t)
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for _, offset := range []int{0, 0, -2, -6} {
		at := todayStart.AddDate(0, 0, offset).Add(2 * time.Hour)
		if err := db.Exec(
			`INSERT INTO users (id, username, email, role, status, created_at, updated_at) VALUES (?, ?, ?, 'user', 'active', ?, ?)`,
			uuid.NewString(), "u_"+uuid.NewString()[:8], uuid.NewString()[:8]+"@example.com", at, at,
		).Error; err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}

	h := &AdminHandler{}
	router := gin.New()
	router.GET("/api/v1/admin/dashboard", h.GetDashboard)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/dashboard", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var payload struct {
		Data struct {
			TotalUsers int64 `json:"total_users"`
			UserGrowth []struct {
				Date  string `json:"date"`
				Count int64  `json:"count"`
			} `json:"user_growth"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Data.TotalUsers != 4 {
		t.Fatalf("expected total_users=4, got %d", payload.Data.TotalUsers)
	}
	if len(payload.Data.UserGrowth) != 7 {
		t.Fatalf("expected 7 days growth, got %d", len(payload.Data.UserGrowth))
	}
	if payload.Data.UserGrowth[0].Count != 1 || payload.Data.UserGrowth[4].Count != 1 || payload.Data.UserGrowth[6].Count != 2 {
		t.Fatalf("unexpected growth counts: %+v", payload.Data.UserGrowth)
	}
}

func TestCmsGetPostAtomicViewCount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE cms_posts (id TEXT PRIMARY KEY, user_id TEXT, username TEXT, avatar TEXT, title TEXT, content TEXT, status TEXT, view_count INTEGER DEFAULT 0, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatalf("create cms_posts: %v", err)
	}
	if err := db.Exec(`CREATE TABLE cms_replies (id TEXT PRIMARY KEY, post_id TEXT, user_id TEXT, username TEXT, avatar TEXT, content TEXT, created_at DATETIME)`).Error; err != nil {
		t.Fatalf("create cms_replies: %v", err)
	}
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	postID := uuid.New()
	if err := db.Exec(`INSERT INTO cms_posts (id, user_id, username, title, content, status, view_count) VALUES (?, ?, 'u', 'title', 'content', 'open', 5)`, postID.String(), uuid.NewString()).Error; err != nil {
		t.Fatalf("insert post: %v", err)
	}

	h := NewCmsHandler()
	router := gin.New()
	router.GET("/posts/:id", h.GetPost)

	for i := 0; i < 3; i++ {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/posts/"+postID.String(), nil))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
	}

	var got model.CmsPost
	if err := db.First(&got, "id = ?", postID).Error; err != nil {
		t.Fatalf("reload post: %v", err)
	}
	if got.ViewCount != 8 {
		t.Fatalf("expected view_count=8, got %d", got.ViewCount)
	}
}

func TestRBACAssignPermissionToUserIdempotent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user_permissions (user_id TEXT NOT NULL, permission_id TEXT NOT NULL, created_at DATETIME, PRIMARY KEY (user_id, permission_id))`).Error; err != nil {
		t.Fatalf("create user_permissions: %v", err)
	}
	origDB := database.DB
	database.DB = db
	defer func() { database.DB = origDB }()

	h := &RBACHandler{}
	router := gin.New()
	router.POST("/users/:user_id/permissions/:permission_id", h.AssignPermissionToUser)

	uid := uuid.NewString()
	pid := uuid.NewString()
	path := "/users/" + uid + "/permissions/" + pid
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("attempt %d expected 200, got %d: %s", i+1, w.Code, w.Body.String())
		}
	}
	var count int64
	db.Table("user_permissions").Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 row, got %d", count)
	}
}
