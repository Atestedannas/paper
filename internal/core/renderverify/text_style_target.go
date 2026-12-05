package renderverify

import (
	"sort"
	"strings"
)

type renderedStyleTarget struct {
	spans       []TextSpan
	bounds      TextSpan
	exactBounds bool
}

// findTextStyleTargets requires the complete text, not a matching fragment.
// The existing rule has no page or node selector, so repeated occurrences
// remain ambiguous even when the first occurrence has the expected style.
func findTextStyleTargets(spans []TextSpan, text string) []renderedStyleTarget {
	needle := normalizeText(text)
	if needle == "" {
		return nil
	}
	ordered := append([]TextSpan(nil), spans...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Page != ordered[j].Page {
			return ordered[i].Page < ordered[j].Page
		}
		if ordered[i].Y != ordered[j].Y {
			return ordered[i].Y > ordered[j].Y
		}
		return ordered[i].X < ordered[j].X
	})
	var targets []renderedStyleTarget
	for start := 0; start < len(ordered); {
		end := start + 1
		for end < len(ordered) && ordered[end].Page == ordered[start].Page && abs(ordered[end].Y-ordered[start].Y) <= 0.5 {
			end++
		}
		line := ordered[start:end]
		sort.SliceStable(line, func(i, j int) bool { return line[i].X < line[j].X })
		for groupStart := 0; groupStart < len(line); {
			groupEnd := groupStart + 1
			for groupEnd < len(line) && adjacentStyleSpans(line[groupEnd-1], line[groupEnd]) {
				groupEnd++
			}
			targets = append(targets, styleTargetsInGroup(line[groupStart:groupEnd], needle)...)
			groupStart = groupEnd
		}
		start = end
	}
	return targets
}

func adjacentStyleSpans(left, right TextSpan) bool {
	if left.Width <= 0 || right.Width <= 0 {
		return false
	}
	gap := right.X - left.X - left.Width
	// Missing geometry and large gaps cannot prove that columns or independent
	// text objects form one target. Explicit space spans can bridge word spaces.
	return gap >= -0.5 && gap <= max(2, left.FontSize/2, right.FontSize/2)
}

func styleTargetsInGroup(group []TextSpan, needle string) []renderedStyleTarget {
	var text strings.Builder
	for _, span := range group {
		text.WriteString(normalizeText(span.Text))
	}
	joined := text.String()
	var targets []renderedStyleTarget
	for offset := 0; offset < len(joined); {
		at := strings.Index(joined[offset:], needle)
		if at < 0 {
			break
		}
		first, last := offset+at, offset+at+len(needle)
		target := renderedStyleTarget{exactBounds: true}
		position := 0
		for _, span := range group {
			length := len(normalizeText(span.Text))
			next := position + length
			if length > 0 && position < last && next > first {
				if len(target.spans) == 0 {
					target.bounds = span
				} else {
					target.bounds.Width = max(target.bounds.Width, span.X+span.Width-target.bounds.X)
					if span.PageWidth != target.bounds.PageWidth {
						target.exactBounds = false
					}
				}
				target.spans = append(target.spans, span)
				if first > position || last < next {
					target.exactBounds = false
				}
			}
			position = next
		}
		targets = append(targets, target)
		offset = first + 1
	}
	return targets
}
