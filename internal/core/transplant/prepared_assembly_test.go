package transplant

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templatecompile"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestAssemblePreparedPreservesMixedXMLAndEverySourcePart(t *testing.T) {
	source, prepared := preparedAssemblyFixture(t)
	blocks, err := ReadPreparedSourceBlocks(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 4 {
		t.Fatalf("ReadPreparedSourceBlocks(%q) blocks = %d, want 4", source, len(blocks))
	}
	out := filepath.Join(t.TempDir(), "out.docx")
	report, err := AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: out, Prepared: prepared, Bindings: []PreparedBinding{{SlotID: "cover", SourceIndexes: []int{0}}, {SlotID: "body", SourceIndexes: []int{1, 2, 3}}}, RepairContract: preparedNoRewriteContract()})
	if err != nil {
		t.Fatalf("AssemblePrepared(%q) error = %v, want nil", source, err)
	}
	before, err := ooxmlpkg.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	after, err := ooxmlpkg.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := after.Get("word/document.xml")
	position := 0
	for _, block := range blocks {
		offset := strings.Index(string(doc)[position:], block.XML)
		if offset < 0 {
			t.Errorf("AssemblePrepared(%q) missing original block %d, want identical ordered XML", source, block.Index)
			continue
		}
		position += offset + len(block.XML)
	}
	for _, name := range before.Names() {
		if name == "word/document.xml" {
			continue
		}
		want, _ := before.Get(name)
		got, _ := after.Get(name)
		if string(got) != string(want) {
			t.Errorf("AssemblePrepared(%q) part %q differs, want exact source bytes", source, name)
		}
	}
	if !strings.Contains(string(doc), `xmlns:custom="urn:source-only"`) || !strings.Contains(string(doc), `<w:sectPr><w:type w:val="continuous"/></w:sectPr>`) || strings.Contains(string(doc), "SCHOOL SAMPLE") {
		t.Errorf("AssemblePrepared(%q) document = %s, want original namespaces/terminal section and no template samples", source, doc)
	}
	if report.CoveredBlocks != 4 || len(report.StructureIssues) != 0 || report.OutputSHA == "" {
		t.Errorf("AssemblePrepared(%q) report = %#v, want all 4 blocks and no structure issues", source, report)
	}
}

func TestAssemblePreparedKeepsOriginalBodyContextForParagraphAnchors(t *testing.T) {
	source, prepared := preparedAssemblyFixture(t)
	pkg, err := ooxmlpkg.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := pkg.Get("word/document.xml")
	anchor := `<wp:anchor xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><wp:positionV relativeFrom="paragraph"><wp:posOffset>100</wp:posOffset></wp:positionV><custom:object r:id="rId4"/></wp:anchor>`
	raw = []byte(strings.Replace(string(raw), `<custom:object r:id="rId4"/>`, anchor, 1))
	if err := pkg.Set("word/document.xml", raw); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(source); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "assembled.docx")
	report, err := AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: output, Prepared: prepared, Bindings: []PreparedBinding{{SlotID: "cover", SourceIndexes: []int{0}}, {SlotID: "body", SourceIndexes: []int{1, 2, 3}}}, RepairContract: preparedNoRewriteContract()})
	if err != nil {
		t.Fatalf("AssemblePrepared(paragraph-relative anchor) error = %v, want nil", err)
	}
	assembled, err := ooxmlpkg.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	gotRaw, _ := assembled.Get("word/document.xml")
	wantDocument, err := templatecompile.SplitPreparedDocument(context.Background(), string(raw))
	if err != nil {
		t.Fatal(err)
	}
	gotDocument, err := templatecompile.SplitPreparedDocument(context.Background(), string(gotRaw))
	if err != nil {
		t.Fatal(err)
	}
	if len(gotDocument.Elements) != len(wantDocument.Elements) {
		t.Errorf("AssemblePrepared(paragraph-relative anchor) immediate body elements = %d, want original %d", len(gotDocument.Elements), len(wantDocument.Elements))
	} else {
		for i, want := range wantDocument.Elements {
			if got := gotDocument.Elements[i]; got != want {
				t.Errorf("AssemblePrepared(paragraph-relative anchor) immediate body element %d = %#v, want original %#v", i, got, want)
			}
		}
	}
	if strings.Contains(string(gotRaw), "paper-slot:") || strings.Count(string(gotRaw), `w:val="original"`) != 1 || !strings.Contains(string(gotRaw), anchor) {
		t.Errorf("AssemblePrepared(paragraph-relative anchor) document = %s, want no build-time slot containers and original SDT/anchor intact", gotRaw)
	}
	if len(report.Bindings) != 2 || report.CoveredBlocks != 4 {
		t.Errorf("AssemblePrepared(paragraph-relative anchor) mapping = %#v, want two retained bindings covering all four blocks", report)
	}
	if report.SlotPolicy != "build-time-slots-source-body-context-restored" || !strings.Contains(report.DependencyPolicy, "slots-build-time-only") {
		t.Errorf("AssemblePrepared(paragraph-relative anchor) policies = %q / %q, want transient slots and restored source body context", report.SlotPolicy, report.DependencyPolicy)
	}
}

