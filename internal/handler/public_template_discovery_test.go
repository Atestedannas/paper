package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestPublicFormatStandardsExcludeOwnedTemplatesEvenWhenPublicFlagIsSet(t *testing.T) {
	db := universityTemplateTestDB(t)
	publicID := uuid.New()
	ownerID := uuid.New()
	if err := db.Exec(`INSERT INTO format_templates
		(id, template_id, name, is_active, is_public, owner_user_id, format_rules)
		VALUES (?, ?, 'Official public', 1, 1, NULL, '{}'),
		       (?, ?, 'Official private', 1, 0, NULL, '{}'),
		       (?, ?, 'Student private', 1, 0, ?, '{}'),
		       (?, ?, 'Student with public flag', 1, 1, ?, '{}'),
		       (?, ?, 'Official inactive', 0, 1, NULL, '{}')`,
		publicID, uuid.NewString(), uuid.New(), uuid.NewString(), uuid.New(), uuid.NewString(), ownerID,
		uuid.New(), uuid.NewString(), ownerID, uuid.New(), uuid.NewString()).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", ownerID) })
	handler := &PaperHandler{}
	router.GET("/api/paper/standards", handler.GetFormatStandards)
	router.GET("/api/admin/standards", handler.GetFormatStandards)
	for _, tc := range []struct {
		path      string
		wantCount int
	}{
		{path: "/api/paper/standards", wantCount: 1},
		{path: "/api/paper/standards?is_public=false", wantCount: 0},
		{path: "/api/admin/standards", wantCount: 5},
	} {
		t.Run(tc.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("GetFormatStandards(%q) status = %d, want %d; body=%s", tc.path, response.Code, http.StatusOK, response.Body.String())
			}
			var payload struct {
				Data struct {
					Items []struct {
						ID uuid.UUID `json:"id"`
					} `json:"items"`
					Total int64 `json:"total"`
				} `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if len(payload.Data.Items) != tc.wantCount || payload.Data.Total != int64(tc.wantCount) {
				t.Errorf("GetFormatStandards(%q) item count/total = %d/%d, want %d/%d", tc.path, len(payload.Data.Items), payload.Data.Total, tc.wantCount, tc.wantCount)
			}
			if tc.wantCount == 1 && (len(payload.Data.Items) != 1 || payload.Data.Items[0].ID != publicID) {
				t.Errorf("GetFormatStandards(%q).Items = %+v, want only official %s", tc.path, payload.Data.Items, publicID)
			}
		})
	}
}
