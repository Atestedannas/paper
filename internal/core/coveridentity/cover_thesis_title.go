// Package coveridentity binds actual cover titles independently of body indices.
package coveridentity

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const word14NS = "http://schemas.microsoft.com/office/word/2010/wordml"

func wordName(name xml.Name) bool { return name.Space == wordNS || name.Space == "w" }

type Paragraph struct {
	ParaID, Path, ParentPath, Container, Text string
	Unsafe                                    bool
	Start, End                                int
	Raw                                       string
}

type Document struct {
	Paragraphs []Paragraph
	IDCounts   map[string]int
}

type Target struct {
	NodeID              string `json:"node_id"`
	ParaID              string `json:"para_id"`
	SourcePart          string `json:"source_part"`
	Path                string `json:"office_path"`
	Container           string `json:"container"`
	Text                string `json:"text"`
	Language            string `json:"language"`
	BannerID            string `json:"banner_id"`
	BannerText          string `json:"banner_text"`
	MetadataID          string `json:"metadata_id"`
	MetadataText        string `json:"metadata_text"`
	PairID              string `json:"pair_id"`
	ContainerAnchorID   string `json:"container_anchor_id,omitempty"`
	ContainerAnchorText string `json:"container_anchor_text,omitempty"`
}

func Compact(text string) string { return strings.Join(strings.Fields(text), "") }

// Parse keeps original byte ranges and real table ancestry. Drawing, fields,
// revisions and compatibility branches cannot authorize a title write.
func Parse(raw string) (Document, error) {
	type frame struct {
		name     xml.Name
		path     string
		children map[string]int
	}
	type openParagraph struct {
		p        Paragraph
		depth    int
		text     strings.Builder
		excluded bool
	}
	d := xml.NewDecoder(strings.NewReader(raw))
	var stack []frame
	var opened []*openParagraph
	result := Document{IDCounts: map[string]int{}}
	for {
		start := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			return result, nil
		}
		if err != nil {
			return Document{}, fmt.Errorf("parse cover XML: %w", err)
		}
		switch e := token.(type) {
		case xml.StartElement:
			path := ""
			if len(stack) > 0 {
				parent := &stack[len(stack)-1]
				key := e.Name.Space + ":" + e.Name.Local
				parent.children[key]++
				path = fmt.Sprintf("%s/%s[%d]", parent.path, e.Name.Local, parent.children[key])
			}
			unsafe := false
			switch e.Name.Local {
			case "drawing", "object", "txbxContent", "fldChar", "instrText", "fldSimple", "del", "moveFrom", "ins", "moveTo", "AlternateContent", "Choice", "Fallback", "sdt", "oMath", "oMathPara", "rPrChange", "pPrChange":
				unsafe = true
			}
			if unsafe {
				for _, p := range opened {
					p.p.Unsafe = true
				}
			}
			if e.Name.Local == "p" && (e.Name.Space == wordNS || e.Name.Space == "w") {
				p := &openParagraph{p: Paragraph{Start: start, Path: path, Container: "body"}, depth: len(stack)}
				if len(stack) > 0 {
					p.p.ParentPath = stack[len(stack)-1].path
				}
				inBody := false
				for _, ancestor := range stack {
					if ancestor.name.Local == "body" && wordName(ancestor.name) {
						inBody = true
					}
					if ancestor.name.Local == "tc" && wordName(ancestor.name) {
						p.p.Container = "table_cell"
					}
					if !wordName(ancestor.name) {
						p.excluded = true
					}
					switch ancestor.name.Local {
					case "txbxContent", "del", "moveFrom", "ins", "moveTo", "AlternateContent", "Choice", "Fallback", "sdt":
						p.excluded = true
					}
				}
				p.excluded = p.excluded || !inBody
				for _, a := range e.Attr {
					if a.Name.Local == "paraId" && (a.Name.Space == word14NS || a.Name.Space == wordNS || a.Name.Space == "w14" || a.Name.Space == "w") {
						if p.p.ParaID != "" {
							p.p.Unsafe = true
						}
						p.p.ParaID = strings.ToUpper(a.Value)
						result.IDCounts[p.p.ParaID]++
					}
				}
				opened = append(opened, p)
			}
			if len(opened) > 0 && (e.Name.Local == "br" || e.Name.Local == "tab") && (e.Name.Space == wordNS || e.Name.Space == "w") {
				opened[len(opened)-1].text.WriteByte(' ')
			}
			stack = append(stack, frame{name: e.Name, path: path, children: map[string]int{}})
		case xml.CharData:
			if len(opened) > 0 && len(stack) > 0 && stack[len(stack)-1].name.Local == "t" && (stack[len(stack)-1].name.Space == wordNS || stack[len(stack)-1].name.Space == "w") {
				opened[len(opened)-1].text.Write(e)
			}
		case xml.EndElement:
			if len(opened) > 0 && e.Name.Local == "p" && (e.Name.Space == wordNS || e.Name.Space == "w") && opened[len(opened)-1].depth == len(stack)-1 {
				p := opened[len(opened)-1]
				opened = opened[:len(opened)-1]
				if !p.excluded {
					p.p.End, p.p.Text = int(d.InputOffset()), strings.Join(strings.Fields(p.text.String()), " ")
					p.p.Raw = raw[p.p.Start:p.p.End]
					p.p.Unsafe = p.p.Unsafe || !safeCoverDecorations(p.p.Raw)
					result.Paragraphs = append(result.Paragraphs, p.p)
				}
			}
			if len(stack) == 0 {
				return Document{}, fmt.Errorf("unbalanced cover XML")
			}
			stack = stack[:len(stack)-1]
		}
	}
}

