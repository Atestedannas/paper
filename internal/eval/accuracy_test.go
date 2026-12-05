// Package eval runs fixed, independently specified regression annotations through
// the production template -> role -> plan -> saved DOCX path, without an LLM.
package eval

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

type corpus struct {
	Version          string    `json:"version"`
	AnnotationStatus string    `json:"annotation_status"`
	Cases            []fixture `json:"cases"`
}

type fixture struct {
	ID          string                       `json:"id"`
	Template    string                       `json:"template"`
	Styles      string                       `json:"styles"`
	Input       string                       `json:"input"`
	InputStyles string                       `json:"input_styles,omitempty"`
	Nodes       []label                      `json:"nodes"`
	Rules       map[string]map[string]string `json:"rules"`
	Output      []property                   `json:"output"`
	Protected   []property                   `json:"protected_output"`
	Preserve    []string                     `json:"preserve_paragraphs"`
}

type label struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Apply *bool  `json:"apply,omitempty"`
}

type property struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	Path string `json:"path"`
	Want string `json:"want"`
}

type metric struct {
	Numerator   int      `json:"numerator"`
	Denominator int      `json:"denominator"`
	Percent     *float64 `json:"percent"`
}

func (m *metric) add(ok bool) {
	m.Denominator++
	if ok {
		m.Numerator++
	}
	value := 100 * float64(m.Numerator) / float64(m.Denominator)
	m.Percent = &value
}

type finding struct {
	Stage    string `json:"stage"`
	RuleID   string `json:"rule_id"`
	Role     string `json:"role"`
	Location string `json:"location"`
	Expected any    `json:"expected"`
	Actual   any    `json:"actual"`
	XMLPath  string `json:"xml_path"`
}

type report struct {
	DecisionQuality  decisionQuality  `json:"decision_quality"`
	CaseDiagnostics  []caseDiagnostic `json:"case_diagnostics"`
	Atomic           atomicReport     `json:"atomic_quality"`
	atomObservations map[atomKey]bool
	Version          string             `json:"corpus_version"`
	SHA              string             `json:"corpus_sha256"`
	AnnotationStatus string             `json:"annotation_status"`
	Cases            int                `json:"cases"`
	Roles            metric             `json:"role_accuracy"`
	Extraction       metric             `json:"rule_extraction_accuracy"`
	Repair           metric             `json:"repair_accuracy"`
	WrongChanges     metric             `json:"wrong_change_rate"`
	Coverage         metric             `json:"automatic_coverage"`
	Reviewed         int                `json:"reviewed"`
	PerRole          map[string]*metric `json:"per_role"`
	Findings         []finding          `json:"findings"`
}

type caseDiagnostic struct {
	ID               string             `json:"id"`
	RegressionPassed bool               `json:"regression_passed"`
	DocumentPassed   bool               `json:"document_passed"`
	ReviewNodes      []reviewDiagnostic `json:"review_nodes,omitempty"`
}

type reviewDiagnostic struct {
	NodeID       string                       `json:"node_id"`
	ExpectedAuto bool                         `json:"expected_auto"`
	PlanExists   bool                         `json:"plan_exists"`
	Plan         templateapply.FormatPlanItem `json:"plan"`
}

func (r *report) check(t *testing.T, ok bool, f finding) {
	t.Helper()
	if ok {
		return
	}
	r.Findings = append(r.Findings, f)
	t.Errorf("%s | %s | %s | %s | expected=%v | actual=%v | %s", f.Stage, f.RuleID, f.Role, f.Location, f.Expected, f.Actual, f.XMLPath)
}

