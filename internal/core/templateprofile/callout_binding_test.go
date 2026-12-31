package templateprofile

import (
	"context"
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

func TestExtractCalloutRoleBindingsDoesNotPolluteBodyWithTableNoteOrAbstractEN(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>这是一段足够长的正文内容用于测试浮动批注不会误把表注或英文摘要格式污染到正文。</w:t></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>引用数据要注明数据来源，表注应用宋体五号字，单倍行距</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>英文“摘要”用Times New Roman加粗四号字，正文用Times New Roman四号字，行距20磅</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`</w:p>` +
		`</w:body></w:document>`

	bindings := ExtractCalloutRoleBindings(docXML, nil, "")
	var foundTableNote, foundAbstractEN bool
	for _, b := range bindings {
		if b.Role == "body" {
			t.Fatalf("non-body callout polluted body: %+v", b)
		}
		if b.Role == "table_note" && b.Parsed.FontSizeHalfPt == "21" {
			foundTableNote = true
		}
		if b.Role == "abstract_en_body" && b.Parsed.FontSizeHalfPt == "28" {
			foundAbstractEN = true
		}
	}
	if !foundTableNote || !foundAbstractEN {
		t.Fatalf("expected routed table_note(21) and abstract_en_body(28), got: %+v", bindings)
	}
}

func TestExtractCalloutRoleBindingsDoesNotPolluteBodyWithTitleNameOrHeadings(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>这是一段足够长的正文内容用于测试浮动批注不会误把姓名、英文标题或一二级标题格式污染到正文。</w:t></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>姓名用Times New Roman四号，居中，段后空1行</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>英文标题用Times New Roman加粗小二号，1.5倍行距，段前段后空一行</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>一、二级标题均用黑体小四号，前后段空0.5行，顶格书写</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`</w:p>` +
		`</w:body></w:document>`

	bindings := ExtractCalloutRoleBindings(docXML, nil, "")
	var foundCover, foundTitleEN, foundH1, foundH2 bool
	for _, b := range bindings {
		if b.Role == "body" {
			t.Fatalf("non-body callout polluted body: %+v", b)
		}
		switch b.Role {
		case "cover_field":
			foundCover = true
		case "title_en":
			foundTitleEN = true
		case "heading_1":
			foundH1 = true
		case "heading_2":
			foundH2 = true
		}
	}
	if !foundCover || !foundTitleEN || !foundH1 || !foundH2 {
		t.Fatalf("expected cover_field/title_en/heading_1/heading_2 routed, got: %+v", bindings)
	}
}

func TestExtractCalloutRoleBindingsDoesNotPolluteBodyWithPageNumberCallout(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>这是一段足够长的正文内容用于测试页码气泡不会污染正文字号或字体。</w:t></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>页码从摘要页为第1页编写，用宋体小五号，阿拉伯数字标识，格式为外侧对齐</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`</w:p>` +
		`</w:body></w:document>`

	bindings := ExtractCalloutRoleBindings(docXML, nil, "")
	for _, b := range bindings {
		if b.Role == "body" {
			t.Fatalf("page-number callout polluted body: %+v", b)
		}
	}
}

func TestCalloutMultipleLineIntervalAndTableTitleDeletionHint(t *testing.T) {
	parsed := ParseCalloutFormatRule("正文，宋体、小四、1.5倍行间距，首行缩进两个字符")
	if parsed.Line != "360" || parsed.LineRule != "auto" || parsed.FontEastAsia != "宋体" || parsed.FontSizeHalfPt != "24" || parsed.FirstLineChars != "200" {
		t.Fatalf("ParseCalloutFormatRule(1.5倍行间距) = %+v, want 宋体/24/360(auto)/flc=200", parsed)
	}

	raw := `表标题序号按“章节-次序”编写，如第三章的第一个图序号为“图3-1”，序号和内容之间空两格；标题五号黑体加粗，居中，段前、段后各空0.5行。（正文删除此框）`
	role, block := calloutMentionsNonBodySubject(raw)
	if role != "table_caption" || !block {
		t.Fatalf("calloutMentionsNonBodySubject(表标题+正文删除此框) = (%q, %v), want (table_caption, true)", role, block)
	}

	sicnuPath := filepath.Join("..", "..", "..", "output", "official-templates-20260929", "sicnu-self-study-2026.docx")
	if _, err := os.Stat(sicnuPath); err == nil {
		prof, err := Build(context.Background(), sicnuPath, Options{})
		if err != nil {
			t.Fatalf("Build(SICNU) error = %v", err)
		}
		for prop, ev := range prof.Styles["body"].PropertyEvidence {
			if strings.HasPrefix(ev.Source, "callout_requirement:") && strings.Contains(ev.Source, "表标题") {
				t.Errorf("SICNU body.%s still polluted by table_caption callout: %+v", prop, ev)
			}
		}
	}
}

func TestExtractHeaderFooterRuleStripsInlineFormatAnnotation(t *testing.T) {
	headerXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:p><w:r><w:t>常州大学本科生毕业论文（设计）（居中 宋体 小四号）</w:t></w:r></w:p></w:hdr>`

	rule := extractHeaderFooterRule(headerXML)
	if rule.Text != "常州大学本科生毕业论文（设计）" {
		t.Fatalf("expected stripped header text preserving （设计）, got %q", rule.Text)
	}
	if rule.FontEastAsia != "宋体" || rule.FontSizeHalfPt != "24" {
		t.Fatalf("expected 宋体/24 parsed from inline annotation, got eastAsia=%q size=%q", rule.FontEastAsia, rule.FontSizeHalfPt)
	}
}

func TestExtractLocalRulePackFullWidthGB7714AndExemplarSuperscriptCitation(t *testing.T) {
	paras := []paragraph{
		{Text: "参考文献著录规则（GB／T 7714—2015），将序号置于方括号中，并设置字体属性为上标。"},
	}
	rp := extractLocalRulePack(paras)
	if rp.ReferenceStandard != "GB/T 7714" {
		t.Fatalf("ReferenceStandard = %q, want GB/T 7714", rp.ReferenceStandard)
	}
	if rp.CitationStyle != "superscript_bracket" {
		t.Fatalf("CitationStyle = %q, want superscript_bracket", rp.CitationStyle)
	}

	// 纯著者-出版年制不误触发
	ayProfile := &Profile{}
	ayXML := `<w:p><w:r><w:t>采用著者-出版年制。</w:t></w:r></w:p><w:p><w:r><w:t>示例</w:t></w:r><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>[1]</w:t></w:r></w:p>`
	raw := []outerParagraphSpan{{raw: `<w:p><w:r><w:t>示例</w:t></w:r><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>[1]</w:t></w:r></w:p>`}}
	detectSuperscriptCitationFromExemplars(ayProfile, ayXML, raw, 0, len(raw))
	if ayProfile.RulePack.CitationStyle != "" {
		t.Fatalf("pure author-year template must not trigger superscript_bracket, got %q", ayProfile.RulePack.CitationStyle)
	}

	// 范例正文含连续上标 [1] 拆分 run 应触发
	supProfile := &Profile{}
	supXML := `<w:p><w:r><w:t>正文引用示例</w:t></w:r><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>[</w:t></w:r><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>1-3</w:t></w:r><w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:t>]</w:t></w:r></w:p>`
	supRaw := []outerParagraphSpan{{raw: supXML}}
	detectSuperscriptCitationFromExemplars(supProfile, supXML, supRaw, 0, len(supRaw))
	if supProfile.RulePack.CitationStyle != "superscript_bracket" {
		t.Fatalf("exemplar superscript citation should set superscript_bracket, got %q", supProfile.RulePack.CitationStyle)
	}
}

func TestDetectDynamicChapterHeaderHandlesDoubleClickPlaceholder(t *testing.T) {
	prof := &Profile{}
	headers := []templatePart{
		{Name: "word/header10.xml", XML: `<w:hdr><w:p><w:r><w:t>中国农业大学本科生毕业论文（设计）</w:t></w:r></w:p><w:p><w:r><w:t>第二章 双击页眉修改此处章节名称</w:t></w:r></w:p></w:hdr>`},
		{Name: "word/header11.xml", XML: `<w:hdr><w:p><w:r><w:t>中国农业大学本科生毕业论文（设计）</w:t></w:r></w:p><w:p><w:r><w:t>第三章 双击页眉修改此处章节名称</w:t></w:r></w:p></w:hdr>`},
	}
	detectDynamicChapterHeaderFromParts(prof, headers)
	if !prof.RulePack.DynamicChapterHeader {
		t.Fatalf("expected DynamicChapterHeader=true for double-click chapter placeholders")
	}
	if prof.RulePack.HeaderLeftText != "中国农业大学本科生毕业论文（设计）" {
		t.Fatalf("HeaderLeftText = %q, want 中国农业大学本科生毕业论文（设计）", prof.RulePack.HeaderLeftText)
	}
	if strings.Contains(prof.RulePack.StaticHeaderText, "双击页眉") {
		t.Fatalf("StaticHeaderText leaked placeholder: %q", prof.RulePack.StaticHeaderText)
	}
}

func TestCoverDateCalloutDoesNotPolluteCoverField(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>计算机工程学院</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>指导教师</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>张老师</w:t></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>要求：从学院到指导教师都要填写，并填写全称，宋体、小二号、加粗、居中。</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`</w:p></w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><w:t>202X年   月</w:t></w:r>` +
		`<w:r><w:pict><v:shape xmlns:v="urn:schemas-microsoft-com:vml"><v:textbox><w:txbxContent><w:p><w:r><w:t>要求：宋体、三号、加粗，只填写年份和月份（初稿不写，答辩稿、终稿时填写参加答辩的月份）。</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>` +
		`</w:p>` +
		`</w:body></w:document>`

	bindings := ExtractCalloutRoleBindings(docXML, nil, "")
	var fieldSz, dateSz string
	for _, b := range bindings {
		if b.Role == "cover_field" && b.Parsed.FontSizeHalfPt != "" {
			fieldSz = b.Parsed.FontSizeHalfPt
		}
		if b.Role == "cover_date" && b.Parsed.FontSizeHalfPt != "" {
			dateSz = b.Parsed.FontSizeHalfPt
		}
	}
	if fieldSz != "36" || dateSz != "32" {
		t.Fatalf("expected cover_field sz=36 and cover_date sz=32 without crosstalk, got field=%q date=%q all=%+v", fieldSz, dateSz, bindings)
	}

	tplPath := filepath.Join("..", "..", "..", "uploads", "template.docx")
	if _, err := os.Stat(tplPath); err == nil {
		prof, err := Build(context.Background(), tplPath, Options{})
		if err != nil {
			t.Fatalf("Build(CQRWST template) failed: %v", err)
		}
		if got := prof.Styles["cover_field_label"].FontSizeHalfPt; got != "36" {
			t.Errorf("CQRWST cover_field_label sz=%q, want 36", got)
		}
		if got := prof.Styles["cover_field"].FontSizeHalfPt; got != "36" {
			t.Errorf("CQRWST cover_field sz=%q, want 36", got)
		}
		if got := prof.Styles["cover_date"].FontSizeHalfPt; got != "32" {
			t.Errorf("CQRWST cover_date sz=%q, want 32", got)
		}
	}
}
