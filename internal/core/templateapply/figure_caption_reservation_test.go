package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func reservedFigureDocument(blanks int) string {
	caption := strings.Replace(singleFigureCaption, `<w:pPr>`, `<w:pPr><w:keepNext/><w:spacing w:line="400" w:lineRule="exact"/>`, 1)
	body := caption + singleFigureImage
	for i := 0; i < blanks; i++ {
		body += fmt.Sprintf(`<w:p w14:paraId="%08X"><w:pPr><w:spacing w:line="400" w:lineRule="exact"/></w:pPr><w:r><w:rPr><w:sz w:val="24"/></w:rPr></w:r></w:p>`, 0xBBC000+i)
	}
	body += `<w:p w14:paraId="ABC125"><w:r><w:t>后续正文保持原次序。</w:t></w:r></w:p>`
	return strings.Replace(singleFigureDocument(body), `<w:pgMar `, `<w:pgMar w:top="1200" w:bottom="1200" `, 1)
}

func TestFloatingFigureReservationPreservesHeightAndBinding(t *testing.T) {
	for _, tc := range []struct {
		name, wantOffset string
		blanks           int
	}{
		{name: "sufficient original offset", blanks: 7, wantOffset: "46990"},
		{name: "decrease only positive offset to exact fit", blanks: 6, wantOffset: "33020"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := reservedFigureDocument(tc.blanks)
			path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": doc})
			before, err := repaircontract.CaptureStructure(path)
			if err != nil {
				t.Fatalf("CaptureStructure(%s before) error = %v, want nil", tc.name, err)
			}
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: true}}
			if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, assignments); err != nil {
				t.Fatalf("ApplyRoleFormatPlan(%s) error = %v, want nil", tc.name, err)
			}
			got := readCQRWSTDocumentXML(t, path)
			wantAnchor := strings.Replace(singleFigureAnchor, `<wp:posOffset>46990</wp:posOffset>`, `<wp:posOffset>`+tc.wantOffset+`</wp:posOffset>`, 1)
			if !strings.Contains(got, wantAnchor) || strings.Contains(got, `<wp:inline`) {
				t.Errorf("ApplyRoleFormatPlan(%s) anchor not retained with expected offset %s", tc.name, tc.wantOffset)
			}
			_, nodes, err := readSplitMathElements(got)
			if err != nil {
				t.Fatalf("readSplitMathElements(%s) error = %v, want nil", tc.name, err)
			}
			root, _, _ := readSplitMathElements(doc)
			wantBody := figureChild(root, splitMathWordNS, "body")
			lineCount := 0
			for _, node := range nodes {
				if !node.is(splitMathWordNS, "p") || node.parent == nil || !node.parent.is(splitMathWordNS, "body") {
					continue
				}
				p := got[node.start:node.end]
				id := node.attr(splitMathIDNS, "paraId")
				if id == "ABC123" {
					if strings.Contains(p, `<w:keepNext/>`) || !strings.Contains(p, `<w:keepNext w:val="false"/>`) {
						t.Errorf("ApplyRoleFormatPlan(%s) caption keepNext = enabled/unknown, want explicit false", tc.name)
					}
				} else if id != "ABC125" && !strings.Contains(p, `<w:keepNext/>`) {
					t.Errorf("ApplyRoleFormatPlan(%s, %s) keepNext = absent, want picture/reservation bound to title", tc.name, id)
				}
				if properties := figureChild(node, splitMathWordNS, "pPr"); properties != nil {
					if spacing := figureChild(properties, splitMathWordNS, "spacing"); spacing != nil && spacing.attr(splitMathWordNS, "lineRule") == "exact" && spacing.attr(splitMathWordNS, "line") == "400" {
						lineCount++
					}
				}
			}
			if lineCount != tc.blanks+2 || strings.Count(got, `<w:p `) != strings.Count(doc, `<w:p `) {
				t.Errorf("ApplyRoleFormatPlan(%s) exact400 lines/paragraph count = %d/%d, want %d/%d", tc.name, lineCount, strings.Count(got, `<w:p `), tc.blanks+2, strings.Count(doc, `<w:p `))
			}
			for _, blank := range wantBody.children[2 : 2+tc.blanks] {
				original := doc[blank.start:blank.end]
				expected := strings.Replace(original, `<w:pPr>`, `<w:pPr><w:keepNext/>`, 1)
				if !strings.Contains(got, expected) {
					t.Errorf("ApplyRoleFormatPlan(%s, blank %s) changed original blank beyond keepNext", tc.name, blank.attr(splitMathIDNS, "paraId"))
				}
			}
			after, err := repaircontract.CaptureStructure(path)
			if err != nil {
				t.Fatalf("CaptureStructure(%s after) error = %v, want nil", tc.name, err)
			}
			if issues := repaircontract.ValidateStructurePreserved(before, after); len(issues) != 0 {
				t.Errorf("ValidateStructurePreserved(%s) = %+v, want no issues", tc.name, issues)
			}
			if issues := repaircontract.ValidateVisibleContentPreserved(paperast.ExtractDocumentXML(doc), paperast.ExtractDocumentXML(got)); len(issues) != 0 {
				t.Errorf("ValidateVisibleContentPreserved(%s) = %+v, want original text order", tc.name, issues)
			}
			observations, err := InspectCaptionBindings(got, profile, assignments)
			if err != nil || len(observations) != 1 {
				t.Fatalf("InspectCaptionBindings(%s) count/error = %d/%v, want 1/nil", tc.name, len(observations), err)
			}
			observation := observations[0]
			if observation.Actual != "below" || !observation.Floating || observation.ReservedBlankParagraphs != tc.blanks || observation.ReservedLineTwips != int64((tc.blanks+1)*400) || observation.ImageBottomEMU > observation.ReservedLineTwips*635 || observation.Verification != "review" {
				t.Errorf("InspectCaptionBindings(%s) = %+v, want floating below with preserved geometry and native review pending", tc.name, observation)
			}
			if n, err := CheckRoleFormatPlan(context.Background(), path, profile, assignments); err != nil || n != 0 {
				t.Errorf("CheckRoleFormatPlan(%s, second pass) changes/error = %d/%v, want 0/nil", tc.name, n, err)
			}
		})
	}
}

