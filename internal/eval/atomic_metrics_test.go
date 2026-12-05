package eval

import (
	"fmt"
	"strings"
	"testing"
)

type atomKey struct{ document, node, property string }

// Atom expectations come only from the independent corpus, never from the
// extracted template or the writer. Missing observations remain in the denominator.
type atomicReport struct {
	Scope              string            `json:"scope"`
	Mandatory          metric            `json:"mandatory_format_atom_pass_rate"`
	Documents          metric            `json:"document_all_pass_rate"`
	PerCategory        map[string]metric `json:"per_category"`
	Above99Percent     bool              `json:"atom_target_gt_99_met"`
	AtLeast95Documents bool              `json:"document_target_ge_95_met"`
	Uncovered          []string          `json:"uncovered_categories"`
	AcceptanceEligible bool              `json:"production_acceptance_eligible"`
}

func atomCategory(path string) string {
	switch {
	case strings.HasPrefix(path, "r/rPr/"):
		return "character"
	case strings.HasPrefix(path, "pPr/outlineLvl/"), strings.HasPrefix(path, "pPr/numPr/"):
		return "heading_numbering"
	case strings.HasPrefix(path, "pPr/"):
		return "paragraph"
	default:
		return "unsupported"
	}
}

func validateAtomAnnotations(c corpus) error {
	seen := map[atomKey]bool{}
	for _, document := range c.Cases {
		for _, p := range document.Output {
			key := atomKey{document.ID, p.ID, p.Path}
			if p.ID == "" || p.Path == "" || seen[key] || atomCategory(p.Path) == "unsupported" {
				return fmt.Errorf("invalid or duplicate format atom %v", key)
			}
			seen[key] = true
		}
	}
	return nil
}

func summarizeAtoms(c corpus, observations map[atomKey]bool, documentPassed map[string]bool) atomicReport {
	summary := atomicReport{Scope: "independently_annotated_engineering_corpus_output_properties", PerCategory: map[string]metric{}}
	for _, document := range c.Cases {
		all := len(document.Output) > 0 && documentPassed[document.ID]
		for _, p := range document.Output {
			pass := observations[atomKey{document.ID, p.ID, p.Path}]
			summary.Mandatory.add(pass)
			category := atomCategory(p.Path)
			count := summary.PerCategory[category]
			count.add(pass)
			summary.PerCategory[category] = count
			all = all && pass
		}
		// A case with no executable target annotations cannot demonstrate full
		// document compliance. Expected review decisions are not document passes.
		summary.Documents.add(all)
	}
	for _, category := range []string{"page", "paragraph", "character", "heading_numbering", "table", "header_footer", "toc"} {
		if summary.PerCategory[category].Denominator == 0 {
			summary.PerCategory[category] = metric{} // null percentage, not 100%.
			summary.Uncovered = append(summary.Uncovered, category)
		}
	}
	summary.Above99Percent = summary.Mandatory.Percent != nil && *summary.Mandatory.Percent > 99
	summary.AtLeast95Documents = summary.Documents.Percent != nil && *summary.Documents.Percent >= 95
	// Synthetic, non-reviewed samples cannot authorize a production accuracy
	// claim, regardless of the numerical threshold or sample count.
	return summary
}

func TestAtomMetricsKeepMissingAndReviewedDocuments(t *testing.T) {
	c := corpus{Cases: []fixture{
		{ID: "a", Output: []property{{ID: "p", Path: "r/rPr/sz/@val"}, {ID: "p", Path: "pPr/spacing/@line"}}},
		{ID: "b", Output: []property{{ID: "p", Path: "r/rPr/sz/@val"}}},
		{ID: "empty"},
	}}
	got := summarizeAtoms(c, map[atomKey]bool{{"a", "p", "r/rPr/sz/@val"}: true, {"b", "p", "r/rPr/sz/@val"}: true}, map[string]bool{"a": true, "empty": true})
	if got.Mandatory.Numerator != 2 || got.Mandatory.Denominator != 3 || got.Documents.Numerator != 0 || got.Documents.Denominator != 3 || got.Above99Percent || got.AcceptanceEligible || got.PerCategory["table"].Percent != nil {
		t.Fatalf("summarizeAtoms(missing, review, empty) = %#v, want 2/3 atoms, 0/3 documents, no acceptance", got)
	}
	if empty := summarizeAtoms(corpus{}, nil, nil); empty.Mandatory.Percent != nil || empty.Documents.Percent != nil || empty.Above99Percent {
		t.Fatalf("summarizeAtoms(empty) = %#v, want null rates and no target met", empty)
	}
	c.Cases[0].Output = append(c.Cases[0].Output, c.Cases[0].Output[0])
	if err := validateAtomAnnotations(c); err == nil {
		t.Error("validateAtomAnnotations(duplicate) = nil, want error instead of an inflated denominator")
	}
}

func TestAtomThresholdIsStrictlyAbove99(t *testing.T) {
	c := corpus{Cases: []fixture{{ID: "a"}}}
	observations := map[atomKey]bool{}
	for i := 0; i < 100; i++ {
		id := fmt.Sprint(i)
		c.Cases[0].Output = append(c.Cases[0].Output, property{ID: id, Path: "r/rPr/sz/@val"})
		observations[atomKey{"a", id, "r/rPr/sz/@val"}] = i != 0
	}
	if got := summarizeAtoms(c, observations, nil); got.Above99Percent {
		t.Fatalf("summarizeAtoms(99/100).Above99Percent = true, want false")
	}
	observations[atomKey{"a", "0", "r/rPr/sz/@val"}] = true
	if got := summarizeAtoms(c, observations, nil); !got.Above99Percent || got.Documents.Numerator != 0 {
		t.Fatalf("summarizeAtoms(100/100, unverified document) = %#v, want atom target only", got)
	}
}
