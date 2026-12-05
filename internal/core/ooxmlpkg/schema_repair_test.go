package ooxmlpkg

import (
	"strings"
	"testing"
)

func TestRepairSingletonRelationshipsRemovesDuplicateSettings(t *testing.T) {
	input := []byte(`<Relationships>` +
		`<Relationship Id="rId1" Type="` + officeRelationshipPrefix + `settings" Target="settings.xml"></Relationship>` +
		`<Relationship Id="rId2" Type="` + officeRelationshipPrefix + `settings" Target="settings.xml"/>` +
		`<Relationship Id="rId3" Type="` + officeRelationshipPrefix + `header" Target="header1.xml"/>` +
		`</Relationships>`)
	output, relationships, changed := repairSingletonRelationships(input)
	if changed != 1 || strings.Contains(string(output), `Id="rId2"`) || len(relationships) != 2 {
		t.Fatalf("changed=%d relationships=%#v output=%s", changed, relationships, output)
	}
}

func TestRepairHeaderFooterReferencesUsesMatchingPartNumber(t *testing.T) {
	relationships := []packageRelationship{
		{ID: "rId1", Type: officeRelationshipPrefix + "header", Target: "header2.xml"},
		{ID: "rId2", Type: officeRelationshipPrefix + "footer", Target: "footer2.xml"},
	}
	input := []byte(`<w:sectPr><w:footerReference w:type="default" r:id="rId1"/></w:sectPr>`)
	output, changed := repairHeaderFooterReferences(input, relationships)
	if changed != 1 || !strings.Contains(string(output), `r:id="rId2"`) {
		t.Fatalf("changed=%d output=%s", changed, output)
	}
}

func TestRepairMarkupCompatibilityRequiresUsesDeclaredMatchingNamespace(t *testing.T) {
	input := []byte(`<w:settings><mc:AlternateContent xmlns:mc="mc" xmlns:w="http://www.wps.cn/officeDocument/2013/wpsCustomData"><mc:Choice Requires="wpsCustomData"><w:x/></mc:Choice></mc:AlternateContent></w:settings>`)
	output, changed := repairMarkupCompatibilityRequires(input)
	if changed != 1 || !strings.Contains(string(output), `Requires="w"`) {
		t.Fatalf("changed=%d output=%s", changed, output)
	}
}

func TestRepairPropertyBlockOrdersTableAndRowProperties(t *testing.T) {
	table, changed, err := RepairPropertyBlock(
		[]byte(`<w:tblPr><w:jc/><w:tblStyle/><w:tblW/></w:tblPr>`),
		"tblPr",
	)
	if err != nil || !changed || string(table) != `<w:tblPr><w:tblStyle/><w:tblW/><w:jc/></w:tblPr>` {
		t.Fatalf("table changed=%v err=%v output=%s", changed, err, table)
	}
	row, changed, err := RepairPropertyBlock(
		[]byte(`<w:tr><w:trPr/><w:tblPrEx/><w:tc/><w:tc/></w:tr>`),
		"tr",
	)
	if err != nil || !changed || string(row) != `<w:tr><w:tblPrEx/><w:trPr/><w:tc/><w:tc/></w:tr>` {
		t.Fatalf("row changed=%v err=%v output=%s", changed, err, row)
	}
}
