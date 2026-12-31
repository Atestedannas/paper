package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

type multiSchoolCase struct {
	Code string
	Name string
	Rel  string
}

var allWorkspaceSchoolBenchmarks = []multiSchoolCase{
	{"CQIE", "重庆工程学院(双范本+批注)", "uploads/cq/template.docx"},
	{"CQRWST", "重庆人文科技学院(2026范例)", "uploads/template.docx"},
	{"HEBTU", "河北师范大学(规范+内嵌范本)", "uploads/local_e2e_hebtu_20261030/hebtu-template.docx"},
	{"USTC", "中国科学技术大学(学位模板)", "uploads/local_e2e_ustc_20261030/ustc-template.docx"},
	{"CAU", "中国农业大学(本科模板)", "output/official-schools-20261007/cau-template.docx"},
	{"CCZU_SCI", "常州大学(理工规范+完整示例)", "output/official-schools-20261007/cczu-science.docx"},
	{"CCZU_HUM", "常州大学(经管文法规范+示例)", "output/official-schools-20261007/cczu-humanities.docx"},
	{"XJAU", "新疆农业大学(规范+模板)", "output/official-schools-20261007/xjau-template.docx"},
	{"NUAA", "南京航空航天大学(官方模板)", "output/official-schools-batch2-20261007/nuaa-template.docx"},
	{"ZJU", "浙江大学(官方模板)", "output/official-schools-batch2-20261007/zju-template.docx"},
	{"HGNU", "黄冈师范学院(2025参考)", "output/official-schools-batch3-20261008/hgnu-template.docx"},
	{"CQWU", "重庆文理学院(电气2024)", "output/official-templates-20260929/cqwu-electrical-2024.docx"},
	{"SICNU", "四川师范大学(2026模板)", "output/official-templates-20260929/sicnu-self-study-2026.docx"},
	{"NANKAI", "南开大学(生科院本科模板)", "output/public-theses-20261001/nankai-template.docx"},
	{"SEU", "东南大学(2025含AI说明参考模板)", "output/university-review-20261012/东南大学/作者公开原件/（含AI说明表）东南大学本科毕业设计（论文）参考模板（2025年3月修订）.docx"},
	{"JXUFE", "江西财经大学(硕士写作规范)", "output/university-review-20261012/江西财经大学/转换副本/硕士学位论文写作规范.docx"},
	{"SDU_REQ", "山东大学(2020写作要求+示例)", "output/accuracy-20261004/sdu-examples-2020.docx"},
	{"SDU_EX", "山东大学(风电规范示例论文)", "output/accuracy-20261004/sdu-windpower-example-2.docx"},
}

type schoolBenchmarkReport struct {
	Code                  string            `json:"code"`
	Name                  string            `json:"name"`
	Error                 string            `json:"error,omitempty"`
	ContentPreserved      bool              `json:"content_preserved"`
	PageSetupMatched      bool              `json:"page_setup_matched"`
	OldCQHeaderResidual   bool              `json:"old_cq_header_residual"`
	ExtractedCoreRoles    int               `json:"extracted_core_roles"`
	MissingCoreRoles      []string          `json:"missing_core_roles,omitempty"`
	RolePlanNodePass      int               `json:"role_plan_node_pass"`
	RolePlanNodeTotal     int               `json:"role_plan_node_total"`
	RolePlanPassRate      float64           `json:"role_plan_pass_rate"`
	ExemplarAtomMatches   int               `json:"exemplar_atom_matches"`
	ExemplarAtomTotal     int               `json:"exemplar_atom_total"`
	ExemplarAtomMatchRate float64           `json:"exemplar_atom_match_rate"`
	TopMismatches         []string          `json:"top_mismatches,omitempty"`
	ExtractedSummary      map[string]string `json:"extracted_summary,omitempty"`
}

