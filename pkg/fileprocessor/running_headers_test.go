package fileprocessor

import (
	"fmt"
	"strings"
	"testing"
)

func TestRunningHeaderStyleArguments(t *testing.T) {
	for _, tc := range []struct{ name, styles, field, want string }{
		{"builtin", `<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/></w:style>`, ` STYLEREF "heading 1" \* MERGEFORMAT `, ` STYLEREF 1 \* MERGEFORMAT `},
		{"localized-id", `<w:style w:type="paragraph" w:styleId="1"><w:name w:val="heading 1"/></w:style>`, ` STYLEREF "heading 1" `, ` STYLEREF 1 `},
		{"numeric-builtin", `<w:style w:type="paragraph" w:styleId="1"><w:name w:val="heading 1"/></w:style>`, ` STYLEREF 1 \l `, ` STYLEREF 1 \l `},
		{"custom", `<w:style w:type="paragraph" w:customStyle="1" w:styleId="Chapter"><w:name w:val="学校章标题"/></w:style>`, ` STYLEREF Chapter \n `, ` STYLEREF &#34;学校章标题&#34; \n `},
		{"custom-heading-name", `<w:style w:type="paragraph" w:customStyle="1" w:styleId="Heading1"><w:name w:val="Custom Chapter"/></w:style>`, ` STYLEREF Heading1 `, ` STYLEREF &#34;Custom Chapter&#34; `},
		{"unresolved", `<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/></w:style>`, ` STYLEREF Missing `, ` STYLEREF Missing `},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := `<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">` + tc.field + `</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>cached</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:hdr>`
			entries := map[string][]byte{"word/styles.xml": []byte(`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` + tc.styles + `</w:styles>`), "word/header1.xml": []byte(header), "word/settings.xml": []byte(`<w:settings/>`)}
			_, err := repairRunningHeaderEntries(entries)
			if err != nil {
				t.Fatal(err)
			}
			got := string(entries["word/header1.xml"])
			if !strings.Contains(got, tc.want) || !strings.Contains(got, `<w:t>cached</w:t>`) {
				t.Fatalf("repair(%s) = %s, want %q and preserved cache", tc.name, got, tc.want)
			}
			if got != header && !strings.Contains(got, `w:dirty="true"`) {
				t.Error("changed field is not dirty")
			}
			changed, err := repairRunningHeaderEntries(entries)
			if err != nil || changed {
				t.Fatalf("second repair = %v, %v, want idempotent", changed, err)
			}
		})
	}
}

func TestRunningHeaderSplitAndSimpleFields(t *testing.T) {
	args := map[string]string{"heading 2": "2"}
	complex := `<w:fldChar w:fldCharType="begin"/><w:instrText> STYLE</w:instrText><w:instrText>REF "heading </w:instrText><w:instrText>2" \n </w:instrText><w:fldChar w:fldCharType="separate"/><w:t>old</w:t><w:fldChar w:fldCharType="end"/>`
	got := normalizeRunningStyleFields(complex, args)
	if !strings.Contains(got, ` STYLEREF 2 \n `) || !strings.Contains(got, `<w:t>old</w:t>`) {
		t.Fatalf("split fields = %s", got)
	}
	simple := `<w:fldSimple w:instr=" STYLEREF &quot;heading 2&quot; \l "><w:r><w:t>old</w:t></w:r></w:fldSimple>`
	got = normalizeRunningStyleFields(simple, args)
	if !strings.Contains(got, `w:instr=" STYLEREF 2 \l "`) {
		t.Fatalf("simple field = %s", got)
	}
}

