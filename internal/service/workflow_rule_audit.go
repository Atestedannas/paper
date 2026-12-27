package service

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/compliance"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

// workflowRuleAudit is persisted with the job, not just printed as an intention
// in the task log. All observations refer to the final DOCX hash.
type workflowRuleAudit struct {
	Version      string                   `json:"version"`
	Writer       string                   `json:"writer"`
	OutputSHA    string                   `json:"output_sha256"`
	VisualSHA    string                   `json:"visual_input_sha256,omitempty"`
	VisualStatus string                   `json:"visual_status"`
	Rules        templatecontract.RuleSet `json:"rules"`
	Requirements []string                 `json:"requirement_evidence,omitempty"`
	Entries      []workflowRuleTrace      `json:"entries"`
	Compliance   []compliance.Result      `json:"structured_compliance"`
	NeedsReview  bool                     `json:"needs_review"`
}

type workflowRuleTrace struct {
	RuleID string `json:"rule_id"`
	NodeID string `json:"node_id,omitempty"`
	// 定位字段：NodeID 是内部节点 ID，前端无法据此滚动到具体段落。
	// 这里把 paperast.Node 上现成的 OfficePath / ParaID / Index / SemanticRole
	// 一并带出，前端才能定位到「第 N 段 · 所属章节」。
	// 注意：不承诺页码——分页是渲染期结果，OOXML 层面并不存在。
	OfficePath   string             `json:"office_path,omitempty"`
	ParaID       string             `json:"para_id,omitempty"`
	ParaIndex    int                `json:"para_index,omitempty"`
	Section      string             `json:"section,omitempty"`
	TextPreview  string             `json:"text_preview,omitempty"`
	Source       any                `json:"source"`
	Expected     any                `json:"expected,omitempty"`
	Before       any                `json:"before,omitempty"`
	Written      any                `json:"written,omitempty"`
	Actual       any                `json:"actual,omitempty"`
	Execution    string             `json:"execution"`
	Verification string             `json:"verification"`
	Reason       string             `json:"reason,omitempty"`
	Plan         *workflowAuditPlan `json:"plan,omitempty"`
}

// workflowAuditPlan keeps the internal NUL-delimited lookup key out of JSONB.
// Preserve fallback order explicitly without changing the executable plan.
type workflowAuditPlan struct {
	templateapply.FormatPlanItem
	RuleKey        string   `json:"ruleKey,omitempty"`
	RuleCandidates []string `json:"ruleCandidates,omitempty"`
}

func buildWorkflowRuleAudit(profile *templateprofile.Profile, rules templatecontract.RuleSet, plan []templateapply.FormatPlanItem, before, written, final paperast.Snapshot, outputSHA, visualSHA string, visual *PythonVisualReport) workflowRuleAudit {
	return buildWorkflowRuleAuditWithTOCRepairs(profile, rules, plan, before, written, final, outputSHA, visualSHA, visual, nil)
}

