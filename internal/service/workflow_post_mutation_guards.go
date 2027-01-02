package service

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

type visualRepairGuardResult struct {
	Applied        int
	Accepted       bool
	RolledBack     bool
	RollbackReason string
	Assignments    []roleclassify.Assignment
	RoleFormatPlan []templateapply.FormatPlanItem
}

func countMainDocumentParagraphs(nodes []paperast.Node) int {
	count := 0
	for _, n := range nodes {
		if n.NodeType == "paragraph" && (n.SourcePart == "" || n.SourcePart == "word/document.xml") {
			count++
		}
	}
	return count
}

// applyVisualRepairsWithGuards 执行 Python 视觉修复并完成完整防回归闭环：
//  0. 修复前留存字节备份、AST 与 OOXML 结构快照；
//  1. 应用修复后立刻校验结构保全与主文档段落数（任一变化立即回滚），并对齐 roleAssignments；
//  2. 在有 profile 与 roleAssignments 时，用模板规则重压并用 CheckRoleFormatPlan 确认幂等；
//  3. 运行逐节点 ValidateRoleFormatPlan；不幂等或存在任何属性偏差时回滚到备份并记录告警。
func applyVisualRepairsWithGuards(
	ctx context.Context,
	outputPath string,
	profile *templateprofile.Profile,
	roleAssignments []roleclassify.Assignment,
	repairs []map[string]interface{},
	applyFn func(path string, repairs []map[string]interface{}) (int, error),
) (visualRepairGuardResult, error) {
	out := visualRepairGuardResult{
		Assignments: roleAssignments,
	}
	if len(repairs) == 0 || applyFn == nil {
		return out, nil
	}

	// 步骤 0：留存修复前备份、AST 与结构快照
	backupBytes, err := os.ReadFile(outputPath)
	if err != nil {
		return out, fmt.Errorf("backup before visual repair: %w", err)
	}
	beforeAST, beforeASTErr := paperast.Extract(outputPath)
	beforeStruct, beforeStructErr := repaircontract.CaptureStructure(outputPath)
	if beforeStructErr != nil {
		out.Accepted = false
		out.RolledBack = true
		out.RollbackReason = fmt.Sprintf("视觉修复前结构基线快照失败，已保守跳过: %v", beforeStructErr)
		return out, nil
	}
	if beforeASTErr != nil {
		out.Accepted = false
		out.RolledBack = true
		out.RollbackReason = fmt.Sprintf("视觉修复前AST基线快照失败，已保守跳过: %v", beforeASTErr)
		return out, nil
	}

	rollback := func(reason string) visualRepairGuardResult {
		if writeErr := os.WriteFile(outputPath, backupBytes, 0600); writeErr != nil {
			log.Printf("[PYTHON_VISUAL] CRITICAL rollback failed path=%s reason=%s err=%v", outputPath, reason, writeErr)
		}
		out.Accepted = false
		out.RolledBack = true
		out.RollbackReason = reason
		out.Assignments = roleAssignments
		return out
	}

	applied, repairErr := applyFn(outputPath, repairs)
	out.Applied = applied
	if repairErr != nil {
		return rollback(fmt.Sprintf("视觉修复执行失败: %v", repairErr)), repairErr
	}
	if applied <= 0 {
		return out, nil
	}

	// 步骤 1a：OOXML 结构保全校验（前置已确保基线存在，fail-closed）
	afterStruct, afterStructErr := repaircontract.CaptureStructure(outputPath)
	if afterStructErr != nil {
		return rollback(fmt.Sprintf("结构快照重提失败: %v", afterStructErr)), nil
	}
	if structIssues := repaircontract.ValidateStructurePreserved(beforeStruct, afterStruct); len(structIssues) > 0 {
		return rollback(fmt.Sprintf("视觉修复破坏OOXML结构: %s", structIssues[0].Message)), nil
	}

	// 步骤 1b：主文档段落数与 roleAssignments 对齐（前置已确保基线存在，fail-closed）
	afterAST, afterASTErr := paperast.Extract(outputPath)
	if afterASTErr != nil {
		return rollback(fmt.Sprintf("AST重提失败: %v", afterASTErr)), nil
	}
	beforeCount := countMainDocumentParagraphs(beforeAST.Nodes)
	afterCount := countMainDocumentParagraphs(afterAST.Nodes)
	if beforeCount != afterCount {
		return rollback(fmt.Sprintf("视觉修复改变主文档段落数: before=%d after=%d", beforeCount, afterCount)), nil
	}
	synced := syncRoleAssignmentsAcrossInPlaceTextRewrite(beforeAST, afterAST, roleAssignments)

	// 步骤 2 & 3：模板规则重压 + 幂等复检 + 逐节点角色格式校验
	if len(synced) > 0 && profile != nil {
		if _, applyErr := templateapply.ApplyRoleFormatPlan(ctx, outputPath, profile, synced); applyErr != nil {
			return rollback(fmt.Sprintf("视觉修复后模板重压失败: %v", applyErr)), nil
		}
		pending, checkErr := templateapply.CheckRoleFormatPlan(ctx, outputPath, profile, synced)
		if checkErr != nil {
			return rollback(fmt.Sprintf("视觉修复后幂等复检失败: %v", checkErr)), nil
		}
		if pending != 0 {
			return rollback(fmt.Sprintf("视觉修复后模板格式不幂等: pending=%d", pending)), nil
		}
		formatIssues, validateErr := templateapply.ValidateRoleFormatPlan(ctx, outputPath, profile, synced)
		if validateErr != nil {
			return rollback(fmt.Sprintf("视觉修复后角色格式校验失败: %v", validateErr)), nil
		}
		if len(formatIssues) > 0 {
			first := formatIssues[0]
			return rollback(fmt.Sprintf("视觉修复破坏模板角色格式(%d项): node=%s %s expected=%s actual=%s",
				len(formatIssues), first.NodeID, first.Property, first.Expected, first.Actual)), nil
		}
		out.RoleFormatPlan = templateapply.BuildRoleFormatPlan(profile, synced)
	}

	out.Accepted = true
	out.Assignments = synced
	return out, nil
}

