package templateprofile

import (
	"reflect"
	"slices"
	"testing"
)

func TestHeadingWithoutSizeStillContributesParagraphEvidence(t *testing.T) {
	rule := aggregateStyleRules("heading_1", []StyleRule{
		{FontSizeHalfPt: "28", Alignment: "center"},
		{Alignment: "left", Line: "340", LineRule: "exact"},
	})
	got, blocked := ExecutableStyle(rule)
	if rule.SampleCount != 2 || got.FontSizeHalfPt != "28" || got.Alignment != "" || !slices.Contains(blocked, "Alignment") || got.Line != "340" || got.LineRule != "exact" {
		t.Fatalf("aggregateStyleRules(heading without size) = %#v, samples=%d blocked=%v; want both samples, alignment review, size 28 and line 340/exact", got, rule.SampleCount, blocked)
	}
}

func TestEquivalentIntegerDeclarationsDoNotConflict(t *testing.T) {
	a, ok := declaredFormatting(`<w:p><w:pPr><w:spacing w:before="000" w:line="0360" w:lineRule="auto"/><w:ind w:firstLineChars="0200"/></w:pPr><w:r><w:rPr><w:sz w:val="024"/><w:szCs w:val="028"/></w:rPr></w:r></w:p>`, "direct")
	if !ok {
		t.Fatal("parse first numeric template sample")
	}
	b, ok := declaredFormatting(`<w:p><w:pPr><w:spacing w:before="0" w:line="360" w:lineRule="auto"/><w:ind w:firstLineChars="200"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/><w:szCs w:val="28"/></w:rPr></w:r></w:p>`, "direct")
	if !ok {
		t.Fatal("parse second numeric template sample")
	}
	got, blocked := ExecutableStyle(aggregateStyleRules("body", []StyleRule{a, b}))
	if len(blocked) != 0 || got.FontSizeHalfPt != "24" || got.ComplexSizeHalfPt != "28" || got.Line != "360" || got.FirstLineChars != "200" || got.BeforeTwips != "0" {
		t.Errorf("equivalent declarations = size %s/%s line %s indent %s before %s blocked %v, want 24/28 360 200 0 and no conflict", got.FontSizeHalfPt, got.ComplexSizeHalfPt, got.Line, got.FirstLineChars, got.BeforeTwips, blocked)
	}
	b.FontSizeHalfPt = "26"
	_, blocked = ExecutableStyle(aggregateStyleRules("body", []StyleRule{a, b}))
	if !slices.Contains(blocked, "FontSizeHalfPt") {
		t.Fatal("genuinely different sizes must still require review")
	}
}

func TestPartialSamplesCannotCombineDifferentLineUnits(t *testing.T) {
	rule := aggregateStyleRules("heading_1", []StyleRule{
		{FontSizeHalfPt: "28", Line: "340"}, // Missing lineRule has auto semantics.
		{FontSizeHalfPt: "28", LineRule: "exact"},
	})
	got, blocked := ExecutableStyle(rule)
	if got.Line != "" || got.LineRule != "" || got.FontSizeHalfPt != "28" || !slices.Contains(blocked, "LineRule") {
		t.Fatalf("ExecutableStyle(340/implicit-auto, unspecified/exact) = %#v, blocked=%v; want spacing pair blocked", got, blocked)
	}
}

func TestPartialSamplesCannotCombinePrecedenceUnits(t *testing.T) {
	for _, pair := range [][2]string{{"FirstLineChars", "FirstLineTwips"}, {"BeforeLines", "BeforeTwips"}, {"AfterLines", "AfterTwips"}} {
		t.Run(pair[0], func(t *testing.T) {
			samples := []StyleRule{{FontSizeHalfPt: "24"}, {FontSizeHalfPt: "24"}}
			reflect.ValueOf(&samples[0]).Elem().FieldByName(pair[0]).SetString("100")
			reflect.ValueOf(&samples[1]).Elem().FieldByName(pair[1]).SetString("360")
			got, blocked := ExecutableStyle(aggregateStyleRules("body", samples))
			if !slices.Contains(blocked, pair[0]) || !slices.Contains(blocked, pair[1]) || got.FontSizeHalfPt != "24" {
				t.Fatalf("ExecutableStyle(separate %v samples) = %#v, blocked=%v; want pair review and executable size", pair, got, blocked)
			}
			// A pair actually declared together retains its defined precedence.
			reflect.ValueOf(&samples[0]).Elem().FieldByName(pair[1]).SetString("360")
			got, blocked = ExecutableStyle(aggregateStyleRules("body", samples[:1]))
			if len(blocked) > 0 || reflect.ValueOf(got).FieldByName(pair[0]).String() != "100" || reflect.ValueOf(got).FieldByName(pair[1]).String() != "360" {
				t.Fatalf("ExecutableStyle(joint %v sample) = %#v, blocked=%v; want original pair", pair, got, blocked)
			}
		})
	}
}

