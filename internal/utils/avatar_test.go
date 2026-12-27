package utils

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateAvatarURL(t *testing.T) {
	tinyPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte{0x89, 0x50, 0x4E, 0x47})
	validCases := []string{
		"",
		"   ",
		"/uploads/avatars/u1.png",
		"/uploads/images/kefu.jpg",
		"/api/v1/uploads/avatars/u1.webp?v=2",
		"/api/v1/uploads/images/qr.png",
		"https://example.com/avatar.png",
		"http://cdn.example.com/a/b.jpg",
		tinyPNG,
	}
	for _, tc := range validCases {
		if _, err := ValidateAvatarURL(tc); err != nil {
			t.Errorf("ValidateAvatarURL(%q) unexpected error: %v", tc, err)
		}
	}

	invalidCases := []string{
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"vbscript:msgbox(1)",
		"file:///etc/passwd",
		"blob:https://example.com/1234",
		"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=",
		"data:text/html;base64,PHNjcmlwdD4=",
		"data:image/png;base64,!!!not-base64!!!",
		"/uploads/workflow_outputs/secret.docx",
		"/uploads/avatars/../secret.docx",
		"/uploads/avatars/foo\\bar.png",
		"/uploads/avatars/a b.png",
		"https://example.com/a\nb.png",
		"ftp://example.com/a.png",
		"https://example.com/" + strings.Repeat("a", 2100),
		"data:image/png;base64," + strings.Repeat("A", 10050),
	}
	for _, tc := range invalidCases {
		if _, err := ValidateAvatarURL(tc); err == nil {
			t.Errorf("ValidateAvatarURL(%q) expected error, got nil", tc)
		}
	}
}