func TestRunningHeaderSamplesAreSchoolIndependent(t *testing.T) {
	entries := map[string][]byte{
		"word/styles.xml":   []byte(`<w:styles xmlns:w="urn:w"><w:style w:type="paragraph" w:customStyle="1" w:styleId="Chapter"><w:name w:val="Chapter Title"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style></w:styles>`),
		"word/document.xml": []byte(`<w:document><w:body><w:p><w:pPr><w:pStyle w:val="Chapter"/></w:pPr><w:r><w:t>Chapter 1 Introduction</w:t></w:r></w:p></w:body></w:document>`),
	}
	samples, err := runningHeaderSamples(entries)
	if err != nil {
		t.Fatal(err)
	}
	for _, school := range []string{"重庆大学", "北京大学", "南京大学", "Example University"} {
		header := `<w:hdr><w:p><w:r><w:t>` + school + `</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:tab/><w:t>Chapter 1 Introduction</w:t></w:r><w:r><w:t>保留后缀</w:t></w:r></w:p></w:hdr>`
		got := materializeRunningHeaderStyleRef(header, samples)
		for _, want := range []string{school, `STYLEREF &#34;Chapter Title&#34;`, `<w:rPr><w:b/></w:rPr><w:tab/>`, `<w:t>保留后缀</w:t>`} {
			if !strings.Contains(got, want) {
				t.Errorf("%s missing %s: %s", school, want, got)
			}
		}
		if twice := materializeRunningHeaderStyleRef(got, samples); twice != got {
			t.Fatal("not idempotent")
		}
	}
	unknown := `<w:hdr><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p></w:hdr>`
	if got := materializeRunningHeaderStyleRef(unknown, samples); got != unknown {
		t.Fatalf("unmatched sample changed: %s", got)
	}
}

func TestRunningHeaderSamplesResolveInheritedOutline(t *testing.T) {
	for _, tc := range []struct {
		name, base, outline string
		want                bool
	}{
		{"inherited", "Base", "", true},
		{"explicit body override", "Base", `<w:outlineLvl w:val="9"/>`, false},
		{"explicit subheading override", "Base", `<w:outlineLvl w:val="1"/>`, false},
		{"missing parent", "Missing", "", false},
		{"cycle", "Chapter", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := map[string][]byte{
				"word/styles.xml":   []byte(`<w:styles xmlns:w="urn:w"><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/></w:style><w:style w:type="paragraph" w:customStyle="1" w:styleId="Base"><w:name w:val="Base Title"/><w:basedOn w:val="Heading1"/></w:style><w:style w:type="paragraph" w:customStyle="1" w:styleId="Chapter"><w:name w:val="School Chapter"/><w:basedOn w:val="` + tc.base + `"/><w:pPr>` + tc.outline + `</w:pPr></w:style></w:styles>`),
				"word/document.xml": []byte(`<w:document><w:body><w:p><w:pPr><w:pStyle w:val="Chapter"/></w:pPr><w:r><w:t>2 Research Methods</w:t></w:r></w:p></w:body></w:document>`),
			}
			samples, err := runningHeaderSamples(entries)
			if err != nil {
				t.Fatal(err)
			}
			argument, found := samples["2 Research Methods"]
			if found != tc.want {
				t.Fatalf("samples=%v, expected heading=%v", samples, tc.want)
			}
			if found && argument != `"School Chapter"` {
				t.Fatalf("must reference actual derived style, got %q", argument)
			}
		})
	}
}

func TestFinalHeaderRepairConvertsSplitLiteralTitle(t *testing.T) {
	entries := map[string][]byte{
		"word/styles.xml":   []byte(`<w:styles xmlns:w="urn:w"><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/></w:style></w:styles>`),
		"word/document.xml": []byte(`<w:document><w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>2 研究对象与方法</w:t></w:r></w:p></w:body></w:document>`),
		"word/header1.xml":  []byte(`<w:hdr><w:p><w:r><w:t>学校论文</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">        1 </w:t></w:r><w:r><w:t>绪论</w:t></w:r><w:r><w:t> suffix</w:t></w:r></w:p></w:hdr>`),
		"word/settings.xml": []byte(`<w:settings/>`),
	}
	original := strings.Join(extractDocxTextNodes(string(entries["word/header1.xml"])), "")
	changed, err := repairRunningHeaderEntries(entries)
	if err != nil || !changed {
		t.Fatalf("repair=%v %v", changed, err)
	}
	got := string(entries["word/header1.xml"])
	if !strings.Contains(got, `STYLEREF 1 `) || !strings.Contains(got, `<w:rPr><w:b/></w:rPr>`) {
		t.Fatalf("field/style missing: %s", got)
	}
	if texts := strings.Join(extractDocxTextNodes(got), ""); texts != strings.Replace(original, "        ", "", 1) {
		t.Fatalf("surrounding content changed: %q vs %q", texts, original)
	}
	if !strings.Contains(string(entries["word/settings.xml"]), "updateFields") {
		t.Fatal("update-on-open missing")
	}
	if changed, err := repairRunningHeaderEntries(entries); changed || err != nil {
		t.Fatalf("not idempotent: %v %v", changed, err)
	}
}

