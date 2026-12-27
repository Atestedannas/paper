package service

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/model"
	"gorm.io/gorm"
)

const userReviewedRequirementPrefix = "user_reviewed_requirement:"

// TemplateReviewItem 描述规则提取后需要用户核对或补充的单条异常/低置信项。
type TemplateReviewItem struct {
	Category       string   `json:"category"` // style, section, page_setup, rule_pack, header_footer
	Key            string   `json:"key"`
	Field          string   `json:"field"`
	Status         string   `json:"status"` // missing, conflict, low_confidence
	CurrentValue   string   `json:"current_value,omitempty"`
	Evidence       string   `json:"evidence,omitempty"`
	ConflictDetail string   `json:"conflict_detail,omitempty"`
	Suggestions    []string `json:"suggestions,omitempty"`
}

// TemplateReviewSummary 是上传 .docx 模板后立即返回给前端的轻量规则审核摘要。
type TemplateReviewSummary struct {
	TemplateID         uuid.UUID            `json:"template_id"`
	Confidence         float64              `json:"confidence"`
	NeedsReview        bool                 `json:"needs_review"`
	MissingCount       int                  `json:"missing_count"`
	ConflictCount      int                  `json:"conflict_count"`
	LowConfidenceCount int                  `json:"low_confidence_count"`
	ReviewItems        []TemplateReviewItem `json:"review_items"`
	ReviewEndpoint     string               `json:"review_endpoint"`
}

// BuildTemplateReviewSummary 基于已提取的模板画像统计缺失、冲突与低置信项，生成前端审核提示摘要。
func BuildTemplateReviewSummary(templateID uuid.UUID, profile *templateprofile.Profile) TemplateReviewSummary {
	items := CollectTemplateReviewItems(profile)
	var missingCount, conflictCount, lowConfCount int
	for _, item := range items {
		switch item.Status {
		case "missing":
			missingCount++
		case "conflict":
			conflictCount++
		case "low_confidence":
			lowConfCount++
		}
	}
	conf := 0.0
	if profile != nil {
		conf = profile.Confidence
	}
	return TemplateReviewSummary{
		TemplateID:         templateID,
		Confidence:         conf,
		NeedsReview:        len(items) > 0 || conf < 0.85,
		MissingCount:       missingCount,
		ConflictCount:      conflictCount,
		LowConfidenceCount: lowConfCount,
		ReviewItems:        items,
		ReviewEndpoint:     fmt.Sprintf("/api/v2/paper/templates/%s/profile", templateID.String()),
	}
}

// TemplateProfileReviewView 是展示给前端规则确认界面的完整数据结构。
type TemplateProfileReviewView struct {
	TemplateID            uuid.UUID                `json:"template_id"`
	TemplateCode          string                   `json:"template_code"`
	TemplateName          string                   `json:"template_name"`
	Version               string                   `json:"version"`
	SourceFilePath        string                   `json:"source_file_path"`
	Confidence            float64                  `json:"confidence"`
	HasConfirmedOverrides bool                     `json:"has_confirmed_overrides"`
	UpdatedAt             time.Time                `json:"updated_at"`
	Profile               *templateprofile.Profile `json:"profile"`
	ReviewItems           []TemplateReviewItem     `json:"review_items"`
}

type reviewStyleRuleJSON struct {
	templateprofile.StyleRule
	Bold         *bool `json:"bold,omitempty"`
	Italic       *bool `json:"italic,omitempty"`
	KeepNext     *bool `json:"keep_next,omitempty"`
	KeepLines    *bool `json:"keep_lines,omitempty"`
	WidowControl *bool `json:"widow_control,omitempty"`
}

type reviewProfileJSON struct {
	*templateprofile.Profile
	Styles         map[string]reviewStyleRuleJSON `json:"styles"`
	SectionFormats map[string]reviewStyleRuleJSON `json:"section_formats,omitempty"`
}

func newReviewStyleRuleJSON(rule templateprofile.StyleRule) reviewStyleRuleJSON {
	out := reviewStyleRuleJSON{StyleRule: rule}
	if rule.BoldSet || rule.Bold {
		v := rule.Bold
		out.Bold = &v
	}
	if rule.ItalicSet || rule.Italic {
		v := rule.Italic
		out.Italic = &v
	}
	if rule.KeepNextSet || rule.KeepNext {
		v := rule.KeepNext
		out.KeepNext = &v
	}
	if rule.KeepLinesSet || rule.KeepLines {
		v := rule.KeepLines
		out.KeepLines = &v
	}
	if rule.WidowControlSet || rule.WidowControl {
		v := rule.WidowControl
		out.WidowControl = &v
	}
	return out
}

// MarshalJSON 确保已置位(*Set=true)的布尔格式属性即使为 false 也能显式输出给 API 调用方，
// 同时保持未置位的零值属性省略，不破坏模板提取层的 Golden 哈希与前端未声明属性语义。
func (v TemplateProfileReviewView) MarshalJSON() ([]byte, error) {
	type alias TemplateProfileReviewView
	if v.Profile == nil {
		return json.Marshal(alias(v))
	}
	var styles map[string]reviewStyleRuleJSON
	if v.Profile.Styles != nil {
		styles = make(map[string]reviewStyleRuleJSON, len(v.Profile.Styles))
		for k, rule := range v.Profile.Styles {
			styles[k] = newReviewStyleRuleJSON(rule)
		}
	}
	var sectionFormats map[string]reviewStyleRuleJSON
	if v.Profile.SectionFormats != nil {
		sectionFormats = make(map[string]reviewStyleRuleJSON, len(v.Profile.SectionFormats))
		for k, rule := range v.Profile.SectionFormats {
			sectionFormats[k] = newReviewStyleRuleJSON(rule)
		}
	}
	payload := struct {
		alias
		Profile *reviewProfileJSON `json:"profile"`
	}{
		alias: alias(v),
		Profile: &reviewProfileJSON{
			Profile:        v.Profile,
			Styles:         styles,
			SectionFormats: sectionFormats,
		},
	}
	return json.Marshal(payload)
}

