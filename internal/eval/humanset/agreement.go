package humanset

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
)

// KappaResult 记录单个标注类别的双盲一致性统计结果。
type KappaResult struct {
	Pairs             int      `json:"pairs"`
	ObservedAgreement float64  `json:"observed_agreement"`
	ExpectedAgreement float64  `json:"expected_agreement"`
	Kappa             *float64 `json:"kappa"`
	Degenerate        bool     `json:"degenerate"`
	MeetsThreshold    bool     `json:"meets_threshold"`
}

// CohenKappa 计算两个等长标注序列的 Cohen's κ。
// 当所有样本全部落入同一类别导致 1 - p_e <= 1e-12 时，标记 Degenerate=true 且 Kappa=nil，
// 避免退化分布被误判为 1.0。
func CohenKappa(a, b []string, threshold float64) (KappaResult, error) {
	if len(a) != len(b) {
		return KappaResult{}, fmt.Errorf("annotation pair length mismatch: %d vs %d", len(a), len(b))
	}
	n := len(a)
	if n == 0 {
		return KappaResult{}, nil
	}
	countsA := make(map[string]int)
	countsB := make(map[string]int)
	labels := make(map[string]bool)
	agree := 0
	for i := 0; i < n; i++ {
		la, lb := a[i], b[i]
		if la == lb {
			agree++
		}
		countsA[la]++
		countsB[lb]++
		labels[la] = true
		labels[lb] = true
	}
	nf := float64(n)
	po := float64(agree) / nf
	pe := 0.0
	for label := range labels {
		pe += (float64(countsA[label]) / nf) * (float64(countsB[label]) / nf)
	}
	res := KappaResult{
		Pairs:             n,
		ObservedAgreement: po,
		ExpectedAgreement: pe,
	}
	if 1.0-pe <= 1e-12 {
		res.Degenerate = true
		res.MeetsThreshold = false
		return res, nil
	}
	k := (po - pe) / (1.0 - pe)
	if math.IsNaN(k) || math.IsInf(k, 0) {
		res.Degenerate = true
		return res, nil
	}
	res.Kappa = &k
	res.MeetsThreshold = k >= threshold
	return res, nil
}

// ComputeDatasetAgreement 按七个类别汇总标注员 A 与 B 的双盲一致性。
// 单侧遗漏条目会按 "<missing>" 对齐入对，确保漏标不会虚高一致率。
func ComputeDatasetAgreement(dir string, manifest Manifest, threshold float64) (map[string]KappaResult, error) {
	pairsByCat := make(map[string][2]map[string]string, len(AllCategories))
	for _, cat := range AllCategories {
		pairsByCat[cat] = [2]map[string]string{make(map[string]string), make(map[string]string)}
	}
	for _, doc := range manifest.Documents {
		relA, err := normalizeRelativePath(doc.Annotations.AnnotatorA)
		if err != nil {
			return nil, err
		}
		relB, err := normalizeRelativePath(doc.Annotations.AnnotatorB)
		if err != nil {
			return nil, err
		}
		annA, err := LoadAnnotation(filepath.Join(dir, filepath.FromSlash(relA)))
		if err != nil {
			return nil, fmt.Errorf("load annotator_a for %s: %w", doc.DocID, err)
		}
		annB, err := LoadAnnotation(filepath.Join(dir, filepath.FromSlash(relB)))
		if err != nil {
			return nil, fmt.Errorf("load annotator_b for %s: %w", doc.DocID, err)
		}
		collectAnnotationLabels(doc.DocID, annA, 0, pairsByCat)
		collectAnnotationLabels(doc.DocID, annB, 1, pairsByCat)
	}

	results := make(map[string]KappaResult, len(AllCategories))
	for _, cat := range AllCategories {
		mapA := pairsByCat[cat][0]
		mapB := pairsByCat[cat][1]
		keysSet := make(map[string]bool, len(mapA)+len(mapB))
		for k := range mapA {
			keysSet[k] = true
		}
		for k := range mapB {
			keysSet[k] = true
		}
		keys := make([]string, 0, len(keysSet))
		for k := range keysSet {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		seqA := make([]string, len(keys))
		seqB := make([]string, len(keys))
		for i, k := range keys {
			va, okA := mapA[k]
			if !okA {
				va = "<missing>"
			}
			vb, okB := mapB[k]
			if !okB {
				vb = "<missing>"
			}
			seqA[i] = va
			seqB[i] = vb
		}
		res, err := CohenKappa(seqA, seqB, threshold)
		if err != nil {
			return nil, fmt.Errorf("category %s kappa: %w", cat, err)
		}
		results[cat] = res
	}
	return results, nil
}

func collectAnnotationLabels(docID string, file AnnotationFile, slot int, dst map[string][2]map[string]string) {
	for _, n := range file.Nodes {
		key := docID + "|node|" + strings.TrimSpace(n.NodeID)
		dst["role"][slot][key] = strings.TrimSpace(n.Role)
	}
	for _, r := range file.Rules {
		key := docID + "|rule|" + strings.TrimSpace(r.Role) + "|" + strings.TrimSpace(r.Property)
		dst["rule"][slot][key] = strings.TrimSpace(r.Want)
	}
	for _, o := range file.Output {
		key := docID + "|output|" + strings.TrimSpace(o.NodeID) + "|" + strings.TrimSpace(o.Path)
		dst["output"][slot][key] = strings.TrimSpace(o.Want)
	}
	for _, p := range file.Page {
		key := docID + "|page|" + strings.TrimSpace(p.SectionID) + "|" + strings.TrimSpace(p.Property)
		dst["page"][slot][key] = strings.TrimSpace(p.Want)
	}
	for _, t := range file.Table {
		key := docID + "|table|" + strings.TrimSpace(t.TableID) + "|" + strings.TrimSpace(t.Property)
		dst["table"][slot][key] = strings.TrimSpace(t.Kind) + ":" + strings.TrimSpace(t.Want)
	}
	for _, hf := range file.HeaderFooter {
		key := docID + "|hf|" + strings.TrimSpace(hf.Part) + "|" + strings.TrimSpace(hf.Property)
		dst["header_footer"][slot][key] = strings.TrimSpace(hf.Want)
	}
	for _, tc := range file.TOC {
		key := docID + "|toc|" + strings.TrimSpace(tc.TargetID) + "|" + strings.TrimSpace(tc.Property)
		dst["toc"][slot][key] = strings.TrimSpace(tc.Want)
	}
}
