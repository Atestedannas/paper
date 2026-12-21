package humanset

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestExportDevCalibrationRecordsExcludesHeldOut(t *testing.T) {
	dir := filepath.Join("testdata", "example")
	records, err := ExportDevCalibrationRecords(dir)
	if err != nil {
		t.Fatalf("ExportDevCalibrationRecords(example) failed: %v", err)
	}
	if len(records) == 0 {
		t.Fatal("expected non-empty dev calibration records")
	}
	for _, r := range records {
		if strings.Contains(r.DocID, "heldout") || r.DocID != "example-dev-01" {
			t.Fatalf("unexpected non-dev record exported: %#v", r)
		}
		if r.NodeID == "" || r.AnnotatedRole == "" || r.RoleGroup == "" || r.PredictedRole == "" {
			t.Fatalf("record has empty required field: %#v", r)
		}
	}
}

func TestExportHeldOutEvaluationRecordsExcludesDevAndStaysDisjoint(t *testing.T) {
	dir := filepath.Join("testdata", "example")
	devRecords, err := ExportDevCalibrationRecords(dir)
	if err != nil {
		t.Fatalf("ExportDevCalibrationRecords(example) failed: %v", err)
	}
	heldRecords, err := ExportHeldOutEvaluationRecords(dir)
	if err != nil {
		t.Fatalf("ExportHeldOutEvaluationRecords(example) failed: %v", err)
	}
	if len(heldRecords) == 0 {
		t.Fatal("expected non-empty heldout evaluation records")
	}
	devDocs := make(map[string]bool)
	for _, r := range devRecords {
		devDocs[r.DocID] = true
	}
	for _, r := range heldRecords {
		if devDocs[r.DocID] || r.DocID != "example-heldout-01" {
			t.Fatalf("unexpected non-heldout record exported: %#v", r)
		}
		if r.NodeID == "" || r.AnnotatedRole == "" || r.RoleGroup == "" || r.PredictedRole == "" {
			t.Fatalf("heldout record has empty required field: %#v", r)
		}
	}
}

func TestExportCalibrationData(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PAPER_HUMANSET_DIR"))
	if dir == "" {
		t.Skip("PAPER_HUMANSET_DIR not set")
	}
	summary, err := ValidateDataset(dir)
	if err != nil {
		t.Fatalf("ValidateDataset(%s) failed: %v", dir, err)
	}
	if summary.ExampleOnly {
		t.Fatalf("PAPER_HUMANSET_DIR must not point to example_not_counted dataset")
	}
	records, err := ExportDevCalibrationRecords(dir)
	if err != nil {
		t.Fatalf("ExportDevCalibrationRecords(%s) failed: %v", dir, err)
	}
	encoded, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	if outPath := strings.TrimSpace(os.Getenv("PAPER_CALIBRATION_EXPORT")); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outPath, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("exported %d dev calibration records to %s", len(records), outPath)
	} else {
		t.Logf("exported %d dev calibration records", len(records))
	}
}

func TestRolesEquivalentAbstractENTitle(t *testing.T) {
	if !RolesEquivalent("abstract_en", "abstract_en_title") {
		t.Fatal("RolesEquivalent(abstract_en, abstract_en_title) = false, want true")
	}
	if !RolesEquivalent("body", "body") {
		t.Fatal("RolesEquivalent(body, body) = false, want true")
	}
	if RolesEquivalent("abstract_en_title", "abstract_en") {
		t.Fatal("RolesEquivalent(abstract_en_title, abstract_en) should not swap reverse direction")
	}
	if RolesEquivalent("body", "abstract_body") {
		t.Fatal("RolesEquivalent(body, abstract_body) = true, want false")
	}
}

