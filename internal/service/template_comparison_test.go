package service_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/service"
)

func TestTemplateComparisonCreatesIndependentPreservedCandidates(t *testing.T) {
	source, template := comparisonFixture(t)
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "comparison")
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: root})
	if err != nil {
		t.Fatalf("RunTemplateComparison() error = %v", err)
	}
	if len(report.Routes) != 2 {
		t.Fatalf("Routes = %d, want two independent routes", len(report.Routes))
	}
	for _, route := range report.Routes {
		if route.GenerationStatus != "generated" || !route.PreservationPassed || !route.RolePlanPassed {
			t.Errorf("Route %s = %+v, want generated with both hard gates passing", route.Route, route)
		}
		if route.Status != "needs_review" || route.VisualStatus != "not_verified" || route.HumanReview != "pending" {
			t.Errorf("Route %s review = %s/%s/%s, want needs_review/not_verified/pending", route.Route, route.Status, route.VisualStatus, route.HumanReview)
		}
		if route.FrozenSHA256 != report.FrozenSHA256 || route.DOCX.SHA256 == "" || route.DOCX.Path == source {
			t.Errorf("Route %s lacks independent bound artifact/frozen provenance: %+v", route.Route, route)
		}
		pkg, err := ooxmlpkg.Open(route.DOCX.Path)
		if err != nil {
			t.Fatal(err)
		}
		doc, _ := pkg.Get("word/document.xml")
		if strings.Contains(string(doc), "SCHOOL SAMPLE") || !strings.Contains(string(doc), "学生正文不会被改写") {
			t.Errorf("Route %s leaked template example or lost student content: %s", route.Route, doc)
		}
		if route.Route == "template_assembly" && (strings.Contains(string(doc), "paper-slot:") || route.RetainedSourceBlocks != 4 || route.Assembly == nil) {
			t.Errorf("Assembly must retain all 4 bound blocks and restore their original body context after filling build-time slots: %+v", route)
		}
	}
	if report.Routes[0].DOCX.Path == report.Routes[1].DOCX.Path {
		t.Error("Routes share an output path")
	}
	after, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("Comparison changed source bytes")
	}
	if _, err := os.Stat(report.ReportPath); err != nil {
		t.Errorf("ReportPath: %v", err)
	}
}

func TestTemplateComparisonRejectsRendererChangingFinalDOCX(t *testing.T) {
	source, template := comparisonFixture(t)
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{
		SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "comparison"),
		RenderOptions: renderverify.Options{Renderer: comparisonMutatingRenderer{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range report.Routes {
		if route.PreservationPassed || route.RolePlanStatus != "invalidated" || route.Status != "failed" || len(route.ContentIssues) == 0 {
			t.Errorf("Route %s after renderer mutation = %+v, want preservation rejected", route.Route, route)
		}
	}
}

func TestTemplateComparisonDeferredRenderInvalidatesSavedRoleStatus(t *testing.T) {
	source, template := comparisonFixture(t)
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "comparison")})
	if err != nil {
		t.Fatal(err)
	}
	report, err = service.RenderTemplateComparison(context.Background(), report.ReportPath, renderverify.Options{Renderer: comparisonMutatingRenderer{}}, "mutating renderer")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range report.Routes {
		if route.RolePlanPassed || route.RolePlanStatus != "invalidated" || route.Status != "failed" || route.RenderedEvidence != nil {
			t.Errorf("Changed final artifact retained prior format verification: %+v", route)
		}
	}
}

func TestTemplateComparisonDoesNotFlattenMixedRegionSourceSDT(t *testing.T) {
	source, template := comparisonFixture(t)
	writeComparisonDOCX(t, source, `<w:sdt><w:sdtPr><w:tag w:val="student-control"/></w:sdtPr><w:sdtContent><w:p><w:r><w:t>本科毕业论文</w:t></w:r></w:p><w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:r><w:t>学生正文不会被改写。</w:t></w:r></w:p></w:sdtContent></w:sdt>`)
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "comparison")})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Routes[0].PreservationPassed {
		t.Errorf("Inplace lost original mixed-region SDT: %+v", report.Routes[0])
	}
	route := report.Routes[1]
	if route.GenerationStatus != "unsupported" || route.ActualMode != "not_executed" || route.DOCX.SHA256 != "" {
		t.Errorf("Mixed-region SDT was misbound or fell back: %+v", route)
	}
}