func TestLuThesisAcrossAllUniversityTemplatesDiagnostic(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow multi-school benchmark diagnostic test in -short mode")
	}
	repoRoot := filepath.Join("..", "..")
	luSrc := filepath.Join(repoRoot, "uploads", "cq", "19软工9半卢堰鑫.docx")
	if _, err := os.Stat(luSrc); err != nil {
		t.Skipf("Lu thesis unavailable: %v", err)
	}
	luBytes, err := os.ReadFile(luSrc)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	beforeAST, err := paperast.Extract(luSrc)
	if err != nil {
		t.Fatalf("Extract(luSrc) error = %v", err)
	}
	baseAssignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))

	coreRoles := []string{"abstract_body", "heading_1", "heading_2", "heading_3", "body", "table_caption", "figure_caption", "references"}
	var reports []schoolBenchmarkReport

	for _, sc := range allWorkspaceSchoolBenchmarks {
		tplPath := filepath.Join(repoRoot, filepath.FromSlash(sc.Rel))
		if _, statErr := os.Stat(tplPath); statErr != nil {
			t.Logf("[SKIP] %s not found at %s", sc.Code, tplPath)
			continue
		}

		rep := runSingleSchoolComparison(t, ctx, sc, tplPath, luBytes, beforeAST, baseAssignments, coreRoles)
		reports = append(reports, rep)
		t.Logf("[%s] %s | ContentOK=%v PageOK=%v OldHdrLeak=%v | CoreRoles=%d/%d (missing=%v) | RolePlan=%d/%d (%.2f%%) | ExemplarAtomMatch=%d/%d (%.2f%%) | Diffs=%v",
			rep.Code, rep.Name, rep.ContentPreserved, rep.PageSetupMatched, rep.OldCQHeaderResidual,
			rep.ExtractedCoreRoles, len(coreRoles), rep.MissingCoreRoles,
			rep.RolePlanNodePass, rep.RolePlanNodeTotal, rep.RolePlanPassRate,
			rep.ExemplarAtomMatches, rep.ExemplarAtomTotal, rep.ExemplarAtomMatchRate,
			rep.TopMismatches,
		)
	}

	if dumpPath := os.Getenv("MULTISCHOOL_DIAG_JSON"); dumpPath != "" {
		raw, _ := json.MarshalIndent(reports, "", "  ")
		_ = os.WriteFile(dumpPath, raw, 0o644)
	}

	for _, rep := range reports {
		if rep.Error != "" {
			t.Errorf("[%s] pipeline error: %s", rep.Code, rep.Error)
		}
		if !rep.ContentPreserved {
			t.Errorf("[%s] content not preserved: diffs=%v", rep.Code, rep.TopMismatches)
		}
		if !rep.PageSetupMatched {
			t.Errorf("[%s] page setup mismatch", rep.Code)
		}
		if rep.OldCQHeaderResidual {
			t.Errorf("[%s] residual CQ header leaked into target school output", rep.Code)
		}
		if rep.RolePlanPassRate < 95.0 {
			t.Errorf("[%s] RolePlan pass rate %.2f%% < 95%% (diffs=%v)", rep.Code, rep.RolePlanPassRate, rep.TopMismatches)
		}
		if rep.ExemplarAtomMatchRate < 95.0 {
			t.Errorf("[%s] ExemplarAtomMatchRate %.2f%% < 95%% (diffs=%v)", rep.Code, rep.ExemplarAtomMatchRate, rep.TopMismatches)
		}
	}
}

