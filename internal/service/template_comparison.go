package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecompile"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/transplant"
	"github.com/paper-format-checker/backend/pkg/fileprocessor"
)

// TemplateComparisonInput starts an isolated backend experiment. It neither
// runs the production job transaction nor changes student routing or billing.
type TemplateComparisonInput struct {
	SourcePath               string
	TemplatePath             string
	OutputDir                string
	Sources                  []ComparisonSource
	RenderOptions            renderverify.Options
	ReviewedRequirementsPath string
	RemediationPath          string
}

// ComparisonArtifact identifies the exact bytes of one local pilot artifact.
type ComparisonArtifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// ComparisonSource distinguishes a school original from reviewed additions.
type ComparisonSource struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// TemplateComparisonReport keeps the shared inputs and independent route states.
type TemplateComparisonReport struct {
	Version          string                            `json:"version"`
	Scope            string                            `json:"scope"`
	ReportPath       string                            `json:"report_path"`
	Source           ComparisonArtifact                `json:"source"`
	Template         ComparisonArtifact                `json:"template"`
	Sources          []ComparisonSource                `json:"sources,omitempty"`
	Frozen           ComparisonArtifact                `json:"frozen"`
	FrozenSHA256     string                            `json:"frozen_sha256"`
	Prepared         *templatecompile.PreparedTemplate `json:"prepared,omitempty"`
	SourceBlockCount int                               `json:"source_block_count"`
	SourceBlocks     []transplant.PreparedSourceBlock  `json:"source_blocks"`
	Bindings         []transplant.PreparedBinding      `json:"bindings"`
	ReviewFacts      []string                          `json:"review_facts,omitempty"`
	Routes           []ComparisonRouteReport           `json:"routes"`
}

// ComparisonRouteReport records what ran and what remains unverified.
type ComparisonRouteReport struct {
	Route                string                                  `json:"route"`
	ActualMode           string                                  `json:"actual_mode"`
	CapabilityStatus     string                                  `json:"capability_status,omitempty"`
	Limitations          []string                                `json:"limitations,omitempty"`
	Status               string                                  `json:"status"`
	GenerationStatus     string                                  `json:"generation_status"`
	FrozenSHA256         string                                  `json:"frozen_sha256"`
	DOCX                 ComparisonArtifact                      `json:"docx"`
	RetainedSourceBlocks int                                     `json:"retained_source_blocks"`
	Assembly             *transplant.PreparedAssemblyReport      `json:"assembly,omitempty"`
	PreservationPassed   bool                                    `json:"preservation_passed"`
	RolePlanPassed       bool                                    `json:"role_plan_passed"`
	RolePlanStatus       string                                  `json:"role_plan_status"`
	ExecutablePlanNodes  int                                     `json:"executable_plan_nodes"`
	ContentIssues        []repaircontract.ValidationIssue        `json:"content_issues,omitempty"`
	StructureIssues      []repaircontract.ValidationIssue        `json:"structure_issues,omitempty"`
	RolePlanIssues       []templateapply.RolePlanValidationIssue `json:"role_plan_issues,omitempty"`
	Failure              string                                  `json:"failure,omitempty"`
	Render               *renderverify.Result                    `json:"render,omitempty"`
	RenderedEvidence     *ComparisonRenderEvidence               `json:"rendered_evidence,omitempty"`
	MachineRenderStatus  string                                  `json:"machine_render_status"`
	VisualStatus         string                                  `json:"visual_status"`
	HumanReview          string                                  `json:"human_review"`
	VisualEvidence       *ComparisonVisualEvidence               `json:"visual_evidence,omitempty"`
	Pagination           *ComparisonPaginationEvidence           `json:"pagination,omitempty"`
	Remediation          *ComparisonRemediationResult            `json:"remediation,omitempty"`
}

type comparisonFrozen struct {
	AST                paperast.Snapshot              `json:"ast"`
	Profile            *templateprofile.Profile       `json:"profile"`
	Rules              templatecontract.RuleSet       `json:"rules"`
	RepairContract     repaircontract.Contract        `json:"repair_contract"`
	Assignments        []comparisonFrozenAssignment   `json:"assignments"`
	Plan               []templateapply.FormatPlanItem `json:"plan"`
	HeadingBlankBefore *templateprofile.StyleRule     `json:"heading_blank_before,omitempty"`
	HeadingBlankAfter  *templateprofile.StyleRule     `json:"heading_blank_after,omitempty"`
	Remediation        *ComparisonRemediation         `json:"remediation,omitempty"`
	TOCTitleRepairs    []paperast.TOCTitleRepair      `json:"toc_title_repairs,omitempty"`
}

