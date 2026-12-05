package templateapply

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

var tocNumberHyperlink = regexp.MustCompile(`(?s)<w:hyperlink\b[^>]*>.*?</w:hyperlink>`)
var tocNumberText = regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
var tocNumberPrefix = regexp.MustCompile(`^[0-9]+(?:[.,．][0-9]+)*[.．、]?`)

// ApplyTOCNumberRepairs changes only verified generated prefixes. It preserves
// runs, field instructions, bookmark destinations and all other package parts.
func ApplyTOCNumberRepairs(path string, nodes []paperast.Node) ([]paperast.TOCNumberRepair, error) {
	repairs := paperast.PlanTOCNumberRepairs(nodes)
	if len(repairs) == 0 {
		return nil, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	data, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	byID := map[string]paperast.TOCNumberRepair{}
	for _, r := range repairs {
		byID[strings.ToUpper(r.NodeID)] = r
	}
	applied := map[string]int{}
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(string(data), func(p string) string {
		id := ooxmlpkg.ParagraphParaID(p)
		if id == "" {
			return p
		}
		r, ok := byID["P:"+strings.ToUpper(id)]
		if !ok {
			return p
		}
		return tocNumberHyperlink.ReplaceAllStringFunc(p, func(link string) string {
			if !strings.Contains(link, `w:anchor="`+r.Anchor+`"`) {
				return link
			}
			end := strings.Index(link, "<w:tab")
			if end < 0 {
				return link
			}
			title := link[:end]
			var text strings.Builder
			for _, m := range tocNumberText.FindAllStringSubmatch(title, -1) {
				text.WriteString(html.UnescapeString(m[1]))
			}
			if text.String() != r.BeforeTitle {
				return link
			}
			prefix := tocNumberPrefix.FindString(text.String())
			if prefix == "" {
				return link
			}
			offset := 0
			next := tocNumberText.ReplaceAllStringFunc(title, func(tag string) string {
				m := tocNumberText.FindStringSubmatchIndex(tag)
				value := html.UnescapeString(tag[m[2]:m[3]])
				if value == "" {
					return tag
				}
				start := offset
				offset += len(value)
				if start >= len(prefix) {
					return tag
				}
				cut := len(prefix) - start
				if cut > len(value) {
					cut = len(value)
				}
				replacement := value[cut:]
				if start == 0 {
					replacement = r.Number + replacement
				}
				return tag[:m[2]] + html.EscapeString(replacement) + tag[m[3]:]
			})
			applied[r.NodeID]++
			return next + link[end:]
		})
	})
	for _, r := range repairs {
		if applied[r.NodeID] != 1 {
			return nil, fmt.Errorf("TOC numeric repair target %s missing or ambiguous", r.NodeID)
		}
	}
	pkg.Set("word/document.xml", []byte(updated))
	if err := pkg.Write(path); err != nil {
		return nil, err
	}
	return repairs, nil
}