func TestTemplateComparisonDoesNotPassMissingBodyAndEmptyPlan(t *testing.T) {
	source, template := comparisonFixture(t)
	writeComparisonDOCX(t, source, `<w:p><w:r><w:t>本科毕业论文</w:t></w:r></w:p>`)
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "comparison")})
	if err != nil {
		t.Fatal(err)
	}
	if report.Routes[1].GenerationStatus != "unsupported" {
		t.Errorf("RunTemplateComparison(cover only).assembly = %+v, want unsupported without a required body region", report.Routes[1])
	}
	for _, route := range report.Routes {
		if route.RolePlanPassed {
			t.Errorf("RunTemplateComparison(cover only).%s.RolePlanPassed = true, want unassessed when no executable format assertions exist", route.Route)
		}
	}
}

func TestTemplateComparisonPreservesFormulaAndComplexTableAfterFormatting(t *testing.T) {
	source, template := comparisonFixture(t)
	formula := `<m:oMath><m:f><m:num><m:r><m:t>a+b</m:t></m:r></m:num><m:den><m:r><m:t>c</m:t></m:r></m:den></m:f></m:oMath>`
	body := `<w:p><w:r><w:t>本科毕业论文</w:t></w:r></w:p><w:p w14:paraId="00000002"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter1"/><w:r><w:t>1 绪论</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p><w:p><w:r><w:t>学生正文不会被改写。</w:t></w:r></w:p><w:p>` + formula + `</w:p>` +
		`<w:tbl><w:tblGrid><w:gridCol w:w="1000"/><w:gridCol w:w="1000"/><w:gridCol w:w="1000"/></w:tblGrid><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>合并表头</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>测量</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:r><w:t>组A</w:t></w:r></w:p></w:tc><w:tc><w:tbl><w:tblGrid><w:gridCol w:w="500"/><w:gridCol w:w="500"/></w:tblGrid><w:tr><w:tc><w:p><w:r><w:t>内表甲</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>内表乙</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p/></w:tc><w:tc><w:p><w:r><w:t>3.14</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc><w:tc><w:p><w:r><w:t>数据甲</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2.72</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><w:t>见</w:t></w:r><w:fldSimple w:instr=" REF chapter1 \h "><w:r><w:t>第一章</w:t></w:r></w:fldSimple><w:hyperlink w:anchor="chapter1"><w:r><w:t>链接</w:t></w:r></w:hyperlink></w:p>` +
		`<w:p><w:commentRangeStart w:id="5"/><w:r><w:t>学生批注位置</w:t></w:r><w:commentRangeEnd w:id="5"/><w:r><w:commentReference w:id="5"/><w:footnoteReference w:id="4"/><w:endnoteReference w:id="6"/></w:r></w:p>`
	writeComparisonDOCX(t, source, body)
	pkg, err := ooxmlpkg.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	if err := pkg.Set("word/document.xml", []byte(strings.Replace(string(doc), `<w:document `, `<w:document xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" `, 1))); err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{
		"word/footnotes.xml":           `<w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:id="4"><w:p><w:r><w:t>实验脚注</w:t></w:r></w:p></w:footnote></w:footnotes>`,
		"word/endnotes.xml":            `<w:endnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:endnote w:id="6"><w:p><w:r><w:t>实验尾注</w:t></w:r></w:p></w:endnote></w:endnotes>`,
		"word/comments.xml":            `<w:comments xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:comment w:id="5" w:author="作者"><w:p><w:r><w:t>保留批注原文</w:t></w:r></w:p></w:comment></w:comments>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="note1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footnotes" Target="footnotes.xml"/><Relationship Id="note2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/endnotes" Target="endnotes.xml"/><Relationship Id="note3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="comments.xml"/></Relationships>`,
	}
	for name, data := range parts {
		if err := pkg.Set(name, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	contentTypes, _ := pkg.Get("[Content_Types].xml")
	overrides := `<Override PartName="/word/footnotes.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footnotes+xml"/><Override PartName="/word/endnotes.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.endnotes+xml"/><Override PartName="/word/comments.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.comments+xml"/>`
	if err := pkg.Set("[Content_Types].xml", []byte(strings.Replace(string(contentTypes), "</Types>", overrides+"</Types>", 1))); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(source); err != nil {
		t.Fatal(err)
	}
	before, err := repaircontract.CaptureStructure(source)
	if err != nil {
		t.Fatal(err)
	}
	if before.Formulas != 1 || len(before.TableTopology) != 1 || strings.Count(body, "<w:tbl>") != 2 || before.FootnoteReferences != 1 || before.EndnoteReferences != 1 || before.CommentReferences != 1 || len(before.Fields) == 0 || before.Bookmarks["chapter1"] != 1 {
		t.Fatalf("CaptureStructure(complex fixture) = %+v, want one fraction, one combined nested-table topology, chapter bookmark/REF and three note bindings", before)
	}
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "comparison")})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range report.Routes {
		if !route.PreservationPassed || !route.RolePlanPassed || route.GenerationStatus != "generated" {
			t.Errorf("RunTemplateComparison(complex fixture).%s = %+v, want generated and both preservation/format gates passing", route.Route, route)
			continue
		}
		after, err := repaircontract.CaptureStructure(route.DOCX.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before.FormulaContent, after.FormulaContent) || !reflect.DeepEqual(before.TableTopology, after.TableTopology) || !reflect.DeepEqual(before.TableContent, after.TableContent) || !reflect.DeepEqual(before.NoteBindings, after.NoteBindings) || !reflect.DeepEqual(before.Fields, after.Fields) || !reflect.DeepEqual(before.LinkBindings, after.LinkBindings) {
			t.Errorf("RunTemplateComparison(complex fixture).%s changed canonical formula/table content, merge topology or cross-reference/note bindings: before=%+v after=%+v", route.Route, before, after)
		}
		out, err := ooxmlpkg.Open(route.DOCX.Path)
		if err != nil {
			t.Fatal(err)
		}
		finalXML, _ := out.Get("word/document.xml")
		if !strings.Contains(string(finalXML), formula) {
			t.Errorf("RunTemplateComparison(complex fixture).%s lost original exact fraction XML %s", route.Route, formula)
		}
		for name, data := range parts {
			if strings.HasSuffix(name, ".rels") {
				continue // Template headers may legitimately add relationship entries.
			}
			actual, exists := out.Get(name)
			if !exists || string(actual) != data {
				t.Errorf("RunTemplateComparison(complex fixture).%s part %s = %q, want original note/comment bytes %q", route.Route, name, actual, data)
			}
		}
	}
}

