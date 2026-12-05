package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

var (
	coverTitleUnderlinePattern = regexp.MustCompile(`<w:u\b[^>]*/>`)
	coverTitleTablePattern     = regexp.MustCompile(`(?s)<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	coverTitleParagraphPattern = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>`)
	coverTitleExactLabel       = "题目"
)

// coverTitleStyle is the school-standard cover thesis-title rule:
// 宋体（保留原字体）、二号（22pt = 44 half-points）、加粗、居中、无下划线。
// The template cover instruction states: 要求：宋体、二号、加粗。
var coverTitleStyle = paragraphStyle{
	ruleID:      "cqrwst-cover-title-normalize",
	message:     "封面论文题目统一为 22pt 加粗居中（模板二号要求）",
	fontSize:    "44",
	complexSize: "44",
	bold:        true,
	boldSet:     true,
	alignment:   "center",
}

// NormalizeCoverTitleFormat rewrites the cover thesis-title table so every
// non-empty paragraph (the「题目」label and the thesis title lines) is forced
// to 22pt bold centered with underlining removed. Empty placeholder rows are
// preserved to avoid breaking the template layout. Idempotent.
func NormalizeCoverTitleFormat(ctx context.Context, path string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	content, ok := pkg.Get(documentTarget)
	if !ok {
		return 0, fmt.Errorf("missing %s", documentTarget)
	}
	updated, count := normalizeCoverTitleToDocumentXML(string(content))
	if count == 0 {
		return 0, nil
	}
	pkg.Set(documentTarget, []byte(updated))
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return count, nil
}

func normalizeCoverTitleToDocumentXML(documentXML string) (string, int) {
	updated := documentXML
	matched := false
	count := 0
	// Locate the FIRST table whose cell text is exactly「题目」— that is the
	// cover thesis-title table (it appears early in the document, before the
	// college/info table and any body tables).
	updated = coverTitleTablePattern.ReplaceAllStringFunc(updated, func(tbl string) string {
		if matched {
			return tbl
		}
		paragraphs := coverTitleParagraphPattern.FindAllString(tbl, -1)
		for _, p := range paragraphs {
			text := strings.TrimSpace(extractParagraphText(p))
			if text == "" {
				continue
			}
			if text == coverTitleExactLabel {
				matched = true
			}
		}
		if !matched {
			return tbl
		}
		for _, p := range paragraphs {
			text := strings.TrimSpace(extractParagraphText(p))
			if text == "" {
				// Keep empty placeholder rows (e.g. the label-cell spacer) untouched.
				continue
			}
			patched := applyParagraphStyle(p, coverTitleStyle)
			patched = coverTitleUnderlinePattern.ReplaceAllString(patched, "")
			if patched != p {
				tbl = strings.Replace(tbl, p, patched, 1)
				count++
			}
		}
		return tbl
	})
	return updated, count
}
