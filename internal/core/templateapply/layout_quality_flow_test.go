package templateapply

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func layoutQualityFlowFixture(t *testing.T, body string, targets ...LayoutQualityFlowParagraph) (string, LayoutQualityPlan) {
	t.Helper()
	filename := writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml": `<w:document xmlns:w="` + splitMathWordNS + `"><w:body>` + body + `</w:body></w:document>`,
		"word/styles.xml":   "protected style bytes",
	})
	plan := LayoutQualityPlan{Authority: "user_requested_layout_quality", SourceSHA256: strings.Repeat("a", 64), MaxGroupHeightTwips: 10000, FlowParagraphs: targets}
	layoutQualityBind(t, filename, &plan)
	return filename, plan
}

func TestLayoutQualityFlowKeepsQinHeadingWithFirstSubsection(t *testing.T) {
	heading := `<w:p><w:pPr><w:outlineLvl w:val="1"/><w:spacing w:line="400"/></w:pPr><w:bookmarkStart w:id="1" w:name="heading"/><w:bookmarkEnd w:id="1"/><w:r><w:rPr><w:b/></w:rPr><w:t>3.5 系统非功能需求分析</w:t></w:r></w:p>`
	text := "3.5 系统非功能需求分析"
	filename, plan := layoutQualityFlowFixture(t, heading+`<w:p><w:r><w:t>3.5.1 安全性</w:t></w:r></w:p>`, LayoutQualityFlowParagraph{Role: "body_heading", ContextHeading: text, TextSHA256: layoutQualitySHA([]byte(text)), KeepNext: true, KeepLines: true})
	changes, err := ApplyLayoutQualityPlan(filename, plan)
	if err != nil {
		t.Fatalf("ApplyLayoutQualityPlan(Qin heading) error = %v, want nil", err)
	}
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	if len(changes) != 2 || strings.Count(string(doc), `<w:keepNext/>`) != 1 || strings.Count(string(doc), `<w:keepLines/>`) != 1 {
		t.Errorf("ApplyLayoutQualityPlan(Qin heading) = %v, %s, want only selected keepNext/keepLines", changes, doc)
	}
	protected := heading[strings.Index(heading, `</w:pPr>`)+len(`</w:pPr>`):]
	if !strings.Contains(string(doc), protected) || !strings.Contains(string(doc), `<w:spacing w:line="400"/>`) || !strings.Contains(string(doc), `<w:outlineLvl w:val="1"/>`) {
		t.Errorf("ApplyLayoutQualityPlan(Qin heading) changed text, bookmarks or style: %s", doc)
	}
	styles, _ := pkg.Get("word/styles.xml")
	if string(styles) != "protected style bytes" {
		t.Errorf("ApplyLayoutQualityPlan(Qin heading) styles = %q, want protected bytes", styles)
	}
	layoutQualityBind(t, filename, &plan)
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 0 {
		t.Errorf("ApplyLayoutQualityPlan(rebound Qin heading) = %v, %v, want no changes/nil", changes, err)
	}
	after, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("ApplyLayoutQualityPlan(rebound Qin heading) rewrote package, want byte-identical no-op")
	}
}

func TestLayoutQualityFlowBridgesOnlyExistingEmptySpacing(t *testing.T) {
	heading := `<w:p><w:r><w:t>4.4 ER图</w:t></w:r></w:p>`
	blank := `<w:p><w:pPr><w:spacing w:line="400" w:before="120"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr></w:r></w:p>`
	drawing := `<w:p><w:r><w:drawing/></w:r></w:p>`
	filename, plan := layoutQualityFlowFixture(t, heading+blank+`<w:p/>`+drawing, LayoutQualityFlowParagraph{Role: "body_heading", ContextHeading: "4.4 ER图", TextSHA256: layoutQualitySHA([]byte("4.4 ER图")), KeepNext: true})
	changes, err := ApplyLayoutQualityPlan(filename, plan)
	if err != nil {
		t.Fatalf("ApplyLayoutQualityPlan(ER heading/empty bridge) error = %v, want nil", err)
	}
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	if len(changes) != 2 || strings.Count(string(doc), `<w:keepNext/>`) != 3 || !strings.Contains(string(doc), `<w:spacing w:line="400" w:before="120"/>`) || !strings.Contains(string(doc), drawing) {
		t.Errorf("ApplyLayoutQualityPlan(ER heading/empty bridge) = %v, %s, want 3 keep-next flags with existing spacing/drawing intact", changes, doc)
	}
	root, _, err := readSplitMathElements(string(doc))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(layoutQualityChildren(layoutQualityChild(root, splitMathWordNS, "body"), "p")); got != 4 {
		t.Errorf("ApplyLayoutQualityPlan(ER heading/empty bridge) paragraph count = %d, want 4", got)
	}
}

