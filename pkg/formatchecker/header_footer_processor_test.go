package formatchecker

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
)

func TestHeaderFooterProcessorWritesFooterAndPageNumbers(t *testing.T) {
	doc := document.New()

	pAbs := doc.AddParagraph()
	pAbs.AddRun().AddText("摘要")
	pKw := doc.AddParagraph()
	pKw.AddRun().AddText("关键词：测试")
	// 摘要节结束分节符
	pBreak := doc.AddParagraph()
	pBreak.X().PPr = wml.NewCT_PPr()
	pBreak.X().PPr.SectPr = wml.NewCT_SectPr()

	pTOC := doc.AddParagraph()
	pTOC.AddRun().AddText("目录")
	pBody := doc.AddParagraph()
	pBody.AddRun().AddText("1 绪论")

	proc := NewHeaderFooterProcessor(CQCECHeaderFooterConfig())
	if err := proc.ProcessDocument(doc); err != nil {
		t.Fatalf("ProcessDocument failed: %v", err)
	}

	var buf bytes.Buffer
	if err := doc.Save(&buf); err != nil {
		t.Fatalf("save docx failed: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("open docx zip failed: %v", err)
	}

	foundFooterPageField := false
	docXML := ""
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if strings.HasPrefix(f.Name, "word/footer") && strings.HasSuffix(f.Name, ".xml") {
			if strings.Contains(text, "PAGE") {
				foundFooterPageField = true
			}
		}
		if f.Name == "word/document.xml" {
			docXML = text
		}
	}

	if !foundFooterPageField {
		t.Fatalf("expected footer XML containing dynamic PAGE field")
	}
	if !strings.Contains(docXML, "footerReference") {
		t.Fatalf("expected word/document.xml to contain w:footerReference")
	}
	if !strings.Contains(docXML, `w:pgNumType`) || !strings.Contains(docXML, `w:start="1"`) {
		t.Fatalf("expected word/document.xml to contain w:pgNumType with start=1")
	}
	if !strings.Contains(docXML, `upperRoman`) || !strings.Contains(docXML, `decimal`) {
		t.Fatalf("expected word/document.xml to contain both upperRoman and decimal page numbering, got: %s", docXML)
	}
}

func TestHeaderFooterProcessorCreatesMissingPgMar(t *testing.T) {
	doc := document.New()
	doc.BodySection().X().PgMar = nil

	cfg := CQCECHeaderFooterConfig()
	if err := NewHeaderFooterProcessor(cfg).ProcessDocument(doc); err != nil {
		t.Fatalf("ProcessDocument failed: %v", err)
	}
	pgMar := doc.BodySection().X().PgMar
	if pgMar == nil || pgMar.HeaderAttr.ST_UnsignedDecimalNumber == nil || pgMar.FooterAttr.ST_UnsignedDecimalNumber == nil {
		t.Fatalf("expected missing PgMar to be created and populated, got: %+v", pgMar)
	}
}

func TestHeaderFooterProcessorFrontMatterPageNumberNoneHidesFooterPageField(t *testing.T) {
	doc := document.New()
	doc.AddParagraph().AddRun().AddText("摘要")
	doc.AddParagraph().AddRun().AddText("关键词：测试")
	pBreak := doc.AddParagraph()
	pBreak.X().PPr = wml.NewCT_PPr()
	pBreak.X().PPr.SectPr = wml.NewCT_SectPr()

	doc.AddParagraph().AddRun().AddText("目录")
	doc.AddParagraph().AddRun().AddText("1 绪论")

	cfg := CQCECHeaderFooterConfig()
	cfg.PageNumberConfig.FrontMatterFormat = PageNumberNone
	cfg.PageNumberConfig.MainBodyFormat = PageNumberArabic
	if err := NewHeaderFooterProcessor(cfg).ProcessDocument(doc); err != nil {
		t.Fatalf("ProcessDocument failed: %v", err)
	}

	frontSect := pBreak.X().PPr.SectPr
	if frontSect.PgNumType != nil {
		t.Fatalf("expected front matter sectPr to have no pgNumType when PageNumberNone")
	}
	frontFtr, ok := (document.Section{Document: doc, WSection: frontSect}).GetFooter(wml.ST_HdrFtrDefault)
	if !ok {
		t.Fatalf("expected front matter section to explicitly bind an empty footer to block inheritance")
	}
	var frontXML bytes.Buffer
	if err := doc.Save(&frontXML); err != nil {
		t.Fatalf("save docx failed: %v", err)
	}
	// 验证前置节绑定的页脚不含 PAGE 域，正文节仍含 PAGE 域
	if frontFtr.X() == nil {
		t.Fatalf("expected non-nil empty footer XML on front matter section")
	}
	zr, err := zip.NewReader(bytes.NewReader(frontXML.Bytes()), int64(frontXML.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	pageFooters := 0
	emptyFooters := 0
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "word/footer") && strings.HasSuffix(f.Name, ".xml") {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "PAGE") {
				pageFooters++
			} else {
				emptyFooters++
			}
		}
	}
	if emptyFooters < 1 || pageFooters < 1 {
		t.Fatalf("expected both an empty footer (front) and a PAGE footer (body), got empty=%d page=%d", emptyFooters, pageFooters)
	}
}
