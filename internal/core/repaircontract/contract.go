package repaircontract

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
)

const Version = "repair-contract-v1"

var generatedTOCPagePattern = regexp.MustCompile(`^(\d+(?:\.\d+)*\s+\S.*?)\d+$`)

type Contract struct {
	Version       string                 `json:"version"`
	TemplateRules string                 `json:"template_rules_version"`
	PaperAST      string                 `json:"paper_ast_version"`
	Mode          string                 `json:"mode"`
	Steps         []Step                 `json:"steps"`
	Blocked       []BlockedAction        `json:"blocked_actions"`
	Targets       []TargetPolicy         `json:"targets"`
	Artifacts     []string               `json:"artifacts"`
	Stats         map[string]interface{} `json:"stats"`
}

type Step struct {
	ID          string   `json:"id"`
	Engine      string   `json:"engine"`
	Determinism string   `json:"determinism"`
	Inputs      []string `json:"inputs"`
	Outputs     []string `json:"outputs"`
	Policy      string   `json:"policy"`
}

type BlockedAction struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

type TargetPolicy struct {
	NodeID         string   `json:"node_id"`
	SourcePart     string   `json:"source_part"`
	Index          int      `json:"index"`
	SemanticRole   string   `json:"semantic_role"`
	AllowedActions []string `json:"allowed_actions"`
}

type ValidationIssue struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// AuthorizedTextRewrite 记录严格依据模板规则执行的标题/题注编号规范化、双字标题空格或跨页续表题注重写账本。
// 内容保全验证器仅在核验前后的核心学术词汇未被删改后放行登记项。
type AuthorizedTextRewrite struct {
	Before     string `json:"before"`
	After      string `json:"after"`
	Reason     string `json:"reason"`
	IsInserted bool   `json:"is_inserted,omitempty"`
}

func Build(rules templatecontract.RuleSet, ast paperast.Snapshot) Contract {
	contract := Contract{
		Version:       Version,
		TemplateRules: rules.Version,
		PaperAST:      ast.Version,
		Mode:          "template_driven_deterministic",
		Steps: []Step{
			{
				ID:          "preserve_source_content_and_cover_layout",
				Engine:      "docx-copy-then-repair",
				Determinism: "required",
				Inputs:      []string{"student_docx"},
				Outputs:     []string{"working_docx"},
				Policy:      "do_not_transplant_skeleton_unless_explicitly_enabled",
			},
			{
				ID:          "apply_template_sections",
				Engine:      "cqrwst-rulepack",
				Determinism: "required",
				Inputs:      []string{"template_rule_json", "paper_ast_snapshot"},
				Outputs:     []string{"section_breaks", "page_number_scopes"},
				Policy:      "only_insert_page_breaks_when_template_rule_requires",
			},
			{
				ID:          "apply_template_styles",
				Engine:      "cqrwst-rulepack",
				Determinism: "required",
				Inputs:      []string{"template_rule_json", "paper_ast_snapshot"},
				Outputs:     []string{"paragraph_styles", "header_footer_styles"},
				Policy:      "style_first_no_content_rewrite",
			},
			{
				ID:          "validate_go_template_rules",
				Engine:      "workflow-verifier",
				Determinism: "required",
				Inputs:      []string{"final_docx", "template_rule_json"},
				Outputs:     []string{"go_rule_validation_result"},
				Policy:      "template_rule_failure_blocks_download",
			},
			{
				ID:          "validate_openxml_schema",
				Engine:      "microsoft-openxml-sdk",
				Determinism: "required",
				Inputs:      []string{"final_docx"},
				Outputs:     []string{"openxml_schema_validation_result"},
				Policy:      "schema_failure_blocks_download",
			},
			{
				ID:          "validate_content_preservation",
				Engine:      "paper-ast-and-ooxml-structure-guard",
				Determinism: "required",
				Inputs:      []string{"source_paper_ast", "final_paper_ast", "source_docx", "final_docx"},
				Outputs:     []string{"content_preservation_result", "structure_preservation_result"},
				Policy:      "visible_content_or_ooxml_structure_loss_blocks_download",
			},
		},
		Blocked: []BlockedAction{
			{
				Action: "visible_content_rewrite",
				Reason: "format system may change layout and styles, not thesis content",
			},
			{
				Action: "ai_self_certified_compliance",
				Reason: "compliance must be decided by deterministic verifier",
			},
		},
		Artifacts: []string{
			"template_rule_json",
			"paper_ast_snapshot",
			"repair_contract",
			"verify_result",
		},
		Stats: map[string]interface{}{
			"ast_nodes":         len(ast.Nodes),
			"ast_headings":      ast.Stats.Headings,
			"template_styles":   len(rules.Styles),
			"template_sections": len(rules.Sections),
		},
	}
	contract.Targets = make([]TargetPolicy, 0, len(ast.Nodes))
	for _, node := range ast.Nodes {
		contract.Targets = append(contract.Targets, TargetPolicy{
			NodeID: node.NodeID, SourcePart: node.SourcePart, Index: node.Index, SemanticRole: node.SemanticRole,
			AllowedActions: []string{"style_update", "layout_update"},
		})
	}
	if contentNormalizationEnabled() {
		contract.Blocked = removeBlocked(contract.Blocked, "visible_content_rewrite")
		contract.Stats["content_normalization_override"] = true
	}
	return contract
}

