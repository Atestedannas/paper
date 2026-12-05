package verify

import "testing"

func TestInactiveFirstFooterDoesNotLinkSections(t *testing.T) {
	xml := `<w:document><w:body><w:p><w:pPr><w:sectPr><w:footerReference w:type="default" r:id="rId3"/></w:sectPr></w:pPr></w:p><w:sectPr><w:footerReference w:type="default" r:id="rId26"/><w:footerReference w:type="first" r:id="rId3"/></w:sectPr></w:body></w:document>`
	var result Result
	addSectionHeaderFooterIssues(xml, &result)
	if hasIssueKind(result.RepairableIssues, "linked_header_footer_sections") {
		t.Fatalf("inactive slot rejected: %#v", result)
	}
}
