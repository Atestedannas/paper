package templateprofile

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeywordLabelInstructionKeepsSchoolBoldAboveReviewedOverride(t *testing.T) {
	for _, tc := range []struct {
		name, note, between            string
		own, explicit, bold, uncertain bool
	}{
		{name: "adjacent bold", note: "Times New Roman,小四号加粗", explicit: true, bold: true},
		{name: "adjacent nonbold", note: "Times New Roman,小四号不加粗", explicit: true},
		{name: "own annotation", note: "Times New Roman,小四号加粗", own: true, explicit: true, bold: true},
		{name: "optional bold", note: "Times New Roman,小四号可加粗", uncertain: true},
		{name: "font family does not mean bold", note: "黑体"},
		{name: "not adjacent", note: "Times New Roman,小四号加粗", between: `<w:p><w:r><w:t>This is real abstract prose between the label and a later note.</w:t></w:r></w:p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "school.docx")
			annotation := `<w:r><w:pict><w:txbxContent><w:p><w:r><w:t>` + tc.note + `</w:t></w:r></w:p></w:txbxContent></w:pict></w:r>`
			own, following := "", `<w:p>`+annotation+`</w:p>`
			if tc.own {
				own, following = annotation, ""
			}
			writeDocxEntries(t, path, map[string]string{
				"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Abstract</w:t></w:r></w:p>` +
					`<w:p><w:r><w:rPr><w:b/></w:rPr><w:t>Keywords:</w:t></w:r><w:r><w:rPr><w:b w:val="0"/></w:rPr><w:t>alpha; beta</w:t></w:r>` + own + `</w:p>` + tc.between + following +
					`<w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p><w:p><w:r><w:t>This is the ordinary body paragraph used as a base style.</w:t></w:r></w:p></w:body></w:document>`,
				"word/styles.xml": `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Arial" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr></w:rPrDefault></w:docDefaults></w:styles>`,
			})
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			label := profile.Styles["keywords_en"]
			evidence := label.PropertyEvidence["Bold"]
			explicit := evidence.State == "resolved" && strings.HasPrefix(evidence.Source, "explicit_requirement:")
			if explicit != tc.explicit || tc.explicit && (!label.BoldSet || label.Bold != tc.bold) {
				t.Errorf("Extract(%s) keyword bold = %t/%t evidence %+v, want explicit=%t bold=%t", tc.name, label.Bold, label.BoldSet, evidence, tc.explicit, tc.bold)
			}
			if tc.explicit {
				for _, property := range []string{"FontASCII", "FontSizeHalfPt"} {
					if p := label.PropertyEvidence[property]; p.State != "resolved" || !strings.HasPrefix(p.Source, "explicit_requirement:") {
						t.Errorf("Extract(%s) keyword %s evidence = %+v, want resolved school requirement", tc.name, property, p)
					}
				}
				if label.FontASCII != "Times New Roman" || label.FontSizeHalfPt != "24" {
					t.Errorf("Extract(%s) keyword font/size = %q/%q, want Times New Roman/24", tc.name, label.FontASCII, label.FontSizeHalfPt)
				}
			}
			if body := profile.Styles["keywords_en_body"]; body.Bold || strings.HasPrefix(body.PropertyEvidence["Bold"].Source, "explicit_requirement:") {
				t.Errorf("Extract(%s) keyword body = %+v, want original nonbold content without label-note authorization", tc.name, body)
			}
			want, attempt := false, false
			if tc.explicit {
				want = tc.bold
				attempt = !want
			}
			if tc.uncertain && label.BoldSet {
				t.Errorf("Extract(%s) bold_set = true, want optional instruction left unresolved", tc.name)
			}
			attemptKeywordReviewedBold(t, path, profile, attempt)
			if got := profile.Styles["keywords_en"].Bold; tc.explicit && got != want {
				t.Errorf("ApplyReviewedRequirements(%s) keyword bold = %t, want school %t retained", tc.name, got, want)
			}
			if !tc.explicit && !tc.uncertain && len(profile.ReviewedRequirements.Rules[0].BlockedProperties) != 0 {
				t.Errorf("ApplyReviewedRequirements(%s) blocked=%v, want no definite school bold instruction", tc.name, profile.ReviewedRequirements.Rules[0].BlockedProperties)
			}
			if !tc.explicit && !tc.uncertain && profile.Styles["keywords_en"].Bold {
				t.Errorf("ApplyReviewedRequirements(%s) bold = true, want permitted nonbold supplement", tc.name)
			}
		})
	}
}

