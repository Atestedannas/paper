package humanset

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// AnnotationDisagreement 表示同一篇文档在 annotator_a 与 annotator_b 之间的单条标注分歧。
type AnnotationDisagreement struct {
	DocID           string `json:"doc_id"`
	Category        string `json:"category"`
	ItemKey         string `json:"item_key"`
	AnnotatorAValue string `json:"annotator_a_value"`
	AnnotatorBValue string `json:"annotator_b_value"`
}

// DiffAnnotationFiles 逐类别比对两份标注 JSON 文件（通常为 annotator-a.json 与 annotator-b.json），
// 返回所有不一致或单侧缺失的分歧列表，按类别与主键排序。
func DiffAnnotationFiles(annAPath, annBPath string) ([]AnnotationDisagreement, error) {
	annA, err := LoadAnnotation(annAPath)
	if err != nil {
		return nil, fmt.Errorf("load annotator_a %s: %w", annAPath, err)
	}
	annB, err := LoadAnnotation(annBPath)
	if err != nil {
		return nil, fmt.Errorf("load annotator_b %s: %w", annBPath, err)
	}
	if annA.DocID != "" && annB.DocID != "" && annA.DocID != annB.DocID {
		return nil, fmt.Errorf("doc_id mismatch: %q vs %q", annA.DocID, annB.DocID)
	}
	docID := annA.DocID
	if docID == "" {
		docID = annB.DocID
	}

	categories := []string{
		"role",
		"role_apply",
		"rule",
		"output",
		"protected_output",
		"page",
		"table",
		"header_footer",
		"toc",
	}
	mapA := extractDiffLabelsByCategory(annA)
	mapB := extractDiffLabelsByCategory(annB)

	var diffs []AnnotationDisagreement
	for _, cat := range categories {
		aMap := mapA[cat]
		bMap := mapB[cat]
		keySet := make(map[string]bool, len(aMap)+len(bMap))
		for k := range aMap {
			keySet[k] = true
		}
		for k := range bMap {
			keySet[k] = true
		}
		keys := make([]string, 0, len(keySet))
		for k := range keySet {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, key := range keys {
			va, okA := aMap[key]
			if !okA {
				va = "<missing>"
			}
			vb, okB := bMap[key]
			if !okB {
				vb = "<missing>"
			}
			if va == vb {
				continue
			}
			diffs = append(diffs, AnnotationDisagreement{
				DocID:           docID,
				Category:        cat,
				ItemKey:         key,
				AnnotatorAValue: va,
				AnnotatorBValue: vb,
			})
		}
	}
	return diffs, nil
}

// RenderDisagreementsCSV 将双盲分歧列表编码为带 UTF-8 BOM 的裁决对照 CSV。
func RenderDisagreementsCSV(items []AnnotationDisagreement) ([]byte, error) {
	rows := make([][]string, 0, len(items)+1)
	rows = append(rows, []string{
		"doc_id",
		"category",
		"item_key",
		"annotator_a_value",
		"annotator_b_value",
		"adjudicated_decision",
		"evidence_note",
	})
	for _, it := range items {
		rows = append(rows, []string{
			it.DocID,
			it.Category,
			it.ItemKey,
			it.AnnotatorAValue,
			it.AnnotatorBValue,
			"",
			"",
		})
	}
	return encodeCSVWithBOM(rows)
}

func extractDiffLabelsByCategory(file AnnotationFile) map[string]map[string]string {
	out := map[string]map[string]string{
		"role":             make(map[string]string),
		"role_apply":       make(map[string]string),
		"rule":             make(map[string]string),
		"output":           make(map[string]string),
		"protected_output": make(map[string]string),
		"page":             make(map[string]string),
		"table":            make(map[string]string),
		"header_footer":    make(map[string]string),
		"toc":              make(map[string]string),
	}
	for _, n := range file.Nodes {
		id := strings.TrimSpace(n.NodeID)
		out["role"][id] = strings.TrimSpace(n.Role)
		out["role_apply"][id] = formatApplyPtr(n.Apply)
	}
	for _, r := range file.Rules {
		key := strings.TrimSpace(r.Role) + "|" + strings.TrimSpace(r.Property)
		out["rule"][key] = strings.TrimSpace(r.Want)
	}
	for _, o := range file.Output {
		key := strings.TrimSpace(o.NodeID) + "|" + strings.TrimSpace(o.Path)
		out["output"][key] = strings.TrimSpace(o.Want)
	}
	for _, p := range file.Protected {
		key := strings.TrimSpace(p.NodeID) + "|" + strings.TrimSpace(p.Path)
		out["protected_output"][key] = strings.TrimSpace(p.Want)
	}
	for _, p := range file.Page {
		key := strings.TrimSpace(p.SectionID) + "|" + strings.TrimSpace(p.Property)
		out["page"][key] = strings.TrimSpace(p.Want)
	}
	for _, t := range file.Table {
		key := strings.TrimSpace(t.TableID) + "|" + strings.TrimSpace(t.Property)
		out["table"][key] = strings.TrimSpace(t.Kind) + ":" + strings.TrimSpace(t.Want)
	}
	for _, hf := range file.HeaderFooter {
		key := strings.TrimSpace(hf.Part) + "|" + strings.TrimSpace(hf.Property)
		out["header_footer"][key] = strings.TrimSpace(hf.Want)
	}
	for _, tc := range file.TOC {
		key := strings.TrimSpace(tc.TargetID) + "|" + strings.TrimSpace(tc.Property)
		out["toc"][key] = strings.TrimSpace(tc.Want)
	}
	return out
}

func formatApplyPtr(v *bool) string {
	if v == nil {
		return "<unset>"
	}
	return strconv.FormatBool(*v)
}
