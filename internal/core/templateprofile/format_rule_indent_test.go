package templateprofile

import (
	"reflect"
	"testing"
)

func TestApplyFormatRulesKeepsFirstLineIndentUnits(t *testing.T) {
	tests := []struct {
		name      string
		json      string
		wantChars string
		wantTwips string
		applied   bool
	}{
		{name: "centimeters", json: `{"first_line_indent":0.74,"first_line_indent_unit":"cm"}`, wantTwips: "420", applied: true},
		{name: "exact_inch", json: `{"first_line_indent":2.54,"first_line_indent_unit":"CM"}`, wantTwips: "1440", applied: true},
		{name: "physical_rounding", json: `{"first_line_indent":10,"first_line_indent_unit":"cm"}`, wantTwips: "5669", applied: true},
		{name: "embedded_centimeters", json: `{"first_line_indent":"0.74厘米"}`, wantTwips: "420", applied: true},
		{name: "characters", json: `{"first_line_indent":2,"first_line_indent_unit":"chars"}`, wantChars: "200", applied: true},
		{name: "embedded_characters", json: `{"first_line_indent":"2字符"}`, wantChars: "200", applied: true},
		{name: "fractional_characters", json: `{"first_line_indent":1.25,"first_line_indent_unit":"字符"}`, wantChars: "125", applied: true},
		{name: "legacy_characters", json: `{"first_line_indent":2}`, wantChars: "200", applied: true},
		{name: "zero_physical", json: `{"first_line_indent":0,"first_line_indent_unit":"cm"}`, wantTwips: "0", applied: true},
		{name: "zero_characters", json: `{"first_line_indent":0,"first_line_indent_unit":"chars"}`, wantChars: "0", applied: true},
		{name: "unknown_unit", json: `{"first_line_indent":2,"first_line_indent_unit":"unknown"}`},
		{name: "unsupported_inches", json: `{"first_line_indent":2,"first_line_indent_unit":"in"}`},
		{name: "contradictory_units", json: `{"first_line_indent":"2字符","first_line_indent_unit":"cm"}`},
		{name: "non_string_unit", json: `{"first_line_indent":2,"first_line_indent_unit":3}`},
		{name: "negative", json: `{"first_line_indent":-1,"first_line_indent_unit":"cm"}`},
		{name: "unknown_suffix", json: `{"first_line_indent":"2widgets"}`},
		{name: "not_a_number", json: `{"first_line_indent":"example 2"}`},
		{name: "overflow", json: `{"first_line_indent":1e100,"first_line_indent_unit":"cm"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initial := StyleRule{
				Label: "body_start", FirstLineChars: "300", FirstLineTwips: "600", HangingChars: "100", HangingTwips: "200", ReviewRequired: true,
				PropertyEvidence: map[string]PropertyEvidence{
					"FirstLineChars": {State: "conflicting_samples", Source: "template_samples"},
					"FirstLineTwips": {State: "conflicting_samples", Source: "template_samples"},
					"HangingChars":   {State: "conflicting_samples", Source: "template_samples"},
					"HangingTwips":   {State: "conflicting_samples", Source: "template_samples"},
					"FontEastAsia":   {State: "conflicting_samples", Source: "template_samples"},
				},
			}
			profile := &Profile{Styles: map[string]StyleRule{"body_start": initial}}
			if err := ApplyFormatRules(profile, `{"body":`+tt.json+`}`); err != nil {
				t.Fatalf("ApplyFormatRules(%s) error = %v, want nil", tt.json, err)
			}
			got := profile.Styles["body_start"]
			if !tt.applied {
				if !reflect.DeepEqual(got, initial) {
					t.Errorf("ApplyFormatRules(%s) = %#v, want unchanged %#v", tt.json, got, initial)
				}
				return
			}
			if got.FirstLineChars != tt.wantChars || got.FirstLineTwips != tt.wantTwips || got.HangingChars != "" || got.HangingTwips != "" {
				t.Errorf("ApplyFormatRules(%s) indentation = (%q, %q, %q, %q), want (%q, %q, empty, empty)", tt.json, got.FirstLineChars, got.FirstLineTwips, got.HangingChars, got.HangingTwips, tt.wantChars, tt.wantTwips)
			}
			executable, blocked := ExecutableStyle(got)
			if executable.FirstLineChars != tt.wantChars || executable.FirstLineTwips != tt.wantTwips || !reflect.DeepEqual(blocked, []string{"FontEastAsia"}) {
				t.Errorf("ExecutableStyle(ApplyFormatRules(%s)) indentation = (%q, %q), blocked = %v, want (%q, %q) and [FontEastAsia]", tt.json, executable.FirstLineChars, executable.FirstLineTwips, blocked, tt.wantChars, tt.wantTwips)
			}
			if got.PropertyEvidence["FontEastAsia"] != initial.PropertyEvidence["FontEastAsia"] {
				t.Errorf("ApplyFormatRules(%s) font evidence = %#v, want original %#v", tt.json, got.PropertyEvidence["FontEastAsia"], initial.PropertyEvidence["FontEastAsia"])
			}
			if initial.PropertyEvidence["FirstLineChars"].State != "conflicting_samples" {
				t.Errorf("ApplyFormatRules(%s) mutated source evidence to %#v, want original conflicting_samples", tt.json, initial.PropertyEvidence["FirstLineChars"])
			}
		})
	}
}
