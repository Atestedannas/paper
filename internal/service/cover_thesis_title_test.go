package service

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/coveridentity"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func writeCoverTestPackage(t *testing.T, path, doc string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, body := range map[string]string{"word/document.xml": doc, "word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:cs="Times New Roman"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`, "word/header1.xml": `<w:hdr><w:p w14:paraId="AB000002"><w:r><w:t>输电系统建模与控制策略研究</w:t></w:r></w:p></w:hdr>`} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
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

func coverTestDocuments() (string, string) {
	p := func(id, text string) string {
		return `<w:p w14:paraId="` + id + `"><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:sz w:val="44"/><w:color w:val="FF0000"/></w:rPr><w:t>` + text + `</w:t></w:r></w:p>`
	}
	wrap := func(body string) string {
		return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + body + `</w:body></w:document>`
	}
	block := func(prefix string) string {
		return p(prefix+"000001", "本科生毕业设计（论文）") + p(prefix+"000002", "输电系统建模与控制策略研究") + p(prefix+"000003", "Research on Power Transmission Control") + p(prefix+"000004", "作者：某某")
	}
	source := wrap(block("AB") + `<w:tbl><w:tr><w:tc>` + block("AC") + `<w:tbl><w:tr><w:tc>` + p("AD000001", "内层作者表") + `</w:tc></w:tr></w:tbl></w:tc></w:tr></w:tbl>` + p("AE000001", "毕业设计（论文）原创性声明") + p("AE000002", "输电系统建模与控制策略研究"))
	template := wrap(p("BB000001", "本科生毕业设计（论文）") + `<w:p><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>论文题目：</w:t></w:r><w:r><w:rPr><w:sz w:val="30"/><w:b/></w:rPr><w:t>输电系统建模与控制策略研究</w:t></w:r></w:p><w:p><w:r><w:rPr><w:sz w:val="28"/></w:rPr><w:t>英文题目:</w:t></w:r><w:r><w:rPr><w:sz w:val="30"/><w:b/></w:rPr><w:t>Research on Power Transmission Control</w:t></w:r><w:r><w:rPr><w:b w:val="0"/></w:rPr><w:t> </w:t></w:r></w:p>`)
	return source, template
}

func TestCoverThesisTitleWriterIsRestrictedAndAudited(t *testing.T) {
	dir := t.TempDir()
	sourceXML, templateXML := coverTestDocuments()
	source, output, template := filepath.Join(dir, "source.docx"), filepath.Join(dir, "output.docx"), filepath.Join(dir, "template.docx")
	writeCoverTestPackage(t, source, sourceXML)
	writeCoverTestPackage(t, output, sourceXML)
	writeCoverTestPackage(t, template, templateXML)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := repairWorkflowCoverThesisTitles(output, source, profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 4 {
		t.Fatalf("cover plan=%d, want four titles", len(plan))
	}
	for _, item := range plan {
		if !item.Apply || !item.Changed || item.Expected.FontSizeHalfPt != "30" || !item.Expected.Bold {
			t.Errorf("cover plan item=%+v, want changed15pt/bold", item)
		}
	}
	pkg, err := ooxmlpkg.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := pkg.Get("word/document.xml")
	if err := templateapply.ValidateCoverTitleMutation(sourceXML, string(after), plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), `<w:color w:val="FF0000"/>`) {
		t.Error("title color outside authorized properties was removed")
	}
	audit := workflowRuleAudit{}
	appendCoverThesisTitleAudit(&audit, output, plan)
	if !audit.NeedsReview {
		t.Error("cover audit must retain underline/layout review")
	}
	changed, review := 0, 0
	for _, entry := range audit.Entries {
		if workflowTraceChanged(entry) {
			changed++
		}
		if entry.Verification == "review" {
			review++
		}
		if entry.Verification == "fail" {
			t.Errorf("valid cover audit failed: %+v", entry)
		}
	}
	if changed == 0 || review < 8 {
		t.Errorf("cover audit changed=%d review=%d, want observed text fixes and eight pending layout/underline records", changed, review)
	}
	first, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	again, err := repairWorkflowCoverThesisTitles(output, source, profile)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(output)
	if !bytes.Equal(first, second) {
		t.Error("idempotent cover pass rewrote package")
	}
	for _, item := range again {
		if item.Changed {
			t.Error("second cover pass reports a change")
		}
	}
	doc, err := coveridentity.Parse(string(after))
	if err != nil {
		t.Fatal(err)
	}
	target, err := coveridentity.Rebind(doc, plan[0].Target)
	if err != nil {
		t.Fatal(err)
	}
	damaged := strings.Replace(string(after), target.Raw, strings.Replace(target.Raw, `w:sz w:val="30"`, `w:sz w:val="28"`, 1), 1)
	pkg.Set("word/document.xml", []byte(damaged))
	if err := pkg.Write(output); err != nil {
		t.Fatal(err)
	}
	if err := templateapply.ValidateCoverThesisTitles(output, plan); err == nil {
		t.Error("per-run cover validator accepted a damaged size")
	}
	colorChange := strings.Replace(string(after), `w:color w:val="FF0000"`, `w:color w:val="000000"`, 2)
	if err := templateapply.ValidateCoverTitleMutation(sourceXML, colorChange, plan); err == nil {
		t.Error("cover mutation contract accepted unauthorized color change")
	}
}

func TestCoverThesisTitleTargetFailurePreservesOutput(t *testing.T) {
	dir := t.TempDir()
	sourceXML, templateXML := coverTestDocuments()
	source, output, template := filepath.Join(dir, "source.docx"), filepath.Join(dir, "output.docx"), filepath.Join(dir, "template.docx")
	writeCoverTestPackage(t, source, sourceXML)
	writeCoverTestPackage(t, output, strings.Replace(sourceXML, "输电系统建模与控制策略研究", "输电系统建模与控制策略分析", 1))
	writeCoverTestPackage(t, template, templateXML)
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(output)
	if _, err := repairWorkflowCoverThesisTitles(output, source, profile); err == nil {
		t.Error("changed source target unexpectedly accepted")
	}
	after, _ := os.ReadFile(output)
	if !bytes.Equal(before, after) {
		t.Error("failed cover transaction did not restore exact bytes")
	}
	if _, err := repairWorkflowCoverThesisTitles(source, source, profile); err == nil {
		t.Error("cover transaction accepted original source as output")
	}
}

func TestRealCoverThesisTitleFourNativeTargets(t *testing.T) {
	input, source, template, output := os.Getenv("PAPER_COVER_INPUT"), os.Getenv("PAPER_COVER_SOURCE"), os.Getenv("PAPER_COVER_TEMPLATE"), os.Getenv("PAPER_COVER_OUTPUT")
	if input == "" || source == "" || template == "" || output == "" {
		t.Skip("opt-in isolated real cover title repair")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, data, 0600); err != nil {
		t.Fatal(err)
	}
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := repairWorkflowCoverThesisTitles(output, source, profile)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"5C4DFC36": true, "6B6BB24A": true, "4DA76834": true, "2A5563D1": true}
	if len(plan) != 4 {
		t.Fatalf("real cover title plan=%d, want4 %+v", len(plan), plan)
	}
	for _, item := range plan {
		if !want[item.Target.ParaID] || !item.Apply || !item.Changed || item.Expected.FontSizeHalfPt != "30" || !item.Expected.Bold {
			t.Errorf("real cover item=%+v, want unique authorized native title15pt/bold", item)
		}
		delete(want, item.Target.ParaID)
	}
	if len(want) != 0 {
		t.Errorf("missing real title IDs=%v", want)
	}
	first, _ := os.ReadFile(output)
	again, err := repairWorkflowCoverThesisTitles(output, source, profile)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(output)
	if !bytes.Equal(first, second) {
		t.Error("real cover idempotence changed package bytes")
	}
	for _, item := range again {
		if item.Changed {
			t.Error("second real cover pass changed a title")
		}
	}
	audit := workflowRuleAudit{}
	appendCoverThesisTitleAudit(&audit, output, plan)
	if !audit.NeedsReview {
		t.Error("real cover audit lost pending layout/underline")
	}
	for _, entry := range audit.Entries {
		if entry.Verification == "fail" {
			t.Errorf("real cover saved-property audit: %+v", entry)
		}
	}
	report, err := json.MarshalIndent(map[string]any{"profile_version": profile.Version, "template_sha": profile.TemplateSHA, "plan": plan, "audit": audit, "production_accuracy_claim": false}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".cover-title.json", report, 0600); err != nil {
		t.Fatal(err)
	}
}