func buildWorkflowRuleAuditWithTOCRepairs(profile *templateprofile.Profile, rules templatecontract.RuleSet, plan []templateapply.FormatPlanItem, before, written, final paperast.Snapshot, outputSHA, visualSHA string, visual *PythonVisualReport, tocTitleRepairs []paperast.TOCTitleRepair) workflowRuleAudit {
	audit := workflowRuleAudit{Version: "rule-execution-v1", OutputSHA: outputSHA, VisualSHA: visualSHA, Rules: rules, Requirements: profile.Requirements, VisualStatus: "unavailable"}
	if visual != nil {
		audit.VisualStatus = "stale"
		if outputSHA != "" && outputSHA == visualSHA {
			audit.VisualStatus = visual.VisualVerdict
		}
	}
	// An unconfigured or disabled visual service is "not assessed", not a
	// failure: deterministic OOXML compliance must not depend on an optional
	// renderer. Only a real visual verdict of fail, or stale evidence for the
	// exact bytes offered for download, requires review.
	if audit.VisualStatus != "pass" && audit.VisualStatus != "unavailable" {
		audit.NeedsReview = true
	}
	if audit.VisualStatus == "stale" || audit.VisualStatus == "unavailable" {
		visual = nil // stale observations must not participate in compliance.
	}
	used := map[string]bool{}
	for _, item := range plan {
		auditPlan := workflowAuditPlan{FormatPlanItem: item, RuleKey: strings.ReplaceAll(item.RuleKey, "\x00", " | ")}
		if item.RuleKey != "" {
			auditPlan.RuleCandidates = strings.Split(item.RuleKey, "\x00")
		}
		if item.Apply && len(item.ReviewProperties) == 0 {
			// 常规已执行节点不再逐属性重复拷贝大段证据切片，完整证据保留在顶层 audit.Rules
			auditPlan.Evidence = nil
		}
		old := auditNode(before, before, item.NodeID)
		mid := auditNode(written, before, item.NodeID)
		now := auditNodeWithTOCRepairs(final, before, item.NodeID, tocTitleRepairs)
		rule, hasStyle := templateapply.RoleStyleRequirementForKey(profile, item.RuleKey)
		if hasStyle {
			for _, property := range item.ReviewProperties {
				if property == "runFormat" && item.ParagraphOnly {
					audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "style." + item.Role + ".runFormat", NodeID: item.NodeID, Source: item.Evidence, Execution: "skipped", Verification: "review", Reason: "character formatting, inline formulas and local emphasis are preserved; paragraph verification does not assess run conformity", Plan: &auditPlan})
					continue
				}
				if isUnusedNonExplicitFontBlock(rule, property, now) {
					audit.Entries = append(audit.Entries, workflowRuleTrace{
						RuleID: "style." + item.Role + "." + property,
						NodeID: item.NodeID,
						Source: map[string]any{
							"property_evidence": rule.PropertyEvidence[property],
							"font_slot_evidence": map[string]any{
								"method":             "FontSlotDefinitelyUnused",
								"slot":               property,
								"resolved_run_count": len(now.EffectiveStyle.RunStyles),
							},
						},
						Execution:    "skipped",
						Verification: "not_applicable",
						Reason:       "final visible runs prove this unresolved font slot is unused; template uncertainty retained",
						Plan:         &auditPlan,
					})
					continue
				}
				audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "style." + item.Role + "." + property, NodeID: item.NodeID, Source: rule.PropertyEvidence[property], Execution: "skipped", Verification: "review", Reason: "property evidence is unresolved; unrelated properties remain executable", Plan: &auditPlan})
			}
			if item.ParagraphOnly {
				rule = templateprofile.FormulaParagraphStyle(rule)
			}
			rule, _ = templateprofile.ExecutableStyle(rule)
			selectedKey := strings.Split(item.RuleKey, "\x00")[0]
			for _, key := range strings.Split(item.RuleKey, "\x00") {
				if _, exists := rules.Styles[key]; exists {
					used["style."+key] = true
					selectedKey = key
					break
				}
			}
			want := auditStyleProperties(&rule)
			if item.Flow != nil && item.Flow.KeepNext {
				delete(want, "keep_next")
			}
			for _, pair := range [][2]string{{"left_chars", "left_twips"}, {"right_chars", "right_twips"}, {"hanging_chars", "hanging_twips"}} {
				if _, ok := want[pair[0]]; ok {
					delete(want, pair[1])
				}
			}
			if rule.HangingChars != "" || rule.HangingTwips != "" {
				delete(want, "first_line_chars")
				delete(want, "first_line_twips")
			}
			if rule.FirstLineChars != "" {
				delete(want, "first_line_twips")
			}
			for theme, concrete := range map[string]string{"font_east_asia_theme": "font_east_asia", "font_ascii_theme": "font_ascii", "font_hansi_theme": "font_hansi", "font_cs_theme": "font_cs"} {
				if want[concrete] != nil {
					delete(want, theme)
				}
			}
			for _, key := range sortedAuditKeys(want) {
				baseRule := rules.Styles[selectedKey]
				origin := "compiled_template_rule"
				if !reflect.DeepEqual(auditStyleProperties(&baseRule)[key], want[key]) {
					origin = "built_in_role_override"
				}
				source := map[string]any{
					"origin":       origin,
					"template_sha": rules.TemplateSHA,
					"style_key":    selectedKey,
					"sample_count": len(rule.Sources),
				}
				entry := workflowRuleTrace{RuleID: "style." + selectedKey + "." + key, NodeID: item.NodeID,
					Source: source, Expected: want[key], Before: auditNodeProperty(old, key), Written: auditNodeProperty(mid, key), Actual: auditNodeProperty(now, key), Plan: &auditPlan}
				auditTraceOutcome(&entry, item.Apply, item.Reason)
				if origin == "built_in_role_override" {
					entry.Verification = "review"
					entry.Reason = "built-in writer policy differs from compiled template requirement"
				}
				if item.PreserveRunSemantics {
					slot := ""
					switch key {
					case "font_ascii":
						slot = "FontASCII"
					case "font_hansi":
						slot = "FontHAnsi"
					case "font_east_asia":
						slot = "FontEastAsia"
					case "font_cs":
						if now != nil && now.EffectiveStyle != nil && templateprofile.ComplexScriptSlotDefinitelyUnused(now.EffectiveStyle.RunStyles) {
							entry.Execution, entry.Verification = "skipped", "not_applicable"
							entry.Reason = "final visible runs prove this font slot is unused; the requirement and observations are retained"
							source["font_slot_evidence"] = map[string]any{"method": "ComplexScriptSlotDefinitelyUnused", "slot": "FontCS", "property_evidence": now.EffectiveStyle.PropertyEvidence["FontCS"], "resolved_run_count": len(now.EffectiveStyle.RunStyles), "observed_value": entry.Actual}
						}
					case "bold", "italic", "font_hint":
						entry.Execution, entry.Verification = "skipped", "review"
						entry.Reason = "local emphasis and font-selection hints are preserved; this requirement has not been verified"
					}
					if slot != "" && now != nil && now.EffectiveStyle != nil && templateprofile.FontSlotDefinitelyUnused(slot, now.EffectiveStyle.RunStyles) {
						entry.Execution, entry.Verification = "skipped", "not_applicable"
						entry.Reason = "final visible runs prove this font slot is unused; the requirement and observations are retained"
						source["font_slot_evidence"] = map[string]any{"method": "FontSlotDefinitelyUnused", "slot": slot, "property_evidence": now.EffectiveStyle.PropertyEvidence[slot], "resolved_run_count": len(now.EffectiveStyle.RunStyles), "observed_value": entry.Actual}
					}
				}
				audit.Entries = append(audit.Entries, entry)
			}
		} else if !item.Apply {
			audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "role." + item.Role, NodeID: item.NodeID, Source: item.Evidence, Execution: "skipped", Verification: "review", Reason: item.Reason, Plan: &auditPlan})
		}
		if item.Flow != nil {
			if item.Flow.ReviewRequired {
				audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "flow.boundary_unresolved", NodeID: item.NodeID, Source: item.Flow.Evidence,
					Execution: "skipped", Verification: "review", Reason: "section or chapter boundary requires review", Plan: &auditPlan})
			}
			if item.Flow.KeepNext {
				ruleID, reason := "flow.toc_title_keep_next", "trusted TOC title and first entry remain one layout block"
				if item.ChapterGroup != nil {
					ruleID, reason = "flow.chapter_group_keep_next", "proven chapter heading group remains one layout block"
				}
				entry := workflowRuleTrace{RuleID: ruleID, NodeID: item.NodeID, Source: item.Flow.Evidence, Expected: true,
					Before: auditNodeProperty(old, "keep_next"), Written: auditNodeProperty(mid, "keep_next"), Actual: auditNodeProperty(now, "keep_next"), Plan: &auditPlan}
				auditTraceOutcome(&entry, true, reason)
				audit.Entries = append(audit.Entries, entry)
			}
			if item.Flow.PageBreakBefore {
				entry := workflowRuleTrace{RuleID: "flow.page_break_before", NodeID: item.NodeID, Source: item.Flow.Evidence, Expected: true, Before: auditPageBoundary(before, old), Written: auditPageBoundary(written, mid), Actual: auditPageBoundary(final, now), Plan: &auditPlan}
				auditTraceOutcome(&entry, item.Apply, item.Reason)
				audit.Entries = append(audit.Entries, entry)
			}
			if item.Flow.SectionBreakType != "" {
				audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "flow.section_break", NodeID: item.NodeID, Source: item.Flow.Evidence, Expected: item.Flow.SectionBreakType,
					Execution: "section_break_synthesized", Verification: "review", Reason: "section boundary, header relationships and numbering need joint verification; paragraph pagination is checked separately", Plan: &auditPlan})
			}
			if item.Flow.BlankParagraphsBefore > 0 {
				entry := workflowRuleTrace{RuleID: "flow.blank_paragraphs_before", NodeID: item.NodeID, Source: item.Flow.Evidence, Expected: item.Flow.BlankParagraphsBefore,
					Before: auditBlankParagraphsBefore(before, old), Written: auditBlankParagraphsBefore(written, mid), Actual: auditBlankParagraphsBefore(final, now), Plan: &auditPlan}
				auditTraceOutcome(&entry, item.Apply, item.Reason)
				audit.Entries = append(audit.Entries, entry)
			}
		}
	}
	// Keep every template rule visible, including those with no selected target.
	// Absence of a target is not evidence of compliance (nor proof it is required).
	for _, key := range sortedAuditKeys(rules.Styles) {
		if !used["style."+key] {
			audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "style." + key, Source: rules.Styles[key].Sources, Expected: rules.Styles[key], Execution: "not_targeted", Verification: "not_assessed", Reason: "no role-plan target; applicability not established"})
		}
	}
	for _, key := range sortedAuditKeys(rules.Sections) {
		rule := rules.Sections[key]
		entry := workflowRuleTrace{RuleID: "section." + key, Source: rule.DetectedFrom, Expected: rule, Execution: "not_targeted", Verification: "not_assessed", Reason: "no applicable section operation recorded"}
		for _, item := range plan {
			if item.Flow == nil || item.Flow.RuleKey != key {
				continue
			}
			entry.Execution = "see_node_flow_records"
			if rule.SectionBreak {
				// The corresponding node flow trace reports the actual pass/fail.
				entry.Verification, entry.Reason = "see_node_flow_records", "section break checked independently for each target"
			} else if rule.BlankParagraphsBefore > 0 {
				entry.Verification, entry.Reason = "see_node_flow_records", "blank paragraphs checked independently for each target"
			} else if rule.PageBreakBefore {
				// The corresponding node trace contains the actual pass/fail.
				entry.Verification, entry.Reason = "see_node_flow_records", "pagination checked independently for each target"
			}
		}
		audit.Entries = append(audit.Entries, entry)
	}
	// These package requirements have separate writers. Do not turn a generic
	// "OOXML readable" result into a per-requirement success without evidence.
	packageRules := map[string]any{"header": profile.Header, "header_first": profile.HeaderFirst, "header_even": profile.HeaderEven,
		"footer": profile.Footer, "footer_first": profile.FooterFirst, "footer_even": profile.FooterEven, "rule_pack": profile.RulePack}
	for _, key := range sortedAuditKeys(packageRules) {
		value := packageRules[key]
		if reflect.ValueOf(value).IsZero() {
			continue
		}
		fields, typ := reflect.ValueOf(value), reflect.TypeOf(value)
		for i := 0; i < fields.NumField(); i++ {
			if fields.Field(i).IsZero() {
				continue
			}
			property := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
			audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: key + "." + property, Source: rules.TemplateSHA, Expected: fields.Field(i).Interface(),
				Execution: "separate_package_writer", Verification: "review", Reason: "per-requirement package verification is not recorded; see OOXML and visual diagnostics"})
		}
	}
	// 统一补定位信息：entry 的 NodeID 是内部 ID，前端无法据此滚动到段落。
	// 这里一次性把最终快照上的 OfficePath / ParaID / Index / 章节 / 文本摘要
	// 回填到每条 entry，避免在每个构造点重复写。
	attachWorkflowTraceLocations(audit.Entries, final)
	for _, entry := range audit.Entries {
		if entry.Verification == "fail" || entry.Verification == "review" {
			audit.NeedsReview = true
		}
	}
	audit.Compliance = evaluateStructuredComplianceWithPlan("final", final, rules, visual, plan)
	for _, decision := range audit.Compliance {
		if decision.Decision != compliance.Pass {
			audit.NeedsReview = true
		}
	}
	return audit
}

