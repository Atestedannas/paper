package ooxmlpatch

import (
	"strings"
	"testing"
)

func TestParagraphSpacingDoesNotChangeCharacterOrHistoricalSpacing(t *testing.T) {
	for _, direct := range []string{"", `<w:spacing w:line="200"/>`} {
		character := `<w:rPr><w:spacing w:val="20"/><w:i/></w:rPr>`
		history := `<w:pPrChange w:id="1"><w:pPr><w:spacing w:line="200"/><w:outlineLvl w:val="1"/></w:pPr></w:pPrChange>`
		input := `<w:p><w:pPr>` + character + history + direct + `</w:pPr><w:r><w:t>正文</w:t></w:r></w:p>`
		got, changed := ApplyParagraphProperties(input, ParagraphPropertiesSpec{LineTwips: 360, LineRule: "auto"})
		if !changed || !strings.Contains(got, character) || !strings.Contains(got, history) {
			t.Errorf("nested character/history changed: %s", got)
		}
		body := strings.Replace(strings.Replace(got, character, "", 1), history, "", 1)
		if !strings.Contains(body, `<w:spacing w:line="360" w:lineRule="auto"/>`) {
			t.Errorf("actual paragraph spacing missing: %s", got)
		}
		if again, changed := ApplyParagraphProperties(got, ParagraphPropertiesSpec{LineTwips: 360, LineRule: "auto"}); changed || again != got {
			t.Errorf("second spacing repair changed XML: %s", again)
		}
	}
}

func TestRunFormattingPreservesHistoricalRunProperties(t *testing.T) {
	history := `<w:rPrChange w:id="1"><w:rPr><w:b/><w:sz w:val="20"/></w:rPr></w:rPrChange>`
	input := `<w:r><w:rPr>` + history + `<w:b/><w:sz w:val="20"/></w:rPr><w:t>原文</w:t></w:r>`
	got, changed := ApplyRunProperties(input, RunPropertiesSpec{BoldSet: true, Bold: false, FontSizeHalfPoints: 24})
	if !changed || !strings.Contains(got, history) {
		t.Fatalf("history changed: %s", got)
	}
	current := strings.Replace(got, history, "", 1)
	if !strings.Contains(current, `<w:b w:val="false"/>`) || !strings.Contains(current, `<w:sz w:val="24"/>`) {
		t.Errorf("direct run requirement missing: %s", got)
	}
	if again, changed := ApplyRunProperties(got, RunPropertiesSpec{BoldSet: true, Bold: false, FontSizeHalfPoints: 24}); changed || again != got {
		t.Errorf("second run repair changed XML: %s", again)
	}
}

func TestPairedPropertiesAndQuotedDelimiters(t *testing.T) {
	input := `<w:p><w:pPr><w:spacing a:note="a/>b" xmlns:a="urn:annotation" w:before="0"></w:spacing></w:pPr></w:p>`
	got, changed := ApplyParagraphProperties(input, ParagraphPropertiesSpec{LineTwips: 360, LineRule: "auto"})
	if !changed || !strings.Contains(got, `a:note="a/>b"`) || !strings.Contains(got, `w:line="360"`) || !strings.Contains(got, `w:lineRule="auto"`) {
		t.Errorf("ApplyParagraphProperties(%s) = %s (changed=%v), want paired spacing attributes and unchanged annotation", input, got, changed)
	}
	input = `<w:r><w:rPr><w:b></w:b></w:rPr><w:t>text</w:t></w:r>`
	got, changed = ApplyRunProperties(input, RunPropertiesSpec{BoldSet: true, Bold: false})
	if !changed || !strings.Contains(got, `<w:b w:val="false"></w:b>`) {
		t.Errorf("ApplyRunProperties(%s) = %s (changed=%v), want explicit bold=false", input, got, changed)
	}
}

func TestPropertyAttributesIgnoreQuotedAnnotationText(t *testing.T) {
	annotation := `a:note='keep w:line="200" and w:before="0"'`
	input := `<w:p><w:pPr><w:spacing xmlns:a="urn:annotation" ` + annotation + ` w:line='240' w:before="120"></w:spacing></w:pPr></w:p>`
	got, changed := ApplyParagraphProperties(input, ParagraphPropertiesSpec{LineTwips: 360, BeforeTwips: 0, BeforeTwipsSet: true})
	if !changed || !strings.Contains(got, annotation) || !strings.Contains(got, `w:line="360" w:before="0"`) {
		t.Errorf("ApplyParagraphProperties(%s) = %s, want unchanged annotation and actual line/before attributes", input, got)
	}
}

func TestPropertyWriterRejectsUnsupportedNamespacesAndMalformedContainers(t *testing.T) {
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	for _, input := range []string{
		`<w:p><x:pPr xmlns:x="` + wordNS + `"><x:spacing x:line="200"/></x:pPr></w:p>`,
		`<w:p><w:pPr><x:spacing xmlns:x="` + wordNS + `" x:line="200"/></w:pPr></w:p>`,
		`<w:p xmlns:w="urn:foreign"><w:pPr><w:spacing w:line="200"/></w:pPr></w:p>`,
		`<w:p><w:pPr><w:spacing x:line="200"/></w:pPr></w:p>`,
		`<w:p><x:pPr><x:spacing x:line="200"/></x:pPr></w:p>`,
		`<w:p><w:pPr><spacing w:line="200"/></w:pPr></w:p>`,
		`<w:p><w:pPr/><w:r></w:p>`,
		`<w:p><w:pPr/></w:r>`,
	} {
		got, changed := ApplyParagraphProperties(input, ParagraphPropertiesSpec{LineTwips: 360})
		if changed || got != input {
			t.Errorf("ApplyParagraphProperties(%s) = %s (changed=%v), want unchanged unsupported/malformed XML", input, got, changed)
		}
	}
	if _, _, valid := directPropertyRange(`<w:pPr/><w:r>`, "w:pPr"); valid {
		t.Error("directPropertyRange(malformed tail) valid=true, want false")
	}
}

func TestExpandingSelfClosingContainersKeepsAttributes(t *testing.T) {
	paragraph := `<w:p xmlns:w14="urn:word14" w14:paraId="ABC123"/>`
	got, changed := ApplyParagraphProperties(paragraph, ParagraphPropertiesSpec{LineTwips: 360})
	if !changed || !strings.HasPrefix(got, `<w:p xmlns:w14="urn:word14" w14:paraId="ABC123">`) {
		t.Errorf("ApplyParagraphProperties(%s) = %s, want retained namespace and paraId", paragraph, got)
	}
	run := `<w:r w:rsidR="ABC123"/>`
	got, changed = ApplyRunProperties(run, RunPropertiesSpec{BoldSet: true, Bold: false})
	if !changed || !strings.HasPrefix(got, `<w:r w:rsidR="ABC123">`) {
		t.Errorf("ApplyRunProperties(%s) = %s, want retained rsidR", run, got)
	}
}
