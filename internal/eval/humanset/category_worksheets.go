package humanset

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// WriteCategoryWorksheets 从源 DOCX 的客观 OOXML 结构生成全部 7 类人工双盲工作表（CSV + 说明文档）。
// 严格不包含任何系统预测角色、置信度、层级或格式推断，供标注员 A/B 独立盲标使用。
func WriteCategoryWorksheets(sourceDOCX, docID, outDir string) ([]string, error) {
	if strings.TrimSpace(sourceDOCX) == "" {
		return nil, fmt.Errorf("source_docx path is empty")
	}
	if strings.TrimSpace(docID) == "" {
		return nil, fmt.Errorf("doc_id is empty")
	}
	if strings.TrimSpace(outDir) == "" {
		return nil, fmt.Errorf("out_dir is empty")
	}

	snapshot, err := paperast.Extract(sourceDOCX)
	if err != nil {
		return nil, fmt.Errorf("extract source AST from %s: %w", sourceDOCX, err)
	}
	pkg, err := ooxmlpkg.Open(sourceDOCX)
	if err != nil {
		return nil, fmt.Errorf("open source DOCX %s: %w", sourceDOCX, err)
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create worksheet output dir %s: %w", outDir, err)
	}

	var generated []string
	writeFile := func(name string, data []byte) error {
		p := filepath.Join(outDir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", p, err)
		}
		generated = append(generated, p)
		return nil
	}

	// 1. nodes.csv：与 import-csv(role) 100% 兼容，仅提供客观序号/NodeID/部件/120字原文预览
	nodeRows := [][]string{
		{"#", "NodeID", "部件", "原文预览", "role", "apply", "evidence_note"},
	}
	seenNode := make(map[string]bool, len(snapshot.Nodes))
	nodeSeq := 0
	for _, n := range snapshot.Nodes {
		if n.NodeType != "paragraph" {
			continue
		}
		if n.SourcePart != "" && n.SourcePart != "word/document.xml" {
			continue
		}
		if strings.TrimSpace(n.Text) == "" || strings.TrimSpace(n.NodeID) == "" || seenNode[n.NodeID] {
			continue
		}
		seenNode[n.NodeID] = true
		nodeSeq++
		part := n.SourcePart
		if part == "" {
			part = "word/document.xml"
		}
		nodeRows = append(nodeRows, []string{
			strconv.Itoa(nodeSeq),
			n.NodeID,
			part,
			compactPreviewText(n.Text, 120),
			"",
			"",
			"",
		})
	}
	nodesCSV, err := encodeCSVWithBOM(nodeRows)
	if err != nil {
		return nil, err
	}
	if err := writeFile("nodes.csv", nodesCSV); err != nil {
		return nil, err
	}

	// 2. page.csv：逐节客观几何锚点
	pageRows := [][]string{
		{"section_id", "break_type", "page_width_twips", "page_height_twips", "property", "want", "evidence_note"},
	}
	for _, s := range snapshot.Sections {
		pageRows = append(pageRows, []string{
			s.ID,
			s.BreakType,
			s.PageWidthTwips,
			s.PageHeightTwips,
			"",
			"",
			"",
		})
	}
	pageCSV, err := encodeCSVWithBOM(pageRows)
	if err != nil {
		return nil, err
	}
	if err := writeFile("page.csv", pageCSV); err != nil {
		return nil, err
	}

	// 3. table.csv：客观表格节点列表
	tableRows := [][]string{
		{"table_id", "source_part", "preview", "kind", "property", "want", "evidence_note"},
	}
	for _, n := range snapshot.Nodes {
		if n.NodeType != "table" || strings.TrimSpace(n.NodeID) == "" {
			continue
		}
		part := n.SourcePart
		if part == "" {
			part = "word/document.xml"
		}
		tableRows = append(tableRows, []string{
			n.NodeID,
			part,
			compactPreviewText(n.Text, 120),
			"",
			"",
			"",
			"",
		})
	}
	tableCSV, err := encodeCSVWithBOM(tableRows)
	if err != nil {
		return nil, err
	}
	if err := writeFile("table.csv", tableCSV); err != nil {
		return nil, err
	}

	// 4. header_footer.csv：全部 word/header*.xml 与 word/footer*.xml 部件
	hfPreviewByPart := make(map[string][]string)
	for _, n := range snapshot.Nodes {
		if n.NodeType != "header_paragraph" && n.NodeType != "footer_paragraph" {
			continue
		}
		part := strings.TrimSpace(n.SourcePart)
		if part == "" {
			continue
		}
		txt := compactPreviewText(n.Text, 60)
		if txt != "" {
			hfPreviewByPart[part] = append(hfPreviewByPart[part], txt)
		}
	}
	var hfParts []string
	for _, name := range pkg.Names() {
		lower := strings.ToLower(name)
		if (strings.HasPrefix(lower, "word/header") || strings.HasPrefix(lower, "word/footer")) && strings.HasSuffix(lower, ".xml") {
			hfParts = append(hfParts, name)
		}
	}
	sort.Strings(hfParts)
	hfRows := [][]string{
		{"part", "preview", "property", "want", "evidence_note"},
	}
	for _, part := range hfParts {
		preview := compactPreviewText(strings.Join(hfPreviewByPart[part], " | "), 120)
		hfRows = append(hfRows, []string{
			part,
			preview,
			"",
			"",
			"",
		})
	}
	hfCSV, err := encodeCSVWithBOM(hfRows)
	if err != nil {
		return nil, err
	}
	if err := writeFile("header_footer.csv", hfCSV); err != nil {
		return nil, err
	}

	// 5. toc.csv：仅依据客观 OOXML 域/超链接锚点收集，不使用 SemanticRole
	tocRows := [][]string{
		{"target_id", "anchor_hint", "preview", "property", "want", "evidence_note"},
	}
	seenTOC := make(map[string]bool)
	for _, n := range snapshot.Nodes {
		if strings.TrimSpace(n.NodeID) == "" {
			continue
		}
		hasTOCField := false
		for _, fc := range n.FieldCodes {
			if strings.Contains(strings.ToUpper(fc), "TOC") {
				hasTOCField = true
				break
			}
		}
		hasTOCID := n.TOCFieldID > 0
		hasHyperlink := len(n.HyperlinkAnchors) > 0
		if !hasTOCField && !hasTOCID && !hasHyperlink {
			continue
		}
		if seenTOC[n.NodeID] {
			continue
		}
		seenTOC[n.NodeID] = true
		var hints []string
		if hasTOCField {
			hints = append(hints, "field:TOC")
		}
		if hasTOCID {
			hints = append(hints, fmt.Sprintf("toc_field_id=%d", n.TOCFieldID))
		}
		if hasHyperlink {
			hints = append(hints, "anchors="+strings.Join(n.HyperlinkAnchors, ";"))
		}
		tocRows = append(tocRows, []string{
			n.NodeID,
			strings.Join(hints, "|"),
			compactPreviewText(n.Text, 120),
			"",
			"",
			"",
		})
	}
	tocCSV, err := encodeCSVWithBOM(tocRows)
	if err != nil {
		return nil, err
	}
	if err := writeFile("toc.csv", tocCSV); err != nil {
		return nil, err
	}

	// 6. rule.csv：模板期望规则空白模板
	ruleCSV, err := encodeCSVWithBOM([][]string{
		{"role", "property", "want", "evidence_note"},
	})
	if err != nil {
		return nil, err
	}
	if err := writeFile("rule.csv", ruleCSV); err != nil {
		return nil, err
	}

	// 7. output.csv 与 protected_output.csv：原子属性空白模板
	outputHeader := [][]string{
		{"node_id", "role", "path", "want", "evidence_note"},
	}
	outputCSV, err := encodeCSVWithBOM(outputHeader)
	if err != nil {
		return nil, err
	}
	if err := writeFile("output.csv", outputCSV); err != nil {
		return nil, err
	}
	if err := writeFile("protected_output.csv", outputCSV); err != nil {
		return nil, err
	}

	// 8. README-worksheets.md：标注操作指南
	readme := renderWorksheetsReadmeMarkdown(docID)
	if err := writeFile("README-worksheets.md", []byte(readme)); err != nil {
		return nil, err
	}

	return generated, nil
}

