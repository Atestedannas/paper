package roleclassify

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

type Client interface{ ChatCompletion(string) (string, error) }

type Assignment struct {
	TOCTarget    *paperast.TOCTargetRelation   `json:"tocTarget,omitempty"`
	ChapterGroup *paperast.ChapterHeadingGroup `json:"chapterGroup,omitempty"`
	TOCIdentity  string                        `json:"-"`
	LogicalLevel int                           `json:"-"`
	ContextKey   string                        `json:"-"`
	ReviewReason string                        `json:"-"`
	Text         string                        `json:"-"`
	NodeID       string                        `json:"nodeId"`
	Role         string                        `json:"role"`
	Confidence   float64                       `json:"confidence"`
	Evidence     []string                      `json:"evidence,omitempty"`
	Trusted      bool                          `json:"-"`
	Index        int                           `json:"-"`
}

// ClassifyStructured is the production LLM boundary. It submits only short,
// ambiguous candidate nodes with local OOXML evidence, never the entire paper.
// Classify remains for compatibility with historical callers/tests.
func ClassifyStructured(ctx context.Context, client Client, nodes []paperast.Node) ([]Assignment, error) {
	return ClassifyStructuredWithEvidence(ctx, client, nodes, nil)
}

func roleArbitrationBudget() int {
	if raw := strings.TrimSpace(os.Getenv("PAPER_ROLE_ARBITRATION_BUDGET")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 48
}

func selectUniformArbitrationRequests(all []evidence.Request, budget int) []evidence.Request {
	if budget <= 0 || len(all) <= budget {
		return all
	}
	if budget == 1 {
		return []evidence.Request{all[0]}
	}
	selected := make([]evidence.Request, 0, budget)
	for i := 0; i < budget; i++ {
		idx := i * (len(all) - 1) / (budget - 1)
		selected = append(selected, all[idx])
	}
	return selected
}

// ClassifyStructuredWithEvidence uses pre-format PDF coordinates as a
// structural cue while keeping font/size observations out of role decisions.
// Valid assignments are returned even when other subjects fail validation.
func ClassifyStructuredWithEvidence(ctx context.Context, client Client, nodes []paperast.Node, pdfEvidenceByNode map[string][]evidence.Item) ([]Assignment, error) {
	if ctx == nil || client == nil {
		return nil, fmt.Errorf("role classifier context or client is nil")
	}
	allRequests := make([]evidence.Request, 0, 48)
	for i, node := range nodes {
		if !needsSemanticArbitration(node) {
			continue
		}
		if request, ok := evidence.RoleRequestWithEvidence(nodes, i, "student-paper", pdfEvidenceByNode[node.NodeID]); ok {
			allRequests = append(allRequests, request)
		}
	}
	if len(allRequests) == 0 {
		return nil, nil
	}
	budget := roleArbitrationBudget()
	requests := selectUniformArbitrationRequests(allRequests, budget)
	if len(allRequests) > len(requests) {
		log.Printf("[roleclassify] semantic arbitration candidates=%d exceeds budget=%d; uniformly sampled across document", len(allRequests), budget)
	}
	assignments := make([]Assignment, 0, len(requests))
	var failures []string
	for _, request := range requests {
		payload, err := json.Marshal(request)
		if err != nil {
			return nil, err
		}
		prompt := `You classify exactly one thesis node subject from structured evidence. Return JSON only. Do not invent format values. A source_evidence_ids item must be copied from this subject's evidence. If evidence is insufficient choose unknown.
Allowed roles: ` + documentrole.Names + `.
Format: {"node_id":"...","role":"...","confidence":0.0,"source_evidence_ids":["ev:subject"],"uncertainties":[]}
Subject:
` + string(payload)
		response, err := client.ChatCompletion(prompt)
		if err != nil {
			// 非致命上游失败（如 DeepSeek SSE 空响应/超时）只影响当前节点：
			// 保留该节点的确定性角色并继续其余节点，成功候选照常返回给上层
			// 合并，避免单个弱信号把整批 LLM 增强全部吞掉（此前一处失败即
			// return nil, err）。失败以汇总错误的形式上交，外层据此记录日志。
			log.Printf("[roleclassify] node %s arbitration failed: %v; keeping deterministic role", request.Subject.NodeID, err)
			failures = append(failures, fmt.Sprintf("node=%s: %v", request.Subject.NodeID, err))
			continue
		}
		response = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(response), "```json"), "```"), "```"))
		var candidate evidence.CandidateRole
		if err := json.Unmarshal([]byte(response), &candidate); err != nil {
			failures = append(failures, fmt.Sprintf("node=%s: structured role classifier invalid JSON: %v", request.Subject.NodeID, err))
			continue
		}
		if candidate.NodeID != request.Subject.NodeID {
			failures = append(failures, fmt.Sprintf("node=%s: structured role classifier returned an unrequested node %q", request.Subject.NodeID, candidate.NodeID))
			continue
		}
		if !documentrole.Valid(candidate.Role) {
			failures = append(failures, fmt.Sprintf("node=%s: structured role classifier returned invalid role %q", request.Subject.NodeID, candidate.Role))
			continue
		}
		if err := evidence.ValidateRoleCandidate(request, candidate); err != nil {
			failures = append(failures, fmt.Sprintf("node=%s: %v", request.Subject.NodeID, err))
			continue
		}
		evidenceRefs := make([]string, 0, len(candidate.SourceEvidenceIDs)+1)
		for _, id := range candidate.SourceEvidenceIDs {
			evidenceRefs = append(evidenceRefs, "deepseek_evidence:"+id)
		}
		if len(candidate.Uncertainties) > 0 {
			evidenceRefs = append(evidenceRefs, "deepseek_uncertainty:"+strings.Join(candidate.Uncertainties, " | "))
		}
		assignments = append(assignments, Assignment{NodeID: candidate.NodeID, Role: candidate.Role, Confidence: candidate.Confidence, Evidence: evidenceRefs})
	}
	if len(failures) > 0 {
		return assignments, fmt.Errorf("%d/%d role arbitration requests failed: %s", len(failures), len(requests), strings.Join(failures, "; "))
	}
	return assignments, nil
}

