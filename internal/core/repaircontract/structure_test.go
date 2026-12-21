package repaircontract

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureStructureSurvivesRelationshipAndMediaPathRemapping(t *testing.T) {
	beforePath := writeStructureDOCX(t, "rIdImage", "media/image1.png", "word/media/image1.png")
	afterPath := writeStructureDOCX(t, "renamedImage", "media/remapped.bin", "word/media/remapped.bin")

	before, err := CaptureStructure(beforePath)
	if err != nil {
		t.Fatal(err)
	}
	after, err := CaptureStructure(afterPath)
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Fatalf("relationship-ID and path remapping must preserve semantic structure: %#v", issues)
	}
	if before.Sections != 1 || before.Bookmarks["bookmark-name"] != 1 ||
		before.BookmarkEnds["bookmark-name"] != 1 || before.Fields["REF bookmark-name"] != 1 ||
		before.Fields["PAGE"] != 1 || before.Formulas != 1 || before.Drawings != 1 ||
		before.Pictures != 1 || before.VerticalAlignments["superscript"] != 1 {
		t.Fatalf("unexpected structure snapshot: %#v", before)
	}
	if before.ReferencedImageHashes[contentHash([]byte("student-image"))] != 2 {
		t.Fatalf("drawing and VML image relationships were not resolved by content: %#v", before.ReferencedImageHashes)
	}
	if before.Hyperlinks["anchor=bookmark-name\x1ftarget=https://example.test/paper"] != 1 {
		t.Fatalf("hyperlink anchor/target not captured: %#v", before.Hyperlinks)
	}
	if len(before.RelationshipTargets) != 2 {
		t.Fatalf("expected image and hyperlink relationship targets, got %#v", before.RelationshipTargets)
	}
}

func TestValidateStructurePreservedRejectsProtectedObjectLoss(t *testing.T) {
	before := newStructureSnapshot()
	before.Sections = 2
	before.Bookmarks["bookmark"] = 1
	before.BookmarkEnds["bookmark"] = 1
	before.Fields["PAGE"] = 1
	before.Formulas = 1
	before.Drawings = 1
	before.Pictures = 1
	before.FootnoteReferences = 1
	before.EndnoteReferences = 1
	before.CommentReferences = 1
	before.CommentRangeStarts = 1
	before.CommentRangeEnds = 1
	before.FootnoteDefinitions = 1
	before.EndnoteDefinitions = 1
	before.CommentDefinitions = 1
	before.Hyperlinks["target=https://example.test"] = 1
	before.VerticalAlignments["subscript"] = 1
	before.MediaHashes["original-media"] = 2
	before.ReferencedImageHashes["original-image"] = 1
	before.RelationshipTargets["ole\x1finternal-sha256\x1foriginal-object"] = 1
	before.ProtectedPartHashes["original-part"] = 1

	after := newStructureSnapshot()
	after.Sections = 1
	issues := ValidateStructurePreserved(before, after)
	for _, kind := range []string{
		"structure_sections",
		"structure_bookmarks",
		"structure_fields",
		"structure_formulas",
		"structure_drawings",
		"structure_pictures",
		"structure_footnote_references",
		"structure_endnote_references",
		"structure_comment_references",
		"structure_hyperlinks",
		"structure_vertical_alignments",
		"structure_media",
		"structure_image_relationships",
		"structure_relationship_targets",
		"structure_protected_parts",
	} {
		if !hasStructureIssue(issues, kind) {
			t.Fatalf("missing %s violation in %#v", kind, issues)
		}
	}
}

