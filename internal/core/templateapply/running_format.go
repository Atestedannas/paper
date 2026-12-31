package templateapply

import (
	"context"
	"reflect"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	runningCenterJCPattern = regexp.MustCompile(`<w:jc\b[^>]*\bw:val="center"[^>]*/>`)
	runningSpacingTagPat   = regexp.MustCompile(`<w:spacing\b[^>]*/>`)
)

// normalizeCenteredRunningParagraphsXML ensures centered header/footer paragraphs explicitly
// zero out inherited first-line/left/right indents (from Normal) and paragraph spacing so
// visual centering in Word/WPS/LibreOffice matches the page center.
func normalizeCenteredRunningParagraphsXML(xmlContent string) string {
	return templateProfileDocElementPattern.ReplaceAllStringFunc(xmlContent, func(para string) string {
		if !strings.HasPrefix(para, "<w:p") || !runningCenterJCPattern.MatchString(para) {
			return para
		}
		spec := ooxmlpatch.ParagraphPropertiesSpec{
			LeftTwips:         0,
			LeftTwipsSet:      true,
			RightTwips:        0,
			RightTwipsSet:     true,
			FirstLineTwips:    0,
			FirstLineTwipsSet: true,
			FirstLineChars:    0,
			FirstLineCharsSet: true,
		}
		if !runningSpacingTagPat.MatchString(para) {
			spec.BeforeTwips = 0
			spec.BeforeTwipsSet = true
			spec.AfterTwips = 0
			spec.AfterTwipsSet = true
			spec.LineTwips = 240
			spec.LineRule = "auto"
		}
		updated, changed := ooxmlpatch.ApplyParagraphProperties(para, spec)
		if !changed {
			return para
		}
		return updated
	})
}

// ApplyTemplateProfileRunningFormatting corrects explicit typography on active
// header/footer parts while preserving their text, fields and relationships.
func ApplyTemplateProfileRunningFormatting(ctx context.Context, filename string, profile *templateprofile.Profile) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil {
		return 0, nil
	}
	slots, err := templateprofile.ReadHeaderFooterSlots(filename)
	if err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		return 0, err
	}
	selected := map[string]templateprofile.HeaderFooterRule{}
	conflicted := map[string]bool{}
	for _, slot := range slots {
		if slot.Error != "" || slot.Target == "" || strings.TrimSpace(slot.Rule.Text) == "" {
			continue
		}
		rule := RunningRule(profile, slot.Kind, slot.Variant)
		if !rule.Exists {
			continue
		}
		if previous, ok := selected[slot.Target]; ok && !reflect.DeepEqual(previous, rule) {
			conflicted[slot.Target] = true
		}
		selected[slot.Target] = rule
	}
	count := 0
	for target, rule := range selected {
		if conflicted[target] {
			continue
		}
		raw, _ := pkg.Get(target)
		style := paragraphStyle{eastAsiaFont: rule.FontEastAsia, asciiFont: rule.FontAscii, fontSize: rule.FontSizeHalfPt}
		updated := string(raw)
		runs, err := ooxmlpkg.LeafWordElements(updated, "r")
		if err != nil {
			return 0, err
		}
		for i := len(runs) - 1; i >= 0; i-- {
			span := runs[i]
			run := updated[span.Start:span.End]
			if !strings.Contains(run, "<w:t") {
				continue
			}
			replacement := applyRunProperties(run, style)
			if rule.HasUnderline {
				replacement = applyTemplateProfileHeaderRunFormatting(replacement, "", 0, true)
			}
			updated = updated[:span.Start] + replacement + updated[span.End:]
		}
		if centered := normalizeCenteredRunningParagraphsXML(updated); centered != updated {
			updated = centered
		}
		if updated != string(raw) {
			pkg.Set(target, []byte(updated))
			count++
		}
	}
	if count > 0 {
		if err := pkg.Write(filename); err != nil {
			return 0, err
		}
	}
	return count, nil
}

// RunningRule chooses the corresponding template slot without conflating
// first-page, even-page and default header/footer requirements.
func RunningRule(profile *templateprofile.Profile, kind, variant string) templateprofile.HeaderFooterRule {
	if kind == "header" {
		switch variant {
		case "first":
			return profile.HeaderFirst
		case "even":
			return profile.HeaderEven
		default:
			return profile.Header
		}
	}
	switch variant {
	case "first":
		return profile.FooterFirst
	case "even":
		return profile.FooterEven
	default:
		return profile.Footer
	}
}
