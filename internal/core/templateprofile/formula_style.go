package templateprofile

import (
	"encoding/xml"
	"reflect"
	"strings"
)

func hasDisplayFormula(raw string) bool {
	d := xml.NewDecoder(strings.NewReader(`<root xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">` + raw + `</root>`))
	for {
		token, err := d.Token()
		if err != nil {
			return false
		}
		if element, ok := token.(xml.StartElement); ok && element.Name.Local == "oMathPara" && element.Name.Space == "http://schemas.openxmlformats.org/officeDocument/2006/math" {
			return true
		}
	}
}

// FormulaParagraphStyle excludes character properties so equation formatting
// cannot rewrite OMML or the runs carrying equation numbers.
func FormulaParagraphStyle(rule StyleRule) StyleRule {
	result := StyleRule{Label: rule.Label, SampleCount: rule.SampleCount, Confidence: rule.Confidence,
		Sources: rule.Sources, SelectionEvidence: rule.SelectionEvidence, PropertyEvidence: map[string]PropertyEvidence{}}
	if len(rule.PropertyEvidence) == 0 {
		result.ReviewRequired = rule.ReviewRequired
	}
	from, to := reflect.ValueOf(rule), reflect.ValueOf(&result).Elem()
	for _, name := range resolvedParagraphFields {
		to.FieldByName(name).SetString(from.FieldByName(name).String())
		if e, ok := rule.PropertyEvidence[name]; ok {
			result.PropertyEvidence[name] = e
		}
	}
	for _, name := range resolvedPaginationFields {
		to.FieldByName(name).SetBool(from.FieldByName(name).Bool())
		to.FieldByName(name + "Set").SetBool(from.FieldByName(name + "Set").Bool())
		if e, ok := rule.PropertyEvidence[name]; ok {
			result.PropertyEvidence[name] = e
		}
	}
	return result
}