func protectedRoleEvidence(node paperast.Node) bool {
	for _, item := range node.Evidence {
		if item == "review:template_content" || item == "review:frontmatter_contract" || item == "review:translation_contract" || item == "review:inline_math_paragraph" || item == "ooxml:inline_math_body_prose" || item == "regex:caption_reference_prose" {
			return true
		}
	}
	return false
}

func needsSemanticArbitration(node paperast.Node) bool {
	if protectedRoleEvidence(node) {
		return false
	}
	if node.NodeType != "paragraph" || strings.TrimSpace(node.Text) == "" || node.SectionID == "toc" || (node.SourcePart != "" && node.SourcePart != "word/document.xml") {
		return false
	}
	// Do not ask the model to relabel reliable deterministic markers. For weak
	// short paragraphs, however, the format may be wrong and role still matters.
	if node.Confidence >= .9 && node.SemanticRole != "body_paragraph" {
		return false
	}
	return len([]rune(strings.TrimSpace(node.Text))) <= 100
}

type ValidationIssue struct {
	NodeID  string `json:"nodeId"`
	Message string `json:"message"`
}

type inputNode struct {
	NodeID      string `json:"nodeId"`
	Text        string `json:"text"`
	CurrentRole string `json:"currentRole"`
	Level       int    `json:"level,omitempty"`
	Section     string `json:"section,omitempty"`
	Index       int    `json:"index"`
}

// Classify is intentionally disabled. Its historical implementation serialized
// all document nodes into one prompt; callers must use ClassifyStructured.
func Classify(ctx context.Context, client Client, nodes []paperast.Node) ([]Assignment, error) {
	return nil, fmt.Errorf("unbounded role classification is disabled; use ClassifyStructured")
}

