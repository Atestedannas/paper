package repaircontract

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// PostMutationStructureAdjustments 描述后置阶段已授权且语义等价的结构变更，
// 供终态 OOXML 结构保全门禁精确扣除，绝不放行外部 URL 超链接或未授权域/书签变化。
type PostMutationStructureAdjustments struct {
	RebuiltNativeTOC bool
	TOCNumberRepairs []paperast.TOCNumberRepair
	TOCTitleRepairs  []paperast.TOCTitleRepair
	TCSourceRepairs  []paperast.TCNumberRepair
}

// AdjustStructureSnapshotForPostMutations 基于入参深拷贝出调整后的基线结构快照：
//   - TCSourceRepairs：1:1 替换已授权修复的 TC 域指令（如 "4,4" -> "4.4"）；
//   - TOCNumberRepairs / TOCTitleRepairs：1:1 替换已授权同步的 TOC 链接绑定标题；
//   - RebuiltNativeTOC：仅剔除无外部 target= 的纯内部 TOC 书签锚点超链接与链接绑定。
func AdjustStructureSnapshotForPostMutations(before StructureSnapshot, adj PostMutationStructureAdjustments) StructureSnapshot {
	adjusted := before
	if before.Fields != nil {
		adjusted.Fields = make(map[string]int, len(before.Fields))
		for k, v := range before.Fields {
			adjusted.Fields[k] = v
		}
	}
	if before.Hyperlinks != nil {
		adjusted.Hyperlinks = make(map[string]int, len(before.Hyperlinks))
		for k, v := range before.Hyperlinks {
			adjusted.Hyperlinks[k] = v
		}
	}
	if before.LinkBindings != nil {
		adjusted.LinkBindings = make(map[string]int, len(before.LinkBindings))
		for k, v := range before.LinkBindings {
			adjusted.LinkBindings[k] = v
		}
	}

	// A. 1:1 替换已授权 TC 域数字修复
	for _, repair := range adj.TCSourceRepairs {
		oldKey := normalizedField(repair.BeforeInstruction)
		newKey := normalizedField(repair.AfterInstruction)
		if oldKey == newKey || adjusted.Fields == nil {
			continue
		}
		if adjusted.Fields[oldKey] >= 1 {
			adjusted.Fields[oldKey]--
			if adjusted.Fields[oldKey] == 0 {
				delete(adjusted.Fields, oldKey)
			}
			adjusted.Fields[newKey]++
		}
	}

	// B. 1:1 替换已授权 TOC 数字与标题同步对应的链接绑定
	applyTOCLinkBindingDelta := func(anchor, beforeTitle, afterTitle string) {
		if adjusted.LinkBindings == nil || anchor == "" {
			return
		}
		identity := "\x1fanchor=" + anchor
		oldKey := strings.Join(strings.Fields(beforeTitle), " ") + identity
		newKey := strings.Join(strings.Fields(afterTitle), " ") + identity
		if oldKey == newKey {
			return
		}
		if adjusted.LinkBindings[oldKey] >= 1 {
			adjusted.LinkBindings[oldKey]--
			if adjusted.LinkBindings[oldKey] == 0 {
				delete(adjusted.LinkBindings, oldKey)
			}
			adjusted.LinkBindings[newKey]++
		}
	}
	for _, repair := range adj.TOCNumberRepairs {
		applyTOCLinkBindingDelta(repair.Anchor, repair.BeforeTitle, repair.AfterTitle)
	}
	for _, repair := range adj.TOCTitleRepairs {
		applyTOCLinkBindingDelta(repair.Anchor, repair.BeforeTitle, repair.AfterTitle)
	}

	// C. 原生 TOC 重建时，仅剔除纯内部 TOC 书签锚点（含 anchor= 且不含 target=）
	if adj.RebuiltNativeTOC {
		for key := range adjusted.Hyperlinks {
			if isInternalTOCAnchorKey(key) {
				delete(adjusted.Hyperlinks, key)
			}
		}
		for key := range adjusted.LinkBindings {
			if isInternalTOCAnchorKey(key) {
				delete(adjusted.LinkBindings, key)
			}
		}
	}
	return adjusted
}

func isInternalTOCAnchorKey(key string) bool {
	if strings.Contains(key, "target=") {
		return false
	}
	idx := strings.Index(key, "anchor=")
	if idx < 0 {
		return false
	}
	anchor := key[idx+len("anchor="):]
	if sep := strings.IndexByte(anchor, '\x1f'); sep >= 0 {
		anchor = anchor[:sep]
	}
	return strings.HasPrefix(anchor, "_Toc") ||
		strings.HasPrefix(anchor, "__RefHeading___Toc") ||
		strings.HasPrefix(anchor, "TOC_") ||
		strings.HasPrefix(anchor, "_Hlk")
}
