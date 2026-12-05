package paperast

import (
	"strings"
	"testing"
)

func TestNativeTOCOutlineTargetRequiresCompleteUniqueFieldScope(t *testing.T) {
	const begin = `<w:p><w:r><w:fldChar w:fldCharType="begin"/><w:instrText>TOC \o "1-3" \h \u</w:instrText><w:fldChar w:fldCharType="separate"/></w:r></w:p>`
	const end = `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	const entry = `<w:p w14:paraId="AA0101"><w:hyperlink w:anchor="backmatter"><w:r><w:t>参考文献</w:t><w:tab/><w:t>30</w:t></w:r></w:hyperlink></w:p>`
	const target = `<w:p w14:paraId="AA0102"><w:pPr><w:outlineLvl w:val="0"/></w:pPr><w:bookmarkStart w:id="1" w:name="backmatter"/><w:r><w:t>参考文献</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	for _, tc := range []struct {
		name, body string
		level      int
	}{
		{name: "native outline", body: begin + entry + end + target, level: 1},
		{name: "outside native field", body: `<w:p><w:r><w:t>目录</w:t></w:r></w:p>` + begin + end + entry + target},
		{name: "duplicate cached target", body: begin + entry + strings.ReplaceAll(entry, "AA0101", "AA0103") + end + target},
		{name: "target inside cache", body: begin + entry + target + end},
		{name: "unclosed native field", body: begin + entry + target},
		{name: "wrong target title", body: begin + entry + end + strings.ReplaceAll(target, "参考文献", "致谢")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := ExtractDocumentXML(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + tc.body + `</w:body></w:document>`)
			found := false
			for _, node := range snapshot.Nodes {
				if node.NodeID != "p:AA0101" {
					continue
				}
				found = true
				if node.LogicalLevel != tc.level {
					t.Errorf("ExtractDocumentXML(%s).LogicalLevel = %d, want %d; role/evidence=%s/%v", tc.name, node.LogicalLevel, tc.level, node.SemanticRole, node.Evidence)
				}
			}
			if !found {
				t.Fatalf("ExtractDocumentXML(%s) lost source TOC paragraph AA0101", tc.name)
			}
		})
	}
}
