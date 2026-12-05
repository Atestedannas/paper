package repaircontract

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// ValidateStructureWithTOCNumberRepairs retains every structure check and permits
// only numeric-prefix changes independently authorized from the source AST.
func ValidateStructureWithTOCNumberRepairs(before, after StructureSnapshot, source []paperast.Node, repairs []paperast.TOCNumberRepair) []ValidationIssue {
	return ValidateStructureWithTOCRepairs(before, after, source, repairs, nil)
}

// ValidateStructureWithTOCTitleRepairs retains every structure check while
// permitting only source-derived generated punctuation and spacing changes.
func ValidateStructureWithTOCTitleRepairs(before, after StructureSnapshot, source []paperast.Node, repairs []paperast.TOCTitleRepair) []ValidationIssue {
	return ValidateStructureWithTOCRepairs(before, after, source, nil, repairs)
}

// ValidateStructureWithTOCRepairs authorizes numeric and title cache repairs
// independently from the original source. The same link cannot be claimed twice.
func ValidateStructureWithTOCRepairs(before, after StructureSnapshot, source []paperast.Node, numbers []paperast.TOCNumberRepair, titles []paperast.TOCTitleRepair) []ValidationIssue {
	allowed := map[string]paperast.TOCNumberRepair{}
	for _, repair := range paperast.PlanTOCNumberRepairs(source) {
		allowed[repair.NodeID] = repair
	}
	adjusted := before
	adjusted.LinkBindings = map[string]int{}
	for key, value := range before.LinkBindings {
		adjusted.LinkBindings[key] = value
	}
	used := map[string]bool{}
	for _, repair := range numbers {
		authority, known := allowed[repair.NodeID]
		if !known || authority != repair || used[repair.NodeID] {
			return []ValidationIssue{{Kind: "untrusted_toc_number_repair", Message: "TOC numeric repair is not independently supported by the source heading"}}
		}
		used[repair.NodeID] = true
		identity := "\x1fanchor=" + repair.Anchor
		old := strings.Join(strings.Fields(repair.BeforeTitle), " ") + identity
		newKey := strings.Join(strings.Fields(repair.AfterTitle), " ") + identity
		if adjusted.LinkBindings[old] != 1 {
			return []ValidationIssue{{Kind: "ambiguous_toc_number_repair", Message: "TOC link binding is missing or duplicated"}}
		}
		delete(adjusted.LinkBindings, old)
		adjusted.LinkBindings[newKey]++
	}
	allowedTitles := map[string]paperast.TOCTitleRepair{}
	for _, repair := range paperast.PlanTOCTitleRepairs(source) {
		allowedTitles[repair.NodeID] = repair
	}
	for _, repair := range titles {
		authority, known := allowedTitles[repair.NodeID]
		if !known || authority != repair || used[repair.NodeID] {
			return []ValidationIssue{{Kind: "untrusted_toc_title_repair", Message: "TOC title repair is not independently supported by the unchanged source heading"}}
		}
		used[repair.NodeID] = true
		identity := "\x1fanchor=" + repair.Anchor
		old := strings.Join(strings.Fields(repair.BeforeTitle), " ") + identity
		newKey := strings.Join(strings.Fields(repair.AfterTitle), " ") + identity
		if adjusted.LinkBindings[old] != 1 {
			return []ValidationIssue{{Kind: "ambiguous_toc_title_repair", Message: "TOC title link binding is missing or duplicated"}}
		}
		delete(adjusted.LinkBindings, old)
		adjusted.LinkBindings[newKey]++
	}
	return ValidateStructurePreserved(adjusted, after)
}