func TestLayoutQualityFlowPreventsReferenceWordSplitting(t *testing.T) {
	text := strings.TrimSpace("[11] Boyd. " + strings.Repeat("Journal of Computer-Mediated Communication. ", 8))
	for _, properties := range []string{"", `<w:pPr/>`, `<w:pPr><w:spacing w:line="400"/><w:wordWrap w:val="0"/></w:pPr>`} {
		t.Run(properties, func(t *testing.T) {
			entry := `<w:r><w:rPr><w:rFonts w:ascii="Times New Roman"/></w:rPr><w:t>` + text + `</w:t></w:r>`
			filename, plan := layoutQualityFlowFixture(t, `<w:p><w:r><w:t>参考文献</w:t></w:r></w:p><w:p>`+properties+entry+`</w:p>`, LayoutQualityFlowParagraph{Role: "references_entry", ContextHeading: "参考文献", TextSHA256: layoutQualitySHA([]byte(text)), PreventWordSplit: true})
			changes, err := ApplyLayoutQualityPlan(filename, plan)
			if err != nil {
				t.Fatalf("ApplyLayoutQualityPlan(reference, properties=%q) error = %v, want nil", properties, err)
			}
			pkg, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			doc, _ := pkg.Get("word/document.xml")
			if len(changes) != 1 || changes[0].Property != "prevent_word_split" || strings.Count(string(doc), `<w:wordWrap w:val="1"/>`) != 1 || !strings.Contains(string(doc), entry) {
				t.Errorf("ApplyLayoutQualityPlan(reference, properties=%q) = %v, %s, want only wordWrap=1 with reference run unchanged", properties, changes, doc)
			}
			layoutQualityBind(t, filename, &plan)
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 0 {
				t.Errorf("ApplyLayoutQualityPlan(rebound reference, properties=%q) = %v, %v, want no changes/nil", properties, changes, err)
			}
		})
	}
}