// Freeze converts the final, sequence-arbitrated AST into the single semantic
// plan consumed by the formatter. Body text becomes actionable only after a
// section boundary has established its context.
func Freeze(nodes []paperast.Node) []Assignment {
	nodes = paperast.ResolveTOCTargetRelations(nodes)
	nodes = paperast.ResolveChapterHeadingGroups(nodes)
	result := make([]Assignment, 0, len(nodes))
	contexts := paperast.ParagraphContextKeys(nodes)
	abstractBodyRole := "abstract_body"
	for _, node := range nodes {
		if node.NodeType != "paragraph" || strings.TrimSpace(node.NodeID) == "" || (node.SourcePart != "" && node.SourcePart != "word/document.xml") {
			continue
		}
		role := node.SemanticRole
		if role == "abstract_cn" {
			abstractBodyRole = "abstract_body"
		} else if role == "abstract_en" || role == "abstract_en_title" {
			abstractBodyRole = "abstract_en_body"
		}
		switch role {
		case "heading":
			if node.LogicalLevel < 1 || node.LogicalLevel > 4 {
				continue
			}
			role = fmt.Sprintf("heading_%d", node.LogicalLevel)
		case "body_paragraph":
			switch node.SectionID {
			case "body", "translation":
				role = "body"
			case "abstract":
				role = abstractBodyRole
			case "references":
				role = "references"
			case "acknowledgements":
				role = "acknowledgements"
			case "appendix":
				role = "appendix"
			default:
				continue
			}
		case "blank", "table", "header", "footer":
			continue
		}
		evidence := append([]string(nil), node.Evidence...)
		evidence = append(evidence, "deterministic:frozen_ast")
		reviewReason := ""
		if node.SectionID == "translation" {
			reviewReason = "translation_contract_missing_preserve_original"
		}
		if role == "toc_entry" && node.LogicalLevel == 0 {
			reviewReason = "toc_level_unresolved_preserve_original"
		}
		if role == documentrole.Unknown || !documentrole.Valid(role) {
			role = documentrole.Unknown
			reviewReason = "unknown_role_preserve_original"
		}
		for _, item := range node.Evidence {
			if item == "review:template_content" || item == "review:frontmatter_contract" {
				reviewReason = "protected_template_or_frontmatter_preserve_original"
			}
			if item == "review:mixed_textbox_paragraph" {
				reviewReason = "mixed_textbox_paragraph_preserve_original"
			}
			if strings.HasPrefix(item, "deepseek_uncertainty:") {
				reviewReason = "uncertain_role_preserve_original"
			}
		}
		if role == "body" && node.EffectiveStyle != nil {
			if node.EffectiveStyle.BoldEvidence == "mixed_run_emphasis" || node.EffectiveStyle.ItalicEvidence == "mixed_run_emphasis" {
				reviewReason = "mixed_body_emphasis_preserve_original"
			}
			for name, property := range node.EffectiveStyle.PropertyEvidence {
				if property.State == "mixed" {
					if (name == "FontCS" || name == "FontCSTheme" || name == "ComplexSizeHalfPt") &&
						templateprofile.ComplexScriptSlotDefinitelyUnused(node.EffectiveStyle.RunStyles) {
						continue
					}
					reviewReason = "mixed_body_formatting_preserve_original"
				}
				if property.Source == "invalid_or_missing_style" {
					reviewReason = "unresolved_body_style_preserve_original"
					break
				}
			}
		}
		result = append(result, Assignment{
			TOCTarget:    node.TOCTarget,
			ChapterGroup: node.ChapterGroup,
			TOCIdentity:  paperast.TOCEntryIdentity(node),
			ContextKey:   contexts[node.Index], LogicalLevel: node.LogicalLevel,
			NodeID: node.NodeID, Role: role, Confidence: node.Confidence, Text: node.Text,
			Evidence: evidence, Trusted: reviewReason == "", Index: node.Index, ReviewReason: reviewReason,
		})
	}
	return result
}