type postMutationGuardInput struct {
	OutputPath                 string
	Profile                    *templateprofile.Profile
	Contract                   repaircontract.Contract
	Ledger                     *repaircontract.MutationLedger
	RoleAssignments            []roleclassify.Assignment
	PreStruct                  repaircontract.StructureSnapshot
	PreStructErr               error
	PreAST                     paperast.Snapshot
	PreASTErr                  error
	MergedTables               bool
	RebuiltNativeTOC           bool
	RefreshedTOCPageCache      bool
	RemovedContinuationHeaders []string
	TOCNumberRepairs           []paperast.TOCNumberRepair
	TOCTitleRepairs            []paperast.TOCTitleRepair
	TCSourceRepairs            []paperast.TCNumberRepair
	AuthorizedTextRewrites     []repaircontract.AuthorizedTextRewrite
}

func isTOCRole(role string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(role)), "toc")
}

func filterSnapshotNodes(snap paperast.Snapshot, skipTOC bool, skipTables bool, removedContinuationHeaders []string) paperast.Snapshot {
	var contCounts map[string]int
	if len(removedContinuationHeaders) > 0 {
		contCounts = make(map[string]int, len(removedContinuationHeaders))
		for _, h := range removedContinuationHeaders {
			norm := strings.Join(strings.Fields(h), "")
			if norm != "" {
				contCounts[norm]++
			}
		}
	}
	filtered := snap
	filtered.Nodes = make([]paperast.Node, 0, len(snap.Nodes))
	for _, n := range snap.Nodes {
		if skipTOC && isTOCRole(n.SemanticRole) {
			continue
		}
		if skipTables && (n.NodeType == "table" || n.NodeType == "table_cell_paragraph") {
			continue
		}
		if len(contCounts) > 0 && n.NodeType == "paragraph" {
			norm := strings.Join(strings.Fields(n.Text), "")
			if contCounts[norm] > 0 {
				contCounts[norm]--
				continue
			}
		}
		filtered.Nodes = append(filtered.Nodes, n)
	}
	return filtered
}

