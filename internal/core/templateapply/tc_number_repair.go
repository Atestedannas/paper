package templateapply

import (
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// ApplyTCNumberRepairs corrects only source TC numeric prefixes. Current list
// counters, source identity, field text and bookmark scope are checked again.
func ApplyTCNumberRepairs(path string, source []paperast.Node) ([]paperast.TCNumberRepair, error) {
	plan := paperast.PlanTCNumberRepairs(source)
	if len(plan) == 0 {
		return nil, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	doc, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	styles, _ := pkg.Get("word/styles.xml")
	numbering, _ := pkg.Get("word/numbering.xml")
	labels := templateprofile.ResolveNumberingLabels(string(doc), string(styles), string(numbering))
	current := paperast.ExtractDocumentXML(string(doc))
	byID := map[string]paperast.Node{}
	counts := map[string]int{}
	for _, node := range current.Nodes {
		byID[node.NodeID] = node
		counts[node.NodeID]++
	}
	original := map[string]paperast.Node{}
	for _, node := range source {
		original[node.NodeID] = node
	}
	byIndex := map[int][]paperast.TCNumberRepair{}
	for _, repair := range plan {
		node, found := byID[repair.NodeID]
		if !found || counts[repair.NodeID] != 1 || repair.Ordinal >= len(node.TCEntries) {
			return nil, fmt.Errorf("TC field target %s missing or ambiguous", repair.NodeID)
		}
		field := node.TCEntries[repair.Ordinal]
		label := labels[node.Index]
		cache := byID[repair.CacheNodeID]
		matches := 0
		bound := false
		for i, candidate := range node.TCEntries {
			if (cache.TOCIdentifier != "*" && candidate.Identifier != cache.TOCIdentifier) || candidate.Level != label.Level+1 {
				continue
			}
			for _, anchor := range candidate.Bookmarks {
				if anchor == repair.Anchor {
					matches++
					bound = bound || i == repair.Ordinal
					break
				}
			}
		}
		if !bound || matches != 1 {
			return nil, fmt.Errorf("TC field %s bookmark scope is missing or ambiguous", repair.NodeID)
		}
		if label.State != "resolved" || strings.TrimRight(strings.ReplaceAll(label.Value, "．", "."), ".、") != repair.Number || label.Level+1 != field.Level || node.Text != original[repair.NodeID].Text || counts[repair.CacheNodeID] != 1 || (cache.TOCIdentifier != "*" && cache.TOCIdentifier != field.Identifier) || len(cache.HyperlinkAnchors) != 1 || cache.HyperlinkAnchors[0] != repair.Anchor {
			return nil, fmt.Errorf("TC field %s source context changed", repair.NodeID)
		}
		if field.Instruction == repair.AfterInstruction {
			continue
		}
		if field.Instruction != repair.BeforeInstruction {
			return nil, fmt.Errorf("TC field %s instruction changed", repair.NodeID)
		}
		byIndex[node.Index] = append(byIndex[node.Index], repair)
	}
	applied := []paperast.TCNumberRepair{}
	index := -1
	var patchErr error
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(string(doc), func(raw string) string {
		index++
		repairs := byIndex[index]
		if len(repairs) == 0 {
			return raw
		}
		sort.Slice(repairs, func(i, j int) bool { return repairs[i].Ordinal > repairs[j].Ordinal })
		for _, repair := range repairs {
			fields := paperast.ParseTCEntries(raw)
			if repair.Ordinal >= len(fields) || fields[repair.Ordinal].Instruction != repair.BeforeInstruction {
				patchErr = fmt.Errorf("TC source %s cannot be located", repair.NodeID)
				return raw
			}
			field := fields[repair.Ordinal]
			prefix := tocNumberPrefix.FindString(field.Label)
			if prefix == "" {
				patchErr = fmt.Errorf("TC source %s lacks numeric prefix", repair.NodeID)
				return raw
			}
			start, end := field.LabelStart, field.LabelStart+len(prefix)
			offset := 0
			type edit struct {
				start, end int
				text       string
			}
			edits := []edit{}
			for _, span := range field.Spans {
				lo, hi := offset, offset+len(span.Text)
				offset = hi
				if hi <= start || lo >= end {
					continue
				}
				cutStart, cutEnd := start-lo, end-lo
				if cutStart < 0 {
					cutStart = 0
				}
				if cutEnd > len(span.Text) {
					cutEnd = len(span.Text)
				}
				text := span.Text[:cutStart]
				if lo <= start && start < hi {
					text += repair.Number
				}
				text += span.Text[cutEnd:]
				edits = append(edits, edit{start: span.Start, end: span.End, text: html.EscapeString(text)})
			}
			for i := len(edits) - 1; i >= 0; i-- {
				e := edits[i]
				raw = raw[:e.start] + e.text + raw[e.end:]
			}
			check := paperast.ParseTCEntries(raw)
			if repair.Ordinal >= len(check) || check[repair.Ordinal].Instruction != repair.AfterInstruction {
				patchErr = fmt.Errorf("TC source %s did not preserve the instruction suffix", repair.NodeID)
				return raw
			}
			applied = append(applied, repair)
		}
		return raw
	})
	if patchErr != nil {
		return nil, patchErr
	}
	if len(applied) == 0 {
		return nil, nil
	}
	pkg.Set("word/document.xml", []byte(updated))
	if err := pkg.Write(path); err != nil {
		return nil, err
	}
	return applied, nil
}