func (contract Contract) Blocks(action string) bool {
	return hasBlockedAction(contract, action)
}

func ValidateVisibleContentPreserved(before, after paperast.Snapshot) []ValidationIssue {
	return validateVisibleContentPreserved(before, after, nil, nil)
}

// ValidateVisibleContentPreservedWithAuthorizedRewrites 在保持严苛防删改门禁的同时，
// 放行经模板规则授权且学术核心词 100% 守恒的编号/双字标题间隔/正文图表引用与续表题注变更。
func ValidateVisibleContentPreservedWithAuthorizedRewrites(before, after paperast.Snapshot, rewrites []AuthorizedTextRewrite) []ValidationIssue {
	rewritePairs := map[string]int{}
	allowedInserts := map[string]int{}
	for _, r := range rewrites {
		b := strings.TrimSpace(strings.ReplaceAll(r.Before, "\u00A0", " "))
		a := strings.TrimSpace(strings.ReplaceAll(r.After, "\u00A0", " "))
		if r.IsInserted && a != "" && (strings.HasPrefix(a, "续表") || strings.Contains(a, "（续）") || strings.Contains(a, "(续)")) {
			allowedInserts[a]++
			continue
		}
		if b != "" && a != "" && b != a && (isAcademicCorePreserved(b, a) || isAuthorizedCoverBannerDisambiguate(r.Reason, b, a)) {
			rewritePairs[b+"\x00"+a]++
		}
	}
	return validateVisibleContentPreserved(before, after, allowedInserts, rewritePairs)
}

var authorizedCoverBannerVariants = []string{
	"本科毕业论文/设计",
	"本科毕业论文 / 设计",
	"本科毕业论文（设计）",
	"本科毕业论文(设计)",
}

func isAuthorizedCoverBannerDisambiguate(reason, before, after string) bool {
	if reason != "cover_banner_disambiguate" {
		return false
	}
	for _, v := range authorizedCoverBannerVariants {
		if strings.Contains(before, v) && strings.ReplaceAll(before, v, "本科毕业论文") == after {
			return true
		}
	}
	return false
}