func runSingleSchoolComparison(
	t *testing.T,
	ctx context.Context,
	sc multiSchoolCase,
	tplPath string,
	luBytes []byte,
	beforeAST paperast.Snapshot,
	baseAssignments []roleclassify.Assignment,
	coreRoles []string,
) schoolBenchmarkReport {
	t.Helper()
	rep := schoolBenchmarkReport{
		Code:             sc.Code,
		Name:             sc.Name,
		ExtractedSummary: map[string]string{},
	}

	outDocx := filepath.Join(t.TempDir(), sc.Code+"_lu.docx")
	if err := os.WriteFile(outDocx, luBytes, 0o644); err != nil {
		rep.Error = err.Error()
		return rep
	}

	// 1. 提取目标高校模板 Profile
	profile, err := templateprofile.Build(ctx, tplPath, templateprofile.Options{})
	if err != nil {
		rep.Error = "Build profile: " + err.Error()
		return rep
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)

	for _, r := range coreRoles {
		sr, ok := profile.Styles[r]
		if ok && (sr.FontEastAsia != "" || sr.FontSizeHalfPt != "" || sr.Line != "") {
			rep.ExtractedCoreRoles++
			rep.ExtractedSummary[r] = fmt.Sprintf("EA=%s ASCII=%s sz=%s bold=%v(set=%v) align=%s line=%s(%s) ind=%s",
				sr.FontEastAsia, sr.FontASCII, sr.FontSizeHalfPt, sr.Bold, sr.BoldSet, sr.Alignment, sr.Line, sr.LineRule, sr.FirstLineChars)
		} else {
			rep.MissingCoreRoles = append(rep.MissingCoreRoles, r)
		}
	}

	// 2. 执行完整格式化流水线
	assignments := append([]roleclassify.Assignment(nil), baseAssignments...)
	if err := fileprocessor.CopyTemplateHeaderFooter(tplPath, outDocx, nil); err != nil {
		rep.Error = "CopyTemplateHeaderFooter: " + err.Error()
		return rep
	}
	if _, err := templateapply.ApplyTemplateProfilePageSetup(ctx, outDocx, profile); err != nil {
		rep.Error = "ApplyPageSetup: " + err.Error()
		return rep
	}
	if _, err := templateapply.ApplyTemplateProfileRunningFormatting(ctx, outDocx, profile); err != nil {
		rep.Error = "ApplyRunningFormatting: " + err.Error()
		return rep
	}
	cleanPrevAST := beforeAST
	if dirtyChanged, err := templateapply.CleanDirtyFormatting(ctx, outDocx, profile, assignments); err != nil {
		rep.Error = "CleanDirtyFormatting: " + err.Error()
		return rep
	} else if dirtyChanged > 0 {
		if afterDirtyAST, aErr := paperast.Extract(outDocx); aErr == nil {
			assignments = syncRoleAssignmentsAcrossInPlaceTextRewrite(cleanPrevAST, afterDirtyAST, assignments)
			cleanPrevAST = afterDirtyAST
		}
	}
	rewrites, err := templateapply.ApplyTemplateNumberingAndCaptionAlignment(ctx, outDocx, profile, assignments)
	if err != nil {
		rep.Error = "AlignNumbering: " + err.Error()
		return rep
	}
	if len(rewrites) > 0 {
		if afterNumAST, aErr := paperast.Extract(outDocx); aErr == nil {
			assignments = syncRoleAssignmentsAcrossInPlaceTextRewrite(cleanPrevAST, afterNumAST, assignments)
		}
	}
	assignments, _, err = repairWorkflowNumberedMath(ctx, outDocx, assignments)
	if err != nil {
		rep.Error = "repairNumberedMath: " + err.Error()
		return rep
	}
	if _, err := templateapply.ApplyRoleFormatPlan(ctx, outDocx, profile, assignments); err != nil {
		rep.Error = "ApplyRoleFormatPlan: " + err.Error()
		return rep
	}
	if _, err := templateapply.ApplyTableFormatting(ctx, outDocx, profile); err != nil {
		rep.Error = "ApplyTableFormatting: " + err.Error()
		return rep
	}
	if _, err := templateapply.ApplyMultiSectionHeaderFooterAndPageNumbering(ctx, outDocx, profile, assignments); err != nil {
		rep.Error = "ApplyMultiSectionHF: " + err.Error()
		return rep
	}
	_, assignments, err = templateapply.RebuildManualTOCToNativeField(ctx, outDocx, profile, assignments)
	if err != nil {
		rep.Error = "RebuildTOC: " + err.Error()
		return rep
	}

	// 3. 内容保全核验
	var authRewrites []repaircontract.AuthorizedTextRewrite
	for _, rw := range rewrites {
		authRewrites = append(authRewrites, repaircontract.AuthorizedTextRewrite{Before: rw.Before, After: rw.After, Reason: rw.Reason})
	}
	afterAST, err := paperast.Extract(outDocx)
	if err != nil {
		rep.Error = "Extract afterAST: " + err.Error()
		return rep
	}
	contentIssues := repaircontract.ValidateVisibleContentPreservedWithAuthorizedRewrites(beforeAST, afterAST, authRewrites)
	rep.ContentPreserved = len(contentIssues) == 0
	if !rep.ContentPreserved && len(contentIssues) > 0 {
		rep.TopMismatches = append(rep.TopMismatches, "content_issue:"+contentIssues[0].Message)
	}

	// 4. 页面几何与旧重庆工程学院页眉残留检查
	outPkg, err := ooxmlpkg.Open(outDocx)
	if err == nil {
		if docRaw, ok := outPkg.Get("word/document.xml"); ok {
			docStr := string(docRaw)
			if profile.PageSetup.MarginLeftTwips != "" {
				rep.PageSetupMatched = strings.Contains(docStr, `w:left="`+profile.PageSetup.MarginLeftTwips+`"`) &&
					strings.Contains(docStr, `w:top="`+profile.PageSetup.MarginTopTwips+`"`)
			} else {
				rep.PageSetupMatched = true
			}
		}
		if sc.Code != "CQIE" {
			if slots, slotErr := templateprofile.ReadHeaderFooterSlots(outDocx); slotErr == nil {
				for _, s := range slots {
					if s.Kind == "header" && strings.Contains(s.Rule.Text, "重庆工程学院") {
						rep.OldCQHeaderResidual = true
					}
				}
			}
			for _, part := range outPkg.Names() {
				if strings.HasPrefix(part, "word/header") && strings.HasSuffix(part, ".xml") {
					if hdrBytes, ok := outPkg.Get(part); ok && strings.Contains(string(hdrBytes), "重庆工程学院") {
						rep.OldCQHeaderResidual = true
					}
				}
			}
		}
	}

	// 5. RoleFormatPlan 节点级合规统计
	roleIssues, err := templateapply.ValidateRoleFormatPlan(ctx, outDocx, profile, assignments)
	failedByNode := map[string][]string{}
		if err == nil {
			debugDiffs := os.Getenv("MULTISCHOOL_DEBUG_DIFFS") == "1"
			assignByID := map[string]roleclassify.Assignment{}
			planByID := map[string]templateapply.FormatPlanItem{}
			if debugDiffs {
				for _, a := range assignments {
					assignByID[strings.ToUpper(a.NodeID)] = a
				}
				for _, item := range templateapply.BuildRoleFormatPlan(profile, assignments) {
					planByID[strings.ToUpper(item.NodeID)] = item
				}
			}
			for _, iss := range roleIssues {
				key := strings.ToUpper(iss.NodeID)
				failedByNode[key] = append(failedByNode[key], fmt.Sprintf("%s(%s:want=%s,got=%s)", iss.Role, iss.Property, iss.Expected, iss.Actual))
				if debugDiffs {
					a := assignByID[key]
					it := planByID[key]
					rawSnippet := ""
					if outPkg != nil {
						if docRaw, ok := outPkg.Get("word/document.xml"); ok {
							docXML := string(docRaw)
							paraID := strings.TrimPrefix(strings.ToUpper(iss.NodeID), "P:")
							for _, n := range paperast.ExtractDocumentXML(docXML).Nodes {
								if strings.EqualFold(n.NodeID, iss.NodeID) {
									rawSnippet = n.Text
									break
								}
							}
							if paraID != "" {
								idx := strings.Index(strings.ToUpper(docXML), `W14:PARAID="`+paraID+`"`)
								if idx >= 0 {
									start := strings.LastIndex(docXML[:idx], "<w:p")
									end := strings.Index(docXML[idx:], "</w:p>")
									if start >= 0 && end >= 0 {
										frag := docXML[start : idx+end+len("</w:p>")]
										if len(frag) > 800 {
											frag = frag[:800]
										}
										rawSnippet = rawSnippet + " | XML=" + frag
									}
								}
							}
						}
					}
					t.Logf("[DEBUG_DIFF][%s] node=%s role=%s prop=%s want=%q got=%q reviewReason=%q preserveRun=%t xml=%s",
						sc.Code, iss.NodeID, iss.Role, iss.Property, iss.Expected, iss.Actual, a.ReviewReason, it.PreserveRunSemantics, rawSnippet)
				}
			}
		}
	mismatchCounts := map[string]int{}
	for _, a := range assignments {
		if a.Role == "" || a.Role == "unknown" || a.Role == "cover" || strings.Contains(a.Role, "declaration") {
			continue
		}
		rep.RolePlanNodeTotal++
		if fails, bad := failedByNode[strings.ToUpper(a.NodeID)]; !bad {
			rep.RolePlanNodePass++
		} else {
			for _, f := range fails {
				mismatchCounts[f]++
			}
		}
	}
	if rep.RolePlanNodeTotal > 0 {
		rep.RolePlanPassRate = float64(rep.RolePlanNodePass) * 100.0 / float64(rep.RolePlanNodeTotal)
	}

	// 6. 独立外部裁判：将输出文档各角色的实际生效样式与模板 Profile 期望属性逐原子对比
	outStyles, resolveErr := templateprofile.ResolveDocumentEffectiveStyles(outDocx)
	if resolveErr == nil {
		atomPass, atomTot, atomDiffs := compareOutputAgainstTemplateAtoms(outDocx, outStyles, assignments, profile)
		rep.ExemplarAtomMatches = atomPass
		rep.ExemplarAtomTotal = atomTot
		if atomTot > 0 {
			rep.ExemplarAtomMatchRate = float64(atomPass) * 100.0 / float64(atomTot)
		}
		for k, c := range atomDiffs {
			mismatchCounts["atom:"+k] += c
		}
	}

	type kv struct {
		k string
		v int
	}
	var sorted []kv
	for k, v := range mismatchCounts {
		sorted = append(sorted, kv{k, v})
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].v != sorted[j].v {
			return sorted[i].v > sorted[j].v
		}
		return sorted[i].k < sorted[j].k
	})
	for i := 0; i < len(sorted) && i < 6; i++ {
		rep.TopMismatches = append(rep.TopMismatches, fmt.Sprintf("%s×%d", sorted[i].k, sorted[i].v))
	}
	return rep
}