func TestRunningHeaderWhitespaceMatchPreservesOriginalRanges(t *testing.T) {
	for _, space := range []string{" ", "\u00a0", "\u2003", "\u3000"} {
		t.Run(fmt.Sprintf("space-%U", []rune(space)[0]), func(t *testing.T) {
			header := `<w:hdr><w:p><w:r><w:t>学校固定名称</w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">        1` + space + `绪</w:t></w:r><w:r><w:t>论</w:t></w:r><w:r><w:t> suffix</w:t></w:r></w:p></w:hdr>`
			got := materializeRunningHeaderStyleRef(header, map[string]string{"1 绪  论": "1"})
			if !strings.Contains(got, `STYLEREF 1 `) || !strings.Contains(got, `<w:rPr><w:b/></w:rPr>`) {
				t.Errorf("materializeRunningHeaderStyleRef(%U) = %s, want dynamic field and preserved run format", []rune(space)[0], got)
			}
			beforeText := strings.Join(extractDocxTextNodes(header), "")
			if text := strings.Join(extractDocxTextNodes(got), ""); text != strings.Replace(beforeText, "        ", "", 1) {
				t.Errorf("materializeRunningHeaderStyleRef(%U) text = %q, want original cache %q", []rune(space)[0], text, beforeText)
			}
			if twice := materializeRunningHeaderStyleRef(got, map[string]string{"1 绪  论": "1"}); twice != got {
				t.Errorf("materializeRunningHeaderStyleRef(%U) second result changed, want idempotent field", []rune(space)[0])
			}
		})
	}
}

func TestRunningHeaderWhitespaceMatchRejectsAmbiguityAndSchoolSubstrings(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		samples    map[string]string
	}{
		{name: "fixed school name", text: "某校1绪论研究中心", samples: map[string]string{"1 绪  论": "1"}},
		{name: "duplicate header title", text: "1绪论 1 绪论", samples: map[string]string{"1 绪  论": "1"}},
		{name: "exact and whitespace duplicate", text: "1 绪论 1绪论", samples: map[string]string{"1 绪论": "1"}},
		{name: "whitespace and exact duplicate", text: "1绪论 1 绪论", samples: map[string]string{"1 绪论": "1"}},
		{name: "ambiguous sample styles", text: "1绪论", samples: map[string]string{"1 绪  论": "1", "1\u3000绪论": `"Custom Chapter"`}},
		{name: "existing field", text: "1绪论", samples: map[string]string{"1 绪  论": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			field := ""
			if tc.name == "existing field" {
				field = `<w:fldSimple w:instr="PAGE"/>`
			}
			header := `<w:hdr><w:p>` + field + `<w:r><w:t>` + tc.text + `</w:t></w:r></w:p></w:hdr>`
			if got := materializeRunningHeaderStyleRef(header, tc.samples); got != header {
				t.Errorf("materializeRunningHeaderStyleRef(%s) = %s, want protected original", tc.name, got)
			}
		})
	}
}

func TestRunningHeaderSamplesRejectRepeatedAndNonHeadingTitles(t *testing.T) {
	entries := map[string][]byte{
		"word/styles.xml":   []byte(`<w:styles xmlns:w="urn:w"><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:outlineLvl w:val="0"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="Normal"><w:name w:val="Normal"/></w:style></w:styles>`),
		"word/document.xml": []byte(`<w:document><w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>1 绪  论</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Normal"/></w:pPr><w:r><w:t>2 普通正文</w:t></w:r></w:p></w:body></w:document>`),
	}
	samples, err := runningHeaderSamples(entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 0 {
		t.Errorf("runningHeaderSamples(repeated/nonheading) = %v, want no unique chapter evidence", samples)
	}
}
