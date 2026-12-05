package templateprofile

import (
	"maps"
	"reflect"
	"strings"
)

// CaptionLanguageStyle keeps independently stated common requirements when a
// guide supplies a narrower caption-language rule. Incidental sample defaults
// cannot fill the narrower rule's unspecified properties.
func CaptionLanguageStyle(base, specific StyleRule, key string) StyleRule {
	if key != "figure_caption_cn" && key != "figure_caption_en" {
		return specific
	}
	original := specific
	specific.PropertyEvidence = maps.Clone(specific.PropertyEvidence)
	if specific.PropertyEvidence == nil {
		specific.PropertyEvidence = map[string]PropertyEvidence{}
	}
	from, to, typ := reflect.ValueOf(base), reflect.ValueOf(&specific).Elem(), reflect.TypeOf(base)
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.Tag.Get("audit") == "-" || field.Name == "Label" || strings.HasSuffix(field.Name, "Set") {
			continue
		}
		if _, exists := specific.PropertyEvidence[field.Name]; exists || !to.Field(i).IsZero() {
			continue
		}
		if captionLanguagePartnerDeclared(original, field.Name) {
			continue
		}
		evidence := base.PropertyEvidence[field.Name]
		if !strings.HasPrefix(evidence.Source, "explicit_requirement:") {
			continue
		}
		if field.Type.Kind() == reflect.Bool {
			set := to.FieldByName(field.Name + "Set")
			if !set.IsValid() || set.Bool() {
				continue
			}
			set.Set(from.FieldByName(field.Name + "Set"))
		} else if field.Type.Kind() != reflect.String {
			continue
		}
		to.Field(i).Set(from.Field(i))
		specific.PropertyEvidence[field.Name] = evidence
	}
	return specific
}

func captionLanguagePartnerDeclared(rule StyleRule, name string) bool {
	for _, group := range [][]string{
		{"Line", "LineRule"}, {"BeforeLines", "BeforeTwips"}, {"AfterLines", "AfterTwips"},
		{"FirstLineChars", "FirstLineTwips", "HangingChars", "HangingTwips"}, {"LeftChars", "LeftTwips"}, {"RightChars", "RightTwips"},
		{"FontEastAsia", "FontEastAsiaTheme"}, {"FontASCII", "FontASCIITheme"}, {"FontHAnsi", "FontHAnsiTheme"}, {"FontCS", "FontCSTheme"},
	} {
		found := false
		for _, member := range group {
			found = found || member == name
		}
		if !found {
			continue
		}
		for _, member := range group {
			if _, exists := rule.PropertyEvidence[member]; exists || !reflect.ValueOf(rule).FieldByName(member).IsZero() {
				return true
			}
		}
	}
	return false
}