func compareOutputAgainstTemplateAtoms(
	outDocx string,
	outStyles map[int]templateprofile.StyleRule,
	assignments []roleclassify.Assignment,
	profile *templateprofile.Profile,
) (int, int, map[string]int) {
	diffs := map[string]int{}
	pkg, err := ooxmlpkg.Open(outDocx)
	if err != nil {
		return 0, 0, diffs
	}
	docBytes, ok := pkg.Get("word/document.xml")
	if !ok {
		return 0, 0, diffs
	}
	// 建立 NodeID -> 顶层 body 元素索引映射（兼容原生 w14:paraId 与无 paraId 合成哈希 ID）
	docStr := string(docBytes)
	paraIdxByID := map[string]int{}
	for _, n := range paperast.ExtractDocumentXML(docStr).Nodes {
		if n.NodeType != "paragraph" {
			continue
		}
		paraIdxByID[strings.ToUpper(n.NodeID)] = n.Index
	}

	plan := templateapply.BuildRoleFormatPlan(profile, assignments)
	planByNode := map[string]templateapply.FormatPlanItem{}
	for _, item := range plan {
		planByNode[strings.ToUpper(item.NodeID)] = item
	}

	pass, total := 0, 0
	checkProp := func(role, prop, want, got string) {
		if want == "" {
			return
		}
		total++
		if strings.EqualFold(strings.TrimSpace(want), strings.TrimSpace(got)) {
			pass++
		} else {
			diffs[fmt.Sprintf("%s.%s(want=%s,got=%s)", role, prop, want, got)]++
		}
	}

	for _, a := range assignments {
		item, hasPlan := planByNode[strings.ToUpper(a.NodeID)]
		if !hasPlan || !item.Apply || (!a.Trusted && a.Confidence < 0.85 && !item.PreserveRunSemantics) {
			continue
		}
		if a.Role == "" || a.Role == "unknown" || a.Role == "cover" || strings.Contains(a.Role, "declaration") || a.Role == "abstract_en" ||
			a.ReviewReason == "translation_contract_missing_preserve_original" {
			continue
		}
		ruleKey := item.RuleKey
		if ruleKey == "" {
			ruleKey = a.Role
		}
		wantRule, exists := templateapply.RoleStyleRequirement(profile, a.Role, ruleKey)
		if !exists && ruleKey != "toc_title_en" && !strings.HasPrefix(ruleKey, "toc_entry_") {
			wantRule, exists = profile.Styles[a.Role]
		}
		if !exists {
			continue
		}
		if item.ParagraphOnly {
			wantRule = templateprofile.FormulaParagraphStyle(wantRule)
		}
		execWant, _ := templateprofile.ExecutableStyle(wantRule)
		idx, found := paraIdxByID[strings.ToUpper(a.NodeID)]
		if !found {
			continue
		}
		gotRule, exists := outStyles[idx]
		if !exists {
			continue
		}
		if gotRule.FontEastAsia != "" && !item.ParagraphOnly {
			checkProp(a.Role, "FontEastAsia", execWant.FontEastAsia, gotRule.FontEastAsia)
		}
		if gotRule.FontSizeHalfPt != "" && !item.ParagraphOnly {
			checkProp(a.Role, "FontSizeHalfPt", execWant.FontSizeHalfPt, gotRule.FontSizeHalfPt)
		}
		if execWant.Alignment != "" && gotRule.Alignment != "" {
			wantAlign, gotAlign := execWant.Alignment, gotRule.Alignment
			if wantAlign == "start" {
				wantAlign = "left"
			}
			if gotAlign == "start" {
				gotAlign = "left"
			}
			checkProp(a.Role, "Alignment", wantAlign, gotAlign)
		}
		if execWant.Line != "" && gotRule.Line != "" {
			checkProp(a.Role, "Line", execWant.Line, gotRule.Line)
		}
	}
	return pass, total, diffs
}