func TestLayoutQualityFlowRejectsUnsafeScopesAtomically(t *testing.T) {
	p := func(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }
	context := `<w:p><w:pPr><w:outlineLvl w:val="1"/></w:pPr><w:r><w:t>Context</w:t></w:r></w:p>`
	target := LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Label")), KeepNext: true}
	for _, tc := range []struct {
		name    string
		body    string
		targets []LayoutQualityFlowParagraph
	}{
		{name: "stale target", body: context + p("Changed")},
		{name: "duplicate target in context", body: context + p("Label") + p("Label")},
		{name: "duplicate canonical target", body: context + p(" Label ") + p("Label")},
		{name: "duplicate context", body: context + p("Label") + context},
		{name: "duplicate canonical context", body: context + p("Label") + p(" Context ")},
		{name: "next outline context", body: context + strings.Replace(context, "Context", "Other", 1) + p("Label")},
		{name: "section boundary", body: context + `<w:p><w:pPr><w:sectPr/></w:pPr></w:p>` + p("Label")},
		{name: "table paragraph", body: context + `<w:tbl><w:tr><w:tc>` + p("Label") + `</w:tc></w:tr></w:tbl>`},
		{name: "content-control paragraph", body: context + `<w:sdt><w:sdtContent>` + p("Label") + `</w:sdtContent></w:sdt>`},
		{name: "TOC hyperlink", body: context + `<w:p><w:hyperlink w:anchor="heading"><w:r><w:t>Label</w:t></w:r></w:hyperlink></w:p>`},
		{name: "native field result scope", body: context + `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r></w:p>` + p("Label") + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`},
		{name: "permission range scope", body: context + `<w:permStart w:id="2"/>` + p("Label") + `<w:permEnd w:id="2"/>`},
		{name: "comment range scope", body: context + `<w:commentRangeStart w:id="2"/>` + p("Label") + `<w:commentRangeEnd w:id="2"/>`},
		{name: "point comment", body: context + `<w:p><w:r><w:t>Label</w:t><w:commentReference w:id="2"/></w:r></w:p>`},
		{name: "change range scope", body: context + `<w:customXmlInsRangeStart w:id="2"/>` + p("Label") + `<w:customXmlInsRangeEnd w:id="2"/>`},
		{name: "unclosed range scope", body: context + `<w:permStart w:id="2"/>` + p("Label")},
		{name: "revision", body: context + `<w:p><w:ins><w:r><w:t>Label</w:t></w:r></w:ins></w:p>`},
		{name: "drawing target", body: context + strings.Replace(p("Label"), `</w:r>`, `<w:drawing/></w:r>`, 1)},
		{name: "section-ending target", body: context + `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr><w:r><w:t>Label</w:t></w:r></w:p>`},
		{name: "duplicate keep property", body: context + `<w:p><w:pPr><w:keepNext/><w:keepNext/></w:pPr><w:r><w:t>Label</w:t></w:r></w:p>`},
		{name: "unsafe empty bridge", body: context + p("Label") + `<w:p><w:bookmarkStart w:id="2" w:name="empty"/><w:bookmarkEnd w:id="2"/></w:p>` + p("Following")},
		{name: "four empty bridges", body: context + p("Label") + strings.Repeat(`<w:p/>`, 4) + p("Following")},
		{name: "duplicate keep-lines-only request", body: context + p("Label"), targets: []LayoutQualityFlowParagraph{{Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Label")), KeepLines: true}, {Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Label")), KeepLines: true}}},
		{name: "wrong role", body: context + p("Label"), targets: []LayoutQualityFlowParagraph{{Role: "toc_entry", ContextHeading: "Context", TextSHA256: target.TextSHA256, KeepNext: true}}},
		{name: "word split on body", body: context + p("Label"), targets: []LayoutQualityFlowParagraph{{Role: "body_label", ContextHeading: "Context", TextSHA256: target.TextSHA256, PreventWordSplit: true}}},
		{name: "no requested property", body: context + p("Label"), targets: []LayoutQualityFlowParagraph{{Role: "body_label", ContextHeading: "Context", TextSHA256: target.TextSHA256}}},
		{name: "long keep target", body: context + p(strings.Repeat("字", 101)), targets: []LayoutQualityFlowParagraph{{Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte(strings.Repeat("字", 101))), KeepLines: true}}},
		{name: "long reference target", body: context + p(strings.Repeat("a", 1001)), targets: []LayoutQualityFlowParagraph{{Role: "references_entry", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte(strings.Repeat("a", 1001))), PreventWordSplit: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targets := tc.targets
			if targets == nil {
				targets = []LayoutQualityFlowParagraph{target}
			}
			good := LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: "Prelude", TextSHA256: layoutQualitySHA([]byte("Prelude")), KeepLines: true}
			filename, plan := layoutQualityFlowFixture(t, p("Prelude")+tc.body, append([]LayoutQualityFlowParagraph{good}, targets...)...)
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Errorf("ApplyLayoutQualityPlan(%s) = %v, nil, want rejection", tc.name, changes)
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(%s) changed package after rejection, want byte-identical input", tc.name)
			}
		})
	}
}

func TestLayoutQualityFlowPreservesCrossParagraphBookmarks(t *testing.T) {
	context := `<w:p><w:bookmarkStart w:id="49" w:name="previous"/><w:r><w:t>Context</w:t></w:r></w:p>`
	label := `<w:p><w:bookmarkStart w:id="50" w:name="label"/><w:bookmarkEnd w:id="49"/><w:r><w:t>Label</w:t></w:r><w:bookmarkEnd w:id="50"/></w:p>`
	filename, plan := layoutQualityFlowFixture(t, context+label+`<w:p><w:r><w:t>Following prose</w:t></w:r></w:p>`, LayoutQualityFlowParagraph{Role: "body_heading", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Label")), KeepNext: true})
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 1 {
		t.Fatalf("ApplyLayoutQualityPlan(cross-paragraph native bookmarks) = %v, %v, want 1 change/nil", changes, err)
	}
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	if strings.Replace(string(doc), `<w:pPr><w:keepNext/></w:pPr>`, "", 1) != `<w:document xmlns:w="`+splitMathWordNS+`"><w:body>`+context+label+`<w:p><w:r><w:t>Following prose</w:t></w:r></w:p></w:body></w:document>` {
		t.Errorf("ApplyLayoutQualityPlan(cross-paragraph native bookmarks) = %s, want bookmark/run bytes unchanged", doc)
	}
}

func TestLayoutQualityFlowBoundsExistingAndInheritedKeepNextGroups(t *testing.T) {
	styles := `<w:styles xmlns:w="` + splitMathWordNS + `"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:styleId="Kept"><w:pPr><w:keepNext/></w:pPr></w:style></w:styles>`
	for _, tc := range []struct {
		name       string
		properties string
	}{
		{"direct", `<w:pPr><w:keepNext/></w:pPr>`},
		{"inherited", `<w:pPr><w:pStyle w:val="Kept"/></w:pPr>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `<w:p><w:r><w:t>Context</w:t></w:r></w:p>`
			for _, text := range []string{"One", "Two", "Three", "Four"} {
				body += `<w:p>` + tc.properties + `<w:r><w:t>` + text + `</w:t></w:r></w:p>`
			}
			body += `<w:p><w:r><w:t>Terminal prose</w:t></w:r></w:p><w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:left="1440" w:right="1440" w:top="1440" w:bottom="1440"/></w:sectPr>`
			filename, plan := layoutQualityFlowFixture(t, body, LayoutQualityFlowParagraph{Role: "body_heading", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Context")), KeepNext: true})
			pkg, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			if err := pkg.Set("word/styles.xml", []byte(styles)); err != nil {
				t.Fatal(err)
			}
			if err := pkg.Write(filename); err != nil {
				t.Fatal(err)
			}
			layoutQualityBind(t, filename, &plan)
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 1 {
				t.Fatalf("ApplyLayoutQualityPlan(%s fitting effective 6-paragraph group) = %v, %v, want 1 change/nil", tc.name, changes, err)
			}
			pkg, err = ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			doc, _ := pkg.Get("word/document.xml")
			if got := strings.Replace(string(doc), `<w:pPr><w:keepNext/></w:pPr>`, "", 1); got != `<w:document xmlns:w="`+splitMathWordNS+`"><w:body>`+body+`</w:body></w:document>` {
				t.Errorf("ApplyLayoutQualityPlan(%s fitting group) = %s, want existing flags, styles and prose byte-preserved", tc.name, doc)
			}
		})
	}
}

func TestLayoutQualityFlowRejectsUnboundedChainsAndTargetSets(t *testing.T) {
	body := `<w:p><w:r><w:t>Context</w:t></w:r></w:p>`
	var targets []LayoutQualityFlowParagraph
	for _, text := range []string{"One", "Two", "Three", "Four", "Five"} {
		body += `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p><w:p/>`
		targets = append(targets, LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte(text)), KeepNext: true})
	}
	body += `<w:p><w:r><w:t>Following prose</w:t></w:r></w:p>`
	for _, count := range []int{5, 129} {
		requests := append([]LayoutQualityFlowParagraph(nil), targets...)
		for len(requests) < count {
			requests = append(requests, targets[0])
		}
		filename, plan := layoutQualityFlowFixture(t, body, requests...)
		before, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
			t.Errorf("ApplyLayoutQualityPlan(%d keep-next requests) = %v, nil, want rejection", count, changes)
		}
		after, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("ApplyLayoutQualityPlan(%d keep-next requests) changed rejected package", count)
		}
	}
}

