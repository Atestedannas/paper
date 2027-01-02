package templateskeleton

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperparse"
)

func TestGraftFrontMatter_NoCoverWithFormulaImageComments(t *testing.T) {
	ctx := context.Background()
	tplPath := filepath.Join(t.TempDir(), "school_template.docx")
	stuPath := filepath.Join(t.TempDir(), "student_draft.docx")

	buildCQRWSTLikeTemplateDocx(t, tplPath)
	buildNoCoverStudentDocx(t, stuPath)

	parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
	if err != nil {
		t.Fatalf("Parse(student) error = %v", err)
	}

	report, err := GraftFrontMatter(ctx, tplPath, stuPath, "基于图神经网络的校园智能调度研究", parsed)
	if err != nil {
		t.Fatalf("GraftFrontMatter error = %v", err)
	}
	if !report.Changed || report.CoverAction != CoverActionGrafted {
		t.Fatalf("GraftReport = %+v, want Changed=true CoverAction=grafted", report)
	}

	pkg, err := ooxmlpkg.Open(stuPath)
	if err != nil {
		t.Fatalf("reopen output docx: %v", err)
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("output missing word/document.xml")
	}
	docXML := string(docBytes)

	// 1. 绝不残留模板红字示范、XXXX、以XXXX为例、气泡或括号规范说明
	for _, forbidden := range []string{
		"计算机工程学院",
		"物联网工程",
		"2021级物联网工程2班",
		"以XXXX为例",
		"XXXXXXXXXXXXXXXX",
		"用黑体小三号加粗",
		"封面格式不要调整",
		"正文详细格式要求",
		"Machine,  Numuber",
	} {
		if strings.Contains(docXML, forbidden) {
			t.Fatalf("output leaked template sample/instruction %q", forbidden)
		}
	}

	// 2. 学生主标题同时出现在封面和摘要页顶部，且保留了封面校徽关系 & 正文原有图片/公式/批注
	if strings.Count(docXML, "基于图神经网络的校园智能调度研究") < 2 {
		t.Fatalf("expected thesis title in both cover and abstract header, got doc: %s", docXML)
	}
	if !strings.Contains(docXML, "<m:oMath") || !strings.Contains(docXML, "<w:commentReference") {
		t.Fatal("student body formulas or comments were lost during front-matter grafting")
	}
	// 学生原稿图片(word/media/image1.png)与模板校徽图片(word/media/image1.png)同名，必须发生冲突避让并双双存在
	mediaFiles := 0
	for _, name := range pkg.Names() {
		if strings.HasPrefix(name, "word/media/") {
			mediaFiles++
		}
	}
	if mediaFiles < 2 {
		t.Fatalf("expected both school emblem media and student body media preserved without collision, got %d media files", mediaFiles)
	}
	// 确认至少存在 2 个不同的 drawing r:embed
	relsBytes, _ := pkg.Get("word/_rels/document.xml.rels")
	if !strings.Contains(string(relsBytes), "media/image1.png") {
		t.Fatalf("expected template/student media in rels: %s", string(relsBytes))
	}

	// 3. 验证“独立成段摘要/关键词”已被重排为“同段前缀型”，并分别保有黑体(前缀)和宋体(正文)样式
	plainOut := extractPlainText(docXML)
	if !strings.Contains(plainOut, "摘要：本文针对高校校园复杂交通与资源调度问题") {
		t.Fatalf("expected inline-prefix Chinese abstract in output")
	}
	if !strings.Contains(docXML, `w:eastAsia="黑体"`) || !strings.Contains(docXML, `w:eastAsia="宋体"`) {
		t.Fatalf("expected prefix bold HeiTi and body SongTi styles preserved in inline abstract")
	}
	if !strings.Contains(plainOut, "关键词：图神经网络；智能调度；校园计算") {
		t.Fatalf("expected aligned semicolon-separated Chinese keywords, got plain: %s", plainOut)
	}
	if !strings.Contains(plainOut, "Abstract: This thesis proposes") || !strings.Contains(plainOut, "Key words: Graph Neural Networks,  Campus Scheduling") {
		t.Fatalf("expected aligned English Abstract and Key words (comma + 2 spaces), got plain: %s", plainOut)
	}
	if !strings.Contains(docXML, `w:name="__RefHeading___Toc999"`) || !strings.Contains(docXML, `<w:bookmarkEnd w:id="99"/>`) {
		t.Fatalf("expected TOC bookmark on abstract paragraph to survive alignment")
	}

	// 4. 缺失字段清单精准反馈给前端
	wantMissing := map[string]bool{"学院": true, "专业": true, "班级": true, "学号": true, "姓名": true, "指导教师": true}
	for label := range wantMissing {
		found := false
		for _, m := range report.MissingCoverFields {
			if m == label {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected missing field %q in report.MissingCoverFields=%v", label, report.MissingCoverFields)
		}
	}
}

func TestGraftFrontMatter_SimpleCoverWithoutEmblem_RebuiltAndHeaderFilled(t *testing.T) {
	ctx := context.Background()
	tplPath := filepath.Join(t.TempDir(), "school_template.docx")
	stuPath := filepath.Join(t.TempDir(), "student_simple_cover.docx")

	buildCQRWSTLikeTemplateDocx(t, tplPath)
	buildSimpleCoverWithoutEmblemDocx(t, stuPath)

	parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
	if err != nil {
		t.Fatalf("Parse(student) error = %v", err)
	}

	report, err := GraftFrontMatter(ctx, tplPath, stuPath, "", parsed)
	if err != nil {
		t.Fatalf("GraftFrontMatter error = %v", err)
	}
	if !report.Changed || report.CoverAction != CoverActionGrafted {
		t.Fatalf("expected template cover replacement due to missing school emblem, got %+v", report)
	}

	if _, err := FillHeaderFooterPlaceholders(stuPath, map[string]string{
		"major": "软件工程",
		"year":  "2026",
		"title": "智能实验室管理系统设计与实现",
	}); err != nil {
		t.Fatalf("FillHeaderFooterPlaceholders error = %v", err)
	}

	pkg, err := ooxmlpkg.Open(stuPath)
	if err != nil {
		t.Fatalf("reopen output: %v", err)
	}
	docBytes, _ := pkg.Get("word/document.xml")
	docXML := string(docBytes)
	for _, want := range []string{"软件工程", "人工智学院", "2022998877", "李四", "王教授"} {
		if !strings.Contains(docXML, want) {
			t.Fatalf("expected filled student cover value %q in doc", want)
		}
	}
	// 确认学生已填字段不再出现在缺失列表里
	for _, m := range report.MissingCoverFields {
		if m == "学院" || m == "专业" || m == "学号" || m == "姓名" || m == "指导教师" {
			t.Fatalf("unexpected missing field %q when student provided it: %v", m, report.MissingCoverFields)
		}
	}

	hBytes, ok := pkg.Get("word/header1.xml")
	if !ok {
		t.Fatal("missing word/header1.xml")
	}
	if !strings.Contains(string(hBytes), "软件工程专业") || strings.Contains(string(hBytes), "XXX") {
		t.Fatalf("header placeholder should be replaced cleanly, got: %s", string(hBytes))
	}
}

func TestFillCoverElements_ExtendedPlaceholdersAndTextBox(t *testing.T) {
	coverElems := []string{
		`<w:p><w:r><w:t>20XX年XX月</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>二〇二X年</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>[请在此填写副标题]</w:t></w:r></w:p>`,
		`<w:p><w:r><w:drawing><w:txbxContent><w:p><w:r><w:t>姓名：___</w:t></w:r></w:p><w:p><w:r><w:t>学号：___</w:t></w:r></w:p></w:txbxContent></w:drawing></w:r></w:p>`,
	}
	fields := map[string]string{
		"date":       "2026年5月",
		"author":     "张三",
		"student_id": "20220001",
	}
	filled, _ := fillCoverElements(coverElems, nil, fields)
	joined := strings.Join(filled, "\n")
	if !strings.Contains(joined, "2026年5月") {
		t.Fatalf("expected date placeholder replaced with 2026年5月, got: %s", joined)
	}
	if strings.Contains(joined, "20XX") || strings.Contains(joined, "请在此填写副标题") {
		t.Fatalf("expected generic placeholders cleaned, got: %s", joined)
	}
	if !strings.Contains(joined, "姓名：张三") || !strings.Contains(joined, "学号：20220001") {
		t.Fatalf("expected textbox fields replaced, got: %s", joined)
	}

	// 验证扩展后的页眉占位符正则
	if !headerPlaceholderYearRegex.MatchString("XXXX届") || !headerPlaceholderYearRegex.MatchString("20XX 届") {
		t.Fatalf("headerPlaceholderYearRegex failed to match extended year placeholders")
	}
	if !headerPlaceholderMajorRegex.MatchString("××××专业") || !headerPlaceholderMajorRegex.MatchString("请填写专业") {
		t.Fatalf("headerPlaceholderMajorRegex failed to match extended major placeholders")
	}
}

func TestGraftFrontMatter_CompleteCoverMatchingTemplate_StyledInPlace(t *testing.T) {
	ctx := context.Background()
	tplPath := filepath.Join(t.TempDir(), "school_template.docx")
	stuPath := filepath.Join(t.TempDir(), "student_full_cover.docx")

	buildCQRWSTLikeTemplateDocx(t, tplPath)
	buildCompleteCoverWithEmblemDocx(t, stuPath)

	parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
	if err != nil {
		t.Fatalf("Parse error = %v", err)
	}

	report, err := GraftFrontMatter(ctx, tplPath, stuPath, "", parsed)
	if err != nil {
		t.Fatalf("GraftFrontMatter error = %v", err)
	}
	if report.CoverAction != CoverActionStyledInPlace {
		t.Fatalf("expected CoverAction=%q when student already has emblem + cover info table, got %+v", CoverActionStyledInPlace, report)
	}
}

func TestGraftFrontMatter_PureCompletedExemplar_AntiContamination(t *testing.T) {
	ctx := context.Background()
	tplPath := filepath.Join(t.TempDir(), "senior_completed_paper.docx")
	stuPath := filepath.Join(t.TempDir(), "student_no_cover.docx")

	buildSeniorExemplarDocx(t, tplPath)
	buildNoCoverStudentDocx(t, stuPath)

	parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
	if err != nil {
		t.Fatalf("Parse error = %v", err)
	}
	report, err := GraftFrontMatter(ctx, tplPath, stuPath, "我的全新毕业论文", parsed)
	if err != nil {
		t.Fatalf("GraftFrontMatter error = %v", err)
	}
	if !report.Changed || report.CoverAction != CoverActionGrafted {
		t.Fatalf("expected cover grafted from senior exemplar emblem layout, got %+v", report)
	}

	pkg, err := ooxmlpkg.Open(stuPath)
	if err != nil {
		t.Fatalf("open output: %v", err)
	}
	docBytes, _ := pkg.Get("word/document.xml")
	docXML := string(docBytes)

	// 必须复用校徽 & 填上我的标题，同时绝不泄露学长真实姓名/学号/旧题目
	for _, leak := range []string{"张三", "20210001", "学长的旧论文研究课题"} {
		if strings.Contains(docXML, leak) {
			t.Fatalf("anti-contamination failed: senior exemplar data %q leaked into student output", leak)
		}
	}
	if !strings.Contains(docXML, "我的全新毕业论文") {
		t.Fatalf("expected student thesis title in output")
	}
}

func TestGraftFrontMatter_ReverseInlineToStandaloneAbstract(t *testing.T) {
	ctx := context.Background()
	tplPath := filepath.Join(t.TempDir(), "standalone_template.docx")
	stuPath := filepath.Join(t.TempDir(), "inline_student.docx")

	buildStandaloneAbstractTemplateDocx(t, tplPath)
	buildInlineAbstractStudentDocx(t, stuPath)

	parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
	if err != nil {
		t.Fatalf("Parse error = %v", err)
	}
	report, err := GraftFrontMatter(ctx, tplPath, stuPath, "反向拆分测试", parsed)
	if err != nil {
		t.Fatalf("GraftFrontMatter error = %v", err)
	}
	if !report.Changed {
		t.Fatalf("expected Changed=true when splitting inline abstract/keywords to standalone headings")
	}

	pkg, err := ooxmlpkg.Open(stuPath)
	if err != nil {
		t.Fatalf("open output: %v", err)
	}
	docBytes, _ := pkg.Get("word/document.xml")
	docXML := string(docBytes)
	if strings.Contains(docXML, "摘要：") {
		t.Fatalf("expected inline prefix '摘要：' split into standalone heading + body paragraph, got: %s", docXML)
	}
	if !strings.Contains(docXML, "摘  要") && !strings.Contains(docXML, "摘要") {
		t.Fatalf("expected standalone abstract heading in output")
	}
	if !strings.Contains(docXML, "这是学生同段写法的中文摘要正文。") {
		t.Fatalf("student abstract content lost after splitting")
	}
}

func TestGraftFrontMatter_MissingTOCEmitsCachedEntriesByTemplatePolicy(t *testing.T) {
	t.Run("includes unnumbered headings present in template TOC", func(t *testing.T) {
		ctx := context.Background()
		tplPath := filepath.Join(t.TempDir(), "tpl_with_backmatter_toc.docx")
		stuPath := filepath.Join(t.TempDir(), "stu_missing_toc.docx")

		tplDoc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>目      录</w:t></w:r></w:p>
    <w:p><w:r><w:t>1 绪论..................1</w:t></w:r></w:p>
    <w:p><w:r><w:t>参考文献................16</w:t></w:r></w:p>
    <w:p><w:r><w:t>致谢....................17</w:t></w:r></w:p>
    <w:p><w:r><w:t>附录A（无附录内容可删除本条内容）....18</w:t></w:r></w:p>
    <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
    <w:p><w:r><w:t>范例正文。</w:t></w:r></w:p>
    <w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>
  </w:body>
</w:document>`
		writeMinimalDocx(t, tplPath, map[string][]byte{
			"[Content_Types].xml": []byte(defaultContentTypes),
			"_rels/.rels":         []byte(defaultRootRels),
			"word/document.xml":   []byte(tplDoc),
		})

		stuDoc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>摘要：这是测试摘要。</w:t></w:r></w:p>
    <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
    <w:p><w:r><w:t>1.1 研究背景</w:t></w:r></w:p>
    <w:p><w:r><w:t>正文第一段。</w:t></w:r></w:p>
    <w:p><w:r><w:t>参考文献</w:t></w:r></w:p>
    <w:p><w:r><w:t>致谢</w:t></w:r></w:p>
    <w:p><w:r><w:t>附录A 实验数据</w:t></w:r></w:p>
    <w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>
  </w:body>
</w:document>`
		writeMinimalDocx(t, stuPath, map[string][]byte{
			"[Content_Types].xml": []byte(defaultContentTypes),
			"_rels/.rels":         []byte(defaultRootRels),
			"word/document.xml":   []byte(stuDoc),
		})

		parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
		if err != nil {
			t.Fatalf("Parse = %v", err)
		}
		report, err := GraftFrontMatter(ctx, tplPath, stuPath, "目录测试", parsed)
		if err != nil || !report.Changed {
			t.Fatalf("GraftFrontMatter = %+v, %v", report, err)
		}
		pkg, _ := ooxmlpkg.Open(stuPath)
		raw, _ := pkg.Get("word/document.xml")
		xmlStr := string(raw)
		for _, want := range []string{`<w:pStyle w:val="TOC1"/>`, `<w:pStyle w:val="TOC2"/>`, "1 绪论", "1.1 研究背景", "参考文献", "致谢", "附录A 实验数据"} {
			if !strings.Contains(xmlStr, want) {
				t.Errorf("expected cached TOC item %q in grafted output: %s", want, xmlStr)
			}
		}
	})

	t.Run("excludes unnumbered backmatter when template TOC omits them", func(t *testing.T) {
		ctx := context.Background()
		tplPath := filepath.Join(t.TempDir(), "tpl_numbered_only_toc.docx")
		stuPath := filepath.Join(t.TempDir(), "stu_missing_toc2.docx")

		tplDoc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>目      录</w:t></w:r></w:p>
    <w:p><w:r><w:t>1 绪论..................1</w:t></w:r></w:p>
    <w:p><w:r><w:t>2 方法..................3</w:t></w:r></w:p>
    <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
    <w:p><w:r><w:t>范例正文。</w:t></w:r></w:p>
    <w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>
  </w:body>
</w:document>`
		writeMinimalDocx(t, tplPath, map[string][]byte{
			"[Content_Types].xml": []byte(defaultContentTypes),
			"_rels/.rels":         []byte(defaultRootRels),
			"word/document.xml":   []byte(tplDoc),
		})

		stuDoc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>摘要：这是测试摘要。</w:t></w:r></w:p>
    <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
    <w:p><w:r><w:t>参考文献</w:t></w:r></w:p>
    <w:p><w:r><w:t>致谢</w:t></w:r></w:p>
    <w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>
  </w:body>
</w:document>`
		writeMinimalDocx(t, stuPath, map[string][]byte{
			"[Content_Types].xml": []byte(defaultContentTypes),
			"_rels/.rels":         []byte(defaultRootRels),
			"word/document.xml":   []byte(stuDoc),
		})

		parsed, err := paperparse.NewParser().Parse(ctx, stuPath)
		if err != nil {
			t.Fatalf("Parse = %v", err)
		}
		if _, err := GraftFrontMatter(ctx, tplPath, stuPath, "目录测试2", parsed); err != nil {
			t.Fatalf("GraftFrontMatter = %v", err)
		}
		pkg, _ := ooxmlpkg.Open(stuPath)
		raw, _ := pkg.Get("word/document.xml")
		xmlStr := string(raw)
		tocPart := strings.Split(xmlStr, `<w:fldChar w:fldCharType="end"/>`)[0]
		if !strings.Contains(tocPart, "1 绪论") {
			t.Fatalf("expected numbered heading in TOC cache: %s", tocPart)
		}
		if strings.Contains(tocPart, "致谢") || strings.Contains(tocPart, "参考文献") {
			t.Fatalf("did not expect unnumbered backmatter in TOC when template omitted them: %s", tocPart)
		}
	})
}

// ── 夹具构造辅助 ──

func writeMinimalDocx(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create docx %s: %v", path, err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close %s: %v", path, err)
	}
}

