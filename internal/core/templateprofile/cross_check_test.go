package templateprofile

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCrossCheckExplicitRulesOverridesPollutedTableSampleAndRecordsConflict(t *testing.T) {
	profile := &Profile{
		Styles: map[string]StyleRule{
			"table_body": {
				Label:          "table_body",
				FontEastAsia:   "宋体",
				FontSizeHalfPt: "36",
				Bold:           true,
				BoldSet:        true,
				Alignment:      "left",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontSizeHalfPt": {Value: "36", State: "resolved", Source: "cluster_majority_consensus"},
					"Bold":           {Value: "true", State: "resolved", Source: "cluster_majority_consensus"},
				},
			},
		},
	}
	bindings := []CalloutRoleBinding{
		{
			Role:        "table_body",
			CalloutText: "表头及内容：均使用宋体、五号，不加粗，居中",
			Parsed: CalloutParsedRule{
				RawText:        "表头及内容：均使用宋体、五号，不加粗，居中",
				FontEastAsia:   "宋体",
				FontSizeHalfPt: "21",
				Bold:           false,
				BoldSet:        true,
				Alignment:      "center",
			},
		},
	}

	CrossCheckExplicitRulesAgainstSamples(profile, bindings)

	tb := profile.Styles["table_body"]
	if tb.FontSizeHalfPt != "21" || tb.ComplexSizeHalfPt != "21" {
		t.Fatalf("expected table_body size overridden to 21, got %q/%q", tb.FontSizeHalfPt, tb.ComplexSizeHalfPt)
	}
	if !tb.BoldSet || tb.Bold {
		t.Fatalf("expected table_body bold overridden to false, got bold=%v set=%v", tb.Bold, tb.BoldSet)
	}
	if tb.Alignment != "center" {
		t.Fatalf("expected table_body alignment overridden to center, got %q", tb.Alignment)
	}
	if len(profile.Conflicts) < 3 {
		t.Fatalf("expected >= 3 recorded RuleConflicts (size, bold, alignment), got %+v", profile.Conflicts)
	}
}

func TestCrossCheckRespectsUserReviewedRequirementPrecedence(t *testing.T) {
	profile := &Profile{
		Styles: map[string]StyleRule{
			"body": {
				Label:          "body",
				FontSizeHalfPt: "22",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontSizeHalfPt": {Value: "22", State: "resolved", Source: "user_reviewed_requirement:override"},
				},
			},
		},
	}
	bindings := []CalloutRoleBinding{
		{
			Role:        "body",
			CalloutText: "正文：宋体小四号",
			Parsed:      CalloutParsedRule{RawText: "正文：宋体小四号", FontSizeHalfPt: "24"},
		},
	}

	CrossCheckExplicitRulesAgainstSamples(profile, bindings)

	if got := profile.Styles["body"].FontSizeHalfPt; got != "22" {
		t.Fatalf("user_reviewed_requirement must not be overridden, got %q", got)
	}
	if len(profile.Conflicts) != 0 {
		t.Fatalf("expected zero conflicts when user override blocks change, got %+v", profile.Conflicts)
	}
}

