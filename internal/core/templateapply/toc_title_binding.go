package templateapply

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// A trusted title and its adjacent first entry form one layout block. This
// does not supply a missing school font rule or force a new page.
func bindTOCTitleToEntry(profile *templateprofile.Profile, assignments []roleclassify.Assignment, index int) bool {
	if index+1 >= len(assignments) {
		return false
	}
	title, entry := assignments[index], assignments[index+1]
	if title.Role != "toc_title" || entry.Role != "toc_entry" || !title.Trusted || !entry.Trusted || title.ReviewReason != "" || entry.ReviewReason != "" || entry.Index != title.Index+1 {
		return false
	}
	rule, found := RoleStyleRequirementForText(profile, title.Role, title.Text)
	return !found || !rule.KeepNextSet || rule.KeepNext || !strings.HasPrefix(rule.PropertyEvidence["KeepNext"].Source, "explicit_requirement:")
}

func legacyTOCTitleBindings(path, documentXML string, profile *templateprofile.Profile) (map[string]bool, error) {
	snapshot, err := paperast.Extract(path)
	if err != nil {
		return nil, err
	}
	assignments := roleclassify.Freeze(snapshot.Nodes)
	elements := templateProfileDocElementPattern.FindAllString(documentXML, -1)
	result := map[string]bool{}
	for i, assignment := range assignments {
		if !bindTOCTitleToEntry(profile, assignments, i) || assignment.Index < 0 || assignment.Index >= len(elements) {
			continue
		}
		raw := elements[assignment.Index]
		if strings.HasPrefix(raw, "<w:p") && strings.TrimSpace(extractParagraphText(raw)) == strings.TrimSpace(assignment.Text) && strings.Count(documentXML, raw) == 1 {
			result[raw] = true
		}
	}
	return result, nil
}