const defaultContentTypes = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Default Extension="png" ContentType="image/png"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
  <Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>
</Types>`

const defaultRootRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

const defaultStylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>
</w:styles>`

func buildCQRWSTLikeTemplateDocx(t *testing.T, path string) {
	t.Helper()
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">
<w:body>
  <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill><a:blip r:embed="rId5"/></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>
  <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>本科毕业论文/设计</w:t></w:r><w:r><mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><wps:txbx><w:txbxContent><w:p><w:r><w:t>封面格式不要调整，直接使用即可</w:t></w:r></w:p></w:txbxContent></w:drawing></mc:Choice></mc:AlternateContent></w:r></w:p>
  <w:tbl>
    <w:tr><w:tc><w:p><w:r><w:t>题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:rPr><w:sz w:val="44"/><w:b/><w:u w:val="single"/></w:rPr><w:t>XXXXXXXXXXXXXXXX</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p/></w:tc><w:tc><w:p><w:r><w:rPr><w:u w:val="single"/></w:rPr><w:t>——以XXXX为例</w:t></w:r></w:p></w:tc></w:tr>
  </w:tbl>
  <w:tbl>
    <w:tr><w:tc><w:p><w:r><w:t>学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:rPr><w:color w:val="FF0000"/><w:sz w:val="36"/><w:b/></w:rPr><w:t>计算机工程学院</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>专业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:rPr><w:color w:val="FF0000"/><w:sz w:val="36"/><w:b/></w:rPr><w:t>物联网工程</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>班级</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:rPr><w:color w:val="FF0000"/><w:sz w:val="36"/><w:b/></w:rPr><w:t>2021级物联网工程2班</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>学号</w:t></w:r></w:p></w:tc><w:tc><w:p/></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p/></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>指导教师</w:t></w:r></w:p></w:tc><w:tc><w:p/></w:tc></w:tr>
  </w:tbl>
  <w:p><w:pPr><w:jc w:val="center"/><w:sectPr><w:headerReference w:type="default" r:id="rId2"/><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>202X年  月</w:t></w:r></w:p>
  <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/><w:b/></w:rPr><w:t>XXXXXXXXXXXXXXXXXXXXXXXXX</w:t></w:r></w:p>
  <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="30"/><w:b/></w:rPr><w:t>——XXXXXXXXXXXXXXXXXXXXXXXXX</w:t></w:r></w:p>
  <w:p><w:pPr><w:ind w:firstLineChars="200"/><w:spacing w:afterLines="200" w:line="360" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="30"/><w:b/></w:rPr><w:t>摘要：</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/><w:u w:val="single"/></w:rPr><w:t>xxxxxxxxxxx……</w:t></w:r><w:r><w:rPr><w:color w:val="FF0000"/></w:rPr><w:t>(“摘要：”用黑体小三号加粗，首行缩进2字符)</w:t></w:r></w:p>
  <w:p><w:pPr><w:ind w:firstLineChars="200"/><w:spacing w:afterLines="200" w:line="360" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="30"/><w:b/></w:rPr><w:t>关键词：</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>XXX；XXX；XXX</w:t></w:r><w:r><w:rPr><w:color w:val="FF0000"/></w:rPr><w:t>（“关键词：”用黑体小三号加粗、1.5倍行距排列）</w:t></w:r></w:p>
  <w:p><w:pPr><w:ind w:firstLineChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="30"/><w:b/></w:rPr><w:t>Abstract: </w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>XXXXXXXXXXXXXX</w:t></w:r><w:r><w:rPr><w:color w:val="FF0000"/></w:rPr><w:t>(“Abstract：”用“Times New Roman”体小三号加粗)</w:t></w:r></w:p>
  <w:p><w:pPr><w:ind w:firstLineChars="200"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="30"/><w:b/></w:rPr><w:t>Key words: </w:t></w:r><w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>Machine,  Numuber,  XXX,  XXX</w:t></w:r><w:r><w:rPr><w:color w:val="FF0000"/></w:rPr><w:t>(相邻关键词间用英文逗号和两个空格间隔)</w:t></w:r></w:p>
  <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>目      录</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正方形例段</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文详细格式要求（用时请删除此注）</w:t></w:r></w:p>
  <w:sectPr><w:headerReference w:type="default" r:id="rId2"/><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>
</w:body>
</w:document>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/>
  <Relationship Id="rId5" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/>
</Relationships>`
	header1 := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>重庆人文科技学院 2026 届 XXX 专业本科毕业论文/设计</w:t></w:r></w:p></w:hdr>`

	writeMinimalDocx(t, path, map[string][]byte{
		"[Content_Types].xml":          []byte(defaultContentTypes),
		"_rels/.rels":                  []byte(defaultRootRels),
		"word/styles.xml":              []byte(defaultStylesXML),
		"word/header1.xml":             []byte(header1),
		"word/media/image1.png":        []byte("PNG-SCHOOL-EMBLEM-BYTES"),
		"word/_rels/document.xml.rels": []byte(docRels),
		"word/document.xml":            []byte(docXML),
	})
}