// Merge keeps deterministic high-confidence roles and only accepts a model
// candidate when it is sufficiently confident. Unknown candidates preserve the
// original role and therefore never trigger a generic body-format fallback.
func Merge(nodes []paperast.Node, assignments []Assignment, threshold float64) []paperast.Node {
	if threshold <= 0 {
		threshold = 0.85
	}
	byID := make(map[string]Assignment, len(assignments))
	for _, assignment := range assignments {
		byID[assignment.NodeID] = assignment
	}
	original := append([]paperast.Node(nil), nodes...)
	result := append([]paperast.Node(nil), nodes...)
	for i := range result {
		if protectedRoleEvidence(result[i]) {
			continue
		}
		candidate, ok := byID[result[i].NodeID]
		if !ok || !documentrole.Valid(candidate.Role) || math.IsNaN(candidate.Confidence) || math.IsInf(candidate.Confidence, 0) || candidate.Confidence > 1 || candidate.Confidence < threshold || candidate.Role == "unknown" {
			continue
		}
		if result[i].Confidence >= 0.9 && result[i].SemanticRole != "body_paragraph" {
			continue
		}
		uncertain := candidate.ReviewReason != ""
		for _, item := range candidate.Evidence {
			uncertain = uncertain || strings.HasPrefix(item, "deepseek_uncertainty:")
		}
		if uncertain {
			result[i].Evidence = append(append([]string(nil), result[i].Evidence...), "deepseek_uncertainty:role_candidate_requires_review")
			continue // A disputed heading must not change following section roles.
		}
		role, level := normalizeRole(candidate.Role)
		result[i].SemanticRole = role
		if level > 0 {
			result[i].LogicalLevel = level
		}
		result[i].Confidence = candidate.Confidence
		result[i].Evidence = append([]string{"deepseek:role"}, candidate.Evidence...)
	}
	// Lightweight sequence arbitration: an isolated model decision must not
	// create two adjacent chapter-level headings or reopen body sections after
	// references/acknowledgements have started.
	for i := range result {
		if result[i].SemanticRole != "heading" {
			continue
		}
		if i > 0 && result[i].LogicalLevel == 1 && result[i-1].SemanticRole == "heading" && result[i-1].LogicalLevel == 1 {
			result[i] = original[i]
		}
		if i > 0 && (result[i-1].SectionID == "references" || result[i-1].SectionID == "acknowledgements") {
			result[i] = original[i]
		}
	}
	return result
}

