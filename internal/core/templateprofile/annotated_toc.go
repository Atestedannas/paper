package templateprofile

import (
	"regexp"
	"strconv"
	"strings"
)

var annotatedTOCPlaceholder = regexp.MustCompile(`^([一二三四五六七八九十]+、|[（(][一二三四五六七八九十]+[）)]|[1-9][0-9]*[.．])\*{3,}(?:[（(]([^（）()]+)[）)])?[.．·…]*$`)
var annotatedTOCFormat = regexp.MustCompile(`^(黑体|宋体|楷体|仿宋)(小?[一二三四五六七八九1-9])号?[，,、](顶格|(?:首行)?缩进([一二三四五六七八九两0-9]+)(?:字符|格))$`)
var annotatedTOCFirstLine = regexp.MustCompile(`<w:ind\b[^>]*\bw:firstLine(?:Chars)?\s*=`)
var annotatedTOCOtherIndent = regexp.MustCompile(`<w:ind\b[^>]*\bw:(?:left|start|hanging)(?:Chars)?\s*=`)
var annotatedTOCPageTail = regexp.MustCompile(`^[.．·…]*(?:[0-9]+|[IVXLCDMivxlcdm]+)$`)

type annotatedTOCEntry struct {
	index, level, indent        int
	styleID, font, size, source string
	firstLine                   bool
}

// annotatedTOCEntries recognizes a complete teaching hierarchy, never an
// isolated numbered title or a level guessed from its page-number cache.
func annotatedTOCEntries(paras []paragraph, native map[string]string) map[int]annotatedTOCEntry {
	result := map[int]annotatedTOCEntry{}
	var region []annotatedTOCEntry
	active, ambiguous := false, false
	flush := func() {
		defer func() { region, ambiguous = nil, false }()
		notes := map[int]annotatedTOCEntry{}
		styleID := ""
		for _, row := range region {
			if styleID == "" {
				styleID = row.styleID
			}
			if styleID == "" || row.styleID != styleID || native[styleID] != "toc_entry" {
				return
			}
			if row.source == "" {
				continue
			}
			if previous, exists := notes[row.level]; exists && (previous.font != row.font || previous.size != row.size || previous.indent != row.indent) {
				return
			}
			if _, exists := notes[row.level]; !exists {
				notes[row.level] = row
			}
		}
		one, two, three := notes[1], notes[2], notes[3]
		if ambiguous || len(notes) != 3 || one.index >= two.index || two.index >= three.index || one.indent != 0 || two.indent <= 0 || three.indent <= two.indent {
			return
		}
		for _, row := range region {
			note := notes[row.level]
			row.font, row.size, row.indent, row.source = note.font, note.size, note.indent, note.source
			row.firstLine = note.firstLine
			result[row.index] = row
		}
	}
	for index, para := range paras {
		key := classifyParagraph(templateHeadingText(para.Text))
		if key == "toc_title" || key == "toc_title_en" {
			flush()
			active = true
			continue
		}
		if !active || strings.TrimSpace(para.Text) == "" {
			continue
		}
		if _, nativeTOC := tocStyleKey(para.XML, native); !nativeTOC && !hasManualTOCPageResult(para) && !hasTOCLeader(para.Text) {
			flush()
			active = false
			continue
		}
		runs := strings.Join(runElementPattern.FindAllString(para.XML, -1), "")
		tabs := visibleTOCTab.FindAllStringIndex(runs, -1)
		if len(tabs) == 0 || !annotatedTOCPageTail.MatchString(normalizeLabel(extractText(runs[tabs[len(tabs)-1][1]:]))) {
			continue
		}
		text := normalizeLabel(extractText(runs[:tabs[len(tabs)-1][0]]))
		match := annotatedTOCPlaceholder.FindStringSubmatch(text)
		if len(match) == 0 {
			continue
		}
		style := paragraphStyleIDPattern.FindStringSubmatch(para.XML)
		if len(style) != 2 {
			ambiguous = true
			continue
		}
		level := 1
		if strings.HasPrefix(match[1], "（") || strings.HasPrefix(match[1], "(") {
			level = 2
		} else if match[1][0] >= '0' && match[1][0] <= '9' {
			level = 3
		}
		row := annotatedTOCEntry{index: index, level: level, styleID: style[1], firstLine: annotatedTOCFirstLine.MatchString(para.XML) && !annotatedTOCOtherIndent.MatchString(para.XML)}
		if match[2] != "" {
			format := annotatedTOCFormat.FindStringSubmatch(match[2])
			if len(format) == 0 || !templateFormatNote.MatchString(match[2]) {
				ambiguous = true
				continue
			}
			size := strings.NewReplacer("1", "一", "2", "二", "3", "三", "4", "四", "5", "五", "6", "六", "7", "七", "8", "八", "9", "九").Replace(format[2])
			row.font, row.size, row.source = format[1], normativeHalfPoints[size], para.Text
			if format[3] != "顶格" {
				if indent, err := strconv.Atoi(format[4]); err == nil {
					row.indent = indent
				} else {
					row.indent = map[string]int{"一": 1, "二": 2, "两": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}[format[4]]
				}
				if row.indent <= 0 || !annotatedTOCFirstLine.MatchString(para.XML) || annotatedTOCOtherIndent.MatchString(para.XML) {
					ambiguous = true
				}
			}
			if row.size == "" {
				ambiguous = true
			}
		}
		region = append(region, row)
	}
	flush()
	return result
}

