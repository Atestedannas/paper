package humanset

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// NodePreview 仅提供源 DOCX 段落的稳定定位与文本预览，不包含任何系统预测的角色、置信度或层级。
type NodePreview struct {
	Index       int    `json:"index"`
	NodeID      string `json:"node_id"`
	SourcePart  string `json:"source_part"`
	TextPreview string `json:"text_preview"`
}

// TemplateInventoryItem 记录学校模板的结构概况（不包含任何系统推测的格式规则）。
type TemplateInventoryItem struct {
	SchoolID         string   `json:"school_id"`
	TemplateID       string   `json:"template_id"`
	Path             string   `json:"path"`
	SHA256           string   `json:"sha256"`
	TotalNodes       int      `json:"total_nodes"`
	ParagraphCount   int      `json:"paragraph_count"`
	BlankParagraphs  int      `json:"blank_paragraphs"`
	PageSections     int      `json:"page_sections"`
	Tables           int      `json:"tables"`
	Headers          int      `json:"headers"`
	Footers          int      `json:"footers"`
	Textboxes        int      `json:"textboxes"`
	Images           int      `json:"images"`
	HasNativeTOC     bool     `json:"has_native_toc"`
	LeadingPreviews  []string `json:"leading_previews"`
}

// BuildBlankAnnotationSkeleton 从源 DOCX 提取段落 NodeID 与原文预览，构造完全空白的人工标注骨架。
// 所有 role、apply、evidence_note 与规则/输出数组均留空，严禁写入任何系统预测结果。
func BuildBlankAnnotationSkeleton(sourceDOCX, docID, annotator, role, date string) (AnnotationFile, []NodePreview, error) {
	if strings.TrimSpace(sourceDOCX) == "" {
		return AnnotationFile{}, nil, fmt.Errorf("source_docx path is empty")
	}
	if strings.TrimSpace(docID) == "" {
		return AnnotationFile{}, nil, fmt.Errorf("doc_id is empty")
	}
	snapshot, err := paperast.Extract(sourceDOCX)
	if err != nil {
		return AnnotationFile{}, nil, fmt.Errorf("extract source AST from %s: %w", sourceDOCX, err)
	}

	nodes := make([]NodeAnnotation, 0, len(snapshot.Nodes))
	previews := make([]NodePreview, 0, len(snapshot.Nodes))
	seen := make(map[string]bool, len(snapshot.Nodes))

	for _, n := range snapshot.Nodes {
		if n.NodeType != "paragraph" {
			continue
		}
		if n.SourcePart != "" && n.SourcePart != "word/document.xml" {
			continue
		}
		if strings.TrimSpace(n.Text) == "" || strings.TrimSpace(n.NodeID) == "" {
			continue
		}
		if seen[n.NodeID] {
			continue
		}
		seen[n.NodeID] = true
		nodes = append(nodes, NodeAnnotation{
			NodeID:       n.NodeID,
			Role:         "",
			Apply:        nil,
			EvidenceNote: "",
		})
		part := n.SourcePart
		if part == "" {
			part = "word/document.xml"
		}
		previews = append(previews, NodePreview{
			Index:       len(previews) + 1,
			NodeID:      n.NodeID,
			SourcePart:  part,
			TextPreview: compactPreviewText(n.Text, 120),
		})
	}

	skeleton := AnnotationFile{
		SpecVersion:  SpecVersion,
		DocID:        docID,
		Annotator:    annotator,
		Role:         role,
		AnnotatedAt:  date,
		Nodes:        nodes,
		Rules:        []RuleAnnotation{},
		Output:       []PropertyAnnotation{},
		Protected:    []PropertyAnnotation{},
		Page:         []PageAnnotation{},
		Table:        []TableAnnotation{},
		HeaderFooter: []HeaderFooterAnnotation{},
		TOC:          []TOCAnnotation{},
	}
	return skeleton, previews, nil
}

// RenderNodeIndexMarkdown 生成仅包含序号、NodeID、部件和原文预览的 Markdown 核对表，
// 供标注员盲标时定位段落使用，不含任何系统预测角色。
func RenderNodeIndexMarkdown(docID string, previews []NodePreview) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 段落 NodeID 对照表：%s\n\n", docID)
	b.WriteString("> 仅提供源 OOXML 段落定位与原文预览，不含任何系统预测结果。\n")
	b.WriteString("> 请依据对应学校模板独立填写 `role`、`apply` 与 `evidence_note`，禁止照抄自动解析结果。\n\n")
	b.WriteString("| # | NodeID | 部件 | 原文预览 |\n")
	b.WriteString("|---|---|---|---|\n")
	for _, p := range previews {
		escaped := strings.ReplaceAll(p.TextPreview, "|", "\\|")
		fmt.Fprintf(&b, "| %d | `%s` | `%s` | %s |\n", p.Index, p.NodeID, p.SourcePart, escaped)
	}
	return b.String()
}