// ConfirmTemplateProfileInput 接收前端提交的模板规则确认与补全结果。
type ConfirmTemplateProfileInput struct {
	TemplateID string
	UserID     uuid.UUID
	IsAdmin    bool
	Styles     map[string]templateprofile.StyleRule   `json:"styles,omitempty"`
	PageSetup  *templateprofile.PageSetupRule         `json:"page_setup,omitempty"`
	RulePack   *templateprofile.RulePack              `json:"rule_pack,omitempty"`
	Header     *templateprofile.HeaderFooterRule      `json:"header,omitempty"`
	HeaderEven *templateprofile.HeaderFooterRule      `json:"header_even,omitempty"`
	Footer     *templateprofile.HeaderFooterRule      `json:"footer,omitempty"`
	Sections   map[string]templateprofile.SectionRule `json:"sections,omitempty"`
	Note       string                                 `json:"note,omitempty"`
}

func (in *ConfirmTemplateProfileInput) UnmarshalJSON(data []byte) error {
	type rawConfirmInput struct {
		Styles     map[string]templateprofile.StyleRule   `json:"styles,omitempty"`
		PageSetup  *templateprofile.PageSetupRule         `json:"page_setup,omitempty"`
		RulePack   *templateprofile.RulePack              `json:"rule_pack,omitempty"`
		Header     *templateprofile.HeaderFooterRule      `json:"header,omitempty"`
		HeaderEven *templateprofile.HeaderFooterRule      `json:"header_even,omitempty"`
		Footer     *templateprofile.HeaderFooterRule      `json:"footer,omitempty"`
		Sections   map[string]templateprofile.SectionRule `json:"sections,omitempty"`
		Note       string                                 `json:"note,omitempty"`
	}
	var parsed rawConfirmInput
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	in.Styles = parsed.Styles
	in.PageSetup = parsed.PageSetup
	in.RulePack = parsed.RulePack
	in.Header = parsed.Header
	in.HeaderEven = parsed.HeaderEven
	in.Footer = parsed.Footer
	in.Sections = parsed.Sections
	in.Note = parsed.Note

	var topFields map[string]json.RawMessage
	if err := json.Unmarshal(data, &topFields); err != nil {
		return nil
	}
	if in.RulePack != nil {
		if rawRP, ok := topFields["rule_pack"]; ok && hasJSONKey(rawRP, "blind_review") && !hasJSONKey(rawRP, "blind_review_set") {
			in.RulePack.BlindReviewSet = true
		}
	}
	if len(in.Sections) > 0 {
		if rawSections, ok := topFields["sections"]; ok {
			var secMap map[string]json.RawMessage
			if json.Unmarshal(rawSections, &secMap) == nil {
				for key, sec := range in.Sections {
					rawSec, exists := secMap[key]
					if !exists {
						continue
					}
					if hasJSONKey(rawSec, "blank_paragraphs_before") && !hasJSONKey(rawSec, "blank_paragraphs_before_set") {
						sec.BlankParagraphsBeforeSet = true
					}
					if hasJSONKey(rawSec, "page_break_before") && !hasJSONKey(rawSec, "page_break_before_set") {
						sec.PageBreakBeforeSet = true
					}
					if hasJSONKey(rawSec, "section_break") && !hasJSONKey(rawSec, "section_break_set") {
						sec.SectionBreakSet = true
					}
					in.Sections[key] = sec
				}
			}
		}
	}
	for _, hf := range []struct {
		key string
		val *templateprofile.HeaderFooterRule
	}{
		{"header", in.Header},
		{"header_even", in.HeaderEven},
		{"footer", in.Footer},
	} {
		if hf.val == nil {
			continue
		}
		rawHF, ok := topFields[hf.key]
		if !ok {
			continue
		}
		if hasJSONKey(rawHF, "exists") && !hasJSONKey(rawHF, "exists_set") {
			hf.val.ExistsSet = true
		}
		if hasJSONKey(rawHF, "has_page_field") && !hasJSONKey(rawHF, "has_page_field_set") {
			hf.val.HasPageFieldSet = true
		}
		if hasJSONKey(rawHF, "has_num_pages") && !hasJSONKey(rawHF, "has_num_pages_set") {
			hf.val.HasNumPagesSet = true
		}
		if hasJSONKey(rawHF, "has_double_line") && !hasJSONKey(rawHF, "has_double_line_set") {
			hf.val.HasDoubleLineSet = true
		}
		if hasJSONKey(rawHF, "has_underline") && !hasJSONKey(rawHF, "has_underline_set") {
			hf.val.HasUnderlineSet = true
		}
	}
	return nil
}

func hasJSONKey(raw json.RawMessage, key string) bool {
	if len(raw) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false
	}
	_, ok := fields[key]
	return ok
}