// TestAccuracy keeps review/missing predictions in the annotated denominator.
// Output values are read with encoding/xml, not the effective-style resolver
// whose extraction is under test. Synthetic annotations are not human ground truth.
func TestAccuracy(t *testing.T) {
	data, err := os.ReadFile("testdata/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	var c corpus
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		t.Fatal(err)
	}
	if c.Version == "" || c.AnnotationStatus == "" || len(c.Cases) == 0 {
		t.Fatal("empty or unversioned corpus")
	}
	if err := validateAtomAnnotations(c); err != nil {
		t.Fatal(err)
	}
	r := report{Version: c.Version, AnnotationStatus: c.AnnotationStatus, PerRole: map[string]*metric{}, atomObservations: map[atomKey]bool{},
		DecisionQuality: decisionQuality{Scope: "frozen_execution_decisions_only_not_document_compliance"}}
	documentPassed := map[string]bool{}
	hash := sha256.New()
	hash.Write(data)
	files := map[string][]byte{}
	for _, tc := range c.Cases {
		for _, path := range []string{tc.Template, tc.Styles, tc.Input, "student-styles.xml"} {
			if _, exists := files[path]; exists {
				continue
			}
			if !filepath.IsLocal(path) {
				t.Fatalf("non-local fixture path %q", path)
			}
			content, err := os.ReadFile(filepath.Join("testdata", path))
			if err != nil {
				t.Fatal(err)
			} // Missing fixtures must fail, never skip.
			// Git may check out text fixtures with CRLF on Windows. The corpus
			// identity must not depend on the runner's checkout line endings.
			files[path] = bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
		}
		if tc.InputStyles != "" {
			if !filepath.IsLocal(tc.InputStyles) {
				t.Fatalf("non-local fixture path %q", tc.InputStyles)
			}
			files[tc.InputStyles] = bytes.ReplaceAll(readFile(t, filepath.Join("testdata", tc.InputStyles)), []byte("\r\n"), []byte("\n"))
		}
	}
	var names []string
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(hash, "%d:%s:%d:", len(name), name, len(files[name]))
		hash.Write(files[name])
	}
	r.SHA = fmt.Sprintf("%x", hash.Sum(nil))
	seen := map[string]bool{}
	for _, tc := range c.Cases {
		if tc.ID == "" || seen[tc.ID] {
			t.Fatalf("empty or duplicate case %q", tc.ID)
		}
		seen[tc.ID] = true
		reviewed := r.Reviewed
		r.CaseDiagnostics = append(r.CaseDiagnostics, caseDiagnostic{ID: tc.ID})
		passed := t.Run(tc.ID, func(t *testing.T) { runFixture(t, &r, tc, files) })
		documentPassed[tc.ID] = passed && r.Reviewed == reviewed
		diagnostic := &r.CaseDiagnostics[len(r.CaseDiagnostics)-1]
		diagnostic.RegressionPassed = passed
		diagnostic.DocumentPassed = documentPassed[tc.ID]
	}
	r.Atomic = summarizeAtoms(c, r.atomObservations, documentPassed)
	// Pin both identity and denominators. A removed fixture, fatal setup or a
	// newly skipped prediction must not silently improve the reported accuracy.
	var baseline struct {
		Version   string `json:"corpus_version"`
		SHA       string `json:"corpus_sha256"`
		Cases     int    `json:"cases"`
		Roles     int    `json:"role_annotations"`
		Rules     int    `json:"rule_annotations"`
		Repair    int    `json:"repair_annotations"`
		Protected int    `json:"protected_annotations"`
		Decisions int    `json:"decision_annotations"`
	}
	if err := json.Unmarshal(readFile(t, "testdata/baseline.json"), &baseline); err != nil {
		t.Fatal(err)
	}
	if r.Version != baseline.Version || r.SHA != baseline.SHA || r.Cases != baseline.Cases || r.Roles.Denominator != baseline.Roles || r.Extraction.Denominator != baseline.Rules || r.Repair.Denominator != baseline.Repair || r.WrongChanges.Denominator != baseline.Protected || r.Coverage.Denominator != baseline.Decisions {
		actual := fmt.Sprintf("version=%s sha=%s cases=%d roles=%d rules=%d repair=%d protected=%d decisions=%d", r.Version, r.SHA, r.Cases, r.Roles.Denominator, r.Extraction.Denominator, r.Repair.Denominator, r.WrongChanges.Denominator, r.Coverage.Denominator)
		r.check(t, false, finding{"corpus", "fixed_denominator", "", "corpus", baseline, actual, "testdata/baseline.json"})
	}
	encoded, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("accuracy report (engineering corpus, not production accuracy):\n%s", encoded)
	if path := os.Getenv("PAPER_EVAL_REPORT"); path != "" {
		if err := os.WriteFile(path, append(encoded, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func runFixture(t *testing.T, r *report, tc fixture, files map[string][]byte) {
	t.Helper()
	r.Cases++
	dir := t.TempDir()
	template := filepath.Join(dir, "template.docx")
	writeDOCX(t, template, files[tc.Template], files[tc.Styles])
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	for role, properties := range tc.Rules {
		if !documentrole.Valid(role) {
			t.Fatalf("annotation has invalid role %q", role)
		}
		rule, exists := profile.Styles[role]
		executable, blocked := templateprofile.ExecutableStyle(rule)
		for name, want := range properties {
			got := "<missing rule>"
			if exists {
				if strings.HasPrefix(name, "blocked.") {
					got = fmt.Sprint(slices.Contains(blocked, strings.TrimPrefix(name, "blocked.")))
				} else {
					value := reflect.ValueOf(executable).FieldByName(name)
					if !value.IsValid() {
						t.Fatalf("invalid rule annotation property %q", name)
					}
					got = fmt.Sprint(value.Interface())
				}
			}
			ok := got == want
			r.Extraction.add(ok)
			r.check(t, ok, finding{"extraction", "style." + role + "." + name, role, tc.ID, want, got, "template:word/document.xml + word/styles.xml"})
		}
	}
	input := filepath.Join(dir, "input.docx")
	inputStyles := tc.InputStyles
	if inputStyles == "" {
		inputStyles = "student-styles.xml"
	}
	writeDOCX(t, input, files[tc.Input], files[inputStyles])
	before := readParagraphs(t, input)
	assignments := classifyDOCX(t, input)
	byID := map[string]roleclassify.Assignment{}
	for _, a := range assignments {
		byID[a.NodeID] = a
	}
	plans := map[string]templateapply.FormatPlanItem{}
	for _, p := range templateapply.BuildRoleFormatPlan(profile, assignments) {
		plans[p.NodeID] = p
	}
	seen := map[string]bool{}
	for _, want := range tc.Nodes {
		if !documentrole.Valid(want.Role) || seen[want.ID] {
			t.Fatalf("invalid/duplicate annotation %#v", want)
		}
		seen[want.ID] = true
		got, found := byID["p:"+want.ID]
		ok := found && got.Role == want.Role
		r.Roles.add(ok)
		if r.PerRole[want.Role] == nil {
			r.PerRole[want.Role] = &metric{}
		}
		r.PerRole[want.Role].add(ok)
		r.check(t, ok, finding{"role", "role." + want.Role, want.Role, tc.ID + ":" + want.ID, want.Role, got.Role, "word/document.xml/p[@paraId='" + want.ID + "']"})
		if want.Apply != nil {
			plan, exists := plans["p:"+want.ID]
			auto := exists && plan.Apply && len(plan.ReviewProperties) == 0 && (plan.Flow == nil || !plan.Flow.ReviewRequired)
			decisionMatched := r.DecisionQuality.add(*want.Apply, auto, exists)
			r.Coverage.add(auto)
			if !auto {
				r.Reviewed++
				diagnostic := &r.CaseDiagnostics[len(r.CaseDiagnostics)-1]
				diagnostic.ReviewNodes = append(diagnostic.ReviewNodes, reviewDiagnostic{NodeID: "p:" + want.ID, ExpectedAuto: *want.Apply, PlanExists: exists, Plan: plan})
			}
			r.check(t, decisionMatched, finding{"decision", "plan." + want.Role, want.Role, tc.ID + ":" + want.ID, *want.Apply, auto, "word/document.xml"})
		}
	}
	output := filepath.Join(dir, "output.docx")
	copyFile(t, input, output)
	if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), output, profile, assignments); err != nil {
		t.Fatal(err)
	}
	after := readParagraphs(t, output)
	for _, p := range tc.Output {
		got := after[p.ID].Values[p.Path]
		ok := len(got) > 0
		for _, value := range got {
			ok = ok && value == p.Want
		}
		r.atomObservations[atomKey{tc.ID, p.ID, p.Path}] = ok
		r.Repair.add(ok)
		r.check(t, ok, finding{"repair", "style." + p.Role + "." + p.Path, p.Role, tc.ID + ":" + p.ID, p.Want, got, "word/document.xml/p[@paraId='" + p.ID + "']/" + p.Path})
	}
	for _, id := range tc.Preserve {
		old, exists := before[id]
		got, found := after[id]
		ok := exists && found && old.Raw == got.Raw
		r.WrongChanges.add(!ok)
		r.check(t, ok, finding{"preservation", "paragraph.unchanged", byID["p:"+id].Role, tc.ID + ":" + id, "original XML", "changed or missing", "word/document.xml/p[@paraId='" + id + "']"})
	}
	for _, p := range tc.Protected {
		old, got := before[p.ID].Values[p.Path], after[p.ID].Values[p.Path]
		if len(old) != 1 || old[0] != p.Want {
			t.Fatalf("invalid preservation annotation %s:%s %s: original=%v, annotated=%s", tc.ID, p.ID, p.Path, old, p.Want)
		}
		ok := slices.Equal(old, got)
		r.WrongChanges.add(!ok)
		r.check(t, ok, finding{"preservation", "property.unchanged", p.Role, tc.ID + ":" + p.ID, old, got, "word/document.xml/p[@paraId='" + p.ID + "']/" + p.Path})
	}
	// Compare every paragraph's literal text; this gate is independent of roles.
	for id, old := range before {
		got, found := after[id]
		ok := found && old.Text == got.Text
		r.WrongChanges.add(!ok)
		r.check(t, ok, finding{"preservation", "text.unchanged", "", tc.ID + ":" + id, old.Text, got.Text, "word/document.xml/p[@paraId='" + id + "']/text()"})
	}
	for _, part := range []string{"word/header1.xml", "word/footer1.xml", "word/_rels/document.xml.rels", "word/styles.xml"} {
		old, got := readPart(t, input, part), readPart(t, output, part)
		ok := bytes.Equal(old, got)
		r.WrongChanges.add(!ok)
		r.check(t, ok, finding{"preservation", "part.unchanged", "", tc.ID, fmt.Sprintf("%x", sha256.Sum256(old)), fmt.Sprintf("%x", sha256.Sum256(got)), part})
	}
	// Repeat from the original: reproducibility. Reparse the output and apply:
	// idempotence. Both include the whole package, not just document.xml.
	repeat := filepath.Join(dir, "repeat.docx")
	copyFile(t, input, repeat)
	if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), repeat, profile, classifyDOCX(t, repeat)); err != nil {
		t.Fatal(err)
	}
	first := readFile(t, output)
	r.check(t, bytes.Equal(first, readFile(t, repeat)), finding{"stability", "repeat_generation", "", tc.ID, "identical DOCX bytes", "different DOCX bytes", "package"})
	if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), output, profile, classifyDOCX(t, output)); err != nil {
		t.Fatal(err)
	}
	r.check(t, bytes.Equal(first, readFile(t, output)), finding{"stability", "second_repair", "", tc.ID, "identical DOCX bytes", "different DOCX bytes", "package"})
}