func TestFloatingFigureReservationRejectsUnprovenSpaceWithoutInlineFallback(t *testing.T) {
	for _, tc := range []struct {
		name, old, replacement, styles, prefix, suffix string
	}{
		{name: "picture itself exceeds reserved height", old: `cy="1744980"`, replacement: `cy="3000000"`},
		{name: "negative vertical offset", old: `>46990</wp:posOffset>`, replacement: `>-1</wp:posOffset>`},
		{name: "unknown vertical reference", old: `relativeFrom="paragraph"`, replacement: `relativeFrom="page"`},
		{name: "horizontal overflow", old: `>103505</wp:posOffset>`, replacement: `>6000000</wp:posOffset>`},
		{name: "negative horizontal offset outside physical page", old: `>103505</wp:posOffset>`, replacement: `>-1000000</wp:posOffset>`},
		{name: "enormous picture width", old: `cx="5290820"`, replacement: `cx="9223372036854775807"`},
		{name: "automatic image line", old: `w:lineRule="exact" w:line="400"`, replacement: `w:lineRule="auto" w:line="400"`},
		{name: "automatic blank line", old: `w:line="400" w:lineRule="exact"`, replacement: `w:line="400" w:lineRule="auto"`},
		{name: "paragraph gap", old: `<w:pPr><w:spacing w:line="400"`, replacement: `<w:pPr><w:spacing w:after="100" w:line="400"`},
		{name: "empty field", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:r><w:fldChar w:fldCharType="begin"/><w:fldChar w:fldCharType="end"/></w:r><w:pPr>`},
		{name: "bookmark", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:bookmarkStart w:id="2" w:name="blank"/><w:bookmarkEnd w:id="2"/><w:pPr>`},
		{name: "external field scope", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:pPr>`},
		{name: "page break", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:r><w:br w:type="page"/></w:r><w:pPr>`},
		{name: "rendered page boundary", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:r><w:lastRenderedPageBreak/></w:r><w:pPr>`},
		{name: "page break before", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:pPr><w:pageBreakBefore/>`},
		{name: "section boundary", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:pPr><w:sectPr/>`},
		{name: "tracked change", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:ins w:id="3"/><w:pPr>`},
		{name: "unknown object", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:object/><w:pPr>`},
		{name: "comment scope", old: `w14:paraId="00BBC000"><w:pPr>`, replacement: `w14:paraId="00BBC000"><w:commentRangeStart w:id="4"/><w:commentRangeEnd w:id="4"/><w:pPr>`},
		{name: "duplicate paragraph identity", old: `w14:paraId="00BBC001"`, replacement: `w14:paraId="00BBC000"`},
		{name: "multiple columns", old: `</w:sectPr>`, replacement: `<w:cols w:num="2"/></w:sectPr>`},
		{name: "group exceeds page height", old: `w:h="15840"`, replacement: `w:h="5000"`},
		{name: "inherited pagination", styles: `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:pPr><w:pageBreakBefore/></w:pPr></w:style></w:styles>`},
		{name: "inherited paragraph gap", styles: `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:pPr><w:spacing w:after="100"/></w:pPr></w:style></w:styles>`},
		{name: "external comment range", prefix: `<w:p><w:commentRangeStart w:id="5"/></w:p>`, suffix: `<w:p><w:commentRangeEnd w:id="5"/></w:p>`},
		{name: "external permission range", prefix: `<w:p><w:permStart w:id="6"/></w:p>`, suffix: `<w:p><w:permEnd w:id="6"/></w:p>`},
		{name: "external move range", prefix: `<w:p><w:moveFromRangeStart w:id="7"/></w:p>`, suffix: `<w:p><w:moveFromRangeEnd w:id="7"/></w:p>`},
		{name: "unknown section container", suffix: `<w:sdt><w:sdtContent><w:p><w:pPr><w:sectPr><w:pgSz w:w="12240" w:h="5000"/><w:pgMar w:top="1200" w:bottom="1200" w:left="1200" w:right="1200"/></w:sectPr></w:pPr></w:p></w:sdtContent></w:sdt>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := reservedFigureDocument(6)
			if tc.old != "" {
				doc = strings.Replace(doc, tc.old, tc.replacement, 1)
			}
			doc = strings.Replace(doc, `<w:body>`, `<w:body>`+tc.prefix, 1)
			doc = strings.Replace(doc, `<w:sectPr>`, tc.suffix+`<w:sectPr>`, 1)
			parts := map[string]string{"word/document.xml": doc}
			if tc.styles != "" {
				parts["word/styles.xml"] = tc.styles
			}
			path := writeCQRWSTDocxWithEntries(t, "", parts)
			profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}}
			assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: true}}
			got, n := applyFigureCaptionsBelow(doc, profile, assignments, figureEffectiveImageStyles(path, doc))
			if got != doc || n != 0 {
				t.Errorf("applyFigureCaptionsBelow(%s) changed XML/count = %t/%d, want false/0 with no inline fallback", tc.name, got != doc, n)
			}
		})
	}
}

