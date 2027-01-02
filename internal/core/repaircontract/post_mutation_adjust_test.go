package repaircontract

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

func TestAdjustStructureSnapshotForPostMutations(t *testing.T) {
	before := StructureSnapshot{
		Sections: 2,
		Fields: map[string]int{
			normalizedField(`TC "4,4 Simulation verification" \f C \l "2"`): 1,
			normalizedField(`REF fig1 \h`):                                  1,
		},
		Hyperlinks: map[string]int{
			"anchor=__RefHeading___Toc224858170": 1,
			"anchor=_Toc138002667":               1,
			"target=https://example.com/paper":   1,
			"anchor=user_section_bookmark":       1,
		},
		LinkBindings: map[string]int{
			"2.2.1 技术方面的可行性分析：\x1fanchor=_Toc138002667": 1,
			"1 绪论\x1fanchor=_Toc111":                    1,
			"示例外链\x1ftarget=https://example.com/paper":  1,
		},
	}

	after := StructureSnapshot{
		Sections: 2,
		Fields: map[string]int{
			normalizedField(`TC "4.4 Simulation verification" \f C \l "2"`): 1,
			normalizedField(`REF fig1 \h`):                                  1,
		},
		Hyperlinks: map[string]int{
			"target=https://example.com/paper": 1,
			"anchor=user_section_bookmark":     1,
		},
		LinkBindings: map[string]int{
			"示例外链\x1ftarget=https://example.com/paper": 1,
		},
	}

	// 1. 合法授权的 TOC 重建内部锚点 + TC 域数字修复 + TOC 链接绑定更新应全部通过
	adjusted := AdjustStructureSnapshotForPostMutations(before, PostMutationStructureAdjustments{
		RebuiltNativeTOC: true,
		TCSourceRepairs: []paperast.TCNumberRepair{
			{
				BeforeInstruction: `TC "4,4 Simulation verification" \f C \l "2"`,
				AfterInstruction:  `TC "4.4 Simulation verification" \f C \l "2"`,
			},
		},
		TOCNumberRepairs: []paperast.TOCNumberRepair{
			{
				Anchor:      "_Toc111",
				BeforeTitle: "1 绪论",
				AfterTitle:  "1.1 绪论",
			},
		},
	})
	if issues := ValidateStructurePreserved(adjusted, after); len(issues) != 0 {
		t.Fatalf("expected no issues after authorized post-mutation adjustments, got %+v", issues)
	}

	// 2. 确认未污染入参 before 的 map
	if before.Fields[normalizedField(`TC "4,4 Simulation verification" \f C \l "2"`)] != 1 {
		t.Fatal("input before.Fields was mutated")
	}
	if before.Hyperlinks["anchor=_Toc138002667"] != 1 {
		t.Fatal("input before.Hyperlinks was mutated")
	}

	// 3. 外部 URL 超链接或非 TOC 锚点丢失仍必须 100% 拦截
	lostExternal := after
	lostExternal.Hyperlinks = map[string]int{"anchor=user_section_bookmark": 1}
	lostExternal.LinkBindings = map[string]int{}
	if issues := ValidateStructurePreserved(adjusted, lostExternal); len(issues) == 0 {
		t.Fatal("expected external URL hyperlink loss to remain blocked")
	}
	lostBookmarkLink := after
	lostBookmarkLink.Hyperlinks = map[string]int{"target=https://example.com/paper": 1}
	if issues := ValidateStructurePreserved(adjusted, lostBookmarkLink); len(issues) == 0 {
		t.Fatal("expected non-TOC internal anchor loss to remain blocked")
	}

	// 4. 未授权 TC 域或 REF 域丢失仍必须 100% 拦截
	lostRef := after
	lostRef.Fields = map[string]int{
		normalizedField(`TC "4.4 Simulation verification" \f C \l "2"`): 1,
	}
	if issues := ValidateStructurePreserved(adjusted, lostRef); len(issues) == 0 {
		t.Fatal("expected unauthorized REF field loss to remain blocked")
	}
}
