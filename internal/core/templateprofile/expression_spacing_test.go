package templateprofile

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestExpressionSpacingIndependentOfDiscretionaryLine(t *testing.T) {
	for _, text := range []string{
		"表达式的行距根据需要采用，段前6磅、段后6磅。",
		"数学表达式的行距根据需要采用，段前6磅，段后6磅。",
		"公式的行距可根据需要设置，段前6磅、段后6磅。",
	} {
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
			rule, blocked := ExecutableStyle(FormulaParagraphStyle(profile.Styles["formula"]))
			if rule.BeforeTwips != "120" || rule.AfterTwips != "120" || rule.Alignment != "" || rule.Line != "" || rule.LineRule != "" || !slices.Contains(blocked, "Line") || !slices.Contains(blocked, "LineRule") {
				t.Errorf("applyNormativeLayout(%q) = before:%q after:%q align:%q line:%q/%q blocked:%v, want independent 120/120 with discretionary line under review", text, rule.BeforeTwips, rule.AfterTwips, rule.Alignment, rule.Line, rule.LineRule, blocked)
			}
			if profile.Styles["body"].BeforeTwips != "" || profile.Styles["formula_number"].BeforeTwips != "" {
				t.Errorf("applyNormativeLayout(%q) unrelated styles = %+v, want formula spacing only", text, profile.Styles)
			}
		})
	}
}

func TestExpressionSpacingOptionalAndAlternativeClausesRemainReview(t *testing.T) {
	for _, text := range []string{
		"表达式的行距根据需要采用，建议段前6磅、段后6磅。",
		"表达式的行距根据需要采用，段前可为6磅、段后6磅。",
		"表达式的行距根据需要采用，段前6磅或12磅、段后6磅。",
		"表达式的行距根据需要采用，段前6磅、段后6磅，或段前12磅、段后12磅。",
		"表达式可采用居中书写，段前6磅、段后6磅。",
	} {
		t.Run(text, func(t *testing.T) {
			profile := &Profile{Styles: map[string]StyleRule{}}
			applyNormativeLayout(profile, []paragraph{{Text: text}}, nil)
			rule, blocked := ExecutableStyle(FormulaParagraphStyle(profile.Styles["formula"]))
			if rule.BeforeTwips != "" || rule.AfterTwips != "" || rule.Alignment != "" || len(blocked) == 0 {
				t.Errorf("applyNormativeLayout(%q) = %+v blocked:%v, want no optional spacing or alignment promoted", text, rule, blocked)
			}
		})
	}
}

func TestExpressionAlignmentAlternativesDoNotChooseCenter(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "表达式采用与正文相同的字号另起一段居中书写，或另起一段空两个汉字符书写，一旦采用了上述两种格式中的一种，全文都要使用同一种格式。"}, {Text: "表达式的行距根据需要采用，段前6磅、段后6磅。"}}, nil)
	rule, blocked := ExecutableStyle(FormulaParagraphStyle(profile.Styles["formula"]))
	if rule.Alignment != "" || rule.FirstLineChars != "" || rule.FirstLineTwips != "" || rule.BeforeTwips != "120" || rule.AfterTwips != "120" || !slices.Contains(blocked, "Alignment") {
		t.Errorf("applyNormativeLayout(real expression alternatives) = %+v blocked:%v, want independent spacing120 and neither center nor two-character indent chosen", rule, blocked)
	}
}

func TestExpressionSpacingConflictsRemainPerProperty(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(profile, []paragraph{{Text: "表达式段前6磅、段后6磅。"}, {Text: "表达式段前12磅。"}}, nil)
	rule, blocked := ExecutableStyle(FormulaParagraphStyle(profile.Styles["formula"]))
	if rule.BeforeTwips != "" || rule.AfterTwips != "120" || !slices.Contains(blocked, "BeforeTwips") || slices.Contains(blocked, "AfterTwips") {
		t.Errorf("applyNormativeLayout(expression before conflict) = %+v blocked:%v, want before conflict with independent after120", rule, blocked)
	}
}

func TestExpressionProseOutsideConfirmedGuideIsNotARequirement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "expression-research.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:r><w:t>表达式的行距根据需要采用，段前6磅、段后6磅。</w:t></w:r></w:p></w:body></w:document>`})
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := profile.Styles["formula"]; ok {
		t.Errorf("Extract(research prose without guide) formula = %+v, want no mandatory formula rule", profile.Styles["formula"])
	}
}

func TestRealUSTCExpressionSpacing(t *testing.T) {
	root := os.Getenv("PAPER_PROFILE_REAL_ROOT")
	if root == "" {
		t.Skip("set PAPER_PROFILE_REAL_ROOT to check original school templates")
	}
	profile, err := Extract(filepath.Join(root, "output", "official-schools-batch3-20261008", "ustc-template.docx"))
	if err != nil {
		t.Fatal(err)
	}
	rule, blocked := ExecutableStyle(FormulaParagraphStyle(profile.Styles["formula"]))
	if rule.BeforeTwips != "120" || rule.AfterTwips != "120" || rule.Line != "" || rule.LineRule != "" || rule.Alignment != "" || rule.FirstLineChars != "" || rule.FontSizeHalfPt != "" || rule.FontASCII != "" || !slices.Contains(blocked, "Line") || !slices.Contains(blocked, "Alignment") {
		t.Errorf("Extract(USTC formula) = %+v blocked:%v, want paragraph spacing120 only with line and alternative alignment under review", rule, blocked)
	}
	if evidence := profile.Styles["formula"].PropertyEvidence["BeforeTwips"]; evidence.State != "resolved" || !strings.Contains(evidence.Source, "表达式的行距根据需要采用，段前6磅、段后6磅。") {
		t.Errorf("Extract(USTC formula before evidence) = %+v, want exact original normative sentence", evidence)
	}
	for _, school := range []string{"hebtu", "hgnu"} {
		p, err := Extract(filepath.Join(root, "output", "official-schools-batch3-20261008", school+"-template.docx"))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := p.Styles["formula"]; ok {
			t.Errorf("Extract(%s formula) = %+v, want no evidence-free formula rule", school, p.Styles["formula"])
		}
	}
}
