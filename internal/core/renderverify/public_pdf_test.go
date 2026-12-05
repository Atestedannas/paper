package renderverify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These acquisition probes establish text-layer availability only. They do not
// assert correct reading order, a manually annotated chapter tree or layout.
func TestPublicPDFTextLayerBoundaries(t *testing.T) {
	root := os.Getenv("PAPER_PUBLIC_PDF_DIR")
	if root == "" {
		t.Skip("set PAPER_PUBLIC_PDF_DIR to downloaded public PDFs")
	}
	for _, tc := range []struct {
		name  string
		pages int
		text  string
	}{
		{"ustc-public-thesis.pdf", 85, ""},
		{"acl-bea-2025.pdf", 11, "Towards Automatic Formal Feedback on Scientific Documents"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages, err := (PythonPDFTextExtractor{}).ExtractPageTexts(filepath.Join(root, tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if len(pages) != tc.pages {
				t.Errorf("ExtractPageTexts(%s) pages=%d, want %d", tc.name, len(pages), tc.pages)
			}
			text := strings.Join(strings.Fields(strings.Join(pages, " ")), " ")
			if tc.text == "" && text != "" {
				t.Errorf("ExtractPageTexts(%s) has text, want scanned boundary with empty text", tc.name)
			}
			if tc.text != "" && !strings.Contains(text, tc.text) {
				t.Errorf("ExtractPageTexts(%s) missing independently known title %q", tc.name, tc.text)
			}
			t.Logf("%s: pages=%d text_runes=%d; format acceptance not evaluated", tc.name, len(pages), len([]rune(text)))
		})
	}
}

func TestChineseFormattingResearchPDF(t *testing.T) {
	path := os.Getenv("PAPER_RESEARCH_PDF")
	if path == "" {
		t.Skip("set PAPER_RESEARCH_PDF to downloaded Dong 2025 paper")
	}
	pages, err := (PythonPDFTextExtractor{}).ExtractPageTexts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 7 {
		t.Fatalf("research PDF pages=%d, want 7", len(pages))
	}
	text := strings.Join(strings.Fields(strings.Join(pages, "")), "")
	if !strings.Contains(text, "高校毕业论文格式设置软件的设计与实现") {
		t.Error("system PDF extractor lost Chinese research paper title")
	}
	t.Logf("Chinese research PDF: pages=%d normalized characters=%d; no DOCX repair/visual acceptance claim", len(pages), len([]rune(text)))
}

func TestOfficialChineseReferencePDFs(t *testing.T) {
	root := os.Getenv("PAPER_OFFICIAL_CHINESE_PDF_DIR")
	if root == "" {
		t.Skip("set PAPER_OFFICIAL_CHINESE_PDF_DIR to the acquired CAU reference PDFs")
	}
	for _, tc := range []struct {
		name  string
		pages int
		title string
	}{
		{"cau-duck-weight.pdf", 75, "北京鸭体重估测"},
		{"cau-duck-liver.pdf", 92, "北京鸭肝脏体积估测"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages, err := (PythonPDFTextExtractor{}).ExtractPageTexts(filepath.Join(root, tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if len(pages) != tc.pages {
				t.Errorf("ExtractPageTexts(%s) pages=%d, want %d", tc.name, len(pages), tc.pages)
			}
			all := strings.Join(strings.Fields(strings.Join(pages, "")), "")
			if !strings.Contains(all, tc.title) {
				t.Errorf("ExtractPageTexts(%s) missing title fragment %q", tc.name, tc.title)
			}
			t.Logf("%s: pages=%d text_runes=%d; text acquisition only, no independent formatting labels", tc.name, len(pages), len([]rune(all)))
		})
	}
}
