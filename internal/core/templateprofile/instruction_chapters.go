package templateprofile

import (
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
)

var templateInstructionChapter = regexp.MustCompile(`^(?:第[0-9一二三四五六七八九十百]+章|[0-9]+[.、．]?)(?:论文|学位论文|毕业论文)?(?:内容要素|撰写要求|写作要求|格式要求|排版说明|格式说明)$`)
var explicitTemplateGuideIdentity = regexp.MustCompile(`^本《[^》]*(?:模板|模版|指南|规范)[^》]*》具有工具书的性质`)

func hasCompiledFormatRequirement(text string) bool {
	compiled := &Profile{Styles: map[string]StyleRule{}, Sections: map[string]SectionRule{}}
	applyNormativeLayout(compiled, []paragraph{{Text: text}}, nil)
	for _, rule := range compiled.Styles {
		for _, property := range rule.PropertyEvidence {
			if property.State == "resolved" && strings.HasPrefix(property.Source, "explicit_requirement:") {
				return true
			}
		}
	}
	return len(compiled.Sections) > 0
}

func templateInstructionSampleBoundary(text string) bool {
	if templateSampleHeadingLevel(text) == 1 || appendixHeadingPattern.MatchString(strings.TrimSpace(text)) {
		return true
	}
	switch classifyParagraph(text) {
	case "abstract_cn", "abstract_en", "body_start", "heading_1", "toc_title", "references_title", "acknowledgements_title", "appendix_title":
		return true
	}
	return false
}

// An explicit guide chapter plus formatting statements is a requirements
// region. Its prose must not restart an abstract or become a body sample.
func templateInstructionChapterParagraphs(paras []paragraph) map[int]bool {
	result := map[int]bool{}
	guideIdentity := false
	for i, p := range paras {
		if p.InTable || !templateInstructionChapter.MatchString(normalizeLabel(p.Text)) {
			if templateInstructionSampleBoundary(p.Text) {
				guideIdentity = false
			}
			if !p.InTable && explicitTemplateGuideIdentity.MatchString(normalizeLabel(p.Text)) {
				guideIdentity = true
			}
			continue
		}
		end, evidence := len(paras), false
		for j := i + 1; j < len(paras); j++ {
			if templateInstructionSampleBoundary(paras[j].Text) {
				end = j
				break
			}
			evidence = evidence || hasCompiledFormatRequirement(paras[j].Text) ||
				guideIdentity && documentrole.IsTemplateFormatNote(paras[j].Text)
		}
		if evidence {
			for j := i; j < end; j++ {
				result[j] = true
			}
		}
	}
	return result
}
