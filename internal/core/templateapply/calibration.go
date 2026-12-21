package templateapply

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
)

//go:embed calibration.json
var defaultCalibrationJSON []byte

// CalibrationGroup 定义单个角色组的校准后置信度门槛。
// 未校准或样本量不足的分组保持 Calibrated=false，运行期回退 DefaultThreshold。
type CalibrationGroup struct {
	Calibrated  bool    `json:"calibrated"`
	Threshold   float64 `json:"threshold"`
	SampleCount int     `json:"sample_count"`
}

// CalibrationTable 表示按角色组划分的置信度门槛配置。
type CalibrationTable struct {
	Version          string                      `json:"version"`
	DefaultThreshold float64                     `json:"default_threshold"`
	RoleGroups       map[string]CalibrationGroup `json:"role_groups"`
}

var embeddedCalibrationTable = mustLoadDefaultCalibrationTable()

func mustLoadDefaultCalibrationTable() CalibrationTable {
	table, err := ParseCalibrationTable(defaultCalibrationJSON)
	if err != nil {
		panic(fmt.Sprintf("invalid embedded calibration.json: %v", err))
	}
	return table
}

// DefaultCalibrationTable 返回随二进制内嵌的默认（或已冻结校准）阈值表。
func DefaultCalibrationTable() CalibrationTable {
	copied := make(map[string]CalibrationGroup, len(embeddedCalibrationTable.RoleGroups))
	for k, v := range embeddedCalibrationTable.RoleGroups {
		copied[k] = v
	}
	return CalibrationTable{
		Version:          embeddedCalibrationTable.Version,
		DefaultThreshold: embeddedCalibrationTable.DefaultThreshold,
		RoleGroups:       copied,
	}
}

// ParseCalibrationTable 严格解码阈值表并校验合法范围 (0, 1]。
func ParseCalibrationTable(data []byte) (CalibrationTable, error) {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var table CalibrationTable
	if err := dec.Decode(&table); err != nil {
		return CalibrationTable{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return CalibrationTable{}, fmt.Errorf("unexpected trailing JSON in calibration table")
	}
	if strings.TrimSpace(table.Version) == "" {
		return CalibrationTable{}, fmt.Errorf("calibration version must be non-empty")
	}
	if !validThreshold(table.DefaultThreshold) {
		return CalibrationTable{}, fmt.Errorf("invalid default_threshold %v", table.DefaultThreshold)
	}
	for group, cfg := range table.RoleGroups {
		if !validThreshold(cfg.Threshold) {
			return CalibrationTable{}, fmt.Errorf("group %s has invalid threshold %v", group, cfg.Threshold)
		}
		if cfg.SampleCount < 0 {
			return CalibrationTable{}, fmt.Errorf("group %s has negative sample_count %d", group, cfg.SampleCount)
		}
	}
	return table, nil
}

func validThreshold(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 && v <= 1
}

// RoleGroupForRole 将 documentrole 角色归入校准分组。
func RoleGroupForRole(role string) string {
	switch strings.TrimSpace(role) {
	case "cover", "cover_title", "cover_date", "title",
		"originality_declaration", "originality_declaration_title",
		"authorization_declaration", "authorization_declaration_title",
		"declaration_signature", "declaration_signature_dual", "declaration_date",
		"ai_tool_declaration", "ai_tool_declaration_title",
		"taskbook_title", "taskbook",
		"review_form_title", "review_form",
		"defense_results_title", "defense_results":
		return "cover"
	case "abstract_title", "abstract_body", "abstract_cn",
		"abstract_en", "abstract_en_title", "abstract_en_body",
		"keywords_cn", "keywords_en":
		return "abstract"
	case "toc_title", "toc_entry":
		return "toc"
	case "heading_1", "heading_2", "heading_3", "heading_4":
		return "heading"
	case "body", "body_paragraph":
		return "body"
	case "table_caption", "figure_caption":
		return "caption"
	case "references_title", "references":
		return "references"
	default:
		return "other"
	}
}

// ConfidenceThresholdWithTable 根据角色组返回阈值；未校准或缺失分组强制回退 DefaultThreshold。
func ConfidenceThresholdWithTable(table CalibrationTable, role string) float64 {
	fallback := table.DefaultThreshold
	if !validThreshold(fallback) {
		fallback = 0.85
	}
	group := RoleGroupForRole(role)
	cfg, ok := table.RoleGroups[group]
	if !ok || !cfg.Calibrated || !validThreshold(cfg.Threshold) {
		return fallback
	}
	return cfg.Threshold
}

// ConfidenceThresholdForRole 基于默认内嵌阈值表返回角色应使用的置信度阈值。
func ConfidenceThresholdForRole(role string) float64 {
	return ConfidenceThresholdWithTable(embeddedCalibrationTable, role)
}
