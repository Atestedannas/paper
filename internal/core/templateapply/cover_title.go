package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	coverTitleUnderlinePattern = regexp.MustCompile(`<w:u\b[^>]*/>`)
	coverTitleTablePattern     = regexp.MustCompile(`(?s)<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	coverTitleParagraphPattern = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>`)
	coverInfoRowPattern        = regexp.MustCompile(`(?s)<w:tr(?:\s[^>]*)?>.*?</w:tr>`)
	coverInfoCellPattern       = regexp.MustCompile(`(?s)<w:tc(?:\s[^>]*)?>.*?</w:tc>`)
	coverDateTextPattern       = regexp.MustCompile(`^\s*(?:19|20)\d{2}\s*年(?:\s*\d{1,2}\s*月)?(?:\s*\d{1,2}\s*日)?\s*$`)
	coverBoundaryChapterPat    = regexp.MustCompile(`^(?:第[一1]章|1[^\d.])`)
	coverTitleExactLabel       = "题目"
	coverInfoFieldKeywords     = []string{
		"学院", "院系", "专业", "班级", "年级", "学号", "姓名", "指导教师", "指导老师", "导师", "日期", "完成日期",
	}
)

// coverTitleStyle is the school-standard cover thesis-title rule:
// 宋体（保留原字体）、二号（22pt = 44 half-points）、加粗、居中、无下划线。
// The template cover instruction states: 要求：宋体、二号、加粗。
func coverZeroIntPtr() *int { v := 0; return &v }

var coverTitleStyle = paragraphStyle{
	ruleID:         "cqrwst-cover-title-normalize",
	message:        "封面论文题目统一为 22pt 加粗居中（模板二号要求）",
	fontSize:       "44",
	complexSize:    "44",
	bold:           true,
	boldSet:        true,
	alignment:      "center",
	firstLineTwips: coverZeroIntPtr(),
	firstLineChars: coverZeroIntPtr(),
	leftTwips:      coverZeroIntPtr(),
	leftChars:      coverZeroIntPtr(),
	rightTwips:     coverZeroIntPtr(),
	rightChars:     coverZeroIntPtr(),
}

// NormalizeCoverTitleFormat rewrites the cover thesis-title table so every
// non-empty paragraph (the「题目」label and the thesis title lines) is forced
// to 22pt bold centered with underlining removed. Empty placeholder rows are
// preserved to avoid breaking the template layout. Idempotent.
func NormalizeCoverTitleFormat(ctx context.Context, path string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, count := normalizeCoverTitleToDocumentXML(string(content))
	if count == 0 {
		return 0, nil
	}
	pkg.Set(documentTarget, []byte(updated))
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return count, nil
}

func normalizeCoverTitleToDocumentXML(documentXML string) (string, int) {
	updated := documentXML
	matched := false
	count := 0
	// Locate the FIRST table whose cell text is exactly「题目」— that is the
	// cover thesis-title table (it appears early in the document, before the
	// college/info table and any body tables).
	updated = coverTitleTablePattern.ReplaceAllStringFunc(updated, func(tbl string) string {
		if matched {
			return tbl
		}
		paragraphs := coverTitleParagraphPattern.FindAllString(tbl, -1)
		for _, p := range paragraphs {
			text := strings.TrimSpace(extractParagraphText(p))
			if text == "" {
				continue
			}
			if text == coverTitleExactLabel {
				matched = true
			}
		}
		if !matched {
			return tbl
		}
		for _, p := range paragraphs {
			text := strings.TrimSpace(extractParagraphText(p))
			if text == "" {
				// Keep empty placeholder rows (e.g. the label-cell spacer) untouched.
				continue
			}
			patched := applyParagraphStyle(p, coverTitleStyle)
			patched = coverTitleUnderlinePattern.ReplaceAllString(patched, "")
			if patched != p {
				tbl = strings.Replace(tbl, p, patched, 1)
				count++
			}
		}
		return tbl
	})
	return updated, count
}

