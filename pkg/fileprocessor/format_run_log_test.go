package fileprocessor

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestFormatRunLogProfileIsReadable(t *testing.T) {
	var output strings.Builder
	runLog := &formatRunLog{logger: log.New(&output, "", 0)}
	runLog.profile(&templateprofile.Profile{
		Version:    "1",
		Source:     `C:\templates\school.docx`,
		Confidence: 0.95,
		PageSetup: templateprofile.PageSetupRule{
			PageWidthTwips: "11906", MarginTopTwips: "1418",
		},
		SectionFormats: templateprofile.SectionFormatMap{
			"body_text": {
				FontEastAsia: "宋体", FontASCII: "Times New Roman",
				FontSizeHalfPt: "24", Alignment: "both",
			},
		},
	}, "模板 Profile")

	text := output.String()
	for _, expected := range []string{"小四", "宋体", "Times New Roman", "两端对齐", "25.01 毫米", "完整 Profile 原始值"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("readable log missing %q:\n%s", expected, text)
		}
	}
	if strings.Contains(text, "0x") {
		t.Fatalf("readable log contains a pointer address:\n%s", text)
	}
}

func TestFormatRunLogUsesConfiguredDirectoryAndRecordsGateResult(t *testing.T) {
	logDirectory := filepath.Join(t.TempDir(), "format-logs")
	t.Setenv("PAPER_FORMAT_LOG_DIR", logDirectory)
	t.Setenv("LOG_PATH", "")

	ctx, path, err := BeginFormatRunLog(
		context.Background(),
		filepath.Join(t.TempDir(), "student.docx"),
		filepath.Join(t.TempDir(), "template.docx"),
		"job-123",
	)
	if err != nil {
		t.Fatalf("BeginFormatRunLog() error = %v", err)
	}
	SetFormatRunLogResult(ctx, "verified_pass", "verified")
	FinishFormatRunLog(ctx, nil)

	if filepath.Dir(path) != logDirectory {
		t.Fatalf("log path = %q, want directory %q", path, logDirectory)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	for _, expected := range []string{"job-123", "质量门禁状态：verified_pass", "下载阶段：verified"} {
		if !strings.Contains(string(content), expected) {
			t.Fatalf("log missing %q:\n%s", expected, content)
		}
	}
}

func TestFormatRunLogFallsBackToWorkingDirectoryInsteadOfFilesystemRoot(t *testing.T) {
	workingDirectory := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workingDirectory); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	t.Setenv("PAPER_FORMAT_LOG_DIR", "")
	t.Setenv("LOG_PATH", "")

	got, err := formatLogDirectory()
	if err != nil {
		t.Fatalf("formatLogDirectory() error = %v", err)
	}
	want := filepath.Join(workingDirectory, "logs", "geshi")
	if got != want {
		t.Fatalf("formatLogDirectory() = %q, want %q", got, want)
	}
}