type comparisonFrozenAssignment struct {
	roleclassify.Assignment
	Index        int    `json:"index"`
	Trusted      bool   `json:"trusted"`
	ReviewReason string `json:"review_reason,omitempty"`
	Text         string `json:"text"`
	LogicalLevel int    `json:"logical_level,omitempty"`
	ContextKey   string `json:"context_key,omitempty"`
	TOCIdentity  string `json:"toc_identity,omitempty"`
}

// RunTemplateComparison freezes a single deterministic decision set and runs
// both candidates sequentially. Route failures remain inspectable in Report;
// an error means the experiment inputs or report itself could not be secured.
func RunTemplateComparison(ctx context.Context, input TemplateComparisonInput) (*TemplateComparisonReport, error) {
	if ctx == nil {
		return nil, fmt.Errorf("comparison context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := comparisonInputArtifact(input.SourcePath)
	if err != nil {
		return nil, fmt.Errorf("comparison source: %w", err)
	}
	template, err := comparisonInputArtifact(input.TemplatePath)
	if err != nil {
		return nil, fmt.Errorf("comparison template: %w", err)
	}
	if strings.TrimSpace(input.OutputDir) == "" {
		return nil, fmt.Errorf("comparison output directory is empty")
	}
	root, err := filepath.Abs(input.OutputDir)
	if err != nil {
		return nil, fmt.Errorf("resolve comparison directory: %w", err)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return nil, fmt.Errorf("comparison output directory must not exist: %s", root)
	}
	if err := os.MkdirAll(filepath.Dir(root), 0755); err != nil {
		return nil, fmt.Errorf("create comparison parent: %w", err)
	}
	if err := os.Mkdir(root, 0755); err != nil {
		return nil, fmt.Errorf("reserve comparison directory: %w", err)
	}
	report := &TemplateComparisonReport{Version: "template-comparison-v1", Scope: "backend_experiment_core_rules_not_production_RunJob", ReportPath: filepath.Join(root, "comparison.json"), Source: source, Template: template}
	for _, item := range input.Sources {
		artifact, err := comparisonInputArtifact(item.Path)
		if err != nil {
			return nil, fmt.Errorf("comparison rule source %s: %w", item.Kind, err)
		}
		if item.SHA256 != "" && item.SHA256 != artifact.SHA256 {
			return nil, fmt.Errorf("comparison rule source hash changed: %s", item.Path)
		}
		report.Sources = append(report.Sources, ComparisonSource{Kind: item.Kind, Path: artifact.Path, SHA256: artifact.SHA256})
	}
	var remediation *ComparisonRemediation
	if strings.TrimSpace(input.RemediationPath) != "" {
		var artifact ComparisonArtifact
		remediation, artifact, err = loadComparisonRemediation(input.RemediationPath, source, template)
		if err != nil {
			return nil, err
		}
		report.Sources = append(report.Sources, ComparisonSource{Kind: "user_requested_layout_quality", Path: artifact.Path, SHA256: artifact.SHA256})
		report.ReviewFacts = append(report.ReviewFacts, "requested_layout_quality_is_user_sourced_not_school_issued")
	}
	ast, err := paperast.Extract(source.Path)
	if err != nil {
		return nil, fmt.Errorf("extract comparison source: %w", err)
	}
	ast.Nodes = roleclassify.EnforceDocumentTree(ast.Nodes)
	assignments := roleclassify.Freeze(ast.Nodes)
	structure, err := repaircontract.CaptureStructure(source.Path)
	if err != nil {
		return nil, fmt.Errorf("capture comparison source: %w", err)
	}
	profile, err := templateprofile.Build(ctx, template.Path, templateprofile.Options{})
	if err != nil {
		return nil, fmt.Errorf("build comparison template profile: %w", err)
	}
	if strings.TrimSpace(input.ReviewedRequirementsPath) != "" {
		pack, err := templateprofile.LoadReviewedRulePack(input.ReviewedRequirementsPath)
		if err != nil {
			return nil, fmt.Errorf("load comparison reviewed requirements: %w", err)
		}
		if pack.RequireNativeTOC {
			entries := 0
			for _, assignment := range assignments {
				if assignment.Role != "toc_entry" {
					continue
				}
				entries++
				native := false
				for _, evidence := range assignment.Evidence {
					if evidence == "ooxml:toc_field_result" {
						native = true
						break
					}
				}
				if !native {
					return nil, fmt.Errorf("reviewed requirements support native TOC fields only: %s", assignment.NodeID)
				}
			}
			if entries == 0 {
				return nil, fmt.Errorf("reviewed requirements need a native TOC field")
			}
		}
		if err := templateprofile.ApplyReviewedRequirements(profile, pack); err != nil {
			return nil, fmt.Errorf("apply comparison reviewed requirements: %w", err)
		}
		for _, binding := range []struct{ kind, path, expected string }{
			{"user_reviewed_rule_pack", pack.PackPath, pack.PackSHA256},
			{"user_reviewed_reference", pack.ReferencePath, pack.ReferenceSHA256},
		} {
			artifact, err := comparisonInputArtifact(binding.path)
			if err != nil {
				return nil, fmt.Errorf("bind comparison reviewed source: %w", err)
			}
			if artifact.SHA256 != binding.expected {
				return nil, fmt.Errorf("comparison reviewed source hash changed: %s", binding.path)
			}
			report.Sources = append(report.Sources, ComparisonSource{Kind: binding.kind, Path: artifact.Path, SHA256: artifact.SHA256})
		}
		for _, rule := range profile.ReviewedRequirements.Rules {
			if len(rule.BlockedProperties) > 0 {
				report.ReviewFacts = append(report.ReviewFacts, "school_requirement_retained:"+rule.ID+":"+strings.Join(rule.BlockedProperties, ","))
			}
		}
		report.ReviewFacts = append(report.ReviewFacts, "user_reviewed_supplements_are_not_independent_production_acceptance")
	}
	if remediation != nil {
		if err := validateComparisonFlowSource(remediation.LayoutQuality, profile, assignments); err != nil {
			return nil, err
		}
	}
	rules := templatecontract.Build(profile)
	profile = templatecontract.ExecutionProfile(profile, rules)
	contract := repaircontract.Build(rules, ast)
	// Environment opt-ins used by older jobs cannot relax this experiment.
	if !contract.Blocks("visible_content_rewrite") {
		contract.Blocked = append(contract.Blocked, repaircontract.BlockedAction{Action: "visible_content_rewrite", Reason: "comparison preserves student original"})
	}
	plan := templateapply.BuildRoleFormatPlan(profile, assignments)
	executableNodes := 0
	for _, item := range plan {
		if item.Apply {
			executableNodes++
		}
	}
	frozen := comparisonFrozen{AST: ast, Profile: profile, Rules: rules, RepairContract: contract, Plan: plan, HeadingBlankBefore: profile.HeadingBlankBefore, HeadingBlankAfter: profile.HeadingBlankAfter}
	frozen.Remediation = remediation
	if remediation != nil && remediation.SyncTOCTitlePunctuation {
		frozen.TOCTitleRepairs = paperast.PlanTOCTitleRepairs(ast.Nodes)
	}
	for _, a := range assignments {
		frozen.Assignments = append(frozen.Assignments, comparisonFrozenAssignment{Assignment: a, Index: a.Index, Trusted: a.Trusted, ReviewReason: a.ReviewReason, Text: a.Text, LogicalLevel: a.LogicalLevel, ContextKey: a.ContextKey, TOCIdentity: a.TOCIdentity})
	}
	frozenPath := filepath.Join(root, "frozen-decisions.json")
	if err := comparisonWriteJSON(frozenPath, frozen); err != nil {
		return nil, err
	}
	report.Frozen, err = comparisonInputArtifact(frozenPath)
	if err != nil {
		return nil, err
	}
	report.FrozenSHA256 = report.Frozen.SHA256
	blocks, blockErr := transplant.ReadPreparedSourceBlocks(ctx, source.Path)
	report.SourceBlockCount = len(blocks)
	report.SourceBlocks = blocks
	var slots []templatecompile.SlotSpec
	if blockErr == nil {
		var bindingFacts []string
		slots, report.Bindings, bindingFacts, blockErr = comparisonBindings(ast, blocks)
		report.ReviewFacts = append(report.ReviewFacts, bindingFacts...)
	}
	if blockErr == nil {
		report.Prepared, blockErr = templatecompile.PrepareSlotTemplate(ctx, template.Path, filepath.Join(root, "prepared"), profile, slots)
	}
	for _, route := range []string{"inplace", "template_assembly"} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := filepath.Join(root, route)
		if err := os.Mkdir(dir, 0755); err != nil {
			return nil, fmt.Errorf("create comparison route: %w", err)
		}
		r := ComparisonRouteReport{Route: route, ActualMode: route, Status: "failed", GenerationStatus: "failed", FrozenSHA256: report.FrozenSHA256, VisualStatus: "not_verified", MachineRenderStatus: "not_verified", HumanReview: "pending", RolePlanStatus: "not_assessed", ExecutablePlanNodes: executableNodes, DOCX: ComparisonArtifact{Path: filepath.Join(dir, "final.docx")}}
		if route == "template_assembly" {
			r.ActualMode, r.CapabilityStatus = "source_preserving_slot_assembly", "partial"
			r.Limitations = []string{"semantic slots are build-time only; published blocks retain their original body context and sections", "template fixed cover geometry and fixed body layout are not transplanted; common template formatting is applied after assembly", "this candidate cannot establish the efficacy of full target-layout template assembly"}
		}
		var generationErr error
		if route == "inplace" {
			generationErr = copyFile(source.Path, r.DOCX.Path)
		} else if blockErr != nil {
			r.ActualMode, r.GenerationStatus, r.Status = "not_executed", "unsupported", "unsupported"
			generationErr = blockErr
		} else {
			var assembled *transplant.PreparedAssemblyReport
			assembled, generationErr = transplant.AssemblePrepared(ctx, transplant.PreparedAssemblyInput{SourcePath: source.Path, OutputPath: r.DOCX.Path, Prepared: report.Prepared, Bindings: report.Bindings, RepairContract: &contract})
			if generationErr == nil {
				r.Assembly = assembled
				r.RetainedSourceBlocks = assembled.CoveredBlocks
			}
		}
		if generationErr == nil {
			generationErr = comparisonApply(ctx, r.DOCX.Path, template.Path, profile, assignments)
		}
		if generationErr == nil && remediation != nil {
			r.Remediation, generationErr = applyComparisonRemediation(r.DOCX.Path, source, ast.Nodes, remediation)
		}
		if generationErr != nil {
			r.Failure = generationErr.Error()
		} else {
			r.GenerationStatus = "generated"
			validationAssignments := assignments
			finalAST, err := paperast.Extract(r.DOCX.Path)
			if err != nil {
				r.Failure = "read final content: " + err.Error()
			} else {
				r.ContentIssues = repaircontract.ValidateVisibleContentPreserved(ast, finalAST)
				if r.Remediation != nil && len(r.Remediation.TOCTitleRepairs) > 0 {
					validationAssignments, err = comparisonAssignmentsAfterTitleRepairs(assignments, finalAST.Nodes, r.Remediation.TOCTitleRepairs)
					if err != nil {
						r.Failure = "rebind generated TOC title: " + err.Error()
					}
				}
			}
			finalStructure, err := repaircontract.CaptureStructure(r.DOCX.Path)
			if err != nil {
				r.Failure = "read final structure: " + err.Error()
			} else {
				if r.Remediation != nil && len(r.Remediation.TOCTitleRepairs) > 0 {
					r.StructureIssues = repaircontract.ValidateStructureWithTOCTitleRepairs(structure, finalStructure, ast.Nodes, r.Remediation.TOCTitleRepairs)
				} else {
					r.StructureIssues = repaircontract.ValidateStructurePreserved(structure, finalStructure)
				}
			}
			r.RolePlanIssues, err = templateapply.ValidateRoleFormatPlan(ctx, r.DOCX.Path, profile, validationAssignments)
			if err != nil {
				r.Failure = "validate saved role plan: " + err.Error()
			}
			r.PreservationPassed = r.Failure == "" && len(r.ContentIssues) == 0 && len(r.StructureIssues) == 0
			if executableNodes > 0 {
				r.RolePlanPassed = r.Failure == "" && len(r.RolePlanIssues) == 0
				r.RolePlanStatus = "failed"
				if r.RolePlanPassed {
					r.RolePlanStatus = "passed"
				}
			} else {
				r.Limitations = append(r.Limitations, "no executable format assertions; role-plan conformity is not assessed")
			}
			if r.PreservationPassed && executableNodes == 0 {
				r.Status = "needs_review"
			}
			if r.PreservationPassed && r.RolePlanPassed {
				r.Status = "needs_review"
				if route == "inplace" {
					r.RetainedSourceBlocks = len(blocks)
				}
			}
			if input.RenderOptions.Renderer != nil && r.PreservationPassed && r.RolePlanPassed {
				verifiedArtifact, err := comparisonInputArtifact(r.DOCX.Path)
				if err != nil {
					return nil, fmt.Errorf("bind verified comparison candidate: %w", err)
				}
				opts := input.RenderOptions
				opts.Enabled, opts.Strict, opts.OutputDir = true, true, filepath.Join(dir, "render")
				if opts.PNGOutputDir != "" {
					opts.PNGOutputDir = filepath.Join(dir, "pages")
				}
				result, err := renderverify.Check(ctx, r.DOCX.Path, opts)
				r.Render = &result
				r.MachineRenderStatus = "passed"
				if err != nil {
					r.Failure = "render comparison candidate: " + err.Error()
					r.Status = "failed"
					r.MachineRenderStatus = "failed"
				} else if !result.Passed {
					r.Status = "failed"
					r.MachineRenderStatus = "failed"
				}
				afterRender, err := comparisonInputArtifact(r.DOCX.Path)
				if err != nil || afterRender.SHA256 != verifiedArtifact.SHA256 {
					r.PreservationPassed, r.RolePlanPassed, r.Status = false, false, "failed"
					r.RolePlanStatus = "invalidated"
					r.ContentIssues = append(r.ContentIssues, repaircontract.ValidationIssue{Kind: "final_artifact_changed", Message: "renderer changed the DOCX after preservation and role-plan validation"})
				}
			}
		}
		if _, err := os.Stat(r.DOCX.Path); err == nil {
			artifact, err := comparisonInputArtifact(r.DOCX.Path)
			if err != nil {
				return nil, err
			}
			r.DOCX = artifact
		}
		report.Routes = append(report.Routes, r)
	}
	for _, artifact := range append([]ComparisonArtifact{source, template}, comparisonSourceArtifacts(report.Sources)...) {
		actual, err := comparisonInputArtifact(artifact.Path)
		if err != nil {
			return nil, err
		}
		if actual.SHA256 != artifact.SHA256 {
			return nil, fmt.Errorf("comparison input changed during execution: %s", artifact.Path)
		}
	}
	if err := comparisonWriteJSON(report.ReportPath, report); err != nil {
		return nil, err
	}
	return report, nil
}

func comparisonApply(ctx context.Context, path, template string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) error {
	if err := fileprocessor.CopyTemplateHeaderFooter(template, path, nil); err != nil {
		return fmt.Errorf("copy template running parts: %w", err)
	}
	if _, err := templateapply.ApplyTemplateProfilePageSetup(ctx, path, profile); err != nil {
		return fmt.Errorf("apply page setup: %w", err)
	}
	if _, err := templateapply.ApplyTemplateProfileRunningFormatting(ctx, path, profile); err != nil {
		return fmt.Errorf("apply running formatting: %w", err)
	}
	if _, err := templateapply.ApplyRoleFormatPlan(ctx, path, profile, assignments); err != nil {
		return fmt.Errorf("apply frozen role plan: %w", err)
	}
	if err := fileprocessor.RepairRunningHeaders(path); err != nil {
		return fmt.Errorf("repair running headers: %w", err)
	}
	return nil
}

var comparisonBodyElement = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>|<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)

