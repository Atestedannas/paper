package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestLinkedUnnumberedChapterUsesTargetRuleAcrossWriters(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"toc_entry":         {FontASCII: "Times New Roman", FontHAnsi: "Times New Roman", FontSizeHalfPt: "20"},
		"toc_entry_chapter": {FontASCII: "Arial", FontHAnsi: "Arial", FontSizeHalfPt: "24"},
	}}
	body := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p>` +
		`<w:p w14:paraId="4DC182BD"><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="_Toc168528809"><w:r><w:t>Summary and Prospect</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>53</w:t></w:r></w:hyperlink></w:p>` +
		`<w:p w14:paraId="467BFCC1"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="_Toc168528809"/><w:r><w:t>总结与展望</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	for _, writer := range []string{"role", "legacy"} {
		t.Run(writer, func(t *testing.T) {
			path := writeCQRWSTDocx(t, body)
			snapshot, err := paperast.Extract(path)
			if err != nil {
				t.Fatalf("Extract(linked unnumbered chapter) error = %v, want nil", err)
			}
			assignments := roleclassify.Freeze(snapshot.Nodes)
			plan := BuildRoleFormatPlan(profile, assignments)
			if got := plan[1].RuleKey; got != "toc_entry_chapter" {
				t.Errorf("BuildRoleFormatPlan(Summary and Prospect -> 总结与展望).RuleKey = %q, want toc_entry_chapter", got)
			}
			if got := assignments[1].Text; got != "Summary and Prospect53" {
				t.Errorf("Freeze(linked unnumbered chapter).Text = %q, want original Summary and Prospect53", got)
			}
			if target := assignments[1].TOCTarget; target == nil || target.State != "resolved" || target.NodeID != "p:467BFCC1" || !strings.Contains(strings.Join(target.Evidence, ";"), "review:toc_title_translation_unverified") {
				t.Errorf("Freeze(Summary and Prospect -> 总结与展望).TOCTarget = %+v, want resolved target with translation unverified", target)
			}
			if writer == "legacy" {
				_, err = ApplyTemplateProfileTOCStyles(context.Background(), path, profile)
			} else {
				_, err = ApplyRoleFormatPlan(context.Background(), path, profile, assignments)
			}
			if err != nil {
				t.Fatalf("Apply(%s linked unnumbered chapter) error = %v, want nil", writer, err)
			}
			written := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(written, `w:ascii="Arial"`) {
				t.Errorf("Apply(%s linked unnumbered chapter) = %s, want chapter Arial font", writer, written)
			}
			if issues, err := ValidateRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || len(issues) != 0 {
				t.Errorf("ValidateRoleFormatPlan(%s linked unnumbered chapter) = %v, %v, want no issues", writer, issues, err)
			}
			final, err := paperast.Extract(path)
			if err != nil {
				t.Fatalf("Extract(saved %s linked unnumbered chapter) error = %v, want nil", writer, err)
			}
			translationReview := false
			for _, issue := range paperast.ValidateLinkedTOC(final.Nodes) {
				translationReview = translationReview || issue.Kind == "toc_title_translation_unverified"
			}
			if !translationReview {
				t.Errorf("ValidateLinkedTOC(saved %s linked unnumbered chapter) = %v, want translation unverified", writer, paperast.ValidateLinkedTOC(final.Nodes))
			}
		})
	}
}

