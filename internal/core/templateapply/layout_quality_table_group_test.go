package templateapply

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func TestLayoutQualityWholeTableKeepsCaptionAndBreaksAfterFinalRow(t *testing.T) {
	for _, caption := range []string{"Table A", "Table B"} {
		t.Run(caption, func(t *testing.T) {
			filename, plan := layoutQualityFixture(t)
			before, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			original, ok := before.Get("word/document.xml")
			if !ok {
				t.Fatal("fixture lacks word/document.xml")
			}
			for _, target := range plan.Tables {
				if target.Caption == caption {
					target.RepeatHeader = false
					target.KeepTailRows = 3
					target.KeepMergedLabel = ""
					plan.Tables = []LayoutQualityTable{target}
					break
				}
			}
			plan.Paragraphs, plan.Figures = nil, nil
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) == 0 {
				t.Fatalf("ApplyLayoutQualityPlan(%q, whole 3-row table) = %+v, %v, want scoped changes", caption, changes, err)
			}
			after, err := ooxmlpkg.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range before.Names() {
				if name == "word/document.xml" {
					continue
				}
				a, aok := before.Get(name)
				b, bok := after.Get(name)
				if !aok || !bok || !bytes.Equal(a, b) {
					t.Errorf("ApplyLayoutQualityPlan(%q) protected part %q changed", caption, name)
				}
			}
			updated, ok := after.Get("word/document.xml")
			if !ok {
				t.Fatal("result lacks word/document.xml")
			}
			a, _, err := readSplitMathElements(string(original))
			if err != nil {
				t.Fatal(err)
			}
			b, _, err := readSplitMathElements(string(updated))
			if err != nil {
				t.Fatal(err)
			}
			if splitMathText(a) != splitMathText(b) {
				t.Errorf("ApplyLayoutQualityPlan(%q) changed student text", caption)
			}
			originalBody := layoutQualityChild(a, splitMathWordNS, "body")
			body := layoutQualityChild(b, splitMathWordNS, "body")
			index, cap, err := layoutQualityCaption(body, caption)
			if err != nil {
				t.Fatal(err)
			}
			keep := layoutQualityChild(layoutQualityChild(cap, splitMathWordNS, "pPr"), splitMathWordNS, "keepNext")
			if keep == nil || keep.attr(splitMathWordNS, "val") == "false" {
				t.Errorf("ApplyLayoutQualityPlan(%q) caption keepNext = %v, want enabled", caption, keep)
			}
			if layoutQualityTableSHA(originalBody.children[index+1]) != layoutQualityTableSHA(body.children[index+1]) {
				t.Errorf("ApplyLayoutQualityPlan(%q) changed table topology", caption)
			}
			rows := layoutQualityChildren(body.children[index+1], "tr")
			for ri, row := range rows {
				if layoutQualityChild(layoutQualityChild(row, splitMathWordNS, "trPr"), splitMathWordNS, "cantSplit") == nil {
					t.Errorf("ApplyLayoutQualityPlan(%q) row %d cantSplit is absent", caption, ri)
				}
				for _, cell := range layoutQualityChildren(row, "tc") {
					for _, paragraph := range layoutQualityChildren(cell, "p") {
						keep := layoutQualityChild(layoutQualityChild(paragraph, splitMathWordNS, "pPr"), splitMathWordNS, "keepNext")
						wantEnabled := ri < len(rows)-1
						if keep == nil || (keep.attr(splitMathWordNS, "val") != "false") != wantEnabled {
							t.Errorf("ApplyLayoutQualityPlan(%q) row %d keepNext = %v, want enabled=%t", caption, ri, keep, wantEnabled)
						}
					}
				}
			}
			layoutQualityBind(t, filename, &plan)
			stable, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if changes, err := ApplyLayoutQualityPlan(filename, plan); err != nil || len(changes) != 0 {
				t.Errorf("ApplyLayoutQualityPlan(%q, repeated) = %+v, %v, want no changes", caption, changes, err)
			}
			current, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(stable, current) {
				t.Errorf("ApplyLayoutQualityPlan(%q, repeated) rewrote package", caption)
			}
		})
	}
}