func TestExportDevCalibrationRecordsMatchesProductionBuildProfile(t *testing.T) {
	dir := t.TempDir()
	docDir := filepath.Join(dir, "docs", "cluster-dev-01")
	annDir := filepath.Join(dir, "annotations", "cluster-dev-01")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(annDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 构造 9 段小四宋体 + 1 段异常五号楷体的无样式范例模板：
	// 裸 Extract 会因样本分歧保留 body ReviewRequired=true（AutoApply=false）；
	// 生产级 Build + ApplyExemplarClusterAndPrecedence 通过 9/10 多数派裁决清零 ReviewRequired（AutoApply=true）。
	var bodyParas strings.Builder
	for i := 0; i < 9; i++ {
		bodyParas.WriteString(`<w:p><w:pPr><w:jc w:val="both"/><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="200" w:firstLine="480"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr><w:t>这是一段用于测试无样式范例论文多样本统计聚类的标准学术正文段落样本内容，长度超过二十个汉字。</w:t></w:r></w:p>`)
	}
	bodyParas.WriteString(`<w:p><w:pPr><w:jc w:val="left"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="楷体"/><w:sz w:val="21"/><w:szCs w:val="21"/></w:rPr><w:t>这是一段学长手误没有设置好字号和行距的个别异常正文段落，占比仅十分之一应当被多数派过滤。</w:t></w:r></w:p>`)

	tmplPath := filepath.Join(docDir, "template.docx")
	writeMinimalDocx(t, tmplPath, map[string]string{
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:b/><w:sz w:val="32"/><w:szCs w:val="32"/></w:rPr><w:t>1 绪论</w:t></w:r></w:p>` +
			bodyParas.String() +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1800" w:bottom="1440" w:left="1800"/></w:sectPr>` +
			`</w:body></w:document>`,
	})

	srcPath := filepath.Join(docDir, "source.docx")
	writeMinimalDocx(t, srcPath, map[string]string{
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>本文研究了学术论文模板格式提取与确定性自动排版方法，通过多样本聚类消除个别异常格式造成的复核阻塞问题，确保正文段落在受信任置信度下能够稳定自动执行。</w:t></w:r></w:p>` +
			`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1800" w:bottom="1440" w:left="1800"/></w:sectPr>` +
			`</w:body></w:document>`,
	})

	ast, err := paperast.Extract(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	var bodyNodeID, h1NodeID string
	for _, n := range ast.Nodes {
		if strings.TrimSpace(n.Text) == "1 绪论" {
			h1NodeID = n.NodeID
		} else if n.NodeType == "paragraph" && strings.TrimSpace(n.Text) != "" {
			bodyNodeID = n.NodeID
		}
	}
	if h1NodeID == "" || bodyNodeID == "" {
		t.Fatalf("failed to extract source node IDs: h1=%q body=%q", h1NodeID, bodyNodeID)
	}

	// 验证裸 Extract 在此模板上确实会对正文留有 ReviewRequired 阻塞（AutoApply=false），
	// 作为本回归测试的前置对照条件。
	rawProf, rawErr := templateprofile.Extract(tmplPath)
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
	if rawErr == nil && rawProf != nil {
		rawPlans := templateapply.BuildRoleFormatPlan(rawProf, assignments)
		for _, p := range rawPlans {
			if p.NodeID == bodyNodeID && p.Apply && len(p.ReviewProperties) == 0 && (p.Flow == nil || !p.Flow.ReviewRequired) {
				t.Fatalf("expected raw Extract to require review on conflicted body sample, got AutoApply=true")
			}
		}
	} else {
		// 若裸 Extract 直接因冲突报错也符合“必须依赖 Build 才能通过”的前提
		if _, err := templateprofile.Build(context.Background(), tmplPath, templateprofile.Options{}); err != nil {
			t.Fatalf("Build failed on clusterable template: %v", err)
		}
	}

	applyTrue := true
	makeAnn := func(annotator, role string) AnnotationFile {
		return AnnotationFile{
			SpecVersion: SpecVersion,
			DocID:       "cluster-dev-01",
			Annotator:   annotator,
			Role:        role,
			AnnotatedAt: "2026-12-15",
			Nodes: []NodeAnnotation{
				{NodeID: h1NodeID, Role: "heading_1", Apply: &applyTrue, EvidenceNote: "一级标题"},
				{NodeID: bodyNodeID, Role: "body", Apply: &applyTrue, EvidenceNote: "正文段落"},
			},
			Rules:        []RuleAnnotation{},
			Output:       []PropertyAnnotation{},
			Protected:    []PropertyAnnotation{},
			Page:         []PageAnnotation{},
			Table:        []TableAnnotation{},
			HeaderFooter: []HeaderFooterAnnotation{},
			TOC:          []TOCAnnotation{},
		}
	}
	writeJSONFile(t, filepath.Join(annDir, "annotator-a.json"), makeAnn("Alice", "annotator_a"))
	writeJSONFile(t, filepath.Join(annDir, "annotator-b.json"), makeAnn("Bob", "annotator_b"))
	writeJSONFile(t, filepath.Join(annDir, "adjudicated.json"), makeAnn("Carol", "adjudicator"))

	manifest := Manifest{
		Version:          "test-cluster-v1",
		SpecVersion:      SpecVersion,
		AnnotationStatus: StatusExampleNotCounted,
		Documents: []DocumentEntry{
			{
				DocID:         "cluster-dev-01",
				SchoolID:      "cluster-school",
				TemplateID:    "cluster-tmpl",
				Split:         SplitDev,
				SourceDOCX:    "docs/cluster-dev-01/source.docx",
				TemplateDOCX:  "docs/cluster-dev-01/template.docx",
				AnnotatorA:    "Alice",
				AnnotatorB:    "Bob",
				Adjudicator:   "Carol",
				AdjudicatedAt: "2026-12-15",
				Annotations: AnnotationPaths{
					AnnotatorA:  "annotations/cluster-dev-01/annotator-a.json",
					AnnotatorB:  "annotations/cluster-dev-01/annotator-b.json",
					Adjudicated: "annotations/cluster-dev-01/adjudicated.json",
				},
			},
		},
		HeldOutFilesSHA256: map[string]string{},
	}
	writeJSONFile(t, filepath.Join(dir, "manifest.json"), manifest)
	if _, err := FreezeManifestHashes(dir); err != nil {
		t.Fatal(err)
	}

	records, err := ExportDevCalibrationRecords(dir)
	if err != nil {
		t.Fatalf("ExportDevCalibrationRecords failed: %v", err)
	}
	var foundBody bool
	for _, r := range records {
		if r.NodeID == bodyNodeID {
			foundBody = true
			if !r.AutoApply {
				t.Fatalf("expected body AutoApply=true after production Build alignment, got false (review_reason=%q)", r.ReviewReason)
			}
		}
	}
	if !foundBody {
		t.Fatalf("body record %s missing from exported records", bodyNodeID)
	}
}

func TestExportDevCalibrationRecordsExemptsUnusedFontHAnsiOnlyWhenUnused(t *testing.T) {
	dir := t.TempDir()
	docDir := filepath.Join(dir, "docs", "hansi-dev-01")
	annDir := filepath.Join(dir, "annotations", "hansi-dev-01")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(annDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 模板中二级标题带有“仅靠 template_samples 产生 FontHAnsi 分歧（Calibri vs Arial）”但其它字段均一致的样本：
	// FontEastAsia=黑体, FontASCII=Times New Roman, FontSizeHalfPt=28 一致；FontHAnsi 冲突未解析。
	tmplPath := filepath.Join(docDir, "template.docx")
	writeMinimalDocx(t, tmplPath, map[string]string{
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:styles>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体" w:ascii="Times New Roman" w:hAnsi="Calibri"/><w:b/><w:sz w:val="32"/></w:rPr><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体" w:ascii="Times New Roman" w:hAnsi="Calibri"/><w:b/><w:sz w:val="28"/></w:rPr><w:t>1.1 café 研究</w:t></w:r></w:p>` +
			`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="黑体" w:ascii="Times New Roman" w:hAnsi="Arial"/><w:b/><w:sz w:val="28"/></w:rPr><w:t>1.2 café 目标</w:t></w:r></w:p>` +
			`<w:p><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>这是一段满足字数要求的标准学术正文段落样本内容，用于提供模板正文基线特征。</w:t></w:r></w:p>` +
			`</w:body></w:document>`,
	})

	srcPath := filepath.Join(docDir, "source.docx")
	writeMinimalDocx(t, srcPath, map[string]string{
		"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="a"><w:name w:val="Normal"/></w:style></w:styles>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>1.1 背景与意义</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>1.2 café 专题分析</w:t></w:r></w:p>` +
			`</w:body></w:document>`,
	})

	ast, err := paperast.Extract(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	var h1ID, pureH2ID, cafeH2ID string
	for _, n := range ast.Nodes {
		switch strings.TrimSpace(n.Text) {
		case "1 绪论":
			h1ID = n.NodeID
		case "1.1 背景与意义":
			pureH2ID = n.NodeID
		case "1.2 café 专题分析":
			cafeH2ID = n.NodeID
		}
	}
	if h1ID == "" || pureH2ID == "" || cafeH2ID == "" {
		t.Fatalf("missing extracted node IDs: h1=%q pure=%q cafe=%q", h1ID, pureH2ID, cafeH2ID)
	}

	applyTrue := true
	makeAnn := func(annotator, role string) AnnotationFile {
		return AnnotationFile{
			SpecVersion: SpecVersion,
			DocID:       "hansi-dev-01",
			Annotator:   annotator,
			Role:        role,
			AnnotatedAt: "2026-12-15",
			Nodes: []NodeAnnotation{
				{NodeID: h1ID, Role: "heading_1", Apply: &applyTrue, EvidenceNote: "一级标题"},
				{NodeID: pureH2ID, Role: "heading_2", Apply: &applyTrue, EvidenceNote: "纯中英数字二级标题"},
				{NodeID: cafeH2ID, Role: "heading_2", Apply: &applyTrue, EvidenceNote: "含High-ANSI字符二级标题"},
			},
			Rules:        []RuleAnnotation{},
			Output:       []PropertyAnnotation{},
			Protected:    []PropertyAnnotation{},
			Page:         []PageAnnotation{},
			Table:        []TableAnnotation{},
			HeaderFooter: []HeaderFooterAnnotation{},
			TOC:          []TOCAnnotation{},
		}
	}
	writeJSONFile(t, filepath.Join(annDir, "annotator-a.json"), makeAnn("Alice", "annotator_a"))
	writeJSONFile(t, filepath.Join(annDir, "annotator-b.json"), makeAnn("Bob", "annotator_b"))
	writeJSONFile(t, filepath.Join(annDir, "adjudicated.json"), makeAnn("Carol", "adjudicator"))

	manifest := Manifest{
		Version:          "test-hansi-v1",
		SpecVersion:      SpecVersion,
		AnnotationStatus: StatusExampleNotCounted,
		Documents: []DocumentEntry{
			{
				DocID:         "hansi-dev-01",
				SchoolID:      "hansi-school",
				TemplateID:    "hansi-tmpl",
				Split:         SplitDev,
				SourceDOCX:    "docs/hansi-dev-01/source.docx",
				TemplateDOCX:  "docs/hansi-dev-01/template.docx",
				AnnotatorA:    "Alice",
				AnnotatorB:    "Bob",
				Adjudicator:   "Carol",
				AdjudicatedAt: "2026-12-15",
				Annotations: AnnotationPaths{
					AnnotatorA:  "annotations/hansi-dev-01/annotator-a.json",
					AnnotatorB:  "annotations/hansi-dev-01/annotator-b.json",
					Adjudicated: "annotations/hansi-dev-01/adjudicated.json",
				},
			},
		},
		HeldOutFilesSHA256: map[string]string{},
	}
	writeJSONFile(t, filepath.Join(dir, "manifest.json"), manifest)
	if _, err := FreezeManifestHashes(dir); err != nil {
		t.Fatal(err)
	}

	records, err := ExportDevCalibrationRecords(dir)
	if err != nil {
		t.Fatalf("ExportDevCalibrationRecords failed: %v", err)
	}
	byID := map[string]CalibrationRecord{}
	for _, r := range records {
		byID[r.NodeID] = r
	}
	if !byID[pureH2ID].AutoApply {
		t.Fatalf("pure heading_2 should be AutoApply=true after unused FontHAnsi exemption, got %#v", byID[pureH2ID])
	}
	if byID[cafeH2ID].AutoApply {
		t.Fatalf("café heading_2 using high-ANSI must retain AutoApply=false, got %#v", byID[cafeH2ID])
	}
}

func writeMinimalDocx(t *testing.T, outPath string, entries map[string]string) {
	t.Helper()
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	defaultEntries := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/></Types>`,
		"_rels/.rels":          `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`,
	}
	for name, content := range defaultEntries {
		if _, exists := entries[name]; !exists {
			entries[name] = content
		}
	}
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
