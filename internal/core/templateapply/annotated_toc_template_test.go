package templateapply

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestAnnotatedTOCLevelRequirementsReachSavedDOCX(t *testing.T) {
	profile := annotatedTOCTemplateProfile(t)
	target := func(id, title string) string {
		return `<w:p w14:paraId="` + id + `"><w:pPr><w:jc w:val="left"/><w:ind w:left="120" w:firstLineChars="50"/><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:hyperlink w:anchor="chapter"><w:r><w:rPr><w:rFonts w:eastAsia="楷体" w:ascii="Arial"/><w:sz w:val="28"/><w:b/></w:rPr><w:t>` + title + `</w:t></w:r></w:hyperlink><w:r><w:tab/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGEREF chapter </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>3</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	}
	path := writeCQRWSTDocx(t, target("ABC102", "1.1 二级目录")+target("ABC103", "1.1.1 三级目录"))
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:ABC102", Role: "toc_entry", LogicalLevel: 2, Text: "1.1 二级目录3", Trusted: true, Index: 0},
		{NodeID: "p:ABC103", Role: "toc_entry", LogicalLevel: 3, Text: "1.1.1 三级目录3", Trusted: true, Index: 1},
	}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 2 {
		t.Fatalf("ApplyRoleFormatPlan(annotated TOC levels) changed/error = %d/%v, want 2/nil", n, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(annotated TOC saved) issues/error = %+v/%v, want none/nil", issues, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, token := range []string{`w:firstLineChars="200"`, `w:firstLineChars="400"`, `w:eastAsia="宋体"`, `<w:sz w:val="24"/>`, `w:ascii="Arial"`, `<w:b/>`, `<w:jc w:val="left"/>`, `w:left="120"`, `w:line="400"`, `<w:instrText> PAGEREF chapter </w:instrText>`, `<w:hyperlink w:anchor="chapter">`} {
		if !strings.Contains(got, token) {
			t.Errorf("ApplyRoleFormatPlan(annotated TOC saved) missing %s, want explicit rules applied with unrelated formatting/fields preserved", token)
		}
	}
	if strings.Contains(got, "Calibri") || strings.Contains(got, `w:line="540"`) {
		t.Error("ApplyRoleFormatPlan(annotated TOC saved) promoted template defaults, want only explicit properties")
	}
	after, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(annotated TOC saved) = %+v, want unchanged", issues)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(annotated TOC saved) changed/error = %d/%v, want 0/nil", n, err)
	}
}

func annotatedTOCTemplateProfile(t *testing.T) *templateprofile.Profile {
	t.Helper()
	entry := func(title, indent string) string {
		return `<w:p><w:pPr><w:pStyle w:val="1"/>` + indent + `</w:pPr><w:r><w:t>` + title + `</w:t></w:r><w:r><w:tab/><w:t>.. 3</w:t></w:r></w:p>`
	}
	template := writeCQRWSTDocxWithEntries(t, `<w:p><w:r><w:t>目录</w:t></w:r></w:p>`+entry("一、 ********（黑体小4，顶格）", "")+entry("（一） ********（宋体小4，缩进两格）", `<w:ind w:firstLineChars="100" w:firstLine="240"/>`)+entry("1. ********（宋体小4，缩进4格）", `<w:ind w:firstLineChars="200" w:firstLine="480"/>`), map[string]string{
		"word/styles.xml": `<w:styles><w:style w:type="paragraph" w:styleId="1"><w:name w:val="toc 1"/><w:pPr><w:jc w:val="right"/><w:spacing w:line="540" w:lineRule="exact"/></w:pPr><w:rPr><w:rFonts w:eastAsia="微软雅黑" w:ascii="Calibri"/><w:sz w:val="32"/><w:b/><w:i/></w:rPr></w:style></w:styles>`,
	})
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatalf("Extract(annotated TOC execution fixture) error = %v, want nil", err)
	}
	profile = templatecontract.ExecutionProfile(profile, templatecontract.Build(profile))
	return profile
}

func TestAnnotatedTOCBasePreservesLatinRomanPagesAndUnspecifiedProperties(t *testing.T) {
	profile := annotatedTOCTemplateProfile(t)
	font := `<w:rPr><w:rFonts w:eastAsia="楷体" w:ascii="Times New Roman" w:hAnsi="Times New Roman" w:asciiTheme="minorHAnsi" w:hAnsiTheme="minorHAnsi"/><w:sz w:val="24"/><w:b w:val="false"/><w:i w:val="false"/></w:rPr>`
	paragraph := func(id, title, page string) string {
		return `<w:p w14:paraId="` + id + `"><w:pPr><w:jc w:val="left"/><w:spacing w:line="360" w:lineRule="auto"/></w:pPr><w:hyperlink w:anchor="target"><w:r>` + font + `<w:t>` + title + `</w:t></w:r></w:hyperlink><w:r>` + font + `<w:tab/></w:r><w:r>` + font + `<w:fldChar w:fldCharType="begin"/></w:r><w:r>` + font + `<w:instrText> PAGEREF target </w:instrText></w:r><w:r>` + font + `<w:fldChar w:fldCharType="separate"/></w:r><w:r>` + font + `<w:t>` + page + `</w:t></w:r><w:r>` + font + `<w:fldChar w:fldCharType="end"/></w:r></w:p>`
	}
	path := writeCQRWSTDocx(t, paragraph("ABC101", "Abstract", "XI")+paragraph("ABC102", "Contents", "XIV"))
	beforeXML := readCQRWSTDocumentXML(t, path)
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	assignments := []roleclassify.Assignment{
		{NodeID: "p:ABC101", Role: "toc_entry", LogicalLevel: 1, Text: "AbstractXI", Trusted: true, Index: 0},
		{NodeID: "p:ABC102", Role: "toc_entry", LogicalLevel: 1, Text: "ContentsXIV", Trusted: true, Index: 1},
	}
	if n, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 2 {
		t.Fatalf("ApplyRoleFormatPlan(annotated base TOC) changed/error = %d/%v, want 2/nil", n, err)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(annotated TOC saved) issues/error = %+v/%v, want none/nil", issues, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, token := range []string{`w:ascii="Times New Roman"`, `w:hAnsi="Times New Roman"`, `w:asciiTheme="minorHAnsi"`, `w:hAnsiTheme="minorHAnsi"`, `<w:b w:val="false"/>`, `<w:i w:val="false"/>`, `<w:jc w:val="left"/>`, `w:line="360"`, `<w:t>Abstract</w:t>`, `<w:t>Contents</w:t>`, `<w:t>XI</w:t>`, `<w:t>XIV</w:t>`, `<w:instrText> PAGEREF target </w:instrText>`} {
		if !strings.Contains(got, token) {
			t.Errorf("ApplyRoleFormatPlan(annotated base TOC saved) missing %s, want Latin/page fields and unspecified properties preserved", token)
		}
	}
	if before, after := annotatedTOCLatinDeclarations(t, beforeXML), annotatedTOCLatinDeclarations(t, got); !reflect.DeepEqual(before, after) {
		t.Errorf("ApplyRoleFormatPlan(annotated base TOC saved) Latin declarations = %v, want original %v", after, before)
	}
	if strings.Contains(got, "Calibri") || strings.Contains(got, `w:line="540"`) {
		t.Error("ApplyRoleFormatPlan(annotated TOC saved) promoted template defaults, want only explicit properties")
	}
	after, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(annotated TOC saved) = %+v, want unchanged", issues)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(annotated TOC saved) changed/error = %d/%v, want 0/nil", n, err)
	}
}

func annotatedTOCLatinDeclarations(t *testing.T, raw string) []string {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(`<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + raw + `</root>`))
	var declarations []string
	for {
		token, err := d.Token()
		if err == io.EOF {
			return declarations
		}
		if err != nil {
			t.Fatalf("read Latin declarations: %v", err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "rFonts" {
			continue
		}
		for _, a := range start.Attr {
			if a.Name.Local == "ascii" || a.Name.Local == "hAnsi" || a.Name.Local == "asciiTheme" || a.Name.Local == "hAnsiTheme" {
				declarations = append(declarations, a.Name.Local+"="+a.Value)
			}
		}
	}
}

func TestRealHebtuTopLevelLatinDeclarationsPreserved(t *testing.T) {
	source, output, template := os.Getenv("PAPER_HEBTU_SOURCE"), os.Getenv("PAPER_HEBTU_RESULT"), os.Getenv("PAPER_HEBTU_TEMPLATE")
	if source == "" || output == "" || template == "" {
		t.Skip("set PAPER_HEBTU_SOURCE/RESULT/TEMPLATE for read-only real output verification")
	}
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatal(err)
	}
	base := profile.Styles["toc_entry"]
	if base.FontASCII != "" || base.FontHAnsi != "" || base.FontCS != "" || base.FontASCIITheme != "" || base.FontHAnsiTheme != "" || base.FontCSTheme != "" || base.BoldSet || base.ItalicSet || base.Line != "" {
		t.Fatal("Extract(real hebtu) promoted nonexplicit first-level properties")
	}
	before, err := paperast.Extract(source)
	if err != nil {
		t.Fatal(err)
	}
	after, err := paperast.Extract(output)
	if err != nil {
		t.Fatal(err)
	}
	readElements := func(path string) []string {
		pkg, err := ooxmlpkg.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		data, ok := pkg.Get("word/document.xml")
		if !ok {
			t.Fatal("document.xml missing")
		}
		return templateProfileDocElementPattern.FindAllString(string(data), -1)
	}
	originalElements, updatedElements := readElements(source), readElements(output)
	beforeNodes, afterNodes := map[string]paperast.Node{}, map[string]paperast.Node{}
	for _, n := range before.Nodes {
		beforeNodes[n.NodeID] = n
	}
	for _, n := range after.Nodes {
		afterNodes[n.NodeID] = n
	}
	count := 0
	var english []map[string]any
	for _, assignment := range roleclassify.Freeze(roleclassify.EnforceDocumentTree(before.Nodes)) {
		if assignment.Role != "toc_entry" || assignment.LogicalLevel > 1 {
			continue
		}
		count++
		previous, ok := beforeNodes[assignment.NodeID]
		if !ok {
			t.Fatalf("source first-level node %s missing", assignment.NodeID)
		}
		current, ok := afterNodes[assignment.NodeID]
		if !ok {
			t.Fatalf("saved first-level node %s missing", assignment.NodeID)
		}
		if !reflect.DeepEqual(annotatedTOCLatinDeclarations(t, originalElements[previous.Index]), annotatedTOCLatinDeclarations(t, updatedElements[current.Index])) {
			t.Errorf("saved first-level node %s %q changed original Latin font/theme declarations", assignment.NodeID, previous.Text)
		}
		if previous.EffectiveStyle == nil || current.EffectiveStyle == nil {
			t.Fatalf("first-level %s lacks effective style", assignment.NodeID)
		}
		for name, pair := range map[string][2]string{"ASCII": {previous.EffectiveStyle.FontASCII, current.EffectiveStyle.FontASCII}, "HAnsi": {previous.EffectiveStyle.FontHAnsi, current.EffectiveStyle.FontHAnsi}, "ASCIITheme": {previous.EffectiveStyle.FontASCIITheme, current.EffectiveStyle.FontASCIITheme}, "HAnsiTheme": {previous.EffectiveStyle.FontHAnsiTheme, current.EffectiveStyle.FontHAnsiTheme}} {
			if pair[0] != pair[1] {
				t.Errorf("saved first-level %s %s = %q, want original %q", assignment.NodeID, name, pair[1], pair[0])
			}
		}
		if strings.HasPrefix(previous.Text, "Abstract") || strings.HasPrefix(previous.Text, "Contents") {
			english = append(english, map[string]any{"node_id": assignment.NodeID, "text": current.Text, "original_ascii": previous.EffectiveStyle.FontASCII, "saved_ascii": current.EffectiveStyle.FontASCII, "original_size_half_pt": previous.EffectiveStyle.FontSizeHalfPt, "saved_size_half_pt": current.EffectiveStyle.FontSizeHalfPt})
			if strings.ReplaceAll(previous.EffectiveStyle.FontASCII, " ", "") != "TimesNewRoman" || current.EffectiveStyle.FontSizeHalfPt != "24" {
				t.Errorf("real English TOC %q = %q/%q, want original Times New Roman and 12pt", current.Text, current.EffectiveStyle.FontASCII, current.EffectiveStyle.FontSizeHalfPt)
			}
		}
	}
	if count != 16 || len(english) != 2 {
		t.Errorf("real first-level/English targets = %d/%d, want 16/2", count, len(english))
	}
	if path := os.Getenv("PAPER_HEBTU_LATIN_REPORT"); path != "" {
		payload, err := json.MarshalIndent(map[string]any{"source": source, "output": output, "first_level_targets": count, "english_entries": english, "nonexplicit_first_level_fonts_executable": false, "all_first_level_latin_declarations_preserved": !t.Failed()}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("real first-level Latin declarations preserved: %d; English entries: %+v", count, english)
}