func TestValidateStructurePreservedRunningPaginationConsolidation(t *testing.T) {
	// 多节共享/合并页脚将 3 个 PAGE 域合并为 1 个 PAGE \* MERGEFORMAT 应通过；
	// 删除至 0 个 PAGE 或减少正文非页码域 REF 必须继续失败。
	before := newStructureSnapshot()
	before.Sections = 4
	before.Fields["PAGE"] = 3
	before.Fields["REF fig1"] = 2

	consolidated := newStructureSnapshot()
	consolidated.Sections = 4
	consolidated.Fields[`PAGE \* MERGEFORMAT`] = 1
	consolidated.Fields["REF fig1"] = 2
	if issues := ValidateStructurePreserved(before, consolidated); len(issues) != 0 {
		t.Fatalf("consolidated PAGE field should pass structure preservation, got %+v", issues)
	}

	lostAllPages := newStructureSnapshot()
	lostAllPages.Sections = 4
	lostAllPages.Fields["REF fig1"] = 2
	if issues := ValidateStructurePreserved(before, lostAllPages); !hasStructureIssue(issues, "structure_fields") {
		t.Fatalf("removing all PAGE fields must still fail, got %+v", issues)
	}

	lostRef := newStructureSnapshot()
	lostRef.Sections = 4
	lostRef.Fields["PAGE"] = 3
	lostRef.Fields["REF fig1"] = 1
	if issues := ValidateStructurePreserved(before, lostRef); !hasStructureIssue(issues, "structure_fields") {
		t.Fatalf("decreasing non-running REF field must still fail, got %+v", issues)
	}
}

func TestCaptureStructureProtectsUnknownPartsAndLookalikeRelationships(t *testing.T) {
	const document = `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:sectPr/></w:body></w:document>`
	const relationships = `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rIdKnownStyles" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
<Relationship Id="rIdUnknown" Type="https://example.test/custom/styles" Target="../custom/data.bin"/>
</Relationships>`
	beforePath := writeStructurePackage(t, map[string]string{
		"word/document.xml":            document,
		"word/_rels/document.xml.rels": relationships,
		"word/styles.xml":              "source styles",
		"custom/data.bin":              "source relationship target",
		"custom/orphan.bin":            "source orphan part",
	})
	afterPath := writeStructurePackage(t, map[string]string{
		"word/document.xml":            strings.Replace(document, "<w:sectPr/>", "<w:p/><w:sectPr/>", 1),
		"word/_rels/document.xml.rels": relationships,
		"word/styles.xml":              "replacement styles",
		"custom/data.bin":              "replacement relationship target",
	})

	before, err := CaptureStructure(beforePath)
	if err != nil {
		t.Fatal(err)
	}
	after, err := CaptureStructure(afterPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.RelationshipTargets) != 1 {
		t.Fatalf("unknown relationship ending in /styles must remain protected: %#v", before.RelationshipTargets)
	}
	issues := ValidateStructurePreserved(before, after)
	if !hasStructureIssue(issues, "structure_relationship_targets") {
		t.Fatalf("unknown relationship target replacement was accepted: %#v", issues)
	}
	if !hasStructureIssue(issues, "structure_protected_parts") {
		t.Fatalf("unknown package part loss/replacement was accepted: %#v", issues)
	}
}

func TestCaptureStructureAllowsKnownInfrastructureContentChanges(t *testing.T) {
	const relationships = `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rIdStyles" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`
	beforePath := writeStructurePackage(t, map[string]string{
		"word/document.xml":            `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:sectPr/></w:body></w:document>`,
		"word/_rels/document.xml.rels": relationships,
		"word/styles.xml":              "old styles",
	})
	afterPath := writeStructurePackage(t, map[string]string{
		"word/document.xml":            `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/><w:sectPr/></w:body></w:document>`,
		"word/_rels/document.xml.rels": relationships,
		"word/styles.xml":              "new styles",
	})

	before, err := CaptureStructure(beforePath)
	if err != nil {
		t.Fatal(err)
	}
	after, err := CaptureStructure(afterPath)
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Fatalf("known document/styles infrastructure may change: %#v", issues)
	}
	if relationshipInfrastructureType("https://example.test/custom/styles") {
		t.Fatal("lookalike relationship URI must not enter the infrastructure allowlist")
	}
}

