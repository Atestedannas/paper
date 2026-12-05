package templateprofile

import (
	"regexp"
	"strings"
)

var visibleTOCTab = regexp.MustCompile(`<w:tab(?:\s[^>]*)?/>`)
var manualTOCPage = regexp.MustCompile(`^(?:[0-9]+|[IVXLCDMivxlcdm]+)$`)
var manualTOCPlaceholder = regexp.MustCompile(`^(?:第[一二三四五六七八九十百0-9]+章|[一二三四五六七八九十]+[、．.]|[（(][一二三四五六七八九十0-9]+[）)]|[0-9]+(?:[.．][0-9]+)*[.．、]?|中文摘要|摘要|Abstract|目录|参考文献|附录|致谢)\*{3,}(?:[（(][^（）()]+[）)])?(?:[0-9]+|[IVXLCDMivxlcdm]+)$`)

func hasManualTOCPlaceholderPage(text string) bool {
	return manualTOCPlaceholder.MatchString(normalizeLabel(text))
}

// The caller must already be inside a TOC. A visible run tab followed only by
// a page result distinguishes its cache from a numbered heading's title.
func hasManualTOCPageResult(para paragraph) bool {
	runs := strings.Join(runElementPattern.FindAllString(para.XML, -1), "")
	tabs := visibleTOCTab.FindAllStringIndex(runs, -1)
	return len(tabs) > 0 && manualTOCPage.MatchString(strings.TrimSpace(extractText(runs[tabs[len(tabs)-1][1]:])))
}

func manualTOCStyleKey(headingKey string) string {
	if headingKey == "body_start" || headingKey == "heading_1" {
		return "toc_entry"
	}
	for _, level := range []string{"2", "3", "4", "5", "6", "7", "8", "9"} {
		if headingKey == "heading_"+level {
			return "toc_entry_" + level
		}
	}
	return ""
}