var banner = regexp.MustCompile(`^(?:本科生?|研究生)?(?:毕业设计[（(]论文[）)]|毕业论文(?:[（(]设计[）)])?|(?:学士|硕士|博士)学位论文|学位论文)(?:册)?$`)
var metadata = regexp.MustCompile(`^(?:作者|学生姓名|姓名|学号|导师|指导教师)(?:[：:].*)?$`)
var nativeTitleID = regexp.MustCompile(`^[A-F0-9]{8}$`)
var bodyChapter = regexp.MustCompile(`(?i)^(?:第[一二三四五六七八九十百零〇0-9]{1,4}章|[1-9][0-9]?[ .、．]+(?:Introduction|绪论|引言|概述)(?:\s|$))`)

func IsBanner(text string) bool { return banner.MatchString(Compact(text)) }

func Boundary(text string) bool {
	t := Compact(text)
	if t == "摘要" || strings.EqualFold(t, "abstract") || t == "目录" {
		return true
	}
	if t == "绪论" || t == "引言" || strings.EqualFold(t, "introduction") || bodyChapter.MatchString(strings.TrimSpace(text)) {
		return true
	}
	for _, suffix := range []string{"原创性声明", "独创性声明", "诚信承诺书", "任务书", "评阅书", "使用授权声明"} {
		if len([]rune(t)) <= 60 && strings.HasSuffix(t, suffix) {
			return true
		}
	}
	return false
}

func Language(text string) string {
	han, latin, visible := 0, 0, 0
	for _, ch := range text {
		if unicode.IsSpace(ch) {
			continue
		}
		visible++
		if unicode.Is(unicode.Han, ch) {
			han++
		}
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' {
			latin++
		}
		if strings.ContainsRune("。；;：:！？!?", ch) {
			return ""
		}
	}
	if visible < 6 || visible > 220 {
		return ""
	}
	if han >= 4 {
		return "cn"
	}
	if han == 0 && latin >= 10 && len(strings.Fields(text)) >= 3 {
		return "en"
	}
	return ""
}

