package repaircontract

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestEmptyTCRepairCannotAcquireMissingSourceAuthority(t *testing.T) {
	before := StructureSnapshot{Fields: map[string]int{"<empty>": 1}}
	final := []paperast.Node{{TCEntries: []paperast.TCEntry{{}}}}
	if issues := ValidateTCNumberRepairs(before, before, nil, final, []paperast.TCNumberRepair{{}}); len(issues) == 0 {
		t.Error("zero-value TC repair accepted without map membership, want source-authority rejection")
	}
}