func encodeCSVWithBOM(rows [][]string) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	for _, row := range rows {
		if err := w.Write(row); err != nil {
			return nil, fmt.Errorf("encode CSV row: %w", err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush CSV writer: %w", err)
	}
	return buf.Bytes(), nil
}

func renderWorksheetsReadmeMarkdown(docID string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 人工双盲标注工作表指南：%s\n\n", docID)
	b.WriteString("> 严格遵守 `docs/annotation/annotation-spec-v1.md` 与 ADR-0005：所有工作表仅含源 OOXML 客观定位与原文预览，严禁参考或填入任何系统预测/AI 输出。\n")
	b.WriteString("> 标注员 A 与标注员 B 必须各自复制本目录副本后**独立盲标**，完成后再由第三位裁决人通过 `diff-annotations` 比对分歧并裁决。\n\n")

	b.WriteString("## 1. 工作表文件与导入类别对应\n\n")
	b.WriteString("| 文件 | 导入 `-category` | 主键 | 必填枚举/属性说明 |\n")
	b.WriteString("|---|---|---|---|\n")
	b.WriteString("| `nodes.csv` | `role` | `NodeID` | `role` 须属于 `document-role-v1`，`apply` 填 `TRUE`/`FALSE`/留空，`evidence_note` 必填 |\n")
	b.WriteString("| `rule.csv` | `rule` | `role + property` | 从对应**学校模板**独立摘录规则；如 `FontEastAsia`、`FontASCII`、`FontSizeHalfPt`、`Alignment`、`Line`、`LineRule`、`FirstLineChars`、`BeforeLines`、`AfterLines` |\n")
	b.WriteString("| `output.csv` | `output` | `node_id + path` | 期望输出原子 OOXML 路径（如 `r/rPr/rFonts/@eastAsia`、`r/rPr/sz/@val`、`pPr/jc/@val`、`pPr/spacing/@line`） |\n")
	b.WriteString("| `protected_output.csv` | `protected_output` | `node_id + path` | 不得误改的保护项路径（如封面学校名、声明页签名行、公式等） |\n")
	b.WriteString("| `page.csv` | `page` | `section_id + property` | 常见 `property`：`pgSz/@w`、`pgSz/@h`、`pgMar/@top`、`pgMar/@bottom`、`pgMar/@left`、`pgMar/@right`、`pgNumType/@fmt`、`pgNumType/@start` |\n")
	b.WriteString("| `table.csv` | `table` | `table_id + property` | `kind` 仅允许 `data_table`、`layout_table`、`figure`；常见 `property`：`semantic_kind`、`table_style`、`tblHeader`、`cantSplit` |\n")
	b.WriteString("| `header_footer.csv` | `header_footer` | `part + property` | 常见 `property`：`text`、`page_num_format`、`different_first_page`、`different_odd_even`、`link_to_previous` |\n")
	b.WriteString("| `toc.csv` | `toc` | `target_id + property` | `target_id` 可用表内具体 `NodeID` 或 `toc:title`/`toc:field`；常见 `property`：`text`、`max_levels`、`leader`、`is_toc_entry` |\n\n")

	b.WriteString("## 2. 合法角色词汇表（`document-role-v1`）\n\n")
	b.WriteString("```text\n")
	b.WriteString(documentrole.Names)
	b.WriteString("\n```\n\n")

	b.WriteString("## 3. 避免 Cohen's κ 退化提醒\n\n")
	b.WriteString("- 根据一致性校验逻辑，当某个类别所有样本的 `want`（或 `kind:want`）全部完全相同时，机会一致率 $p_e=1.0$ 会触发 `degenerate=true` 从而无法通过 `meets_threshold`。\n")
	b.WriteString("- 建议每个类别至少包含多属性维度或多个实际样本（例如 `page` 同节同时标 `pgSz/@w`、`pgSz/@h`、`pgMar/@top`；`table` 同时覆盖 `layout_table` 与 `data_table`；`header_footer` 覆盖页眉文字与页码格式等），并注意标注同一类属性时若只标单一重复键（如每篇仅标同一常量）也会退化。\n\n")

	b.WriteString("## 4. 导入、比对分歧与校验命令模板\n\n")
	b.WriteString("```powershell\n")
	b.WriteString("# 导入各类别人工标注 CSV 到已有骨架 JSON（保留其他类别）\n")
	b.WriteString("go run ./cmd/humanset_tool import-csv -category page -csv <page.csv> -out <annotator-a.json>\n")
	b.WriteString("go run ./cmd/humanset_tool import-csv -category table -csv <table.csv> -out <annotator-a.json>\n")
	b.WriteString("go run ./cmd/humanset_tool import-csv -category header_footer -csv <header_footer.csv> -out <annotator-a.json>\n")
	b.WriteString("go run ./cmd/humanset_tool import-csv -category toc -csv <toc.csv> -out <annotator-a.json>\n")
	b.WriteString("go run ./cmd/humanset_tool import-csv -category rule -csv <rule.csv> -out <annotator-a.json>\n")
	b.WriteString("go run ./cmd/humanset_tool import-csv -category output -csv <output.csv> -out <annotator-a.json> -source <source.docx>\n")
	b.WriteString("go run ./cmd/humanset_tool import-csv -category protected_output -csv <protected_output.csv> -out <annotator-a.json> -source <source.docx>\n\n")
	b.WriteString("# 比对 A 与 B 的全类别分歧，输出给第三人裁决\n")
	b.WriteString("go run ./cmd/humanset_tool diff-annotations -a <annotator-a.json> -b <annotator-b.json> -out <disagreements.csv>\n")
	b.WriteString("```\n")
	return b.String()
}