func TestLinkedChapterRuleRejectsUnprovenTargets(t *testing.T) {
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
		"toc_entry":         {FontASCII: "Times New Roman", FontSizeHalfPt: "20"},
		"toc_entry_chapter": {FontASCII: "Arial", FontSizeHalfPt: "24"},
	}}
	bookmark := `<w:bookmarkStart w:id="1" w:name="chapter"/>`
	chapter := `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr>` + bookmark + `<w:r><w:t>总结与展望</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	for _, tc := range []struct {
		name, targets string
	}{
		{name: "missing bookmark"},
		{name: "duplicate bookmark", targets: chapter + chapter},
		{name: "duplicate target node identity", targets: `<w:p w14:paraId="BBBB0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr>` + bookmark + `<w:r><w:t>1 总结与展望</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p><w:p w14:paraId="BBBB0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>2 研究方法</w:t></w:r></w:p>`},
		{name: "references title", targets: `<w:p>` + bookmark + `<w:r><w:t>参考文献</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`},
		{name: "ordinary body", targets: `<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:r><w:t>1 研究</w:t></w:r></w:p><w:p>` + bookmark + `<w:r><w:t>这是包含研究说明的一段普通正文。</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`},
		{name: "appendix title", targets: `<w:p>` + bookmark + `<w:r><w:t>附录A</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`},
		{name: "untrusted heading", targets: `<w:p>` + bookmark + `<w:r><w:t>1 研究方法</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `<w:p><w:r><w:t>Contents</w:t></w:r></w:p><w:p w14:paraId="AAAA0001"><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="chapter"><w:r><w:t>1 Summary and Prospect</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>53</w:t></w:r></w:hyperlink></w:p>` + tc.targets
			path := writeCQRWSTDocx(t, body)
			snapshot, err := paperast.Extract(path)
			if err != nil {
				t.Fatalf("Extract(%s target) error = %v, want nil", tc.name, err)
			}
			assignments := roleclassify.Freeze(snapshot.Nodes)
			plan := BuildRoleFormatPlan(profile, assignments)
			if got := plan[1].RuleKey; got != "toc_entry" {
				t.Errorf("BuildRoleFormatPlan(%s target).RuleKey = %q, want toc_entry", tc.name, got)
			}
			if _, err := ApplyTemplateProfileTOCStyles(context.Background(), path, profile); err != nil {
				t.Fatalf("ApplyTemplateProfileTOCStyles(%s target) error = %v, want nil", tc.name, err)
			}
			if got := readCQRWSTDocumentXML(t, path); strings.Contains(got, `w:ascii="Arial"`) {
				t.Errorf("ApplyTemplateProfileTOCStyles(%s target) = %s, want no chapter Arial font", tc.name, got)
			}
		})
	}
}

func TestLinkedChapterWithoutCachedLevelUsesTargetSemantics(t *testing.T) {
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p><w:r><w:t>Contents</w:t></w:r></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TOC </w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
		`<w:p w14:paraId="AAAA0001"><w:hyperlink w:anchor="chapter"><w:r><w:t>Summary and Prospect</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>53</w:t></w:r></w:hyperlink></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` +
		`<w:p w14:paraId="BBBB0001"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter"/><w:r><w:t>总结与展望</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`</w:body></w:document>`
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": document})
	snapshot, err := paperast.Extract(path)
	if err != nil {
		t.Fatalf("Extract(TOC without cached level) error = %v, want nil", err)
	}
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry_chapter": {FontASCII: "Arial"}}}
	for _, item := range BuildRoleFormatPlan(profile, roleclassify.Freeze(snapshot.Nodes)) {
		if item.NodeID == "p:AAAA0001" && (!item.Apply || item.RuleKey != "toc_entry_chapter") {
			t.Errorf("BuildRoleFormatPlan(TOC without cached level) = %+v, want executable toc_entry_chapter", item)
		}
	}
}

func TestLegacyTOCWriterPreservesConflictingFieldScope(t *testing.T) {
	begin := `<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText> TOC </w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>`
	end := `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	document := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
		`<w:p><w:r><w:t>Contents</w:t></w:r></w:p>` + begin + begin +
		`<w:p w14:paraId="AAAA0001"><w:pPr><w:pStyle w:val="TOC1"/></w:pPr><w:hyperlink w:anchor="chapter"><w:r><w:t>1 Summary and Prospect</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>53</w:t></w:r></w:hyperlink></w:p>` + end + end +
		`<w:p><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="chapter"/><w:r><w:t>1 总结与展望</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p></w:body></w:document>`
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": document})
	profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{"toc_entry_chapter": {FontASCII: "Arial"}}}
	if _, err := ApplyTemplateProfileTOCStyles(context.Background(), path, profile); err != nil {
		t.Fatalf("ApplyTemplateProfileTOCStyles(conflicting TOC scope) error = %v, want nil", err)
	}
	if got := readCQRWSTDocumentXML(t, path); strings.Contains(got, `w:ascii="Arial"`) {
		t.Errorf("ApplyTemplateProfileTOCStyles(conflicting TOC scope) = %s, want original unresolved row", got)
	}
}