func TestKeywordLabelInstructionRealCQTemplateProtectsBold(t *testing.T) {
	path := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("user-provided CQ school template unavailable")
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, property := range []string{"FontASCII", "FontSizeHalfPt", "Bold"} {
		p := profile.Styles["keywords_en"].PropertyEvidence[property]
		if p.State != "resolved" || !strings.HasPrefix(p.Source, "explicit_requirement:") {
			t.Errorf("Extract(real CQ) keyword %s = %+v, want school note recorded explicitly", property, p)
		}
	}
	attemptKeywordReviewedBold(t, path, profile, false)
	if label := profile.Styles["keywords_en"]; !label.Bold || label.FontSizeHalfPt != "24" || label.FontASCII != "Times New Roman" {
		t.Errorf("ApplyReviewedRequirements(real CQ) label = %+v, want school bold/24/Times New Roman retained", label)
	}
	if body := profile.Styles["keywords_en_body"]; body.Bold {
		t.Errorf("Extract(real CQ) keyword content bold = true, want original nonbold content")
	}
}

func TestKeywordLabelInstructionChineseAndContradictoryNotesKeepScope(t *testing.T) {
	for _, tc := range []struct {
		name, label, own, following, key string
		conflict                         bool
	}{
		{name: "Chinese label", label: "关键词：", following: "宋体小四号加粗", key: "keywords_cn"},
		{name: "contradictory school notes", label: "Keywords:", own: "Times New Roman,小四号加粗", following: "Times New Roman,小四号不加粗", key: "keywords_en", conflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			annotation := func(text string) string {
				if text == "" {
					return ""
				}
				return `<w:r><w:pict><w:txbxContent><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:txbxContent></w:pict></w:r>`
			}
			path := filepath.Join(t.TempDir(), "school.docx")
			writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
				`<w:p><w:r><w:t>` + tc.label + `</w:t></w:r><w:r><w:rPr><w:b w:val="0"/></w:rPr><w:t>model; control</w:t></w:r>` + annotation(tc.own) + `</w:p>` +
				`<w:p>` + annotation(tc.following) + `</w:p><w:p><w:r><w:t>1 Introduction</w:t></w:r></w:p>` +
				`<w:p><w:r><w:t>Ordinary body.</w:t></w:r></w:p></w:body></w:document>`})
			profile, err := Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			label := profile.Styles[tc.key]
			if tc.conflict {
				if label.PropertyEvidence["Bold"].State != "conflict" || label.BoldSet {
					t.Errorf("Extract(%s) label bold = %+v, want explicit conflict retained", tc.name, label)
				}
				attemptKeywordReviewedBold(t, path, profile, false)
				if len(profile.ReviewedRequirements.Rules[0].BlockedProperties) != 1 || profile.ReviewedRequirements.Rules[0].BlockedProperties[0] != "Bold" {
					t.Errorf("ApplyReviewedRequirements(%s) blocked = %v, want school Bold conflict protected", tc.name, profile.ReviewedRequirements.Rules[0].BlockedProperties)
				}
			} else if label.FontEastAsia != "宋体" || label.FontSizeHalfPt != "24" || !label.BoldSet || !label.Bold {
				t.Errorf("Extract(%s) label = %+v, want Chinese school instruction 宋体/24/bold", tc.name, label)
			}
			if content := profile.Styles[tc.key+"_body"]; content.Bold || strings.HasPrefix(content.PropertyEvidence["Bold"].Source, "explicit_requirement:") {
				t.Errorf("Extract(%s) content = %+v, want original nonbold content without label instructions", tc.name, content)
			}
		})
	}
}

func attemptKeywordReviewedBold(t *testing.T, reference string, profile *Profile, value bool) {
	t.Helper()
	raw, err := os.ReadFile(reference)
	if err != nil {
		t.Fatal(err)
	}
	pack := &ReviewedRulePack{
		Version: ReviewedRequirementsVersion, ApprovalPolicy: ReviewedApprovalPolicy,
		SchoolTemplateSHA256: profile.TemplateSHA, ReferencePath: reference, ReferenceSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)),
		Rules: []ReviewedRule{{ID: "attempt-label-bold", StyleKey: "keywords_en", Role: "keywords_en",
			Properties:    map[string]json.RawMessage{"Bold": json.RawMessage(fmt.Sprintf("%t", value))},
			EvidencePaths: []string{"word/document.xml:/w:document/w:body/w:p[2]"}}},
	}
	if err := ApplyReviewedRequirements(profile, pack); err != nil {
		t.Fatal(err)
	}
}