// attachWorkflowTraceLocations 把最终快照上的定位信息回填到审计条目。
// 只在 NodeID 能唯一匹配最终快照时回填，匹配不到就留空——
// 宁可让前端显示「位置未知」，也不要给出一个错误的段落号。
func attachWorkflowTraceLocations(entries []workflowRuleTrace, final paperast.Snapshot) {
	if len(entries) == 0 {
		return
	}
	byID := make(map[string]paperast.Node, len(final.Nodes))
	for _, node := range final.Nodes {
		if node.NodeID == "" {
			continue
		}
		byID[strings.ToLower(node.NodeID)] = node
	}
	for i := range entries {
		entry := &entries[i]
		if entry.NodeID == "" {
			continue
		}
		node, ok := byID[strings.ToLower(entry.NodeID)]
		if !ok {
			continue
		}
		entry.OfficePath = node.OfficePath
		entry.ParaID = node.ParaID
		entry.ParaIndex = node.Index
		entry.Section = node.SemanticRole
		entry.TextPreview = workflowTextPreview(node.Text, 60)
	}
}

// workflowTextPreview 生成节点文本摘要。审计条目会被存进 JSONB，
// 整段正文会让库和响应都膨胀，这里只留前 limit 个字符。
func isUnusedNonExplicitFontBlock(rule templateprofile.StyleRule, property string, node *paperast.Node) bool {
	return templateapply.IsUnusedNonExplicitFontBlock(rule, property, node)
}