func TestFloatingFigureReservationWithoutParagraphIDsAndConsecutiveGroupsIsIdempotent(t *testing.T) {
	first := reservedFigureDocument(6)
	root, _, err := readSplitMathElements(first)
	if err != nil {
		t.Fatalf("readSplitMathElements(ID-less groups) error = %v, want nil", err)
	}
	body := figureChild(root, splitMathWordNS, "body")
	group := first[body.children[0].start:body.children[8].end]
	second := strings.NewReplacer(`ABC123`, `ABC223`, `ABC124`, `ABC224`, `00BBC0`, `00BBD0`, `id="13"`, `id="14"`, `rIdImage`, `rIdSecondImage`, `图4.4`, `图4.5`).Replace(group)
	doc := first[:body.children[0].start] + group + second + first[body.children[8].end:]
	doc = regexp.MustCompile(` w14:paraId="[^"]*"`).ReplaceAllString(doc, "")
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": doc})
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}}
	assignments := roleclassify.Freeze(paperast.ExtractDocumentXML(doc).Nodes)
	var captions []roleclassify.Assignment
	for _, a := range assignments {
		if a.Role == "figure_caption" {
			captions = append(captions, a)
		}
	}
	if len(captions) != 2 {
		t.Fatalf("Freeze(ID-less consecutive groups) caption count = %d, want 2", len(captions))
	}
	if _, err := ApplyRoleFormatPlan(context.Background(), path, profile, captions); err != nil {
		t.Fatalf("ApplyRoleFormatPlan(ID-less consecutive groups) error = %v, want nil", err)
	}
	got := readCQRWSTDocumentXML(t, path)
	observations, err := InspectCaptionBindings(got, profile, captions)
	if err != nil || len(observations) != 2 {
		t.Fatalf("InspectCaptionBindings(ID-less consecutive groups) count/error = %d/%v, want 2/nil", len(observations), err)
	}
	for _, o := range observations {
		if o.Actual != "below" || !o.Floating || o.ReservedBlankParagraphs != 6 || o.Verification != "review" {
			t.Errorf("InspectCaptionBindings(ID-less consecutive group %s) = %+v, want its original floating picture bound below", o.NodeID, o)
		}
	}
	if n, err := CheckRoleFormatPlan(context.Background(), path, profile, captions); err != nil || n != 0 {
		t.Errorf("CheckRoleFormatPlan(ID-less consecutive groups) changes/error = %d/%v, want 0/nil", n, err)
	}
	if issues := repaircontract.ValidateVisibleContentPreserved(paperast.ExtractDocumentXML(doc), paperast.ExtractDocumentXML(got)); len(issues) != 0 {
		t.Errorf("ValidateVisibleContentPreserved(ID-less consecutive groups) = %+v, want original title order", issues)
	}
}

