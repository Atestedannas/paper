package templateprofile

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestExtractParagraphHostAndCalloutsDeduplicatesFallback(t *testing.T) {
	rawPara := `<w:p xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:v="urn:schemas-microsoft-com:vml">` +
		`<mc:AlternateContent>` +
		`<mc:Choice Requires="wps"><w:drawing><w:txbxContent><w:p><w:r><w:t>三号黑体，居中（中间间隔两字符）</w:t></w:r></w:p></w:txbxContent></w:drawing></mc:Choice>` +
		`<mc:Fallback><w:pict><v:shape><v:textbox><w:txbxContent><w:p><w:r><w:t>三号黑体，居中（中间间隔两字符）</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></mc:Fallback>` +
		`</mc:AlternateContent>` +
		`<w:r><w:t>摘  要</w:t></w:r></w:p>`

	host, callouts := ExtractParagraphHostAndCallouts(rawPara)
	if host != "摘  要" {
		t.Errorf("ExtractParagraphHostAndCallouts() host = %q, want %q", host, "摘  要")
	}
	if len(callouts) != 1 || callouts[0] != "三号黑体，居中（中间间隔两字符）" {
		t.Errorf("ExtractParagraphHostAndCallouts() callouts = %#v, want single deduplicated item", callouts)
	}

	parsed := ParseCalloutFormatRule(callouts[0])
	if parsed.FontEastAsia != "黑体" || parsed.FontSizeHalfPt != "32" || parsed.Alignment != "center" || !parsed.TwoCharCenterTitleSpace {
		t.Errorf("ParseCalloutFormatRule(%q) = %+v, want 黑体/32/center/TwoCharCenterTitleSpace", callouts[0], parsed)
	}
}

func TestStripInstructionCalloutsPreservesRealImagesAndValidXML(t *testing.T) {
	docXML := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">` +
		`<w:body>` +
		`<w:p><mc:AlternateContent><mc:Choice><w:drawing><w:txbxContent><w:p><w:r><w:t>小四号宋体，首行缩进两字符</w:t></w:r></w:p></w:txbxContent></w:drawing></mc:Choice></mc:AlternateContent><w:r><w:t>正文内容</w:t></w:r></w:p>` +
		`<w:p><w:r><w:drawing><w:inline><w:docPr id="1" name="Picture 1"/></w:inline></w:drawing></w:r></w:p>` +
		`</w:body></w:document>`

	cleaned, removed := StripInstructionCalloutsFromXML(docXML)
	if removed != 1 {
		t.Fatalf("StripInstructionCalloutsFromXML() removed = %d, want 1", removed)
	}
	if strings.Contains(cleaned, "小四号宋体") {
		t.Errorf("StripInstructionCalloutsFromXML() left instruction text in %s", cleaned)
	}
	if !strings.Contains(cleaned, `name="Picture 1"`) || !strings.Contains(cleaned, "正文内容") {
		t.Errorf("StripInstructionCalloutsFromXML() stripped real image or host text: %s", cleaned)
	}
	decoder := xml.NewDecoder(strings.NewReader(cleaned))
	for {
		if _, err := decoder.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("cleaned XML is malformed: %v\n%s", err, cleaned)
		}
	}
}

func TestRealCQTemplateCalloutBindingsAndStrip(t *testing.T) {
	cqPath := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
	if _, err := os.Stat(cqPath); err != nil {
		t.Skipf("real CQ template unavailable: %v", err)
	}
	pkg, err := ooxmlpkg.Open(cqPath)
	if err != nil {
		t.Fatalf("Open(%s): %v", cqPath, err)
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("missing word/document.xml")
	}
	docXML := string(docBytes)
	scope, _ := SelectTemplateScope(collectParagraphs(docXML))
	bindings := ExtractCalloutRoleBindings(docXML, &scope, SampleScience)
	if len(bindings) < 5 {
		t.Fatalf("ExtractCalloutRoleBindings(cq science) len = %d, want >= 5", len(bindings))
	}

	foundAbstractCN := false
	for _, b := range bindings {
		if b.Role == "abstract_cn" && b.Parsed.FontEastAsia == "黑体" && b.Parsed.FontSizeHalfPt == "32" {
			foundAbstractCN = true
		}
	}
	if !foundAbstractCN {
		t.Errorf("ExtractCalloutRoleBindings(cq science) did not bind abstract_cn callout (三号黑体): %+v", bindings)
	}

	cleaned, removed := StripInstructionCalloutsFromXML(docXML)
	if removed < 20 {
		t.Errorf("StripInstructionCalloutsFromXML(cq) removed = %d, want >= 20", removed)
	}
	decoder := xml.NewDecoder(strings.NewReader(cleaned))
	for {
		if _, err := decoder.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("stripped CQ document.xml is malformed: %v", err)
		}
	}
}

