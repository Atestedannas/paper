package repaircontract

import "testing"

func TestHeaderFieldEquivalentSelectorsPreserveStructure(t *testing.T) {
	snapshot := func(code string) StructureSnapshot {
		t.Helper()
		entries := map[string]string{
			"word/document.xml":            `<w:document xmlns:w="urn:w"><w:body/></w:document>`,
			"word/styles.xml":              `<w:styles xmlns:w="urn:w"><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/></w:style></w:styles>`,
			"word/header1.xml":             `<w:hdr xmlns:w="urn:w"><w:fldSimple w:instr="` + code + `"/></w:hdr>`,
			"word/_rels/document.xml.rels": `<Relationships><Relationship Id="h" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/><Relationship Id="s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`,
		}
		result, err := CaptureStructure(writeStructurePackage(t, entries))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := snapshot(`STYLEREF &quot;heading 1&quot; \n`)
	for _, tc := range []struct {
		code    string
		allowed bool
	}{
		{`STYLEREF 1 \n`, true},
		{`STYLEREF Heading1 \n`, true},
		{`STYLEREF 2 \n`, false},
		{`STYLEREF 1`, false},
		{`PAGE`, false},
	} {
		issues := ValidateStructurePreserved(before, snapshot(tc.code))
		if (len(issues) == 0) != tc.allowed {
			t.Errorf("%s: allowed=%v, issues=%v", tc.code, tc.allowed, issues)
		}
	}
}
