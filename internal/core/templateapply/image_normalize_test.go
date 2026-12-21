package templateapply

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestNormalizeBodyFloatingBitmapAnchors(t *testing.T) {
	coverSigAnchor := `<w:p><w:r><w:drawing><wp:anchor distT="0" distB="0" distL="0" distR="0"><wp:extent cx="1200000" cy="400000"/><wp:docPr id="1" name="签名"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:blipFill><a:blip r:embed="rIdSig"/></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p>`
	tocLine := `<w:p><w:r><w:t>1 绪论</w:t></w:r><w:r><w:t>1</w:t></w:r></w:p>`
	h1 := `<w:p><w:r><w:t>1 绪 论</w:t></w:r></w:p>`
	bodyBitmapAnchor := `<w:p><w:r><w:drawing><wp:anchor distT="0" distB="0" distL="114935" distR="114935" simplePos="0" relativeHeight="29"><wp:simplePos x="0" y="0"/><wp:positionH relativeFrom="column"><wp:posOffset>103505</wp:posOffset></wp:positionH><wp:positionV relativeFrom="paragraph"><wp:posOffset>46990</wp:posOffset></wp:positionV><wp:extent cx="5290820" cy="1744980"/><wp:effectExtent l="0" t="0" r="0" b="0"/><wp:wrapNone/><wp:docPr id="13" name="图片 1127"></wp:docPr><wp:cNvGraphicFramePr><a:graphicFrameLocks xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" noChangeAspect="1"/></wp:cNvGraphicFramePr><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:blipFill><a:blip r:embed="rId37"></a:blip></pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p>`
	bodyGroupAnchor := `<w:p><w:r><w:drawing><wp:anchor><wp:extent cx="2000000" cy="1000000"/><wp:docPr id="2" name="组合"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData><wpg:wgp xmlns:wpg="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"><pic:pic xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:blipFill><a:blip r:embed="rIdGroup"/></pic:blipFill></pic:pic></wpg:wgp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p>`
	bodyTextboxAnchor := `<w:p><w:r><w:drawing><wp:anchor><wp:extent cx="2000000" cy="1000000"/><wp:docPr id="3" name="批注"/><a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:txbx><w:txbxContent><w:p><w:r><w:t>文本框</w:t></w:r></w:p></w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></w:r></w:p>`

	doc := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
		coverSigAnchor + tocLine + h1 + bodyBitmapAnchor + bodyGroupAnchor + bodyTextboxAnchor +
		`<w:sectPr/></w:body></w:document>`

	got, changed := ApplyTableFormattingToDocumentXML(doc, &templateprofile.Profile{})
	if changed != 1 {
		t.Fatalf("expected 1 converted body bitmap anchor, got changed=%d\n%s", changed, got)
	}
	if !strings.Contains(got, `<wp:anchor distT="0" distB="0" distL="0" distR="0"><wp:extent cx="1200000" cy="400000"/><wp:docPr id="1" name="签名"/>`) {
		t.Fatalf("cover signature anchor must remain intact:\n%s", got)
	}
	if !strings.Contains(got, `<wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="5290820" cy="1744980"/><wp:effectExtent l="0" t="0" r="0" b="0"/><wp:docPr id="13" name="图片 1127"></wp:docPr><wp:cNvGraphicFramePr>`) {
		t.Fatalf("body bitmap anchor not converted to valid wp:inline order:\n%s", got)
	}
	if !strings.Contains(got, `<a:blip r:embed="rId37"></a:blip>`) {
		t.Fatalf("converted inline image lost r:embed=rId37")
	}
	if !strings.Contains(got, `<wp:anchor><wp:extent cx="2000000" cy="1000000"/><wp:docPr id="2" name="组合"/>`) {
		t.Fatalf("group wpg:wgp anchor must remain untouched")
	}
	if !strings.Contains(got, `<wp:anchor><wp:extent cx="2000000" cy="1000000"/><wp:docPr id="3" name="批注"/>`) {
		t.Fatalf("textbox anchor must remain untouched")
	}
	// 幂等校验
	again, againChanged := ApplyTableFormattingToDocumentXML(got, &templateprofile.Profile{})
	if againChanged != 0 || again != got {
		t.Fatalf("expected idempotent 0 changes on second pass, got %d", againChanged)
	}
}
