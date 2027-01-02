package repaircontract

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// 授权变更动作常量，用于构建唯一真理来源（SSOT）变更账本。
const (
	ActionMergeContinuedTable   = "MERGE_CONTINUED_TABLE"
	ActionRemoveWildBlank       = "REMOVE_WILD_BLANK"
	ActionWideTableShrink       = "WIDE_TABLE_SHRINK"
	ActionTOCRebuild            = "TOC_REBUILD"
	ActionTOCTextSync           = "TOC_TEXT_SYNC"
	ActionTOCNumberRepair       = "TOC_NUMBER_REPAIR"
	ActionTOCTitleRepair        = "TOC_TITLE_REPAIR"
	ActionTCNumberRepair        = "TC_NUMBER_REPAIR"
	ActionAcademicTextNormalize = "ACADEMIC_TEXT_NORMALIZE"
)

// MutationEntry 记录单条经规则授权的结构或格式手术凭证。
type MutationEntry struct {
	Action         string   `json:"action"`
	Phase          string   `json:"phase,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	NodeIDs        []string `json:"node_ids,omitempty"`
	TableIndex     int      `json:"table_index,omitempty"`      // 1-based，适用于 WIDE_TABLE_SHRINK
	ApprovedHalfPt string   `json:"approved_half_pt,omitempty"` // 半磅字号，如 "21" / "18"
	Count          int      `json:"count,omitempty"`
}

// MutationLedger 是单次排版任务唯一的授权变更账本（SSOT），
// 供前置/终态内容保全门禁、结构保全门禁及表格样式校验器统一消费。
type MutationLedger struct {
	mu                         sync.Mutex
	Entries                    []MutationEntry            `json:"entries,omitempty"`
	AuthorizedTextRewrites     []AuthorizedTextRewrite    `json:"authorized_text_rewrites,omitempty"`
	RemovedContinuationHeaders []string                   `json:"removed_continuation_headers,omitempty"`
	MergedTables               bool                       `json:"merged_tables,omitempty"`
	RebuiltNativeTOC           bool                       `json:"rebuilt_native_toc,omitempty"`
	RefreshedTOCPageCache      bool                       `json:"refreshed_toc_page_cache,omitempty"`
	TOCNumberRepairs           []paperast.TOCNumberRepair `json:"toc_number_repairs,omitempty"`
	TOCTitleRepairs            []paperast.TOCTitleRepair  `json:"toc_title_repairs,omitempty"`
	TCSourceRepairs            []paperast.TCNumberRepair  `json:"tc_source_repairs,omitempty"`
	WideTableApprovedHalfPt    map[int]string             `json:"wide_table_approved_half_pt,omitempty"` // 0-based tableIndex -> approvedHalfPt
}

// NewMutationLedger 创建一个空的线程安全变更账本。
func NewMutationLedger() *MutationLedger {
	return &MutationLedger{
		WideTableApprovedHalfPt: make(map[int]string),
	}
}

// RecordMergedContinuationTable 登记手工续表合并及被授权删除的续表标题文本。
func (l *MutationLedger) RecordMergedContinuationTable(mergedCount int, removedHeaders []string) {
	if l == nil || (mergedCount <= 0 && len(removedHeaders) == 0) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if mergedCount > 0 {
		l.MergedTables = true
	}
	for _, h := range removedHeaders {
		if trimmed := strings.TrimSpace(h); trimmed != "" {
			l.RemovedContinuationHeaders = append(l.RemovedContinuationHeaders, trimmed)
		}
	}
	l.Entries = append(l.Entries, MutationEntry{
		Action: ActionMergeContinuedTable,
		Phase:  "layout_polish",
		Reason: "合并手工续表并移除冗余续表标题",
		Count:  mergedCount,
	})
}

// RecordRemovedWildBlanks 登记已清理的无语义野生空段落数量。
func (l *MutationLedger) RecordRemovedWildBlanks(count int) {
	if l == nil || count <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Entries = append(l.Entries, MutationEntry{
		Action: ActionRemoveWildBlank,
		Phase:  "layout_polish",
		Reason: "清理野生空段落（已保护分节符/上下标/引用/超链接）",
		Count:  count,
	})
}

// RecordWideTableShrink 登记某宽表（0-based 索引）为防物理溢出而执行的核准降档字号。
func (l *MutationLedger) RecordWideTableShrink(tableIdx int, halfPt, reason string) {
	halfPt = strings.TrimSpace(halfPt)
	if l == nil || tableIdx < 0 || halfPt == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.WideTableApprovedHalfPt == nil {
		l.WideTableApprovedHalfPt = make(map[int]string)
	}
	l.WideTableApprovedHalfPt[tableIdx] = halfPt
	l.Entries = append(l.Entries, MutationEntry{
		Action:         ActionWideTableShrink,
		Phase:          "table_format",
		Reason:         reason,
		TableIndex:     tableIdx + 1,
		ApprovedHalfPt: halfPt,
	})
}

// RecordTextRewrite 登记一条授权文本重写凭证（如编号对齐、关键词分隔符、目录同步）。
func (l *MutationLedger) RecordTextRewrite(rw AuthorizedTextRewrite) {
	if l == nil {
		return
	}
	if strings.TrimSpace(rw.Before) == "" && strings.TrimSpace(rw.After) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.AuthorizedTextRewrites = append(l.AuthorizedTextRewrites, rw)
	action := ActionAcademicTextNormalize
	if rw.Reason == "toc_text_sync" {
		action = ActionTOCTextSync
	}
	l.Entries = append(l.Entries, MutationEntry{
		Action: action,
		Reason: rw.Reason,
		Count:  1,
	})
}

// RecordTOCRebuild 登记手敲目录重建为原生 Word TOC 域。
func (l *MutationLedger) RecordTOCRebuild(entries int) {
	if l == nil || entries <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.RebuiltNativeTOC = true
	l.Entries = append(l.Entries, MutationEntry{
		Action: ActionTOCRebuild,
		Phase:  "toc_rebuild",
		Reason: "手敲目录重建为原生 Word TOC 域",
		Count:  entries,
	})
}

// RecordTOCPageCacheRefresh 登记本地渲染引擎刷新了 TOC 页码缓存。
func (l *MutationLedger) RecordTOCPageCacheRefresh() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.RefreshedTOCPageCache = true
}

// RecordTOCNumberRepairs 登记目录数字前缀与正文同步修复。
func (l *MutationLedger) RecordTOCNumberRepairs(repairs []paperast.TOCNumberRepair) {
	if l == nil || len(repairs) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.TOCNumberRepairs = append(l.TOCNumberRepairs, repairs...)
	nodeIDs := make([]string, 0, len(repairs))
	for _, r := range repairs {
		if r.NodeID != "" {
			nodeIDs = append(nodeIDs, r.NodeID)
		}
	}
	l.Entries = append(l.Entries, MutationEntry{
		Action:  ActionTOCNumberRepair,
		Phase:   "toc_sync",
		Reason:  "依据正文编号同步目录数字前缀",
		NodeIDs: nodeIDs,
		Count:   len(repairs),
	})
}

// RecordTOCTitleRepairs 登记目录标题标点/间距同步修复。
func (l *MutationLedger) RecordTOCTitleRepairs(repairs []paperast.TOCTitleRepair) {
	if l == nil || len(repairs) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.TOCTitleRepairs = append(l.TOCTitleRepairs, repairs...)
	nodeIDs := make([]string, 0, len(repairs))
	for _, r := range repairs {
		if r.NodeID != "" {
			nodeIDs = append(nodeIDs, r.NodeID)
		}
	}
	l.Entries = append(l.Entries, MutationEntry{
		Action:  ActionTOCTitleRepair,
		Phase:   "toc_sync",
		Reason:  "依据正文标题同步目录标点与间距",
		NodeIDs: nodeIDs,
		Count:   len(repairs),
	})
}

// RecordTCNumberRepairs 登记 TC 源域编号修复。
func (l *MutationLedger) RecordTCNumberRepairs(repairs []paperast.TCNumberRepair) {
	if l == nil || len(repairs) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.TCSourceRepairs = append(l.TCSourceRepairs, repairs...)
	nodeIDs := make([]string, 0, len(repairs))
	for _, r := range repairs {
		if r.NodeID != "" {
			nodeIDs = append(nodeIDs, r.NodeID)
		}
	}
	l.Entries = append(l.Entries, MutationEntry{
		Action:  ActionTCNumberRepair,
		Phase:   "toc_sync",
		Reason:  "修复源 TC 域编号防止目录刷新回退",
		NodeIDs: nodeIDs,
		Count:   len(repairs),
	})
}

// StructureAdjustments 导出供 AdjustStructureSnapshotForPostMutations 消费的结构调整视图。
func (l *MutationLedger) StructureAdjustments() PostMutationStructureAdjustments {
	if l == nil {
		return PostMutationStructureAdjustments{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return PostMutationStructureAdjustments{
		RebuiltNativeTOC: l.RebuiltNativeTOC,
		TOCNumberRepairs: append([]paperast.TOCNumberRepair(nil), l.TOCNumberRepairs...),
		TOCTitleRepairs:  append([]paperast.TOCTitleRepair(nil), l.TOCTitleRepairs...),
		TCSourceRepairs:  append([]paperast.TCNumberRepair(nil), l.TCSourceRepairs...),
	}
}

// ApprovedTableHalfPt 查询指定 0-based 表格是否具有宽表降档字号授权凭证。
func (l *MutationLedger) ApprovedTableHalfPt(tableIdx int) (string, bool) {
	if l == nil {
		return "", false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.WideTableApprovedHalfPt[tableIdx]
	return v, ok && v != ""
}

// SummaryJSON 输出用于运行日志审计的精简 JSON 摘要。
func (l *MutationLedger) SummaryJSON() string {
	if l == nil {
		return "{}"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	counts := make(map[string]int)
	for _, e := range l.Entries {
		step := e.Count
		if step <= 0 {
			step = 1
		}
		counts[e.Action] += step
	}
	summary := struct {
		EntryCount                 int            `json:"entry_count"`
		ActionCounts               map[string]int `json:"action_counts"`
		MergedTables               bool           `json:"merged_tables"`
		RebuiltNativeTOC           bool           `json:"rebuilt_native_toc"`
		RefreshedTOCPageCache      bool           `json:"refreshed_toc_page_cache"`
		RemovedContinuationHeaders int            `json:"removed_continuation_headers"`
		AuthorizedTextRewrites     int            `json:"authorized_text_rewrites"`
		WideTableShrinks           map[int]string `json:"wide_table_shrinks,omitempty"`
	}{
		EntryCount:                 len(l.Entries),
		ActionCounts:               counts,
		MergedTables:               l.MergedTables,
		RebuiltNativeTOC:           l.RebuiltNativeTOC,
		RefreshedTOCPageCache:      l.RefreshedTOCPageCache,
		RemovedContinuationHeaders: len(l.RemovedContinuationHeaders),
		AuthorizedTextRewrites:     len(l.AuthorizedTextRewrites),
		WideTableShrinks:           l.WideTableApprovedHalfPt,
	}
	b, err := json.Marshal(summary)
	if err != nil {
		return "{}"
	}
	return string(b)
}