// WriteDocAnnotationSkeleton 为单篇文档写出三方空白标注 JSON 及段落对照表 node-index.md。
// 默认 overwrite=false 时若目标 JSON 已存在则返回错误，避免覆盖已有标注成果。
func WriteDocAnnotationSkeleton(dir string, doc DocumentEntry, date string, overwrite bool) (string, error) {
	srcRel, err := normalizeRelativePath(doc.SourceDOCX)
	if err != nil {
		return "", fmt.Errorf("source_docx: %w", err)
	}
	srcAbs := filepath.Join(dir, filepath.FromSlash(srcRel))

	specs := []struct {
		rel       string
		annotator string
		role      string
	}{
		{doc.Annotations.AnnotatorA, doc.AnnotatorA, "annotator_a"},
		{doc.Annotations.AnnotatorB, doc.AnnotatorB, "annotator_b"},
		{doc.Annotations.Adjudicated, doc.Adjudicator, "adjudicator"},
	}

	var previews []NodePreview
	for idx, spec := range specs {
		rel, err := normalizeRelativePath(spec.rel)
		if err != nil {
			return "", fmt.Errorf("%s path: %w", spec.role, err)
		}
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if !overwrite {
			if _, statErr := os.Stat(abs); statErr == nil {
				return "", fmt.Errorf("refusing to overwrite existing annotation file %s (pass overwrite=true to replace)", abs)
			}
		}
		skel, p, err := BuildBlankAnnotationSkeleton(srcAbs, doc.DocID, spec.annotator, spec.role, date)
		if err != nil {
			return "", err
		}
		if idx == 0 {
			previews = p
		}
		if err := writeNormalizedJSON(abs, skel); err != nil {
			return "", fmt.Errorf("write %s: %w", abs, err)
		}
	}

	worksheetPath := filepath.Join(dir, "worksheets", doc.DocID, "node-index.md")
	if err := os.MkdirAll(filepath.Dir(worksheetPath), 0o755); err != nil {
		return "", err
	}
	md := RenderNodeIndexMarkdown(doc.DocID, previews)
	if err := os.WriteFile(worksheetPath, []byte(md), 0o600); err != nil {
		return "", err
	}
	return worksheetPath, nil
}

// FreezeManifestHashes 重算 manifest.json 中每篇文档的 source/template SHA-256，
// 并按 ValidateDataset 同款算法重建所有 heldout 文档与标注文件的冻结哈希表。
func FreezeManifestHashes(dir string) (Manifest, error) {
	manifest, err := LoadManifest(dir)
	if err != nil {
		return Manifest{}, err
	}

	heldOut := make(map[string]string)
	for i := range manifest.Documents {
		doc := &manifest.Documents[i]
		srcRel, err := normalizeRelativePath(doc.SourceDOCX)
		if err != nil {
			return Manifest{}, fmt.Errorf("doc %s source_docx: %w", doc.DocID, err)
		}
		tmplRel, err := normalizeRelativePath(doc.TemplateDOCX)
		if err != nil {
			return Manifest{}, fmt.Errorf("doc %s template_docx: %w", doc.DocID, err)
		}

		srcHash, err := sha256File(filepath.Join(dir, filepath.FromSlash(srcRel)), false)
		if err != nil {
			return Manifest{}, fmt.Errorf("hash %s source_docx: %w", doc.DocID, err)
		}
		tmplHash, err := sha256File(filepath.Join(dir, filepath.FromSlash(tmplRel)), false)
		if err != nil {
			return Manifest{}, fmt.Errorf("hash %s template_docx: %w", doc.DocID, err)
		}
		doc.SourceDOCX = srcRel
		doc.TemplateDOCX = tmplRel
		doc.SourceSHA256 = srcHash
		doc.TemplateSHA256 = tmplHash

		if doc.Split == SplitHeldOut {
			heldOut[srcRel] = srcHash
			heldOut[tmplRel] = tmplHash
			for _, rawAnn := range []string{doc.Annotations.AnnotatorA, doc.Annotations.AnnotatorB, doc.Annotations.Adjudicated} {
				annRel, err := normalizeRelativePath(rawAnn)
				if err != nil {
					return Manifest{}, fmt.Errorf("doc %s annotation path: %w", doc.DocID, err)
				}
				annHash, err := sha256File(filepath.Join(dir, filepath.FromSlash(annRel)), true)
				if err != nil {
					return Manifest{}, fmt.Errorf("hash %s %s: %w", doc.DocID, annRel, err)
				}
				heldOut[annRel] = annHash
			}
		}
	}

	manifest.HeldOutFilesSHA256 = heldOut
	if err := writeNormalizedJSON(filepath.Join(dir, "manifest.json"), manifest); err != nil {
		return Manifest{}, fmt.Errorf("write manifest.json: %w", err)
	}
	return manifest, nil
}

