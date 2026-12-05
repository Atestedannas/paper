package templateprofile

import "strings"

// A keyword label identifies its own textbox note or the immediately following
// empty annotation paragraph. Neither association authorizes keyword content.
func applyKeywordLabelInstructions(profile *Profile, sample []paragraph) {
	var guide []paragraph
	for index, p := range sample {
		role, _ := frontmatterLabelPrefix(p.Text)
		subject := ""
		switch role {
		case "keywords_en":
			subject = "英文关键词"
		case "keywords_cn":
			subject = "中文关键词"
		default:
			continue
		}
		if _, exists := profile.Styles[role]; !exists {
			continue
		}
		notes := []string{p.InstructionText}
		if index+1 < len(sample) && strings.TrimSpace(sample[index+1].Text) == "" {
			notes = append(notes, sample[index+1].InstructionText)
		}
		for _, note := range notes {
			if strings.TrimSpace(note) != "" {
				guide = append(guide, paragraph{Text: subject + "：" + note})
			}
		}
	}
	applyNormativeLayout(profile, guide, nil)
}