func coverStyleRuleToParagraphStyle(ruleID, message string, rule templateprofile.StyleRule, fallback templateprofile.StyleRule, defaultAlign string) paragraphStyle {
	pick := func(a, b string) string {
		if strings.TrimSpace(a) != "" {
			return strings.TrimSpace(a)
		}
		return strings.TrimSpace(b)
	}
	st := paragraphStyle{
		ruleID:         ruleID,
		message:        message,
		eastAsiaFont:   pick(rule.FontEastAsia, fallback.FontEastAsia),
		asciiFont:      pick(rule.FontASCII, fallback.FontASCII),
		hAnsiFont:      pick(rule.FontASCII, fallback.FontASCII),
		fontSize:       pick(rule.FontSizeHalfPt, fallback.FontSizeHalfPt),
		complexSize:    pick(rule.ComplexSizeHalfPt, pick(rule.FontSizeHalfPt, pick(fallback.ComplexSizeHalfPt, fallback.FontSizeHalfPt))),
		alignment:      pick(rule.Alignment, defaultAlign),
		firstLineTwips: coverZeroIntPtr(),
		firstLineChars: coverZeroIntPtr(),
		leftTwips:      coverZeroIntPtr(),
		leftChars:      coverZeroIntPtr(),
		rightTwips:     coverZeroIntPtr(),
		rightChars:     coverZeroIntPtr(),
	}
	if rt := strings.TrimSpace(rule.RightTwips); rt != "" {
		if v, ok := parseTemplateProfileInt(rt); ok {
			st.rightTwips = &v
			st.rightChars = nil
		}
	} else if rc := strings.TrimSpace(rule.RightChars); rc != "" {
		if v, ok := parseTemplateProfileInt(rc); ok {
			st.rightChars = &v
			st.rightTwips = nil
		}
	}
	if rule.BoldSet {
		st.bold = rule.Bold
		st.boldSet = true
	} else if fallback.BoldSet {
		st.bold = fallback.Bold
		st.boldSet = true
	}
	return st
}

func hasAnyCoverStyleSpec(rule templateprofile.StyleRule) bool {
	return strings.TrimSpace(rule.FontSizeHalfPt) != "" ||
		strings.TrimSpace(rule.FontEastAsia) != "" ||
		strings.TrimSpace(rule.Alignment) != "" ||
		rule.BoldSet
}

func isCoverRegionEndBoundary(compactText string) bool {
	if compactText == "" {
		return false
	}
	lower := strings.ToLower(compactText)
	switch lower {
	case "摘要", "中文摘要", "abstract", "目录", "目次", "contents", "tableofcontents":
		return true
	}
	if strings.HasPrefix(compactText, "摘要：") || strings.HasPrefix(compactText, "摘要:") ||
		strings.HasPrefix(lower, "abstract:") || strings.HasPrefix(lower, "abstract：") {
		return true
	}
	return coverBoundaryChapterPat.MatchString(compactText)
}

func isCoverInfoTableXML(tblXML string) bool {
	rows := coverInfoRowPattern.FindAllString(tblXML, -1)
	if len(rows) < 2 {
		return false
	}
	labelHits := 0
	twoColRows := 0
	for _, row := range rows {
		cells := coverInfoCellPattern.FindAllString(row, -1)
		if len(cells) != 2 {
			continue
		}
		twoColRows++
		leftTxt := strings.Join(strings.Fields(extractParagraphText(cells[0])), "")
		if leftTxt == coverTitleExactLabel {
			// 排除封面“题目”标题表
			return false
		}
		for _, kw := range coverInfoFieldKeywords {
			if leftTxt == kw || strings.Contains(leftTxt, kw) {
				labelHits++
				break
			}
		}
	}
	return twoColRows >= 2 && labelHits >= 3
}

// NormalizeCoverInfoTableAndDateFormat 按模板规则就地精修封面信息表（左列标签分散对齐、右列填值居中并清零缩进，
// 保留填值下划线边框与原文文字）以及封面日期段落格式（仅调对齐/字体/字号/加粗与零缩进，绝不修改或编造日期文字）。
func NormalizeCoverInfoTableAndDateFormat(ctx context.Context, path string, profile *templateprofile.Profile) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, count := normalizeCoverInfoTableAndDateInXML(string(content), profile)
	if count == 0 || updated == string(content) {
		return 0, nil
	}
	if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
		return 0, err
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return count, nil
}

