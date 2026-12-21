package humanset

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
)

// ParseNodesCSV 解析人工填写的段落标注 CSV 并执行严格校验：
// 必须包含 node_id(或 nodeid)、role、apply、evidence_note 列；
// 拒绝空 node_id、重复 node_id、非 document-role-v1 角色、非法 apply 值及空 evidence_note。
func ParseNodesCSV(data []byte) ([]NodeAnnotation, error) {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	reader := csv.NewReader(bytes.NewReader(trimmed))
	reader.FieldsPerRecord = -1

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read CSV header: %w", err)
	}
	colIdx := make(map[string]int, len(header))
	for i, name := range header {
		norm := strings.ToLower(strings.TrimSpace(name))
		colIdx[norm] = i
	}

	nodeCol, okNode := colIdx["node_id"]
	if !okNode {
		nodeCol, okNode = colIdx["nodeid"]
	}
	roleCol, okRole := colIdx["role"]
	applyCol, okApply := colIdx["apply"]
	noteCol, okNote := colIdx["evidence_note"]
	if !okNode || !okRole || !okApply || !okNote {
		return nil, fmt.Errorf("CSV header must contain node_id/nodeid, role, apply and evidence_note (got %v)", header)
	}

	nodes := make([]NodeAnnotation, 0, 128)
	seen := make(map[string]int)
	var errs []string
	rowNum := 1
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		rowNum++
		if err != nil {
			return nil, fmt.Errorf("parse CSV row %d: %w", rowNum, err)
		}
		// 跳过整行全空的末尾行
		if isBlankCSVRow(row) {
			continue
		}
		if len(row) <= nodeCol || len(row) <= roleCol || len(row) <= applyCol || len(row) <= noteCol {
			errs = append(errs, fmt.Sprintf("row %d: expected at least %d columns, got %d", rowNum, max4(nodeCol, roleCol, applyCol, noteCol)+1, len(row)))
			continue
		}

		nodeID := strings.TrimSpace(row[nodeCol])
		role := strings.TrimSpace(row[roleCol])
		applyRaw := strings.TrimSpace(row[applyCol])
		note := strings.TrimSpace(row[noteCol])

		if nodeID == "" {
			errs = append(errs, fmt.Sprintf("row %d: node_id is empty", rowNum))
			continue
		}
		if prevRow, dup := seen[nodeID]; dup {
			errs = append(errs, fmt.Sprintf("row %d: duplicate node_id %q (first seen at row %d)", rowNum, nodeID, prevRow))
			continue
		}
		seen[nodeID] = rowNum

		if !documentrole.Valid(role) {
			errs = append(errs, fmt.Sprintf("row %d (%s): invalid role %q (not in document-role-v1)", rowNum, nodeID, role))
			continue
		}
		if note == "" {
			errs = append(errs, fmt.Sprintf("row %d (%s): evidence_note is empty", rowNum, nodeID))
			continue
		}

		var applyPtr *bool
		if applyRaw != "" {
			parsed, parseErr := strconv.ParseBool(strings.ToLower(applyRaw))
			if parseErr != nil {
				errs = append(errs, fmt.Sprintf("row %d (%s): invalid apply value %q", rowNum, nodeID, applyRaw))
				continue
			}
			applyPtr = &parsed
		}

		nodes = append(nodes, NodeAnnotation{
			NodeID:       nodeID,
			Role:         role,
			Apply:        applyPtr,
			EvidenceNote: note,
		})
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("CSV validation failed (%d errors):\n  %s", len(errs), strings.Join(errs, "\n  "))
	}
	if len(nodes) == 0 {
		return nil, fmt.Errorf("CSV contains no annotation rows")
	}
	return nodes, nil
}

// ImportNodesCSVIntoAnnotation 将 CSV 中的段落标注导入到已有标注 JSON（保留顶层元信息与其他六类数组）。
// 若传入非空的 sourceDOCX，还会核对所有 node_id 均确实存在于源 DOCX。
func ImportNodesCSVIntoAnnotation(annPath, csvPath, sourceDOCX string) (int, error) {
	csvBytes, err := os.ReadFile(csvPath)
	if err != nil {
		return 0, fmt.Errorf("read csv %s: %w", csvPath, err)
	}
	nodes, err := ParseNodesCSV(csvBytes)
	if err != nil {
		return 0, err
	}

	if strings.TrimSpace(sourceDOCX) != "" {
		sourceIDs, err := extractSourceNodeIDs(sourceDOCX)
		if err != nil {
			return 0, fmt.Errorf("extract source DOCX %s: %w", sourceDOCX, err)
		}
		var missing []string
		for _, n := range nodes {
			if !sourceIDs[n.NodeID] {
				missing = append(missing, n.NodeID)
			}
		}
		if len(missing) > 0 {
			return 0, fmt.Errorf("%d node_id(s) not found in source DOCX %s: %s", len(missing), sourceDOCX, strings.Join(missing, ", "))
		}
	}

	ann, err := LoadAnnotation(annPath)
	if err != nil {
		return 0, fmt.Errorf("load target annotation JSON %s: %w", annPath, err)
	}
	ann.Nodes = nodes
	if err := writeNormalizedJSON(annPath, ann); err != nil {
		return 0, fmt.Errorf("write annotation JSON %s: %w", annPath, err)
	}
	return len(nodes), nil
}

func isBlankCSVRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func max4(a, b, c, d int) int {
	m := a
	for _, v := range []int{b, c, d} {
		if v > m {
			m = v
		}
	}
	return m
}