func TestTemplateComparisonImportsIndependentAllPageReview(t *testing.T) {
	report, evidence := comparisonReviewFixture(t)
	updated, err := service.ImportComparisonVisualEvidence(context.Background(), report.ReportPath, evidence)
	if err != nil {
		t.Fatalf("ImportComparisonVisualEvidence() error = %v", err)
	}
	route := updated.Routes[0]
	if route.VisualStatus != "pass" || route.HumanReview != "pending" || route.Status == "accepted" || route.VisualEvidence == nil || len(route.VisualEvidence.Pages) != 2 {
		t.Errorf("Imported review = %+v, want independently reviewed two pages with human review pending", route)
	}
	if updated.Routes[1].VisualStatus != "not_verified" {
		t.Error("Review leaked to other candidate")
	}
}

func TestTemplateComparisonAIReviewKeepsFailedMachineRender(t *testing.T) {
	report, evidence := comparisonReviewFixtureWithRequiredText(t, []string{"required text absent from fixture PDF"})
	updated, err := service.ImportComparisonVisualEvidence(context.Background(), report.ReportPath, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Routes[0].Status != "failed" || updated.Routes[0].VisualStatus != "pass" {
		t.Errorf("Machine failure lost after AI review: %+v", updated.Routes[0])
	}
}

func TestTemplateComparisonRejectsReviewAgainstDifferentRules(t *testing.T) {
	report, evidence := comparisonReviewFixture(t)
	evidence.RuleBasis = "another rule set"
	if _, err := service.ImportComparisonVisualEvidence(context.Background(), report.ReportPath, evidence); err == nil {
		t.Error("Review against another rule set was accepted")
	}
}

func TestTemplateComparisonRejectsUnregisteredRendering(t *testing.T) {
	base, evidence := comparisonReviewFixture(t)
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: base.Source.Path, TemplatePath: base.Template.Path, OutputDir: filepath.Join(t.TempDir(), "unrendered")})
	if err != nil {
		t.Fatal(err)
	}
	evidence.DOCX, evidence.RuleBasis = report.Routes[0].DOCX, report.FrozenSHA256
	if _, err := service.ImportComparisonVisualEvidence(context.Background(), report.ReportPath, evidence); err == nil {
		t.Error("ImportComparisonVisualEvidence(unregistered PDF and PNGs) = nil error, want rejection even with fresh independent artifact hashes")
	}
}

