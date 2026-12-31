package service

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

// isWorkflowSelfHealEnabled 控制首次验证门是否启用白名单确定性自愈补丁。
// 默认开启；当环境变量 WORKFLOW_SELF_HEAL_ENABLED 显式设为 0/false/off 时关闭。
func isWorkflowSelfHealEnabled() bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("WORKFLOW_SELF_HEAL_ENABLED")))
	switch val {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

type workflowSelfHealPatchWriter struct {
	profile     *templateprofile.Profile
	assignments []roleclassify.Assignment
}

var (
	_ workflow.PatchWriter           = (*workflowSelfHealPatchWriter)(nil)
	_ workflow.IssueAwarePatchWriter = (*workflowSelfHealPatchWriter)(nil)
)

func newWorkflowSelfHealPatchWriter(profile *templateprofile.Profile, assignments []roleclassify.Assignment) *workflowSelfHealPatchWriter {
	return &workflowSelfHealPatchWriter{
		profile:     profile,
		assignments: assignments,
	}
}

// Apply 兼容无问题上下文的基础 PatchWriter 接口：不做盲目修改。
func (w *workflowSelfHealPatchWriter) Apply(context.Context, string) error {
	return nil
}

// ApplyForIssues 按验证问题白名单执行最小、确定性、幂等的 OOXML 自愈补丁，
// 并在改动前后通过 repaircontract.CaptureStructure 校验证据，任何结构丢失均返回错误交由 LoopController 回滚。
func (w *workflowSelfHealPatchWriter) ApplyForIssues(ctx context.Context, path string, issues []verify.Issue) ([]string, error) {
	if w == nil || w.profile == nil || len(issues) == 0 {
		return nil, nil
	}
	var needTableFormat, needSectionHF, needPhysicalLayer bool
	for _, issue := range issues {
		switch issue.Kind {
		case "table_three_line_format",
			"table_layout_not_centered",
			"table_repeating_header_missing",
			"table_cell_style_mismatch",
			"floating_image_anchor",
			"image_keep_with_caption_missing":
			needTableFormat = true
		case "section_header_footer_inherited",
			"linked_header_footer_sections",
			"cover_page_number_present",
			"front_page_number_not_roman",
			"body_page_number_not_decimal_start":
			needSectionHF = true
		case "image_width_over_text_area",
			"even_headers_not_enabled",
			"fields_not_marked_for_update",
			"renderer_incompatible_ooxml",
			"styles_content_type_missing",
			"styles_relationship_missing",
			"settings_content_type_missing",
			"settings_relationship_missing",
			"numbering_content_type_missing",
			"numbering_relationship_missing":
			needPhysicalLayer = true
		}
	}
	if !needTableFormat && !needSectionHF && !needPhysicalLayer {
		return nil, nil
	}

	beforeStruct, beforeErr := repaircontract.CaptureStructure(path)
	if beforeErr != nil {
		return nil, fmt.Errorf("self-heal capture before structure: %w", beforeErr)
	}

	var summary []string
	totalChanges := 0
	if needTableFormat {
		changed, err := templateapply.ApplyTableFormatting(ctx, path, w.profile)
		if err != nil {
			return nil, fmt.Errorf("self-heal table formatting: %w", err)
		}
		if changed > 0 {
			totalChanges += changed
			summary = append(summary, fmt.Sprintf("table_format:%d", changed))
		}
	}
	if needSectionHF {
		changed, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, path, w.profile, w.assignments)
		if err != nil {
			return nil, fmt.Errorf("self-heal section header/footer: %w", err)
		}
		if changed > 0 {
			totalChanges += changed
			summary = append(summary, fmt.Sprintf("section_hf:%d", changed))
		}
	}
	if needPhysicalLayer {
		changed, err := templateapply.NormalizeDocumentPhysicalLayer(ctx, path, w.profile, w.assignments)
		if err != nil {
			return nil, fmt.Errorf("self-heal physical layer: %w", err)
		}
		if changed > 0 {
			totalChanges += changed
			summary = append(summary, fmt.Sprintf("physical_layer:%d", changed))
		}
	}
	if totalChanges == 0 {
		return nil, nil
	}

	afterStruct, afterErr := repaircontract.CaptureStructure(path)
	if afterErr != nil {
		return nil, fmt.Errorf("self-heal capture after structure: %w", afterErr)
	}
	if err := validateSelfHealStructure(beforeStruct, afterStruct, needSectionHF); err != nil {
		return nil, err
	}
	return summary, nil
}

func validateSelfHealStructure(before, after repaircontract.StructureSnapshot, allowSectionGrowth bool) error {
	if sumMapCounts(after.TableTopology) < sumMapCounts(before.TableTopology) {
		return fmt.Errorf("self-heal structure guard failed: tables dropped %d -> %d", sumMapCounts(before.TableTopology), sumMapCounts(after.TableTopology))
	}
	if after.Drawings < before.Drawings || after.Pictures < before.Pictures {
		return fmt.Errorf("self-heal structure guard failed: images/drawings dropped (drawings %d->%d, pictures %d->%d)", before.Drawings, after.Drawings, before.Pictures, after.Pictures)
	}
	if allowSectionGrowth {
		if after.Sections < before.Sections {
			return fmt.Errorf("self-heal structure guard failed: sections dropped %d -> %d", before.Sections, after.Sections)
		}
	} else if after.Sections != before.Sections {
		return fmt.Errorf("self-heal structure guard failed: unexpected section count change %d -> %d", before.Sections, after.Sections)
	}
	return nil
}

func sumMapCounts(m map[string]int) int {
	total := 0
	for _, v := range m {
		total += v
	}
	return total
}
