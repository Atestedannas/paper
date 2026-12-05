package templateprofile

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestCommonCharacterIndentIgnoresSupersededTwipConflict(t *testing.T) {
	for _, chars := range []string{"200", "0"} {
		t.Run(chars, func(t *testing.T) {
			var samples []StyleRule
			for _, twips := range []string{"560", "480"} {
				sample, ok := declaredFormatting(`<w:p><w:pPr><w:ind w:firstLineChars="`+chars+`" w:firstLine="`+twips+`"/></w:pPr></w:p>`, "direct_paragraph")
				if !ok {
					t.Fatal("declaredFormatting(joint character/twip indent) failed")
				}
				sample.Sources = []StyleSource{{PropertyEvidence: sample.PropertyEvidence}}
				samples = append(samples, sample)
			}
			got, blocked := ExecutableStyle(aggregateStyleRules("body", samples))
			if got.FirstLineChars != chars || got.FirstLineTwips != "" || len(blocked) != 0 || got.ReviewRequired {
				t.Errorf("ExecutableStyle(aggregateStyleRules(chars=%s, twips=560/480)) = chars:%q twips:%q blocked:%v review:%t, want %s/empty without conflict", chars, got.FirstLineChars, got.FirstLineTwips, blocked, got.ReviewRequired, chars)
			}
			if got.PropertyEvidence["FirstLineTwips"] != (PropertyEvidence{State: "observed", Source: "superseded_by_FirstLineChars"}) {
				t.Errorf("aggregateStyleRules(chars=%s).FirstLineTwips evidence = %+v, want observed superseded value", chars, got.PropertyEvidence["FirstLineTwips"])
			}
			for i, twips := range []string{"560", "480"} {
				if got.Sources[i].PropertyEvidence["FirstLineTwips"].Value != twips || samples[i].FirstLineTwips != twips {
					t.Errorf("aggregateStyleRules(chars=%s) source %d = %+v, want original twips %s retained", chars, i, got.Sources[i], twips)
				}
			}
		})
	}
}