func buildNoCoverStudentDocx(t *testing.T, path string) {
	t.Helper()
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">
<w:body>
  <w:p><w:bookmarkStart w:id="99" w:name="__RefHeading___Toc999"/><w:r><w:t>摘要</w:t></w:r><w:bookmarkEnd w:id="99"/></w:p>
  <w:p><w:r><w:t>本文针对高校校园复杂交通与资源调度问题，提出了一种图神经网络调度框架。</w:t></w:r></w:p>
  <w:p><w:r><w:t>关键词</w:t></w:r></w:p>
  <w:p><w:r><w:t>图神经网络，智能调度，校园计算</w:t></w:r></w:p>
  <w:p><w:r><w:t>Abstract</w:t></w:r></w:p>
  <w:p><w:r><w:t>This thesis proposes a GNN-based scheduling framework.</w:t></w:r></w:p>
  <w:p><w:r><w:t>Key words</w:t></w:r></w:p>
  <w:p><w:r><w:t>Graph Neural Networks, Campus Scheduling</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文中包含重要公式和批注引用</w:t></w:r><w:r><w:commentReference w:id="0"/></w:r><m:oMath><m:r><m:t>E=mc^2</m:t></m:r></m:oMath></w:p>
  <w:p><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill><a:blip r:embed="rId5"/></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>
  <w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>
</w:body>
</w:document>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
  <Relationship Id="rId5" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/>
</Relationships>`
	writeMinimalDocx(t, path, map[string][]byte{
		"[Content_Types].xml":          []byte(defaultContentTypes),
		"_rels/.rels":                  []byte(defaultRootRels),
		"word/styles.xml":              []byte(defaultStylesXML),
		"word/media/image1.png":        []byte("PNG-STUDENT-FIGURE-BYTES"),
		"word/_rels/document.xml.rels": []byte(docRels),
		"word/document.xml":            []byte(docXML),
	})
}

func buildSimpleCoverWithoutEmblemDocx(t *testing.T, path string) {
	t.Helper()
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>本科毕业论文</w:t></w:r></w:p>
  <w:tbl>
    <w:tr><w:tc><w:p><w:r><w:t>题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>智能实验室管理系统设计与实现</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>学院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>人工智学院</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>专业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>软件工程</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>学号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2022998877</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>李四</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>指导教师</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>王教授</w:t></w:r></w:p></w:tc></w:tr>
  </w:tbl>
  <w:p><w:r><w:t>摘要：智能实验室管理系统研究。</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文第一段。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`
	writeMinimalDocx(t, path, map[string][]byte{
		"[Content_Types].xml":          []byte(defaultContentTypes),
		"_rels/.rels":                  []byte(defaultRootRels),
		"word/styles.xml":              []byte(defaultStylesXML),
		"word/_rels/document.xml.rels": []byte(docRels),
		"word/document.xml":            []byte(docXML),
	})
}

