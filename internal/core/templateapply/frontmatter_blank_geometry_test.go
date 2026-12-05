package templateapply

import (
	"archive/zip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func frontmatterGeometryFixture(blank string, count int) string {
	return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
		`<w:p><w:r><w:t>学生毕业设计（论文）原创性声明</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>本文研究内容与公式、数据完整保留。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>作者（签字）：</w:t></w:r></w:p><w:p><w:r><w:t>年 月 日</w:t></w:r></w:p>` + strings.Repeat(blank, count) +
		`<w:p><w:pPr><w:pStyle w:val="Normal"/><w:rPr/><w:sectPr><w:headerReference w:type="default" r:id="rIdDeclaration"/><w:type w:val="nextPage"/><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:pPr><w:r><w:rPr/></w:r></w:p>` +
		`<w:p><w:pPr/></w:p><w:p><w:r><w:t>摘 要</w:t></w:r></w:p><w:p><w:r><w:t>摘要研究内容。</w:t></w:r></w:p><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:body></w:document>`
}

const frontmatterGeometryBlank = `<w:p><w:pPr><w:pStyle w:val="Normal"/><w:rPr><w:rFonts w:eastAsia="华文行楷"/></w:rPr></w:pPr><w:r><w:rPr/></w:r></w:p>`

func frontmatterGeometryPackage(t *testing.T, name, document, extraStyle string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".docx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(file)
	for name, content := range map[string]string{
		documentTarget:             document,
		"word/styles.xml":          `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="Normal"><w:name w:val="Normal"/>` + extraStyle + `</w:style></w:styles>`,
		"word/media/preserved.bin": "unaltered object bytes",
	} {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func frontmatterGeometrySHA(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func frontmatterGeometrySpec(t *testing.T, source, candidate string) FrontmatterBlankGeometrySpec {
	t.Helper()
	return FrontmatterBlankGeometrySpec{SourcePath: source, SourceSHA256: frontmatterGeometrySHA(t, source), DocumentSHA256: frontmatterGeometrySHA(t, candidate), Authority: "user_requested_layout_quality"}
}

func TestApplyFrontmatterBlankGeometryPreservesSourceAndPackage(t *testing.T) {
	document := frontmatterGeometryFixture(frontmatterGeometryBlank, 3)
	source := frontmatterGeometryPackage(t, "student", document, "")
	candidate := frontmatterGeometryPackage(t, "candidate", strings.Replace(document, "rIdDeclaration", "rIdRemapped", 1), "")
	spec := frontmatterGeometrySpec(t, source, candidate)
	before, err := ooxmlpkg.Open(candidate)
	if err != nil {
		t.Fatal(err)
	}
	originalXML, _ := before.Get(documentTarget)
	originalParts := map[string]string{}
	for _, name := range before.Names() {
		content, _ := before.Get(name)
		originalParts[name] = string(content)
	}
	changed, err := ApplyFrontmatterBlankGeometry(candidate, spec)
	if err != nil || changed != 4 {
		t.Fatalf("ApplyFrontmatterBlankGeometry(declaration with 3 blank tails) = %d, %v, want 4, nil", changed, err)
	}
	after, err := ooxmlpkg.Open(candidate)
	if err != nil {
		t.Fatal(err)
	}
	updatedXML, _ := after.Get(documentTarget)
	if strings.Count(string(updatedXML), `w:line="20"`) != 4 || stripParagraphSpacing(string(updatedXML)) != string(originalXML) {
		t.Error("ApplyFrontmatterBlankGeometry(declaration tail) changed content, paragraph count or section bytes; want only 4 inserted spacing properties")
	}
	for name, old := range originalParts {
		if name == documentTarget {
			continue
		}
		next, _ := after.Get(name)
		if old != string(next) {
			t.Errorf("ApplyFrontmatterBlankGeometry(package member %s) = modified, want original bytes", name)
		}
	}
	if got := frontmatterGeometrySHA(t, source); got != spec.SourceSHA256 {
		t.Errorf("ApplyFrontmatterBlankGeometry(student source) SHA = %s, want %s", got, spec.SourceSHA256)
	}
	spec.DocumentSHA256 = frontmatterGeometrySHA(t, candidate)
	if count, err := ApplyFrontmatterBlankGeometry(candidate, spec); err != nil || count != 0 {
		t.Errorf("ApplyFrontmatterBlankGeometry(already compressed) = %d, %v, want 0, nil", count, err)
	}
}

func TestApplyFrontmatterBlankGeometryRefusesUnsafeOrUnboundInputs(t *testing.T) {
	base := frontmatterGeometryFixture(frontmatterGeometryBlank, 3)
	for _, tc := range []struct {
		name, replace, with, style, authority string
		stale, staleSource, requireError      bool
	}{
		{name: "text in tail", replace: `<w:r><w:rPr/></w:r>`, with: `<w:r><w:t>保留句子</w:t></w:r>`},
		{name: "field", replace: `<w:r><w:rPr/></w:r>`, with: `<w:r><w:fldChar w:fldCharType="begin"/></w:r>`},
		{name: "tab", replace: `<w:r><w:rPr/></w:r>`, with: `<w:r><w:tab/></w:r>`},
		{name: "drawing", replace: `<w:r><w:rPr/></w:r>`, with: `<w:r><w:drawing/></w:r>`},
		{name: "signature underline", replace: `<w:r><w:rPr/></w:r>`, with: `<w:r><w:rPr><w:u w:val="single"/></w:rPr></w:r>`},
		{name: "bookmark", replace: `<w:r><w:rPr/></w:r>`, with: `<w:bookmarkStart w:id="1"/><w:bookmarkEnd w:id="1"/>`},
		{name: "inherited underline", style: `<w:rPr><w:u w:val="single"/></w:rPr>`, requireError: true},
		{name: "authority", authority: "school_rule_invented", requireError: true},
		{name: "changed candidate hash", stale: true, requireError: true},
		{name: "changed source hash", staleSource: true, requireError: true},
		{name: "student content mismatch", replace: "本文研究内容与公式、数据完整保留。", with: "被改写的研究内容。", requireError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := frontmatterGeometryPackage(t, "source", base, tc.style)
			candidateXML := base
			if tc.replace != "" {
				candidateXML = strings.ReplaceAll(base, tc.replace, tc.with)
			}
			candidate := frontmatterGeometryPackage(t, "candidate", candidateXML, tc.style)
			spec := frontmatterGeometrySpec(t, source, candidate)
			if tc.authority != "" {
				spec.Authority = tc.authority
			}
			if tc.stale {
				spec.DocumentSHA256 = strings.Repeat("0", 64)
			}
			if tc.staleSource {
				spec.SourceSHA256 = strings.Repeat("0", 64)
			}
			before := frontmatterGeometrySHA(t, candidate)
			count, err := ApplyFrontmatterBlankGeometry(candidate, spec)
			if count != 0 || (tc.requireError && err == nil) {
				t.Errorf("ApplyFrontmatterBlankGeometry(%s) = %d, %v, want refusal/0", tc.name, count, err)
			}
			if got := frontmatterGeometrySHA(t, candidate); got != before {
				t.Errorf("ApplyFrontmatterBlankGeometry(%s) SHA = %s, want unchanged %s", tc.name, got, before)
			}
		})
	}
}

func TestApplyFrontmatterBlankGeometryPreservesExistingParagraphGaps(t *testing.T) {
	blank := strings.Replace(frontmatterGeometryBlank, `<w:rPr>`, `<w:spacing w:before="240" w:after="80" w:line="480" w:lineRule="auto"/><w:rPr>`, 1)
	document := frontmatterGeometryFixture(blank, 3)
	source := frontmatterGeometryPackage(t, "source", document, "")
	candidate := frontmatterGeometryPackage(t, "candidate", document, "")
	count, err := ApplyFrontmatterBlankGeometry(candidate, frontmatterGeometrySpec(t, source, candidate))
	if err != nil || count != 4 {
		t.Fatalf("ApplyFrontmatterBlankGeometry(existing before/after gaps) = %d, %v, want 4, nil", count, err)
	}
	pkg, err := ooxmlpkg.Open(candidate)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := pkg.Get(documentTarget)
	if strings.Count(string(data), `w:before="240"`) != 3 || strings.Count(string(data), `w:after="80"`) != 3 || stripParagraphSpacing(string(data)) != stripParagraphSpacing(document) {
		t.Error("ApplyFrontmatterBlankGeometry(existing paragraph gaps) = changed gaps or other bytes, want only line/lineRule changed")
	}
}

func TestApplyFrontmatterBlankGeometryAbstainsWithoutExcessOrUniqueScope(t *testing.T) {
	base := frontmatterGeometryFixture(frontmatterGeometryBlank, 3)
	for _, document := range []string{
		frontmatterGeometryFixture(frontmatterGeometryBlank, 1),
		strings.Replace(base, "原创性声明", "普通封面标题", 1),
		strings.Replace(base, "摘 要", "研究正文", 1),
		strings.Replace(base, "摘 要", "摘要</w:t></w:r></w:p><w:p><w:r><w:t>摘要", 1),
		strings.ReplaceAll(base, `w:val="nextPage"`, `w:val="oddPage"`),
	} {
		source := frontmatterGeometryPackage(t, "source", document, "")
		candidate := frontmatterGeometryPackage(t, "candidate", document, "")
		spec := frontmatterGeometrySpec(t, source, candidate)
		count, err := ApplyFrontmatterBlankGeometry(candidate, spec)
		if count != 0 || err != nil || frontmatterGeometrySHA(t, candidate) != spec.DocumentSHA256 {
			t.Errorf("ApplyFrontmatterBlankGeometry(unsupported scope) = %d, %v, want unchanged/0, nil", count, err)
		}
	}
}

func TestApplyFrontmatterBlankGeometryRealStudentSource(t *testing.T) {
	source := os.Getenv("PAPER_FRONTMATTER_SOURCE")
	candidate := os.Getenv("PAPER_FRONTMATTER_CANDIDATE")
	if source == "" || candidate == "" {
		t.Skip("set PAPER_FRONTMATTER_SOURCE and PAPER_FRONTMATTER_CANDIDATE to opt into actual-source regression")
	}
	data, err := os.ReadFile(candidate)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "candidate-copy.docx")
	if err := os.WriteFile(copyPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	spec := frontmatterGeometrySpec(t, source, copyPath)
	count, err := ApplyFrontmatterBlankGeometry(copyPath, spec)
	if err != nil || count < 3 {
		t.Fatalf("ApplyFrontmatterBlankGeometry(actual student source) = %d, %v, want >=3, nil", count, err)
	}
	if frontmatterGeometrySHA(t, source) != spec.SourceSHA256 {
		t.Error("ApplyFrontmatterBlankGeometry(actual student source) = source changed, want original SHA")
	}
	t.Logf("source-bound geometry changed %d existing empty paragraphs; no PDF acceptance inferred", count)
}