func TestLayoutQualityWholeTableRetainsRejectionGuards(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*LayoutQualityPlan)
	}{
		{name: "too many rows requested", change: func(p *LayoutQualityPlan) { p.Tables[0].KeepTailRows = 4 }},
		{name: "height exceeds bound", change: func(p *LayoutQualityPlan) { p.MaxGroupHeightTwips = 1000 }},
		{name: "stale topology", change: func(p *LayoutQualityPlan) { p.Tables[0].LayoutSHA256 = strings.Repeat("b", 64) }},
		{name: "stale text", change: func(p *LayoutQualityPlan) { p.Tables[0].TextSHA256 = strings.Repeat("b", 64) }},
		{name: "stale input", change: func(p *LayoutQualityPlan) { p.DocumentSHA256 = strings.Repeat("b", 64) }},
		{name: "overlapping merged group", change: func(p *LayoutQualityPlan) { p.Tables[0].KeepMergedLabel = "用例设计" }},
		{name: "duplicate selector", change: func(p *LayoutQualityPlan) { p.Tables = append(p.Tables, p.Tables[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filename, plan := layoutQualityFixture(t)
			target := plan.Tables[1]
			target.KeepMergedLabel, target.KeepTailRows = "", 3
			plan.Tables = []LayoutQualityTable{target}
			plan.Paragraphs, plan.Figures = nil, nil
			tc.change(&plan)
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ApplyLayoutQualityPlan(filename, plan); err == nil {
				t.Errorf("ApplyLayoutQualityPlan(%q, whole table) error = nil, want rejection", tc.name)
			}
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(%q, rejected) changed package", tc.name)
			}
		})
	}
}

func TestLayoutQualityWholeTableTwelveRowLimit(t *testing.T) {
	for _, count := range []int{12, 13} {
		filename, plan := layoutQualityFixture(t)
		pkg, err := ooxmlpkg.Open(filename)
		if err != nil {
			t.Fatal(err)
		}
		document, ok := pkg.Get("word/document.xml")
		if !ok {
			t.Fatal("fixture lacks word/document.xml")
		}
		root, _, err := readSplitMathElements(string(document))
		if err != nil {
			t.Fatal(err)
		}
		table := layoutQualityChildren(layoutQualityChild(root, splitMathWordNS, "body"), "tbl")[0]
		rows := layoutQualityChildren(table, "tr")
		row := rows[len(rows)-1]
		changed := string(document[:table.closeStart]) + strings.Repeat(string(document[row.start:row.end]), count-len(rows)) + string(document[table.closeStart:])
		if err := pkg.Set("word/document.xml", []byte(changed)); err != nil {
			t.Fatal(err)
		}
		if err := pkg.Write(filename); err != nil {
			t.Fatal(err)
		}
		root, _, err = readSplitMathElements(changed)
		if err != nil {
			t.Fatal(err)
		}
		table = layoutQualityChildren(layoutQualityChild(root, splitMathWordNS, "body"), "tbl")[0]
		plan.Tables = []LayoutQualityTable{{Caption: "Table A", TextSHA256: layoutQualitySHA([]byte(splitMathText(table))), LayoutSHA256: layoutQualityTableSHA(table), KeepTailRows: count}}
		plan.Paragraphs, plan.Figures = nil, nil
		plan.MaxGroupHeightTwips = 14800
		layoutQualityBind(t, filename, &plan)
		before, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		_, err = ApplyLayoutQualityPlan(filename, plan)
		if gotErr, wantErr := err != nil, count > 12; gotErr != wantErr {
			t.Errorf("ApplyLayoutQualityPlan(whole %d-row table) = %v, want error=%t", count, err, wantErr)
		}
		if count > 12 {
			after, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Errorf("ApplyLayoutQualityPlan(rejected %d-row table) changed package", count)
			}
		}
	}
}
