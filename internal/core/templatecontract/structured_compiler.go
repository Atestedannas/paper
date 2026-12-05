package templatecontract

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/evidence"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// CandidateOutcome is an auditable result of one bounded LLM rule proposal.
// It never changes a deterministic OOXML value when the two disagree.
type CandidateOutcome struct {
	Role      string                 `json:"role"`
	Candidate evidence.CandidateRule `json:"candidate,omitempty"`
	Applied   bool                   `json:"applied"`
	Reason    string                 `json:"reason,omitempty"`
}

// CompileStructuredCandidates asks the model about one role at a time.  Each
// request contains a sample node, local instruction text and typed OOXML
// observations; it intentionally never serializes the entire template.
func CompileStructuredCandidates(ctx context.Context, client evidence.Client, documentID string, template paperast.Snapshot, rules RuleSet, pdfEvidenceByNode map[string][]evidence.Item) (RuleSet, []CandidateOutcome) {
	if client == nil {
		return rules, nil
	}
	if rules.Evidence == nil {
		rules.Evidence = map[string]string{}
	}
	roles := make([]string, 0, len(rules.Styles))
	for role := range rules.Styles {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	outcomes := make([]CandidateOutcome, 0, len(roles))
	for _, role := range roles {
		if len(outcomes) == 16 { // hard document budget; never turn this into a full-document prompt
			break
		}
		node, ok := sampleNode(role, template.Nodes)
		if !ok {
			continue
		}
		request := evidence.CompileRuleRequest(documentID, role, roleVariant(role, node.Text), node.NodeID, node.Text, roleEvidence(role, rules.Styles[role], node, template.Nodes, pdfEvidenceByNode))
		candidate, err := evidence.CompileRule(ctx, client, request)
		if err != nil {
			if rules.Evidence == nil {
				rules.Evidence = map[string]string{}
			}
			// 区分“模型否决候选”与“LLM 服务暂时不可用”：空 SSE/超时属于后者，
			// 保留 local 提取值并记录可解释的降级原因，而不是模棱两可地标
			// rejected（后者会让后续排查误以为模型明确拒绝该字段）。
			reason, key := "rejected: "+err.Error(), "candidate_rejected."+role
			if evidence.IsLLMTransportFailure(err) {
				reason, key = "llm_unavailable: "+err.Error(), "candidate_llm_unavailable."+role
			}
			rules.Evidence[key] = err.Error()
			outcomes = append(outcomes, CandidateOutcome{Role: role, Reason: reason})
			continue
		}
		outcome := CandidateOutcome{Role: role, Candidate: candidate}
		if candidate.Confidence < .85 {
			outcome.Reason = "review_required: candidate confidence below 0.85"
			rules.Evidence["candidate_review."+candidate.RuleID] = outcome.Reason
			outcomes = append(outcomes, outcome)
			continue
		}
		if conflict := candidateConflict(rules.Styles[role], candidate); conflict != "" {
			outcome.Reason = "conflict: " + conflict
			rules.Evidence["candidate_conflict."+candidate.RuleID] = outcome.Reason
			outcomes = append(outcomes, outcome)
			continue
		}
		updated, applyErr := ApplyCandidateRule(rules, request, candidate)
		if applyErr != nil {
			outcome.Reason = "rejected: " + applyErr.Error()
		} else {
			rules, outcome.Applied = updated, true
		}
		outcomes = append(outcomes, outcome)
	}
	return rules, outcomes
}

func roleVariant(role, text string) string {
	if role != "heading_1" && role != "heading_2" && role != "heading_3" {
		return ""
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "\u4e00") || strings.HasPrefix(trimmed, "\u4e8c") || strings.HasPrefix(trimmed, "\u4e09") || strings.HasPrefix(trimmed, "\u56db") || strings.HasPrefix(trimmed, "\u4e94") || strings.HasPrefix(trimmed, "\u516d") || strings.HasPrefix(trimmed, "\u4e03") || strings.HasPrefix(trimmed, "\u516b") || strings.HasPrefix(trimmed, "\u4e5d") || strings.HasPrefix(trimmed, "\u5341") || strings.HasPrefix(trimmed, "(") {
		return "humanities"
	}
	if trimmed[0] >= '0' && trimmed[0] <= '9' {
		return "science"
	}
	return ""
}

func sampleNode(role string, nodes []paperast.Node) (paperast.Node, bool) {
	abstractRole := "abstract_body"
	for _, node := range nodes {
		if node.NodeType != "paragraph" || strings.TrimSpace(node.Text) == "" || (node.SourcePart != "" && node.SourcePart != "word/document.xml") {
			continue
		}
		actual := node.SemanticRole
		if actual == "abstract_cn" || actual == "abstract_title" {
			abstractRole = "abstract_body"
		} else if actual == "abstract_en" {
			abstractRole = "abstract_en_body"
		}
		if actual == "heading" && node.LogicalLevel > 0 {
			actual = "heading_" + strconv.Itoa(node.LogicalLevel)
		}
		if actual == "body_paragraph" {
			switch node.SectionID {
			case "body":
				actual = "body"
			case "abstract":
				actual = abstractRole
			case "references", "appendix":
				actual = node.SectionID
			case "acknowledgements":
				actual = "acknowledgements_body"
			default:
				continue
			}
		} else if actual == "acknowledgements" {
			actual = "acknowledgements_body"
		}
		if actual == role {
			return node, true
		}
	}
	return paperast.Node{}, false
}

func roleEvidence(role string, style templateprofile.StyleRule, subject paperast.Node, nodes []paperast.Node, pdfEvidenceByNode map[string][]evidence.Item) []evidence.Item {
	items := []evidence.Item{}
	add := func(id, property string, raw, normalized any, rawUnit, unit string) {
		items = append(items, evidence.Item{EvidenceID: id, SourceType: "ooxml_observation", SourceNodeID: "template:" + role, Property: property, RawValue: raw, Normalized: normalized, RawUnit: rawUnit, Unit: unit, Confidence: .99})
	}
	if style.FontEastAsia != "" {
		add("ev:ooxml:font-east-asia", "font.east_asia", style.FontEastAsia, style.FontEastAsia, "font_name", "font_name")
	}
	if style.FontASCII != "" {
		add("ev:ooxml:font-ascii", "font.ascii", style.FontASCII, style.FontASCII, "font_name", "font_name")
	}
	if size, err := strconv.ParseFloat(style.FontSizeHalfPt, 64); err == nil && size > 0 {
		add("ev:ooxml:size", "size_pt", style.FontSizeHalfPt, size/2, "half_point", "pt")
	}
	if style.Alignment != "" {
		add("ev:ooxml:alignment", "alignment", style.Alignment, style.Alignment, "", "")
	}
	if before, err := strconv.ParseFloat(style.BeforeTwips, 64); err == nil {
		add("ev:ooxml:before", "spacing_before_pt", style.BeforeTwips, before/20, "twips", "pt")
	}
	if after, err := strconv.ParseFloat(style.AfterTwips, 64); err == nil {
		add("ev:ooxml:after", "spacing_after_pt", style.AfterTwips, after/20, "twips", "pt")
	}
	if style.LineRule != "" {
		add("ev:ooxml:line-rule", "line_rule", style.LineRule, style.LineRule, "", "")
	}
	if line, err := strconv.ParseFloat(style.Line, 64); err == nil && line > 0 {
		if style.LineRule == "exact" || style.LineRule == "atLeast" {
			add("ev:ooxml:line", "line_spacing_pt", style.Line, line/20, "twips", "pt")
		} else {
			add("ev:ooxml:line", "line_spacing_multiple", style.Line, line/240, "240ths_line", "multiple")
		}
	}
	if subject.PageBreakBefore {
		add("ev:ooxml:page-break-before", "page_break_before", true, true, "", "boolean")
	}

	// Requirement-table text is supplemental; an instruction textbox belongs
	// only to the paragraph it anchors and must not leak into unrelated roles.
	for _, node := range nodes {
		if len(items) >= 16 {
			break
		}
		if node.NodeType != "instruction_textbox" && node.NodeType != "table_cell_paragraph" {
			continue
		}
		if node.NodeType == "table_cell_paragraph" && !requirementTextMatchesRole(node.Text, role) {
			continue
		}
		if node.NodeType == "instruction_textbox" && node.ParentNodeID != subject.NodeID {
			continue
		}
		if text := strings.TrimSpace(node.Text); text != "" {
			sourceType := "instruction_textbox"
			if node.NodeType == "table_cell_paragraph" {
				sourceType = "requirement_text"
			}
			relation := ""
			page, bbox := 0, []float64(nil)
			if sourceType == "instruction_textbox" && node.ParentNodeID != "" {
				page, bbox, relation = instructionPDFRelation(pdfEvidenceByNode[node.NodeID], pdfEvidenceByNode[subject.NodeID])
				if relation == "" {
					relation = "annotates"
				}
			}
			items = append(items, evidence.Item{EvidenceID: fmt.Sprintf("ev:instruction:%s", node.NodeID), SourceType: sourceType, SourceNodeID: node.NodeID, Text: text, Relation: relation, Page: page, BBox: bbox, Confidence: node.Confidence})
		}
	}
	for _, item := range pdfEvidenceByNode[subject.NodeID] {
		if len(items) >= 16 {
			break
		}
		items = append(items, item)
	}
	return items
}

// requirementTextMatchesRole prevents an instruction table from becoming a
// document-wide prompt. A table cell is evidence only for the role it names
// (or clearly exemplifies); generic prose stays out of unrelated rule packets.
func requirementTextMatchesRole(text, role string) bool {
	value := strings.ToLower(strings.TrimSpace(text))
	if value == "" {
		return false
	}
	if strings.Contains(value, role) {
		return true
	}
	roleTerms := map[string][]string{
		"heading_1":        {"一级标题", "一×", "一xx", "heading 1", "heading1", "heading"},
		"heading_2":        {"二级标题", "1.1", "（一）", "(一)", "heading 2", "heading2"},
		"heading_3":        {"三级标题", "1.1.1", "heading 3", "heading3"},
		"heading_4":        {"四级标题", "heading 4", "heading4"},
		"body":             {"正文", "body paragraph", "body text"},
		"abstract_body":    {"摘要正文", "中文摘要"},
		"abstract_en_body": {"英文摘要", "abstract body"},
		"keywords_cn":      {"关键词"},
		"keywords_en":      {"keywords", "key words"},
		"table_caption":    {"表题", "表序"},
		"figure_caption":   {"图题", "图序"},
		"references":       {"参考文献", "reference"},
	}
	for _, term := range roleTerms[role] {
		if strings.Contains(value, term) {
			return true
		}
	}
	return false
}

func instructionPDFRelation(instruction, subject []evidence.Item) (int, []float64, string) {
	var instructionItem, subjectItem *evidence.Item
	for index := range instruction {
		if len(instruction[index].BBox) == 4 && instruction[index].Page > 0 {
			instructionItem = &instruction[index]
			break
		}
	}
	for index := range subject {
		if len(subject[index].BBox) == 4 && subject[index].Page > 0 {
			subjectItem = &subject[index]
			break
		}
	}
	if instructionItem == nil {
		return 0, nil, ""
	}
	if subjectItem == nil || instructionItem.Page != subjectItem.Page {
		return instructionItem.Page, append([]float64(nil), instructionItem.BBox...), "annotates"
	}
	if instructionItem.BBox[3] <= subjectItem.BBox[1] {
		return instructionItem.Page, append([]float64(nil), instructionItem.BBox...), "above"
	}
	if instructionItem.BBox[1] >= subjectItem.BBox[3] {
		return instructionItem.Page, append([]float64(nil), instructionItem.BBox...), "below"
	}
	return instructionItem.Page, append([]float64(nil), instructionItem.BBox...), "annotates"
}

func candidateConflict(style templateprofile.StyleRule, candidate evidence.CandidateRule) string {
	for key, value := range candidate.Constraints {
		want := fmt.Sprint(value)
		switch key {
		case "font":
			font, _ := value.(map[string]any)
			if v, ok := font["east_asia"]; ok && style.FontEastAsia != "" && style.FontEastAsia != fmt.Sprint(v) {
				return "font.east_asia differs from deterministic OOXML"
			}
			if v, ok := font["ascii"]; ok && style.FontASCII != "" && style.FontASCII != fmt.Sprint(v) {
				return "font.ascii differs from deterministic OOXML"
			}
		case "font.east_asia":
			if style.FontEastAsia != "" && style.FontEastAsia != want {
				return "font.east_asia differs from deterministic OOXML"
			}
		case "font.ascii":
			if style.FontASCII != "" && style.FontASCII != want {
				return "font.ascii differs from deterministic OOXML"
			}
		case "alignment":
			if style.Alignment != "" && style.Alignment != want {
				return "alignment differs from deterministic OOXML"
			}
		case "bold":
			if style.BoldSet && fmt.Sprint(style.Bold) != want {
				return "bold differs from deterministic OOXML"
			}
		case "first_line_chars":
			if conflictNumber(style.FirstLineChars, value, 1) {
				return "first_line_chars differs from deterministic OOXML"
			}
		case "line_rule":
			if style.LineRule != "" && style.LineRule != want {
				return "line_rule differs from deterministic OOXML"
			}
		case "size_pt":
			if conflictNumber(style.FontSizeHalfPt, value, 2) {
				return "size_pt differs from deterministic OOXML"
			}
		case "spacing_before_pt":
			if conflictNumber(style.BeforeTwips, value, 20) {
				return "spacing_before_pt differs from deterministic OOXML"
			}
		case "spacing_after_pt":
			if conflictNumber(style.AfterTwips, value, 20) {
				return "spacing_after_pt differs from deterministic OOXML"
			}
		case "line_spacing_pt":
			if style.Line != "" && style.LineRule != "exact" && style.LineRule != "atLeast" {
				return "line_spacing_pt cannot replace automatic line spacing"
			}
			if conflictNumber(style.Line, value, 20) {
				return "line_spacing_pt differs from deterministic OOXML"
			}
		}
	}
	return ""
}

func conflictNumber(existing string, candidate any, multiplier float64) bool {
	if existing == "" {
		return false
	}
	a, err := strconv.ParseFloat(existing, 64)
	if err != nil {
		return true
	}
	b, ok := candidate.(float64)
	return !ok || a != b*multiplier
}