type storedConfirmedTemplateOverrides struct {
	ConfirmedBy string                                 `json:"confirmed_by,omitempty"`
	ConfirmedAt string                                 `json:"confirmed_at,omitempty"`
	Note        string                                 `json:"note,omitempty"`
	Styles      map[string]templateprofile.StyleRule   `json:"styles,omitempty"`
	PageSetup   *templateprofile.PageSetupRule         `json:"page_setup,omitempty"`
	RulePack    *templateprofile.RulePack              `json:"rule_pack,omitempty"`
	Header      *templateprofile.HeaderFooterRule      `json:"header,omitempty"`
	HeaderEven  *templateprofile.HeaderFooterRule      `json:"header_even,omitempty"`
	Footer      *templateprofile.HeaderFooterRule      `json:"footer,omitempty"`
	Sections    map[string]templateprofile.SectionRule `json:"sections,omitempty"`
}

func (s *paperWorkflowService) isAdminUser(ctx context.Context, userID uuid.UUID) bool {
	if s == nil || s.db == nil || userID == uuid.Nil {
		return false
	}
	primaryRole := ""
	if s.db.Migrator().HasTable(&model.User{}) {
		var user model.User
		if err := s.db.WithContext(ctx).Select("role").First(&user, "id = ?", userID).Error; err == nil {
			primaryRole = user.Role
		}
	}
	return UserHasAdminRole(ctx, s.db, userID, primaryRole)
}

func (s *paperWorkflowService) GetTemplateProfileForReview(ctx context.Context, templateID string, userID uuid.UUID, isAdmin bool) (*TemplateProfileReviewView, error) {
	if err := s.validateReady(ctx); err != nil {
		return nil, err
	}
	tpl, err := s.lookupFormatTemplate(ctx, templateID)
	if err != nil {
		return nil, err
	}
	effectiveAdmin := isAdmin || s.isAdminUser(ctx, userID)
	if !tpl.AccessibleToWithAdmin(userID, effectiveAdmin) {
		return nil, gorm.ErrRecordNotFound
	}
	templatePath := WorkflowTemplatePath(*tpl)
	if templatePath == "" {
		return nil, ErrTemplateDOCXMissing
	}
	profile, err := templateprofile.Extract(templatePath)
	if err != nil {
		return nil, fmt.Errorf("extract template profile: %w", err)
	}
	templateprofile.ApplyExemplarClusterAndPrecedence(profile, templatePath, "")
	overrides, hasConfirmed := loadConfirmedTemplateOverrides(tpl.FormatRules)
	if hasConfirmed {
		applyConfirmedOverridesToProfile(profile, overrides)
	}
	return &TemplateProfileReviewView{
		TemplateID:            tpl.ID,
		TemplateCode:          tpl.TemplateID,
		TemplateName:          tpl.Name,
		Version:               tpl.Version,
		SourceFilePath:        templatePath,
		Confidence:            profile.Confidence,
		HasConfirmedOverrides: hasConfirmed,
		UpdatedAt:             tpl.UpdatedAt,
		Profile:               profile,
		ReviewItems:           CollectTemplateReviewItems(profile),
	}, nil
}