func TestValidateStructurePreservedAllowsAdditionalSections(t *testing.T) {
	before := newStructureSnapshot()
	before.Sections = 2
	after := newStructureSnapshot()
	after.Sections = 3

	if issues := ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Fatalf("adding a formatting section must not be treated as source structure loss: %#v", issues)
	}
}

func TestValidateStructurePreservedAllowsReplacingFooterPageFrameDrawings(t *testing.T) {
	const documentBody = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
 xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"
 xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
 <w:body>
  <w:p><w:r><w:drawing><a:blip r:embed="rIdImg1"/></w:drawing></w:r></w:p>
  <w:p><w:r><w:drawing><a:blip r:embed="rIdImg2"/></w:drawing></w:r></w:p>
  <w:sectPr/>
 </w:body>
</w:document>`
	const documentBodyLostDrawing = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
 xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"
 xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
 <w:body>
  <w:p><w:r><w:drawing><a:blip r:embed="rIdImg1"/></w:drawing></w:r></w:p>
  <w:sectPr/>
 </w:body>
</w:document>`
	const docRelsBefore = `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
 <Relationship Id="rIdImg1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/>
 <Relationship Id="rIdImg2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image2.png"/>
 <Relationship Id="rIdF1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/>
 <Relationship Id="rIdF2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer2.xml"/>
</Relationships>`
	const docRelsAfter = `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
 <Relationship Id="rIdImg1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.png"/>
 <Relationship Id="rIdImg2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image2.png"/>
 <Relationship Id="rIdF1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/>
</Relationships>`
	const pageFrameFooter = `<?xml version="1.0" encoding="UTF-8"?>
<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
 xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"
 xmlns:v="urn:schemas-microsoft-com:vml">
 <w:p><w:r><w:drawing><wps:wsp><wps:txbx><w:txbxContent><w:p><w:fldSimple w:instr=" PAGE "/></w:p></w:txbxContent></wps:txbx></wps:wsp></w:drawing></w:r>
 <w:r><w:pict><v:shape><v:textbox><w:txbxContent><w:p><w:fldSimple w:instr=" PAGE "/></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>
</w:ftr>`
	const nativePageFooter = `<?xml version="1.0" encoding="UTF-8"?>
<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
 <w:p><w:fldSimple w:instr=" PAGE "/></w:p>
</w:ftr>`

	beforePath := writeStructurePackage(t, map[string]string{
		"word/document.xml":            documentBody,
		"word/_rels/document.xml.rels": docRelsBefore,
		"word/footer1.xml":             pageFrameFooter,
		"word/footer2.xml":             pageFrameFooter,
		"word/media/image1.png":        "img-1-bytes",
		"word/media/image2.png":        "img-2-bytes",
	})
	afterCleanFooterPath := writeStructurePackage(t, map[string]string{
		"word/document.xml":            documentBody,
		"word/_rels/document.xml.rels": docRelsAfter,
		"word/footer1.xml":             nativePageFooter,
		"word/media/image1.png":        "img-1-bytes",
		"word/media/image2.png":        "img-2-bytes",
	})
	afterLostBodyDrawingPath := writeStructurePackage(t, map[string]string{
		"word/document.xml":            documentBodyLostDrawing,
		"word/_rels/document.xml.rels": docRelsAfter,
		"word/footer1.xml":             nativePageFooter,
		"word/media/image1.png":        "img-1-bytes",
		"word/media/image2.png":        "img-2-bytes",
	})

	before, err := CaptureStructure(beforePath)
	if err != nil {
		t.Fatal(err)
	}
	if before.Drawings != 2 || before.Pictures != 0 {
		t.Fatalf("expected only document drawings counted (2 drawings, 0 pictures), got drawings=%d pictures=%d", before.Drawings, before.Pictures)
	}
	afterClean, err := CaptureStructure(afterCleanFooterPath)
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateStructurePreserved(before, afterClean); len(issues) != 0 {
		t.Fatalf("replacing footer page-number frames must pass structure preservation, got %#v", issues)
	}
	afterLost, err := CaptureStructure(afterLostBodyDrawingPath)
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateStructurePreserved(before, afterLost); !hasStructureIssue(issues, "structure_drawings") {
		t.Fatalf("losing document.xml drawing must still trigger structure_drawings, got %#v", issues)
	}
}