func TestLayoutQualityFlowRejectsUnsafeExtendedGroupsAtomically(t *testing.T) {
	styles := `<w:styles xmlns:w="` + splitMathWordNS + `"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:styleId="Kept"><w:pPr><w:keepNext/></w:pPr></w:style></w:styles>`
	terminal := `<w:p><w:r><w:t>Terminal prose</w:t></w:r></w:p>`
	section := `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:left="1440" w:right="1440" w:top="1440" w:bottom="1440"/></w:sectPr>`
	body := `<w:p><w:r><w:t>Prelude</w:t></w:r></w:p><w:p><w:r><w:t>Context</w:t></w:r></w:p>` + strings.Repeat(`<w:p><w:pPr><w:pStyle w:val="Kept"/></w:pPr><w:r><w:t>Existing prose</w:t></w:r></w:p>`, 4) + terminal + section
	for _, tc := range []struct {
		name, old, replacement, styleOld, styleNew string
		maxHeight                                  int
	}{
		{name: "plan height", maxHeight: 3999},
		{name: "usable page height", old: `w:h="16838"`, replacement: `w:h="5000"`},
		{name: "narrow page", old: `w:w="11906"`, replacement: `w:w="4000"`},
		{name: "multiple columns", old: `<w:sectPr>`, replacement: `<w:sectPr><w:cols w:num="2"/>`},
		{name: "large line grid", old: `<w:sectPr>`, replacement: `<w:sectPr><w:docGrid w:type="lines" w:linePitch="2400"/>`},
		{name: "character grid", old: `<w:sectPr>`, replacement: `<w:sectPr><w:docGrid w:type="linesAndChars" w:linePitch="400" w:charSpace="4096"/>`},
		{name: "huge font", styleOld: `w:val="24"`, styleNew: `w:val="80"`},
		{name: "missing font", styleOld: `<w:sz w:val="24"/>`},
		{name: "unresolved style", styleOld: `<w:pPr><w:keepNext/></w:pPr>`, styleNew: `<w:basedOn w:val="Missing"/><w:pPr><w:keepNext/></w:pPr>`},
		{name: "long inherited prose", old: `Existing prose`, replacement: strings.Repeat("字", 1000)},
		{name: "large inherited exact line", styleOld: `<w:keepNext/>`, styleNew: `<w:keepNext/><w:spacing w:lineRule="exact" w:line="3000"/>`},
		{name: "large inherited auto line", styleOld: `<w:keepNext/>`, styleNew: `<w:keepNext/><w:spacing w:lineRule="auto" w:line="1800"/>`},
		{name: "inherited before gap", styleOld: `<w:keepNext/>`, styleNew: `<w:keepNext/><w:spacing w:before="2400"/>`},
		{name: "inherited line gap", styleOld: `<w:keepNext/>`, styleNew: `<w:keepNext/><w:spacing w:beforeLines="500"/>`},
		{name: "inherited indent", styleOld: `<w:keepNext/>`, styleNew: `<w:keepNext/><w:ind w:left="8000"/>`},
		{name: "inherited auto spacing", styleOld: `<w:keepNext/>`, styleNew: `<w:keepNext/><w:spacing w:beforeAutospacing="1"/>`},
		{name: "inherited character expansion", styleOld: `<w:pPr><w:keepNext/></w:pPr>`, styleNew: `<w:pPr><w:keepNext/></w:pPr><w:rPr><w:spacing w:val="100"/></w:rPr>`},
		{name: "character style expansion", old: `<w:r><w:t>Existing prose`, replacement: `<w:r><w:rPr><w:rStyle w:val="Expanded"/></w:rPr><w:t>Existing prose`, styleOld: `</w:styles>`, styleNew: `<w:style w:type="character" w:styleId="Expanded"><w:rPr><w:spacing w:val="1000"/></w:rPr></w:style></w:styles>`},
		{name: "terminal drawing", old: terminal, replacement: strings.Replace(terminal, `</w:r>`, `<w:drawing/></w:r>`, 1)},
		{name: "terminal table", old: terminal, replacement: `<w:tbl><w:tr><w:tc>` + terminal + `</w:tc></w:tr></w:tbl>`},
		{name: "terminal point comment", old: terminal, replacement: strings.Replace(terminal, `</w:r>`, `<w:commentReference w:id="2"/></w:r>`, 1)},
		{name: "terminal footnote", old: terminal, replacement: strings.Replace(terminal, `</w:r>`, `<w:footnoteReference w:id="2"/></w:r>`, 1)},
		{name: "terminal field", old: terminal, replacement: `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r></w:p>` + terminal + `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`},
		{name: "terminal protected range", old: terminal, replacement: `<w:permStart w:id="2"/>` + terminal + `<w:permEnd w:id="2"/>`},
		{name: "over twelve nonempty paragraphs", old: terminal, replacement: strings.Repeat(`<w:p><w:pPr><w:keepNext/></w:pPr><w:r><w:t>Additional</w:t></w:r></w:p>`, 7) + terminal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := body
			if tc.old != "" {
				candidate = strings.ReplaceAll(candidate, tc.old, tc.replacement)
			}
			filename, plan := layoutQualityFlowFixture(t, candidate,
				LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: "Prelude", TextSHA256: layoutQualitySHA([]byte("Prelude")), KeepLines: true},
				LayoutQualityFlowParagraph{Role: "body_heading", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Context")), KeepNext: true})
			pkg, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			styleXML := styles
			if tc.styleOld != "" {
				styleXML = strings.ReplaceAll(styleXML, tc.styleOld, tc.styleNew)
			}
			if err := pkg.Set("word/styles.xml", []byte(styleXML)); err != nil {
				t.Fatal(err)
			}
			if err := pkg.Write(filename); err != nil {
				t.Fatal(err)
			}
			layoutQualityBind(t, filename, &plan)
			if tc.maxHeight != 0 {
				plan.MaxGroupHeightTwips = tc.maxHeight
			}
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Errorf("ApplyLayoutQualityPlan(%s extended group) = %v, nil, want rejection", tc.name, changes)
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(%s extended group) changed rejected package", tc.name)
			}
		})
	}
}