// InspectTemplateDOCX 对学校模板进行只读结构盘点，不提取或猜测任何格式规则。
func InspectTemplateDOCX(schoolID, templateID, path string) (TemplateInventoryItem, error) {
	sum, err := sha256File(path, false)
	if err != nil {
		return TemplateInventoryItem{}, fmt.Errorf("hash template %s: %w", path, err)
	}
	snapshot, err := paperast.Extract(path)
	if err != nil {
		return TemplateInventoryItem{}, fmt.Errorf("extract AST for template %s: %w", path, err)
	}

	previews := make([]string, 0, 5)
	hasTOC := false
	for _, n := range snapshot.Nodes {
		if len(n.FieldCodes) > 0 {
			for _, fc := range n.FieldCodes {
				if strings.Contains(strings.ToUpper(fc), "TOC") {
					hasTOC = true
				}
			}
		}
		if n.SemanticRole == "toc_title" || n.SemanticRole == "toc_entry" {
			hasTOC = true
		}
		if n.NodeType == "paragraph" && (n.SourcePart == "" || n.SourcePart == "word/document.xml") && strings.TrimSpace(n.Text) != "" && len(previews) < 5 {
			previews = append(previews, compactPreviewText(n.Text, 48))
		}
	}

	return TemplateInventoryItem{
		SchoolID:        strings.TrimSpace(schoolID),
		TemplateID:      strings.TrimSpace(templateID),
		Path:            filepath.ToSlash(path),
		SHA256:          sum,
		TotalNodes:      len(snapshot.Nodes),
		ParagraphCount:  snapshot.Stats.Paragraphs,
		BlankParagraphs: snapshot.Stats.BlankParagraphs,
		PageSections:    len(snapshot.Sections),
		Tables:          snapshot.Stats.Tables,
		Headers:         snapshot.Stats.Headers,
		Footers:         snapshot.Stats.Footers,
		Textboxes:       snapshot.Stats.Textboxes,
		Images:          snapshot.Stats.Images,
		HasNativeTOC:    hasTOC,
		LeadingPreviews: previews,
	}, nil
}