func TestMultiThesisRealOriginalsDiagnostic(t *testing.T) {
	if testing.Short() {
		t.Skip("skip slow multi-thesis benchmark diagnostic test in -short mode")
	}
	repoRoot := filepath.Join("..", "..")
	schoolByCode := map[string]multiSchoolCase{}
	for _, sc := range allWorkspaceSchoolBenchmarks {
		schoolByCode[sc.Code] = sc
	}
	matrix := []struct {
		Label   string
		Thesis  string
		Schools []string
	}{
		{"USER_DOCX", "uploads/user.docx", []string{"CQRWST", "CQIE", "ZJU", "SEU"}},
		{"SONG_2024", "output/public-theses-20261001/song-2024-original.docx", []string{"CQRWST", "CQWU", "NANKAI", "SICNU"}},
	}
	coreRoles := []string{"abstract_body", "heading_1", "heading_2", "heading_3", "body", "table_caption", "figure_caption", "references"}
	ctx := context.Background()

	for _, row := range matrix {
		thesisPath := filepath.Join(repoRoot, filepath.FromSlash(row.Thesis))
		if _, err := os.Stat(thesisPath); err != nil {
			t.Logf("[SKIP] thesis %s unavailable at %s", row.Label, thesisPath)
			continue
		}
		thesisBytes, err := os.ReadFile(thesisPath)
		if err != nil {
			t.Fatalf("read %s: %v", thesisPath, err)
		}
		beforeAST, err := paperast.Extract(thesisPath)
		if err != nil {
			t.Fatalf("Extract(%s) error = %v", thesisPath, err)
		}
		baseAssignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(beforeAST.Nodes))

		for _, code := range row.Schools {
			sc, ok := schoolByCode[code]
			if !ok {
				continue
			}
			tplPath := filepath.Join(repoRoot, filepath.FromSlash(sc.Rel))
			if _, err := os.Stat(tplPath); err != nil {
				t.Logf("[SKIP] %s template unavailable at %s", code, tplPath)
				continue
			}
			rep := runSingleSchoolComparison(t, ctx, sc, tplPath, thesisBytes, beforeAST, baseAssignments, coreRoles)

			// 统计非封面/非声明段落跳过原因 Top 3
			prof, pErr := templateprofile.Build(ctx, tplPath, templateprofile.Options{})
			skipTotal := 0
			topSkip := []string{}
			if pErr == nil {
				prof = templatecontract.ExecutionProfile(prof, templatecontract.Build(prof))
				skipCounts := map[string]int{}
				for _, item := range templateapply.BuildRoleFormatPlan(prof, baseAssignments) {
					if item.Role == "" || item.Role == "unknown" || item.Role == "cover" || strings.Contains(item.Role, "declaration") {
						continue
					}
					if !item.Apply {
						skipTotal++
						r := item.Reason
						if r == "" {
							r = "unspecified"
						}
						skipCounts[item.Role+":"+r]++
					}
				}
				type kv struct {
					k string
					v int
				}
				var sorted []kv
				for k, v := range skipCounts {
					sorted = append(sorted, kv{k, v})
				}
				sort.Slice(sorted, func(i, j int) bool {
					if sorted[i].v != sorted[j].v {
						return sorted[i].v > sorted[j].v
					}
					return sorted[i].k < sorted[j].k
				})
				for i := 0; i < len(sorted) && i < 3; i++ {
					topSkip = append(topSkip, fmt.Sprintf("%s×%d", sorted[i].k, sorted[i].v))
				}
			}

			t.Logf("[%s × %s] ContentOK=%v PageOK=%v OldHdrLeak=%v | RolePlan=%d/%d (%.2f%%) | ExemplarAtomMatch=%d/%d (%.2f%%) | Skipped=%d %v | Diffs=%v",
				row.Label, sc.Code, rep.ContentPreserved, rep.PageSetupMatched, rep.OldCQHeaderResidual,
				rep.RolePlanNodePass, rep.RolePlanNodeTotal, rep.RolePlanPassRate,
				rep.ExemplarAtomMatches, rep.ExemplarAtomTotal, rep.ExemplarAtomMatchRate,
				skipTotal, topSkip, rep.TopMismatches,
			)
			if rep.Error != "" {
				t.Errorf("[%s × %s] pipeline error: %s", row.Label, sc.Code, rep.Error)
			}
			if !rep.ContentPreserved {
				t.Errorf("[%s × %s] content not preserved: diffs=%v", row.Label, sc.Code, rep.TopMismatches)
			}
			if !rep.PageSetupMatched {
				t.Errorf("[%s × %s] page setup mismatch", row.Label, sc.Code)
			}
		}
	}
}