var (
	authHeadingPrefixStrip  = regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十百]+\s*章|[0-9]+(?:\.[0-9]+)*|[一二三四五六七八九十]+[、.．\s])\s*`)
	authCaptionRefNorm      = regexp.MustCompile(`([图表])\s*(\d+)\s*[-.．—–]\s*(\d+)`)
	authZeroWidthReplacer   = strings.NewReplacer("\u200B", "", "\u200C", "", "\u200D", "", "\uFEFF", "")
	authPunctNormReplacer   = strings.NewReplacer("。", ".", "．", ".", "，", ",", "：", ":", "；", ";", "、", ";", "（", "(", "）", ")", "【", "[", "】", "]", "［", "[", "］", "]")
	authDupPunctCollapsePat = regexp.MustCompile(`([,;]){2,}`)
	authKeywordCNPrefixPat  = regexp.MustCompile(`^(?:关\s*键\s*词|关\s*键\s*字)\s*[:：]?[\s\x{3000}]*`)
	authKeywordENPrefixPat  = regexp.MustCompile(`(?i)^key\s*words?\s*[:：]?[\s\x{3000}]*`)
	authKeywordMultiSepPat  = regexp.MustCompile(`(?:[;；,，、\t\x{3000}]+|[ ]{2,})`)
)

func isKeywordPhraseJoinASCII(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' || r == '+' || r == '#'
}

func splitAuthorizedKeywordTerms(body string, isCN bool) []string {
	cleaned := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(body), ";；,，、.。"))
	if cleaned == "" {
		return nil
	}
	parts := authKeywordMultiSepPat.Split(cleaned, -1)
	var terms []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !isCN || !strings.ContainsRune(part, ' ') {
			terms = append(terms, part)
			continue
		}
		// 中文关键词在两侧均非 ASCII 字母/数字/连字符时允许单空格拆分，保护英文短语内部单空格
		runes := []rune(part)
		var cur strings.Builder
		for i, r := range runes {
			if r == ' ' {
				prevASCII := i > 0 && isKeywordPhraseJoinASCII(runes[i-1])
				nextASCII := i+1 < len(runes) && isKeywordPhraseJoinASCII(runes[i+1])
				if !prevASCII && !nextASCII {
					if t := strings.TrimSpace(cur.String()); t != "" {
						terms = append(terms, t)
					}
					cur.Reset()
					continue
				}
			}
			cur.WriteRune(r)
		}
		if t := strings.TrimSpace(cur.String()); t != "" {
			terms = append(terms, t)
		}
	}
	return terms
}

// isKeywordCorePreserved 仅放行同语言族关键词行的分隔符规范化与去尾标点，严防删词或改词。
func isKeywordCorePreserved(before, after string) bool {
	isCN := false
	var bodyB, bodyA string
	if locB := authKeywordCNPrefixPat.FindStringIndex(before); locB != nil && locB[0] == 0 {
		locA := authKeywordCNPrefixPat.FindStringIndex(after)
		if locA == nil || locA[0] != 0 {
			return false
		}
		isCN = true
		bodyB = before[locB[1]:]
		bodyA = after[locA[1]:]
	} else if locB := authKeywordENPrefixPat.FindStringIndex(before); locB != nil && locB[0] == 0 {
		locA := authKeywordENPrefixPat.FindStringIndex(after)
		if locA == nil || locA[0] != 0 {
			return false
		}
		bodyB = before[locB[1]:]
		bodyA = after[locA[1]:]
	} else {
		return false
	}
	termsB := splitAuthorizedKeywordTerms(bodyB, isCN)
	termsA := splitAuthorizedKeywordTerms(bodyA, isCN)
	if len(termsB) == 0 || len(termsB) != len(termsA) {
		return false
	}
	for i := range termsB {
		if isCN {
			if termsB[i] != termsA[i] {
				return false
			}
		} else if !strings.EqualFold(termsB[i], termsA[i]) {
			return false
		}
	}
	return true
}

func isAcademicCorePreserved(before, after string) bool {
	// 1. 双字居中大标题空格变化或零宽字符/不间断空格清洗（如“摘要” <-> “摘  要” / 剔除 \u200B）
	cleanB := authZeroWidthReplacer.Replace(before)
	cleanA := authZeroWidthReplacer.Replace(after)
	if strings.Join(strings.Fields(cleanB), "") == strings.Join(strings.Fields(cleanA), "") {
		return true
	}
	// 1b. 全半角标点、括号形式与重复分号/逗号规范化（如 GB/T 7714 参考文献 （第四册） <-> (第四册)、;; <-> ;）
	normPB := authDupPunctCollapsePat.ReplaceAllString(authPunctNormReplacer.Replace(cleanB), "$1")
	normPA := authDupPunctCollapsePat.ReplaceAllString(authPunctNormReplacer.Replace(cleanA), "$1")
	if strings.Join(strings.Fields(normPB), "") == strings.Join(strings.Fields(normPA), "") {
		return true
	}
	// 1c. 关键词分隔符规范化与去尾分号（词项数量与内容须严格一致）
	if isKeywordCorePreserved(cleanB, cleanA) {
		return true
	}
	// 2. 图表编号与正文图表引用分隔符规范化（如“图3-1” <-> “图3.1”、“如表 2-1 所列” <-> “如表2.1所列”）
	normCapBefore := strings.Join(strings.Fields(authCaptionRefNorm.ReplaceAllString(before, "${1}${2}.${3}")), "")
	normCapAfter := strings.Join(strings.Fields(authCaptionRefNorm.ReplaceAllString(after, "${1}${2}.${3}")), "")
	if normCapBefore == normCapAfter {
		return true
	}
	// 3. 章节标题编号前缀与末尾多余冒号规范化（如“第一章 绪论” <-> “1 绪论”、“1.3国内外现状：” <-> “1.3 国内外现状”），核心标题词必须逐字一致
	coreB := strings.TrimSpace(strings.TrimRight(authHeadingPrefixStrip.ReplaceAllString(before, ""), ":："))
	coreA := strings.TrimSpace(strings.TrimRight(authHeadingPrefixStrip.ReplaceAllString(after, ""), ":："))
	return coreB != "" && coreB == coreA
}

// ValidateVisibleContentPreservedWithTemplate permits only visible paragraphs
// that already belong to the selected template skeleton. Student content must
// still occur, unchanged and in order; arbitrary inserted text remains fatal.
func ValidateVisibleContentPreservedWithTemplate(before, after, template paperast.Snapshot) []ValidationIssue {
	allowed := make(map[string]int)
	for _, text := range visibleNodeTexts(template.Nodes) {
		allowed[text]++
	}
	return validateVisibleContentPreserved(before, after, allowed, nil)
}

func validateVisibleContentPreserved(before, after paperast.Snapshot, allowedInsertions map[string]int, authorizedPairs map[string]int) []ValidationIssue {
	expected := visibleNodeTexts(before.Nodes)
	actual := visibleNodeTexts(after.Nodes)
	position := 0
	var issues []ValidationIssue
	for _, text := range expected {
		found := false
		combined := ""
		var spaced []string
		for position < len(actual) {
			item := actual[position]
			if combined == "" && authorizedPairs != nil {
				pairKey := text + "\x00" + item
				if authorizedPairs[pairKey] > 0 {
					authorizedPairs[pairKey]--
					found = true
					position++
					break
				}
			}
			nextCombined := combined + item
			nextSpaced := append(append([]string(nil), spaced...), item)
			combinedWithSpace := strings.Join(nextSpaced, " ")
			if nextCombined == text || combinedWithSpace == text {
				found = true
				position++
				break
			}
			if strings.HasPrefix(text, nextCombined) || strings.HasPrefix(text, combinedWithSpace) {
				combined = nextCombined
				spaced = nextSpaced
				position++
				continue
			}
			if allowedInsertions[item] > 0 {
				allowedInsertions[item]--
				position++
				continue
			}
			if !strings.HasPrefix(text, nextCombined) && !strings.HasPrefix(text, combinedWithSpace) {
				break
			}
		}
		if !found {
			issues = append(issues, ValidationIssue{Kind: "visible_content_rewrite", Message: "repair removed, reordered, or rewrote visible content: " + text})
			break
		}
	}
	if len(issues) == 0 {
		for position < len(actual) && allowedInsertions[actual[position]] > 0 {
			allowedInsertions[actual[position]]--
			position++
		}
		if position != len(actual) {
			issues = append(issues, ValidationIssue{
				Kind:    "visible_content_rewrite",
				Message: "repair inserted visible content: " + strings.Join(actual[position:], " | "),
			})
		}
	}
	return issues
}

func visibleNodeTexts(nodes []paperast.Node) []string {
	texts := make([]string, 0, len(nodes))
	for _, node := range nodes {
		if node.SectionID == "toc" || node.SemanticRole == "header" || node.SemanticRole == "footer" || node.SemanticRole == "instruction_textbox" {
			continue
		}
		text := strings.TrimSpace(strings.ReplaceAll(node.Text, "\u00A0", " "))
		if match := generatedTOCPagePattern.FindStringSubmatch(text); len(match) == 2 {
			text = match[1]
		}
		if text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

func Marshal(contract Contract) string {
	data, err := json.Marshal(contract)
	if err != nil {
		return "{}"
	}
	return string(data)
}

func Parse(data string) (Contract, error) {
	if strings.TrimSpace(data) == "" {
		return Contract{Version: Version}, nil
	}
	var contract Contract
	if err := json.Unmarshal([]byte(data), &contract); err != nil {
		return Contract{}, err
	}
	return contract, nil
}

func Validate(contract Contract) []ValidationIssue {
	var issues []ValidationIssue
	if contract.Version != Version {
		issues = append(issues, ValidationIssue{Kind: "repair_contract_version", Message: "repair contract version is missing or unsupported"})
	}
	if contract.Mode != "template_driven_deterministic" {
		issues = append(issues, ValidationIssue{Kind: "repair_contract_mode", Message: "repair contract must use template-driven deterministic mode"})
	}
	for _, artifact := range []string{"template_rule_json", "paper_ast_snapshot", "repair_contract", "verify_result"} {
		if !containsString(contract.Artifacts, artifact) {
			issues = append(issues, ValidationIssue{Kind: "repair_contract_artifacts", Message: "repair contract artifact is missing: " + artifact})
		}
	}
	if !hasStep(contract, "validate_go_template_rules") {
		issues = append(issues, ValidationIssue{Kind: "repair_contract_go_validation_gate", Message: "repair contract must include validate_go_template_rules step"})
	}
	if !hasStep(contract, "validate_openxml_schema") {
		issues = append(issues, ValidationIssue{Kind: "repair_contract_schema_gate", Message: "repair contract must include validate_openxml_schema step"})
	}
	if !hasStep(contract, "validate_content_preservation") {
		issues = append(issues, ValidationIssue{Kind: "repair_contract_content_validation_gate", Message: "repair contract must include validate_content_preservation step"})
	}
	if !contentNormalizationEnabled() && !hasBlockedAction(contract, "visible_content_rewrite") {
		issues = append(issues, ValidationIssue{Kind: "repair_contract_content_guard", Message: "visible content rewrite must be blocked unless explicitly enabled"})
	}
	if !hasBlockedAction(contract, "ai_self_certified_compliance") {
		issues = append(issues, ValidationIssue{Kind: "repair_contract_ai_guard", Message: "AI self-certified compliance must be blocked"})
	}
	return issues
}

func hasStep(contract Contract, id string) bool {
	for _, step := range contract.Steps {
		if step.ID == id {
			return true
		}
	}
	return false
}

func hasBlockedAction(contract Contract, action string) bool {
	for _, blocked := range contract.Blocked {
		if blocked.Action == action {
			return true
		}
	}
	return false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func contentNormalizationEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CQRWST_ALLOW_CONTENT_NORMALIZATION"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func removeBlocked(blocked []BlockedAction, action string) []BlockedAction {
	out := make([]BlockedAction, 0, len(blocked))
	for _, item := range blocked {
		if item.Action != action {
			out = append(out, item)
		}
	}
	return out
}
