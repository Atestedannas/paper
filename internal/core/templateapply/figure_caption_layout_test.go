package templateapply

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

const singleFigureGraphic = `<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic><pic:nvPicPr><pic:cNvPr id="13" name="Original image"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="rIdImage"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="5290820" cy="1744980"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic>`
const singleFigureAnchor = `<wp:anchor distT="0" distB="0" distL="114935" distR="114935" simplePos="0" relativeHeight="29" behindDoc="0" locked="0" layoutInCell="1" allowOverlap="1"><wp:simplePos x="0" y="0"/><wp:positionH relativeFrom="column"><wp:posOffset>103505</wp:posOffset></wp:positionH><wp:positionV relativeFrom="paragraph"><wp:posOffset>46990</wp:posOffset></wp:positionV><wp:extent cx="5290820" cy="1744980"/><wp:effectExtent l="0" t="0" r="0" b="0"/><wp:wrapNone/><wp:docPr id="13" name="Original image"/><wp:cNvGraphicFramePr><a:graphicFrameLocks noChangeAspect="1"/></wp:cNvGraphicFramePr>` + singleFigureGraphic + `</wp:anchor>`
const singleFigureImage = `<w:p w14:paraId="ABC124"><w:pPr><w:ind w:firstLine="420"/><w:spacing w:lineRule="exact" w:line="400"/></w:pPr><w:r><w:drawing>` + singleFigureAnchor + `</w:drawing></w:r></w:p>`
const singleFigureCaption = `<w:p w14:paraId="ABC123"><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>图4.4 用户表</w:t></w:r></w:p>`

