package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const footnotesPartPath = "word/footnotes.xml"

var (
	footnoteElementPattern = regexp.MustCompile(`(?s)<w:footnote\b([^>]*)>.*?</w:footnote>`)
	footnoteTypeAttrPat    = regexp.MustCompile(`\bw:type="([^"]+)"`)
	footnoteIDAttrPat      = regexp.MustCompile(`\bw:id="([^"]+)"`)
	footnoteParaPattern    = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
)

// FormatFootnotesInDOCX 统一 word/footnotes.xml 中真实脚注正文的字体、字号（默认小五 18 half-pt）、
// 单倍行距、左对齐与零缩进，严格跳过分隔符节点（separator / continuationSeparator / id=-1,0）
// 以及含 <w:footnoteRef/> / 域代码 / 公式 / 图片的 run，保证内容与 NoteBindings 哈希 100% 守恒且幂等。
func FormatFootnotesInDOCX(ctx context.Context, path string, profile *templateprofile.Profile) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	raw, ok := pkg.Get(footnotesPartPath)
	if !ok || len(raw) == 0 {
		return 0, nil
	}
	updated, changed := FormatFootnotesXML(string(raw), profile)
	if changed == 0 || updated == string(raw) {
		return 0, nil
	}
	if err := pkg.Set(footnotesPartPath, []byte(updated)); err != nil {
		return 0, fmt.Errorf("update %s: %w", footnotesPartPath, err)
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return changed, nil
}

// FormatFootnotesXML 在内存 XML 上执行原生脚注段落与文本 run 的样式统一。
func FormatFootnotesXML(footnotesXML string, profile *templateprofile.Profile) (string, int) {
	if strings.TrimSpace(footnotesXML) == "" || !strings.Contains(footnotesXML, "<w:footnote") {
		return footnotesXML, 0
	}
	style := resolveFootnoteParagraphStyle(profile)
	changes := 0
	updated := footnoteElementPattern.ReplaceAllStringFunc(footnotesXML, func(block string) string {
		openEnd := strings.Index(block, ">")
		if openEnd < 0 {
			return block
		}
		openAttrs := block[:openEnd]
		if m := footnoteTypeAttrPat.FindStringSubmatch(openAttrs); len(m) == 2 {
			ft := strings.ToLower(strings.TrimSpace(m[1]))
			if ft == "separator" || ft == "continuationseparator" || ft == "continuationnotice" {
				return block
			}
		}
		if m := footnoteIDAttrPat.FindStringSubmatch(openAttrs); len(m) == 2 {
			id := strings.TrimSpace(m[1])
			if id == "-1" || id == "0" {
				return block
			}
		}
		next := footnoteParaPattern.ReplaceAllStringFunc(block, func(pXML string) string {
			if strings.Contains(pXML, "<w:sectPr") {
				return pXML
			}
			styled := applyParagraphProperties(pXML, style)
			styled = runPattern.ReplaceAllStringFunc(styled, func(run string) string {
				for _, skip := range []string{"<w:footnoteRef", "<w:fldChar", "<w:instrText", "<m:oMath", "<w:drawing", "<w:pict"} {
					if strings.Contains(run, skip) {
						return run
					}
				}
				rStyle := style
				txt := paragraphPlainText(run)
				if !templateprofile.FontSlotApplies("FontASCII", txt) {
					rStyle.asciiFont = ""
				}
				if !templateprofile.FontSlotApplies("FontHAnsi", txt) {
					rStyle.hAnsiFont = ""
				}
				if !templateprofile.FontSlotApplies("FontEastAsia", txt) {
					rStyle.eastAsiaFont = ""
				}
				return applyRunProperties(run, rStyle)
			})
			if styled != pXML {
				changes++
			}
			return styled
		})
		return next
	})
	return updated, changes
}

func resolveFootnoteParagraphStyle(profile *templateprofile.Profile) paragraphStyle {
	zero := 0
	style := paragraphStyle{
		eastAsiaFont:   "宋体",
		asciiFont:      "Times New Roman",
		hAnsiFont:      "Times New Roman",
		fontSize:       "18", // 小五 9pt
		complexSize:    "18",
		alignment:      "left",
		line:           "240",
		lineRule:       "auto",
		firstLineChars: &zero,
		firstLineTwips: &zero,
		leftChars:      &zero,
		leftTwips:      &zero,
		beforeTwips:    &zero,
		afterTwips:     &zero,
		beforeLines:    &zero,
		afterLines:     &zero,
		bold:           false,
		boldSet:        true,
		italicSet:      false,
	}
	if profile == nil || len(profile.Styles) == 0 {
		return style
	}
	if bodyRule, ok := resolveTemplateProfileStyle(profile.Styles, "body"); ok {
		if bodyRule.FontEastAsia != "" {
			style.eastAsiaFont = bodyRule.FontEastAsia
		}
		if bodyRule.FontASCII != "" {
			style.asciiFont = bodyRule.FontASCII
			style.hAnsiFont = bodyRule.FontASCII
		}
		if bodyRule.FontHAnsi != "" {
			style.hAnsiFont = bodyRule.FontHAnsi
		}
	}
	for _, key := range []string{"footnote", "footnote_text"} {
		rule, ok := profile.Styles[key]
		if !ok {
			continue
		}
		executable, _ := templateprofile.ExecutableStyle(rule)
		if executable.FontEastAsia != "" {
			style.eastAsiaFont = executable.FontEastAsia
		}
		if executable.FontASCII != "" {
			style.asciiFont = executable.FontASCII
			style.hAnsiFont = executable.FontASCII
		}
		if executable.FontHAnsi != "" {
			style.hAnsiFont = executable.FontHAnsi
		}
		if executable.FontSizeHalfPt != "" {
			style.fontSize = executable.FontSizeHalfPt
			style.complexSize = executable.FontSizeHalfPt
		}
		if executable.Alignment != "" {
			style.alignment = executable.Alignment
		}
		if executable.Line != "" {
			style.line = executable.Line
			if executable.LineRule != "" {
				style.lineRule = executable.LineRule
			}
		}
		if executable.BoldSet {
			style.bold = executable.Bold
			style.boldSet = true
		}
		break
	}
	return style
}