func TestCharacterIndentPrecedenceDoesNotHideRealOrUnknownConflicts(t *testing.T) {
	tests := []struct {
		name   string
		second string
	}{
		{name: "different_characters", second: `<w:ind w:firstLineChars="250" w:firstLine="480"/>`},
		{name: "one_physical_only", second: `<w:ind w:firstLine="480"/>`},
		{name: "hanging_twips", second: `<w:ind w:firstLineChars="200" w:firstLine="480" w:hanging="0"/>`},
		{name: "hanging_characters", second: `<w:ind w:firstLineChars="200" w:firstLine="480" w:hangingChars="100"/>`},
		{name: "invalid_hanging", second: `<w:ind w:firstLineChars="200" w:firstLine="480" w:hanging="bad"/>`},
		{name: "invalid_characters", second: `<w:ind w:firstLineChars="bad" w:firstLine="480"/>`},
		{name: "invalid_twips", second: `<w:ind w:firstLineChars="200" w:firstLine="bad"/>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := declaredFormatting(`<w:p><w:pPr><w:ind w:firstLineChars="200" w:firstLine="560"/></w:pPr></w:p>`, "direct_paragraph")
			b, _ := declaredFormatting(`<w:p><w:pPr>`+tt.second+`</w:pPr></w:p>`, "direct_paragraph")
			got, blocked := ExecutableStyle(aggregateStyleRules("body", []StyleRule{a, b}))
			if !slices.Contains(blocked, "FirstLineTwips") || got.FirstLineTwips != "" || got.FirstLineChars != "" {
				t.Errorf("ExecutableStyle(aggregateStyleRules(%s)) = chars:%q twips:%q blocked:%v, want first-indent pair blocked", tt.second, got.FirstLineChars, got.FirstLineTwips, blocked)
			}
		})
	}
}

func TestCharacterIndentPrecedenceChecksEverySample(t *testing.T) {
	var samples []StyleRule
	for _, twips := range []string{"560", "480", "400"} {
		sample, _ := declaredFormatting(`<w:p><w:pPr><w:ind w:firstLineChars="200" w:firstLine="`+twips+`"/></w:pPr></w:p>`, "direct_paragraph")
		samples = append(samples, sample)
	}
	samples[2].PropertyEvidence["FirstLineTwips"] = PropertyEvidence{State: "unresolved", Source: "invalid_or_missing_style"}
	_, blocked := ExecutableStyle(aggregateStyleRules("body", samples))
	if !slices.Contains(blocked, "FirstLineTwips") {
		t.Errorf("ExecutableStyle(aggregateStyleRules(third unresolved twip sample)) blocked = %v, want original twip uncertainty retained", blocked)
	}
}

func TestCharacterIndentPrecedenceRetainsIndependentSizeConflict(t *testing.T) {
	a, _ := declaredFormatting(`<w:p><w:pPr><w:ind w:firstLineChars="200" w:firstLine="560"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr></w:r></w:p>`, "direct")
	b, _ := declaredFormatting(`<w:p><w:pPr><w:ind w:firstLineChars="200" w:firstLine="480"/></w:pPr><w:r><w:rPr><w:sz w:val="26"/></w:rPr></w:r></w:p>`, "direct")
	got, blocked := ExecutableStyle(aggregateStyleRules("body", []StyleRule{a, b}))
	if got.FirstLineChars != "200" || got.FirstLineTwips != "" || got.FontSizeHalfPt != "" || !reflect.DeepEqual(blocked, []string{"FontSizeHalfPt"}) {
		t.Errorf("ExecutableStyle(aggregateStyleRules(common character indent, sizes 24/26)) = chars:%q twips:%q size:%q blocked:%v, want executable 200 characters-unit and independent size conflict", got.FirstLineChars, got.FirstLineTwips, got.FontSizeHalfPt, blocked)
	}
}

func TestCharacterIndentPrecedenceRequiresResolvedEvidence(t *testing.T) {
	for _, state := range []string{"", "unresolved", "mixed"} {
		t.Run(state, func(t *testing.T) {
			a, _ := declaredFormatting(`<w:p><w:pPr><w:ind w:firstLineChars="200" w:firstLine="560"/></w:pPr></w:p>`, "direct_paragraph")
			b, _ := declaredFormatting(`<w:p><w:pPr><w:ind w:firstLineChars="200" w:firstLine="480"/></w:pPr></w:p>`, "direct_paragraph")
			b.PropertyEvidence["FirstLineChars"] = PropertyEvidence{State: state, Value: "200", Source: "unverified"}
			_, blocked := ExecutableStyle(aggregateStyleRules("body", []StyleRule{a, b}))
			if !slices.Contains(blocked, "FirstLineTwips") {
				t.Errorf("ExecutableStyle(aggregateStyleRules(characters evidence=%q)) blocked = %v, want twip conflict retained", state, blocked)
			}
		})
	}
}

func TestRealHebtuBodyCharacterIndentPrecedence(t *testing.T) {
	root := os.Getenv("PAPER_PROFILE_REAL_ROOT")
	if root == "" {
		t.Skip("set PAPER_PROFILE_REAL_ROOT to check the repository's original school templates")
	}
	profile, err := Extract(filepath.Join(root, "output", "official-schools-batch3-20261008", "hebtu-template.docx"))
	if err != nil {
		t.Fatal(err)
	}
	body := profile.Styles["body"]
	got, blocked := ExecutableStyle(body)
	if body.SampleCount != 2 || got.FirstLineChars != "200" || got.FirstLineTwips != "" || len(blocked) != 0 {
		t.Errorf("Extract(hebtu).body = samples:%d chars:%q twips:%q blocked:%v, want 2 samples and executable 200 characters-unit without twips", body.SampleCount, got.FirstLineChars, got.FirstLineTwips, blocked)
	}
	var originalTwips []string
	for _, source := range body.Sources {
		originalTwips = append(originalTwips, source.PropertyEvidence["FirstLineTwips"].Value)
	}
	slices.Sort(originalTwips)
	if !reflect.DeepEqual(originalTwips, []string{"480", "560"}) {
		t.Errorf("Extract(hebtu).body source twips = %v, want preserved [480 560] observations", originalTwips)
	}
	profile, err = Extract(filepath.Join(root, "output", "official-schools-batch3-20261008", "hgnu-template.docx"))
	if err != nil {
		t.Fatal(err)
	}
	_, blocked = ExecutableStyle(profile.Styles["body"])
	if !slices.Contains(blocked, "FirstLineChars") || !slices.Contains(blocked, "FirstLineTwips") {
		t.Errorf("Extract(hgnu).body blocked = %v, want mixed physical/character indent still blocked", blocked)
	}
}