func TestFloatingFigureReservationDoesNotReassignAnExistingBelowCaption(t *testing.T) {
	doc := reservedFigureDocument(6)
	root, _, err := readSplitMathElements(doc)
	if err != nil {
		t.Fatalf("readSplitMathElements(existing below caption) error = %v, want nil", err)
	}
	body := figureChild(root, splitMathWordNS, "body")
	caption := doc[body.children[0].start:body.children[0].end]
	caption = strings.Replace(caption, `<w:keepNext/>`, "", 1)
	imageAndSpace := doc[body.children[1].start:body.children[7].end]
	secondImageAndSpace := strings.NewReplacer(`ABC124`, `ABC224`, `00BBC0`, `00BBD0`, `id="13"`, `id="14"`, `rIdImage`, `rIdSecondImage`).Replace(imageAndSpace)
	secondCaption := strings.NewReplacer(`ABC123`, `ABC223`, `图4.4`, `图4.5`).Replace(caption)
	thirdImageAndSpace := strings.NewReplacer(`ABC124`, `ABC324`, `00BBC0`, `00BBE0`, `id="13"`, `id="15"`, `rIdImage`, `rIdThirdImage`).Replace(imageAndSpace)
	doc = doc[:body.children[0].start] + imageAndSpace + caption + secondImageAndSpace + secondCaption + thirdImageAndSpace + doc[body.children[7].end:]
	path := writeCQRWSTDocxWithEntries(t, "", map[string]string{"word/document.xml": doc})
	profile := &templateprofile.Profile{RulePack: templateprofile.RulePack{FigureCaptionPosition: "below"}}
	assignments := []roleclassify.Assignment{{NodeID: "p:ABC123", Role: "figure_caption", Text: "图4.4 用户表", Trusted: true}, {NodeID: "p:ABC223", Role: "figure_caption", Text: "图4.5 用户表", Trusted: true}}
	got, count := applyFigureCaptionsBelow(doc, profile, assignments, figureEffectiveImageStyles(path, doc))
	if got != doc || count != 0 {
		t.Errorf("applyFigureCaptionsBelow(existing below caption without keepNext) changed/count = %t/%d, want false/0; preceding picture has no independent title owner", got != doc, count)
	}
}