func TestLayoutQualityFlowSelfClosingBlankPrefix(t *testing.T) {
	body := `<w:p><w:r><w:t>Context</w:t></w:r></w:p><w:p w:rsidR="00000001"/><w:p><w:r><w:t>Label</w:t></w:r></w:p><w:p><w:r><w:t>Following</w:t></w:r></w:p>`
	filename, plan := layoutQualityFlowFixture(t, body, LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Label")), KeepNext: true})
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 1 {
		t.Errorf("ApplyLayoutQualityPlan(self-closing blank prefix) = %v, %v, want 1 change/nil", changes, err)
	}
}

func TestLayoutQualityFlowPilotPlanPreflight(t *testing.T) {
	if os.Getenv("PAPER_LAYOUT_FLOW_V2_PREFLIGHT") != "1" {
		t.Skip("requires sealed local V1 pilot artifacts")
	}
	root := filepath.Join("..", "..", "..", "output", "layout-closure-20261116")
	for _, name := range []string{"qin", "lu"} {
		t.Run(name, func(t *testing.T) {
			planData, err := os.ReadFile(filepath.Join(root, name+"-remediation-v3.json"))
			if err != nil {
				t.Fatal(err)
			}
			var request struct {
				Plan LayoutQualityPlan `json:"layout_quality"`
			}
			if err := json.Unmarshal(planData, &request); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(root, name+"-final-20261117", "inplace", "final.docx"))
			if err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(t.TempDir(), name+"-derived.docx")
			if err := os.WriteFile(filename, data, 0600); err != nil {
				t.Fatal(err)
			}
			request.Plan.DocumentSHA256 = layoutQualitySHA(data)
			changes, err := ApplyLayoutQualityPlan(filename, request.Plan)
			if err != nil {
				t.Fatalf("ApplyLayoutQualityPlan(%s V3 request on copied V1 candidate) error = %v, want nil", name, err)
			}
			t.Logf("ApplyLayoutQualityPlan(%s V3 copied V1 candidate): %d flow targets, %d changes; original V1 untouched", name, len(request.Plan.FlowParagraphs), len(changes))
		})
	}
}