func classifyDOCX(t *testing.T, path string) []roleclassify.Assignment {
	t.Helper()
	ast, err := paperast.Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	return roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	if err := os.WriteFile(to, readFile(t, from), 0600); err != nil {
		t.Fatal(err)
	}
}

func readPart(t *testing.T, path, part string) []byte {
	t.Helper()
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	data, ok := pkg.Get(part)
	if !ok {
		t.Fatalf("%s missing %s", path, part)
	}
	return data
}

func writeDOCX(t *testing.T, path string, body, styles []byte) {
	t.Helper()
	const ns = ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	parts := map[string]string{
		"[Content_Types].xml":          `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/><Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/><Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`,
		"_rels/.rels":                  `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="doc" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":            `<w:document` + ns + `><w:body>` + string(body) + `<w:sectPr><w:headerReference w:type="default" r:id="h"/><w:footerReference w:type="default" r:id="f"/></w:sectPr></w:body></w:document>`,
		"word/styles.xml":              `<w:styles` + ns + `>` + string(styles) + `</w:styles>`,
		"word/header1.xml":             `<w:hdr` + ns + `><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>保留页眉</w:t></w:r></w:p></w:hdr>`,
		"word/footer1.xml":             `<w:ftr` + ns + `><w:p><w:fldSimple w:instr=" PAGE "><w:r><w:t>1</w:t></w:r></w:fldSimple></w:p></w:ftr>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/><Relationship Id="h" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/><Relationship Id="f" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/></Relationships>`,
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	var names []string
	for name := range parts {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, parts[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

type paragraph struct {
	Raw    string
	Text   string
	Values map[string][]string
}

func readParagraphs(t *testing.T, path string) map[string]paragraph {
	t.Helper()
	data := readPart(t, path, "word/document.xml")
	d := xml.NewDecoder(bytes.NewReader(data))
	result := map[string]paragraph{}
	var stack []string
	var current paragraph
	var id string
	var start int64
	for {
		offset := d.InputOffset()
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			stack = append(stack, token.Name.Local)
			if len(stack) == 3 && token.Name.Local == "p" {
				start = offset
				current = paragraph{Values: map[string][]string{}}
				id = ""
				for _, a := range token.Attr {
					if a.Name.Local == "paraId" {
						id = a.Value
					}
				}
			}
			if id != "" && len(stack) > 3 {
				key := strings.Join(stack[3:], "/")
				for _, a := range token.Attr {
					current.Values[key+"/@"+a.Name.Local] = append(current.Values[key+"/@"+a.Name.Local], a.Value)
				}
			}
		case xml.CharData:
			if id != "" && len(stack) > 3 && stack[len(stack)-1] == "t" {
				current.Text += string(token)
			}
		case xml.EndElement:
			if len(stack) == 3 && token.Name.Local == "p" && id != "" {
				current.Raw = string(data[start:d.InputOffset()])
				if _, exists := result[id]; exists {
					t.Fatalf("duplicate paragraph id %s", id)
				}
				result[id] = current
				id = ""
			}
			stack = stack[:len(stack)-1]
		}
	}
	return result
}