// Regions follow the original order. Unknown blocks stay in their current
// region; a repeated noncontiguous region cannot silently reorder the paper.
func comparisonBindings(ast paperast.Snapshot, blocks []transplant.PreparedSourceBlock) ([]templatecompile.SlotSpec, []transplant.PreparedBinding, []string, error) {
	nodes := map[int]paperast.Node{}
	for _, n := range ast.Nodes {
		if n.SourcePart == "word/document.xml" && (n.NodeType == "paragraph" || n.NodeType == "table") {
			nodes[n.Index] = n
		}
	}
	var slots []templatecompile.SlotSpec
	var bindings []transplant.PreparedBinding
	var facts []string
	current, elementIndex := "cover", 0
	seen := map[string]bool{}
	for _, block := range blocks {
		region := current
		blockRegions := map[string]bool{}
		matched := false
		for range comparisonBodyElement.FindAllString(block.XML, -1) {
			if node, ok := nodes[elementIndex]; ok {
				matched = true
				if next := comparisonRegion(node, region); next != "" {
					region = next
				}
				if node.SemanticRole != "blank" {
					blockRegions[region] = true
				}
				if node.SemanticRole == "unknown" || node.SectionID == "translation" {
					facts = append(facts, fmt.Sprintf("source_block:%d node:%s preserved; semantic review required", block.Index, node.NodeID))
				}
			}
			elementIndex++
		}
		if !matched {
			facts = append(facts, fmt.Sprintf("source_block:%d preserved without AST region evidence; review required", block.Index))
		}
		if len(blockRegions) > 1 {
			return slots, bindings, facts, fmt.Errorf("source block %d spans multiple semantic regions; preserve original container for reviewed mapping", block.Index)
		}
		if len(bindings) == 0 || region != current {
			if seen[region] {
				return slots, bindings, facts, fmt.Errorf("noncontiguous source region %s requires reviewed mapping; no reordering allowed", region)
			}
			seen[region] = true
			slots = append(slots, templatecompile.SlotSpec{ID: region, Required: region == "body"})
			bindings = append(bindings, transplant.PreparedBinding{SlotID: region})
		}
		bindings[len(bindings)-1].SourceIndexes = append(bindings[len(bindings)-1].SourceIndexes, block.Index)
		current = region
	}
	if len(blocks) == 0 {
		return nil, nil, facts, fmt.Errorf("source has no supported content blocks")
	}
	if !seen["body"] {
		return slots, bindings, facts, fmt.Errorf("source has no recognized required body region; reviewed mapping is required")
	}
	return slots, bindings, facts, nil
}

