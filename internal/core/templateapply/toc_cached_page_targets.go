package templateapply

import (
	"fmt"
	"sort"
	"strings"
)

type TOCPageCacheTarget struct {
	NodeID       string `json:"node_id"`
	Anchor       string `json:"anchor"`
	Title        string `json:"title"`
	CachedText   string `json:"cached_text"`
	CachedPage   string `json:"cached_page"`
	ReviewReason string `json:"review_reason,omitempty"`
}

// InspectTOCPageCaches includes unsupported linked entries so they cannot
// disappear from pagination's denominator or silently count as verified.
func InspectTOCPageCaches(documentXML string) ([]TOCPageCacheTarget, error) {
	links, paragraphs, bookmarks, err := readTOCPageBindings(documentXML)
	if err != nil {
		return nil, err
	}
	type positioned struct {
		target TOCPageCacheTarget
		offset int
	}
	var ordered []positioned
	for id, matches := range links {
		for _, link := range matches {
			if !link.inTOC {
				continue
			}
			target := TOCPageCacheTarget{NodeID: id, Anchor: link.anchor, CachedText: link.text, CachedPage: link.page,
				Title: strings.TrimSpace(strings.TrimSuffix(link.text, link.page))}
			if err := validateTOCPageTarget(id, link, paragraphs[id], len(matches), bookmarks[link.anchor]); err != nil {
				target.ReviewReason = err.Error()
			}
			ordered = append(ordered, positioned{target: target, offset: link.pageStart})
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].offset != ordered[j].offset {
			return ordered[i].offset < ordered[j].offset
		}
		return ordered[i].target.NodeID+ordered[i].target.Anchor < ordered[j].target.NodeID+ordered[j].target.Anchor
	})
	result := make([]TOCPageCacheTarget, 0, len(ordered))
	for _, item := range ordered {
		result = append(result, item.target)
	}
	return result, nil
}

func validateTOCPageTarget(nodeID string, link *tocPageLink, paragraphs, links, bookmarks int) error {
	if nodeID == "" || paragraphs != 1 || links != 1 || link.anchor == "" || bookmarks != 1 {
		return fmt.Errorf("TOC page target %s is missing, duplicated or ambiguous", nodeID)
	}
	if !link.inTOC || link.unsupported || link.external || !ValidTOCPageLabel(link.page) {
		return fmt.Errorf("TOC page target %s cache or field scope is unsupported", nodeID)
	}
	if link.literalPageTextCount > 0 {
		if link.literalPageTextCount == 1 && link.tabs == 1 && link.pageTextCount == 0 && len(link.markers) == 0 && len(link.codes) == 0 && strings.TrimSpace(strings.TrimSuffix(link.text, link.page)) != "" {
			return nil
		}
		return fmt.Errorf("TOC page target %s literal cache is ambiguous", nodeID)
	}
	if link.pageTextCount != 1 || strings.Join(link.markers, ",") != "begin,separate,end" || len(link.codes) != 1 {
		return fmt.Errorf("TOC page target %s cache or field scope is unsupported", nodeID)
	}
	code := strings.Fields(link.codes[0])
	if len(code) < 2 || !strings.EqualFold(code[0], "PAGEREF") || strings.Trim(code[1], `"`) != link.anchor {
		return fmt.Errorf("TOC page target %s is not bound to its PAGEREF", nodeID)
	}
	return nil
}
