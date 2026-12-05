package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/service"
)

func TestTemplateComparisonReviewedRequirementsFreezeAndExecuteOneBoundDecision(t *testing.T) {
	input, pack := reviewedComparisonFixture(t)
	before := comparisonTestArtifact(t, input.SourcePath)
	report, err := service.RunTemplateComparison(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if got := reviewedComparisonParagraph(t, report.Routes[0].DOCX.Path, "00000005").PPr.Alignment.Value; got != "both" {
		t.Errorf("RunTemplateComparison(scoped heading).saved alignment = %q, want both", got)
	}
	frozen := readReviewedComparisonFrozen(t, report.Frozen.Path)
	if frozen.Profile.ReviewedRequirements == nil {
		t.Fatal("RunTemplateComparison(reviewed pack).frozen.profile.reviewed_requirements = nil, want bound approved requirements")
	}
	for name, style := range map[string]templateprofile.StyleRule{"profile": frozen.Profile.Styles["body"], "rules": frozen.Rules.Styles["body"]} {
		if style.FontSizeHalfPt != "24" || style.FontASCII != "Times New Roman" || !strings.HasPrefix(style.PropertyEvidence["FontASCII"].Source, "explicit_requirement:") {
			t.Errorf("RunTemplateComparison(reviewed body style).%s body = %+v, want school explicit TNR and size24 retained", name, style)
		}
	}
	localKey := ""
	for _, rule := range frozen.Profile.ReviewedRequirements.Rules {
		if rule.ID == "one-heading-alignment" {
			localKey = rule.RuleKey
		}
	}
	if !strings.HasPrefix(localKey, "reviewed:") {
		t.Fatalf("RunTemplateComparison(scoped heading).RuleKey = %q, want separate reviewed scope", localKey)
	}
	for name, style := range map[string]templateprofile.StyleRule{"profile": frozen.Profile.Styles[localKey], "rules": frozen.Rules.Styles[localKey]} {
		if style.Alignment != "both" || !strings.HasPrefix(style.PropertyEvidence["Alignment"].Source, "user_reviewed_requirement:") {
			t.Errorf("RunTemplateComparison(scoped heading).%s = %+v, want both from recorded user evidence", name, style)
		}
	}
	planFound := false
	for _, item := range frozen.Plan {
		if item.NodeID == "p:00000005" {
			planFound = true
			if item.Role != "heading_3" || item.RuleKey != localKey || !item.Apply {
				t.Errorf("RunTemplateComparison(scoped heading).plan = %+v, want executable matching frozen rule", item)
			}
		}
	}
	if !planFound {
		t.Error("RunTemplateComparison(scoped heading) has no plan for p:00000005")
	}
	route := report.Routes[0]
	if route.GenerationStatus != "generated" || !route.PreservationPassed || !route.RolePlanPassed {
		t.Errorf("RunTemplateComparison(reviewed).inplace = %+v, want generated and saved hard gates passing", route)
	}
	if got := reviewedComparisonParagraph(t, route.DOCX.Path, "00000006").PPr.Alignment.Value; got != "center" {
		t.Errorf("RunTemplateComparison(other heading).saved alignment = %q, want unchanged school sample center", got)
	}
	body := reviewedComparisonParagraph(t, route.DOCX.Path, "00000003")
	if len(body.Runs) != 1 || body.Runs[0].Props.Size.Value != "24" || body.Runs[0].Props.Fonts.ASCII != "Times New Roman" {
		t.Errorf("RunTemplateComparison(reviewed body style).saved runs = %+v, want school TNR/24", body.Runs)
	}
	for _, wanted := range []struct{ kind, path string }{{"user_reviewed_rule_pack", input.ReviewedRequirementsPath}, {"user_reviewed_reference", pack.ReferencePath}} {
		artifact, found := comparisonTestArtifact(t, wanted.path), false
		for _, source := range report.Sources {
			if source.Kind == wanted.kind && source.SHA256 == artifact.SHA256 && source.Path == artifact.Path {
				found = true
			}
		}
		if !found {
			t.Errorf("RunTemplateComparison().Sources = %+v, want %s with actual path/SHA", report.Sources, wanted.kind)
		}
	}
	if !strings.Contains(strings.Join(report.ReviewFacts, "\n"), "school_requirement_retained:body-style:FontASCII") {
		t.Errorf("RunTemplateComparison().ReviewFacts = %v, want protected school property recorded", report.ReviewFacts)
	}
	if after := comparisonTestArtifact(t, input.SourcePath); after.SHA256 != before.SHA256 {
		t.Errorf("RunTemplateComparison(reviewed).source SHA = %s, want original %s", after.SHA256, before.SHA256)
	}
}

func TestTemplateComparisonReviewedRequirementsAreOptIn(t *testing.T) {
	input, _ := reviewedComparisonFixture(t)
	input.ReviewedRequirementsPath = ""
	report, err := service.RunTemplateComparison(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	frozen := readReviewedComparisonFrozen(t, report.Frozen.Path)
	if frozen.Profile.ReviewedRequirements != nil || len(report.Sources) != 0 {
		t.Errorf("RunTemplateComparison(no reviewed pack) metadata = %+v, sources=%+v, want original flow", frozen.Profile.ReviewedRequirements, report.Sources)
	}
	if got := reviewedComparisonParagraph(t, report.Routes[0].DOCX.Path, "00000005").PPr.Alignment.Value; got != "center" {
		t.Errorf("RunTemplateComparison(no reviewed pack).heading alignment = %q, want original sample center", got)
	}
}

func TestTemplateComparisonReviewedRequirementsRejectChangedSourcesBeforeFreeze(t *testing.T) {
	for _, name := range []string{"school hash", "reference hash", "reference bytes", "pack declared hash", "malformed pack"} {
		t.Run(name, func(t *testing.T) {
			input, pack := reviewedComparisonFixture(t)
			before := comparisonTestArtifact(t, input.SourcePath)
			switch name {
			case "school hash":
				pack.SchoolTemplateSHA256 = strings.Repeat("e", 64)
			case "reference hash":
				pack.ReferenceSHA256 = strings.Repeat("e", 64)
			case "reference bytes":
				if err := os.WriteFile(pack.ReferencePath, []byte("changed approved reference"), 0600); err != nil {
					t.Fatal(err)
				}
			case "pack declared hash":
				input.Sources = []service.ComparisonSource{{Kind: "user_reviewed_rule_pack", Path: input.ReviewedRequirementsPath, SHA256: strings.Repeat("e", 64)}}
			}
			writeReviewedComparisonPack(t, input.ReviewedRequirementsPath, pack)
			if name == "malformed pack" {
				if err := os.WriteFile(input.ReviewedRequirementsPath, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := service.RunTemplateComparison(context.Background(), input); err == nil {
				t.Errorf("RunTemplateComparison(%s) error = nil, want changed approval inputs rejected", name)
			}
			if _, err := os.Stat(filepath.Join(input.OutputDir, "frozen-decisions.json")); !os.IsNotExist(err) {
				t.Errorf("RunTemplateComparison(%s) froze invalid reviewed inputs: %v", name, err)
			}
			if after := comparisonTestArtifact(t, input.SourcePath); after.SHA256 != before.SHA256 {
				t.Errorf("RunTemplateComparison(%s) changed student source", name)
			}
		})
	}
}

func TestTemplateComparisonReviewedScopeDoesNotFollowChangedText(t *testing.T) {
	input, _ := reviewedComparisonFixture(t)
	rewriteReviewedComparisonXML(t, input.SourcePath, "1.1.1 已审订条目", "1.1.1 已修改的学生条目")
	report, err := service.RunTemplateComparison(context.Background(), input)
	if err != nil {
		return
	} // An explicit stale-binding refusal is also safe.
	if got := reviewedComparisonParagraph(t, report.Routes[0].DOCX.Path, "00000005").PPr.Alignment.Value; got != "center" {
		t.Errorf("RunTemplateComparison(same ID, changed text).alignment = %q, want school center without stale local override", got)
	}
	frozen := readReviewedComparisonFrozen(t, report.Frozen.Path)
	for _, item := range frozen.Plan {
		if item.NodeID == "p:00000005" && strings.HasPrefix(item.RuleKey, "reviewed:") {
			t.Errorf("RunTemplateComparison(changed text).plan = %+v, want exact text binding protected", item)
		}
	}
}

func TestTemplateComparisonReviewedNativeTOCRequirement(t *testing.T) {
	for _, kind := range []string{"absent", "manual", "native"} {
		t.Run(kind, func(t *testing.T) {
			input, pack := reviewedComparisonFixture(t)
			pack.RequireNativeTOC = true
			if kind != "absent" {
				entry := `<w:r><w:t>1 绪论</w:t></w:r><w:r><w:tab/><w:t>1</w:t></w:r>`
				if kind == "native" {
					entry = `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \o "1-3" \h \z \u </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` + entry + `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
				}
				prefix := `<w:p w14:paraId="00000008"><w:r><w:t>目录</w:t></w:r></w:p><w:p w14:paraId="00000009"><w:pPr><w:pStyle w:val="TOC1"/></w:pPr>` + entry + `</w:p>`
				for _, path := range []string{input.SourcePath, pack.ReferencePath} {
					rewriteReviewedComparisonXML(t, path, `<w:p w14:paraId="00000002">`, prefix+`<w:p w14:paraId="00000002">`)
				}
				pack.ReferenceSHA256 = comparisonTestArtifact(t, pack.ReferencePath).SHA256
			}
			writeReviewedComparisonPack(t, input.ReviewedRequirementsPath, pack)
			report, err := service.RunTemplateComparison(context.Background(), input)
			if kind != "native" {
				if err == nil {
					t.Errorf("RunTemplateComparison(require native TOC, %s) error = nil, want absent/manual scope refused", kind)
				}
				return
			}
			if err != nil || report.Routes[0].GenerationStatus != "generated" {
				t.Errorf("RunTemplateComparison(native TOC) = %+v, %v, want executable reviewed experiment", report, err)
			}
		})
	}
}

func reviewedComparisonFixture(t *testing.T) (service.TemplateComparisonInput, *templateprofile.ReviewedRulePack) {
	t.Helper()
	dir := t.TempDir()
	source, school, reference := filepath.Join(dir, "source.docx"), filepath.Join(dir, "school.docx"), filepath.Join(dir, "reference.docx")
	body := `<w:p w14:paraId="00000001"><w:r><w:t>本科毕业论文</w:t></w:r></w:p><w:p w14:paraId="00000002"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p w14:paraId="00000003"><w:r><w:rPr><w:sz w:val="20"/></w:rPr><w:t>学生正文不会被改写，BODY这一段包含足够长的连续中文内容以明确属于正文。</w:t></w:r></w:p><w:p w14:paraId="00000004"><w:pPr><w:outlineLvl w:val="1"/></w:pPr><w:r><w:t>1.1 场景</w:t></w:r></w:p><w:p w14:paraId="00000005"><w:pPr><w:outlineLvl w:val="2"/><w:jc w:val="right"/></w:pPr><w:r><w:t>1.1.1 已审订条目</w:t></w:r></w:p><w:p w14:paraId="00000006"><w:pPr><w:outlineLvl w:val="2"/><w:jc w:val="right"/></w:pPr><w:r><w:t>1.1.2 未审订条目</w:t></w:r></w:p>`
	writeComparisonDOCX(t, source, body)
	writeComparisonDOCX(t, reference, strings.ReplaceAll(strings.ReplaceAll(body, `<w:sz w:val="20"/>`, `<w:rFonts w:ascii="Arial"/><w:sz w:val="40"/>`), `w:jc w:val="right"`, `w:jc w:val="both"`))
	writeComparisonDOCX(t, school, `<w:p><w:r><w:t>排版说明</w:t></w:r></w:p><w:p><w:r><w:t>正文采用小四号宋体，英文和数字字体为 Times New Roman。</w:t></w:r></w:p><w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>这是学校正文样例，仅展示排版内容，不应被复制到学生论文中。</w:t></w:r></w:p><w:p><w:pPr><w:outlineLvl w:val="1"/></w:pPr><w:r><w:t>1.1 研究背景</w:t></w:r></w:p><w:p><w:pPr><w:outlineLvl w:val="2"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Arial" w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>1.1.1 研究范围</w:t></w:r></w:p>`)
	schoolPackage, err := ooxmlpkg.Open(school)
	if err != nil {
		t.Fatal(err)
	}
	const styleXML = `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style><w:style w:type="paragraph" w:styleId="Heading3"><w:name w:val="heading 3"/><w:basedOn w:val="Normal"/><w:pPr><w:jc w:val="center"/><w:outlineLvl w:val="2"/></w:pPr><w:rPr><w:rFonts w:ascii="Arial" w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr></w:style></w:styles>`
	if err := schoolPackage.Set("word/styles.xml", []byte(styleXML)); err != nil {
		t.Fatal(err)
	}
	if err := schoolPackage.Write(school); err != nil {
		t.Fatal(err)
	}
	rewriteReviewedComparisonXML(t, school, `<w:outlineLvl w:val="2"/><w:jc w:val="center"/>`, `<w:pStyle w:val="Heading3"/><w:outlineLvl w:val="2"/><w:jc w:val="center"/>`)
	p, err := templateprofile.Extract(school)
	if err != nil {
		t.Fatal(err)
	}
	if rule := p.Styles["body"]; rule.FontSizeHalfPt != "24" || rule.FontASCII != "Times New Roman" || !strings.HasPrefix(rule.PropertyEvidence["FontSizeHalfPt"].Source, "explicit_requirement:") || !strings.HasPrefix(rule.PropertyEvidence["FontASCII"].Source, "explicit_requirement:") {
		t.Fatalf("fixture school body=%+v, want actual explicit size24 and Latin TNR", rule)
	}
	if rule, found := p.Styles["heading_3"]; !found || rule.Alignment != "center" || strings.HasPrefix(rule.PropertyEvidence["Alignment"].Source, "explicit_requirement:") {
		t.Fatalf("fixture school heading3=%+v, want sampled center without explicit instruction", rule)
	}
	pack := &templateprofile.ReviewedRulePack{Version: templateprofile.ReviewedRequirementsVersion, SchoolTemplateSHA256: comparisonTestArtifact(t, school).SHA256, ReferencePath: reference, ReferenceSHA256: comparisonTestArtifact(t, reference).SHA256, ApprovalPolicy: templateprofile.ReviewedApprovalPolicy,
		Rules: []templateprofile.ReviewedRule{
			{ID: "body-style", StyleKey: "body", Role: "body", Properties: map[string]json.RawMessage{"FontASCII": json.RawMessage(`"Arial"`)}, EvidencePaths: []string{"/w:document/w:body/w:p[3]/w:r/w:rPr"}},
			{ID: "one-heading-alignment", StyleKey: "heading_3", Role: "heading_3", NodeID: "p:00000005", TextSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("1.1.1 已审订条目"))), Properties: map[string]json.RawMessage{"Alignment": json.RawMessage(`"both"`)}, EvidencePaths: []string{"/w:document/w:body/w:p[5]/w:pPr/w:jc"}},
		}}
	path := filepath.Join(dir, "reviewed.json")
	writeReviewedComparisonPack(t, path, pack)
	return service.TemplateComparisonInput{SourcePath: source, TemplatePath: school, ReviewedRequirementsPath: path, OutputDir: filepath.Join(dir, "comparison")}, pack
}

func writeReviewedComparisonPack(t *testing.T, path string, pack *templateprofile.ReviewedRulePack) {
	t.Helper()
	raw, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func rewriteReviewedComparisonXML(t *testing.T, path, old, replacement string) {
	t.Helper()
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := pkg.Get("word/document.xml")
	if !ok || strings.Count(string(raw), old) != 1 {
		t.Fatalf("rewrite fixture %s target count not1", path)
	}
	if err := pkg.Set("word/document.xml", []byte(strings.Replace(string(raw), old, replacement, 1))); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(path); err != nil {
		t.Fatal(err)
	}
}

type reviewedComparisonFrozen struct {
	Profile *templateprofile.Profile       `json:"profile"`
	Rules   templatecontract.RuleSet       `json:"rules"`
	Plan    []templateapply.FormatPlanItem `json:"plan"`
}

func readReviewedComparisonFrozen(t *testing.T, path string) reviewedComparisonFrozen {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var frozen reviewedComparisonFrozen
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.Profile == nil {
		t.Fatal("RunTemplateComparison().frozen profile missing")
	}
	return frozen
}

type reviewedComparisonXMLValue struct {
	Value string `xml:"val,attr"`
}
type reviewedComparisonXMLParagraph struct {
	ID  string `xml:"paraId,attr"`
	PPr struct {
		Alignment reviewedComparisonXMLValue `xml:"jc"`
	} `xml:"pPr"`
	Runs []struct {
		Props struct {
			Size  reviewedComparisonXMLValue `xml:"sz"`
			Fonts struct {
				ASCII string `xml:"ascii,attr"`
			} `xml:"rFonts"`
		} `xml:"rPr"`
	} `xml:"r"`
}

func reviewedComparisonParagraph(t *testing.T, path, id string) reviewedComparisonXMLParagraph {
	t.Helper()
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := pkg.Get("word/document.xml")
	var doc struct {
		Body struct {
			Paragraphs []reviewedComparisonXMLParagraph `xml:"p"`
		} `xml:"body"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, p := range doc.Body.Paragraphs {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("RunTemplateComparison().saved paragraph %s not found", id)
	return reviewedComparisonXMLParagraph{}
}
