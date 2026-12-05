package templateapply

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
)

const splitMathEquation = `<m:oMath><m:eqArr><m:eqArrPr><m:maxDist m:val="1"/></m:eqArrPr><m:e><m:r><m:t>x=1</m:t></m:r><m:r><m:t>#</m:t></m:r><m:d><m:e><m:r><m:t>2-2</m:t></m:r></m:e></m:d></m:e></m:eqArr></m:oMath>`
const splitMathPrefix = `<w:r><w:rPr><w:i/></w:rPr><w:t>为了确保系统稳定运行，正文中的变量</w:t></w:r><m:oMath><m:r><m:t>i</m:t></m:r></m:oMath><w:r><w:t>符合以下表达式：</w:t></w:r>`
const splitMathProperties = `<w:pPr><w:widowControl/><w:spacing w:line="360" w:lineRule="auto"/><w:ind w:firstLineChars="200"/><w:jc w:val="both"/></w:pPr>`

func splitMathFixture(paragraph string) string {
	return `<w:document xmlns:w="` + splitMathWordNS + `" xmlns:m="` + splitMathNS + `" xmlns:w14="` + splitMathIDNS + `"><w:body>` + paragraph + `</w:body></w:document>`
}

func splitMathRoles() []roleclassify.Assignment {
	return []roleclassify.Assignment{{NodeID: "p:ABC12345", Role: "body", Trusted: true, Evidence: []string{"ooxml:inline_math_body_prose"}}}
}