func applyAnnotatedTOCRequirements(profile *Profile, entries map[int]annotatedTOCEntry) {
	selected, conflicts := map[string]annotatedTOCEntry{}, map[string]bool{}
	for index, entry := range entries {
		key := "toc_entry"
		if entry.level > 1 {
			key += "_" + strconv.Itoa(entry.level)
		}
		for _, source := range profile.Styles[key].Sources {
			if source.ParagraphIndex != index+1 {
				continue
			}
			old, exists := selected[key]
			if exists && (old.font != entry.font || old.size != entry.size || old.indent != entry.indent) {
				conflicts[key] = true
			}
			if !exists || entry.index < old.index {
				selected[key] = entry
			}
		}
	}
	for key, entry := range selected {
		if conflicts[key] {
			old := profile.Styles[key]
			rule := StyleRule{Label: key, SampleCount: old.SampleCount, Sources: old.Sources, ReviewRequired: true, SelectionEvidence: "conflicting_annotated_toc_hierarchies", PropertyEvidence: map[string]PropertyEvidence{}}
			for _, name := range []string{"FontEastAsia", "FontSizeHalfPt", "FirstLineChars", "FirstLineTwips"} {
				rule.PropertyEvidence[name] = PropertyEvidence{State: "conflict", Source: "annotated_toc_hierarchy_conflict; see original paragraph sources"}
			}
			profile.Styles[key] = rule
			continue
		}
		old := profile.Styles[key]
		rule := StyleRule{Label: key, FontEastAsia: entry.font, FontSizeHalfPt: entry.size, SampleCount: old.SampleCount, Sources: old.Sources, Confidence: old.Confidence,
			SelectionEvidence: "explicit_annotated_toc_hierarchy_over_reused_native_style", PropertyEvidence: map[string]PropertyEvidence{}}
		properties := map[string]string{"FontEastAsia": rule.FontEastAsia, "FontSizeHalfPt": rule.FontSizeHalfPt, "FontEastAsiaTheme": ""}
		// "顶格" alone does not identify a left/hanging/first-line XML property.
		// Retain target geometry unless the teaching sample supplies that kind.
		if entry.firstLine {
			rule.FirstLineChars = strconv.Itoa(entry.indent * 100)
			properties["FirstLineChars"], properties["FirstLineTwips"] = rule.FirstLineChars, ""
		}
		for name, value := range properties {
			rule.PropertyEvidence[name] = PropertyEvidence{State: "resolved", Value: value, Source: "explicit_requirement: " + entry.source}
		}
		profile.Styles[key] = rule
	}
}