func buildCompleteCoverWithEmblemDocx(t *testing.T, path string) {
	t.Helper()
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture">
<w:body>
  <w:p><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill><a:blip r:embed="rId2"/></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>
  <w:tbl>
    <w:tr><w:tc><w:p><w:r><w:t>题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>完整封面测试论文</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>赵六</w:t></w:r></w:p></w:tc></w:tr>
  </w:tbl>
  <w:p><w:r><w:t>摘要：完整封面的摘要。</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文段落。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/emblem.png"/>
</Relationships>`
	writeMinimalDocx(t, path, map[string][]byte{
		"[Content_Types].xml":          []byte(defaultContentTypes),
		"_rels/.rels":                  []byte(defaultRootRels),
		"word/styles.xml":              []byte(defaultStylesXML),
		"word/media/emblem.png":        []byte("PNG-EMBLEM"),
		"word/_rels/document.xml.rels": []byte(docRels),
		"word/document.xml":            []byte(docXML),
	})
}

func buildSeniorExemplarDocx(t *testing.T, path string) {
	t.Helper()
	var bodyProse strings.Builder
	for i := 0; i < 12; i++ {
		bodyProse.WriteString(`<w:p><w:r><w:t>这是一段很长的往届学长论文正文示例段落，用来触发成稿模式检测，包含充分的论述字数和研究分析与实验结果讨论，确保超过六十个中文字符长度阈值要求。</w:t></w:r></w:p>`)
	}
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture">
<w:body>
  <w:p><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill><a:blip r:embed="rId2"/></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>
  <w:tbl>
    <w:tr><w:tc><w:p><w:r><w:t>题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>学长的旧论文研究课题</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>姓名</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>张三</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>学号</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>20210001</w:t></w:r></w:p></w:tc></w:tr>
  </w:tbl>
  <w:p><w:r><w:t>摘要：学长摘要。</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>` + bodyProse.String() + `
  <w:sectPr/>
</w:body>
</w:document>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/>
</Relationships>`
	writeMinimalDocx(t, path, map[string][]byte{
		"[Content_Types].xml":          []byte(defaultContentTypes),
		"_rels/.rels":                  []byte(defaultRootRels),
		"word/styles.xml":              []byte(defaultStylesXML),
		"word/media/image1.png":        []byte("PNG-SCHOOL-EMBLEM"),
		"word/_rels/document.xml.rels": []byte(docRels),
		"word/document.xml":            []byte(docXML),
	})
}

