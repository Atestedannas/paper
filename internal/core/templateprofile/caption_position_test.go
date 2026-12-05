package templateprofile

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNormativeCaptionPositionsUseExplicitClauses(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{}}
	applyNormativeLayout(p, []paragraph{
		{Text: "表序和表题置于表格上方中间位置，无表题的表序置于表格的左上方或右上方（同一篇论文位置应一致）。表序、表题和表格内字体均为五号宋体。"},
		{Text: "第三，关于插图。图序逐章单独编序。图序和图题置于图下方中间位置。图序、图题和图内字体均为五号宋体。"},
	}, nil)
	if p.RulePack.TableCaptionPosition != "above" || p.RulePack.FigureCaptionPosition != "below" {
		t.Errorf("applyNormativeLayout(explicit caption clauses) positions = %q/%q, want above/below", p.RulePack.TableCaptionPosition, p.RulePack.FigureCaptionPosition)
	}
}

func TestCaptionPositionEvidenceDoesNotResolveUnrelatedStyleReview(t *testing.T) {
	p := &Profile{Styles: map[string]StyleRule{"table_caption": {Alignment: "center", ReviewRequired: true}}}
	applyNormativeCaptionPositions(p, []paragraph{{Text: "表题置于表格上方。"}})
	rule, _ := ExecutableStyle(p.Styles["table_caption"])
	if !rule.ReviewRequired {
		t.Error("ExecutableStyle(caption position only) cleared an unrelated style review, want preserved")
	}
}

func TestExtractAndBuildRetainCaptionPositions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "caption-guide.docx")
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>排版说明</w:t></w:r></w:p><w:p><w:r><w:t>表序和表题置于表格上方中间位置。</w:t></w:r></w:p><w:p><w:r><w:t>图序和图题置于图下方中间位置。</w:t></w:r></w:p></w:body></w:document>`})
	assertCaptionPositionBuild(t, path)
}

func TestExtractRealCaptionPositionRequirements(t *testing.T) {
	path := os.Getenv("PAPER_CAPTION_TEMPLATE")
	if path == "" {
		t.Skip("set PAPER_CAPTION_TEMPLATE to the reviewed local template")
	}
	assertCaptionPositionBuild(t, path)
}

func assertCaptionPositionBuild(t *testing.T, path string) {
	t.Helper()
	for _, build := range []func() (*Profile, error){func() (*Profile, error) { return Extract(path) }, func() (*Profile, error) { return Build(context.Background(), path, Options{}) }} {
		profile, err := build()
		if err != nil {
			t.Fatalf("Extract/Build(%q) error = %v, want nil", path, err)
		}
		if profile.RulePack.TableCaptionPosition != "above" || profile.RulePack.FigureCaptionPosition != "below" || profile.Styles["table_caption"].PropertyEvidence["CaptionPosition"].Source == "" || profile.Styles["figure_caption"].PropertyEvidence["CaptionPosition"].Source == "" {
			t.Errorf("Extract/Build(%q) positions/evidence = %q/%q/%v/%v, want above/below with source evidence", path, profile.RulePack.TableCaptionPosition, profile.RulePack.FigureCaptionPosition, profile.Styles["table_caption"].PropertyEvidence["CaptionPosition"], profile.Styles["figure_caption"].PropertyEvidence["CaptionPosition"])
		}
	}
}

func TestNormativeCaptionPositionsDoNotInventOptionalOrConflictingRules(t *testing.T) {
	for _, tc := range []struct {
		name  string
		texts []string
	}{
		{name: "absent", texts: []string{"正文使用小四号宋体。"}},
		{name: "optional", texts: []string{"表题可置于表上方。"}},
		{name: "negative", texts: []string{"表题不得置于表上方。"}},
		{name: "suggested", texts: []string{"建议表题置于表上方。"}},
		{name: "alternative", texts: []string{"表题置于表上方或下方。"}},
		{name: "wrong object", texts: []string{"表题置于图上方。"}},
		{name: "conflict", texts: []string{"表题置于表上方。", "表题置于表下方。"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Profile{Styles: map[string]StyleRule{}}
			var guide []paragraph
			for _, text := range tc.texts {
				guide = append(guide, paragraph{Text: text})
			}
			applyNormativeLayout(p, guide, nil)
			applyNormativeLayout(p, guide, nil)
			if p.RulePack.TableCaptionPosition != "" {
				t.Errorf("applyNormativeLayout(%s) table position = %q, want no executable rule", tc.name, p.RulePack.TableCaptionPosition)
			}
		})
	}
}
