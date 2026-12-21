package humanset

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
)

// ParseRulesCSV 解析人工填写的模板规则标注 CSV（role, property, want, evidence_note）。
func ParseRulesCSV(data []byte) ([]RuleAnnotation, error) {
	items := make([]RuleAnnotation, 0, 16)
	seen := make(map[string]int)
	err := iterateCSVRows(data, []string{"role", "property", "want", "evidence_note"}, func(rowNum int, get func(string) string) error {
		role := get("role")
		prop := get("property")
		want := get("want")
		note := get("evidence_note")
		if !documentrole.Valid(role) {
			return fmt.Errorf("row %d: invalid role %q (not in document-role-v1)", rowNum, role)
		}
		if prop == "" || want == "" || note == "" {
			return fmt.Errorf("row %d (%s.%s): property, want and evidence_note must be non-empty", rowNum, role, prop)
		}
		key := role + "|" + prop
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("row %d: duplicate rule annotation %s (first seen at row %d)", rowNum, key, prev)
		}
		seen[key] = rowNum
		items = append(items, RuleAnnotation{
			Role:         role,
			Property:     prop,
			Want:         want,
			EvidenceNote: note,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ParsePropertiesCSV 解析人工填写的期望输出或受保护原子属性 CSV（node_id, role, path, want, evidence_note）。
func ParsePropertiesCSV(data []byte) ([]PropertyAnnotation, error) {
	items := make([]PropertyAnnotation, 0, 16)
	seen := make(map[string]int)
	err := iterateCSVRows(data, []string{"node_id", "role", "path", "want", "evidence_note"}, func(rowNum int, get func(string) string) error {
		nodeID := get("node_id")
		role := get("role")
		path := get("path")
		want := get("want")
		note := get("evidence_note")
		if nodeID == "" {
			return fmt.Errorf("row %d: node_id is empty", rowNum)
		}
		if !documentrole.Valid(role) {
			return fmt.Errorf("row %d (%s): invalid role %q (not in document-role-v1)", rowNum, nodeID, role)
		}
		if path == "" || want == "" || note == "" {
			return fmt.Errorf("row %d (%s): path, want and evidence_note must be non-empty", rowNum, nodeID)
		}
		key := nodeID + "|" + path
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("row %d: duplicate property annotation %s (first seen at row %d)", rowNum, key, prev)
		}
		seen[key] = rowNum
		items = append(items, PropertyAnnotation{
			NodeID:       nodeID,
			Role:         role,
			Path:         path,
			Want:         want,
			EvidenceNote: note,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ParsePageCSV 解析人工填写的页面设置标注 CSV（section_id, property, want, evidence_note）。
func ParsePageCSV(data []byte) ([]PageAnnotation, error) {
	items := make([]PageAnnotation, 0, 16)
	seen := make(map[string]int)
	err := iterateCSVRows(data, []string{"section_id", "property", "want", "evidence_note"}, func(rowNum int, get func(string) string) error {
		sectID := get("section_id")
		prop := get("property")
		want := get("want")
		note := get("evidence_note")
		if sectID == "" || prop == "" || want == "" || note == "" {
			return fmt.Errorf("row %d: section_id, property, want and evidence_note must be non-empty", rowNum)
		}
		key := sectID + "|" + prop
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("row %d: duplicate page annotation %s (first seen at row %d)", rowNum, key, prev)
		}
		seen[key] = rowNum
		items = append(items, PageAnnotation{
			SectionID:    sectID,
			Property:     prop,
			Want:         want,
			EvidenceNote: note,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ParseTableCSV 解析人工填写的表格语义与格式标注 CSV（table_id, kind, property, want, evidence_note）。
func ParseTableCSV(data []byte) ([]TableAnnotation, error) {
	items := make([]TableAnnotation, 0, 16)
	seen := make(map[string]int)
	err := iterateCSVRows(data, []string{"table_id", "kind", "property", "want", "evidence_note"}, func(rowNum int, get func(string) string) error {
		tableID := get("table_id")
		kind := get("kind")
		prop := get("property")
		want := get("want")
		note := get("evidence_note")
		if tableID == "" || prop == "" || want == "" || note == "" {
			return fmt.Errorf("row %d: table_id, property, want and evidence_note must be non-empty", rowNum)
		}
		switch kind {
		case "data_table", "layout_table", "figure":
		default:
			return fmt.Errorf("row %d (%s): invalid table kind %q (want data_table, layout_table or figure)", rowNum, tableID, kind)
		}
		key := tableID + "|" + prop
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("row %d: duplicate table annotation %s (first seen at row %d)", rowNum, key, prev)
		}
		seen[key] = rowNum
		items = append(items, TableAnnotation{
			TableID:      tableID,
			Kind:         kind,
			Property:     prop,
			Want:         want,
			EvidenceNote: note,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ParseHeaderFooterCSV 解析人工填写的页眉页脚标注 CSV（part, property, want, evidence_note）。
func ParseHeaderFooterCSV(data []byte) ([]HeaderFooterAnnotation, error) {
	items := make([]HeaderFooterAnnotation, 0, 16)
	seen := make(map[string]int)
	err := iterateCSVRows(data, []string{"part", "property", "want", "evidence_note"}, func(rowNum int, get func(string) string) error {
		part := get("part")
		prop := get("property")
		want := get("want")
		note := get("evidence_note")
		if part == "" || prop == "" || want == "" || note == "" {
			return fmt.Errorf("row %d: part, property, want and evidence_note must be non-empty", rowNum)
		}
		key := part + "|" + prop
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("row %d: duplicate header_footer annotation %s (first seen at row %d)", rowNum, key, prev)
		}
		seen[key] = rowNum
		items = append(items, HeaderFooterAnnotation{
			Part:         part,
			Property:     prop,
			Want:         want,
			EvidenceNote: note,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ParseTOCCSV 解析人工填写的目录标注 CSV（target_id, property, want, evidence_note）。
func ParseTOCCSV(data []byte) ([]TOCAnnotation, error) {
	items := make([]TOCAnnotation, 0, 16)
	seen := make(map[string]int)
	err := iterateCSVRows(data, []string{"target_id", "property", "want", "evidence_note"}, func(rowNum int, get func(string) string) error {
		targetID := get("target_id")
		prop := get("property")
		want := get("want")
		note := get("evidence_note")
		if targetID == "" || prop == "" || want == "" || note == "" {
			return fmt.Errorf("row %d: target_id, property, want and evidence_note must be non-empty", rowNum)
		}
		key := targetID + "|" + prop
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("row %d: duplicate toc annotation %s (first seen at row %d)", rowNum, key, prev)
		}
		seen[key] = rowNum
		items = append(items, TOCAnnotation{
			TargetID:     targetID,
			Property:     prop,
			Want:         want,
			EvidenceNote: note,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ImportCategoryCSVIntoAnnotation 按类别将人工填写的 CSV 导入到目标标注 JSON，
// 仅替换对应类别数组，保留其余类别和文件头元信息。
func ImportCategoryCSVIntoAnnotation(category, annPath, csvPath, sourceDOCX string) (int, error) {
	normCat := strings.ToLower(strings.TrimSpace(category))
	switch normCat {
	case "", "role", "nodes":
		return ImportNodesCSVIntoAnnotation(annPath, csvPath, sourceDOCX)
	}

	csvBytes, err := os.ReadFile(csvPath)
	if err != nil {
		return 0, fmt.Errorf("read csv %s: %w", csvPath, err)
	}
	ann, err := LoadAnnotation(annPath)
	if err != nil {
		return 0, fmt.Errorf("load target annotation JSON %s: %w", annPath, err)
	}

	var count int
	switch normCat {
	case "rule":
		items, parseErr := ParseRulesCSV(csvBytes)
		if parseErr != nil {
			return 0, parseErr
		}
		ann.Rules = items
		count = len(items)
	case "output", "protected_output":
		items, parseErr := ParsePropertiesCSV(csvBytes)
		if parseErr != nil {
			return 0, parseErr
		}
		if strings.TrimSpace(sourceDOCX) != "" {
			if err := verifyPropertyNodeIDsExist(items, sourceDOCX); err != nil {
				return 0, err
			}
		}
		if normCat == "output" {
			ann.Output = items
		} else {
			ann.Protected = items
		}
		count = len(items)
	case "page":
		items, parseErr := ParsePageCSV(csvBytes)
		if parseErr != nil {
			return 0, parseErr
		}
		ann.Page = items
		count = len(items)
	case "table":
		items, parseErr := ParseTableCSV(csvBytes)
		if parseErr != nil {
			return 0, parseErr
		}
		ann.Table = items
		count = len(items)
	case "header_footer":
		items, parseErr := ParseHeaderFooterCSV(csvBytes)
		if parseErr != nil {
			return 0, parseErr
		}
		ann.HeaderFooter = items
		count = len(items)
	case "toc":
		items, parseErr := ParseTOCCSV(csvBytes)
		if parseErr != nil {
			return 0, parseErr
		}
		ann.TOC = items
		count = len(items)
	default:
		return 0, fmt.Errorf("unsupported category %q: want role, rule, output, protected_output, page, table, header_footer or toc", category)
	}

	if err := writeNormalizedJSON(annPath, ann); err != nil {
		return 0, fmt.Errorf("write annotation JSON %s: %w", annPath, err)
	}
	return count, nil
}

func verifyPropertyNodeIDsExist(items []PropertyAnnotation, sourceDOCX string) error {
	sourceIDs, err := extractSourceNodeIDs(sourceDOCX)
	if err != nil {
		return fmt.Errorf("extract source DOCX %s: %w", sourceDOCX, err)
	}
	var missing []string
	for _, item := range items {
		if !sourceIDs[item.NodeID] {
			missing = append(missing, item.NodeID)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%d node_id(s) not found in source DOCX %s: %s", len(missing), sourceDOCX, strings.Join(missing, ", "))
	}
	return nil
}

func iterateCSVRows(data []byte, requiredCols []string, handle func(rowNum int, get func(string) string) error) error {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	reader := csv.NewReader(bytes.NewReader(trimmed))
	reader.FieldsPerRecord = -1

	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("read CSV header: %w", err)
	}
	colIdx := make(map[string]int, len(header))
	for i, name := range header {
		colIdx[strings.ToLower(strings.TrimSpace(name))] = i
	}
	maxCol := 0
	for _, req := range requiredCols {
		idx, ok := colIdx[req]
		if !ok {
			return fmt.Errorf("CSV header missing required column %q (got %v)", req, header)
		}
		if idx > maxCol {
			maxCol = idx
		}
	}

	var errs []string
	rowCount := 0
	rowNum := 1
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		rowNum++
		if err != nil {
			return fmt.Errorf("parse CSV row %d: %w", rowNum, err)
		}
		if isBlankCSVRow(row) {
			continue
		}
		if len(row) <= maxCol {
			errs = append(errs, fmt.Sprintf("row %d: expected at least %d columns, got %d", rowNum, maxCol+1, len(row)))
			continue
		}
		get := func(col string) string {
			return strings.TrimSpace(row[colIdx[col]])
		}
		rowCount++
		if handleErr := handle(rowNum, get); handleErr != nil {
			errs = append(errs, handleErr.Error())
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("CSV validation failed (%d errors):\n  %s", len(errs), strings.Join(errs, "\n  "))
	}
	if rowCount == 0 {
		return fmt.Errorf("CSV contains no annotation rows")
	}
	return nil
}