func TestNumberedMathSplitPreservesProseMathAndPackage(t *testing.T) {
	paragraph := `<w:p w14:paraId="ABC12345">` + splitMathProperties + splitMathPrefix + splitMathEquation + `</w:p>`
	document := splitMathFixture(paragraph)
	plan, err := PlanNumberedMathSplits(document, splitMathRoles())
	if err != nil || len(plan) != 1 {
		t.Fatalf("PlanNumberedMathSplits(numbered tail)=%+v,%v, want one/nil", plan, err)
	}
	again, err := PlanNumberedMathSplits(document, splitMathRoles())
	if err != nil || !reflect.DeepEqual(plan, again) {
		t.Errorf("PlanNumberedMathSplits(repeat)=%+v,%v, want deterministic %+v/nil", again, err, plan)
	}
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": document, "word/media/unrelated.dat": "protected media bytes"})
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := SplitTrailingNumberedMath(t.Context(), path, splitMathRoles())
	if err != nil || len(applied) != 1 || applied[0].FormulaNodeID != plan[0].FormulaNodeID {
		t.Fatalf("SplitTrailingNumberedMath(numbered tail)=%+v,%v, want planned one/nil", applied, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	prose := `<w:p w14:paraId="ABC12345">` + splitMathProperties + splitMathPrefix + `</w:p>`
	if !strings.Contains(got, prose) || !strings.Contains(got, `<m:oMathPara>`+splitMathEquation+`</m:oMathPara>`) || strings.Count(got, splitMathEquation) != 1 {
		t.Errorf("SplitTrailingNumberedMath(numbered tail)=%s, want untouched original prose and raw equation in separate display paragraph", got)
	}
	newParagraph := got[strings.Index(got, `<w:p xmlns:w=`):]
	newProperties := newParagraph[:strings.Index(newParagraph, `</w:pPr>`)]
	if strings.Contains(newProperties, `<w:jc`) || strings.Contains(newProperties, `<w:rPr>`) || !strings.Contains(newProperties, `<w:ind w:firstLine="0" w:firstLineChars="0"/>`) || !strings.Contains(newProperties, `<w:spacing w:line="360" w:lineRule="auto"/>`) {
		t.Errorf("SplitTrailingNumberedMath(formula properties)=%s, want independent paragraph without body alignment or fonts", newParagraph)
	}
	if err := ValidateNumberedMathSplits(path, applied); err != nil {
		t.Errorf("ValidateNumberedMathSplits(saved fixture)=%v, want nil", err)
	}
	after, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(numbered split)=%v, want no lost protected structures", issues)
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if data, ok := pkg.Get("word/media/unrelated.dat"); !ok || string(data) != "protected media bytes" {
		t.Errorf("SplitTrailingNumberedMath(unrelated part)=%q/%t, want protected media bytes/true", data, ok)
	}
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if applied, err := SplitTrailingNumberedMath(t.Context(), path, splitMathRoles()); err != nil || len(applied) != 0 {
		t.Errorf("SplitTrailingNumberedMath(second pass)=%v,%v, want empty/nil", applied, err)
	}
	second, err := os.ReadFile(path)
	if err != nil || string(second) != string(bytes) {
		t.Errorf("SplitTrailingNumberedMath(idempotent ZIP) changed=%t/%v, want false/nil", string(second) != string(bytes), err)
	}
}

func TestNumberedMathSplitRejectsUnsafeBoundaries(t *testing.T) {
	base := `<w:p w14:paraId="ABC12345">` + splitMathProperties + splitMathPrefix + splitMathEquation + `</w:p>`
	for _, tc := range []struct{ name, paragraph string }{
		{"true inline variable", strings.Replace(base, splitMathEquation, `<m:oMath><m:r><m:t>x</m:t></m:r></m:oMath>`, 1)},
		{"text after equation", strings.Replace(base, `</w:p>`, `<w:r><w:t>后文。</w:t></w:r></w:p>`, 1)},
		{"two equation rows", strings.Replace(base, `</m:eqArr>`, `<m:e><m:r><m:t>y=2</m:t></m:r></m:e></m:eqArr>`, 1)},
		{"unnumbered array", strings.Replace(base, `<m:t>#</m:t>`, `<m:t>+</m:t>`, 1)},
		{"ambiguous number", strings.Replace(base, `<m:t>2-2</m:t>`, `<m:t>appendix</m:t>`, 1)},
		{"bookmark before equation", strings.Replace(base, splitMathEquation, `<w:bookmarkStart w:id="1" w:name="eq"/>`+splitMathEquation+`<w:bookmarkEnd w:id="1"/>`, 1)},
		{"bookmark inside equation", strings.Replace(base, `<m:t>x=1</m:t>`, `<w:bookmarkStart w:id="1" w:name="eq"/><m:t>x=1</m:t>`, 1)},
		{"field around equation", strings.Replace(base, splitMathEquation, `<w:r><w:fldChar w:fldCharType="begin"/></w:r>`+splitMathEquation+`<w:r><w:fldChar w:fldCharType="end"/></w:r>`, 1)},
		{"revision", strings.Replace(base, splitMathEquation, `<w:ins>`+splitMathEquation+`</w:ins>`, 1)},
		{"foreign ancestor", `<w:sdt><w:sdtContent>` + base + `</w:sdtContent></w:sdt>`},
		{"table host", `<w:tbl><w:tr><w:tc>` + base + `</w:tc></w:tr></w:tbl>`},
		{"section boundary", strings.Replace(base, `<w:pPr>`, `<w:pPr><w:sectPr/>`, 1)},
		{"paragraph style", strings.Replace(base, `<w:pPr>`, `<w:pPr><w:pStyle w:val="body"/>`, 1)},
		{"paragraph run defaults", strings.Replace(base, `<w:pPr>`, `<w:pPr><w:rPr><w:b/></w:rPr>`, 1)},
		{"manual line break", strings.Replace(base, splitMathPrefix, splitMathPrefix+`<w:r><w:br/></w:r>`, 1)},
		{"opaque comment", strings.Replace(base, splitMathEquation, `<!-- ambiguous scope -->`+splitMathEquation, 1)},
		{"foreign math namespace", strings.Replace(base, `<m:oMath>`, `<m:oMath xmlns:m="urn:fake">`, 1)},
		{"duplicate ID", base + `<w:p w14:paraId="abc12345"><w:r><w:t>另一个段落</w:t></w:r></w:p>`},
		{"foreign identity", strings.Replace(base, `w14:paraId="ABC12345"`, `w14:paraId="ABC12345" w:paraId="ABC12345"`, 1)},
		{"cross paragraph bookmark", `<w:p><w:bookmarkStart w:id="1" w:name="range"/></w:p>` + base + `<w:p><w:bookmarkEnd w:id="1"/></w:p>`},
		{"cross paragraph field", `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r></w:p>` + base + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`},
		{"spacing before after", strings.Replace(base, `w:line="360"`, `w:line="360" w:before="120"`, 1)},
		{"local alias would be lost", strings.Replace(base, `<w:p `, `<w:p xmlns:local="urn:local" `, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := PlanNumberedMathSplits(splitMathFixture(tc.paragraph), splitMathRoles())
			if err != nil || len(plan) != 0 {
				t.Errorf("PlanNumberedMathSplits(%s)=%+v,%v, want empty/nil", tc.name, plan, err)
			}
		})
	}
}

func TestNumberedMathSplitAllocatesIDWithoutCollision(t *testing.T) {
	base := `<w:p w14:paraId="ABC12345">` + splitMathProperties + splitMathPrefix + splitMathEquation + `</w:p>`
	plan, err := PlanNumberedMathSplits(splitMathFixture(base), splitMathRoles())
	if err != nil || len(plan) != 1 {
		t.Fatalf("PlanNumberedMathSplits(initial ID)=%v,%v, want one/nil", plan, err)
	}
	occupied := strings.TrimPrefix(plan[0].FormulaNodeID, "p:")
	plan, err = PlanNumberedMathSplits(splitMathFixture(base+`<w:p w14:paraId="`+occupied+`"/>`), splitMathRoles())
	if err != nil || len(plan) != 1 || plan[0].FormulaNodeID == "p:"+occupied {
		t.Errorf("PlanNumberedMathSplits(occupied %s)=%v,%v, want different unique ID/nil", occupied, plan, err)
	}
	legacy := `<w:p w:paraId="` + strings.ToLower(occupied) + `"/>`
	plan, err = PlanNumberedMathSplits(splitMathFixture(base+legacy), splitMathRoles())
	if err != nil || len(plan) != 1 || strings.EqualFold(plan[0].FormulaNodeID, "p:"+occupied) {
		t.Errorf("PlanNumberedMathSplits(legacy occupied %s)=%v,%v, want different unique ID/nil", occupied, plan, err)
	}
}

func TestNumberedMathSplitPreservesExplicitPaginationConstraints(t *testing.T) {
	base := `<w:p w14:paraId="ABC12345">` + splitMathProperties + splitMathPrefix + splitMathEquation + `</w:p>`
	for _, property := range []string{"keepNext", "keepLines", "pageBreakBefore"} {
		for _, value := range []string{"", "true", "1", "on", "invalid", "False", "false", "0", "off"} {
			t.Run(property+"/"+value, func(t *testing.T) {
				attribute := ""
				if value != "" {
					attribute = ` w:val="` + value + `"`
				}
				paragraph := strings.Replace(base, `<w:pPr>`, `<w:pPr><w:`+property+attribute+`/>`, 1)
				plan, err := PlanNumberedMathSplits(splitMathFixture(paragraph), splitMathRoles())
				want := 0
				if value == "false" || value == "0" || value == "off" {
					want = 1
				}
				if err != nil || len(plan) != want {
					t.Errorf("PlanNumberedMathSplits(%s=%q)=%v,%v, want %d/nil", property, value, plan, err, want)
				}
			})
		}
	}
}

func TestNumberedMathSplitRequiresFrozenBodyAndHonorsCancel(t *testing.T) {
	document := splitMathFixture(`<w:p w14:paraId="ABC12345">` + splitMathProperties + splitMathPrefix + splitMathEquation + `</w:p>`)
	for _, roles := range [][]roleclassify.Assignment{nil, {{NodeID: "p:ABC12345", Role: "formula", Trusted: true}}, {{NodeID: "p:ABC12345", Role: "body", Evidence: []string{"ooxml:inline_math_body_prose"}}}} {
		if plan, err := PlanNumberedMathSplits(document, roles); err != nil || len(plan) != 0 {
			t.Errorf("PlanNumberedMathSplits(untrusted/non-body %v)=%v,%v, want empty/nil", roles, plan, err)
		}
	}
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": document})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if plan, err := SplitTrailingNumberedMath(ctx, path, splitMathRoles()); !errors.Is(err, context.Canceled) || len(plan) != 0 {
		t.Errorf("SplitTrailingNumberedMath(canceled)=%v,%v, want empty/context.Canceled", plan, err)
	}
	if got := readCQRWSTDocumentXML(t, path); got != document {
		t.Errorf("SplitTrailingNumberedMath(canceled) changed=%t, want false", got != document)
	}
}

func TestRealNumberedMathSplitCandidate(t *testing.T) {
	input, output := os.Getenv("PAPER_MIXED_MATH_INPUT"), os.Getenv("PAPER_MIXED_MATH_OUTPUT")
	if input == "" || output == "" {
		t.Skip("opt-in real mixed numbered-math candidate")
	}
	if filepath.Clean(input) == filepath.Clean(output) {
		t.Fatal("mixed numbered-math output must differ from input")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("real candidate output %s already exists or is unavailable: %v", output, err)
	}
	if err := os.WriteFile(output, data, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := paperast.Extract(input)
	if err != nil {
		t.Fatal(err)
	}
	structure, err := repaircontract.CaptureStructure(input)
	if err != nil {
		t.Fatal(err)
	}
	roles := roleclassify.Freeze(roleclassify.EnforceDocumentTree(before.Nodes))
	plan, err := SplitTrailingNumberedMath(t.Context(), output, roles)
	if err != nil || len(plan) != 2 || plan[0].BodyNodeID != "p:094C5555" || plan[1].BodyNodeID != "p:38D9121B" {
		t.Fatalf("SplitTrailingNumberedMath(real candidate)=%v,%v, want two known source paragraphs/nil", plan, err)
	}
	after, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(before, after); len(issues) != 0 {
		t.Errorf("ValidateVisibleContentPreserved(real split)=%v, want none", issues)
	}
	finalStructure, err := repaircontract.CaptureStructure(output)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(structure, finalStructure); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(real split)=%v, want none", issues)
	}
	if err := ValidateNumberedMathSplits(output, plan); err != nil {
		t.Errorf("ValidateNumberedMathSplits(real saved candidate)=%v, want nil", err)
	}
	if again, err := SplitTrailingNumberedMath(t.Context(), output, roles); err != nil || len(again) != 0 {
		t.Errorf("SplitTrailingNumberedMath(real second pass)=%v,%v, want empty/nil", again, err)
	}
	for _, split := range plan {
		found := false
		for _, node := range after.Nodes {
			if node.NodeID == split.FormulaNodeID {
				found = node.SemanticRole == "formula" && node.Text == split.FormulaText
			}
		}
		if !found {
			t.Errorf("Extract(real new formula %s) missing formula semantic/text, want exact original OMML content", split.FormulaNodeID)
		}
	}
	if t.Failed() {
		return
	}
	report, err := json.MarshalIndent(map[string]any{"input": input, "output": output, "splits": plan, "content_preservation": "passed", "structure_preservation": "passed", "idempotence": "passed", "visual_acceptance": "pending", "production_accuracy_claim": false}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+".split.json", report, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRealNumberedMathSplitPlanStability(t *testing.T) {
	input, savedReport := os.Getenv("PAPER_MIXED_MATH_INPUT"), os.Getenv("PAPER_MIXED_MATH_SAVED_REPORT")
	if input == "" || savedReport == "" {
		t.Skip("opt-in read-only real plan stability")
	}
	snapshot, err := paperast.Extract(input)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := ooxmlpkg.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("real plan input has no document.xml")
	}
	plan, err := PlanNumberedMathSplits(string(document), roleclassify.Freeze(roleclassify.EnforceDocumentTree(snapshot.Nodes)))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(savedReport)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Splits []NumberedMathSplit `json:"splits"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(plan) != 2 || len(saved.Splits) != 2 {
		t.Fatalf("PlanNumberedMathSplits(real stability) counts=%d/%d, want 2/2", len(plan), len(saved.Splits))
	}
	for i, item := range plan {
		old := saved.Splits[i]
		if item.BodyNodeID != old.BodyNodeID || item.FormulaNodeID != old.FormulaNodeID || item.MathSHA256 != old.MathSHA256 || item.FormulaText != old.FormulaText {
			t.Errorf("PlanNumberedMathSplits(real %s)=%+v, want unchanged saved %+v", item.BodyNodeID, item, old)
		}
	}
	t.Log("read-only real replay: the same two original paragraph IDs, new formula IDs, raw math hashes and formula texts remain planned")
}