// RenderTemplateChecklistMarkdown 生成去重后的学校模板盘点表、跨校切分建议与七大类别空白核对清单。
func RenderTemplateChecklistMarkdown(items []TemplateInventoryItem) string {
	var b strings.Builder
	b.WriteString("# 学校模板人工标注盘点与核对工作台\n\n")
	b.WriteString("> 严格遵守 `docs/annotation/annotation-spec-v1.md`：本文件仅包含模板文件哈希与客观 OOXML 结构统计，不包含任何系统猜测规则或 AI 结果。\n")
	b.WriteString("> 所有学生原稿在送入标注目录前，必须先完成个人姓名、学号、导师、文档属性及图片脱敏。\n\n")

	b.WriteString("## 1. 学校模板去重盘点\n\n")
	b.WriteString("| school_id | template_id | SHA-256 (前12位) | 段落 | 空段 | 页节 | 表格 | 页眉段 | 页脚段 | 文本框 | 含TOC线索 | 模板路径 |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|---|---|\n")
	for _, it := range items {
		shortHash := it.SHA256
		if len(shortHash) > 12 {
			shortHash = shortHash[:12]
		}
		tocMark := "否"
		if it.HasNativeTOC {
			tocMark = "是"
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %d | %d | %d | %d | %d | %d | %d | %s | `%s` |\n",
			it.SchoolID, it.TemplateID, shortHash,
			it.ParagraphCount, it.BlankParagraphs, it.PageSections, it.Tables,
			it.Headers, it.Footers, it.Textboxes, tocMark, it.Path)
	}

	b.WriteString("\n## 2. 建议的跨校防泄漏切分草案\n\n")
	b.WriteString("切分铁律：同一 `school_id` 与同一 `template_id` 严禁同时出现在 `dev` 与 `heldout`。\n\n")
	for i, it := range items {
		suggested := SplitDev
		if i%2 == 1 && len(items) >= 2 {
			suggested = SplitHeldOut
		}
		fmt.Fprintf(&b, "- `%s` (`%s`): 建议整体归入 `%s` 集；开头文本预览：`%s`\n",
			it.SchoolID, it.TemplateID, suggested, strings.Join(it.LeadingPreviews, " / "))
	}

	b.WriteString("\n## 3. 各学校模板七大类别人工核对清单\n")
	for _, it := range items {
		fmt.Fprintf(&b, "\n### %s / %s\n\n", it.SchoolID, it.TemplateID)
		fmt.Fprintf(&b, "- 模板完整 SHA-256：`%s`\n", it.SHA256)
		b.WriteString("- [ ] **`nodes`（边界与角色）**：核对封面题名 `title`、封面信息 `cover`、声明区、中英文摘要标题/正文、目录区与正文第 1 章起始 `heading_1` 的确切分界规则\n")
		b.WriteString("- [ ] **`rules`（学校模板规则）**：摘录各级标题、正文、摘要、关键词、图表题注、参考文献、致谢的字体/字号/对齐/行距/缩进与段前段后要求（每条写 `evidence_note`）\n")
		b.WriteString("- [ ] **`output` 与 `protected_output`**：确定关键段落修改后的目标 XML 路径及不得误改的封面/公式/声明保护项\n")
		fmt.Fprintf(&b, "- [ ] **`page`（页面，当前模板共有 %d 个节）**：逐节核对纸张大小 `pgSz`、页边距 `pgMar`、装订线与页码起始/格式 `pgNumType`\n", it.PageSections)
		fmt.Fprintf(&b, "- [ ] **`table`（表格，当前模板共有 %d 个表）**：区分封面/签名等 `layout_table` 与正文 `data_table`，核对三线表线宽、跨页重复表头 `tblHeader` 与 `cantSplit`\n", it.Tables)
		fmt.Fprintf(&b, "- [ ] **`header_footer`（页眉段=%d / 页脚段=%d）**：核对首页不同、奇偶页不同、节间断开链接、页眉内容字体与页脚页码域\n", it.Headers, it.Footers)
		fmt.Fprintf(&b, "- [ ] **`toc`（含TOC线索=%v）**：核对目录标题原文、是否使用原生 TOC 域、展示层级数、前导符与条目字体字号\n", it.HasNativeTOC)
	}

	b.WriteString("\n## 4. 脱敏后一键生成骨架与冻结哈希命令\n\n")
	b.WriteString("```powershell\n")
	b.WriteString("# 1) 将脱敏后的 source.docx 与对应 template.docx 放入外部目录（例如 D:\\paper-humanset\\docs\\<doc_id>\\）\n")
	b.WriteString("# 2) 生成空白三方标注 JSON 与段落 NodeID 对照表（不含任何系统预测角色）\n")
	b.WriteString("go run ./cmd/humanset_tool skeleton -dir D:\\paper-humanset -doc-id <doc_id> -source docs/<doc_id>/source.docx -annotator-a 张三 -annotator-b 李四 -adjudicator 王五\n")
	b.WriteString("# 3) 完成双人盲标与裁决后，刷新 manifest.json 并冻结留出集哈希\n")
	b.WriteString("go run ./cmd/humanset_tool freeze-manifest -dir D:\\paper-humanset\n")
	b.WriteString("# 4) 校验跨校防泄漏、三人独立性、NodeID 对齐与七大类别 Cohen's kappa\n")
	b.WriteString("go run ./cmd/humanset_tool validate -dir D:\\paper-humanset\n")
	b.WriteString("```\n")
	return b.String()
}

func writeNormalizedJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	encoded = bytes.ReplaceAll(encoded, []byte("\r\n"), []byte("\n"))
	encoded = append(encoded, '\n')
	return os.WriteFile(path, encoded, 0o600)
}

func compactPreviewText(text string, maxRunes int) string {
	normalized := strings.Join(strings.Fields(text), " ")
	runes := []rune(normalized)
	if len(runes) <= maxRunes {
		return normalized
	}
	return string(runes[:maxRunes]) + "..."
}