func TestAssemblePreparedRejectsCoverageAndContractFailures(t *testing.T) {
	source, prepared := preparedAssemblyFixture(t)
	for _, tc := range []struct {
		name     string
		bindings []PreparedBinding
		contract *repaircontract.Contract
	}{
		{name: "missing", bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0, 1, 2}}}, contract: preparedNoRewriteContract()},
		{name: "duplicate", bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0, 1, 1, 2, 3}}}, contract: preparedNoRewriteContract()},
		{name: "reordered", bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{1, 0, 2, 3}}}, contract: preparedNoRewriteContract()},
		{name: "unknown_slot", bindings: []PreparedBinding{{SlotID: "other", SourceIndexes: []int{0, 1, 2, 3}}}, contract: preparedNoRewriteContract()},
		{name: "missing_contract", bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0, 1, 2, 3}}}},
		{name: "rewrite_allowed", bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0, 1, 2, 3}}}, contract: &repaircontract.Contract{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out.docx")
			_, err := AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: out, Prepared: prepared, Bindings: tc.bindings, RepairContract: tc.contract})
			if err == nil {
				t.Errorf("AssemblePrepared(%s) error = nil, want rejection", tc.name)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("AssemblePrepared(%s) output exists = %v, want no output", tc.name, err)
			}
		})
	}
}

func TestAssemblePreparedRejectsSkeletonWithUndeclaredContent(t *testing.T) {
	source, prepared := preparedAssemblyFixture(t)
	pkg, err := ooxmlpkg.Open(prepared.SkeletonPath)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	if err := pkg.Set("word/document.xml", []byte(strings.Replace(string(doc), "<w:body>", `<w:body><w:p><w:r><w:t>undeclared</w:t></w:r></w:p>`, 1))); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(prepared.SkeletonPath); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(prepared.SkeletonPath)
	if err != nil {
		t.Fatal(err)
	}
	prepared.SkeletonSHA = fmt.Sprintf("%x", sha256.Sum256(content))
	_, err = AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: filepath.Join(t.TempDir(), "out.docx"), Prepared: prepared, Bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0, 1, 2, 3}}}, RepairContract: preparedNoRewriteContract()})
	if err == nil {
		t.Errorf("AssemblePrepared(undeclared content) error = nil, want rejection even with updated SHA")
	}
}

func TestAssemblePreparedRejectsTamperedSkeletonAndIncompatibleSlot(t *testing.T) {
	t.Run("changed_hash", func(t *testing.T) {
		source, prepared := preparedAssemblyFixture(t)
		f, err := os.OpenFile(prepared.SkeletonPath, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("changed"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		_, err = AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: filepath.Join(t.TempDir(), "out.docx"), Prepared: prepared, Bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0, 1, 2, 3}}}, RepairContract: preparedNoRewriteContract()})
		if err == nil {
			t.Errorf("AssemblePrepared(changed skeleton hash) error = nil, want rejection")
		}
	})
	t.Run("incompatible_kind", func(t *testing.T) {
		source, prepared := preparedAssemblyFixture(t)
		prepared.Slots[1].AllowedKinds = []string{"p"}
		_, err := AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: filepath.Join(t.TempDir(), "out.docx"), Prepared: prepared, Bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0, 1, 2, 3}}}, RepairContract: preparedNoRewriteContract()})
		if err == nil {
			t.Errorf("AssemblePrepared(table in paragraph-only slot) error = nil, want rejection")
		}
	})
}

