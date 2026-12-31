package templateprofile

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	footnoteSampleElementPat   = regexp.MustCompile(`(?s)<w:footnote\b([^>]*)>.*?</w:footnote>`)
	footnoteSampleTypeAttrPat  = regexp.MustCompile(`\bw:type="([^"]+)"`)
	footnoteSampleIDAttrPat    = regexp.MustCompile(`\bw:id="([^"]+)"`)
	footnoteSampleParaPat      = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	tblSampleElementPat        = regexp.MustCompile(`(?s)<w:tbl\b[^>]*>.*?</w:tbl>`)
	tblSamplePrPat             = regexp.MustCompile(`(?s)<w:tblPr\b[^>]*>.*?</w:tblPr>`)
	tblSampleCellMarPat        = regexp.MustCompile(`(?s)<w:tblCellMar\b[^>]*>.*?</w:tblCellMar>`)
	tblSampleCellMarSidePat    = regexp.MustCompile(`<w:(top|bottom|left|right|start|end)\b[^>]*\bw:w="(\d+)"`)
	tblSampleRowPat            = regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	tblSampleCellPat           = regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
)

// sampleTemplateFootnoteStyle 从模板 word/footnotes.xml 的真实脚注段落采样字体、字号、行距、对齐与加粗属性。
// 若 profile.Styles["footnote"] 已存在显式权威规则（explicit_requirement / user_reviewed_requirement），则保留不覆盖。
func sampleTemplateFootnoteStyle(profile *Profile, parts templateParts, themeFonts themeFontResolver, definitions styleDefinitionSet, numbering *NumberingProfile) {
	if profile == nil || strings.TrimSpace(parts.Footnotes.XML) == "" || !strings.Contains(parts.Footnotes.XML, "<w:footnote") {
		return
	}
	if existing, ok := profile.Styles["footnote"]; ok && hasAuthoritativeFootnoteRule(existing) {
		return
	}
	footnotesXML := materializeThemeFonts(parts.Footnotes.XML, themeFonts)
	var samples []StyleRule
	for _, block := range footnoteSampleElementPat.FindAllString(footnotesXML, -1) {
		openEnd := strings.Index(block, ">")
		if openEnd < 0 {
			continue
		}
		attrs := block[:openEnd]
		if m := footnoteSampleTypeAttrPat.FindStringSubmatch(attrs); len(m) == 2 {
			ft := strings.ToLower(strings.TrimSpace(m[1]))
			if ft == "separator" || ft == "continuationseparator" || ft == "continuationnotice" {
				continue
			}
		}
		if m := footnoteSampleIDAttrPat.FindStringSubmatch(attrs); len(m) == 2 {
			id := strings.TrimSpace(m[1])
			if id == "-1" || id == "0" {
				continue
			}
		}
		for _, pXML := range footnoteSampleParaPat.FindAllString(block, -1) {
			txt := strings.TrimSpace(extractText(pXML))
			if txt == "" {
				continue
			}
			style := extractEffectiveParagraphStyle("footnote", pXML, definitions, numbering)
			style = extractRepresentativeRunStyleWithDefinitions("footnote", pXML, style, definitions.Resolved)
			style = resolveEffectiveFormatting(style, pXML, definitions, numbering)
			style.Bold, style.BoldSet, style.BoldEvidence = resolveParagraphBold(pXML, definitions)
			style.Label = "footnote"
			style.SampleCount = 1
			samples = append(samples, style)
		}
	}
	if len(samples) == 0 {
		return
	}
	agg := aggregateStyleRules("footnote", samples)
	if agg.PropertyEvidence == nil {
		agg.PropertyEvidence = map[string]PropertyEvidence{}
	}
	setResolved := func(prop, val string) {
		if strings.TrimSpace(val) == "" {
			return
		}
		if _, exists := agg.PropertyEvidence[prop]; !exists {
			agg.PropertyEvidence[prop] = PropertyEvidence{
				Value:  val,
				State:  "resolved",
				Source: "template_footnote_sample",
			}
		}
	}
	setResolved("FontEastAsia", agg.FontEastAsia)
	setResolved("FontASCII", agg.FontASCII)
	setResolved("FontHAnsi", agg.FontHAnsi)
	setResolved("FontSizeHalfPt", agg.FontSizeHalfPt)
	setResolved("Alignment", agg.Alignment)
	setResolved("Line", agg.Line)
	setResolved("LineRule", agg.LineRule)
	if agg.BoldSet {
		setResolved("Bold", strconv.FormatBool(agg.Bold))
	}
	if agg.FontEastAsia != "" || agg.FontASCII != "" || agg.FontSizeHalfPt != "" || agg.Alignment != "" || agg.Line != "" {
		if profile.Styles == nil {
			profile.Styles = map[string]StyleRule{}
		}
		profile.Styles["footnote"] = agg
	}
}

func hasAuthoritativeFootnoteRule(rule StyleRule) bool {
	for _, ev := range rule.PropertyEvidence {
		if IsAuthoritativeRequirement(ev) {
			return true
		}
	}
	return false
}

// sampleTemplateTableCellMargins 从模板范例数据表（跳过封面表/单行表）提取多数一致的 <w:tblCellMar> 写入 RulePack。
func sampleTemplateTableCellMargins(profile *Profile, documentXML string) {
	if profile == nil || profile.RulePack.TableCellMarginSet || !strings.Contains(documentXML, "<w:tblCellMar") {
		return
	}
	type marTuple struct{ top, bottom, left, right int }
	counts := map[marTuple]int{}
	bestCount := 0
	var best marTuple
	for _, tbl := range tblSampleElementPat.FindAllString(documentXML, -1) {
		rows := tblSampleRowPat.FindAllString(tbl, -1)
		if len(rows) < 2 {
			continue
		}
		firstCells := tblSampleCellPat.FindAllString(rows[0], -1)
		if len(firstCells) < 2 {
			continue
		}
		plain := extractText(tbl)
		if strings.Contains(plain, "指导教师") && strings.Contains(plain, "学号") {
			continue
		}
		tblPr := tblSamplePrPat.FindString(tbl)
		marXML := tblSampleCellMarPat.FindString(tblPr)
		if marXML == "" {
			continue
		}
		var m marTuple
		hasAny := false
		for _, sm := range tblSampleCellMarSidePat.FindAllStringSubmatch(marXML, -1) {
			if len(sm) != 3 {
				continue
			}
			v, err := strconv.Atoi(sm[2])
			if err != nil || v < 0 || v > 360 {
				continue
			}
			hasAny = true
			switch sm[1] {
			case "top":
				m.top = v
			case "bottom":
				m.bottom = v
			case "left", "start":
				m.left = v
			case "right", "end":
				m.right = v
			}
		}
		if !hasAny {
			continue
		}
		counts[m]++
		if counts[m] > bestCount {
			bestCount = counts[m]
			best = m
		}
	}
	if bestCount > 0 {
		profile.RulePack.TableCellMarginTopTwips = best.top
		profile.RulePack.TableCellMarginBottomTwips = best.bottom
		profile.RulePack.TableCellMarginLeftTwips = best.left
		profile.RulePack.TableCellMarginRightTwips = best.right
		profile.RulePack.TableCellMarginSet = true
	}
}