func (s *paperWorkflowService) ConfirmTemplateProfile(ctx context.Context, input ConfirmTemplateProfileInput) (*TemplateProfileReviewView, error) {
	if err := s.validateReady(ctx); err != nil {
		return nil, err
	}
	tpl, err := s.lookupFormatTemplate(ctx, input.TemplateID)
	if err != nil {
		return nil, err
	}
	effectiveAdmin := input.IsAdmin || s.isAdminUser(ctx, input.UserID)
	if !tpl.AccessibleToWithAdmin(input.UserID, effectiveAdmin) {
		return nil, gorm.ErrRecordNotFound
	}
	// 公开/校级目录模板仅允许管理员确认覆盖；个人上传模板允许所有者本人确认
	if tpl.OwnerUserID == nil && !effectiveAdmin {
		return nil, ErrTemplateConfirmForbidden
	}
	if tpl.OwnerUserID != nil && *tpl.OwnerUserID != input.UserID && !effectiveAdmin {
		return nil, ErrTemplateConfirmForbidden
	}
	if err := validateConfirmTemplateProfileInput(input); err != nil {
		return nil, err
	}

	templatePath := WorkflowTemplatePath(*tpl)
	if templatePath == "" {
		return nil, ErrTemplateDOCXMissing
	}
	profile, err := templateprofile.Extract(templatePath)
	if err != nil {
		return nil, fmt.Errorf("extract template profile: %w", err)
	}
	templateprofile.ApplyExemplarClusterAndPrecedence(profile, templatePath, "")

	existing, hasExisting := loadConfirmedTemplateOverrides(tpl.FormatRules)
	mergedOverrides := mergeConfirmedOverrides(existing, hasExisting, input)
	applyConfirmedOverridesToProfile(profile, mergedOverrides)

	updatedRulesJSON, err := encodeFormatRulesWithOverrides(tpl.FormatRules, mergedOverrides)
	if err != nil {
		return nil, fmt.Errorf("encode confirmed template rules: %w", err)
	}

	now := time.Now().UTC()
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.FormatTemplate{}).Where("id = ?", tpl.ID).Updates(map[string]interface{}{
			"format_rules":     updatedRulesJSON,
			"parse_confidence": profile.Confidence,
			"updated_at":       now,
		}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(&model.FormatTemplateRuleRevision{}) {
			rev := model.FormatTemplateRuleRevision{
				ID:               uuid.New(),
				FormatTemplateID: tpl.ID,
				FormatRules:      updatedRulesJSON,
				TemplateVersion:  tpl.Version,
				ChangedBy:        &input.UserID,
				CreatedAt:        now,
			}
			if err := tx.Create(&rev).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return &TemplateProfileReviewView{
		TemplateID:            tpl.ID,
		TemplateCode:          tpl.TemplateID,
		TemplateName:          tpl.Name,
		Version:               tpl.Version,
		SourceFilePath:        templatePath,
		Confidence:            profile.Confidence,
		HasConfirmedOverrides: true,
		UpdatedAt:             now,
		Profile:               profile,
		ReviewItems:           CollectTemplateReviewItems(profile),
	}, nil
}

func (s *paperWorkflowService) lookupFormatTemplate(ctx context.Context, rawID string) (*model.FormatTemplate, error) {
	cleaned := strings.TrimSpace(rawID)
	if cleaned == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var tpl model.FormatTemplate
	if parsed, err := uuid.Parse(cleaned); err == nil {
		if err := s.db.WithContext(ctx).Preload("University").First(&tpl, "id = ? AND is_active = ?", parsed, true).Error; err == nil {
			return &tpl, nil
		}
	}
	if err := s.db.WithContext(ctx).Preload("University").First(&tpl, "template_id = ? AND is_active = ?", cleaned, true).Error; err != nil {
		return nil, err
	}
	return &tpl, nil
}

// CollectTemplateReviewItems 扫描提取出的模板配置，定位缺失规则、模板自相矛盾与低置信字段。
func CollectTemplateReviewItems(profile *templateprofile.Profile) []TemplateReviewItem {
	items := make([]TemplateReviewItem, 0)
	if profile == nil {
		return append(items, TemplateReviewItem{
			Category:    "profile",
			Key:         "root",
			Field:       "all",
			Status:      "missing",
			Suggestions: []string{"请上传包含样式或格式说明段落的 .docx 模板文件"},
		})
	}

	coreRoles := []string{"body", "heading_1", "heading_2", "heading_3", "abstract_title", "abstract_body", "references_title", "references"}
	for _, role := range coreRoles {
		rule, ok := profile.Styles[role]
		if !ok {
			items = append(items, TemplateReviewItem{
				Category:    "style",
				Key:         role,
				Field:       "rule",
				Status:      "missing",
				Suggestions: []string{"补充该角色的字体、字号与行距，以避免后续跳过格式修复"},
			})
			continue
		}
		if rule.FontEastAsia == "" && rule.FontASCII == "" {
			items = append(items, TemplateReviewItem{
				Category:    "style",
				Key:         role,
				Field:       "FontEastAsia",
				Status:      "missing",
				Suggestions: []string{"指定宋体/黑体等中文字体与 Times New Roman 等西文字体"},
			})
		}
		if rule.FontSizeHalfPt == "" {
			items = append(items, TemplateReviewItem{
				Category:    "style",
				Key:         role,
				Field:       "FontSizeHalfPt",
				Status:      "missing",
				Suggestions: []string{"指定字号（以半磅计，例如小四=24、四号=28、小三=30、三号=32）"},
			})
		}
		propKeys := make([]string, 0, len(rule.PropertyEvidence))
		for k := range rule.PropertyEvidence {
			propKeys = append(propKeys, k)
		}
		sort.Strings(propKeys)
		for _, prop := range propKeys {
			ev := rule.PropertyEvidence[prop]
			if ev.State == "conflict" || ev.State == "conflicting_samples" || ev.State == "mixed" {
				candidates := collectPropertyCandidates(rule.Sources, prop)
				items = append(items, TemplateReviewItem{
					Category:       "style",
					Key:            role,
					Field:          prop,
					Status:         "conflict",
					CurrentValue:   ev.Value,
					Evidence:       ev.Source,
					ConflictDetail: strings.Join(candidates, " | "),
					Suggestions:    candidates,
				})
			} else if ev.State == "unresolved" && ev.Source != "" && ev.Source != "no_declaration" {
				items = append(items, TemplateReviewItem{
					Category:     "style",
					Key:          role,
					Field:        prop,
					Status:       "low_confidence",
					CurrentValue: ev.Value,
					Evidence:     ev.Source,
				})
			}
		}
		if rule.ReviewRequired {
			items = append(items, TemplateReviewItem{
				Category:       "style",
				Key:            role,
				Field:          "review_required",
				Status:         "conflict",
				Evidence:       formatStyleSourcesSummary(rule.Sources),
				ConflictDetail: "该角色存在未决的采样/声明分歧，建议用户核对并确认权威值",
			})
		} else if rule.Confidence > 0 && rule.Confidence < 0.85 {
			items = append(items, TemplateReviewItem{
				Category:     "style",
				Key:          role,
				Field:        "confidence",
				Status:       "low_confidence",
				CurrentValue: fmt.Sprintf("%.2f", rule.Confidence),
				Evidence:     formatStyleSourcesSummary(rule.Sources),
			})
		}
	}

	if profile.PageSetup.MarginTopTwips == "" || profile.PageSetup.MarginLeftTwips == "" {
		items = append(items, TemplateReviewItem{
			Category:    "page_setup",
			Key:         "margins",
			Field:       "MarginTopTwips",
			Status:      "missing",
			Suggestions: []string{"核对上下左右页边距（1cm ≈ 567 twips）"},
		})
	}
	if strings.TrimSpace(profile.RulePack.PageNumbering) == "" && !profile.Footer.HasPageField {
		items = append(items, TemplateReviewItem{
			Category:    "rule_pack",
			Key:         "page_numbering",
			Field:       "PageNumbering",
			Status:      "missing",
			Suggestions: []string{"建议确认页码规则（例如 front_roman_body_arabic_center）"},
		})
	}
	if strings.TrimSpace(profile.RulePack.TableStyle) == "" {
		items = append(items, TemplateReviewItem{
			Category:    "rule_pack",
			Key:         "table_style",
			Field:       "TableStyle",
			Status:      "missing",
			Suggestions: []string{"常用学术规范为 three-line（三线表）"},
		})
	}
	return items
}

func loadConfirmedTemplateOverrides(formatRulesJSON string) (storedConfirmedTemplateOverrides, bool) {
	var out storedConfirmedTemplateOverrides
	trimmed := strings.TrimSpace(formatRulesJSON)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return out, false
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		return out, false
	}
	rawConfirmed, ok := root["v2_confirmed_profile"]
	if !ok || len(rawConfirmed) == 0 || string(rawConfirmed) == "null" {
		return out, false
	}
	if err := json.Unmarshal(rawConfirmed, &out); err != nil {
		return out, false
	}
	return out, true
}

