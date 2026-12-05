package templateapply

import (
	"context"
	"strings"
	"testing"
)

func TestMixedBodyProofingMarkersDoNotBlockExplicitFormatRepair(t *testing.T) {
	const spellingStart = `<w:proofErr w:type="spellStart"/>`
	const spellingEnd = `<w:proofErr w:type="spellEnd"/>`
	const grammarStart = `<w:proofErr w:type="gramStart"/>`
	const grammarEnd = `<w:proofErr w:type="gramEnd"/>`
	body := `<w:p w14:paraId="ABC123"><w:pPr><w:spacing w:line="240" w:lineRule="exact"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Arial"/><w:sz w:val="20"/></w:rPr><w:t>正文 SNS </w:t></w:r>` + spellingStart + grammarStart + `<w:r><w:rPr><w:i/><w:vertAlign w:val="superscript"/><w:sz w:val="20"/></w:rPr><w:t>[11]</w:t></w:r>` + grammarEnd + spellingEnd + `</w:p>`
	path := writeCQRWSTDocx(t, body)
	if changed, err := ApplyRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || changed != 1 {
		t.Fatalf("ApplyRoleFormatPlan(proofing markers) = %d, %v, want 1, nil", changed, err)
	}
	got := readCQRWSTDocumentXML(t, path)
	for _, marker := range []string{spellingStart, spellingEnd, grammarStart, grammarEnd, `<w:i/>`, `<w:vertAlign w:val="superscript"/>`, `w:ascii="Times New Roman"`, `w:sz w:val="24"`, `w:line="360"`} {
		if !strings.Contains(got, marker) {
			t.Errorf("ApplyRoleFormatPlan(proofing markers) XML missing %s: %s", marker, got)
		}
	}
	if text := paragraphPlainText(got); text != "正文 SNS [11]" {
		t.Errorf("ApplyRoleFormatPlan(proofing markers) text = %q, want unchanged prose", text)
	}
	if issues, err := ValidateRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || len(issues) != 0 {
		t.Errorf("ValidateRoleFormatPlan(proofing markers) = %v, %v, want no issues", issues, err)
	}
	if changed, err := CheckRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || changed != 0 {
		t.Errorf("CheckRoleFormatPlan(proofing markers) = %d, %v, want 0, nil", changed, err)
	}
}

func TestMixedBodyMalformedProofingMarkersRemainProtected(t *testing.T) {
	for _, marker := range []string{`<w:proofErr/>`, `<w:proofErr w:type="futureType"/>`, `<w:proofErr w:type="spellStart"><w:r/></w:proofErr>`, `<w:proofErr w:type="spellStart">text</w:proofErr>`} {
		path := writeCQRWSTDocx(t, `<w:p w14:paraId="ABC123">`+marker+`<w:r><w:t>正文 SNS</w:t></w:r></w:p>`)
		before := readCQRWSTDocumentXML(t, path)
		if changed, err := ApplyRoleFormatPlan(context.Background(), path, mixedBodyTestProfile(), mixedBodyTestRoles()); err != nil || changed != 0 {
			t.Errorf("ApplyRoleFormatPlan(%s) = %d, %v, want 0, nil", marker, changed, err)
		}
		if got := readCQRWSTDocumentXML(t, path); got != before {
			t.Errorf("ApplyRoleFormatPlan(%s) changed protected markup", marker)
		}
	}
}