func comparisonRegion(n paperast.Node, current string) string {
	if n.SemanticRole == "blank" {
		return current
	}
	if strings.Contains(strings.Join(n.Evidence, " "), "review:frontmatter_contract") {
		return "frontmatter"
	}
	switch n.SectionID {
	case "cover":
		return "cover"
	case "abstract":
		if n.SemanticRole == "abstract_cn" || n.SemanticRole == "abstract_title" {
			return "abstract_cn"
		}
		if strings.Contains(n.SemanticRole, "_en") || strings.Contains(current, "_en") {
			return "abstract_en"
		}
		return "abstract_cn"
	case "toc", "body", "references", "acknowledgements", "appendix":
		return n.SectionID
	default:
		return current
	}
}

func comparisonInputArtifact(path string) (ComparisonArtifact, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return ComparisonArtifact{}, err
	}
	absolute, err = filepath.EvalSymlinks(absolute)
	if err != nil {
		return ComparisonArtifact{}, err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return ComparisonArtifact{}, err
	}
	if !info.Mode().IsRegular() {
		return ComparisonArtifact{}, fmt.Errorf("not a regular file: %s", absolute)
	}
	data, err := os.ReadFile(absolute)
	if err != nil {
		return ComparisonArtifact{}, err
	}
	sum := sha256.Sum256(data)
	return ComparisonArtifact{Path: absolute, SHA256: hex.EncodeToString(sum[:])}, nil
}

func comparisonSourceArtifacts(sources []ComparisonSource) []ComparisonArtifact {
	artifacts := make([]ComparisonArtifact, 0, len(sources))
	for _, source := range sources {
		artifacts = append(artifacts, ComparisonArtifact{Path: source.Path, SHA256: source.SHA256})
	}
	return artifacts
}

func comparisonWriteJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal comparison evidence: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
		return fmt.Errorf("write comparison evidence: %w", err)
	}
	return nil
}