func singleFigureDocument(body string) string {
	return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><w:body>` + body + `<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:left="1200" w:right="1200"/></w:sectPr></w:body></w:document>`
}

func TestRealEightSingleFloatingFigureCaptions(t *testing.T) {
	input, template := os.Getenv("PAPER_FIGURE_DOCX"), os.Getenv("PAPER_FIGURE_TEMPLATE")
	if input == "" || template == "" {
		t.Skip("set PAPER_FIGURE_DOCX and PAPER_FIGURE_TEMPLATE for the reviewed real sample")
	}
	pkg, err := ooxmlpkg.Open(input)
	if err != nil {
		t.Fatalf("Open(real figure source) error = %v, want nil", err)
	}
	original, ok := pkg.Get("word/document.xml")
	if !ok {
		t.Fatal("Open(real figure source) missing document.xml")
	}
	profile, err := templateprofile.Extract(template)
	if err != nil || profile.RulePack.FigureCaptionPosition != "below" {
		t.Fatalf("Extract(real figure template) error = %v, want explicit below requirement", err)
	}
	var assignments []roleclassify.Assignment
	pattern := regexp.MustCompile(`^图4\.(?:[4-9]|10|11)\s`)
	for _, assignment := range roleclassify.Freeze(paperast.ExtractDocumentXML(string(original)).Nodes) {
		if pattern.MatchString(strings.TrimSpace(assignment.Text)) {
			if assignment.Role != "figure_caption" || !assignment.Trusted || assignment.ReviewReason != "" {
				t.Fatalf("Freeze(real figure %q) = %+v, want trusted independent caption role", assignment.Text, assignment)
			}
			assignments = append(assignments, assignment)
		}
	}
	if len(assignments) != 8 {
		t.Fatalf("Freeze(real 4.4–4.11) count = %d, want 8", len(assignments))
	}
	beforeObservations, err := InspectCaptionBindings(string(original), profile, assignments)
	if err != nil || len(beforeObservations) != 8 {
		t.Fatalf("InspectCaptionBindings(real figures before) count/error = %d/%v, want 8/nil", len(beforeObservations), err)
	}
	output := os.Getenv("PAPER_FIGURE_OUTPUT")
	if output == "" {
		output = filepath.Join(t.TempDir(), "figure-candidate.docx")
	}
	if filepath.Clean(output) == filepath.Clean(input) {
		t.Fatal("PAPER_FIGURE_OUTPUT must not overwrite the source")
	}
	if err := pkg.Write(output); err != nil {
		t.Fatalf("Write(real figure candidate) error = %v, want nil", err)
	}
	before, err := repaircontract.CaptureStructure(output)
	if err != nil {
		t.Fatalf("CaptureStructure(real figure source) error = %v, want nil", err)
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), output, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan(real 8 figures) error = %v, want nil", err)
	}
	after, err := repaircontract.CaptureStructure(output)
	if err != nil {
		t.Fatalf("CaptureStructure(real figure output) error = %v, want nil", err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(real 8 figures) = %+v, want existing contract unchanged", issues)
	}
	updatedPkg, err := ooxmlpkg.Open(output)
	if err != nil {
		t.Fatalf("Open(real figure output) error = %v, want nil", err)
	}
	updated, _ := updatedPkg.Get("word/document.xml")
	assertRealFigureReservationParagraphs(t, string(original), string(updated), assignments)
	for _, name := range pkg.Names() {
		if name == "word/document.xml" {
			continue
		}
		beforePart, _ := pkg.Get(name)
		afterPart, found := updatedPkg.Get(name)
		if !found || !bytes.Equal(beforePart, afterPart) {
			t.Errorf("ApplyRoleFormatPlan(real 8 figures) changed package part %s, want exact bytes retained", name)
		}
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(paperast.ExtractDocumentXML(string(original)), paperast.ExtractDocumentXML(string(updated))); len(issues) != 0 {
		t.Errorf("ValidateVisibleContentPreserved(real 8 figures) = %+v, want original text order", issues)
	}
	for _, pattern := range []string{`(?s)<a:graphic(?:\s[^>]*)?>.*?</a:graphic>`, `<wp:extent\b[^>]*/>`} {
		extract := regexp.MustCompile(pattern)
		if !reflect.DeepEqual(extract.FindAll(original, -1), extract.FindAll(updated, -1)) {
			t.Errorf("ApplyRoleFormatPlan(real 8 figures) changed %s payload/ordering, want exact bytes", pattern)
		}
	}
	observations, err := InspectCaptionBindings(string(updated), profile, assignments)
	if err != nil || len(observations) != 8 {
		t.Fatalf("InspectCaptionBindings(real 8 figures) count/error = %d/%v, want 8/nil", len(observations), err)
	}
	for _, observation := range observations {
		if observation.Actual != "below" || !observation.Floating || observation.ReservedBlankParagraphs == 0 || observation.ImageBottomEMU > observation.ReservedLineTwips*635 || observation.Verification != "review" {
			t.Errorf("InspectCaptionBindings(real figure %s) = %+v, want floating below in preserved reservation with rendered review pending", observation.NodeID, observation)
		}
	}
	verticalAdjustments := []map[string]any{}
	for i, observation := range observations {
		if observation.ObjectVerticalOffsetEMU != beforeObservations[i].ObjectVerticalOffsetEMU {
			verticalAdjustments = append(verticalAdjustments, map[string]any{"node_id": observation.NodeID, "before_emu": beforeObservations[i].ObjectVerticalOffsetEMU, "after_emu": observation.ObjectVerticalOffsetEMU, "reason": "decreased only the nonnegative vertical offset to fit the unchanged picture in its existing exact-line reservation"})
		}
	}
	if len(verticalAdjustments) != 1 || beforeObservations[0].ObjectVerticalOffsetEMU != 46990 || observations[0].ObjectVerticalOffsetEMU != 33020 {
		t.Errorf("ApplyRoleFormatPlan(real vertical offsets) adjustments = %+v, want only figure4.4 46990 to 33020 EMU", verticalAdjustments)
	}
	beforeAnchors := regexp.MustCompile(`(?s)<wp:anchor\b[^>]*>.*?</wp:anchor>`).FindAllString(string(original), -1)
	afterAnchors := regexp.MustCompile(`(?s)<wp:anchor\b[^>]*>.*?</wp:anchor>`).FindAllString(string(updated), -1)
	if len(beforeAnchors) != len(afterAnchors) {
		t.Fatalf("ApplyRoleFormatPlan(real anchors) count = %d, want original %d", len(afterAnchors), len(beforeAnchors))
	}
	changedAnchors := 0
	for i := range beforeAnchors {
		if beforeAnchors[i] == afterAnchors[i] {
			continue
		}
		changedAnchors++
		if strings.Replace(beforeAnchors[i], `<wp:posOffset>46990</wp:posOffset>`, `<wp:posOffset>33020</wp:posOffset>`, 1) != afterAnchors[i] {
			t.Errorf("ApplyRoleFormatPlan(real anchor %d) changed XML beyond the sole derived vertical offset", i)
		}
	}
	if changedAnchors != 1 {
		t.Errorf("ApplyRoleFormatPlan(real anchors) changed count = %d, want exactly 1 vertical offset", changedAnchors)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), output, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(real 8 figures) changed/error = %d/%v, want 0/nil", n, err)
	}
	if report := os.Getenv("PAPER_FIGURE_REPORT"); report != "" {
		payload, err := json.MarshalIndent(map[string]any{"input": input, "output": output, "structure_issues": repaircontract.ValidateStructurePreserved(before, after), "before_observations": beforeObservations, "observations": observations, "vertical_offset_adjustments": verticalAdjustments}, "", "  ")
		if err != nil {
			t.Fatalf("Marshal(real figure evidence) error = %v, want nil", err)
		}
		if err := os.WriteFile(report, payload, 0600); err != nil {
			t.Fatalf("Write(real figure evidence) error = %v, want nil", err)
		}
	}
	t.Logf("real figure candidate: %s; 8 graphic/media bindings preserved; native rendering pending", output)
}

func assertRealFigureReservationParagraphs(t *testing.T, original, updated string, assignments []roleclassify.Assignment) {
	t.Helper()
	beforeRoot, _, err := readSplitMathElements(original)
	if err != nil {
		t.Fatalf("readSplitMathElements(real before) error = %v, want nil", err)
	}
	afterRoot, _, err := readSplitMathElements(updated)
	if err != nil {
		t.Fatalf("readSplitMathElements(real after) error = %v, want nil", err)
	}
	before, after := figureChild(beforeRoot, splitMathWordNS, "body"), figureChild(afterRoot, splitMathWordNS, "body")
	if len(before.children) != len(after.children) {
		t.Fatalf("ApplyRoleFormatPlan(real body children) count = %d, want original %d", len(after.children), len(before.children))
	}
	for _, assignment := range assignments {
		key := strings.Join(strings.Fields(assignment.Text), "")
		for i, caption := range before.children {
			if figureCaptionKey(caption) != key {
				continue
			}
			image := before.children[i+1]
			anchor := figurePictureAnchor(image)
			embed := figurePictureEmbed(anchor)
			afterIndex := -1
			for j, p := range after.children {
				if candidate := figurePictureAnchor(p); candidate != nil && figurePictureEmbed(candidate) == embed {
					afterIndex = j
					break
				}
			}
			if afterIndex < 0 {
				t.Errorf("ApplyRoleFormatPlan(real %s) original anchor embed %s missing", assignment.Text, embed)
				continue
			}
			blankCount := 0
			for j := i + 2; j < len(before.children) && figureEmptyParagraph(before.children[j]); j++ {
				blankCount++
				blank := before.children[j]
				want, _ := applyLegacyParagraphSpec(original[blank.start:blank.end], ooxmlpatch.ParagraphPropertiesSpec{KeepNext: true, KeepNextSet: true})
				got := after.children[afterIndex+blankCount]
				if updated[got.start:got.end] != want {
					t.Errorf("ApplyRoleFormatPlan(real %s blank %d) changed original paragraph/identity/spacing beyond keepNext", assignment.Text, blankCount)
				}
			}
			if key != figureCaptionKey(after.children[afterIndex+blankCount+1]) {
				t.Errorf("ApplyRoleFormatPlan(real %s) caption is not exactly after its %d original blanks", assignment.Text, blankCount)
			}
		}
	}
}

func TestSingleFloatingFigureCaptionRepairPreservesContentAndPackage(t *testing.T) {
	untouched := `<w:p w14:paraId="ABC120"><w:bookmarkStart w:id="1" w:name="target"/><w:r><w:t>正文保持不变。</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	trailing := `<w:p w14:paraId="ABC125"><w:hyperlink w:anchor="target"><w:r><w:t>链接文字</w:t></w:r></w:hyperlink><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> REF target </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>正文保持不变。</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><m:oMath><m:r><m:t>x=1</m:t></m:r></m:oMath></w:p>`
	blank := `<w:p w14:paraId="ABC126"><w:pPr><w:spacing w:after="100"/></w:pPr></w:p>`
	doc := singleFigureDocument(untouched + blank + singleFigureCaption + singleFigureImage + trailing)
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml":            doc,
		"word/_rels/document.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rIdImage" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/original.png"/></Relationships>`,
		"word/media/original.png":      "original-image-bytes",
		"customXml/retain.xml":         `<data>retain</data>`,
	})
	before, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatalf("CaptureStructure(before single figure) error = %v, want nil", err)
	}
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}, Styles: map[string]templateprofile.StyleRule{"figure_caption": {Alignment: "center"}}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: true, Index: 1}}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan(single floating figure) error = %v, want nil", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	if !strings.Contains(got, `<wp:inline`) || strings.Contains(got, `<wp:anchor`) || strings.Index(got, `<wp:inline`) > strings.Index(got, `<w:t>图4.4 用户表</w:t>`) {
		t.Error("ApplyRoleFormatPlan(single floating figure) did not place an in-flow picture before its caption")
	}
	for _, preserved := range []string{singleFigureGraphic, untouched, blank, trailing, `w14:paraId="ABC123"`, `w14:paraId="ABC124"`} {
		if !strings.Contains(got, preserved) {
			t.Errorf("ApplyRoleFormatPlan(single floating figure) changed protected XML %s", preserved)
		}
	}
	if !strings.Contains(got, `<w:keepNext/>`) || strings.Contains(got, `w:lineRule="exact"`) {
		t.Error("ApplyRoleFormatPlan(single floating figure) retained an exact-height image line or omitted picture/caption keepNext")
	}
	_, nodes, err := readSplitMathElements(got)
	if err != nil {
		t.Fatalf("readSplitMathElements(single figure) error = %v, want valid XML", err)
	}
	for _, node := range nodes {
		if !node.is(figureWPNS, "inline") {
			continue
		}
		var children []string
		for _, child := range node.children {
			children = append(children, child.Name.Local)
		}
		if !reflect.DeepEqual(children, []string{"extent", "effectExtent", "docPr", "cNvGraphicFramePr", "graphic"}) {
			t.Errorf("CT_Inline(single figure) children = %v, want Microsoft schema sequence", children)
		}
		for _, attribute := range node.Attr {
			if attribute.Name.Space == "" && attribute.Name.Local != "distT" && attribute.Name.Local != "distB" && attribute.Name.Local != "distL" && attribute.Name.Local != "distR" {
				t.Errorf("CT_Inline(single figure) retained anchor-only attribute %+v", attribute)
			}
		}
	}
	after, err := repaircontract.CaptureStructure(path)
	if err != nil {
		t.Fatalf("CaptureStructure(after single figure) error = %v, want nil", err)
	}
	if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Errorf("ValidateStructurePreserved(single figure) = %+v, want no contract relaxation", issues)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(paperast.ExtractDocumentXML(doc), paperast.ExtractDocumentXML(got)); len(issues) != 0 {
		t.Errorf("ValidateVisibleContentPreserved(single figure) = %+v, want unchanged text order", issues)
	}
	if got := readCQRWSTEntry(t, path, "word/media/original.png"); got != "original-image-bytes" {
		t.Errorf("ApplyRoleFormatPlan(single figure) media = %q, want unchanged", got)
	}
	if got := readCQRWSTEntry(t, path, "customXml/retain.xml"); got != `<data>retain</data>` {
		t.Errorf("ApplyRoleFormatPlan(single figure) unrelated part = %q, want unchanged", got)
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(single figure, second pass) changes/error = %d/%v, want 0/nil", n, err)
	}
}

