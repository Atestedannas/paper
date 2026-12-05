package templateapply

import (
	"fmt"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

// NormalizeAbstractLabelBold 把摘要节的标签/正文段落规范为不加粗：
//   - 中文「摘要：」段落      → 宋体 12pt 不加粗（标签与正文一致）
//   - 中文「关键词：」段落    → 宋体 12pt 不加粗（标签与正文一致）
//   - 英文「Key words:」段落 → 正文 Times New Roman 12pt 不加粗，仅标签 run 保留加粗
//
// 英文「Abstract:」段落的标签加粗 / 正文不加粗由 role plan 的
// splitEnglishAbstractLabel 负责，此处不重复处理，避免破坏 16pt 标签。
//
// 模板常通过段落级默认 run 属性（pPr/rPr 里的 <w:b/>）把整段涂粗，此时
// 逐个 run 上没有 <w:b/> 也会继承加粗；必须同时覆写继承层与 run 层。
// 幂等：已规范的文档逐字返回不变（repair gate 可重复运行）。
func NormalizeAbstractLabelBold(documentXML string) string {
	indexes := templateProfileDocElementPattern.FindAllStringIndex(documentXML, -1)
	if len(indexes) < 3 {
		return documentXML
	}
	anchor := -1
	for i, m := range indexes {
		seg := documentXML[m[0]:m[1]]
		if strings.HasPrefix(seg, "<w:p") && strings.HasPrefix(strings.TrimSpace(paragraphPlainText(seg)), "摘要") {
			anchor = i
			break
		}
	}
	if anchor < 0 {
		return documentXML
	}
	before := -1
	for i := anchor - 1; i >= 0; i-- {
		seg := documentXML[indexes[i][0]:indexes[i][1]]
		if strings.HasPrefix(seg, "<w:p") && strings.Contains(seg, "<w:sectPr") {
			before = i
			break
		}
	}
	after := -1
	for i := anchor + 1; i < len(indexes); i++ {
		seg := documentXML[indexes[i][0]:indexes[i][1]]
		if strings.HasPrefix(seg, "<w:p") && strings.Contains(seg, "<w:sectPr") {
			after = i
			break
		}
	}
	if before < 0 || after < 0 || after <= before+1 {
		return documentXML
	}
	patched := map[int]string{}
	for i := before + 1; i < after; i++ {
		m := indexes[i]
		seg := documentXML[m[0]:m[1]]
		if !strings.HasPrefix(seg, "<w:p") {
			continue
		}
		text := strings.TrimSpace(paragraphPlainText(seg))
		switch {
		case strings.HasPrefix(text, "摘要"), strings.HasPrefix(text, "关键词"):
			if next := ensureAbstractLabelNotBold(seg, false); next != seg {
				patched[i] = next
			}
		case strings.HasPrefix(text, "Key words"):
			if next := ensureAbstractLabelNotBold(seg, true); next != seg {
				patched[i] = next
			}
		}
	}
	if len(patched) == 0 {
		return documentXML
	}
	var b strings.Builder
	last := 0
	for i, m := range indexes {
		if next, ok := patched[i]; ok {
			b.WriteString(documentXML[last:m[0]])
			b.WriteString(next)
		} else {
			b.WriteString(documentXML[last:m[1]])
		}
		last = m[1]
	}
	b.WriteString(documentXML[last:])
	return b.String()
}

// ensureAbstractLabelNotBold 把单段摘要标签/正文写成宋体（英文段落 ascii 用
// Times New Roman）12pt 不加粗，并同步段落级默认 run 属性。keepLabelBold
// 为 true 时（英文 Key words），标签 run「Key words:」保留加粗。
func ensureAbstractLabelNotBold(paragraph string, keepLabelBold bool) string {
	style := paragraphStyle{
		eastAsiaFont: "宋体",
		asciiFont:    "宋体",
		hAnsiFont:    "宋体",
		fontSize:     "24",
		bold:         false,
		boldSet:      true,
	}
	if keepLabelBold {
		style.asciiFont = "Times New Roman"
		style.hAnsiFont = "Times New Roman"
	}
	next := applyParagraphStyle(paragraph, style)
	if !keepLabelBold {
		return next
	}
	labelStyle := paragraphStyle{
		eastAsiaFont: "宋体",
		asciiFont:    "Times New Roman",
		hAnsiFont:    "Times New Roman",
		fontSize:     "24",
		bold:         true,
		boldSet:      true,
	}
	return runPattern.ReplaceAllStringFunc(next, func(run string) string {
		if strings.Contains(run, "<w:instrText") || strings.Contains(run, "<w:fldChar") {
			return run
		}
		if strings.HasPrefix(strings.TrimSpace(paragraphPlainText(run)), "Key words:") {
			return applyRunProperties(run, labelStyle)
		}
		return run
	})
}

// NormalizeAbstractLabelBoldInFile applies the abstract label/body bold
// normalisation to a saved DOCX on disk. Like the blank-paragraph cleanup it
// runs after every deterministic verification has finished, so it only affects
// the final presentation layer. Returns the number of rewritten paragraphs
// (0 means the document was already compliant).
func NormalizeAbstractLabelBoldInFile(path string) (int, error) {
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	before := string(content)
	after := NormalizeAbstractLabelBold(before)
	if after == before {
		return 0, nil
	}
	pkg.Set(documentTarget, []byte(after))
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return countRewrittenAbstractLabelParagraphs(before, after), nil
}

// countRewrittenAbstractLabelParagraphs reports how many paragraph element
// spans differ between the two documents.
func countRewrittenAbstractLabelParagraphs(before, after string) int {
	beforeEls := templateProfileDocElementPattern.FindAllString(before, -1)
	afterEls := templateProfileDocElementPattern.FindAllString(after, -1)
	if len(beforeEls) != len(afterEls) {
		return 0
	}
	changed := 0
	for i := range beforeEls {
		if beforeEls[i] != afterEls[i] {
			changed++
		}
	}
	return changed
}
