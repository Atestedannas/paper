package templateprofile

import (
	"fmt"
	"html"
	"reflect"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/coveridentity"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

type CoverThesisTitleRule struct {
	Style            StyleRule `json:"style"`
	Reason           string    `json:"reason,omitempty"`
	ReviewProperties []string  `json:"review_properties,omitempty"`
}

var coverTitleField = regexp.MustCompile(`^\s*(论文题目|论文题名|英文题目|英文题名|中文题目|中文题名|题目|题名)\s*[：:]\s*`)
var coverTitlePlaceholder = regexp.MustCompile(`^论文题名[（(](中文|英文)[）)]$`)
var coverTitleTextFields = []string{"FontEastAsia", "FontASCII", "FontHAnsi", "FontCS", "FontSizeHalfPt", "ComplexSizeHalfPt"}

// CoverTitleTextStyle deliberately excludes paragraph geometry and unrelated
// emphasis. The selected template's title label/indent is not the title text.
func CoverTitleTextStyle(rule StyleRule) StyleRule {
	result := StyleRule{Label: rule.Label, Bold: rule.Bold, BoldSet: rule.BoldSet, BoldEvidence: rule.BoldEvidence, SampleCount: rule.SampleCount, Sources: rule.Sources, ReviewRequired: rule.ReviewRequired, PropertyEvidence: map[string]PropertyEvidence{}}
	v, from := reflect.ValueOf(&result).Elem(), reflect.ValueOf(rule)
	for _, name := range coverTitleTextFields {
		v.FieldByName(name).Set(from.FieldByName(name))
		if e, found := rule.PropertyEvidence[name]; found {
			result.PropertyEvidence[name] = e
		}
	}
	if e, found := rule.PropertyEvidence["Bold"]; found {
		result.PropertyEvidence["Bold"] = e
	}
	return result
}

func extractCoverThesisTitles(profile *Profile, paras []paragraph, defs styleDefinitionSet, numbering *NumberingProfile) {
	samples := map[string][]StyleRule{}
	profile.CoverThesisTitles = map[string]CoverThesisTitleRule{}
	inCover := false
	for index, para := range paras {
		compact := normalizeLabel(para.Text)
		if compact == "摘要" || strings.EqualFold(compact, "abstract") {
			break
		}
		if coveridentity.Boundary(para.Text) {
			inCover = false
			continue
		}
		if coveridentity.IsBanner(para.Text) {
			inCover = true
			continue
		}
		if match := coverTitlePlaceholder.FindStringSubmatch(compact); len(match) == 2 {
			language := "cn"
			if match[1] == "英文" {
				language = "en"
			}
			reason := "placeholder_title_requires_review"
			if strings.Contains(para.InstructionText, "调整") || strings.Contains(para.InstructionText, "题名长短") {
				reason = "adjustable_title_size_requires_review"
			}
			profile.CoverThesisTitles[language] = CoverThesisTitleRule{Reason: reason, ReviewProperties: []string{"title_sample", "layout", "FontSizeHalfPt"}}
			continue
		}
		match := coverTitleField.FindStringSubmatchIndex(para.Text)
		if len(match) < 4 {
			continue
		}
		field := para.Text[match[2]:match[3]]
		language := "cn"
		if strings.HasPrefix(field, "英文") {
			language = "en"
		}
		content := strings.TrimSpace(para.Text[match[1]:])
		if content == "" {
			profile.CoverThesisTitles[language] = CoverThesisTitleRule{Reason: "empty_title_template_field", ReviewProperties: []string{"title_sample", "layout"}}
			continue
		}
		if !inCover || coveridentity.Language(content) != language || strings.Contains(para.XML, "<w:txbxContent") || strings.Contains(para.XML, "<w:fld") || strings.Contains(para.XML, "<w:drawing") {
			continue
		}
		raw := removeCoverFieldPrefix(para.XML, match[1])
		style := resolveEffectiveFormatting(StyleRule{Label: "cover_thesis_title_" + language}, raw, defs, numbering)
		style.Bold, style.BoldSet, style.BoldEvidence = resolveParagraphBold(raw, defs)
		style = CoverTitleTextStyle(recordStyleSource(style, index, para))
		samples[language] = append(samples[language], style)
	}
	for language, evidence := range samples {
		style := CoverTitleTextStyle(aggregateStyleRules("cover_thesis_title_"+language, evidence))
		profile.CoverThesisTitles[language] = CoverThesisTitleRule{Style: style, ReviewProperties: []string{"underline", "layout"}}
	}
	if len(profile.CoverThesisTitles) == 0 {
		profile.CoverThesisTitles = nil
	}
}

func removeCoverFieldPrefix(raw string, bytes int) string {
	return runElementPattern.ReplaceAllStringFunc(raw, func(run string) string {
		text := extractText(run)
		if bytes >= len(text) {
			bytes -= len(text)
			return ""
		}
		if bytes == 0 {
			return run
		}
		return textPattern.ReplaceAllStringFunc(run, func(element string) string {
			m := textPattern.FindStringSubmatch(element)
			if len(m) != 2 {
				return element
			}
			t := html.UnescapeString(m[1])
			if bytes >= len(t) {
				bytes -= len(t)
				return ""
			}
			remaining := t[bytes:]
			bytes = 0
			return `<w:t xml:space="preserve">` + html.EscapeString(remaining) + `</w:t>`
		})
	})
}

// ResolveCoverTitleRuns uses the same full inheritance/theme resolver as the
// template parser, but returns individual visible runs for saved-file checks.
func ResolveCoverTitleRuns(path, raw string) ([]ResolvedRun, error) {
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	parts, err := extractTemplateParts(pkg)
	if err != nil {
		return nil, err
	}
	theme := extractThemeFontResolverFromXML(parts.Theme.XML, parts.Styles.XML)
	defs := parseStyleDefinitions(materializeThemeFonts(parts.Styles.XML, theme))
	style := resolveEffectiveFormatting(StyleRule{}, materializeThemeFonts(raw, theme), defs, nil)
	if len(style.RunStyles) == 0 {
		return nil, fmt.Errorf("cover title has no visible text runs")
	}
	return style.RunStyles, nil
}
