package paperast

import "testing"

func TestSelfClosingPrefixDoesNotSupplyParagraphIdentity(t *testing.T) {
	doc := `<w:document><w:body><w:p w14:paraId="AAAA1111"/><w:p w14:paraId="BBBB2222"><w:r><w:t>第二部分</w:t></w:r></w:p><w:p w14:paraId="CCCC3333"><w:r><w:t>第二部分</w:t></w:r></w:p></w:body></w:document>`
	nodes := ExtractDocumentXML(doc).Nodes
	if len(nodes) != 2 || nodes[0].NodeID != "p:BBBB2222" || nodes[0].ParaID != "BBBB2222" || nodes[0].Index != 0 || nodes[1].NodeID != "p:CCCC3333" || nodes[1].Index != 1 {
		t.Fatalf("actual paragraph identity/legacy grouped indices changed incorrectly: %#v", nodes)
	}
}