func TestLayoutQualityFlowPreservesCanonicalTextWhitespace(t *testing.T) {
	context := `<w:p><w:r><w:t xml:space="preserve"> Context </w:t></w:r></w:p>`
	label := `<w:p><w:r><w:t xml:space="preserve"> Label </w:t></w:r></w:p>`
	filename, plan := layoutQualityFlowFixture(t, context+label+`<w:p><w:r><w:t>Following</w:t></w:r></w:p>`, LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Label")), KeepNext: true})
	changes, err := ApplyLayoutQualityPlan(filename, plan)
	if err != nil || len(changes) != 1 {
		t.Fatalf("ApplyLayoutQualityPlan(canonical edge whitespace) = %v, %v, want 1 change/nil", changes, err)
	}
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := pkg.Get("word/document.xml")
	if !strings.Contains(string(doc), context) || !strings.Contains(string(doc), `<w:r><w:t xml:space="preserve"> Label </w:t></w:r>`) {
		t.Errorf("ApplyLayoutQualityPlan(canonical edge whitespace) = %s, want original context/run bytes", doc)
	}
}

func TestLayoutQualityFlowStopsAtInheritedOutlineContext(t *testing.T) {
	body := `<w:p><w:pPr><w:pStyle w:val="Heading"/></w:pPr><w:r><w:t>Context</w:t></w:r></w:p><w:p><w:pPr><w:pStyle w:val="Heading"/></w:pPr><w:r><w:t>Other</w:t></w:r></w:p><w:p><w:r><w:t>Label</w:t></w:r></w:p>`
	filename, plan := layoutQualityFlowFixture(t, body, LayoutQualityFlowParagraph{Role: "body_label", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Label")), KeepNext: true})
	pkg, err := ooxmlpkg.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := pkg.Set("word/styles.xml", []byte(`<w:styles xmlns:w="`+splitMathWordNS+`"><w:style w:type="paragraph" w:styleId="Heading"><w:pPr><w:outlineLvl w:val="1"/></w:pPr></w:style></w:styles>`)); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Write(filename); err != nil {
		t.Fatal(err)
	}
	layoutQualityBind(t, filename, &plan)
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
		t.Errorf("ApplyLayoutQualityPlan(next inherited outline context) = %v, nil, want rejection", changes)
	}
	after, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("ApplyLayoutQualityPlan(next inherited outline context) changed rejected package")
	}
}

func TestLayoutQualityFlowDoesNotBreakChainsAtBodyMarkers(t *testing.T) {
	for _, marker := range []string{"bookmark", "perm", "commentRange", "customXmlInsRange"} {
		t.Run(marker, func(t *testing.T) {
			body := strings.Repeat(`<w:p><w:pPr><w:keepNext/></w:pPr><w:r><w:t>Existing</w:t></w:r></w:p>`, 4) + `<w:` + marker + `Start w:id="9"/><w:` + marker + `End w:id="9"/><w:p><w:r><w:t>Context</w:t></w:r></w:p><w:p><w:r><w:drawing/></w:r></w:p>`
			filename, plan := layoutQualityFlowFixture(t, body, LayoutQualityFlowParagraph{Role: "body_heading", ContextHeading: "Context", TextSHA256: layoutQualitySHA([]byte("Context")), KeepNext: true})
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Errorf("ApplyLayoutQualityPlan(%s markers inside effective six-node drawing group) = %v, nil, want rejection", marker, changes)
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(%s markers inside effective six-node drawing group) changed rejected package", marker)
			}
		})
	}
}

