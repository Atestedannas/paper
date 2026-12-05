package fileprocessor

import (
	"gitee.com/greatmusicians/unioffice/schema/soo/ofc/sharedTypes"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
)

// Character indents use hundredths of a character, never twips. OOXML gives
// firstLineChars precedence when both representations occur in a template.
func applySpecFirstLineIndent(pPr *wml.CT_PPr, spec ParagraphFormatSpec) {
	if !spec.FirstLineCharsSet && spec.FirstLineIndent == 0 {
		return
	}
	if pPr.Ind == nil {
		pPr.Ind = wml.NewCT_Ind()
	}
	pPr.Ind.HangingAttr = nil
	pPr.Ind.HangingCharsAttr = nil
	if spec.FirstLineCharsSet {
		chars := spec.FirstLineChars
		pPr.Ind.FirstLineCharsAttr = &chars
		pPr.Ind.FirstLineAttr = nil
	} else {
		twips := spec.FirstLineIndent
		pPr.Ind.FirstLineAttr = &sharedTypes.ST_TwipsMeasure{ST_UnsignedDecimalNumber: &twips}
		pPr.Ind.FirstLineCharsAttr = nil
	}
}