func buildStandaloneAbstractTemplateDocx(t *testing.T, path string) {
	t.Helper()
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="32"/><w:b/></w:rPr><w:t>摘  要</w:t></w:r></w:p>
  <w:p><w:r><w:t>模板独立摘要正文。</w:t></w:r></w:p>
  <w:p><w:r><w:t>关键词</w:t></w:r></w:p>
  <w:p><w:r><w:t>关键词一；关键词二</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`
	writeMinimalDocx(t, path, map[string][]byte{
		"[Content_Types].xml":          []byte(defaultContentTypes),
		"_rels/.rels":                  []byte(defaultRootRels),
		"word/styles.xml":              []byte(defaultStylesXML),
		"word/_rels/document.xml.rels": []byte(docRels),
		"word/document.xml":            []byte(docXML),
	})
}

func buildInlineAbstractStudentDocx(t *testing.T, path string) {
	t.Helper()
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>摘要：这是学生同段写法的中文摘要正文。</w:t></w:r></w:p>
  <w:p><w:r><w:t>关键词：重构；测试</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文章节。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`
	writeMinimalDocx(t, path, map[string][]byte{
		"[Content_Types].xml":          []byte(defaultContentTypes),
		"_rels/.rels":                  []byte(defaultRootRels),
		"word/styles.xml":              []byte(defaultStylesXML),
		"word/_rels/document.xml.rels": []byte(docRels),
		"word/document.xml":            []byte(docXML),
	})
}

