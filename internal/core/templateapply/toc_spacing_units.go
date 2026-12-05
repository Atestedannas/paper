package templateapply

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// resetTOCPointSpacingUnits cancels inherited line units only when the same
// explicit requirement resolved the TOC spacing to points. Word otherwise
// lets nonzero style-level line units override direct point spacing.
func resetTOCPointSpacingUnits(paragraph string, rule templateprofile.StyleRule) string {
	spec := ooxmlpatch.ParagraphPropertiesSpec{}
	autoAttributes := []string{}
	for _, side := range []struct{ name, points, lines string }{
		{"Before", rule.BeforeTwips, rule.BeforeLines},
		{"After", rule.AfterTwips, rule.AfterLines},
	} {
		pointsEvidence := rule.PropertyEvidence[side.name+"Twips"]
		linesEvidence := rule.PropertyEvidence[side.name+"Lines"]
		points, valid := parseTemplateProfileInt(side.points)
		if !valid || points < 0 || side.lines != "" || pointsEvidence.State != "resolved" ||
			pointsEvidence.Value != side.points || !strings.HasPrefix(pointsEvidence.Source, "explicit_requirement:") ||
			linesEvidence.State != "resolved" || linesEvidence.Value != "" || linesEvidence.Source != pointsEvidence.Source {
			continue
		}
		if side.name == "Before" {
			spec.BeforeTwips, spec.BeforeTwipsSet, spec.BeforeLinesSet = points, true, true
			autoAttributes = append(autoAttributes, "beforeAutospacing")
		} else {
			spec.AfterTwips, spec.AfterTwipsSet, spec.AfterLinesSet = points, true, true
			autoAttributes = append(autoAttributes, "afterAutospacing")
		}
	}
	if len(autoAttributes) == 0 {
		return paragraph
	}
	start, end, valid := ooxmlpkg.LegacyParagraphTargetRange(paragraph)
	if !valid {
		return paragraph
	}
	fragment, _ := ooxmlpatch.ApplyParagraphProperties(paragraph[start:end], spec)
	prefix := `<root xmlns:w="` + splitMathWordNS + `">`
	raw := prefix + fragment + `</root>`
	root, _, err := readSplitMathElements(raw)
	if err != nil || root == nil || len(root.children) != 1 {
		return paragraph
	}
	properties, unique := figureReservationUniqueChild(root.children[0], "pPr")
	if !unique || properties == nil || !strings.HasPrefix(raw[properties.start:], "<w:pPr") {
		return paragraph
	}
	spacing, unique := figureReservationUniqueChild(properties, "spacing")
	if !unique || spacing == nil || !strings.HasPrefix(raw[spacing.start:], "<w:spacing") {
		return paragraph
	}
	// The preceding point-spacing writer removed these direct auto attributes.
	// Locate only the direct spacing element so history and run spacing survive.
	attributes := ""
	for _, name := range autoAttributes {
		for _, attr := range spacing.Attr {
			if attr.Name.Space == splitMathWordNS && attr.Name.Local == name {
				return paragraph
			}
		}
		attributes += ` w:` + name + `="false"`
	}
	insertAt := spacing.openEnd - len(prefix) - 1
	if insertAt > 0 && fragment[insertAt-1] == '/' {
		insertAt--
	}
	fragment = fragment[:insertAt] + attributes + fragment[insertAt:]
	return paragraph[:start] + fragment + paragraph[end:]
}
