package templateprofile

import "testing"

func TestBlankParagraphCountStopsAtProtectedContent(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"section host", `<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>`},
		{"page break", `<w:p><w:r><w:br w:type="page"/></w:r></w:p>`},
		{"drawing instruction", `<w:p><w:r><w:pict/></w:r></w:p>`},
		{"drawing", `<w:p><w:r><w:drawing/></w:r></w:p>`},
		{"formula", `<w:p><m:oMath><m:r><m:t>x</m:t></m:r></m:oMath></w:p>`},
		{"simple field", `<w:p><w:fldSimple w:instr="PAGE"/></w:p>`},
		{"complex field", `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r></w:p>`},
		{"bookmark", `<w:p><w:bookmarkStart w:id="1" w:name="anchor"/><w:bookmarkEnd w:id="1"/></w:p>`},
		{"comment range", `<w:p><w:commentRangeStart w:id="1"/><w:commentRangeEnd w:id="1"/></w:p>`},
		{"note reference", `<w:p><w:r><w:footnoteReference w:id="1"/></w:r></w:p>`},
		{"object", `<w:p><w:r><w:object/></w:r></w:p>`},
		{"tab", `<w:p><w:r><w:tab/></w:r></w:p>`},
		{"symbol", `<w:p><w:r><w:sym w:font="Symbol" w:char="F061"/></w:r></w:p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			protected := paragraph{XML: tc.raw}
			if n := blankParagraphsBefore([]paragraph{{XML: `<w:p/>`}, protected, {Text: "参考文献"}}, 2); n != 0 {
				t.Errorf("blankParagraphsBefore(%s)=%d, want0 at protected boundary", tc.name, n)
			}
			if n := blankParagraphsBefore([]paragraph{{XML: `<w:p/>`}, protected, {XML: `<w:p/>`}, {XML: `<w:p/>`}, {Text: "参考文献"}}, 4); n != 2 {
				t.Errorf("blankParagraphsBefore(two real blanks after %s)=%d, want2 without crossing protected boundary", tc.name, n)
			}
			if style := headingBlankStyle([]paragraph{protected}, 0, emptyStyleDefinitionSet(), nil); style != nil {
				t.Errorf("headingBlankStyle(%s)=%+v, want protected paragraph rejected", tc.name, style)
			}
		})
	}
}

func TestBlankParagraphCountKeepsExplicitBlankLineAnnotation(t *testing.T) {
	annotation := paragraph{XML: `<w:p><w:r><w:pict/></w:r></w:p>`, BlankLineAnnotation: true, InstructionText: "空一行"}
	if n := blankParagraphsBefore([]paragraph{annotation, {Text: "参考文献"}}, 1); n != 1 {
		t.Errorf("blankParagraphsBefore(explicit blank annotation)=%d, want1", n)
	}
	if style := headingBlankStyle([]paragraph{annotation}, 0, emptyStyleDefinitionSet(), nil); style == nil {
		t.Error("headingBlankStyle(explicit blank annotation)=nil, want existing annotation semantics")
	}
}

func TestBlankParagraphCountStopsAtEmptyTableCell(t *testing.T) {
	cell := paragraph{XML: `<w:p/>`, InTable: true}
	paras := []paragraph{{XML: `<w:p/>`}, cell, {Text: "参考文献"}}
	if n := blankParagraphsBefore(paras, 2); n != 0 {
		t.Errorf("blankParagraphsBefore(empty cell)=%d, want0 without crossing table boundary", n)
	}
	if style := headingBlankStyle([]paragraph{cell}, 0, emptyStyleDefinitionSet(), nil); style != nil {
		t.Error("empty cell became heading blank style")
	}
}