func workflowTextPreview(text string, limit int) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || limit <= 0 {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= limit {
		return trimmed
	}
	return string(runes[:limit]) + "…"
}

func auditTraceOutcome(entry *workflowRuleTrace, apply bool, reason string) {
	entry.Execution = "writer_observed"
	if entry.Written == nil {
		entry.Execution = "write_unobserved"
	} else if reflect.DeepEqual(entry.Before, entry.Written) {
		entry.Execution = "unchanged"
	}
	if !apply {
		entry.Execution = "skipped"
	}
	entry.Verification = "pass"
	switch {
	case entry.Actual == nil:
		entry.Verification, entry.Reason = "review", "final node or property could not be resolved"
	case !reflect.DeepEqual(entry.Expected, entry.Actual):
		entry.Verification, entry.Reason = "fail", "final value differs from planned requirement"
		if !apply {
			entry.Verification, entry.Reason = "review", reason
		} else if reflect.DeepEqual(entry.Expected, entry.Written) {
			entry.Reason = "writer produced expected value but a later stage changed it"
		}
	}
}

// Match stable IDs first. A unique unchanged text is a conservative fallback
// for legacy serializers; never fall back to a shifted paragraph index.
func auditNode(snapshot, source paperast.Snapshot, id string) *paperast.Node {
	return auditNodeWithTOCRepairs(snapshot, source, id, nil)
}

