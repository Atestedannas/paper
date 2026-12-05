package fileprocessor

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// RolePropDiff 记录某一段落在单个属性上「模板要求值 → 修改后值」的差异。
// 值采用 OOXML 机器原始值，渲染定位时统一本地化为中文人类可读单位。
type RolePropDiff struct {
	Property string `json:"property"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
}

// RoleParaDetail 描述新版工作流中一个段落的判定结果，供人工核查闭环使用。
// 字段含义：
//   - Applied: 该段落是否被 FormatPlan 选中并应用了模板格式；
//   - RuleKey: 命中的模板样式规则键（profile.Styles 的 key）；
//   - Reason:  保留/审计理由（原始英文代号，渲染时本地化为中文）；
//   - ReviewRequired: 是否命中「需人工复核」分支（如分节联动）；
//   - Residual: 应用后仍未达标的逐属性差异（模板要求值 -> 修改后值）。
type RoleParaDetail struct {
	NodeID         string         `json:"nodeId"`
	ParaIndex      int            `json:"paraIndex"`
	Role           string         `json:"role"`
	Text           string         `json:"text"`
	Applied        bool           `json:"applied"`
	RuleKey        string         `json:"ruleKey,omitempty"`
	Reason         string         `json:"reason,omitempty"`
	ReviewRequired bool           `json:"reviewRequired,omitempty"`
	Residual       []RolePropDiff `json:"residual,omitempty"`
	// TemplateRule 为该段落命中的模板样式规则（含模板要求值）。仅在日志渲染时用于
	// 输出"模板要求值→修改后值"的人工核查明细，不参与判定逻辑。residual=0（应用后
	// 完全达标）时也据此补打模板要求值，避免模板值提取错误时日志与 issue 均不可见。
	TemplateRule *templateprofile.StyleRule `json:"-"`
}

// FormatLogRoleParaDiffs 将新版工作流第5步后的段落级格式差异明细写入主流程日志。
// 输出 schema 与旧版 formatRunLog.diffReport 保持一致：
//
//	[严重度] 字段名：模板要求=X；修改后=Y
//
// 全部字段与值均为中文人类可读（字号用「小四（12.0 磅）」、间距用「磅/字符」），
// 不出现 twips/half-point 等 OOXML 机器单位。
func FormatLogRoleParaDiffs(ctx context.Context, heading string, details []RoleParaDetail) {
	l := formatLogFromContext(ctx)
	if l == nil {
		return
	}
	l.section(heading)
	if len(details) == 0 {
		l.printf("该次验证无段落级判定明细。")
		return
	}
	applied, preserved, residual := 0, 0, 0
	for _, d := range details {
		if d.Applied {
			applied++
			residual += len(d.Residual)
		} else {
			preserved++
		}
	}
	l.printf("段落=%d；已应用模板格式=%d；保留学生原格式=%d；应用后残留属性差异=%d",
		len(details), applied, preserved, residual)
	order := make([]int, len(details))
	for i := range details {
		order[i] = i
	}
	for _, i := range order {
		d := details[i]
		l.printf("  %d. 段落 #%d，角色=%s，NodeID=%s，文字=%q",
			i+1, d.ParaIndex+1, localizeWorkflowRole(d.Role), d.NodeID, compactText(d.Text, 120))
		if d.Applied {
			if d.TemplateRule != nil {
				l.printf("     模板要求值=%s", humanStyleRule(*d.TemplateRule))
			}
			for _, p := range d.Residual {
				l.printf("     [错误] %s：模板要求=%s；修改后=%s",
					localizeWorkflowProp(p.Property),
					localizeWorkflowPropValue(p.Property, p.Expected),
					localizeWorkflowPropValue(p.Property, p.Actual))
			}
			if len(d.Residual) == 0 && d.TemplateRule != nil {
				l.printf("     修改后实际值：与模板要求值一致（一致，均为上列模板要求值）")
			}
			reasonLine := "已按模板规则应用"
			if d.Reason != "" {
				reasonLine += "；另有保留说明=" + localizeWorkflowReason(d.Reason)
			}
			l.printf("     判定理由：%s", reasonLine)
			if d.RuleKey != "" {
				l.printf("       命中规则=%s", d.RuleKey)
			}
			if len(d.Residual) > 0 {
				l.printf("       仍有 %d 项属性未达标，建议人工打开 final.docx 核对", len(d.Residual))
			}
		} else {
			reasonLine := localizeWorkflowReason(d.Reason)
			if reasonLine == "" {
				reasonLine = "未给出具体原因"
			}
			l.printf("     判定理由：未修改，保留学生原格式；原因=%s", reasonLine)
		}
		if d.ReviewRequired {
			l.printf("     需人工复核：涉及分节/页眉页脚/页码联动，未自动修改")
		}
	}
}

// localizeWorkflowRole 将语义角色英文名映射为中文名。
func localizeWorkflowRole(role string) string {
	names := map[string]string{
		"cover": "封面信息", "cover_title": "封面论文题目", "cover_date": "封面日期",
		"title": "论文题目", "originality_declaration": "原创性声明",
		"abstract_title": "中文摘要标题", "abstract_cn": "中文摘要", "abstract_body": "摘要正文",
		"abstract_en": "英文摘要", "abstract_en_body": "英文摘要正文",
		"keywords_cn": "中文关键词", "keywords_en": "英文关键词",
		"toc_title": "目录标题", "toc_entry": "目录条目",
		"heading_1": "一级标题", "heading_2": "二级标题", "heading_3": "三级标题", "heading_4": "四级标题",
		"body": "正文", "body_paragraph": "正文段",
		"table_caption": "表题", "figure_caption": "图题", "formula": "公式",
		"references_title": "参考文献标题", "references": "参考文献条目",
		"acknowledgements_title": "致谢标题", "acknowledgements": "致谢正文",
		"appendix_title": "附录标题", "appendix": "附录正文",
		"unknown": "未知", "blank": "空行", "table": "表格",
	}
	if v, ok := names[role]; ok {
		return v
	}
	if v := humanCategory(role); v != role {
		return v
	}
	return role
}

// localizeWorkflowProp 将 OOXML 属性机器名映射为中文属性名。
func localizeWorkflowProp(prop string) string {
	names := map[string]string{
		"font.eastAsia":     "中文字体",
		"font.ascii":        "西文字体",
		"font.hAnsi":        "西文 hAnsi 字体",
		"font.cs":           "复杂文本字体",
		"fontSizeHalfPt":    "字号",
		"complexSizeHalfPt": "复杂文本字号",
		"fontSize":          "字号",
		"alignment":         "对齐方式",
		"line":              "行距",
		"lineRule":          "行距规则",
		"beforeTwips":       "段前距",
		"afterTwips":        "段后距",
		"beforeLines":       "段前行数",
		"afterLines":        "段后行数",
		"firstLineChars":    "首行缩进",
		"firstLineTwips":    "首行缩进",
		"bold":              "加粗",
		"italic":            "斜体",
		"keepNext":          "与下段同页",
		"keepLines":         "段内不分页",
		"widowControl":      "孤行控制",
	}
	if v, ok := names[prop]; ok {
		return v
	}
	if v := humanField(prop); v != prop {
		return v
	}
	return prop
}

// localizeWorkflowPropValue 将属性原始机器值转换为中文人类可读值。
// 字号按半磅换算为中文号数（复用 humanHalfPoints）；间距按 twips 换算为磅；
// 字体名已为中文按原样输出；布尔值转为「是/否」。
func localizeWorkflowPropValue(prop, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "未直接指定"
	}
	switch prop {
	case "font.eastAsia", "font.ascii", "font.hAnsi", "font.cs":
		return raw
	case "fontSizeHalfPt", "complexSizeHalfPt", "fontSize":
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return raw
		}
		return humanHalfPoints(n)
	case "alignment":
		return humanAlignment(raw)
	case "line":
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n == 0 {
			return "未直接指定"
		}
		return fmt.Sprintf("%.2f 磅（比例型行距需结合行距规则换算）", float64(n)/20)
	case "lineRule":
		return humanLineRuleName(raw)
	case "beforeTwips", "afterTwips", "firstLineTwips":
		return humanTwipsString(raw)
	case "beforeLines", "afterLines":
		return fmt.Sprintf("%s 行", raw)
	case "firstLineChars":
		return humanHundredthChars(raw)
	case "bold", "italic", "keepNext", "keepLines", "widowControl":
		return yesNo(strings.EqualFold(raw, "true"))
	default:
		return raw
	}
}

// localizeWorkflowReason 将 FormatPlan 的判定理由代号翻译为中文解释。
func localizeWorkflowReason(reason string) string {
	switch reason {
	case "":
		return ""
	case "unknown_or_low_confidence_preserve_original":
		return "角色未知或置信度低于 0.85，保留学生原格式"
	case "no_role_rule_preserve_original":
		return "该角色没有对应的模板 Profile 规则，保留学生原格式"
	case "template_rule_missing_preserve_original":
		return "模板未提供该角色的样式规则，保留学生原格式"
	case "section_break_requires_relationship_safe_clone":
		return "涉及分节/页眉页脚/页码联动，直接修改有破坏风险，保留学生原格式"
	default:
		return reason
	}
}