func normalizeCoverInfoTableAndDateInXML(documentXML string, profile *templateprofile.Profile) (string, int) {
	if profile == nil || strings.TrimSpace(documentXML) == "" {
		return documentXML, 0
	}
	labelRule := profile.Styles["cover_field_label"]
	valueRule := profile.Styles["cover_field"]
	dateRule := profile.Styles["cover_date"]
	applyInfoTable := hasAnyCoverStyleSpec(labelRule) || hasAnyCoverStyleSpec(valueRule)
	applyDate := hasAnyCoverStyleSpec(dateRule)
	if !applyInfoTable && !applyDate {
		return documentXML, 0
	}

	labelStyle := coverStyleRuleToParagraphStyle(
		"cover-info-label-normalize",
		"封面信息表左列标签按模板样式精修",
		labelRule,
		valueRule,
		"distribute",
	)
	valueStyle := coverStyleRuleToParagraphStyle(
		"cover-info-value-normalize",
		"封面信息表右列填值按模板样式精修",
		valueRule,
		labelRule,
		"center",
	)
	dateStyle := coverStyleRuleToParagraphStyle(
		"cover-date-normalize",
		"封面日期段落按模板格式归整（不改文字）",
		dateRule,
		templateprofile.StyleRule{},
		"center",
	)
	// 若模板显式声明了封面日期首行缩进（如南开模板 firstLineChars=200），尊重模板值不强行清零
	if v, err := strconv.Atoi(strings.TrimSpace(dateRule.FirstLineChars)); err == nil && strings.TrimSpace(dateRule.FirstLineChars) != "" {
		dateStyle.firstLineChars = &v
		if tw := strings.TrimSpace(dateRule.FirstLineTwips); tw == "" {
			dateStyle.firstLineTwips = nil
		}
	}
	if v, err := strconv.Atoi(strings.TrimSpace(dateRule.FirstLineTwips)); err == nil && strings.TrimSpace(dateRule.FirstLineTwips) != "" {
		dateStyle.firstLineTwips = &v
	}

	inCover := true
	infoTableDone := false
	count := 0
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		if !inCover {
			return elem
		}
		if strings.HasPrefix(elem, "<w:p") {
			txt := extractParagraphText(elem)
			compact := strings.Join(strings.Fields(txt), "")
			if isCoverRegionEndBoundary(compact) {
				inCover = false
				return elem
			}
			if applyDate && !strings.Contains(elem, "<w:drawing") && !strings.Contains(elem, "<w:pict") && coverDateTextPattern.MatchString(txt) {
				patched := applyParagraphStyle(elem, dateStyle)
				if patched != elem {
					count++
					return patched
				}
			}
			return elem
		}
		if applyInfoTable && !infoTableDone && strings.HasPrefix(elem, "<w:tbl") && isCoverInfoTableXML(elem) {
			infoTableDone = true
			localValueStyle := valueStyle
			if !localValueStyle.boldSet {
				boldVals, plainVals := 0, 0
				for _, row := range coverInfoRowPattern.FindAllString(elem, -1) {
					cells := coverInfoCellPattern.FindAllString(row, -1)
					if len(cells) != 2 {
						continue
					}
					if strings.TrimSpace(extractParagraphText(cells[1])) == "" {
						continue
					}
					if tblExplicitBoldTagPat.MatchString(cells[1]) {
						boldVals++
					} else {
						plainVals++
					}
				}
				if boldVals > 0 && plainVals >= boldVals {
					localValueStyle.bold = false
					localValueStyle.boldSet = true
				}
			}
			tblChanged := 0
			patchedTbl := coverInfoRowPattern.ReplaceAllStringFunc(elem, func(row string) string {
				cells := coverInfoCellPattern.FindAllStringIndex(row, -1)
				if len(cells) != 2 {
					return row
				}
				var out strings.Builder
				out.Grow(len(row))
				cursor := 0
				for ci, span := range cells {
					if span[0] > cursor {
						out.WriteString(row[cursor:span[0]])
					}
					cellXML := row[span[0]:span[1]]
					targetStyle := labelStyle
					if ci == 1 {
						targetStyle = localValueStyle
					}
					newCell := coverTitleParagraphPattern.ReplaceAllStringFunc(cellXML, func(p string) string {
						if strings.TrimSpace(extractParagraphText(p)) == "" {
							return p
						}
						np := applyParagraphStyle(p, targetStyle)
						if np != p {
							tblChanged++
						}
						return np
					})
					out.WriteString(newCell)
					cursor = span[1]
				}
				if cursor < len(row) {
					out.WriteString(row[cursor:])
				}
				return out.String()
			})
			if tblChanged > 0 {
				count += tblChanged
				return patchedTbl
			}
		}
		return elem
	})
	return updated, count
}
