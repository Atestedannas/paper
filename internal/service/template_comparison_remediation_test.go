package service_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/service"
)

func remediationFixtureFile(t *testing.T, source, template string, mutate func(*service.ComparisonRemediation)) string {
	t.Helper()
	spec := service.ComparisonRemediation{SchemaVersion: "comparison-remediation-v1", Authority: "user_requested_layout_quality", SourceSHA256: comparisonTestArtifact(t, source).SHA256, TemplateSHA256: comparisonTestArtifact(t, template).SHA256, SyncTOCTitlePunctuation: true}
	if mutate != nil {
		mutate(&spec)
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "remediation.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestComparisonRemediationRejectsUnboundOrSchoolClaimedAdditions(t *testing.T) {
	for _, kind := range []string{"source", "template", "authority", "schema", "no action", "unknown field"} {
		t.Run(kind, func(t *testing.T) {
			source, template := comparisonFixture(t)
			path := remediationFixtureFile(t, source, template, func(spec *service.ComparisonRemediation) {
				switch kind {
				case "source":
					spec.SourceSHA256 = strings.Repeat("0", 64)
				case "template":
					spec.TemplateSHA256 = strings.Repeat("0", 64)
				case "authority":
					spec.Authority = "school_official"
				case "schema":
					spec.SchemaVersion = "unknown"
				case "no action":
					spec.SyncTOCTitlePunctuation = false
				}
			})
			if kind == "unknown field" {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				data = append([]byte(`{"unchecked":true,`), data[1:]...)
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := comparisonTestArtifact(t, source)
			_, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "out"), RemediationPath: path})
			if err == nil {
				t.Errorf("RunTemplateComparison(%s remediation) = nil error, want rejection", kind)
			}
			if comparisonTestArtifact(t, source) != before {
				t.Error("RunTemplateComparison(rejected remediation) changed source")
			}
		})
	}
}

func TestComparisonRemediationRepairsOnlyGeneratedTOCPunctuation(t *testing.T) {
	for _, hasID := range []bool{true, false} {
		t.Run(map[bool]string{true: "stable paragraph id", false: "derived paragraph id"}[hasID], func(t *testing.T) {
			source, template := comparisonFixture(t)
			id := ` w14:paraId="00000010"`
			if !hasID {
				id = ""
			}
			body := `<w:p w14:paraId="00000001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>2 技术说明</w:t></w:r></w:p><w:p w14:paraId="00000002"><w:pPr><w:outlineLvl w:val="1"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter2child"/><w:r><w:t>2.2 技术方面的可行性分析</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p><w:p w14:paraId="00000003"><w:r><w:t>学生正文内容保持原有文字和研究含义。</w:t></w:r></w:p><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> TOC \o "1-3" \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p><w:p` + id + `><w:hyperlink w:anchor="chapter2child"><w:r><w:t>2.2 技术方面的可行性分析：</w:t></w:r><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF chapter2child \h </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>1</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:hyperlink></w:p><w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
			body = strings.ReplaceAll(body, "2.2 技术方面", "1.1 技术方面")
			body = strings.Replace(body, "2 技术说明", "1 绪论", 1)
			// Keep the native TOC before a real level-one body transition.
			fieldStart := strings.Index(body, `<w:p><w:r><w:fldChar w:fldCharType="begin"/>`)
			body = body[fieldStart:] + body[:fieldStart]
			writeComparisonDOCX(t, source, body)
			before := comparisonTestArtifact(t, source)
			request := remediationFixtureFile(t, source, template, nil)
			report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "out"), RemediationPath: request})
			if err != nil {
				t.Fatal(err)
			}
			route := report.Routes[0]
			if route.GenerationStatus != "generated" || !route.PreservationPassed || !route.RolePlanPassed || route.Remediation == nil || len(route.Remediation.TOCTitleRepairs) != 1 {
				t.Fatalf("RunTemplateComparison(generated punctuation)=%+v, want one authorized cache-only title repair and preserved format", route)
			}
			ast, err := paperast.Extract(route.DOCX.Path)
			if err != nil {
				t.Fatal(err)
			}
			if repairs := paperast.PlanTOCTitleRepairs(ast.Nodes); len(repairs) != 0 {
				t.Errorf("PlanTOCTitleRepairs(saved candidate)=%+v, want zero stale punctuation", repairs)
			}
			if comparisonTestArtifact(t, source) != before {
				t.Error("RunTemplateComparison(title repair) changed original")
			}
		})
	}
}