func TestLayoutQualityFlowAllowsOnlyNeutralNumbering(t *testing.T) {
	level := `<w:lvl w:ilvl="2"><w:numFmt w:val="none"/><w:lvlText w:val=""/><w:suff w:val="nothing"/><w:pPr><w:tabs><w:tab w:val="num" w:pos="0"/></w:tabs><w:ind w:start="0" w:hanging="0"/></w:pPr></w:lvl>`
	definition := `<w:numbering xmlns:w="` + splitMathWordNS + `"><w:abstractNum w:abstractNumId="1">` + level + `</w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="1"/></w:num></w:numbering>`
	for _, tc := range []struct {
		name, old, replacement string
		want                   bool
	}{
		{name: "neutral definition", want: true},
		{name: "visible list label", old: `w:val="none"`, replacement: `w:val="decimal"`},
		{name: "nonzero offset", old: `w:start="0"`, replacement: `w:start="1200"`},
		{name: "instance override", old: `</w:num>`, replacement: `<w:lvlOverride w:ilvl="2"/></w:num>`},
		{name: "duplicate abstract ID", old: `</w:abstractNum>`, replacement: `</w:abstractNum><w:abstractNum w:abstractNumId="1"><w:lvl w:ilvl="1"/></w:abstractNum>`},
		{name: "missing number ID", old: ` w:numId="1"`},
		{name: "duplicate format", old: `<w:numFmt w:val="none"/>`, replacement: `<w:numFmt w:val="none"/><w:numFmt w:val="decimal"/>`},
		{name: "linked numbering style", old: `</w:abstractNum>`, replacement: `<w:numStyleLink w:val="Other"/></w:abstractNum>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xml := definition
			if tc.old != "" {
				xml = strings.ReplaceAll(xml, tc.old, tc.replacement)
			}
			filename := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/numbering.xml": xml})
			pkg, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			if got := layoutQualityFlowNumberingSafety(pkg)["1:2"]; got != tc.want {
				t.Errorf("layoutQualityFlowNumberingSafety(%s)[1:2] = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