func TestExtractAllTemplateAnnotationsAndMultiSubjectRouting(t *testing.T) {
	tplPath := filepath.Join("..", "..", "..", "uploads", "template.docx")
	if _, err := os.Stat(tplPath); err != nil {
		t.Skipf("uploads/template.docx unavailable: %v", err)
	}
	annotations, err := ExtractAllTemplateAnnotations(tplPath)
	if err != nil {
		t.Fatalf("ExtractAllTemplateAnnotations() error = %v", err)
	}
	if len(annotations) < 15 {
		t.Fatalf("ExtractAllTemplateAnnotations() len = %d, want >= 15", len(annotations))
	}

	routedRoles := map[string]bool{}
	for _, ann := range annotations {
		for _, cl := range ann.Clauses {
			if cl.TargetRole != "" {
				routedRoles[cl.TargetRole] = true
			}
		}
	}
	for _, wantRole := range []string{"title", "subtitle", "cover_title", "toc_title", "toc_entry", "references_title", "acknowledgements_title", "acknowledgements", "appendix_title"} {
		if !routedRoles[wantRole] {
			t.Errorf("ExtractAllTemplateAnnotations() missing routed role %q (got=%v)", wantRole, routedRoles)
		}
	}
	for _, forbiddenRole := range []string{"heading_2", "heading_3"} {
		if routedRoles[forbiddenRole] {
			t.Errorf("ExtractAllTemplateAnnotations() unexpectedly mis-routed object mention into %q", forbiddenRole)
		}
	}

	// 验证 Word 审阅批注 (word/comments.xml) 提取与多主语拆分子句
	sampleDoc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>致谢内容</w:t></w:r><w:r><w:commentReference w:id="7"/></w:r></w:p></w:body></w:document>`
	sampleComments := `<w:comments xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:comment w:id="7"><w:p><w:r><w:t>致谢内容：首行缩进两字符，用宋体五号字、1.5倍行距。</w:t></w:r></w:p></w:comment></w:comments>`
	commentAnns, err := extractAllTemplateAnnotationsFromXML(sampleDoc, sampleComments)
	if err != nil || len(commentAnns) != 1 || commentAnns[0].SourceType != "word_comment" {
		t.Fatalf("extractAllTemplateAnnotationsFromXML(comments) = %+v, err=%v", commentAnns, err)
	}
	if len(commentAnns[0].Clauses) == 0 || commentAnns[0].Clauses[0].TargetRole != "acknowledgements" || commentAnns[0].Clauses[0].Parsed.FontSizeHalfPt != "21" {
		t.Errorf("word_comment routing mismatch: %+v", commentAnns[0].Clauses)
	}

	pkg, err := ooxmlpkg.Open(tplPath)
	if err != nil {
		t.Fatal(err)
	}
	docBytes, _ := pkg.Get("word/document.xml")
	docXML := string(docBytes)
	scope, _ := SelectTemplateScope(collectParagraphs(docXML))
	bindings := ExtractCalloutRoleBindings(docXML, &scope, "")
	ackHasFivePt := false
	for _, b := range bindings {
		if b.Role == "acknowledgements" && strings.Contains(b.CalloutText, "致谢内容") && b.Parsed.FontSizeHalfPt == "21" {
			ackHasFivePt = true
		}
		if b.Role == "appendix_title" && strings.Contains(b.CalloutText, "致谢内容") {
			t.Errorf("misanchored acknowledgement clause leaked into appendix_title: %+v", b)
		}
	}
	if !ackHasFivePt {
		t.Errorf("ExtractCalloutRoleBindings() failed to route explicit 致谢内容 clause to acknowledgements (sz=21)")
	}
}

func TestExtractCalloutRoleBindingsRoutesParenReferencesToReferencesNotBody(t *testing.T) {
	// 1. 含“参考文献（黑体小3，居中）”括号说明的标题进入参考文献区，后续带浮动批注的文献条目必须绑定到 references
	docWithRefHeader := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>正文内容正文内容正文内容正文内容正文内容正文内容正文内容。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>参考文献（黑体小3，居中）</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[4]作者.论文题目[D]．保存地:保存单位,年份.</w:t></w:r><w:r><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:txbx><w:txbxContent><w:p><w:r><w:t>宋体（Times New Roman）5号，顶格，标点全部为半角。</w:t></w:r></w:p></w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>` +
		`</w:body></w:document>`

	bindings := ExtractCalloutRoleBindings(docWithRefHeader, nil, "")
	var foundRef, leakedBody bool
	for _, b := range bindings {
		if strings.Contains(b.CalloutText, "5号") {
			if b.Role == "references" && b.Parsed.FontSizeHalfPt == "21" && b.Parsed.FirstLineChars == "0" {
				foundRef = true
			}
			if b.Role == "body" {
				leakedBody = true
			}
		}
	}
	if !foundRef || leakedBody {
		t.Fatalf("bindings mismatch: foundRef=%v leakedBody=%v bindings=%+v", foundRef, leakedBody, bindings)
	}

	// 2. 无“参考文献”独立标题时，带 GB/T 7714 文献类型标识 [D] 的编号条目也应识别为 references 而非 body
	docWithoutRefHeader := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>[4]作者.论文题目[D]．保存地:保存单位,年份.</w:t></w:r><w:r><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:txbx><w:txbxContent><w:p><w:r><w:t>宋体（Times New Roman）5号，顶格，标点全部为半角。</w:t></w:r></w:p></w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>` +
		`</w:body></w:document>`

	bindings2 := ExtractCalloutRoleBindings(docWithoutRefHeader, nil, "")
	var foundRef2, leakedBody2 bool
	for _, b := range bindings2 {
		if strings.Contains(b.CalloutText, "5号") {
			if b.Role == "references" {
				foundRef2 = true
			}
			if b.Role == "body" {
				leakedBody2 = true
			}
		}
	}
	if !foundRef2 || leakedBody2 {
		t.Fatalf("fallback reference entry bindings mismatch: foundRef2=%v leakedBody2=%v bindings=%+v", foundRef2, leakedBody2, bindings2)
	}
}

func TestExtractCalloutRoleBindingsDoesNotLeakCoverCalloutOrSpacePaddedDateToBody(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>年    级：</w:t></w:r></w:p>` +
		`<w:p><w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>楷体，小3</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>` +
		`<w:p><w:r><w:t>完成日期：     年     月     日</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>本人所提交的学位论文，是在导师的指导下，独立进行研究工作所取得的原创性成果。</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>正文内容正文内容正文内容正文内容正文内容正文内容正文内容。</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	bindings := ExtractCalloutRoleBindings(docXML, nil, "")
	for _, b := range bindings {
		if b.Role == "body" && strings.Contains(b.CalloutText, "楷体") {
			t.Fatalf("cover callout %q leaked into body: %+v", b.CalloutText, b)
		}
	}
}

func TestExtractHeaderFooterRuleStripsInstructionCalloutAndKeepsSize(t *testing.T) {
	headerXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml">` +
		`<w:p><w:r><w:rPr><w:rFonts w:ascii="楷体" w:eastAsia="楷体" w:hAnsi="楷体"/></w:rPr>` +
		`<w:pict><v:shape id="椭圆形标注 25"><v:textbox><w:txbxContent><w:p><w:r><w:rPr><w:rFonts w:ascii="楷体" w:eastAsia="楷体" w:hAnsi="楷体"/><w:sz w:val="18"/><w:szCs w:val="18"/></w:rPr><w:t>楷体小5</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`<w:r><w:rPr><w:rFonts w:ascii="楷体" w:eastAsia="楷体" w:hAnsi="楷体"/></w:rPr><w:t>河北师范大学本科生毕业论文（设计）</w:t></w:r></w:p></w:hdr>`

	rule := extractHeaderFooterRule(headerXML)
	if rule.Text != "河北师范大学本科生毕业论文（设计）" {
		t.Fatalf("expected clean header text without callout, got %q", rule.Text)
	}
	if rule.FontEastAsia != "楷体" || rule.FontAscii != "楷体" {
		t.Fatalf("expected KaiTi eastAsia/ascii fonts, got eastAsia=%q ascii=%q", rule.FontEastAsia, rule.FontAscii)
	}
	if rule.FontSizeHalfPt != "18" {
		t.Fatalf("expected fallback FontSizeHalfPt=18 from stripped header callout, got %q", rule.FontSizeHalfPt)
	}
}

func TestSplitMultiSubjectCalloutClausesIgnoresObjectMentions(t *testing.T) {
	raw := "“目录”二字：黑体，三号，居中排列，两字间空6个空格，在“段落”设置段后2行。  目录内容：目录要求自动生成，两端对齐，写到二级标题或三级标题为止。宋体五号字体，1.5倍行距。"
	clauses := SplitMultiSubjectCalloutClauses(raw)
	if len(clauses) != 2 {
		t.Fatalf("SplitMultiSubjectCalloutClauses() len = %d, want 2: %+v", len(clauses), clauses)
	}
	if clauses[0].TargetRole != "toc_title" || clauses[1].TargetRole != "toc_entry" {
		t.Fatalf("unexpected roles: %+v", clauses)
	}
	if clauses[1].Parsed.FontSizeHalfPt != "21" || !strings.Contains(clauses[1].ClauseText, "三级标题为止") {
		t.Fatalf("toc_entry clause lost trailing rule text: %+v", clauses[1])
	}
}