func TestTemplateComparisonRejectsSubstitutedRenderedArtifacts(t *testing.T) {
	for _, target := range []string{"pdf", "page"} {
		t.Run(target, func(t *testing.T) {
			report, evidence := comparisonReviewFixture(t)
			artifact := &evidence.PDF
			if target == "page" {
				artifact = &evidence.Pages[0].PNG
			}
			data, err := os.ReadFile(artifact.Path)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), filepath.Base(artifact.Path))
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			*artifact = comparisonTestArtifact(t, path)
			if _, err := service.ImportComparisonVisualEvidence(context.Background(), report.ReportPath, evidence); err == nil {
				t.Errorf("ImportComparisonVisualEvidence(substituted %s) = nil error, want rejection even with valid format and matching content hash at another path", target)
			}
		})
	}
}

func TestTemplateComparisonRejectsIncompleteOrStalePageReview(t *testing.T) {
	for _, target := range []string{"missing page", "stale hash", "duplicate page"} {
		t.Run(target, func(t *testing.T) {
			report, evidence := comparisonReviewFixture(t)
			switch target {
			case "missing page":
				evidence.Pages = evidence.Pages[:1]
			case "stale hash":
				evidence.Pages[0].PNG.SHA256 = "stale"
			case "duplicate page":
				evidence.Pages[1] = evidence.Pages[0]
			}
			if _, err := service.ImportComparisonVisualEvidence(context.Background(), report.ReportPath, evidence); err == nil {
				t.Errorf("ImportComparisonVisualEvidence(%s) = nil error, want rejection of incomplete or stale registered page evidence", target)
			}
		})
	}
}

func TestTemplateComparisonSuccessfulRerenderReplacesOnlyRenderFailure(t *testing.T) {
	report, evidence := comparisonReviewFixture(t)
	failed, err := service.RenderTemplateComparison(context.Background(), report.ReportPath, renderverify.Options{Renderer: comparisonFailingRenderer{}}, "failing renderer")
	if err != nil {
		t.Fatal(err)
	}
	if failed.Routes[0].MachineRenderStatus != "failed" || failed.Routes[0].Failure == "" {
		t.Fatalf("RenderTemplateComparison(failing renderer).route = %+v, want recorded render failure", failed.Routes[0])
	}
	var paths []string
	for _, page := range evidence.Pages {
		paths = append(paths, page.PNG.Path)
	}
	updated, err := service.RenderTemplateComparison(context.Background(), report.ReportPath, renderverify.Options{Renderer: comparisonFixtureRenderer{PDFPath: evidence.PDF.Path}, Rasterizer: comparisonFixtureRasterizer{Paths: paths}, AllowBlankPage: map[int]bool{1: true, 2: true}}, "fixture renderer rerun")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range updated.Routes {
		if route.MachineRenderStatus != "passed" || route.Failure != "" || route.Status != "needs_review" || route.VisualStatus != "not_verified" || route.RenderedEvidence == nil {
			t.Errorf("RenderTemplateComparison(success after render failure).%s = %+v, want new bound render, cleared render failure and pending AI review", route.Route, route)
		}
	}
}

type comparisonFailingRenderer struct{}

func (comparisonFailingRenderer) RenderPDF(context.Context, string, string) (renderverify.PDFArtifact, error) {
	return renderverify.PDFArtifact{}, fmt.Errorf("render failed")
}

func comparisonReviewFixture(t *testing.T) (*service.TemplateComparisonReport, service.ComparisonVisualEvidence) {
	t.Helper()
	return comparisonReviewFixtureWithRequiredText(t, nil)
}

