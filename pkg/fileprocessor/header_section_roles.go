package fileprocessor

import (
	"encoding/xml"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperparse"
)

var strictFrontMatterListLabels = []string{
	"插图清单", "附图清单", "图清单", "图目录", "附表清单", "表清单", "表目录",
	"符号和缩略语说明", "符号与缩略语说明", "符号说明", "缩略语说明", "缩略语表",
	"list of figures", "list of tables", "list of symbols", "list of abbreviations",
}

var strictSectionParagraphs = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
var strictSectionRevisions = regexp.MustCompile(`<w:(?:ins|del|moveFrom|moveTo)\b`)

func strictSectionOpeningParagraph(fragment string) string {
	for _, raw := range strictSectionParagraphs.FindAllString(fragment, -1) {
		if strings.TrimSpace(strings.Join(extractDocxTextNodes(raw), "")) != "" {
			return raw
		}
	}
	return ""
}

func isStrictFrontMatterListLabel(compact string) bool {
	return strictFrontMatterListKey(compact) != ""
}

func strictFrontMatterListKey(title string) string {
	switch strings.ToLower(strings.Join(strings.Fields(title), "")) {
	case "插图清单", "附图清单", "图清单", "图目录", "listoffigures":
		return "figures"
	case "附表清单", "表清单", "表目录", "listoftables":
		return "tables"
	case "符号和缩略语说明", "符号与缩略语说明":
		return "symbols_and_abbreviations"
	case "符号说明", "listofsymbols":
		return "symbols"
	case "缩略语说明", "缩略语表", "listofabbreviations":
		return "abbreviations"
	}
	return ""
}

// strictSectionStartsBody accepts an opening chapter, not a later mention of
// one in a template instruction or a front-matter paragraph.
func strictSectionStartsBody(fragment string) bool {
	chapter := regexp.MustCompile(`^(?:第[一二三四五六七八九十百0-9]+章\s*|[1-9][0-9]?\s+)(\S.*)$`)
	if raw := strictSectionOpeningParagraph(fragment); raw != "" {
		text := strings.TrimSpace(strings.Join(extractDocxTextNodes(raw), ""))
		if text == "" {
			return false
		}
		if strings.Contains(raw, "<w:txbxContent") || strictSectionRevisions.MatchString(raw) {
			return false
		}
		compact := strings.ToLower(strings.Join(strings.Fields(text), ""))
		if isStrictFrontMatterListLabel(compact) {
			return false
		}
		if !chapter.MatchString(text) {
			for _, suffix := range []string{"原创性声明", "独创性声明", "诚信承诺书", "使用授权声明", "授权声明", "任务书", "评阅书", "评阅表", "答辩及综合成绩", "答辩成绩", "工具说明表", "工具声明"} {
				if strings.HasSuffix(compact, suffix) {
					return false
				}
			}
		}
		for _, label := range []string{"摘要", "abstract", "目录", "目次", "contents", "tableofcontents", "参考文献", "references", "bibliography", "致谢", "acknowledgements", "acknowledgments"} {
			if compact == label {
				return false
			}
		}
		if strings.HasPrefix(compact, "附录") || strings.HasPrefix(compact, "appendix") || !paperparse.IsPlausibleHeadingTitle(text, 1) && len(chapter.FindStringSubmatch(text)) == 0 {
			return false
		}
		if match := chapter.FindStringSubmatch(text); len(match) == 2 {
			return paperparse.IsPlausibleHeadingTitle(match[1], 1)
		}
		if compact == "绪论" || compact == "引言" || compact == "introduction" {
			return true
		}
		var paragraph struct {
			Properties struct {
				Outline *struct {
					Value string `xml:"val,attr"`
				} `xml:"outlineLvl"`
			} `xml:"pPr"`
		}
		return xml.Unmarshal([]byte(raw), &paragraph) == nil && paragraph.Properties.Outline != nil && paragraph.Properties.Outline.Value == "0"
	}
	return false
}

// supplementTemplateChapterHeaderSamples bridges a styleless template chapter
// example only to a single observed target chapter-style argument.
func supplementTemplateChapterHeaderSamples(samples, outputSamples map[string]string, templateXML, outputXML string) {
	argument := ""
	for _, section := range describeStrictSections(outputXML) {
		if !section.BodyStart {
			continue
		}
		candidate := outputSamples[section.OpeningTitle]
		if candidate == "" {
			continue
		}
		if argument != "" && argument != candidate {
			return
		}
		argument = candidate
	}
	if argument == "" {
		return
	}
	for _, section := range describeStrictSections(templateXML) {
		if !section.BodyStart || section.OpeningTitle == "" {
			continue
		}
		if previous, exists := samples[section.OpeningTitle]; !exists || previous == argument {
			samples[section.OpeningTitle] = argument
		}
	}
}