// Targets accepts one bilingual title pair per complete banner/author block.
// The first declaration or abstract closes all cover eligibility.
func Targets(doc Document) []Target {
	var rows []Paragraph
	for _, p := range doc.Paragraphs {
		if Boundary(p.Text) {
			break
		}
		if p.Text != "" {
			rows = append(rows, p)
		}
	}
	var result []Target
	for i, p := range rows {
		if !IsBanner(p.Text) || p.Unsafe || !nativeTitleID.MatchString(p.ParaID) || doc.IDCounts[p.ParaID] != 1 {
			continue
		}
		j := i + 1
		for j < len(rows) && !IsBanner(rows[j].Text) && !metadata.MatchString(Compact(rows[j].Text)) {
			j++
		}
		if j != i+3 || j >= len(rows) || !metadata.MatchString(Compact(rows[j].Text)) {
			continue
		}
		cn, en, author := rows[i+1], rows[i+2], rows[j]
		if Language(cn.Text) != "cn" || Language(en.Text) != "en" || cn.Unsafe || en.Unsafe || author.Unsafe || cn.ParentPath != en.ParentPath || p.ParentPath != cn.ParentPath {
			continue
		}
		if !nativeTitleID.MatchString(cn.ParaID) || !nativeTitleID.MatchString(en.ParaID) || !nativeTitleID.MatchString(author.ParaID) || doc.IDCounts[cn.ParaID] != 1 || doc.IDCounts[en.ParaID] != 1 || doc.IDCounts[author.ParaID] != 1 {
			continue
		}
		var anchor Paragraph
		if cn.Container == "table_cell" {
			for _, candidate := range rows {
				if candidate.ParaID != p.ParaID && candidate.ParaID != cn.ParaID && candidate.ParaID != en.ParaID && candidate.ParaID != author.ParaID && strings.HasPrefix(candidate.Path, cn.ParentPath+"/") && !candidate.Unsafe && nativeTitleID.MatchString(candidate.ParaID) && doc.IDCounts[candidate.ParaID] == 1 {
					anchor = candidate
					break
				}
			}
			if anchor.ParaID == "" {
				continue
			}
		}
		for k, title := range []Paragraph{cn, en} {
			language, pair := "cn", en.ParaID
			if k == 1 {
				language, pair = "en", cn.ParaID
			}
			result = append(result, Target{NodeID: "p:" + title.ParaID, ParaID: title.ParaID, SourcePart: "word/document.xml", Path: title.Path, Container: title.Container, Text: title.Text, Language: language, BannerID: p.ParaID, BannerText: p.Text, MetadataID: author.ParaID, MetadataText: author.Text, PairID: pair, ContainerAnchorID: anchor.ParaID, ContainerAnchorText: anchor.Text})
		}
	}
	return result
}

// UnresolvedCoverTitles exposes unsupported cover blocks for review.
func UnresolvedCoverTitles(doc Document) []Target {
	known := map[string]bool{}
	for _, target := range Targets(doc) {
		known[target.BannerID] = true
	}
	var result []Target
	for i, p := range doc.Paragraphs {
		if Boundary(p.Text) {
			break
		}
		if !IsBanner(p.Text) || known[p.ParaID] {
			continue
		}
		var candidates []Paragraph
		for j := i + 1; j < len(doc.Paragraphs); j++ {
			q := doc.Paragraphs[j]
			if Boundary(q.Text) || IsBanner(q.Text) || metadata.MatchString(Compact(q.Text)) {
				break
			}
			if Language(q.Text) != "" {
				candidates = append(candidates, q)
			}
		}
		if len(candidates) == 0 {
			candidates = append(candidates, p)
		}
		for _, q := range candidates {
			id := "p:" + q.ParaID
			if q.ParaID == "" {
				id = "cover:" + q.Path
			}
			result = append(result, Target{NodeID: id, ParaID: q.ParaID, SourcePart: "word/document.xml", Path: q.Path, Container: q.Container, Text: q.Text, Language: Language(q.Text), BannerID: p.ParaID, BannerText: p.Text})
		}
	}
	return result
}

// Rebind requires every source anchor and semantic position again. Paths may
// shift after unrelated insertions; crossing containers or cover blocks fails.
func Rebind(doc Document, expected Target) (Paragraph, error) {
	for _, target := range Targets(doc) {
		if target.ParaID == expected.ParaID {
			if expected.Container == "table_cell" {
				var title Paragraph
				for _, p := range doc.Paragraphs {
					if p.ParaID == target.ParaID {
						title = p
					}
				}
				found := false
				for _, anchor := range doc.Paragraphs {
					if anchor.ParaID == expected.ContainerAnchorID && doc.IDCounts[anchor.ParaID] == 1 && !anchor.Unsafe && anchor.Text == expected.ContainerAnchorText && strings.HasPrefix(anchor.Path, title.ParentPath+"/") {
						found = true
					}
				}
				if !found {
					break
				}
			}
			target.Path, expected.Path = "", ""
			target.ContainerAnchorID, expected.ContainerAnchorID = "", ""
			target.ContainerAnchorText, expected.ContainerAnchorText = "", ""
			if target != expected {
				break
			}
			for _, p := range doc.Paragraphs {
				if p.ParaID == target.ParaID {
					return p, nil
				}
			}
		}
	}
	return Paragraph{}, fmt.Errorf("cover title %s missing, ambiguous or moved outside its source block", expected.NodeID)
}