func comparisonReviewFixtureWithRequiredText(t *testing.T, required []string) (*service.TemplateComparisonReport, service.ComparisonVisualEvidence) {
	t.Helper()
	source, template := comparisonFixture(t)
	report, err := service.RunTemplateComparison(context.Background(), service.TemplateComparisonInput{SourcePath: source, TemplatePath: template, OutputDir: filepath.Join(t.TempDir(), "comparison")})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> /Contents 5 0 R >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> /Contents 5 0 R >>", "<< /Length 0 >>\nstream\n\nendstream"}
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	pdfPath := filepath.Join(dir, "final.pdf")
	if err := os.WriteFile(pdfPath, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var pngPaths []string
	for page := 1; page <= 2; page++ {
		path := filepath.Join(dir, fmt.Sprintf("page-%d.png", page))
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		pngPaths = append(pngPaths, path)
	}
	report, err = service.RenderTemplateComparison(context.Background(), report.ReportPath, renderverify.Options{Renderer: comparisonFixtureRenderer{PDFPath: pdfPath}, Rasterizer: comparisonFixtureRasterizer{Paths: pngPaths}, AllowBlankPage: map[int]bool{1: true, 2: true}, RequiredText: required}, "fixture renderer 1")
	if err != nil {
		t.Fatalf("RenderTemplateComparison(fixture) error = %v", err)
	}
	rendered := report.Routes[0].RenderedEvidence
	if rendered == nil {
		t.Fatalf("RenderTemplateComparison(fixture).RenderedEvidence = nil, want two registered PDF pages; route=%+v", report.Routes[0])
	}
	evidence := service.ComparisonVisualEvidence{Route: "inplace", DOCX: rendered.DOCX, PDF: rendered.PDF, Renderer: rendered.Renderer, Reviewer: "independent AI reviewer", ReviewKind: "independent_ai", RuleBasis: report.Frozen.SHA256, PageCount: rendered.PageCount}
	for _, page := range rendered.Pages {
		evidence.Pages = append(evidence.Pages, service.ComparisonPageReview{Page: page.Page, PNG: page.PNG, Status: "pass", Observations: "Independent fixture observation for this registered page."})
	}
	return report, evidence
}

type comparisonFixtureRenderer struct{ PDFPath string }

func (r comparisonFixtureRenderer) RenderPDF(_ context.Context, _ string, output string) (renderverify.PDFArtifact, error) {
	if err := os.MkdirAll(output, 0700); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	data, err := os.ReadFile(r.PDFPath)
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	path := filepath.Join(output, "fixture.pdf")
	if err := os.WriteFile(path, data, 0600); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	return renderverify.PDFArtifact{Path: path}, nil
}

type comparisonFixtureRasterizer struct{ Paths []string }

func (r comparisonFixtureRasterizer) RasterizePDF(_ context.Context, _ string, output string) ([]string, error) {
	if err := os.MkdirAll(output, 0700); err != nil {
		return nil, err
	}
	var paths []string
	for i, source := range r.Paths {
		data, err := os.ReadFile(source)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(output, fmt.Sprintf("page-%d.png", i+1))
		if err := os.WriteFile(path, data, 0600); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func comparisonTestArtifact(t *testing.T, path string) service.ComparisonArtifact {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return service.ComparisonArtifact{Path: path, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
}

type comparisonMutatingRenderer struct{}

func (comparisonMutatingRenderer) RenderPDF(_ context.Context, path, _ string) (renderverify.PDFArtifact, error) {
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return renderverify.PDFArtifact{}, err
	}
	doc, _ := pkg.Get("word/document.xml")
	if err := pkg.Set("word/document.xml", []byte(strings.ReplaceAll(string(doc), "学生正文不会被改写", "被渲染器改写"))); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	if err := pkg.Write(path); err != nil {
		return renderverify.PDFArtifact{}, err
	}
	return renderverify.PDFArtifact{}, fmt.Errorf("renderer changed its input")
}

func comparisonFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	source, template := filepath.Join(dir, "source.docx"), filepath.Join(dir, "template.docx")
	writeComparisonDOCX(t, source, `<w:p w14:paraId="00000001"><w:r><w:t>本科毕业论文</w:t></w:r></w:p><w:p w14:paraId="00000002"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter1"/><w:r><w:t>1 绪论</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p><w:p w14:paraId="00000003"><w:r><w:t>学生正文不会被改写。</w:t></w:r></w:p><w:p w14:paraId="00000004"><w:r><w:t>保留未知前后关系及空段。</w:t></w:r></w:p>`)
	writeComparisonDOCX(t, template, `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Arial" w:eastAsia="黑体"/><w:sz w:val="30"/></w:rPr><w:t>1 SCHOOL SAMPLE</w:t></w:r></w:p><w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>SCHOOL SAMPLE BODY。</w:t></w:r></w:p>`)
	return source, template
}

func writeComparisonDOCX(t *testing.T, path, body string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, content := range map[string]string{
		"[Content_Types].xml":          `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":                  `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":            `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + body + `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:bottom="1440" w:left="1440" w:right="1440"/></w:sectPr></w:body></w:document>`,
		"word/styles.xml":              `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`,
	} {
		e, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
