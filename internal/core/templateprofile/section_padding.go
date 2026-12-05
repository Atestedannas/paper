package templateprofile

import (
	"encoding/xml"
	"strings"
)

const wordMainNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const cachedPagePaddingReview = "observed_blank_paragraphs_cross_leading_rendered_page_cache"

// leadingRenderedPageCache reads tokens in their original namespace context.
// A render cache can explain observed padding, but is never a page-break rule.
type leadingRenderedPageCache struct {
	stack   []xml.Name
	sawText bool
	found   bool
}

func (c *leadingRenderedPageCache) observe(token xml.Token) {
	switch e := token.(type) {
	case xml.StartElement:
		c.stack = append(c.stack, e.Name)
		if !c.sawText && e.Name.Space == wordMainNamespace && e.Name.Local == "lastRenderedPageBreak" && c.inParagraphRun() {
			c.found = true
		}
	case xml.CharData:
		if len(c.stack) > 0 {
			name := c.stack[len(c.stack)-1]
			if name.Space == wordMainNamespace && name.Local == "t" && strings.TrimSpace(string(e)) != "" {
				c.sawText = true
			}
		}
	case xml.EndElement:
		if len(c.stack) > 0 {
			c.stack = c.stack[:len(c.stack)-1]
		}
	}
}

func (c *leadingRenderedPageCache) inParagraphRun() bool {
	if len(c.stack) < 3 || c.stack[0] != (xml.Name{Space: wordMainNamespace, Local: "p"}) ||
		c.stack[len(c.stack)-2] != (xml.Name{Space: wordMainNamespace, Local: "r"}) {
		return false
	}
	for _, name := range c.stack[1 : len(c.stack)-1] {
		if name.Space != wordMainNamespace {
			return false
		}
		switch name.Local {
		case "p", "txbxContent", "drawing", "pict", "object", "pPr", "rPr", "pPrChange", "rPrChange", "del":
			return false
		}
	}
	return true
}

func compileSectionBlankParagraphs(paras []paragraph, index int, rule SectionRule) SectionRule {
	observed := blankParagraphsBefore(paras, index)
	rule.ObservedBlankParagraphsBefore = observed
	rule.BlankParagraphsBefore = observed
	if observed > 0 && index >= 0 && index < len(paras) && paras[index].LeadingRenderedPageCache {
		rule.BlankParagraphsBefore = 0
		rule.ReviewRequired = true
		rule.ReviewReason = cachedPagePaddingReview
	}
	return rule
}
