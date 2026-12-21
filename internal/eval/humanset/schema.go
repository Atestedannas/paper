// Package humanset 定义人工标注数据集的目录结构、严格校验器、双盲一致性统计
// 与仅面向 dev 集的置信度校准样本导出，不污染既有的 engineering-v2 语料。
package humanset

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// SpecVersion 为当前人工标注规范版本。
	SpecVersion = "annotation-spec-v1"
	// StatusExampleNotCounted 标记仓库内仅用于校验器测试的最小合成示例，绝不计入正式指标。
	StatusExampleNotCounted = "example_not_counted"
	// StatusHumanReviewed 标记已通过双人独立盲标与第三人裁决的真实脱敏数据集。
	StatusHumanReviewed = "human_reviewed"
	// SplitDev 与 SplitHeldOut 分别表示开发调参集与独立留出集。
	SplitDev     = "dev"
	SplitHeldOut = "heldout"
	// DefaultKappaThreshold 为双盲标注员一致性 κ 的准入门槛。
	DefaultKappaThreshold = 0.80
)

// AllCategories 列出参与一致性检验的七个标注类别。
var AllCategories = []string{
	"role",
	"rule",
	"output",
	"page",
	"table",
	"header_footer",
	"toc",
}

// Manifest 描述人工标注数据集的清单、分集与留出集冻结哈希。
type Manifest struct {
	Version            string            `json:"version"`
	SpecVersion        string            `json:"spec_version"`
	AnnotationStatus   string            `json:"annotation_status"`
	KappaThreshold     float64           `json:"kappa_threshold,omitempty"`
	Documents          []DocumentEntry   `json:"documents"`
	HeldOutFilesSHA256 map[string]string `json:"heldout_files_sha256"`
}

// DocumentEntry 描述单篇脱敏论文及其学校/模板归属和三方标注文件。
type DocumentEntry struct {
	DocID          string          `json:"doc_id"`
	SchoolID       string          `json:"school_id"`
	TemplateID     string          `json:"template_id"`
	TemplateVer    string          `json:"template_version,omitempty"`
	Split          string          `json:"split"`
	SourceDOCX     string          `json:"source_docx"`
	TemplateDOCX   string          `json:"template_docx"`
	SourceSHA256   string          `json:"source_sha256"`
	TemplateSHA256 string          `json:"template_sha256"`
	AnnotatorA     string          `json:"annotator_a"`
	AnnotatorB     string          `json:"annotator_b"`
	Adjudicator    string          `json:"adjudicator"`
	AdjudicatedAt  string          `json:"adjudicated_at"`
	Annotations    AnnotationPaths `json:"annotations"`
}

// AnnotationPaths 记录单篇论文的三方标注文件相对路径。
type AnnotationPaths struct {
	AnnotatorA  string `json:"annotator_a"`
	AnnotatorB  string `json:"annotator_b"`
	Adjudicated string `json:"adjudicated"`
}

// AnnotationFile 对应 annotator-a.json、annotator-b.json 或 adjudicated.json。
type AnnotationFile struct {
	SpecVersion  string                   `json:"spec_version"`
	DocID        string                   `json:"doc_id"`
	Annotator    string                   `json:"annotator"`
	Role         string                   `json:"role"`
	AnnotatedAt  string                   `json:"annotated_at"`
	Nodes        []NodeAnnotation         `json:"nodes"`
	Rules        []RuleAnnotation         `json:"rules"`
	Output       []PropertyAnnotation     `json:"output"`
	Protected    []PropertyAnnotation     `json:"protected_output,omitempty"`
	Page         []PageAnnotation         `json:"page"`
	Table        []TableAnnotation        `json:"table"`
	HeaderFooter []HeaderFooterAnnotation `json:"header_footer"`
	TOC          []TOCAnnotation          `json:"toc"`
}

// NodeAnnotation 表示段落角色及自动修复决策标注。
type NodeAnnotation struct {
	NodeID       string `json:"node_id"`
	Role         string `json:"role"`
	Apply        *bool  `json:"apply,omitempty"`
	EvidenceNote string `json:"evidence_note"`
}

// RuleAnnotation 表示学校模板中提取到的期望规则属性。
type RuleAnnotation struct {
	Role         string `json:"role"`
	Property     string `json:"property"`
	Want         string `json:"want"`
	EvidenceNote string `json:"evidence_note"`
}

// PropertyAnnotation 表示期望输出或受保护的 OOXML 原子属性。
type PropertyAnnotation struct {
	NodeID       string `json:"node_id"`
	Role         string `json:"role"`
	Path         string `json:"path"`
	Want         string `json:"want"`
	EvidenceNote string `json:"evidence_note"`
}

// PageAnnotation 表示页面设置（纸张、页边距、页码起始格式等）标注。
type PageAnnotation struct {
	SectionID    string `json:"section_id"`
	Property     string `json:"property"`
	Want         string `json:"want"`
	EvidenceNote string `json:"evidence_note"`
}

// TableAnnotation 表示表格语义分类（data_table / layout_table / figure）及格式属性标注。
type TableAnnotation struct {
	TableID      string `json:"table_id"`
	Kind         string `json:"kind"`
	Property     string `json:"property"`
	Want         string `json:"want"`
	EvidenceNote string `json:"evidence_note"`
}

// HeaderFooterAnnotation 表示页眉页脚部件或节级规则标注。
type HeaderFooterAnnotation struct {
	Part         string `json:"part"`
	Property     string `json:"property"`
	Want         string `json:"want"`
	EvidenceNote string `json:"evidence_note"`
}

// TOCAnnotation 表示目录域与目录条目格式标注。
type TOCAnnotation struct {
	TargetID     string `json:"target_id"`
	Property     string `json:"property"`
	Want         string `json:"want"`
	EvidenceNote string `json:"evidence_note"`
}

func decodeStrictJSON(data []byte, dst any) error {
	// 去除可选 UTF-8 BOM 并拒绝未知字段和尾随内容。
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON content")
	}
	return nil
}

func normalizeRelativePath(rel string) (string, error) {
	clean := filepath.ToSlash(strings.TrimSpace(rel))
	if clean == "" || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("invalid relative path %q", rel)
	}
	native := filepath.FromSlash(clean)
	if !filepath.IsLocal(native) {
		return "", fmt.Errorf("non-local path %q", rel)
	}
	return clean, nil
}

func sha256File(path string, normalizeText bool) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if normalizeText {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum), nil
}