func TestStripImportedTemplateBookmarksRemovesCrossSectionOrphans(t *testing.T) {
	blocks := []string{
		`<w:p><w:bookmarkStart w:id="1" w:name="_Toc264712890"/><w:r><w:t>声明页正文</w:t></w:r></w:p>`,
		`<w:p><w:bookmarkStart w:id="2" w:name="_GoBack"></w:bookmarkStart><w:r><w:t>签字</w:t></w:r><w:bookmarkEnd w:id="2"/></w:p>`,
		`<w:p><w:r><w:t>尾部</w:t></w:r><w:bookmarkEnd w:id="99"></w:bookmarkEnd></w:p>`,
	}
	got := stripImportedTemplateBookmarks(blocks)
	joined := strings.Join(got, "")
	for _, forbidden := range []string{"bookmarkStart", "bookmarkEnd"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("expected all imported template bookmarks stripped, still found %q in %s", forbidden, joined)
		}
	}
	for _, wantText := range []string{"声明页正文", "签字", "尾部"} {
		if !strings.Contains(joined, wantText) {
			t.Fatalf("expected visible text %q preserved, got %s", wantText, joined)
		}
	}
}

func TestExtractSectionSkeletonStripsTemplateBookmarkMarkers(t *testing.T) {
	raw := `<w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:bookmarkStart w:id="1" w:name="_Toc1"/><w:r><w:t>摘 要</w:t></w:r><w:bookmarkEnd w:id="1"/><w:bookmarkEnd w:id="2"/><w:bookmarkEnd w:id="3"/></w:p>`
	sec := extractSectionSkeleton(raw, "摘要：", "摘要")
	if strings.Contains(sec.RawHeadingXML, "bookmarkStart") || strings.Contains(sec.RawHeadingXML, "bookmarkEnd") {
		t.Fatalf("expected template bookmarks stripped from section RawHeadingXML, got %s", sec.RawHeadingXML)
	}
	if !strings.Contains(sec.RawHeadingXML, "摘 要") {
		t.Fatalf("expected heading text preserved, got %s", sec.RawHeadingXML)
	}
}

