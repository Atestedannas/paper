package templateprofile

import (
	"regexp"
	"strconv"
	"strings"
)

// NumberingLabel is derived from the source list instance and its counters.
// An unresolved label must never supply a generated TOC replacement.
type NumberingLabel struct {
	Value  string `json:"value,omitempty"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	NumID  int    `json:"num_id"`
	Level  int    `json:"level"`
}

type numberingCounters struct {
	values  [9]int
	active  [9]bool
	invalid bool
}

var numberingPlaceholder = regexp.MustCompile(`%[1-9]`)
var numberingAmbiguousSource = regexp.MustCompile(`<w:(?:del|ins|moveFrom|moveTo|numPrChange|numberingChange)\b`)
var numberingTextbox = regexp.MustCompile(`(?s)<w:txbxContent\b[^>]*>.*?</w:txbxContent>`)
var numberingRestartAtBreak = regexp.MustCompile(`\brestartNumberingAfterBreak\s*=\s*["'](?:1|true)["']`)
var numberingInvalidPlaceholder = regexp.MustCompile(`%[0-9]{2,}`)

// ResolveNumberingLabels computes decimal list labels for body paragraph indices.
// It counts numbered paragraphs in tables as well, without exposing them as
// top-level repair targets. Unsupported definitions remain unresolved.
func ResolveNumberingLabels(documentXML, stylesXML, numberingXML string) map[int]NumberingLabel {
	result := map[int]NumberingLabel{}
	profile := ParseNumberingFromRawXML(numberingXML)
	if profile == nil {
		return result
	}
	definitions := parseStyleDefinitions(stylesXML)
	counters := map[int]*numberingCounters{}
	unknownStyle := false
	unsupportedSource := numberingAmbiguousSource.MatchString(documentXML) || numberingRestartAtBreak.MatchString(numberingXML)
	textboxes := numberingTextbox.FindAllStringIndex(documentXML, -1)
	paragraphScope := func(raw string, offset int) (string, bool) {
		for _, box := range textboxes {
			if offset >= box[0] && offset < box[1] {
				return "", false
			}
			if box[0] > offset && box[0] < offset+len(raw) {
				return raw[:box[0]-offset], true
			}
		}
		return raw, true
	}
	process := func(raw string) (NumberingLabel, bool) {
		// A section-break-only paragraph carries layout, not a list item,
		// even if Word retained a heading style on its paragraph mark.
		if strings.Contains(raw, "<w:sectPr") && !runElementPattern.MatchString(raw) && strings.TrimSpace(extractText(raw)) == "" {
			return NumberingLabel{}, false
		}
		id := definitions.DefaultParagraphStyle
		if m := paragraphStyleIDPattern.FindStringSubmatch(raw); len(m) == 2 {
			id = m[1]
		}
		ref := mergeNumberingReference(definitions.effectiveNumberingReference(id), extractNumberingReference(raw))
		seen := map[string]bool{}
		for current := id; current != ""; current = definitions.BasedOn[current] {
			if seen[current] || definitions.Raw[current] == "" {
				unknownStyle = true
				break
			}
			seen[current] = true
		}
		if !ref.NumIDSet || ref.NumID == 0 {
			return NumberingLabel{}, false
		}
		label := NumberingLabel{State: "unresolved", NumID: ref.NumID, Level: ref.Level}
		if unknownStyle || unsupportedSource {
			label.Reason = "unsupported_numbering_source_context"
			return label, true
		}
		state := counters[ref.NumID]
		if state == nil {
			state = &numberingCounters{}
			counters[ref.NumID] = state
		}
		level, ok := profile.effectiveLevel(ref, id)
		if !ok || ref.Level < 0 || ref.Level > 8 {
			state.invalid = true
			label.Reason = "invalid_numbering_definition"
			return label, true
		}
		if state.invalid {
			label.Reason = "earlier_numbering_definition_unresolved"
			return label, true
		}
		if state.active[ref.Level] {
			state.values[ref.Level]++
		} else {
			state.values[ref.Level] = level.Start
			state.active[ref.Level] = true
		}
		for child := ref.Level + 1; child < 9; child++ {
			childRef := numberingReference{NumID: ref.NumID, NumIDSet: true, Level: child, LevelSet: true}
			if next, found := profile.effectiveLevel(childRef, ""); found {
				trigger := next.LvlRestart - 1
				if next.LvlRestart < 0 || next.LvlRestart > child {
					trigger = child - 1
				}
				if next.LvlRestart != 0 && ref.Level <= trigger {
					state.active[child] = false
				}
			}
		}
		if level.NumFmt != "decimal" || level.LvlText == "" || numberingInvalidPlaceholder.MatchString(level.LvlText) {
			label.Reason = "unsupported_numbering_format"
			return label, true
		}
		known := true
		value := numberingPlaceholder.ReplaceAllStringFunc(level.LvlText, func(token string) string {
			i := int(token[1] - '1')
			parent, found := profile.effectiveLevel(numberingReference{NumID: ref.NumID, NumIDSet: true, Level: i, LevelSet: true}, "")
			if i > ref.Level || !state.active[i] || !found || parent.NumFmt != "decimal" && !level.IsLgl {
				known = false
				return token
			}
			return strconv.Itoa(state.values[i])
		})
		if !known || strings.Contains(value, "%") {
			label.Reason = "unresolved_numbering_placeholder"
			return label, true
		}
		label.State = "resolved"
		label.Value = value
		return label, true
	}
	for index, bounds := range documentBodyNodePattern.FindAllStringIndex(documentXML, -1) {
		raw := documentXML[bounds[0]:bounds[1]]
		if strings.HasPrefix(raw, "<w:tbl") {
			for _, p := range paragraphPattern.FindAllStringIndex(raw, -1) {
				if paragraph, ok := paragraphScope(raw[p[0]:p[1]], bounds[0]+p[0]); ok {
					process(paragraph)
				}
			}
			continue
		}
		if paragraph, ok := paragraphScope(raw, bounds[0]); ok {
			if label, ok := process(paragraph); ok {
				result[index] = label
			}
		}
	}
	return result
}
