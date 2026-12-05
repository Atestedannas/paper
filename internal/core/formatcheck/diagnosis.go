// Package formatcheck records the scope and evidence of a formatting diagnosis.
package formatcheck

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

type Status string

const (
	Pass          Status = "pass"
	Fail          Status = "fail"
	NotVerified   Status = "not_verified"
	Missing       Status = "missing"
	Conflict      Status = "conflict"
	NotApplicable Status = "not_applicable"
)

// Context accepts source descriptions, never client-supplied check verdicts.
type Context struct {
	Target    Target     `json:"target"`
	Materials []Material `json:"materials,omitempty"`
}

type Target struct {
	Kind        string `json:"kind,omitempty"`
	Name        string `json:"name,omitempty"`
	Department  string `json:"department,omitempty"`
	Degree      string `json:"degree,omitempty"`
	ArticleType string `json:"article_type,omitempty"`
	Year        string `json:"year,omitempty"`
	Language    string `json:"language,omitempty"`
	Stage       string `json:"stage,omitempty"`
}

type Material struct {
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	Version     string `json:"version,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
	Scope       string `json:"scope,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
}

// Artifact is populated from server-read bytes, not an uploaded checksum claim.
type Artifact struct {
	Name    string `json:"name,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Version string `json:"version,omitempty"`
}

type MaterialGap struct {
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	RequiredWhen string `json:"required_when"`
	Status       Status `json:"status"`
	Reason       string `json:"reason"`
}

type Evidence struct {
	SourceSHA256   string         `json:"source_sha256,omitempty"`
	Expected       string         `json:"expected,omitempty"`
	Actual         string         `json:"actual,omitempty"`
	Location       string         `json:"location"`
	ArtifactSHA256 string         `json:"artifact_sha256"`
	Method         string         `json:"method"`
	ToolVersion    string         `json:"tool_version"`
	Scope          string         `json:"scope"`
	CheckedAt      string         `json:"checked_at"`
	Counts         map[string]int `json:"counts,omitempty"`
}

type Check struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Status   Status     `json:"status"`
	Reason   string     `json:"reason"`
	Evidence []Evidence `json:"evidence,omitempty"`
}

type Report struct {
	PDFDiagnostics          *PDFDiagnostics `json:"pdf_diagnostics,omitempty"`
	Version                 string          `json:"version"`
	Phase                   string          `json:"phase"`
	CheckedAt               string          `json:"checked_at"`
	Context                 Context         `json:"context"`
	Source                  Artifact        `json:"source"`
	Template                Artifact        `json:"template"`
	Output                  Artifact        `json:"output"`
	MaterialRequirements    []MaterialGap   `json:"material_requirements"`
	MissingMaterials        []MaterialGap   `json:"missing_materials"`
	Checks                  []Check         `json:"checks"`
	AcceptanceStatus        Status          `json:"acceptance_status"`
	Accepted                bool            `json:"accepted"`
	ProductionAccuracyClaim bool            `json:"production_accuracy_claim"`
	ChangePolicy            string          `json:"change_policy"`
}

// PDFDiagnostics is a compact view of actual observations, not visual approval.
type PDFDiagnostics struct {
	Status                  Status `json:"status"`
	Reason                  string `json:"reason"`
	SourceSHA256            string `json:"source_sha256,omitempty"`
	PDFSHA256               string `json:"pdf_sha256,omitempty"`
	PageCount               int    `json:"page_count"`
	FontResources           int    `json:"font_resources"`
	UnembeddedFontResources int    `json:"unembedded_font_resources"`
	ImageDraws              int    `json:"image_draws"`
	OverflowCandidates      int    `json:"overflow_candidates"`
	VisualAcceptance        Status `json:"visual_acceptance"`
	ReportLocation          string `json:"report_location"`
}

var materialTitles = []struct{ kind, title, when string }{
	{"guide", "官方作者指南/学位论文规范", "所有目标"},
	{"template", "官方Word模板/LaTeX完整工程", "所有目标"},
	{"submission_rules", "本阶段投稿/学位系统要求及文件命名规范", "所有目标"},
	{"sample", "最新样刊PDF或已录用论文源文件", "参考材料，不替代正式规范"},
	{"reference_library", "原始参考文献库及官方CSL/EndNote样式", "包含参考文献"},
	{"figure_sources", "图表源工程、原图及导出参数", "包含图表"},
	{"author_confirmation", "作者信息、ORCID和CRediT确认", "目标要求作者信息或贡献声明"},
	{"funding", "基金名称与编号原始信息", "存在资助或目标要求基金声明"},
	{"ethics_permissions", "伦理批件、知情同意及版权许可", "研究类型或图件版权要求"},
	{"declarations", "数据可用性、利益冲突及AI工具声明", "目标要求相应声明"},
	{"supplements", "补充材料原件及顺序", "存在补充材料"},
	{"similarity_report", "与本稿绑定的查重报告", "目标要求查重报告"},
}

var checkTitles = []string{
	"目标适用范围、模板版本与指南/系统一致性", "题目格式、长度与语义保全",
	"标题层级、多级编号与目录结构", "字体槽、字号、段落属性与样式一致性",
	"页面尺寸、页边距与分节", "页眉页脚、页码与行号",
	"目录、交叉引用、书签与域更新", "图表题注、编号与引用",
	"表格结构、表式与续表", "图片分辨率、色彩与图内字体",
	"公式编号、排印与单位符号", "缩略语、术语与符号表",
	"参考文献、原始条目与CSL版本", "作者、单位、ORCID与CRediT",
	"基金信息及位置", "伦理、知情同意与版权许可",
	"数据可用性、利益冲突与AI工具声明", "盲审匿名副本与身份泄漏",
	"字数、页数及计数口径", "补充材料、文件命名与提交包",
	"元数据、批注、超链接与书签", "可访问性与阅读顺序",
	"投稿系统字段与本稿一致性", "源文件/PDF一致性、全页复核与独立确认",
}

// DecodeContext bounds and strictly decodes the optional multipart field.
func DecodeContext(raw string) (Context, error) {
	var ctx Context
	if strings.TrimSpace(raw) == "" {
		return ctx, nil
	}
	if len(raw) > 32768 {
		return ctx, fmt.Errorf("compliance_context exceeds 32 KiB")
	}
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		return ctx, fmt.Errorf("compliance_context must be a JSON object")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&ctx); err != nil {
		return ctx, fmt.Errorf("decode compliance_context: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return ctx, fmt.Errorf("compliance_context must contain one JSON object")
	}
	return ctx, ValidateContext(ctx)
}

// ValidateContext also protects non-HTTP callers of the service.
func ValidateContext(ctx Context) error {
	if ctx.Target.Kind != "" && ctx.Target.Kind != "school" && ctx.Target.Kind != "journal" {
		return fmt.Errorf("target.kind must be school or journal")
	}
	if len(ctx.Materials) > len(materialTitles) {
		return fmt.Errorf("too many source materials")
	}
	encoded, err := json.Marshal(ctx)
	if err != nil || len(encoded) > 32768 {
		return fmt.Errorf("compliance_context exceeds 32 KiB")
	}
	seen := make(map[string]bool)
	for _, m := range ctx.Materials {
		known := false
		for _, spec := range materialTitles {
			if spec.kind == m.Kind {
				known = true
				break
			}
		}
		if !known || seen[m.Kind] {
			return fmt.Errorf("unknown or duplicate material kind %q", m.Kind)
		}
		seen[m.Kind] = true
		if m.SHA256 != "" {
			decoded, err := hex.DecodeString(m.SHA256)
			if err != nil || len(decoded) != 32 {
				return fmt.Errorf("invalid sha256 for material %q", m.Kind)
			}
		}
		if m.SourceURL != "" {
			u, err := url.Parse(m.SourceURL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
				return fmt.Errorf("invalid source_url for material %q", m.Kind)
			}
		}
	}
	return nil
}

// Diagnose does not infer official provenance, latest version or human approval
// from a filename, metadata, a matching hash or a successful formatting run.
func Diagnose(ctx Context, source, template Artifact, checkedAt string) Report {
	r := Report{Version: "format-compliance-v1", Phase: "preflight", CheckedAt: checkedAt,
		Context: ctx, Source: source, Template: template, AcceptanceStatus: NotVerified,
		MissingMaterials: []MaterialGap{},
		ChangePolicy:     "format_only: preserve title meaning, content, data, conclusions, formulas and author facts; blind review uses a separate derivative; never invent missing rules or declarations"}
	provided := make(map[string]Material)
	for _, m := range ctx.Materials {
		provided[m.Kind] = m
	}
	for _, spec := range materialTitles {
		gap := MaterialGap{Kind: spec.kind, Title: spec.title, RequiredWhen: spec.when, Status: Missing, Reason: "未提供原始材料；条件项的适用性尚未核实"}
		if _, ok := provided[spec.kind]; ok {
			gap.Status, gap.Reason = NotVerified, "仅收到材料元数据，原始内容、官方来源、适用性和时效性尚未核实"
		}
		if spec.kind == "template" && template.SHA256 != "" {
			gap.Status, gap.Reason = NotVerified, "已绑定实际模板字节；官方来源、最新版本和本稿适用性尚未核实"
		}
		r.MaterialRequirements = append(r.MaterialRequirements, gap)
		if gap.Status == Missing {
			r.MissingMaterials = append(r.MissingMaterials, gap)
		}
	}
	for i, title := range checkTitles {
		r.Checks = append(r.Checks, Check{ID: fmt.Sprintf("C%02d", i+1), Title: title, Status: NotVerified, Reason: "缺少本项完整检查及独立证据；未执行的检查不计通过"})
	}
	for _, kind := range []string{"guide", "submission_rules"} {
		if _, ok := provided[kind]; !ok {
			r.Checks[0].Status, r.Checks[0].Reason = Missing, "缺少官方指南或当前阶段提交系统的原始要求"
		}
	}
	t := ctx.Target
	if t.Kind == "" || strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Stage) == "" || strings.TrimSpace(t.Language) == "" ||
		(t.Kind == "school" && (strings.TrimSpace(t.Department) == "" || strings.TrimSpace(t.Degree) == "" || strings.TrimSpace(t.Year) == "")) ||
		(t.Kind == "journal" && strings.TrimSpace(t.ArticleType) == "") {
		r.Checks[0].Status, r.Checks[0].Reason = Missing, "缺少唯一目标范围：学校/学院/学位/年份，或期刊/文章类型，以及语言与提交阶段"
	}
	if template.SHA256 == "" {
		r.Checks[0].Status, r.Checks[0].Reason = Missing, "未绑定实际目标模板"
	}
	if m, ok := provided["template"]; ok && m.SHA256 != "" && template.SHA256 != "" && !strings.EqualFold(m.SHA256, template.SHA256) {
		r.Checks[0].Status, r.Checks[0].Reason = Conflict, "提供的模板SHA与实际用于排版的模板不一致"
		r.AddEvidence("C01", Evidence{Expected: m.SHA256, Actual: template.SHA256, ArtifactSHA256: template.SHA256,
			Location: "context.materials.template.sha256", Method: "sha256_binding", ToolVersion: r.Version,
			Scope: "仅比较声明的SHA与实际模板字节，不证明官方来源或最新版本", CheckedAt: checkedAt})
	}
	if source.SHA256 == "" {
		r.Checks[23].Status, r.Checks[23].Reason = Missing, "未绑定原始论文文件"
	}
	return r
}

// AddEvidence records partial observations without promoting a whole group to
// pass. A missing subcheck or independent review stays visible.
func (r *Report) AddEvidence(id string, e Evidence) {
	for i := range r.Checks {
		c := &r.Checks[i]
		if c.ID != id {
			continue
		}
		c.Evidence = append(c.Evidence, e)
		if e.Counts["fail"] > 0 && c.Status != Conflict {
			c.Status, c.Reason = Fail, "已验证的子项不符合所选模板；完整范围及独立复核仍未完成"
		}
		return
	}
}
