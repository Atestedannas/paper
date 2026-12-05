package templateapply

import (
	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

func applyLegacyParagraphSpec(fragment string, spec ooxmlpatch.ParagraphPropertiesSpec) (string, bool) {
	start, end, valid := ooxmlpkg.LegacyParagraphTargetRange(fragment)
	if !valid {
		return fragment, false
	}
	updated, changed := ooxmlpatch.ApplyParagraphProperties(fragment[start:end], spec)
	return fragment[:start] + updated + fragment[end:], changed
}
