package handler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractTextFromRTFDecodesUnicodeEscapes(t *testing.T) {
	h := &PaperHandler{}

	tests := []struct {
		name string
		rtf  string
		want string
	}{
		{
			name: "positive unicode chinese escapes",
			rtf:  `{\rtf1\ansi\deff0 {\fonttbl{\f0 SimSun;}}\uc1\pard\u20013?\u25991?\u27169?\u26495?\par}`,
			want: "中文模板",
		},
		{
			name: "negative signed 16-bit unicode escape",
			// 0x9000 ('退') as signed int16 is 36864 - 65536 = -28672
			rtf:  `{\rtf1\ansi\uc1\u-28672?ABC\par}`,
			want: "退ABC",
		},
		{
			name: "hex fallback after unicode escape and line breaks",
			rtf:  `{\rtf1\ansi\uc2\u26631\'b1\'ea\u39064\'cc\'e2\par\uc1\u27491?\u25991?\line}`,
			want: "标题",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sample.rtf")
			if err := os.WriteFile(path, []byte(tc.rtf), 0o600); err != nil {
				t.Fatalf("write temp rtf: %v", err)
			}
			got, err := h.extractTextFromRTF(path)
			if err != nil {
				t.Fatalf("extractTextFromRTF() error = %v", err)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("extractTextFromRTF() = %q, want substring %q", got, tc.want)
			}
		})
	}
}