func TestSingleFloatingFigureCaptionRepairRejectsUnsafeAssociations(t *testing.T) {
	for _, tc := range []struct {
		name, caption, image, between, prefix, suffix, position string
		trusted                                                 bool
	}{
		{name: "not configured", caption: singleFigureCaption, image: singleFigureImage, trusted: true},
		{name: "not below", caption: singleFigureCaption, image: singleFigureImage, trusted: true, position: "above"},
		{name: "not trusted", caption: singleFigureCaption, image: singleFigureImage, position: "below"},
		{name: "mixed image text", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `</w:r>`, `<w:t>do not move</w:t></w:r>`, 1), trusted: true, position: "below"},
		{name: "image field", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `</w:r>`, `<w:fldChar w:fldCharType="begin"/><w:fldChar w:fldCharType="end"/></w:r>`, 1), trusted: true, position: "below"},
		{name: "image bookmark", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `<w:r>`, `<w:bookmarkStart w:id="5" w:name="image"/><w:bookmarkEnd w:id="5"/><w:r>`, 1), trusted: true, position: "below"},
		{name: "caption bookmark", caption: strings.Replace(singleFigureCaption, `<w:r>`, `<w:bookmarkStart w:id="8" w:name="caption"/><w:bookmarkEnd w:id="8"/><w:r>`, 1), image: singleFigureImage, trusted: true, position: "below"},
		{name: "caption field", caption: strings.Replace(singleFigureCaption, `<w:r>`, `<w:r><w:fldChar w:fldCharType="begin"/><w:fldChar w:fldCharType="end"/></w:r><w:r>`, 1), image: singleFigureImage, trusted: true, position: "below"},
		{name: "section boundary", caption: strings.Replace(singleFigureCaption, `</w:pPr>`, `<w:sectPr/></w:pPr>`, 1), image: singleFigureImage, trusted: true, position: "below"},
		{name: "tracked caption", caption: strings.Replace(strings.Replace(singleFigureCaption, `<w:r>`, `<w:ins w:id="1"><w:r>`, 1), `</w:r>`, `</w:r></w:ins>`, 1), image: singleFigureImage, trusted: true, position: "below"},
		{name: "complex wrap", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `<wp:wrapNone/>`, `<wp:wrapSquare wrapText="bothSides"/>`, 1), trusted: true, position: "below"},
		{name: "behind text", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `behindDoc="0"`, `behindDoc="1"`, 1), trusted: true, position: "below"},
		{name: "invalid offset", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `<wp:posOffset>103505</wp:posOffset>`, `<wp:posOffset>invalid</wp:posOffset>`, 1), trusted: true, position: "below"},
		{name: "missing required docPr", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `<wp:docPr id="13" name="Original image"/>`, ``, 1), trusted: true, position: "below"},
		{name: "unsupported anchor attribute", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `<wp:anchor `, `<wp:anchor xmlns:custom="urn:unknown" custom:layout="opaque" `, 1), trusted: true, position: "below"},
		{name: "image hyperlink", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `<wp:docPr id="13" name="Original image"/>`, `<wp:docPr id="13" name="Original image"><a:hlinkClick r:id="rIdLink"/></wp:docPr>`, 1), trusted: true, position: "below"},
		{name: "external linked image", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `r:embed="rIdImage"`, `r:link="rIdImage"`, 1), trusted: true, position: "below"},
		{name: "two image objects", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `</w:drawing>`, singleFigureAnchor+`</w:drawing>`, 1), trusted: true, position: "below"},
		{name: "alternate representation", caption: singleFigureCaption, image: strings.Replace(singleFigureImage, `<w:drawing>`+singleFigureAnchor+`</w:drawing>`, `<mc:AlternateContent><mc:Choice Requires="wp"><w:drawing>`+singleFigureAnchor+`</w:drawing></mc:Choice><mc:Fallback><w:pict/></mc:Fallback></mc:AlternateContent>`, 1), trusted: true, position: "below"},
		{name: "duplicate caption", caption: singleFigureCaption, image: singleFigureImage, suffix: strings.Replace(singleFigureCaption, `ABC123`, `ABC127`, 1), trusted: true, position: "below"},
		{name: "two image neighbors", caption: singleFigureCaption, image: singleFigureImage, prefix: strings.ReplaceAll(singleFigureImage, `13`, `14`), trusted: true, position: "below"},
		{name: "nonadjacent", caption: singleFigureCaption, image: singleFigureImage, between: `<w:p><w:r><w:t>intervening content</w:t></w:r></w:p>`, trusted: true, position: "below"},
		{name: "external bookmark scope", caption: singleFigureCaption, image: singleFigureImage, prefix: `<w:p><w:bookmarkStart w:id="9" w:name="scope"/></w:p>`, suffix: `<w:p><w:bookmarkEnd w:id="9"/></w:p>`, trusted: true, position: "below"},
		{name: "external field scope", caption: singleFigureCaption, image: singleFigureImage, prefix: `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r></w:p>`, suffix: `<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`, trusted: true, position: "below"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: tc.position}, Styles: map[string]templateprofile.StyleRule{"figure_caption": {Alignment: "center"}}}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: tc.trusted, Index: 0}}
			doc := singleFigureDocument(tc.prefix + tc.caption + tc.between + tc.image + tc.suffix)
			path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": doc})
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
				t.Fatalf("ApplyRoleFormatPlan(%s) error = %v, want nil", tc.name, err)
			}
			got := readCQRWSTDocumentXML(t, path)
			if !strings.Contains(got, singleFigureAnchor) && !strings.Contains(got, tc.image) || strings.Contains(got, `<wp:inline`) {
				t.Errorf("applyRoleFormatPlanToDocumentXML(%s) moved/converted an unproven image, want preserved", tc.name)
			}
		})
	}
}
