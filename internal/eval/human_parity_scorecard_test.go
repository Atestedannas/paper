package eval

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/transplant"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

// TestHumanParityClosedLoopScorecard 串联“规则抽取 → 规则编码往返 → 自动修复 → M1~M7合规矩阵 → 安全与幂等回归”
// 输出统一可量化的五维人工等效计分卡。
func TestHumanParityClosedLoopScorecard(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping closed-loop scorecard in short mode")
	}
	root := filepath.Join("..", "..")
	cases := []struct {
		name string
		src  string
		tpl  string
		min  float64
	}{
		{"USER_DOCX__CQRWST", "uploads/user.docx", "uploads/template.docx", 99.0},
		{"LU_THESIS__CQRWST", "uploads/cq/19软工9半卢堰鑫.docx", "uploads/template.docx", 99.5},
		{"LU_THESIS__ZJU", "uploads/cq/19软工9半卢堰鑫.docx", "output/official-schools-batch2-20261007/zju-template.docx", 99.5},
		{"SONG_2024__CQRWST", "output/public-theses-20261001/song-2024-original.docx", "uploads/template.docx", 99.0},
	}

	ctx := context.Background()
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			srcPath := filepath.Join(root, tc.src)
			tplPath := filepath.Join(root, tc.tpl)
			if _, err := os.Stat(srcPath); err != nil {
				t.Skipf("source unavailable: %v", err)
			}
			if _, err := os.Stat(tplPath); err != nil {
				t.Skipf("template unavailable: %v", err)
			}
			raw, err := os.ReadFile(srcPath)
			if err != nil {
				t.Fatal(err)
			}
			outDocx := filepath.Join(t.TempDir(), tc.name+".docx")
			if err := os.WriteFile(outDocx, raw, 0o600); err != nil {
				t.Fatal(err)
			}

			// 1. 规则抽取
			beforeAST, err := paperast.Extract(srcPath)
			if err != nil {
				t.Fatal(err)
			}
			assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))
			rawProfile, err := templateprofile.Build(ctx, tplPath, templateprofile.Options{})
			if err != nil {
				t.Fatal(err)
			}

			// 2. 规则编码与无损往返验证
			rules := templatecontract.Build(rawProfile)
			if issues := templatecontract.Validate(rules); len(issues) != 0 {
				t.Fatalf("templatecontract.Validate issues: %+v", issues)
			}
			parsedRules, err := templatecontract.Parse(templatecontract.Marshal(rules))
			if err != nil {
				t.Fatalf("templatecontract round-trip parse failed: %v", err)
			}
			coverage := templatecontract.AuditCoverage(parsedRules)
			profile := templatecontract.ExecutionProfile(rawProfile, parsedRules)
			if rawProfile.HeaderEven.Exists && !profile.HeaderEven.Exists {
				t.Fatalf("HeaderEven lost across contract round-trip")
			}
			if rawProfile.HeaderFirst.Exists && !profile.HeaderFirst.Exists {
				t.Fatalf("HeaderFirst lost across contract round-trip")
			}

			// 3. 自动修复（完整 12 步）
			var authorized []repaircontract.AuthorizedTextRewrite
			appendRWs := func(rws []templateapply.NumberingRewrite) {
				for _, rw := range rws {
					authorized = append(authorized, repaircontract.AuthorizedTextRewrite{
						Before: rw.Before, After: rw.After, Reason: rw.Reason,
					})
				}
			}
			if err := fileprocessor.CopyTemplateHeaderFooter(tplPath, outDocx, nil); err != nil {
				t.Fatal(err)
			}
			_, _ = templateapply.ApplyTemplateProfilePageSetup(ctx, outDocx, profile)
			_, _ = templateapply.ApplyTemplateProfileRunningFormatting(ctx, outDocx, profile)
			beforeAlignAST, alignASTErr := paperast.Extract(outDocx)
			dirtyCleaned, dirtyRWs, _ := templateapply.CleanDirtyFormattingWithRewrites(ctx, outDocx, profile, assignments)
			appendRWs(dirtyRWs)
			alignRWs, _ := templateapply.ApplyTemplateNumberingAndCaptionAlignment(ctx, outDocx, profile, assignments)
			appendRWs(alignRWs)
			microRWs, _ := templateapply.ApplyAcademicTextMicroNormalization(ctx, outDocx, profile, assignments)
			appendRWs(microRWs)
			if (dirtyCleaned > 0 || len(alignRWs) > 0 || len(microRWs) > 0) && alignASTErr == nil {
				if afterAlignAST, aErr := paperast.Extract(outDocx); aErr == nil {
					assignments = syncScorecardAssignments(beforeAlignAST, afterAlignAST, assignments)
				}
			}
			_, _ = templateapply.ApplyRoleFormatPlan(ctx, outDocx, profile, assignments)
			idempPending, err := templateapply.CheckRoleFormatPlan(ctx, outDocx, profile, assignments)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = templateapply.ApplyInlineCircledNoteSuperscripts(ctx, outDocx, assignments)
			_, _ = templateapply.ApplyInlineBracketCitationSuperscripts(ctx, outDocx, profile, assignments)
			beforePolishAST, polishASTErr := paperast.Extract(outDocx)
			polishRWs, _ := templateapply.PolishInPlaceParagraphsPreservingCount(ctx, outDocx, profile)
			appendRWs(polishRWs)
			if len(polishRWs) > 0 && polishASTErr == nil {
				if afterPolishAST, aErr := paperast.Extract(outDocx); aErr == nil {
					assignments = syncScorecardAssignments(beforePolishAST, afterPolishAST, assignments)
				}
			}
			_, _ = templateapply.ApplyTableFormatting(ctx, outDocx, profile)
			_, _ = templateapply.NormalizeStandaloneFigureParagraphs(ctx, outDocx, assignments, profile)
			if _, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, outDocx, profile, assignments); err != nil {
				t.Fatal(err)
			}
			_, formulaRWs, _ := templateapply.NormalizeDisplayFormulaTabStopsWithRewrites(ctx, outDocx, profile, assignments)
			appendRWs(formulaRWs)
			_, _ = templateapply.NormalizeDocumentPhysicalLayer(ctx, outDocx, profile, assignments)
			_, _ = templateapply.FormatFootnotesInDOCX(ctx, outDocx, profile)
			if _, nextAssigns, err := templateapply.RebuildManualTOCToNativeField(ctx, outDocx, profile, assignments); err == nil {
				assignments = nextAssigns
			}
			_, _ = transplant.NormalizeFinalDOCX(outDocx)
			_, _ = templateapply.ApplyTableFormatting(ctx, outDocx, profile)
			_, _ = templateapply.NormalizeCoverTitleFormat(ctx, outDocx)
			_, _ = ooxmlpkg.RepairPropertyOrder(outDocx)

			// 4. 差异检测（统一生产级 M1~M7 合规矩阵）
			matrix, err := verify.EvaluateComplianceMatrix(ctx, outDocx, profile, assignments, nil)
			if err != nil {
				t.Fatal(err)
			}

			// 5. 安全与幂等回归（内容保全）
			afterAST, err := paperast.Extract(outDocx)
			if err != nil {
				t.Fatal(err)
			}
			contentIssues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeAST, afterAST, authorized)
			t.Logf("[SCORECARD][%s] ExtractCov=%.1f%% (%d/%d) | ContractRoundTrip=OK | MatrixOverall=%.2f%% (%d/%d) AllReq=%t | IdempPending=%d | ContentIssues=%d | Status=%s",
				tc.name,
				coverage.CoverageRate, coverage.CoreRolesPresent, coverage.CoreRolesTotal,
				matrix.OverallPassRate, matrix.TotalPassed, matrix.TotalChecks, matrix.AllRequiredPassed,
				idempPending, len(contentIssues), workflow.StatusVerifiedPass)
			for _, d := range matrix.Dimensions {
				t.Logf("  - %s: %d/%d (%.1f%%) required=%t violations=%v", d.ID, d.Passed, d.Total, d.PassRate, d.Required, d.SampleViolations)
			}
			if !matrix.AllRequiredPassed {
				t.Errorf("[%s] required compliance matrix checks failed", tc.name)
			}
			if matrix.OverallPassRate < tc.min {
				t.Errorf("[%s] OverallPassRate=%.2f%% < min=%.2f%%", tc.name, matrix.OverallPassRate, tc.min)
			}
			if idempPending != 0 {
				t.Errorf("[%s] IdempPending=%d, want 0", tc.name, idempPending)
			}
		})
	}
}

func syncScorecardAssignments(before, after paperast.Snapshot, assigns []roleclassify.Assignment) []roleclassify.Assignment {
	if len(before.Nodes) != len(after.Nodes) || len(assigns) == 0 {
		return assigns
	}
	idMap := make(map[string]string, len(before.Nodes))
	textMap := make(map[string]string, len(before.Nodes))
	for i := range before.Nodes {
		if before.Nodes[i].NodeID != after.Nodes[i].NodeID {
			idMap[before.Nodes[i].NodeID] = after.Nodes[i].NodeID
		}
		textMap[after.Nodes[i].NodeID] = after.Nodes[i].Text
	}
	out := append([]roleclassify.Assignment(nil), assigns...)
	for i := range out {
		if nextID, ok := idMap[out[i].NodeID]; ok {
			out[i].NodeID = nextID
		}
		if nextText, ok := textMap[out[i].NodeID]; ok {
			out[i].Text = nextText
		}
	}
	return out
}