func TestAssemblePreparedRequiredSlotRejectsOnlyEmptyParagraphs(t *testing.T) {
	source, prepared := preparedAssemblyFixture(t)
	pkg, err := ooxmlpkg.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := pkg.Set("word/document.xml", []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/><w:sectPr/></w:body></w:document>`)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(source); err != nil {
		t.Fatal(err)
	}
	_, err = AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: filepath.Join(t.TempDir(), "out.docx"), Prepared: prepared, Bindings: []PreparedBinding{{SlotID: "body", SourceIndexes: []int{0}}}, RepairContract: preparedNoRewriteContract()})
	if err == nil {
		t.Errorf("AssemblePrepared(empty required body) error = nil, want rejection")
	}
}

func TestAssemblePreparedLocalCQIEPreservesProtectedSource(t *testing.T) {
	source := os.Getenv("PAPER_CQIE_POSITIVE_DOCX")
	template := os.Getenv("PAPER_CQIE_PREPARED_TEMPLATE")
	if source == "" || template == "" {
		t.Skip("set PAPER_CQIE_POSITIVE_DOCX and PAPER_CQIE_PREPARED_TEMPLATE to run the private source-preservation check")
	}
	dir := os.Getenv("PAPER_CQIE_PREPARED_EVIDENCE_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := templatecompile.PrepareSlotTemplate(context.Background(), template, dir, profile, []templatecompile.SlotSpec{{ID: "source_blocks", Required: true}})
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := ReadPreparedSourceBlocks(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	indexes := make([]int, len(blocks))
	for i := range indexes {
		indexes[i] = i
	}
	out := filepath.Join(dir, "cqie-preservation-assembly.docx")
	report, err := AssemblePrepared(context.Background(), PreparedAssemblyInput{SourcePath: source, OutputPath: out, Prepared: prepared, Bindings: []PreparedBinding{{SlotID: "source_blocks", SourceIndexes: indexes}}, RepairContract: preparedNoRewriteContract()})
	if err != nil {
		t.Fatalf("AssemblePrepared(local CQIE) error = %v, want nil", err)
	}
	before, err := repaircontract.CaptureStructure(source)
	if err != nil {
		t.Fatal(err)
	}
	after, err := repaircontract.CaptureStructure(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Bookmarks) == 0 || before.Drawings == 0 || len(before.Fields) == 0 {
		t.Fatalf("CQIE source protected structure = %#v, want actual bookmarks, drawings, and fields", before)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) > 0 {
		t.Errorf("AssemblePrepared(local CQIE) structure issues = %v, want none", issues)
	}
	outputBlocks, err := ReadPreparedSourceBlocks(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if len(outputBlocks) != len(blocks) {
		t.Fatalf("AssemblePrepared(local CQIE) immediate source blocks = %d, want original %d", len(outputBlocks), len(blocks))
	}
	for i, want := range blocks {
		if got := outputBlocks[i]; got != want {
			t.Errorf("AssemblePrepared(local CQIE) immediate block %d changed, want original kind, XML, and SHA256", i)
		}
	}
	outputPkg, err := ooxmlpkg.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := outputPkg.Get("word/document.xml")
	position := 0
	for _, block := range blocks {
		offset := strings.Index(string(doc)[position:], block.XML)
		if offset < 0 {
			t.Fatalf("AssemblePrepared(local CQIE) source block %d absent, want every raw block preserved", block.Index)
		}
		position += offset + len(block.XML)
	}
	evidence := struct {
		Report         *PreparedAssemblyReport `json:"report"`
		Source, Output repaircontract.StructureSnapshot
		Scope          string `json:"scope"`
	}{Report: report, Source: before, Output: after, Scope: "engineering preservation only; one source_blocks slot; no semantic mapping, template formatting, rendering, or independent page review"}
	content, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cqie-preservation-proof.json"), append(content, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("AssemblePrepared(local CQIE) preserved blocks=%d parts=%d sections=%d bookmarks=%d drawings=%d pictures=%d output_sha=%s", report.CoveredBlocks, report.PreservedParts, report.OutputSections, len(before.Bookmarks), before.Drawings, before.Pictures, report.OutputSHA)
}

func preparedNoRewriteContract() *repaircontract.Contract {
	return &repaircontract.Contract{Version: repaircontract.Version, Blocked: []repaircontract.BlockedAction{{Action: "visible_content_rewrite", Reason: "preserve source"}}}
}

func preparedAssemblyFixture(t *testing.T) (string, *templatecompile.PreparedTemplate) {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "source.docx")
	template := filepath.Join(dir, "template.docx")
	const ns = ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:custom="urn:source-only"`
	writeTestDocx(t, source, map[string]string{
		"word/document.xml":            `<w:document` + ns + `><w:body><w:p><w:bookmarkStart w:id="9" w:name="chapter"/><w:r><w:t>Chapter</w:t></w:r><w:bookmarkEnd w:id="9"/></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p><w:r><w:drawing><custom:object r:id="rId4"/></w:drawing><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> REF chapter </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p><w:sdt><w:sdtPr><w:tag w:val="original"/></w:sdtPr><w:sdtContent><w:p><w:r><w:t>Original SDT</w:t></w:r></w:p></w:sdtContent></w:sdt><w:sectPr><w:type w:val="continuous"/></w:sectPr></w:body></w:document>`,
		"word/styles.xml":              `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId4" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/></Relationships>`,
		"word/media/image1.png":        "original image bytes",
		"word/theme/theme1.xml":        "source theme bytes",
	})
	writeTestDocx(t, template, map[string]string{"word/document.xml": `<w:document` + ns + `><w:body><w:p><w:r><w:t>SCHOOL SAMPLE</w:t></w:r></w:p><w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`})
	content, err := os.ReadFile(template)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := templatecompile.PrepareSlotTemplate(context.Background(), template, dir, &templateprofile.Profile{TemplateSHA: fmt.Sprintf("%x", sha256.Sum256(content))}, []templatecompile.SlotSpec{{ID: "cover"}, {ID: "body", Required: true}})
	if err != nil {
		t.Fatal(err)
	}
	return source, prepared
}