func encodeFormatRulesWithOverrides(existingJSON string, overrides storedConfirmedTemplateOverrides) (string, error) {
	root := map[string]interface{}{}
	trimmed := strings.TrimSpace(existingJSON)
	if trimmed != "" {
		if strings.HasPrefix(trimmed, "{") {
			if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
				root = map[string]interface{}{
					"legacy_format_rules": trimmed,
				}
			}
		} else {
			root["legacy_format_rules"] = trimmed
		}
	}
	root["v2_confirmed_profile"] = overrides
	root["v2_confirmed_at"] = overrides.ConfirmedAt
	encoded, err := json.Marshal(root)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

var confirmNonNegativeNumberPattern = regexp.MustCompile(`^\d+(?:\.\d+)?$`)

func isValidConfirmNonNegativeNumber(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	if !confirmNonNegativeNumberPattern.MatchString(trimmed) {
		return false
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func validateConfirmTemplateProfileInput(input ConfirmTemplateProfileInput) error {
	for role, rule := range input.Styles {
		numericFields := []struct {
			name string
			val  string
		}{
			{"font_size_half_pt", rule.FontSizeHalfPt},
			{"complex_size_half_pt", rule.ComplexSizeHalfPt},
			{"line", rule.Line},
			{"before_twips", rule.BeforeTwips},
			{"after_twips", rule.AfterTwips},
			{"before_lines", rule.BeforeLines},
			{"after_lines", rule.AfterLines},
			{"first_line_chars", rule.FirstLineChars},
			{"first_line_twips", rule.FirstLineTwips},
			{"left_twips", rule.LeftTwips},
			{"right_twips", rule.RightTwips},
			{"left_chars", rule.LeftChars},
			{"right_chars", rule.RightChars},
			{"hanging_twips", rule.HangingTwips},
			{"hanging_chars", rule.HangingChars},
		}
		for _, field := range numericFields {
			if !isValidConfirmNonNegativeNumber(field.val) {
				return fmt.Errorf("%w: styles.%s.%s must be a non-negative number, got %q", ErrInvalidTemplateConfirmRules, role, field.name, field.val)
			}
		}
		if align := strings.TrimSpace(rule.Alignment); align != "" {
			switch align {
			case "left", "center", "right", "both", "distribute", "start", "end":
			default:
				return fmt.Errorf("%w: styles.%s.alignment %q is invalid", ErrInvalidTemplateConfirmRules, role, align)
			}
		}
		if lineRule := strings.TrimSpace(rule.LineRule); lineRule != "" {
			switch lineRule {
			case "auto", "exact", "atLeast":
			default:
				return fmt.Errorf("%w: styles.%s.line_rule %q is invalid", ErrInvalidTemplateConfirmRules, role, lineRule)
			}
		}
	}
	if input.PageSetup != nil {
		psFields := []struct {
			name string
			val  string
		}{
			{"page_width_twips", input.PageSetup.PageWidthTwips},
			{"page_height_twips", input.PageSetup.PageHeightTwips},
			{"margin_top_twips", input.PageSetup.MarginTopTwips},
			{"margin_right_twips", input.PageSetup.MarginRightTwips},
			{"margin_bottom_twips", input.PageSetup.MarginBottomTwips},
			{"margin_left_twips", input.PageSetup.MarginLeftTwips},
			{"header_margin_twips", input.PageSetup.HeaderMarginTwips},
			{"footer_margin_twips", input.PageSetup.FooterMarginTwips},
		}
		for _, field := range psFields {
			if !isValidConfirmNonNegativeNumber(field.val) {
				return fmt.Errorf("%w: page_setup.%s must be a non-negative number, got %q", ErrInvalidTemplateConfirmRules, field.name, field.val)
			}
		}
		if orient := strings.TrimSpace(input.PageSetup.Orientation); orient != "" {
			if orient != "portrait" && orient != "landscape" {
				return fmt.Errorf("%w: page_setup.orientation %q is invalid", ErrInvalidTemplateConfirmRules, orient)
			}
		}
	}
	for _, hf := range []struct {
		name string
		rule *templateprofile.HeaderFooterRule
	}{
		{"header", input.Header},
		{"header_even", input.HeaderEven},
		{"footer", input.Footer},
	} {
		if hf.rule != nil && !isValidConfirmNonNegativeNumber(hf.rule.FontSizeHalfPt) {
			return fmt.Errorf("%w: %s.font_size_half_pt must be a non-negative number, got %q", ErrInvalidTemplateConfirmRules, hf.name, hf.rule.FontSizeHalfPt)
		}
	}
	for key, sec := range input.Sections {
		if sec.BlankParagraphsBefore < 0 {
			return fmt.Errorf("%w: sections.%s.blank_paragraphs_before must be non-negative", ErrInvalidTemplateConfirmRules, key)
		}
	}
	return nil
}

func mergeConfirmedOverrides(existing storedConfirmedTemplateOverrides, hasExisting bool, input ConfirmTemplateProfileInput) storedConfirmedTemplateOverrides {
	out := storedConfirmedTemplateOverrides{
		ConfirmedBy: input.UserID.String(),
		ConfirmedAt: time.Now().UTC().Format(time.RFC3339),
		Note:        strings.TrimSpace(input.Note),
		Styles:      map[string]templateprofile.StyleRule{},
		Sections:    map[string]templateprofile.SectionRule{},
	}
	if hasExisting {
		maps.Copy(out.Styles, existing.Styles)
		maps.Copy(out.Sections, existing.Sections)
		if existing.PageSetup != nil {
			ps := *existing.PageSetup
			out.PageSetup = &ps
		}
		if existing.RulePack != nil {
			rp := *existing.RulePack
			out.RulePack = &rp
		}
		if existing.Header != nil {
			h := *existing.Header
			out.Header = &h
		}
		if existing.HeaderEven != nil {
			he := *existing.HeaderEven
			out.HeaderEven = &he
		}
		if existing.Footer != nil {
			f := *existing.Footer
			out.Footer = &f
		}
	}
	for role, rule := range input.Styles {
		out.Styles[role] = normalizeConfirmedStyleRule(out.Styles[role], rule)
	}
	for key, sec := range input.Sections {
		out.Sections[key] = mergeConfirmedSectionRule(out.Sections[key], sec)
	}
	if input.PageSetup != nil {
		var ps templateprofile.PageSetupRule
		if out.PageSetup != nil {
			ps = *out.PageSetup
		}
		mergeStringFields(&ps, *input.PageSetup)
		out.PageSetup = &ps
	}
	if input.RulePack != nil {
		var rp templateprofile.RulePack
		if out.RulePack != nil {
			rp = *out.RulePack
		}
		mergeConfirmedRulePack(&rp, *input.RulePack)
		out.RulePack = &rp
	}
	if input.Header != nil {
		out.Header = mergeConfirmedHeaderFooterOverride(out.Header, *input.Header)
	}
	if input.HeaderEven != nil {
		out.HeaderEven = mergeConfirmedHeaderFooterOverride(out.HeaderEven, *input.HeaderEven)
	}
	if input.Footer != nil {
		out.Footer = mergeConfirmedHeaderFooterOverride(out.Footer, *input.Footer)
	}
	return out
}

func mergeConfirmedSectionRule(base, incoming templateprofile.SectionRule) templateprofile.SectionRule {
	merged := base
	if incoming.Label != "" {
		merged.Label = incoming.Label
	}
	if incoming.PageBreakBeforeSet {
		merged.PageBreakBefore = incoming.PageBreakBefore
		merged.PageBreakBeforeSet = true
	} else if incoming.PageBreakBefore {
		merged.PageBreakBefore = true
		merged.PageBreakBeforeSet = true
	}
	if incoming.SectionBreakSet {
		merged.SectionBreak = incoming.SectionBreak
		merged.SectionBreakSet = true
	} else if incoming.SectionBreak {
		merged.SectionBreak = true
		merged.SectionBreakSet = true
	}
	if incoming.SectionBreakType != "" {
		merged.SectionBreakType = incoming.SectionBreakType
	}
	if incoming.BlankParagraphsBeforeSet {
		merged.BlankParagraphsBefore = incoming.BlankParagraphsBefore
		merged.BlankParagraphsBeforeSet = true
	} else if incoming.BlankParagraphsBefore != 0 {
		merged.BlankParagraphsBefore = incoming.BlankParagraphsBefore
		merged.BlankParagraphsBeforeSet = true
	}
	if incoming.ObservedBlankParagraphsBefore != 0 {
		merged.ObservedBlankParagraphsBefore = incoming.ObservedBlankParagraphsBefore
	}
	if incoming.DetectedFrom != "" {
		merged.DetectedFrom = incoming.DetectedFrom
	}
	merged.ReviewRequired = false
	merged.ReviewReason = ""
	if merged.DetectedFrom == "" {
		merged.DetectedFrom = userReviewedRequirementPrefix + "user_confirmed"
	}
	return merged
}

func mergeConfirmedRulePack(dst *templateprofile.RulePack, src templateprofile.RulePack) {
	if dst == nil {
		return
	}
	mergeNonZeroStructFields(dst, src)
	if src.BlindReviewSet {
		dst.BlindReview = src.BlindReview
		dst.BlindReviewSet = true
	} else if src.BlindReview {
		dst.BlindReview = true
		dst.BlindReviewSet = true
	}
}

func hasAnyHeaderFooterContent(rule templateprofile.HeaderFooterRule) bool {
	return strings.TrimSpace(rule.Text) != "" ||
		strings.TrimSpace(rule.FontEastAsia) != "" ||
		strings.TrimSpace(rule.FontAscii) != "" ||
		strings.TrimSpace(rule.FontSizeHalfPt) != "" ||
		rule.HasPageField || rule.HasPageFieldSet ||
		rule.HasNumPages || rule.HasNumPagesSet ||
		rule.HasDoubleLine || rule.HasDoubleLineSet ||
		rule.HasUnderline || rule.HasUnderlineSet
}

func isExplicitHeaderFooterDisable(rule templateprofile.HeaderFooterRule) bool {
	if rule.ExistsSet {
		return !rule.Exists
	}
	return !rule.Exists && !hasAnyHeaderFooterContent(rule)
}

func mergeConfirmedHeaderFooterOverride(existing *templateprofile.HeaderFooterRule, incoming templateprofile.HeaderFooterRule) *templateprofile.HeaderFooterRule {
	if isExplicitHeaderFooterDisable(incoming) {
		return &templateprofile.HeaderFooterRule{
			Exists:    false,
			ExistsSet: true,
		}
	}
	var merged templateprofile.HeaderFooterRule
	if existing != nil {
		merged = *existing
	}
	applyHeaderFooterFields(&merged, incoming, true)
	return &merged
}

func applyConfirmedHeaderFooterRule(dst *templateprofile.HeaderFooterRule, src templateprofile.HeaderFooterRule) {
	if dst == nil {
		return
	}
	if isExplicitHeaderFooterDisable(src) {
		*dst = templateprofile.HeaderFooterRule{Exists: false}
		return
	}
	applyHeaderFooterFields(dst, src, false)
}

func applyHeaderFooterFields(dst *templateprofile.HeaderFooterRule, src templateprofile.HeaderFooterRule, trackExistsSet bool) {
	if src.ExistsSet {
		dst.Exists = src.Exists
		if trackExistsSet {
			dst.ExistsSet = true
		}
	} else if src.Exists {
		dst.Exists = true
		if trackExistsSet {
			dst.ExistsSet = true
		}
	}
	if src.Text != "" {
		dst.Text = src.Text
	}
	if src.FontEastAsia != "" {
		dst.FontEastAsia = src.FontEastAsia
	}
	if src.FontAscii != "" {
		dst.FontAscii = src.FontAscii
	}
	if src.FontSizeHalfPt != "" {
		dst.FontSizeHalfPt = src.FontSizeHalfPt
	}
	if src.HasPageFieldSet {
		dst.HasPageField = src.HasPageField
		if trackExistsSet {
			dst.HasPageFieldSet = true
		}
	} else if src.HasPageField {
		dst.HasPageField = true
		if trackExistsSet {
			dst.HasPageFieldSet = true
		}
	}
	if src.HasNumPagesSet {
		dst.HasNumPages = src.HasNumPages
		if trackExistsSet {
			dst.HasNumPagesSet = true
		}
	} else if src.HasNumPages {
		dst.HasNumPages = true
		if trackExistsSet {
			dst.HasNumPagesSet = true
		}
	}
	if src.HasDoubleLineSet {
		dst.HasDoubleLine = src.HasDoubleLine
		if trackExistsSet {
			dst.HasDoubleLineSet = true
		}
	} else if src.HasDoubleLine {
		dst.HasDoubleLine = true
		if trackExistsSet {
			dst.HasDoubleLineSet = true
		}
	}
	if src.HasUnderlineSet {
		dst.HasUnderline = src.HasUnderline
		if trackExistsSet {
			dst.HasUnderlineSet = true
		}
	} else if src.HasUnderline {
		dst.HasUnderline = true
		if trackExistsSet {
			dst.HasUnderlineSet = true
		}
	}
}

func normalizeConfirmedStyleRule(base, incoming templateprofile.StyleRule) templateprofile.StyleRule {
	merged := base
	if merged.PropertyEvidence == nil {
		merged.PropertyEvidence = map[string]templateprofile.PropertyEvidence{}
	} else {
		merged.PropertyEvidence = maps.Clone(merged.PropertyEvidence)
	}
	vDst := reflect.ValueOf(&merged).Elem()
	vSrc := reflect.ValueOf(incoming)
	tSrc := vSrc.Type()
	for i := 0; i < tSrc.NumField(); i++ {
		f := tSrc.Field(i)
		switch f.Name {
		case "PropertyEvidence", "Sources", "ReviewRequired", "Confidence", "BoldEvidence", "ItalicEvidence":
			continue
		}
		srcVal := vSrc.Field(i)
		if srcVal.IsZero() {
			continue
		}
		vDst.Field(i).Set(srcVal)
		if setField := vDst.FieldByName(f.Name + "Set"); setField.IsValid() && setField.Kind() == reflect.Bool {
			setField.SetBool(true)
		}
		if f.Type.Kind() == reflect.String {
			merged.PropertyEvidence[f.Name] = templateprofile.PropertyEvidence{
				Value:  srcVal.String(),
				State:  "resolved",
				Source: userReviewedRequirementPrefix + "user_confirmed",
			}
		} else if !strings.HasSuffix(f.Name, "Set") && (f.Name == "Bold" || f.Name == "Italic" || f.Name == "KeepNext" || f.Name == "KeepLines" || f.Name == "WidowControl") {
			merged.PropertyEvidence[f.Name] = templateprofile.PropertyEvidence{
				Value:  strconv.FormatBool(srcVal.Bool()),
				State:  "resolved",
				Source: userReviewedRequirementPrefix + "user_confirmed",
			}
			if f.Name == "Bold" {
				merged.BoldEvidence = userReviewedRequirementPrefix + "user_confirmed"
			} else if f.Name == "Italic" {
				merged.ItalicEvidence = userReviewedRequirementPrefix + "user_confirmed"
			}
		}
	}
	if incoming.BoldSet {
		merged.Bold = incoming.Bold
		merged.BoldSet = true
		merged.BoldEvidence = userReviewedRequirementPrefix + "user_confirmed"
		merged.PropertyEvidence["Bold"] = templateprofile.PropertyEvidence{
			Value:  strconv.FormatBool(incoming.Bold),
			State:  "resolved",
			Source: userReviewedRequirementPrefix + "user_confirmed",
		}
	}
	if incoming.ItalicSet {
		merged.Italic = incoming.Italic
		merged.ItalicSet = true
		merged.ItalicEvidence = userReviewedRequirementPrefix + "user_confirmed"
		merged.PropertyEvidence["Italic"] = templateprofile.PropertyEvidence{
			Value:  strconv.FormatBool(incoming.Italic),
			State:  "resolved",
			Source: userReviewedRequirementPrefix + "user_confirmed",
		}
	}
	if incoming.KeepNextSet {
		merged.KeepNext = incoming.KeepNext
		merged.KeepNextSet = true
		merged.PropertyEvidence["KeepNext"] = templateprofile.PropertyEvidence{
			Value:  strconv.FormatBool(incoming.KeepNext),
			State:  "resolved",
			Source: userReviewedRequirementPrefix + "user_confirmed",
		}
	}
	if incoming.KeepLinesSet {
		merged.KeepLines = incoming.KeepLines
		merged.KeepLinesSet = true
		merged.PropertyEvidence["KeepLines"] = templateprofile.PropertyEvidence{
			Value:  strconv.FormatBool(incoming.KeepLines),
			State:  "resolved",
			Source: userReviewedRequirementPrefix + "user_confirmed",
		}
	}
	if incoming.WidowControlSet {
		merged.WidowControl = incoming.WidowControl
		merged.WidowControlSet = true
		merged.PropertyEvidence["WidowControl"] = templateprofile.PropertyEvidence{
			Value:  strconv.FormatBool(incoming.WidowControl),
			State:  "resolved",
			Source: userReviewedRequirementPrefix + "user_confirmed",
		}
	}
	merged.ReviewRequired = false
	merged.Confidence = 1.0
	confirmPart := userReviewedRequirementPrefix + "user_confirmed"
	if !containsStyleSourcePart(merged.Sources, confirmPart) {
		merged.Sources = append(append([]templateprofile.StyleSource(nil), merged.Sources...), templateprofile.StyleSource{
			Part: confirmPart,
			Text: "用户确认",
		})
	}
	return merged
}

func applyConfirmedTemplateOverridesToProfile(formatRulesJSON string, profile *templateprofile.Profile) bool {
	if profile == nil {
		return false
	}
	overrides, ok := loadConfirmedTemplateOverrides(formatRulesJSON)
	if !ok {
		return false
	}
	applyConfirmedOverridesToProfile(profile, overrides)
	return true
}

func applyConfirmedOverridesToProfile(profile *templateprofile.Profile, overrides storedConfirmedTemplateOverrides) {
	if profile == nil {
		return
	}
	if profile.Styles == nil {
		profile.Styles = map[string]templateprofile.StyleRule{}
	}
	for role, confirmed := range overrides.Styles {
		existing := profile.Styles[role]
		profile.Styles[role] = normalizeConfirmedStyleRule(existing, confirmed)
	}
	if len(overrides.Sections) > 0 {
		if profile.Sections == nil {
			profile.Sections = map[string]templateprofile.SectionRule{}
		}
		for key, sec := range overrides.Sections {
			profile.Sections[key] = mergeConfirmedSectionRule(profile.Sections[key], sec)
		}
	}
	if overrides.PageSetup != nil {
		mergeStringFields(&profile.PageSetup, *overrides.PageSetup)
	}
	if overrides.RulePack != nil {
		mergeConfirmedRulePack(&profile.RulePack, *overrides.RulePack)
	}
	if overrides.Header != nil {
		applyConfirmedHeaderFooterRule(&profile.Header, *overrides.Header)
	}
	if overrides.HeaderEven != nil {
		applyConfirmedHeaderFooterRule(&profile.HeaderEven, *overrides.HeaderEven)
	}
	if overrides.Footer != nil {
		applyConfirmedHeaderFooterRule(&profile.Footer, *overrides.Footer)
	}
	if profile.Confidence < 0.95 && len(overrides.Styles) > 0 {
		profile.Confidence = 0.95
	}
}

func mergeStringFields(dst interface{}, src interface{}) {
	mergeNonZeroStructFields(dst, src)
}

func mergeNonZeroStructFields(dst interface{}, src interface{}) {
	dv := reflect.ValueOf(dst).Elem()
	sv := reflect.ValueOf(src)
	for i := 0; i < sv.NumField(); i++ {
		if !sv.Field(i).IsZero() {
			dv.Field(i).Set(sv.Field(i))
		}
	}
}

func containsStyleSourcePart(sources []templateprofile.StyleSource, part string) bool {
	for _, s := range sources {
		if s.Part == part {
			return true
		}
	}
	return false
}

func collectPropertyCandidates(sources []templateprofile.StyleSource, prop string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range sources {
		if ev, ok := s.PropertyEvidence[prop]; ok && strings.TrimSpace(ev.Value) != "" {
			if !seen[ev.Value] {
				seen[ev.Value] = true
				out = append(out, ev.Value)
			}
		}
	}
	return out
}

func formatStyleSourcesSummary(sources []templateprofile.StyleSource) string {
	if len(sources) == 0 {
		return ""
	}
	parts := make([]string, 0, len(sources))
	for _, s := range sources {
		label := strings.TrimSpace(s.Part)
		txt := strings.TrimSpace(s.Text)
		switch {
		case label != "" && txt != "":
			parts = append(parts, fmt.Sprintf("%s: %s", label, txt))
		case label != "":
			parts = append(parts, label)
		case txt != "":
			parts = append(parts, txt)
		}
	}
	return strings.Join(parts, " | ")
}
