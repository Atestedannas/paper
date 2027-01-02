package paperast

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// TOCTitleRepair synchronizes only generated punctuation and spacing with an
// unchanged unique source heading. It does not authorize editing that heading.
type TOCTitleRepair struct {
	NodeID       string `json:"node_id"`
	TargetNodeID string `json:"target_node_id"`
	Anchor       string `json:"anchor"`
	BeforeTitle  string `json:"before_title"`
	AfterTitle   string `json:"after_title"`
	SourceTitle  string `json:"source_title"`
}

var (
	tocTitleNumericIdentity    = regexp.MustCompile(`[+−-]?(?:\p{N}+(?:[.,．]\p{N}+)*|[.,．]\p{N}+)`)
	tocArabicChapterPrefixPat  = regexp.MustCompile(`^\s*(\d{1,2})\s+`)
	tocChineseChapterPrefixPat = regexp.MustCompile(`^\s*第\s*([0-9一二三四五六七八九十百零]+)\s*章\s+`)
)

// ParseEquivalentChapterHeadingPrefix 解析纯一级章号前缀（如 "1 " 或 "第一章 "），
// 严格排除多级小数编号（如 "1.1 "），返回整数章号及前缀字节长度。
func ParseEquivalentChapterHeadingPrefix(s string) (chapterNum int, prefixBytes int, ok bool) {
	if loc := tocChineseChapterPrefixPat.FindStringSubmatchIndex(s); loc != nil && loc[0] == 0 {
		num, parsed := parseSimpleChapterNumber(s[loc[2]:loc[3]])
		if parsed && num > 0 {
			return num, loc[1], true
		}
	}
	if loc := tocArabicChapterPrefixPat.FindStringSubmatchIndex(s); loc != nil && loc[0] == 0 {
		num, err := strconv.Atoi(s[loc[2]:loc[3]])
		if err == nil && num > 0 {
			return num, loc[1], true
		}
	}
	return 0, 0, false
}

func parseSimpleChapterNumber(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(raw); err == nil {
		return n, n > 0
	}
	digits := map[rune]int{
		'零': 0, '一': 1, '二': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	total, current := 0, 0
	for _, r := range raw {
		switch r {
		case '十':
			if current == 0 {
				current = 1
			}
			total += current * 10
			current = 0
		case '百':
			if current == 0 {
				current = 1
			}
			total += current * 100
			current = 0
		default:
			v, exists := digits[r]
			if !exists {
				return 0, false
			}
			current = v
		}
	}
	total += current
	return total, total > 0
}

func isEquivalentChapterPrefixSync(before, after string) bool {
	nb, pb, okB := ParseEquivalentChapterHeadingPrefix(before)
	na, pa, okA := ParseEquivalentChapterHeadingPrefix(after)
	if !okB || !okA || nb != na {
		return false
	}
	coreBefore := strings.TrimSpace(before[pb:])
	coreAfter := strings.TrimSpace(after[pa:])
	return tocTitleLexicalText(coreBefore) != "" &&
		tocTitleLexicalText(coreBefore) == tocTitleLexicalText(coreAfter) &&
		slices.Equal(tocTitleNumericIdentity.FindAllString(coreBefore, -1), tocTitleNumericIdentity.FindAllString(coreAfter, -1))
}

// PlanTOCTitleRepairs requires a complete native result and a unique trusted body
// heading. Every letter, symbol, digit and numeric separator must remain exact.
func PlanTOCTitleRepairs(nodes []Node) []TOCTitleRepair {
	targets := map[string][]Node{}
	ids, links := map[string]int{}, map[string]int{}
	for _, node := range nodes {
		if node.NodeType != "paragraph" || node.SourcePart != "word/document.xml" {
			continue
		}
		ids[node.NodeID]++
		for _, anchor := range node.BookmarkNames {
			targets[anchor] = append(targets[anchor], node)
		}
		if node.SectionID == "toc" && len(node.HyperlinkAnchors) == 1 {
			links[node.HyperlinkAnchors[0]]++
		}
	}
	var repairs []TOCTitleRepair
	for _, node := range nodes {
		if node.NodeType != "paragraph" || node.SourcePart != "word/document.xml" || node.SectionID != "toc" || node.SemanticRole != "toc_entry" || ids[node.NodeID] != 1 || node.TOCFieldID == 0 || !slices.Contains(node.Evidence, "ooxml:toc_field_result") || tocRelationConflict(node) || len(node.HyperlinkAnchors) != 1 || len(node.HyperlinkIDs) != 0 {
			continue
		}
		anchor := node.HyperlinkAnchors[0]
		hosts := targets[anchor]
		if anchor == "" || len(hosts) != 1 || links[anchor] != 1 {
			continue
		}
		target := hosts[0]
		if ids[target.NodeID] != 1 || target.NodeID == "" || target.SectionID != "body" || target.SemanticRole != "heading" || target.Confidence < .9 || tocRelationConflict(target) || len(target.TCEntries) != 0 {
			continue
		}
		before, after := node.TOCLinkText, strings.TrimSpace(target.Text)
		cacheNumber, sourceNumber := tocTitleNumber.FindString(before), tocTitleNumber.FindString(after)
		if cacheNumber != "" && sourceNumber == "" {
			if target.Numbering == nil || target.Numbering.State != "resolved" || strings.TrimSpace(cacheNumber) != target.Numbering.Value {
				continue
			}
			after = cacheNumber + after
		}
		if before == after {
			continue
		}
		exactLexical := tocTitleLexicalText(before) != "" &&
			tocTitleLexicalText(before) == tocTitleLexicalText(after) &&
			slices.Equal(tocTitleNumericIdentity.FindAllString(before, -1), tocTitleNumericIdentity.FindAllString(after, -1))
		if !exactLexical && !isEquivalentChapterPrefixSync(before, after) {
			continue
		}
		repairs = append(repairs, TOCTitleRepair{NodeID: node.NodeID, TargetNodeID: target.NodeID, Anchor: anchor, BeforeTitle: before, AfterTitle: after, SourceTitle: target.Text})
	}
	return repairs
}

func tocTitleLexicalText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
}
