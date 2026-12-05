package templateprofile

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
	"unicode"
)

const numericHeadingASCIIKey = "heading_3_numeric_ascii"

var literalThirdLevelPrefix = regexp.MustCompile(`^[1-9][0-9]*\.[1-9][0-9]*\.[1-9][0-9]*`)
var numericPrefixBarrier = regexp.MustCompile(`<w:(?:fldChar|fldSimple|instrText|sdt|ins|del|moveFrom|moveTo|drawing|pict|object)\b`)
var numericHiddenFormatting = regexp.MustCompile(`<w:(?:vanish|webHidden|specVanish)\b`)

// Hidden flags are a conservative barrier, including inherited declarations;
// this does not attempt to reconstruct Word's complete visibility cascade.
func numericHeadingHasHiddenFormatting(raw, paragraphStyle string, definitions styleDefinitionSet) bool {
	if numericHiddenFormatting.MatchString(raw) || numericHiddenFormatting.MatchString(definitions.DocDefaultsXML) {
		return true
	}
	styleBlocked := func(id string) bool {
		seen := map[string]bool{}
		for id != "" {
			style, exists := definitions.Raw[id]
			if !exists || seen[id] || len(seen) >= 64 || numericHiddenFormatting.MatchString(style) {
				return true
			}
			seen[id] = true
			id = definitions.BasedOn[id]
		}
		return false
	}
	if paragraphStyle == "" {
		paragraphStyle = definitions.DefaultParagraphStyle
	}
	if styleBlocked(paragraphStyle) {
		return true
	}
	for _, match := range runStyleIDPattern.FindAllStringSubmatch(raw, -1) {
		if styleBlocked(match[1]) {
			return true
		}
	}
	return false
}

// NumericHeadingFontStyleKey selects a sampled prefix font only when the
// heading's entire visible ASCII is that literal third-level number.
func NumericHeadingFontStyleKey(profile *Profile, role, text string) string {
	if profile == nil || role != "heading_3" {
		return ""
	}
	if _, found := profile.Styles[numericHeadingASCIIKey]; !found {
		return ""
	}
	text = strings.TrimSpace(text)
	prefix := literalThirdLevelPrefix.FindString(text)
	if prefix == "" {
		return ""
	}
	for _, ch := range text[len(prefix):] {
		if ch <= unicode.MaxASCII && !unicode.IsSpace(ch) || unicode.Is(unicode.Latin, ch) {
			return ""
		}
	}
	return numericHeadingASCIIKey
}

func deriveNumericHeadingFontStyle(profile *Profile, samples []StyleRule, paras []paragraph, definitions styleDefinitionSet) {
	base, found := profile.Styles["heading_3"]
	evidence := base.PropertyEvidence["FontASCII"]
	if !found || base.FontASCII != "" || evidence.State != "unresolved" || evidence.Source != "template_samples" || len(samples) == 0 {
		return
	}
	font := ""
	var locations []string
	var sources []StyleSource
	for _, sample := range samples {
		if len(sample.Sources) != 1 {
			return
		}
		source := sample.Sources[0]
		index := source.ParagraphIndex - 1
		if index < 0 || index >= len(paras) || numericPrefixBarrier.MatchString(paras[index].XML) || numericHeadingHasHiddenFormatting(paras[index].XML, source.ParagraphStyleID, definitions) {
			return
		}
		reference := mergeNumberingReference(definitions.effectiveNumberingReference(source.ParagraphStyleID), extractNumberingReference(paras[index].XML))
		if reference.NumIDSet && reference.NumID != 0 {
			return // Native labels are not literal text-prefix evidence.
		}
		text := strings.TrimSpace(extractText(formattingInputForRole("heading_3", paras[index].XML)))
		prefix := literalThirdLevelPrefix.FindString(text)
		if prefix == "" || len(text) > len(prefix) && text[len(prefix)] == '.' {
			return
		}
		var observed strings.Builder
		for _, run := range sample.RunStyles {
			observed.WriteString(run.Text)
		}
		if !strings.HasPrefix(observed.String(), prefix) {
			return
		}
		offset := 0
		var runLocations []string
		for runIndex, run := range sample.RunStyles {
			if offset >= len(prefix) {
				break
			}
			end := min(offset+len(run.Text), len(prefix))
			if end == offset {
				continue
			}
			scopedRun := run
			scopedRun.Text = run.Text[:end-offset]
			if applies, certain := fontSlotObservation("FontASCII", scopedRun); !applies || !certain {
				return
			}
			property := run.Style.PropertyEvidence["FontASCII"]
			if property.State != "resolved" || strings.TrimSpace(run.Style.FontASCII) == "" {
				return
			}
			if font == "" {
				font = run.Style.FontASCII
			} else if !strings.EqualFold(font, run.Style.FontASCII) {
				return
			}
			runLocations = append(runLocations, fmt.Sprintf("%s/p[%d]/run[%d]:%s", source.Part, source.ParagraphIndex, runIndex+1, property.Source))
			offset = end
		}
		if offset != len(prefix) {
			return
		}
		source.Text = prefix
		source.PropertyEvidence = maps.Clone(source.PropertyEvidence)
		if source.PropertyEvidence == nil {
			source.PropertyEvidence = map[string]PropertyEvidence{}
		}
		source.PropertyEvidence["FontASCII"] = PropertyEvidence{Value: font, State: "resolved", Source: "numeric_prefix_samples:" + strings.Join(runLocations, ",")}
		sources = append(sources, source)
		locations = append(locations, runLocations...)
	}
	variant := base
	variant.Label = numericHeadingASCIIKey
	// The resolved prefix replaces the sampled ASCII conflict; other blocked
	// properties remain explicit in PropertyEvidence for ExecutableStyle.
	variant.ReviewRequired = false
	variant.SelectionEvidence = base.SelectionEvidence + ";numeric_ascii_prefix_only"
	variant.FontASCII, variant.FontASCIITheme = font, ""
	variant.PropertyEvidence = maps.Clone(base.PropertyEvidence)
	variant.PropertyEvidence["FontASCII"] = PropertyEvidence{Value: font, State: "resolved", Source: "numeric_prefix_samples:" + strings.Join(locations, ",")}
	variant.PropertyEvidence["FontASCIITheme"] = PropertyEvidence{State: "unspecified", Source: "numeric_prefix_samples"}
	variant.Sources = append(append([]StyleSource(nil), base.Sources...), sources...)
	profile.Styles[numericHeadingASCIIKey] = variant
}
