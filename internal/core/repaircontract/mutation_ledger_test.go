package repaircontract

import (
	"encoding/json"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestMutationLedgerRecordsAndExportsViews(t *testing.T) {
	l := NewMutationLedger()
	l.RecordMergedContinuationTable(2, []string{"续表3-1 实验统计", "  续表4-1 回归结果  "})
	l.RecordRemovedWildBlanks(5)
	l.RecordWideTableShrink(3, "18", "overflow_clamp_8_cols")
	l.RecordTextRewrite(AuthorizedTextRewrite{Before: "关键词:a;b", After: "关键词：a；b", Reason: "keyword_sep"})
	l.RecordTextRewrite(AuthorizedTextRewrite{Before: "1 绪论", After: "1.1 绪论", Reason: "toc_text_sync"})
	l.RecordTOCRebuild(12)
	l.RecordTOCPageCacheRefresh()
	l.RecordTOCNumberRepairs([]paperast.TOCNumberRepair{{NodeID: "p:1", Anchor: "_Toc1", BeforeTitle: "1 绪论", AfterTitle: "1.1 绪论"}})
	l.RecordTOCTitleRepairs([]paperast.TOCTitleRepair{{NodeID: "p:2", Anchor: "_Toc2", BeforeTitle: "结论.", AfterTitle: "结论"}})
	l.RecordTCNumberRepairs([]paperast.TCNumberRepair{{NodeID: "p:3", BeforeInstruction: `TC "4,4 A"`, AfterInstruction: `TC "4.4 A"`}})

	if !l.MergedTables || !l.RebuiltNativeTOC || !l.RefreshedTOCPageCache {
		t.Fatalf("expected boolean flags set, got %+v", l)
	}
	if len(l.RemovedContinuationHeaders) != 2 || l.RemovedContinuationHeaders[1] != "续表4-1 回归结果" {
		t.Fatalf("unexpected continuation headers: %+v", l.RemovedContinuationHeaders)
	}
	if got, ok := l.ApprovedTableHalfPt(3); !ok || got != "18" {
		t.Fatalf("ApprovedTableHalfPt(3) = (%q,%t), want (18,true)", got, ok)
	}
	if _, ok := l.ApprovedTableHalfPt(0); ok {
		t.Fatal("expected unapproved table 0 to return ok=false")
	}

	adj := l.StructureAdjustments()
	if !adj.RebuiltNativeTOC || len(adj.TOCNumberRepairs) != 1 || len(adj.TOCTitleRepairs) != 1 || len(adj.TCSourceRepairs) != 1 {
		t.Fatalf("unexpected StructureAdjustments: %+v", adj)
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(l.SummaryJSON()), &parsed); err != nil {
		t.Fatalf("SummaryJSON invalid JSON: %v", err)
	}
	if parsed["merged_tables"] != true || parsed["rebuilt_native_toc"] != true {
		t.Fatalf("unexpected summary: %s", l.SummaryJSON())
	}
}
