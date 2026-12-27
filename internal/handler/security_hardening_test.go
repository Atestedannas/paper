package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type stubProfileUserSvc struct {
	service.UserService
	user *model.User
	got  map[string]interface{}
}

func (s *stubProfileUserSvc) GetUserByID(id uuid.UUID) (*model.User, error) {
	u := *s.user
	return &u, nil
}

func (s *stubProfileUserSvc) UpdateUserProfile(id uuid.UUID, updates map[string]interface{}) error {
	s.got = updates
	return nil
}

func TestUpdateProfileRejectsEmailChangeAndInvalidAvatar(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE users (id text PRIMARY KEY, username text, email text, role text)`).Error; err != nil {
		t.Fatal(err)
	}
	uid := uuid.New()
	baseUser := &model.User{ID: uid, Username: "alice", Email: "alice@example.com", Role: "user"}
	svc := &stubProfileUserSvc{user: baseUser}
	h := &AuthHandler{userService: svc, db: db}

	call := func(body map[string]interface{}) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/auth/profile", bytes.NewReader(raw))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("user_id", uid)
		h.UpdateProfile(c)
		return w
	}

	// 普通用户免验证改邮箱必须拒绝
	if w := call(map[string]interface{}{"email": "attacker@example.com"}); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on email change, got %d: %s", w.Code, w.Body.String())
	}
	// 回传原邮箱（仅大小写差异）放行
	if w := call(map[string]interface{}{"email": "ALICE@example.com", "full_name": "Alice"}); w.Code != http.StatusOK {
		t.Fatalf("expected 200 when keeping same email, got %d: %s", w.Code, w.Body.String())
	}
	// 非法头像协议必须拒绝
	for _, badAvatar := range []string{"javascript:alert(1)", "data:image/svg+xml;base64,PHN2Zz4=", "blob:https://x/y", "/uploads/avatars/../x.png"} {
		if w := call(map[string]interface{}{"avatar": badAvatar}); w.Code != http.StatusBadRequest {
			t.Fatalf("avatar=%q expected 400, got %d: %s", badAvatar, w.Code, w.Body.String())
		}
	}
	// 合法头像路径放行
	if w := call(map[string]interface{}{"avatar": "/uploads/avatars/ok.png"}); w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid avatar, got %d: %s", w.Code, w.Body.String())
	}
}

func TestRespondPromoRedeemErrorUnifiesAndHidesInternalDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	uid := uuid.New()

	call := func(err error) (int, map[string]interface{}) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/promo-codes/redeem", nil)
		respondPromoRedeemError(c, uid, err)
		var out map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	// 不同业务失败原因统一返回同一文案，防枚举探测
	c1, b1 := call(service.ErrPromoCodeInvalid)
	c2, b2 := call(service.ErrPromoCodeLimit)
	c3, b3 := call(errors.New("该卡密为单篇体验卡密，请在单篇论文下载弹窗中使用"))
	if c1 != http.StatusBadRequest || c2 != http.StatusBadRequest || c3 != http.StatusBadRequest {
		t.Fatalf("expected 400 for all business failures, got %d/%d/%d", c1, c2, c3)
	}
	if b1["msg"] != genericPromoRedeemErrorMsg || b2["msg"] != genericPromoRedeemErrorMsg || b3["msg"] != genericPromoRedeemErrorMsg {
		t.Fatalf("expected unified message, got %v / %v / %v", b1["msg"], b2["msg"], b3["msg"])
	}

	// 内部错误不得把 err.Error() 暴露给客户端
	c4, b4 := call(errors.New("pq: password authentication failed"))
	if c4 != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", c4)
	}
	if bytes.Contains([]byte(b4["msg"].(string)), []byte("pq:")) {
		t.Fatalf("leaked internal error in 500 response: %v", b4)
	}
}
