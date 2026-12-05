package service

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/repaircontract"
)

func TestAutoSlotGatingAllowsLosslessStructuresAndBlocksComments(t *testing.T) {
	// 图片、公式、脚注、书签、域、超链接在自动建槽 + 无损迁移路径下应当放行
	losslessAllowed := repaircontract.StructureSnapshot{
		Bookmarks:          map[string]int{"bm": 1},
		BookmarkEnds:       map[string]int{"bm": 1},
		Fields:             map[string]int{"REF": 1},
		Formulas:           2,
		Pictures:           1,
		FootnoteReferences: 1,
		Hyperlinks:         map[string]int{"https://example.edu": 1},
	}
	if structureBlocksAutoTransplant(losslessAllowed) {
		t.Fatal("expected images/formulas/footnotes/bookmarks/fields/hyperlinks to be allowed in auto-slot lossless path")
	}

	// 含批注或未知受保护部件必须回退就地修复
	if !structureBlocksAutoTransplant(repaircontract.StructureSnapshot{CommentReferences: 1}) {
		t.Fatal("expected comments to fall back to in-place repair")
	}
	if !structureBlocksAutoTransplant(repaircontract.StructureSnapshot{ProtectedPartHashes: map[string]int{"part": 1}}) {
		t.Fatal("expected protected part hashes to fall back to in-place repair")
	}
}
