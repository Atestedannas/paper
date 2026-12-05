package paperast

import "strings"

// declarationRegion identifies front matter by a declaration title, nearby
// first-person undertaking/signature and a later abstract or TOC boundary.
// Formatting, school names and outline levels are not sufficient evidence.
func declarationRegion(documentXML string, matches [][]int) map[int]bool {
	protected := map[int]bool{}
	texts := make([]string, len(matches))
	plain := make([]string, len(matches))
	textboxes := textboxPattern.FindAllStringIndex(documentXML, -1)
	boundary := -1
	for i, m := range matches {
		raw := documentXML[m[0]:m[1]]
		insideTextbox := false
		for _, box := range textboxes {
			if m[0] >= box[0] && m[0] < box[1] {
				insideTextbox = true
				break
			}
		}
		if insideTextbox || detectNodeType(raw) != "paragraph" {
			continue
		}
		plain[i] = extractText(textboxPattern.ReplaceAllString(raw, ""))
		texts[i] = strings.Join(strings.Fields(plain[i]), "")
		t := strings.ToLower(texts[i])
		if boundary < 0 && (t == "摘要" || t == "abstract" || t == "目录" || t == "目次" || t == "contents" || t == "tableofcontents") {
			boundary = i
		}
	}
	if boundary < 0 {
		return protected
	}
	for i := 0; i < boundary; i++ {
		text := texts[i]
		if !declarationTitle(text) {
			continue
		}
		confirmed := false
		for j := i + 1; j < boundary && j <= i+12; j++ {
			t := texts[j]
			if strings.Contains(t, "本人") && (strings.Contains(t, "声明") || strings.Contains(t, "承诺") || strings.Contains(t, "同意") || strings.Contains(t, "授权")) || strings.Contains(t, "作者签名") || strings.Contains(t, "本人签名") {
				confirmed = true
				break
			}
		}
		if !confirmed {
			continue
		}
		// A genuine numbered chapter before the candidate contradicts a front
		// matter interpretation, including chapters discussing declarations.
		inBody := false
		for j := 0; j < i; j++ {
			role, _, _, _ := classify("paragraph", plain[j])
			if role == "heading" || correctChapterPattern.MatchString(texts[j]) {
				inBody = true
				break
			}
		}
		if inBody {
			continue
		}
		start := i
		for j := i - 1; j >= 0; j-- {
			if texts[j] == "" {
				continue
			}
			if len([]rune(texts[j])) <= 40 && (strings.HasSuffix(texts[j], "大学") || strings.HasSuffix(texts[j], "学院")) {
				start = j
			}
			break
		}
		for j := start; j < boundary; j++ {
			role, _, _, _ := classify("paragraph", plain[j])
			if j > i && (role == "heading" || correctChapterPattern.MatchString(texts[j])) {
				break
			}
			protected[j] = true
		}
		break
	}
	return protected
}

func declarationTitle(text string) bool {
	if len([]rune(text)) > 50 || strings.ContainsAny(text, "。！？：:，,0123456789") {
		return false
	}
	if generalThesisDeclarationTitle(text) {
		return true
	}
	for _, suffix := range []string{"诚信承诺书", "原创性声明", "独创性声明", "使用授权声明", "使用授权书", "学术诚信声明"} {
		if strings.HasSuffix(text, suffix) {
			return true
		}
	}
	return false
}

// This label requires a nearby undertaking and a later abstract in declarationRegion.
func generalThesisDeclarationTitle(text string) bool {
	return strings.HasPrefix(text, "关于") && strings.Contains(text, "论文") && strings.HasSuffix(text, "的声明")
}

func frontmatterFormTitle(text string) (string, string) {
	if len([]rune(text)) > 65 || strings.ContainsAny(text, "。！？：:，,") {
		return "", ""
	}
	if text == "致谢" {
		return "acknowledgements_title", "acknowledgements"
	}
	for _, form := range []struct{ suffix, title, body string }{
		{"任务书", "taskbook_title", "taskbook"},
		{"评阅书", "review_form_title", "review_form"},
		{"评阅表", "review_form_title", "review_form"},
		{"答辩及综合成绩", "defense_results_title", "defense_results"},
		{"答辩成绩表", "defense_results_title", "defense_results"},
	} {
		if strings.HasSuffix(text, form.suffix) {
			return form.title, form.body
		}
	}
	return "", ""
}