// EnforceDocumentTree applies whole-document ordering and heading-parent
// constraints after all local classifiers have voted. Invalid nodes become
// unknown so the formatter preserves their original OOXML for review.
func EnforceDocumentTree(nodes []paperast.Node) []paperast.Node {
	result := append([]paperast.Node(nil), nodes...)
	section, sectionRank := "cover", 0
	var headings []paperast.Node
	var lastAcceptedHeading *paperast.Node
	for i := range result {
		node := &result[i]
		if node.NodeType != "paragraph" || (node.SourcePart != "" && node.SourcePart != "word/document.xml") {
			continue
		}
		node.ParentNodeID = ""
		nextSection, nextRank := sectionForRole(*node, section, sectionRank)
		if nextRank < sectionRank && !(nextRank >= 4 && sectionRank >= 4) {
			invalidateTreeNode(node, "tree:section_regression")
			continue
		}
		if nextSection != section {
			headings = nil
			lastAcceptedHeading = nil
		}
		section, sectionRank = nextSection, nextRank
		if node.SemanticRole == "heading" {
			level := node.LogicalLevel
			if number := headingNumber(*node); len(number) > 0 && len(number) != level {
				invalidateTreeNode(node, "tree:number_depth_conflict")
				continue
			}
			// Work on a candidate stack; rejected headings must not change the
			// parent of subsequent valid content.
			parentCount := len(headings)
			for parentCount > 0 && headings[parentCount-1].LogicalLevel >= level {
				parentCount--
			}
			if level < 1 || level > 4 {
				invalidateTreeNode(node, "tree:missing_heading_parent")
				continue
			}
			skippedOK := false
			if level > 1 && (parentCount == 0 || headings[parentCount-1].LogicalLevel != level-1) {
				// 放行两类真实高频合规场景：
				// 1. 已有合法上层父标题且编号合法起始/连续递增的跳级（如 1 绪论 -> 1.1.1 -> 1.1.2）；
				// 2. 附录区内的规范附录子标题（如 A.1 实验补充数据）。
				if parentCount > 0 && isValidSkippedHeading(*node, headings[parentCount-1], lastAcceptedHeading) {
					node.Evidence = append(node.Evidence, "tree:skipped_level_preserved")
					skippedOK = true
				} else if section == "appendix" && level == 2 && isAppendixSubheadingText(node.Text) {
					node.Evidence = append(node.Evidence, "tree:appendix_subheading_preserved")
				} else {
					invalidateTreeNode(node, "tree:missing_heading_parent")
					continue
				}
			}
			if parentCount > 0 && !matchingHeadingParent(headings[parentCount-1], *node) {
				if skippedOK || isValidSkippedHeading(*node, headings[parentCount-1], lastAcceptedHeading) {
					// 已由跳级分支校验过父章号前缀一致且编号起始/连续合法
				} else {
					invalidateTreeNode(node, "tree:number_parent_conflict")
					continue
				}
			}
			headings = headings[:parentCount]
			if parentCount > 0 {
				node.ParentNodeID = headings[parentCount-1].NodeID
			}
			node.SectionID = section
			headings = append(headings, *node)
			acceptedCopy := *node
			lastAcceptedHeading = &acceptedCopy
		} else if len(headings) > 0 && section == "body" && (node.SemanticRole == "body_paragraph" || node.SemanticRole == "table_caption" || node.SemanticRole == "figure_caption") {
			node.ParentNodeID = headings[len(headings)-1].NodeID
		}
		if node.SemanticRole == "body_paragraph" || node.SemanticRole == "references" || node.SemanticRole == "acknowledgements" {
			node.SectionID = section
		}
	}
	return result
}

func sectionForRole(node paperast.Node, current string, rank int) (string, int) {
	for _, item := range node.Evidence {
		if item == "review:frontmatter_contract" && node.SectionID == "cover" {
			return "cover", 0
		}
	}
	if node.SectionID == "translation" {
		return "translation", 6
	}
	switch node.SemanticRole {
	case "abstract_cn", "abstract_en", "abstract_title", "abstract_body", "abstract_en_body":
		return "abstract", 1
	case "toc_title", "toc_entry":
		return "toc", 2
	case "heading":
		if node.LogicalLevel == 1 {
			return "body", 3
		}
	case "references_title", "references":
		return "references", 4
	case "acknowledgements_title", "acknowledgements":
		return "acknowledgements", 5
	case "appendix_title", "appendix":
		return "appendix", 6
	}
	return current, rank
}

func invalidateTreeNode(node *paperast.Node, evidence string) {
	node.SemanticRole = "unknown"
	node.LogicalLevel = 0
	if node.Confidence > 0.5 {
		node.Confidence = 0.5
	}
	node.Evidence = append(node.Evidence, evidence)
}

