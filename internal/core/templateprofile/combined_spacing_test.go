package templateprofile

import "testing"

func TestCombinedParagraphSpacingAppliesBothSides(t *testing.T) {
	for _, text := range []string{"正文段前后均为0.5行。", "正文段前、段后均为0.5行。", "正文段前和段后均为0.5行。", "正文段前及段后均为0.5行。"} {
		p := &Profile{Styles: map[string]StyleRule{}}
		applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
		rule, blocked := ExecutableStyle(p.Styles["body"])
		if rule.BeforeLines != "50" || rule.AfterLines != "50" || len(blocked) != 0 {
			t.Errorf("applyNormativeLayout(%q) = %+v, blocked=%v; want beforeLines=50, afterLines=50, no blocks", text, rule, blocked)
		}
	}
}

func TestOptionalCombinedSpacingCannotLeaveSampleSideExecutable(t *testing.T) {
	text := "正文段前后可采用0.5行。"
	p := &Profile{Styles: map[string]StyleRule{"body": {BeforeLines: "100", AfterLines: "100"}}}
	applyNormativeLayout(p, []paragraph{{Text: text}}, nil)
	rule, blocked := ExecutableStyle(p.Styles["body"])
	if rule.BeforeLines != "" || rule.AfterLines != "" || len(blocked) == 0 {
		t.Errorf("applyNormativeLayout(%q) = %+v, blocked=%v; want both optional sides blocked", text, rule, blocked)
	}
}

func TestCombinedSpacingConflictBlocksBothSidesAndUnits(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{{Text: "正文段前后均为6磅。"}, {Text: "正文段前后均为12磅。"}}, nil)
	rule, blocked := ExecutableStyle(p.Styles["body"])
	if rule.BeforeTwips != "" || rule.AfterTwips != "" || rule.BeforeLines != "" || rule.AfterLines != "" || len(blocked) == 0 {
		t.Errorf("applyNormativeLayout(conflicting combined spacing) = %+v, blocked=%v; want both sides and units blocked", rule, blocked)
	}
}

func TestCombinedSpacingPointsDoNotChangeOtherRoles(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{"table_caption": {BeforeTwips: "100", AfterTwips: "200"}}}
	applyNormativeLayout(p, []paragraph{{Text: "正文段前后均为6磅。"}}, nil)
	body, blocked := ExecutableStyle(p.Styles["body"])
	caption := p.Styles["table_caption"]
	if body.BeforeTwips != "120" || body.AfterTwips != "120" || len(blocked) != 0 || caption.BeforeTwips != "100" || caption.AfterTwips != "200" {
		t.Errorf("applyNormativeLayout(body 6pt) body=%+v, caption=%+v, blocked=%v; want 120/120 body and unchanged caption", body, caption, blocked)
	}
}
