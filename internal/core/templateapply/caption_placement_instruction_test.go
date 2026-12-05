package templateapply

import (
	"context"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestExtractedCaptionPlacementInstructionReachesSavedBold(t *testing.T) {
	assertSavedCaptionInstruction(t, "表题置于表的上方，加粗，居中书写，单倍行距，段前6磅，段后0磅。", "21")
}

func TestExtractedTableComponentFontInstructionReachesSavedCaption(t *testing.T) {
	assertSavedCaptionInstruction(t, "表格一般由表、表题、表注构成。文字中文采用宋体，英文和阿拉伯数字采用Times New Roman体，字号11pt。表题置于表的上方，加粗，居中书写，单倍行距，段前6磅，段后0磅。", "22")
}

func assertSavedCaptionInstruction(t *testing.T, instruction, wantSize string) {
	t.Helper()
	template := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": positionOnlyCaptionDocument(
		`<w:p><w:r><w:t>第3章 撰写要求</w:t></w:r></w:p>` +
			`<w:p><w:r><w:t>` + instruction + `</w:t></w:r></w:p>`)})
	source := writeCQRWSTDocxWithEntries(t, "", map[string]string{
		"word/document.xml":  positionOnlyCaptionDocument(`<w:p w14:paraId="03BFC72E"><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:b w:val="0"/><w:sz w:val="21"/></w:rPr><w:t>表2-1 MMC子模块的3种工作状态</w:t></w:r></w:p>`),
		"customXml/keep.xml": `<data>preserved dependency</data>`,
	})
	profile, err := templateprofile.Extract(template)
	if err != nil {
		t.Fatalf("Extract(caption placement instruction) error = %v, want nil", err)
	}
	profile = templatecontract.ExecutionProfile(profile, templatecontract.Build(profile))
	snapshot, err := paperast.Extract(source)
	if err != nil {
		t.Fatalf("Extract(real caption) error = %v, want nil", err)
	}
	assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(snapshot.Nodes))
	if plan := BuildRoleFormatPlan(profile, assignments); len(plan) != 1 || plan[0].Role != "table_caption" || !plan[0].Apply {
		t.Errorf("BuildRoleFormatPlan(extracted placement instruction, real caption) = %+v, want executable table_caption", plan)
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), source, profile, assignments); err != nil {
		t.Fatalf("ApplyRoleFormatPlan(extracted placement instruction) error = %v, want nil", err)
	}
	var saved struct {
		Body struct {
			Paragraph struct {
				Runs []struct {
					Properties struct {
						Bold *struct {
							Value string `xml:"val,attr"`
						} `xml:"b"`
						Size struct {
							Value string `xml:"val,attr"`
						} `xml:"sz"`
					} `xml:"rPr"`
					Text string `xml:"t"`
				} `xml:"r"`
			} `xml:"p"`
		} `xml:"body"`
	}
	if err := xml.Unmarshal([]byte(readCQRWSTDocumentXML(t, source)), &saved); err != nil {
		t.Fatalf("Unmarshal(saved caption XML) error = %v, want nil", err)
	}
	if len(saved.Body.Paragraph.Runs) == 0 {
		t.Fatal("ApplyRoleFormatPlan(saved caption) visible runs = 0, want real caption text")
	}
	var text strings.Builder
	for _, run := range saved.Body.Paragraph.Runs {
		text.WriteString(run.Text)
		if run.Text == "" {
			continue
		}
		if b := run.Properties.Bold; b == nil || b.Value != "" && b.Value != "1" && b.Value != "true" {
			t.Errorf("ApplyRoleFormatPlan(saved caption %q) bold = %+v, want direct true", run.Text, b)
		}
		if got := run.Properties.Size.Value; got != wantSize {
			t.Errorf("ApplyRoleFormatPlan(%q, saved caption %q) size = %q, want %q", instruction, run.Text, got, wantSize)
		}
	}
	if got := text.String(); got != "表2-1 MMC子模块的3种工作状态" {
		t.Errorf("ApplyRoleFormatPlan(saved caption) text = %q, want unchanged original caption", got)
	}
	if got := readCQRWSTEntry(t, source, "customXml/keep.xml"); got != `<data>preserved dependency</data>` {
		t.Errorf("ApplyRoleFormatPlan(saved caption) dependency = %q, want unchanged original part", got)
	}
}
