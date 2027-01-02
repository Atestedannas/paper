package templateapply

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

type tocTitleTextSpan struct {
	start, end    int
	text          string
	preserveSpace bool
}

// ApplyTOCTitleRepairs rechecks the current package against its source-derived
// plan, then edits only punctuation/spacing in live native TOC title text nodes.
// It preserves runs, source headings, page caches, fields and all other parts.
func ApplyTOCTitleRepairs(path string, source []paperast.Node) ([]paperast.TOCTitleRepair, error) {
	repairs := paperast.PlanTOCTitleRepairs(source)
	if len(repairs) == 0 {
		return nil, nil
	}
	current, err := paperast.Extract(path)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(repairs, paperast.PlanTOCTitleRepairs(current.Nodes)) {
		return nil, fmt.Errorf("TOC title repair evidence is stale or differs from the current source headings")
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	document, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	raw := string(document)
	links, paragraphs, bookmarks, err := readTOCPageBindings(raw)
	if err != nil {
		return nil, err
	}
	hosts, err := readTOCTitleHosts(raw)
	if err != nil {
		return nil, err
	}
	type edit struct {
		tocTitleTextSpan
		after       string
		ensureSpace bool
	}
	var edits []edit
	for _, repair := range repairs {
		id := repair.NodeID
		var matches []*tocPageLink
		for key, found := range links {
			if strings.EqualFold(key, id) || key == "toc:"+repair.Anchor {
				id, matches = key, append(matches, found...)
			}
		}
		if len(matches) != 1 {
			return nil, fmt.Errorf("TOC title target %s is missing or ambiguous", repair.NodeID)
		}
		link := matches[0]
		if err := validateTOCPageTarget(id, link, paragraphs[id], len(matches), bookmarks[repair.Anchor]); err != nil {
			return nil, err
		}
		if link.anchor != repair.Anchor || len(hosts[repair.Anchor]) != 1 || hosts[repair.Anchor][0].unsafe || hosts[repair.Anchor][0].text != repair.SourceTitle {
			return nil, fmt.Errorf("TOC title source %s is unsafe, changed or ambiguous", repair.Anchor)
		}
		var title strings.Builder
		for _, span := range link.titleTexts {
			title.WriteString(span.text)
		}
		if title.String() != repair.BeforeTitle {
			return nil, fmt.Errorf("TOC title %s does not match its native result text", repair.NodeID)
		}
		values := distributeTOCTitleText(link.titleTexts, repair.AfterTitle)
		_, _, isChapSyncBefore := paperast.ParseEquivalentChapterHeadingPrefix(repair.BeforeTitle)
		_, _, isChapSyncAfter := paperast.ParseEquivalentChapterHeadingPrefix(repair.AfterTitle)
		allowAutoPreserve := isChapSyncBefore && isChapSyncAfter
		for i, span := range link.titleTexts {
			if values[i] != span.text {
				needsSpace := strings.TrimLeftFunc(values[i], unicode.IsSpace) != values[i] || strings.TrimRightFunc(values[i], unicode.IsSpace) != values[i]
				if !span.preserveSpace && needsSpace && !allowAutoPreserve {
					return nil, fmt.Errorf("TOC title %s requires unsupported boundary whitespace without xml:space preservation", repair.NodeID)
				}
				edits = append(edits, edit{tocTitleTextSpan: span, after: values[i], ensureSpace: !span.preserveSpace && needsSpace})
			}
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	for _, edit := range edits {
		raw = raw[:edit.start] + html.EscapeString(edit.after) + raw[edit.end:]
		if edit.ensureSpace {
			if openIdx := strings.LastIndex(raw[:edit.start], "<w:t"); openIdx >= 0 {
				if closeIdx := strings.IndexByte(raw[openIdx:], '>'); closeIdx > 0 && openIdx+closeIdx+1 == edit.start {
					openTag := raw[openIdx : openIdx+closeIdx+1]
					if !strings.Contains(openTag, "xml:space=") {
						raw = raw[:openIdx+len("<w:t")] + ` xml:space="preserve"` + raw[openIdx+len("<w:t"):]
					}
				}
			}
		}
	}
	if err := pkg.Set("word/document.xml", []byte(raw)); err != nil {
		return nil, err
	}
	if err := pkg.Write(path); err != nil {
		return nil, err
	}
	return repairs, nil
}

// Punctuation gaps that already match keep their original run ownership. Only
// changed gaps are replaced; every lexical character stays in its original run.
func distributeTOCTitleText(spans []tocTitleTextSpan, after string) []string {
	type character struct {
		value rune
		span  int
	}
	var beforeBuilder strings.Builder
	var before []character
	for i, span := range spans {
		beforeBuilder.WriteString(span.text)
		for _, r := range span.text {
			before = append(before, character{value: r, span: i})
		}
	}
	values := make([]string, len(spans))
	gap := func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) }
	beforeAll := beforeBuilder.String()
	old, previous := 0, 0
	next := []rune(after)
	pos := 0
	// 行首等价章号前缀对齐（如 "1 " -> "第一章 "）：仅替换旧前缀所占字符，核心标题仍逐字符保留原 run 归属。
	if nb, pb, okB := paperast.ParseEquivalentChapterHeadingPrefix(beforeAll); okB {
		if na, pa, okA := paperast.ParseEquivalentChapterHeadingPrefix(after); okA && nb == na && pb > 0 && pa > 0 {
			oldPrefixRunes := len([]rune(beforeAll[:pb]))
			newPrefix := after[:pa]
			owner := 0
			if len(before) > 0 {
				owner = before[0].span
			}
			values[owner] += newPrefix
			previous = owner
			old = oldPrefixRunes
			pos = len([]rune(newPrefix))
		}
	}
	for pos <= len(next) {
		start, end := pos, old
		for pos < len(next) && gap(next[pos]) {
			pos++
		}
		var oldGap []rune
		for old < len(before) && gap(before[old].value) {
			oldGap = append(oldGap, before[old].value)
			old++
		}
		if string(oldGap) == string(next[start:pos]) {
			for _, c := range before[end:old] {
				values[c.span] += string(c.value)
			}
		} else {
			owner := previous
			if end < len(before) {
				owner = before[end].span
			}
			values[owner] += string(next[start:pos])
		}
		if pos == len(next) {
			break
		}
		previous = before[old].span
		values[previous] += string(next[pos])
		old++
		pos++
	}
	return values
}

type tocTitleHost struct {
	text   string
	unsafe bool
}

// The AST supplies semantics; live token ancestry supplies edit safety. A
// bookmark beside revised/foreign/field text cannot authorize title rewriting.
func readTOCTitleHosts(raw string) (map[string][]*tocTitleHost, error) {
	const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	hosts := map[string][]*tocTitleHost{}
	var names []xml.Name
	var active *tocTitleHost
	unsafeDepth, textDepth := 0, 0
	unsafeName := func(name xml.Name) bool {
		if name.Space != wordNS {
			return true
		}
		switch name.Local {
		case "ins", "del", "moveFrom", "moveTo", "txbxContent", "fldChar", "fldSimple", "instrText", "hyperlink", "drawing", "object", "pict", "altChunk":
			return true
		}
		return false
	}
	decoder := xml.NewDecoder(strings.NewReader(raw))
	for {
		offset := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			return hosts, nil
		}
		if err != nil {
			return nil, fmt.Errorf("parse TOC title source: %w", err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			if unsafeName(value.Name) {
				unsafeDepth++
				if active != nil {
					active.unsafe = true
				}
			}
			parent := xml.Name{}
			if len(names) > 0 {
				parent = names[len(names)-1]
			}
			names = append(names, value.Name)
			if value.Name.Space != wordNS {
				continue
			}
			switch value.Name.Local {
			case "p":
				if active != nil {
					active.unsafe = true
				}
				active = &tocTitleHost{unsafe: unsafeDepth > 0 || parent.Space != wordNS || parent.Local != "body"}
			case "bookmarkStart":
				if active != nil {
					for _, attr := range value.Attr {
						if attr.Name.Space == wordNS && attr.Name.Local == "name" {
							hosts[attr.Value] = append(hosts[attr.Value], active)
						}
					}
				}
			case "t":
				if active != nil {
					textDepth = len(names)
					active.unsafe = active.unsafe || parent.Space != wordNS || parent.Local != "r"
				}
			}
		case xml.CharData:
			if active != nil && textDepth > 0 {
				active.text += string(value)
				active.unsafe = active.unsafe || strings.HasPrefix(raw[offset:], "<![CDATA[")
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			if active != nil {
				active.unsafe = true
			}
		case xml.EndElement:
			if value.Name.Space == wordNS && value.Name.Local == "p" {
				active = nil
			}
			if len(names) == textDepth {
				textDepth = 0
			}
			if unsafeName(value.Name) {
				unsafeDepth--
			}
			names = names[:len(names)-1]
		}
	}
}