func TestRealStructurePreserved(t *testing.T) {
	sourcePath := os.Getenv("PAPER_REAL_SOURCE_DOCX")
	candidatePath := os.Getenv("PAPER_REAL_CANDIDATE_DOCX")
	if sourcePath == "" || candidatePath == "" {
		t.Skip("set PAPER_REAL_SOURCE_DOCX and PAPER_REAL_CANDIDATE_DOCX")
	}
	before, err := CaptureStructure(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	after, err := CaptureStructure(candidatePath)
	if err != nil {
		t.Fatal(err)
	}
	if issues := ValidateStructurePreserved(before, after); len(issues) != 0 {
		t.Fatalf("real output lost protected OOXML structure: %#v", issues)
	}
}

func writeStructureDOCX(t *testing.T, imageRelationshipID, imageTarget, mediaName string) string {
	t.Helper()
	entries := map[string]string{
		"word/document.xml": strings.ReplaceAll(`<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
 xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"
 xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"
 xmlns:v="urn:schemas-microsoft-com:vml"
 xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math">
 <w:body><w:p>
  <w:bookmarkStart w:id="7" w:name="bookmark-name"/><w:bookmarkEnd w:id="7"/>
  <w:hyperlink r:id="rIdLink" w:anchor="bookmark-name"><w:r><w:t>link</w:t></w:r></w:hyperlink>
  <w:r><w:fldChar w:fldCharType="begin"/></w:r>
  <w:r><w:instrText> REF  bookmark-name </w:instrText></w:r>
  <w:r><w:fldChar w:fldCharType="end"/></w:r>
  <w:fldSimple w:instr=" PAGE "/>
  <m:oMath/>
  <w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr>
   <w:drawing><a:blip r:embed="{{IMAGE_ID}}"/></w:drawing>
   <w:pict><v:imagedata r:id="{{IMAGE_ID}}"/></w:pict>
   <w:footnoteReference w:id="3"/><w:endnoteReference w:id="4"/>
   <w:commentRangeStart w:id="5"/><w:commentRangeEnd w:id="5"/><w:commentReference w:id="5"/>
  </w:r>
 </w:p><w:sectPr/></w:body>
</w:document>`, "{{IMAGE_ID}}", imageRelationshipID),
		"word/_rels/document.xml.rels": strings.ReplaceAll(`<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
 <Relationship Id="{{IMAGE_ID}}" Type="image" Target="{{IMAGE_TARGET}}"/>
 <Relationship Id="rIdLink" Type="hyperlink" Target="https://example.test/paper" TargetMode="External"/>
</Relationships>`, "{{IMAGE_ID}}", imageRelationshipID),
		"word/footnotes.xml": `<?xml version="1.0"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:footnote w:id="3"/></w:footnotes>`,
		"word/endnotes.xml":  `<?xml version="1.0"?><w:endnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:endnote w:id="4"/></w:endnotes>`,
		"word/comments.xml":  `<?xml version="1.0"?><w:comments xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:comment w:id="5"/></w:comments>`,
		mediaName:            "student-image",
	}
	entries["word/_rels/document.xml.rels"] = strings.ReplaceAll(entries["word/_rels/document.xml.rels"], "{{IMAGE_TARGET}}", imageTarget)
	return writeStructurePackage(t, entries)
}

func writeStructurePackage(t *testing.T, entries map[string]string) string {
	t.Helper()
	docxPath := filepath.Join(t.TempDir(), "fixture.docx")
	file, err := os.Create(docxPath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for name, body := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return docxPath
}

func hasStructureIssue(issues []ValidationIssue, kind string) bool {
	for _, issue := range issues {
		if issue.Kind == kind {
			return true
		}
	}
	return false
}