func validateMergedTableTokensPreserved(beforeNodes, afterNodes []paperast.Node) []string {
	nodeType := "table"
	for _, n := range beforeNodes {
		if n.NodeType == "table_cell_paragraph" {
			nodeType = "table_cell_paragraph"
			break
		}
	}
	var afterCombined strings.Builder
	for _, n := range afterNodes {
		if n.NodeType != nodeType {
			continue
		}
		afterCombined.WriteString(strings.Join(strings.Fields(n.Text), ""))
		afterCombined.WriteByte('\n')
	}
	afterAll := afterCombined.String()
	seenMissing := make(map[string]bool)
	var missing []string
	for _, n := range beforeNodes {
		if n.NodeType != nodeType {
			continue
		}
		for _, tok := range strings.Fields(n.Text) {
			if tok != "" && !strings.Contains(afterAll, tok) && !seenMissing[tok] {
				seenMissing[tok] = true
				missing = append(missing, tok)
			}
		}
	}
	return missing
}

// verifyFinalPostMutationDeliverable 在后置展示层/目录/封面/分页/渲染门禁全部写文件结束后，
// 统一执行终态三重校验：逐节点角色格式校验、OOXML 结构保全校验、可见内容保全校验。
func verifyFinalPostMutationDeliverable(
	ctx context.Context,
	in postMutationGuardInput,
	result *workflow.RunResult,
) {
	if result == nil {
		return
	}
	mergedTables := in.MergedTables
	rebuiltNativeTOC := in.RebuiltNativeTOC
	refreshedTOCPageCache := in.RefreshedTOCPageCache
	removedContHeaders := in.RemovedContinuationHeaders
	authTextRewrites := in.AuthorizedTextRewrites
	structAdj := repaircontract.PostMutationStructureAdjustments{
		RebuiltNativeTOC: in.RebuiltNativeTOC,
		TOCNumberRepairs: in.TOCNumberRepairs,
		TOCTitleRepairs:  in.TOCTitleRepairs,
		TCSourceRepairs:  in.TCSourceRepairs,
	}
	if in.Ledger != nil {
		mergedTables = mergedTables || in.Ledger.MergedTables
		rebuiltNativeTOC = rebuiltNativeTOC || in.Ledger.RebuiltNativeTOC
		refreshedTOCPageCache = refreshedTOCPageCache || in.Ledger.RefreshedTOCPageCache
		if len(removedContHeaders) == 0 {
			removedContHeaders = in.Ledger.RemovedContinuationHeaders
		}
		if len(authTextRewrites) == 0 {
			authTextRewrites = in.Ledger.AuthorizedTextRewrites
		}
		structAdj = in.Ledger.StructureAdjustments()
	}
	downgradeReview := func() {
		result.Status = workflow.StatusManualReview
		result.VerifyResult.Passed = false
		result.VerifyResult.ComplianceStatus = "review_required"
	}

	// 1. 终态逐节点角色格式校验
	if len(in.RoleAssignments) > 0 && in.Profile != nil {
		issues, err := templateapply.ValidateRoleFormatPlan(ctx, in.OutputPath, in.Profile, in.RoleAssignments)
		if err != nil {
			result.VerifyResult.RepairableIssues = append(result.VerifyResult.RepairableIssues, verify.Issue{
				Kind: "post_mutation_role_format_error", Severity: "error",
				Message: fmt.Sprintf("final post-mutation role validation failed: %v", err), Target: in.OutputPath,
			})
			downgradeReview()
		} else if len(issues) > 0 {
			result.VerifyResult.RepairableIssues = append(result.VerifyResult.RepairableIssues, verify.Issue{
				Kind: "post_mutation_role_format", Severity: "error",
				Message: fmt.Sprintf("%d role properties or identities failed after post-mutation passes", len(issues)), Target: in.OutputPath,
			})
			downgradeReview()
			result.VerifyResult.ComplianceReason = "one or more role format properties did not survive final post-mutation passes"
		}
	}

	// 2. 终态 OOXML 结构保全校验（基线缺失 fail-closed）
	if in.PreStructErr != nil {
		result.VerifyResult.FatalIssues = append(result.VerifyResult.FatalIssues, verify.Issue{
			Kind: "post_mutation_structure_guard", Severity: "fatal",
			Message: fmt.Sprintf("pre-mutation structure snapshot unavailable: %v", in.PreStructErr), Target: in.OutputPath,
		})
		downgradeReview()
		result.VerifyResult.ComplianceReason = "pre-mutation structure snapshot unavailable for final guard"
	} else {
		finalStruct, err := repaircontract.CaptureStructure(in.OutputPath)
		if err != nil {
			result.VerifyResult.FatalIssues = append(result.VerifyResult.FatalIssues, verify.Issue{
				Kind: "post_mutation_structure_guard", Severity: "fatal",
				Message: fmt.Sprintf("capture final structure snapshot failed: %v", err), Target: in.OutputPath,
			})
			downgradeReview()
		} else {
			adjustedPreStruct := repaircontract.AdjustStructureSnapshotForPostMutations(in.PreStruct, structAdj)
			structIssues := repaircontract.ValidateStructurePreserved(adjustedPreStruct, finalStruct)
			var blocking []repaircontract.ValidationIssue
			for _, iss := range structIssues {
				// 合并手工续表会改变单表拓扑与整表哈希，但单元格内容仍由下方词素保全校验兜底；
				// 其余全部结构对象（书签/超链接/公式/图片/脚注/尾注/批注/修订/受保护部件/节数）仍 100% 强制校验。
				if mergedTables && (iss.Kind == "structure_table_topology" || iss.Kind == "structure_table_content") {
					continue
				}
				blocking = append(blocking, iss)
			}
			if len(blocking) > 0 {
				for _, iss := range blocking {
					result.VerifyResult.FatalIssues = append(result.VerifyResult.FatalIssues, verify.Issue{
						Kind: "post_mutation_structure_guard", Severity: "fatal",
						Message: iss.Message, Target: in.OutputPath,
					})
				}
				downgradeReview()
				result.VerifyResult.ComplianceReason = "final post-mutation pass violated OOXML structure preservation"
			}
		}
	}

	// 3. 终态可见内容保全校验（基线缺失 fail-closed）
	if in.Contract.Blocks("visible_content_rewrite") {
		if in.PreASTErr != nil {
			result.VerifyResult.FatalIssues = append(result.VerifyResult.FatalIssues, verify.Issue{
				Kind: "post_mutation_content_guard", Severity: "fatal",
				Message: fmt.Sprintf("pre-mutation AST snapshot unavailable: %v", in.PreASTErr), Target: in.OutputPath,
			})
			downgradeReview()
			result.VerifyResult.ComplianceReason = "pre-mutation AST snapshot unavailable for final content guard"
		} else {
			finalAST, err := paperast.Extract(in.OutputPath)
			if err != nil {
				result.VerifyResult.FatalIssues = append(result.VerifyResult.FatalIssues, verify.Issue{
					Kind: "post_mutation_content_guard", Severity: "fatal",
					Message: fmt.Sprintf("extract final AST for content preservation failed: %v", err), Target: in.OutputPath,
				})
				downgradeReview()
			} else {
				skipTOC := rebuiltNativeTOC || refreshedTOCPageCache
				beforeSnap := filterSnapshotNodes(in.PreAST, skipTOC, mergedTables, removedContHeaders)
				afterSnap := filterSnapshotNodes(finalAST, skipTOC, mergedTables, nil)
				contentIssues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeSnap, afterSnap, authTextRewrites)
				if mergedTables {
					if missingTokens := validateMergedTableTokensPreserved(in.PreAST.Nodes, finalAST.Nodes); len(missingTokens) > 0 {
						contentIssues = append(contentIssues, repaircontract.ValidationIssue{
							Kind:    "merged_table_content_loss",
							Message: fmt.Sprintf("merged table lost cell content token(s): %s", strings.Join(missingTokens, ", ")),
						})
					}
				}
				if len(contentIssues) > 0 {
					for _, iss := range contentIssues {
						result.VerifyResult.FatalIssues = append(result.VerifyResult.FatalIssues, verify.Issue{
							Kind: "post_mutation_content_guard", Severity: "fatal",
							Message: iss.Message, Target: in.OutputPath,
						})
					}
					downgradeReview()
					result.VerifyResult.ComplianceReason = "final post-mutation pass violated visible content preservation"
				}
			}
		}
	}

	fileprocessor.FormatLogPrintf(ctx, "后置修改终态三重校验完成：通过门禁=%t；状态=%s", result.VerifyResult.Passed, result.Status)
}