func TestBooleanConflictsNeverBecomeMajorityRules(t *testing.T) {
	for _, role := range []string{"body", "heading_1", "references", "abstract_title"} {
		for _, name := range []string{"Bold", "Italic", "KeepNext", "KeepLines", "WidowControl"} {
			t.Run(role+"/"+name, func(t *testing.T) {
				samples := []StyleRule{{FontSizeHalfPt: "24"}, {FontSizeHalfPt: "24"}, {FontSizeHalfPt: "24"}}
				for i := range samples {
					v := reflect.ValueOf(&samples[i]).Elem()
					v.FieldByName(name + "Set").SetBool(true)
					v.FieldByName(name).SetBool(i < 2)
				}
				got, blocked := ExecutableStyle(aggregateStyleRules(role, samples))
				if reflect.ValueOf(got).FieldByName(name+"Set").Bool() || !slices.Contains(blocked, name) || got.FontSizeHalfPt != "24" || got.ReviewRequired {
					t.Fatalf("ExecutableStyle(%s %s=true/true/false) = %#v, blocked=%v; want only boolean blocked", role, name, got, blocked)
				}
			})
		}
	}
}

func TestMinorityTemplateConflictPreservesCertainProperties(t *testing.T) {
	for _, label := range []string{"body", "heading_1", "references"} {
		t.Run(label, func(t *testing.T) {
			samples := []StyleRule{
				{FontEastAsia: "宋体", FontSizeHalfPt: "24", Alignment: "both"},
				{FontEastAsia: "宋体", FontSizeHalfPt: "24", Alignment: "both"},
				{FontEastAsia: "宋体", FontSizeHalfPt: "28", Alignment: "both"},
			}
			rule := aggregateStyleRules(label, samples)
			got, blocked := ExecutableStyle(rule)
			if got.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") || got.FontEastAsia != "宋体" || got.Alignment != "both" || got.ReviewRequired {
				t.Fatalf("ExecutableStyle(aggregate %s, 24/24/28) = %#v, blocked=%v; want only size blocked", label, got, blocked)
			}
			// A later instruction must not silently erase unresolved sample conflicts.
			profile := &Profile{Styles: map[string]StyleRule{"body": rule}}
			applyBodyRequirements(profile, []string{"字体用宋体小四号。"})
			got, blocked = ExecutableStyle(profile.Styles["body"])
			if got.FontSizeHalfPt != "" || !slices.Contains(blocked, "FontSizeHalfPt") {
				t.Fatalf("explicit wording after conflicting %s samples = size %q, blocked=%v; want size still blocked", label, got.FontSizeHalfPt, blocked)
			}
		})
	}
}

func TestUnresolvedPropertyCannotExecuteWithStaleValue(t *testing.T) {
	rule := StyleRule{FontEastAsia: "宋体", Line: "400", LineRule: "exact",
		PropertyEvidence: map[string]PropertyEvidence{"Line": {State: "unresolved", Source: "template_examples"}},
	}
	got, blocked := ExecutableStyle(rule)
	if got.Line != "" || got.LineRule != "" || got.FontEastAsia != "宋体" || !slices.Contains(blocked, "Line") || !slices.Contains(blocked, "LineRule") {
		t.Fatalf("ExecutableStyle(unresolved line) = %#v, blocked=%v; want spacing pair blocked and font executable", got, blocked)
	}
}

func TestUndeclaredSampleIsNotAConflictingValue(t *testing.T) {
	rule := aggregateStyleRules("body", []StyleRule{{FontEastAsia: "宋体", FontSizeHalfPt: "24"}, {FontEastAsia: "宋体"}})
	got, blocked := ExecutableStyle(rule)
	if got.FontSizeHalfPt != "24" || len(blocked) != 0 || got.ReviewRequired {
		t.Fatalf("ExecutableStyle(24/undeclared) = %#v, blocked=%v; want 24 without conflict", got, blocked)
	}
}
