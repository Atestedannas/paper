package repaircontract

import (
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// ValidateTCNumberRepairs retains the structure contract except for exact
// TC instructions independently authorized from source list counters. Final
// host bindings are checked as well as global field counts.
func ValidateTCNumberRepairs(before, after StructureSnapshot, source, final []paperast.Node, repairs []paperast.TCNumberRepair) []ValidationIssue {
	allowed := map[string]paperast.TCNumberRepair{}
	for _, repair := range paperast.PlanTCNumberRepairs(source) {
		allowed[repair.NodeID+"\x00"+repair.BeforeInstruction] = repair
	}
	byID := map[string]paperast.Node{}
	counts := map[string]int{}
	for _, node := range final {
		byID[node.NodeID] = node
		counts[node.NodeID]++
	}
	adjusted := before
	adjusted.Fields = map[string]int{}
	for key, value := range before.Fields {
		adjusted.Fields[key] = value
	}
	used := map[string]bool{}
	for _, repair := range repairs {
		key := repair.NodeID + "\x00" + repair.BeforeInstruction
		authority, known := allowed[key]
		if !known || authority != repair || used[key] {
			return []ValidationIssue{{Kind: "untrusted_tc_number_repair", Message: "TC field change lacks independent source-number authority"}}
		}
		used[key] = true
		node := byID[repair.NodeID]
		if counts[repair.NodeID] != 1 || repair.Ordinal < 0 || repair.Ordinal >= len(node.TCEntries) || node.TCEntries[repair.Ordinal].Instruction != repair.AfterInstruction {
			return []ValidationIssue{{Kind: "tc_number_host_mismatch", Message: "TC field repair did not remain on its authorized source paragraph"}}
		}
		bound := false
		for _, name := range node.TCEntries[repair.Ordinal].Bookmarks {
			bound = bound || name == repair.Anchor
		}
		if !bound {
			return []ValidationIssue{{Kind: "tc_number_bookmark_mismatch", Message: "authorized bookmark no longer overlaps its repaired TC field"}}
		}
		old, newKey := normalizedField(repair.BeforeInstruction), normalizedField(repair.AfterInstruction)
		if adjusted.Fields[old] < 1 {
			return []ValidationIssue{{Kind: "tc_number_field_missing", Message: "authorized source TC instruction is missing"}}
		}
		adjusted.Fields[old]--
		if adjusted.Fields[old] == 0 {
			delete(adjusted.Fields, old)
		}
		adjusted.Fields[newKey]++
	}
	return ValidateStructurePreserved(adjusted, after)
}