func auditNodeWithTOCRepairs(snapshot, source paperast.Snapshot, id string, tocTitleRepairs []paperast.TOCTitleRepair) *paperast.Node {
	var original *paperast.Node
	text := ""
	for _, node := range source.Nodes {
		if strings.EqualFold(node.NodeID, id) {
			text = node.Text
			original = &node
			break
		}
	}
	for i := range snapshot.Nodes {
		if strings.EqualFold(snapshot.Nodes[i].NodeID, id) && snapshot.Nodes[i].Text == text {
			return &snapshot.Nodes[i]
		}
	}
	// A verified numeric or authorized punctuation TOC cache update changes
	// visible TOC link text or fallback text IDs. Retain identity only through
	// the same unique internal link and either unchanged or repair-authorized title.
	if original != nil && original.SemanticRole == "toc_entry" && original.TOCLinkText != "" && len(original.HyperlinkAnchors) == 1 {
		allowedTitles := map[string]bool{original.TOCLinkText: true}
		for _, r := range tocTitleRepairs {
			if strings.EqualFold(r.NodeID, original.NodeID) && r.Anchor == original.HyperlinkAnchors[0] && r.BeforeTitle == original.TOCLinkText && r.AfterTitle != "" {
				allowedTitles[r.AfterTitle] = true
			}
		}
		var match *paperast.Node
		for i := range snapshot.Nodes {
			n := &snapshot.Nodes[i]
			if n.SemanticRole == "toc_entry" && n.SourcePart == original.SourcePart && allowedTitles[n.TOCLinkText] && len(n.HyperlinkAnchors) == 1 && n.HyperlinkAnchors[0] == original.HyperlinkAnchors[0] {
				if match != nil {
					return nil
				}
				match = n
			}
		}
		if match != nil {
			return match
		}
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var match *paperast.Node
	for i := range snapshot.Nodes {
		node := &snapshot.Nodes[i]
		if node.SourcePart == "word/document.xml" && node.Text == text {
			if match != nil {
				return nil
			}
			match = node
		}
	}
	return match
}

func auditStyleProperties(style *templateprofile.StyleRule) map[string]any {
	result := map[string]any{}
	if style == nil {
		return result
	}
	v, typ := reflect.ValueOf(*style), reflect.TypeOf(*style)
	for i := 0; i < v.NumField(); i++ {
		field := typ.Field(i)
		if field.Tag.Get("audit") == "-" {
			continue
		}
		key := strings.Split(field.Tag.Get("json"), ",")[0]
		if field.Type.Kind() == reflect.String && field.Name != "Label" && v.Field(i).String() != "" {
			result[key] = v.Field(i).String()
		}
		if field.Type.Kind() == reflect.Bool && !strings.HasSuffix(field.Name, "Set") {
			set := v.FieldByName(field.Name + "Set")
			if set.IsValid() && set.Bool() {
				result[key] = v.Field(i).Bool()
			}
		}
	}
	return result
}

func auditNodeProperty(node *paperast.Node, key string) any {
	if node == nil {
		return nil
	}
	return auditStyleProperties(node.EffectiveStyle)[key]
}

func auditPageBreak(node *paperast.Node) any {
	if node == nil {
		return nil
	}
	return node.PageBreakBefore
}

// auditBlankParagraphsBefore counts the consecutive blank paragraphs that
// immediately precede the target in the given snapshot.
func auditBlankParagraphsBefore(snapshot paperast.Snapshot, node *paperast.Node) any {
	if node == nil {
		return nil
	}
	byIndex := map[int]*paperast.Node{}
	for i := range snapshot.Nodes {
		n := &snapshot.Nodes[i]
		if n.SourcePart == node.SourcePart {
			byIndex[n.Index] = n
		}
	}
	count := 0
	for i := node.Index - 1; ; i-- {
		prev, ok := byIndex[i]
		if !ok || prev.NodeType != "paragraph" || strings.TrimSpace(prev.Text) != "" || prev.PageSectionID != node.PageSectionID {
			break
		}
		count++
	}
	return count
}

func auditPageBoundary(snapshot paperast.Snapshot, node *paperast.Node) any {
	if node == nil || node.PageBreakBefore {
		return auditPageBreak(node)
	}
	byIndex := map[int]*paperast.Node{}
	for i := range snapshot.Nodes {
		previous := &snapshot.Nodes[i]
		if previous.SourcePart == node.SourcePart && previous.ParentNodeID == "" {
			byIndex[previous.Index] = previous
		}
	}
	for i := node.Index - 1; i >= 0; i-- {
		previous, ok := byIndex[i]
		if !ok {
			return false
		}
		if previous.PageSectionID != node.PageSectionID {
			for _, section := range snapshot.Sections {
				if section.ID == node.PageSectionID {
					return section.BreakType == "nextPage" || section.BreakType == "oddPage" || section.BreakType == "evenPage"
				}
			}
			return false
		}
		if previous.NodeType != "paragraph" || strings.TrimSpace(previous.Text) != "" {
			return false
		}
		if previous.PageBreakBefore {
			return true
		}
	}
	return false
}

func sortedAuditKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func attachWorkflowRuleAudit(result *workflow.RunResult, audit workflowRuleAudit) error {
	data, err := json.Marshal(audit)
	if err != nil {
		return fmt.Errorf("marshal final rule audit: %w", err)
	}
	result.VerifyResult.RuleAudit = data
	if audit.NeedsReview {
		result.Status = workflow.StatusManualReview
		result.VerifyResult.Passed = false
		result.VerifyResult.ComplianceStatus = "review_required"
		result.VerifyResult.ComplianceReason = "final rule audit contains failed or unverified requirements"
		result.VerifyResult.Warnings = append(result.VerifyResult.Warnings, verify.Issue{Kind: "rule_audit_review", Severity: "warning", Message: result.VerifyResult.ComplianceReason})
	}
	return nil
}

// summarizeRuleAuditForLog 输出精简的规则审计状态汇总与前 20 条异常摘要，
// 避免每次 RunJob 同步序列化并刷写数十 MB 完整 JSON 到磁盘日志。
func summarizeRuleAuditForLog(audit workflowRuleAudit) string {
	counts := map[string]int{}
	type compactIssue struct {
		RuleID       string `json:"rule_id"`
		NodeID       string `json:"node_id,omitempty"`
		Verification string `json:"verification"`
		Reason       string `json:"reason,omitempty"`
	}
	issues := make([]compactIssue, 0, 20)
	for _, e := range audit.Entries {
		counts[e.Verification]++
		if e.Verification != "pass" && e.Verification != "not_applicable" && e.Verification != "not_assessed" && len(issues) < 20 {
			issues = append(issues, compactIssue{
				RuleID:       e.RuleID,
				NodeID:       e.NodeID,
				Verification: e.Verification,
				Reason:       e.Reason,
			})
		}
	}
	payload := map[string]any{
		"version":       audit.Version,
		"writer":        audit.Writer,
		"output_sha256": audit.OutputSHA,
		"visual_status": audit.VisualStatus,
		"needs_review":  audit.NeedsReview,
		"entry_total":   len(audit.Entries),
		"counts":        counts,
		"sample_issues": issues,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprintf(`{"entry_total":%d,"needs_review":%t}`, len(audit.Entries), audit.NeedsReview)
	}
	return string(raw)
}