func isValidSkippedHeading(node, parent paperast.Node, prevAccepted *paperast.Node) bool {
	if parent.LogicalLevel < 1 || node.LogicalLevel <= parent.LogicalLevel {
		return false
	}
	// 仅对具备原生 Word 标题样式/大纲级别/目录锚点强证据的跳级标题放行，避免把无样式孤立跳级误判为合法标题
	hasStrongHeadingEvidence := false
	for _, ev := range node.Evidence {
		if ev == "ooxml:effective_outline_level" || ev == "ooxml:heading_style" || ev == "ooxml:toc_target" || strings.HasPrefix(ev, "toc_target:") {
			hasStrongHeadingEvidence = true
			break
		}
	}
	if !hasStrongHeadingEvidence {
		return false
	}
	pNum := headingNumber(parent)
	cNum := headingNumber(node)
	if len(pNum) == 0 || len(cNum) != node.LogicalLevel || len(cNum) <= len(pNum) {
		return false
	}
	for i := range pNum {
		if pNum[i] != cNum[i] {
			return false
		}
	}
	// 条件 1：合法跳级起点（跳级新增的各级编号全部为 1，例如 1 -> 1.1.1、2 -> 2.1.1）
	allOnes := true
	for i := len(pNum); i < len(cNum); i++ {
		if strings.TrimSpace(cNum[i]) != "1" {
			allOnes = false
			break
		}
	}
	if allOnes {
		return true
	}
	// 条件 2：合法跳级连续兄弟（如 1.1.1 -> 1.1.2）
	if prevAccepted != nil && prevAccepted.LogicalLevel == node.LogicalLevel {
		prevNum := headingNumber(*prevAccepted)
		if len(prevNum) == len(cNum) {
			samePrefix := true
			for i := 0; i < len(cNum)-1; i++ {
				if prevNum[i] != cNum[i] {
					samePrefix = false
					break
				}
			}
			if samePrefix {
				prevLast, err1 := strconv.Atoi(strings.TrimSpace(prevNum[len(prevNum)-1]))
				curLast, err2 := strconv.Atoi(strings.TrimSpace(cNum[len(cNum)-1]))
				if err1 == nil && err2 == nil && curLast == prevLast+1 {
					return true
				}
			}
		}
	}
	return false
}

func isAppendixSubheadingText(text string) bool {
	t := strings.TrimSpace(text)
	if len(t) < 4 {
		return false
	}
	// 匹配 A.1 ... 或 B.2 ... 或 附录A.1 ...
	if t[0] >= 'A' && t[0] <= 'Z' && t[1] == '.' && t[2] >= '0' && t[2] <= '9' {
		return true
	}
	return strings.HasPrefix(t, "附表") || strings.HasPrefix(t, "附图") || strings.HasPrefix(t, "附录")
}

// EffectiveAssignments reflects sequence arbitration, so the formatter never
// applies a candidate that the state constraints rejected.
func EffectiveAssignments(nodes []paperast.Node, candidates []Assignment) []Assignment {
	byID := make(map[string]Assignment, len(candidates))
	for _, candidate := range candidates {
		byID[candidate.NodeID] = candidate
	}
	result := make([]Assignment, 0, len(candidates))
	for _, node := range nodes {
		candidate, ok := byID[node.NodeID]
		if !ok || node.Confidence != candidate.Confidence {
			continue
		}
		accepted := false
		for _, evidence := range node.Evidence {
			if evidence == "deepseek:role" {
				accepted = true
				break
			}
		}
		if !accepted {
			continue
		}
		role := node.SemanticRole
		if role == "heading" {
			role = fmt.Sprintf("heading_%d", node.LogicalLevel)
		}
		if role == "body_paragraph" {
			role = "body"
		}
		candidate.Role = role
		result = append(result, candidate)
	}
	return result
}

func Validate(nodes []paperast.Node, assignments []Assignment) []ValidationIssue {
	byID := make(map[string]paperast.Node, len(nodes))
	for _, node := range nodes {
		byID[node.NodeID] = node
	}
	issues := []ValidationIssue{}
	for _, assignment := range assignments {
		node, ok := byID[assignment.NodeID]
		if !ok {
			issues = append(issues, ValidationIssue{assignment.NodeID, "stable node missing after formatting"})
			continue
		}
		want, level := normalizeRole(assignment.Role)
		mismatch := false
		if want == "heading" {
			mismatch = node.SemanticRole != "heading" || (level > 0 && node.LogicalLevel != level)
		} else if want == "body_paragraph" {
			mismatch = node.SemanticRole == "heading"
		}
		if mismatch {
			issues = append(issues, ValidationIssue{assignment.NodeID, fmt.Sprintf("role changed after formatting: want %s/%d got %s/%d", want, level, node.SemanticRole, node.LogicalLevel)})
		}
	}
	return issues
}

func normalizeRole(role string) (string, int) {
	return documentrole.AST(role)
}