func TestDetectStudentStructureHandlesOutOfOrderAnchorsWithoutPanic(t *testing.T) {
	cases := []struct {
		name     string
		docXML   string
		wantCN   string
		wantKWCN string
		wantEN   string
	}{
		{
			name: "toc_before_abstract_cn",
			docXML: `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>毕业论文题目</w:t></w:r></w:p>
  <w:p><w:r><w:t>目 录</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论....1</w:t></w:r></w:p>
  <w:p><w:r><w:t>摘 要</w:t></w:r></w:p>
  <w:p><w:r><w:t>这里是逆序场景下的中文摘要正文。</w:t></w:r></w:p>
  <w:p><w:r><w:t>关键词：逆序；测试；摘要</w:t></w:r></w:p>
  <w:p><w:r><w:t>Abstract</w:t></w:r></w:p>
  <w:p><w:r><w:t>This is out-of-order English abstract.</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文第一段内容。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`,
			wantCN:   "这里是逆序场景下的中文摘要正文。",
			wantKWCN: "逆序",
			wantEN:   "This is out-of-order English abstract.",
		},
		{
			name: "abstract_en_before_abstract_cn",
			docXML: `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>毕业论文题目</w:t></w:r></w:p>
  <w:p><w:r><w:t>Abstract</w:t></w:r></w:p>
  <w:p><w:r><w:t>English first abstract.</w:t></w:r></w:p>
  <w:p><w:r><w:t>摘 要</w:t></w:r></w:p>
  <w:p><w:r><w:t>中文摘要位于英文之后。</w:t></w:r></w:p>
  <w:p><w:r><w:t>关键词：中文；顺序</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:t>正文内容。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body>
</w:document>`,
			wantCN:   "中文摘要位于英文之后。",
			wantKWCN: "中文",
			wantEN:   "English first abstract.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stuPath := filepath.Join(t.TempDir(), "stu.docx")
			writeMinimalDocx(t, stuPath, map[string][]byte{
				"[Content_Types].xml": []byte(defaultContentTypes),
				"_rels/.rels":         []byte(defaultRootRels),
				"word/styles.xml":     []byte(defaultStylesXML),
				"word/document.xml":   []byte(tc.docXML),
			})
			st, err := DetectStudentFrontMatter(context.Background(), stuPath, "毕业论文题目", nil, nil)
			if err != nil {
				t.Fatalf("detectStudentStructure error = %v", err)
			}
			if st.AbstractCNEnd < st.AbstractCNStart {
				t.Fatalf("invalid CN abstract slice [%d:%d]", st.AbstractCNStart, st.AbstractCNEnd)
			}
			if st.KeywordsCNEnd < st.KeywordsCNStart {
				t.Fatalf("invalid CN keywords slice [%d:%d]", st.KeywordsCNStart, st.KeywordsCNEnd)
			}
			if st.AbstractENEnd < st.AbstractENStart {
				t.Fatalf("invalid EN abstract slice [%d:%d]", st.AbstractENStart, st.AbstractENEnd)
			}
			if st.KeywordsENEnd < st.KeywordsENStart {
				t.Fatalf("invalid EN keywords slice [%d:%d]", st.KeywordsENStart, st.KeywordsENEnd)
			}
			if !strings.Contains(strings.Join(st.AbstractCNText, "\n"), tc.wantCN) {
				t.Fatalf("AbstractCNText = %q, want substring %q", st.AbstractCNText, tc.wantCN)
			}
			if !strings.Contains(strings.Join(st.AbstractENText, "\n"), tc.wantEN) {
				t.Fatalf("AbstractENText = %q, want substring %q", st.AbstractENText, tc.wantEN)
			}
			if tc.wantKWCN != "" {
				found := false
				for _, kw := range st.KeywordsCNList {
					if strings.Contains(kw, tc.wantKWCN) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("KeywordsCNList = %v, want substring %q", st.KeywordsCNList, tc.wantKWCN)
				}
			}
		})
	}
}
