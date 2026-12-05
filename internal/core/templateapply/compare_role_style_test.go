package templateapply

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestValidatePaginationDoesNotTreatUnknownAsOff(t *testing.T) {
	for _, field := range []string{"KeepNext", "KeepLines", "WidowControl"} {
		tag := strings.ToLower(field[:1]) + field[1:]
		for _, tc := range []struct{ name, ppr, styles string }{
			{name: "missing", ppr: `<w:pStyle w:val="Missing"/>`},
			{name: "cycle", ppr: `<w:pStyle w:val="Cycle"/>`, styles: `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:styleId="Cycle"><w:basedOn w:val="Cycle"/></w:style></w:styles>`},
			{name: "invalid", ppr: "<w:" + tag + ` w:val="invalid"/>`},
		} {
			t.Run(field+"/"+tc.name, func(t *testing.T) {
				file := writeCQRWSTDocxWithEntries(t, `<w:p w14:paraId="ABCD"><w:pPr>`+tc.ppr+`</w:pPr><w:r><w:t>正文保持不变</w:t></w:r></w:p>`, map[string]string{"word/styles.xml": tc.styles})
				rule := templateprofile.StyleRule{}
				reflect.ValueOf(&rule).Elem().FieldByName(field + "Set").SetBool(true)
				profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": rule}}
				assignments := []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "body", Trusted: true}}
				issues, err := ValidateRoleFormatPlan(context.Background(), file, profile, assignments)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, issue := range issues {
					found = found || issue.Property == tag
				}
				if !found {
					t.Errorf("ValidateRoleFormatPlan(%s/%s)=%v, want unknown %s issue", field, tc.name, issues, tag)
				}
				if _, err := ApplyRoleFormatPlan(context.Background(), file, profile, assignments); err != nil {
					t.Fatal(err)
				}
				if issues, err := ValidateRoleFormatPlan(context.Background(), file, profile, assignments); err != nil || len(issues) != 0 {
					t.Errorf("ValidateRoleFormatPlan(repaired %s/%s)=%v, %v; want no issues", field, tc.name, issues, err)
				}
			})
		}
	}
}

func TestComplexSizeAloneIsExecutable(t *testing.T) {
	style, ok := paragraphStyleFromTemplateProfile(templateprofile.StyleRule{ComplexSizeHalfPt: "36"})
	if !ok || style.complexSize != "36" || style.fontSize != "" {
		t.Errorf("paragraphStyleFromTemplateProfile(szCs=36) = executable:%t szCs:%q sz:%q, want true/36/empty", ok, style.complexSize, style.fontSize)
	}
}

func TestValidateRolePlanRejectsUnknownEmphasisAsOff(t *testing.T) {
	for _, tc := range []struct{ name, ppr, runs, property string }{
		{"mixed_bold", "", `<w:r><w:t>普通正文</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>仍然加粗</w:t></w:r>`, "bold"},
		{"mixed_italic", "", `<w:r><w:t>普通正文</w:t></w:r><w:r><w:rPr><w:i/></w:rPr><w:t>仍然倾斜</w:t></w:r>`, "italic"},
		{"missing_style", `<w:pStyle w:val="Missing"/>`, `<w:r><w:t>继承无法解析</w:t></w:r>`, "bold"},
		{"invalid_run", "", `<w:r><w:rPr><w:b w:val="invalid"/></w:rPr><w:t>无法解析的加粗属性</w:t></w:r>`, "bold"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeCQRWSTDocxWithEntries(t, `<w:p w14:paraId="ABCD"><w:pPr>`+tc.ppr+`</w:pPr>`+tc.runs+`</w:p>`, nil)
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"body": {BoldSet: true, ItalicSet: true}}}
			issues, err := ValidateRoleFormatPlan(context.Background(), file, profile, []roleclassify.Assignment{{NodeID: "p:ABCD", Role: "body", Trusted: true}})
			if err != nil {
				t.Fatal(err)
			}
			for _, issue := range issues {
				if issue.Property == tc.property {
					return
				}
			}
			t.Fatalf("ValidateRoleFormatPlan(%s) = %v, want %s unresolved/mixed issue", tc.name, issues, tc.property)
		})
	}
}

// An undeclared OOXML on/off property is off. A false template requirement is
// therefore already satisfied and must not surface as a validation error.
func TestCompareRoleStyleAcceptsUndeclaredOffProperties(t *testing.T) {
	item := FormatPlanItem{NodeID: "p:X", Role: "heading_1"}
	expected := templateprofile.StyleRule{BoldSet: true, Bold: false, ItalicSet: true, Italic: false}
	actual := templateprofile.StyleRule{BoldSet: false, Bold: false, ItalicSet: false, Italic: false}
	if issues := compareRoleStyle(item, expected, actual); len(issues) != 0 {
		t.Fatalf("undeclared off-properties satisfied a false requirement, got %#v", issues)
	}
}

func TestCompareRoleStyleReportsGenuineOnOffMismatches(t *testing.T) {
	item := FormatPlanItem{NodeID: "p:X", Role: "body"}
	for _, tc := range []struct {
		name     string
		expected templateprofile.StyleRule
		actual   templateprofile.StyleRule
		property string
	}{
		{"required bold is absent", templateprofile.StyleRule{BoldSet: true, Bold: true}, templateprofile.StyleRule{BoldSet: false, Bold: false}, "bold"},
		{"bold was not removed", templateprofile.StyleRule{BoldSet: true, Bold: false}, templateprofile.StyleRule{BoldSet: true, Bold: true}, "bold"},
		{"italic was not removed", templateprofile.StyleRule{ItalicSet: true, Italic: false}, templateprofile.StyleRule{ItalicSet: true, Italic: true}, "italic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issues := compareRoleStyle(item, tc.expected, tc.actual)
			for _, issue := range issues {
				if issue.Property == tc.property {
					return
				}
			}
			t.Fatalf("expected a %s mismatch, got %#v", tc.property, issues)
		})
	}
}
