package templateapply

import (
	"context"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNativeTOCBackmatterOutlineReachesSavedDOCX(t *testing.T) {
	for _, tc := range []struct {
		name, title, properties, styles string
		level                           int
	}{
		{name: "references direct", title: "参考文献", properties: `<w:outlineLvl w:val="0"/>`, level: 1},
		{name: "acknowledgements second level", title: "致  谢", properties: `<w:outlineLvl w:val="1"/>`, level: 2},
		{name: "inherited outline", title: "参考文献", properties: `<w:pStyle w:val="Copied"/>`, styles: `<w:style w:type="paragraph" w:styleId="Base"><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="Copied"><w:basedOn w:val="Base"/></w:style>`, level: 1},
		{name: "direct overrides inherited", title: "致  谢", properties: `<w:pStyle w:val="Base"/><w:outlineLvl w:val="1"/>`, styles: `<w:style w:type="paragraph" w:styleId="Base"><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style>`, level: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := nativeBackmatterTOCFixture(t, tc.title, tc.title, tc.properties, tc.styles, "", true)
			ast, err := paperast.Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
			var entry roleclassify.Assignment
			for _, assignment := range assignments {
				if assignment.NodeID == "p:AA0101" {
					entry = assignment
				}
			}
			if entry.Role != "toc_entry" || entry.LogicalLevel != tc.level || !entry.Trusted {
				t.Errorf("Extract/Freeze(%s) entry = %s/level%d/trusted%t/%s, want toc_entry/level%d/trustedtrue", tc.name, entry.Role, entry.LogicalLevel, entry.Trusted, entry.ReviewReason, tc.level)
			}
			// These constants are the approved CQ08 properties. Assignments come
			// from the real parser and freeze, not a hand-written writer plan.
			profile := &templateprofile.Profile{Styles: map[string]templateprofile.StyleRule{
				"toc_entry":   {Alignment: "both", FontASCII: "Times New Roman"},
				"toc_entry_2": {Alignment: "both", FontASCII: "Times New Roman"},
			}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
				t.Fatal(err)
			}
			paragraph := paragraphContaining(readCQRWSTDocumentXML(t, path), `w14:paraId="AA0101"`)
			for _, want := range []string{`<w:jc w:val="both"/>`, `w:ascii="Times New Roman"`, `<w:t>30</w:t>`, `w:anchor="backmatter"`} {
				if !strings.Contains(paragraph, want) {
					t.Errorf("ApplyRoleFormatPlan(%s) saved TOC row missing %s, want approved alignment/ASCII with original cache/link", tc.name, want)
				}
			}
			if strings.Contains(paragraph, `w:ascii="宋体"`) {
				t.Errorf("ApplyRoleFormatPlan(%s) saved TOC row still has ASCII 宋体, want Times New Roman on title and cached page runs", tc.name)
			}
		})
	}
}

func TestNativeTOCBackmatterRequiresCertainOutlineAndFieldTarget(t *testing.T) {
	for _, tc := range []struct {
		name, target, properties, styles, extra string
		closed                                  bool
	}{
		{name: "no outline", target: "参考文献", closed: true},
		{name: "outline disabled", target: "参考文献", properties: `<w:outlineLvl w:val="9"/>`, closed: true},
		{name: "invalid outline", target: "参考文献", properties: `<w:outlineLvl w:val="bad"/>`, closed: true},
		{name: "missing style", target: "参考文献", properties: `<w:pStyle w:val="Missing"/>`, closed: true},
		{name: "style cycle", target: "参考文献", properties: `<w:pStyle w:val="Cycle"/>`, styles: `<w:style w:type="paragraph" w:styleId="Cycle"><w:basedOn w:val="Cycle"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style>`, closed: true},
		{name: "wrong title", target: "致  谢", properties: `<w:outlineLvl w:val="0"/>`, closed: true},
		{name: "duplicate bookmark", target: "参考文献", properties: `<w:outlineLvl w:val="0"/>`, extra: `<w:p><w:bookmarkStart w:id="2" w:name="backmatter"/><w:r><w:t>另一个书签</w:t></w:r><w:bookmarkEnd w:id="2"/></w:p>`, closed: true},
		{name: "unclosed field", target: "参考文献", properties: `<w:outlineLvl w:val="0"/>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := nativeBackmatterTOCFixture(t, "参考文献", tc.target, tc.properties, tc.styles, tc.extra, tc.closed)
			ast, err := paperast.Extract(path)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, entry := range roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes)) {
				if entry.NodeID != "p:AA0101" {
					continue
				}
				found = true
				if entry.LogicalLevel != 0 || entry.Trusted {
					t.Errorf("Extract/Freeze(%s) entry = %s/level%d/trusted%t, want unresolved and preserved", tc.name, entry.Role, entry.LogicalLevel, entry.Trusted)
				}
			}
			if !found {
				t.Fatalf("Extract/Freeze(%s) lost source TOC paragraph AA0101", tc.name)
			}
		})
	}
}

func nativeBackmatterTOCFixture(t *testing.T, title, target, properties, styles, extra string, closed bool) string {
	t.Helper()
	end := ""
	if closed {
		end = `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	font := `<w:rPr><w:rFonts w:ascii="宋体" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr>`
	body := `<w:sdt><w:sdtContent><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC \o "1-3" \h \u</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p>` +
		`<w:p w14:paraId="AA0101"><w:hyperlink w:anchor="backmatter"><w:r>` + font + `<w:t>` + title + `</w:t></w:r><w:r>` + font + `<w:tab/><w:t>30</w:t></w:r></w:hyperlink>` + end + `</w:p></w:sdtContent></w:sdt>` +
		`<w:p w14:paraId="AA0102"><w:pPr>` + properties + `</w:pPr><w:bookmarkStart w:id="1" w:name="backmatter"/><w:r><w:t>` + target + `</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` + extra
	return writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + body + `</w:body></w:document>`,
		"word/styles.xml":   `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + styles + `</w:styles>`,
	})
}