func TestCrossCheckOutlierLargeFontGuardAndWordCommentsBinding(t *testing.T) {
	docXML := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>致谢内容</w:t></w:r><w:r><w:commentReference w:id="5"/></w:r></w:p>` +
		`</w:body></w:document>`
	commentsXML := `<w:comments xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:comment w:id="5"><w:p><w:r><w:t>致谢内容：宋体五号，1.5倍行距，不加粗。</w:t></w:r></w:p></w:comment>` +
		`</w:comments>`

	bindings := ExtractCalloutAndCommentRoleBindings(docXML, commentsXML, nil, "")
	if len(bindings) != 1 || bindings[0].Role != "acknowledgements" || bindings[0].Parsed.FontSizeHalfPt != "21" {
		t.Fatalf("ExtractCalloutAndCommentRoleBindings() = %+v", bindings)
	}

	profile := &Profile{
		Styles: map[string]StyleRule{
			"table_body": {
				Label:          "table_body",
				FontSizeHalfPt: "36",
				PropertyEvidence: map[string]PropertyEvidence{
					"FontSizeHalfPt": {Value: "36", State: "resolved", Source: "cluster_majority_consensus"},
				},
			},
			"acknowledgements": {
				Label:          "acknowledgements",
				FontSizeHalfPt: "24",
				Bold:           true,
				BoldSet:        true,
			},
		},
	}
	CrossCheckExplicitRulesAgainstSamples(profile, bindings)

	if got := profile.Styles["table_body"].FontSizeHalfPt; got != "21" {
		t.Fatalf("expected outlier_large_font_guard to revert table_body sz=36 -> 21, got %q", got)
	}
	if got := profile.Styles["acknowledgements"].FontSizeHalfPt; got != "21" || profile.Styles["acknowledgements"].Bold {
		t.Fatalf("expected word_comment explicit rule to override acknowledgements, got %+v", profile.Styles["acknowledgements"])
	}
}

func TestRealCQRWSTBuildPreservesTableBodyFivePtAndNonBold(t *testing.T) {
	tplPath := filepath.Join("..", "..", "..", "uploads", "template.docx")
	if _, err := os.Stat(tplPath); err != nil {
		t.Skipf("uploads/template.docx unavailable: %v", err)
	}
	profile, err := Build(context.Background(), tplPath, Options{})
	if err != nil {
		t.Fatalf("Build(%s) failed: %v", tplPath, err)
	}
	tb := profile.Styles["table_body"]
	if tb.FontSizeHalfPt != "21" || tb.Bold {
		t.Fatalf("table_body style polluted after Build: fontSize=%q bold=%v conflicts=%+v", tb.FontSizeHalfPt, tb.Bold, profile.Conflicts)
	}
}

func TestRealTemplateTableHeaderBoldExtraction(t *testing.T) {
	tplPath := filepath.Join("..", "..", "..", "uploads", "template.docx")
	if _, err := os.Stat(tplPath); err == nil {
		profile, err := Build(context.Background(), tplPath, Options{})
		if err != nil {
			t.Fatalf("Build(%s) failed: %v", tplPath, err)
		}
		th, ok := profile.Styles["table_header"]
		if !ok || !th.BoldSet || !th.Bold {
			t.Fatalf("expected CQRWST table_header BoldSet=true Bold=true from exemplar tables, got ok=%v %+v", ok, th)
		}
		if th.FontSizeHalfPt != "21" || th.Alignment != "center" {
			t.Fatalf("expected CQRWST table_header sz=21 center, got sz=%q align=%q", th.FontSizeHalfPt, th.Alignment)
		}
		tb := profile.Styles["table_body"]
		if !tb.BoldSet || tb.Bold {
			t.Fatalf("expected CQRWST table_body BoldSet=true Bold=false, got %+v", tb)
		}
	}

	cqPath := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
	if _, err := os.Stat(cqPath); err == nil {
		profile, err := Build(context.Background(), cqPath, Options{})
		if err != nil {
			t.Fatalf("Build(%s) failed: %v", cqPath, err)
		}
		if th, ok := profile.Styles["table_header"]; ok && th.BoldSet && th.Bold {
			t.Fatalf("expected CQIE table_header Bold=false from exemplar table, got %+v", th)
		}
	}
}

func TestRealCQRWSTBuildExtractsTOCEntry2And3(t *testing.T) {
	tplPath := filepath.Join("..", "..", "..", "uploads", "template.docx")
	if _, err := os.Stat(tplPath); err != nil {
		t.Skipf("uploads/template.docx unavailable: %v", err)
	}
	profile, err := Build(context.Background(), tplPath, Options{})
	if err != nil {
		t.Fatalf("Build(%s) failed: %v", tplPath, err)
	}
	t2, ok := profile.Styles["toc_entry_2"]
	if !ok {
		t.Fatalf("expected toc_entry_2 extracted from CQRWST template, got styles keys without toc_entry_2")
	}
	if t2.FontEastAsia != "宋体" || t2.FontSizeHalfPt != "21" || t2.Line != "360" || t2.LineRule != "auto" {
		t.Fatalf("CQRWST toc_entry_2 = %+v, want 宋体/21/360(auto)", t2)
	}
}
