package fileprocessor

import (
	"encoding/xml"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
)

var (
	runningFieldToken = regexp.MustCompile(`(?s)<w:fldChar\b[^>]*/>|<w:instrText\b[^>]*>.*?</w:instrText>|<w:fldSimple\b[^>]*>`)
)

// RepairRunningHeaders resolves style field arguments against the actual output
// styles. Built-in headings use Word's locale-independent numeric argument;
// custom paragraph styles retain their declared name. Body text is untouched.
func RepairRunningHeaders(outputPath string) error {
	entries, err := readDocxEntries(outputPath)
	if err != nil {
		return err
	}
	changed, err := repairRunningHeaderEntries(entries)
	if err != nil {
		return err
	}
	layoutChanged, err := repairLayoutBounds(entries)
	if err != nil {
		return err
	}
	footerChanged, err := repairPageNumberFrames(entries)
	if err != nil {
		return err
	}
	if !changed && !layoutChanged && !footerChanged {
		return nil
	}
	for name, content := range entries {
		if name != "word/document.xml" && !strings.HasPrefix(name, "word/header") && !strings.HasPrefix(name, "word/footer") {
			continue
		}
		var root any
		if err := xml.Unmarshal(content, &root); err != nil {
			return fmt.Errorf("validate repaired layout %s: %w", name, err)
		}
	}
	return writeDocxEntries(outputPath, entries)
}

func repairRunningHeaderEntries(entries map[string][]byte) (bool, error) {
	stylesXML, exists := entries["word/styles.xml"]
	if !exists {
		return false, nil
	}
	arguments, err := ooxmlpatch.RunningHeaderStyleArguments(stylesXML)
	if err != nil {
		return false, err
	}
	samples, err := runningHeaderSamples(entries)
	if err != nil {
		return false, err
	}
	changed := false
	for name, content := range entries {
		if !strings.HasPrefix(name, "word/header") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		updated := normalizeRunningStyleFields(materializeRunningHeaderStyleRef(string(content), samples), arguments)
		// Keep Word's locale-independent built-in selector. Replacing it with
		// the English OOXML name prints "undefined style" in localized WPS.
		if updated != string(content) {
			entries[name] = []byte(updated)
			changed = true
		}
	}
	if changed {
		if settings, ok := entries["word/settings.xml"]; ok {
			updated, _ := ooxmlpatch.ApplySettingsProperties(string(settings), ooxmlpatch.SettingsPropertiesSpec{UpdateFieldsOnOpen: true})
			entries["word/settings.xml"] = []byte(updated)
		}
	}
	return changed, nil
}

func normalizeRunningStyleFields(content string, arguments map[string]string) string {
	type patch struct {
		start, end int
		text       string
	}
	type field struct {
		start, end int
		spans      []patch
		code       string
	}
	var stack []field
	var patches []patch
	finish := func(f *field) {
		updated := ooxmlpatch.NormalizeStyleRef(f.code, arguments)
		if len(f.spans) == 0 || updated == f.code {
			return
		}
		for i, span := range f.spans {
			span.text = ""
			if i == 0 {
				span.text = html.EscapeString(updated)
			}
			patches = append(patches, span)
		}
		patches = append(patches, patch{f.start, f.end, addStrictXMLAttribute(removeStrictXMLAttributeFold(content[f.start:f.end], "w:dirty"), "w:dirty", "true")})
		f.spans = nil
	}
	for _, loc := range runningFieldToken.FindAllStringIndex(content, -1) {
		token := content[loc[0]:loc[1]]
		switch {
		case strings.HasPrefix(token, "<w:fldSimple"):
			code := html.UnescapeString(strictXMLAttributeValue(token, "w:instr"))
			if updated := ooxmlpatch.NormalizeStyleRef(code, arguments); updated != code {
				tag := replaceStrictXMLAttribute(token, "w:instr", html.EscapeString(updated))
				patches = append(patches, patch{loc[0], loc[1], addStrictXMLAttribute(removeStrictXMLAttributeFold(tag, "w:dirty"), "w:dirty", "true")})
			}
		case strings.HasPrefix(token, "<w:fldChar"):
			switch strictXMLAttributeValue(token, "w:fldCharType") {
			case "begin":
				stack = append(stack, field{start: loc[0], end: loc[1]})
			case "separate", "end":
				if len(stack) > 0 {
					finish(&stack[len(stack)-1])
					if strictXMLAttributeValue(token, "w:fldCharType") == "end" {
						stack = stack[:len(stack)-1]
					}
				}
			}
		case len(stack) > 0:
			start := loc[0] + strings.Index(token, ">") + 1
			end := loc[1] - len("</w:instrText>")
			f := &stack[len(stack)-1]
			f.code += html.UnescapeString(content[start:end])
			f.spans = append(f.spans, patch{start: start, end: end})
		}
	}
	sort.Slice(patches, func(i, j int) bool { return patches[i].start > patches[j].start })
	for _, p := range patches {
		content = content[:p.start] + p.text + content[p.end:]
	}
	return content
}

// runningHeaderSamples uses actual template heading paragraphs as evidence for
// turning literal sample headers into fields. Unknown styles remain static.
func runningHeaderSamples(entries map[string][]byte) (map[string]string, error) {
	samples := map[string]string{}
	stylesXML, ok := entries["word/styles.xml"]
	if !ok {
		return samples, nil
	}
	arguments, err := ooxmlpatch.RunningHeaderStyleArguments(stylesXML)
	if err != nil {
		return nil, err
	}
	var styles struct {
		Styles []struct {
			ID      string `xml:"styleId,attr"`
			Type    string `xml:"type,attr"`
			BasedOn struct {
				Value string `xml:"val,attr"`
			} `xml:"basedOn"`
			Properties struct {
				Outline *struct {
					Value string `xml:"val,attr"`
				} `xml:"outlineLvl"`
			} `xml:"pPr"`
		} `xml:"style"`
	}
	if err := xml.Unmarshal(stylesXML, &styles); err != nil {
		return nil, fmt.Errorf("parse header sample styles: %w", err)
	}
	styleIndex := map[string]int{}
	for i, style := range styles.Styles {
		styleIndex[style.ID] = i
	}
	// Resolve the nearest explicit outline setting. A body-level override
	// must suppress an inherited heading; cycles and missing bases are unknown.
	isChapter := func(id string) bool {
		seen := map[string]bool{}
		for id != "" && !seen[id] {
			seen[id] = true
			i, exists := styleIndex[id]
			if !exists {
				return false
			}
			style := styles.Styles[i]
			if style.Type != "paragraph" {
				return false
			}
			if outline := style.Properties.Outline; outline != nil {
				return outline.Value == "0"
			}
			if arguments[strings.ToLower(id)] == "1" {
				return true
			}
			id = style.BasedOn.Value
		}
		return false
	}
	headingStyles := map[string]string{}
	for _, style := range styles.Styles {
		if argument, exists := arguments[strings.ToLower(style.ID)]; exists && isChapter(style.ID) {
			headingStyles[style.ID] = argument
		}
	}
	paragraphs := regexp.MustCompile(`(?s)<w:p\b.*?</w:p>`)
	styleTag := regexp.MustCompile(`<w:pStyle\b[^>]*/>`)
	counts := map[string]int{}
	for _, paragraph := range paragraphs.FindAllString(string(entries["word/document.xml"]), -1) {
		argument, ok := headingStyles[strictXMLAttributeValue(styleTag.FindString(paragraph), "w:val")]
		if !ok {
			continue
		}
		text := strings.TrimSpace(strings.Join(extractDocxTextNodes(paragraph), ""))
		if text != "" {
			counts[runningHeaderTextKey(text)]++
			samples[text] = argument
		}
	}
	for text := range samples {
		if counts[runningHeaderTextKey(text)] != 1 {
			delete(samples, text)
		}
	}
	return samples, nil
}

func runningHeaderTextKey(text string) string {
	return strings.Map(func(ch rune) rune {
		if unicode.IsSpace(ch) {
			return -1
		}
		return ch
	}, text)
}

// runningHeaderWhitespaceRange maps an unambiguous whitespace-equivalent
// title back to original UTF-8 byte offsets; cached text is never normalized.
func runningHeaderWhitespaceRange(text, title string) (int, int, bool) {
	var key strings.Builder
	starts, ends := map[int]int{}, map[int]int{}
	for offset, ch := range text {
		if unicode.IsSpace(ch) {
			continue
		}
		starts[key.Len()] = offset
		key.WriteRune(ch)
		ends[key.Len()] = offset + len(string(ch))
	}
	want := runningHeaderTextKey(title)
	if want == "" || strings.Count(key.String(), want) != 1 {
		return 0, 0, false
	}
	at := strings.Index(key.String(), want)
	start, end := starts[at], ends[at+len(want)]
	// Whitespace matching cannot turn an embedded institution-name fragment
	// into a chapter field, even when Word splits that name across runs.
	if start > 0 && !unicode.IsSpace([]rune(text[:start])[len([]rune(text[:start]))-1]) || end < len(text) && !unicode.IsSpace([]rune(text[end:])[0]) {
		return 0, 0, false
	}
	return start, end, true
}

// materializeRunningHeaderStyleRef replaces template sample text across runs,
// preserving surrounding text and run properties. Word commonly splits a title
// into separate runs for its number, spaces and caption.
func materializeRunningHeaderStyleRef(headerXML string, samples map[string]string) string {
	paragraphs := regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	textNodes := regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
	titles := make([]string, 0, len(samples))
	counts := map[string]int{}
	for title := range samples {
		if title != "" {
			titles = append(titles, title)
			counts[runningHeaderTextKey(title)]++
		}
	}
	sort.Slice(titles, func(i, j int) bool {
		if len(titles[i]) == len(titles[j]) {
			return titles[i] < titles[j]
		}
		return len(titles[i]) > len(titles[j])
	})
	return paragraphs.ReplaceAllStringFunc(headerXML, func(paragraph string) string {
		if strings.Contains(paragraph, "<w:fldChar") || strings.Contains(paragraph, "<w:fldSimple") {
			return paragraph
		}
		nodes := textNodes.FindAllStringSubmatchIndex(paragraph, -1)
		var visible strings.Builder
		texts := make([]string, len(nodes))
		for i, node := range nodes {
			texts[i] = html.UnescapeString(paragraph[node[2]:node[3]])
			visible.WriteString(texts[i])
		}
		joined := visible.String()
		joinedKey := runningHeaderTextKey(joined)
		for _, title := range titles {
			key := runningHeaderTextKey(title)
			if key == "" || counts[key] != 1 || strings.Count(joinedKey, key) != 1 {
				continue
			}
			start := strings.Index(joined, title)
			end := start + len(title)
			if start < 0 {
				var found bool
				start, end, found = runningHeaderWhitespaceRange(joined, title)
				if !found {
					continue
				}
			} else if strings.Count(joined, title) != 1 {
				continue
			}
			cache := joined[start:end]
			// A heading sample must occupy a whole text segment, not a substring
			// of the school's fixed name (e.g. 毕业设计（论文） inside its masthead).
			boundaries := map[int]bool{0: true}
			offset := 0
			for _, text := range texts {
				offset += len(text)
				boundaries[offset] = true
			}
			leftOK, rightOK := boundaries[start], boundaries[end]
			if start > 0 {
				runes := []rune(joined[:start])
				leftOK = leftOK || unicode.IsSpace(runes[len(runes)-1])
			}
			if end < len(joined) {
				rightOK = rightOK || unicode.IsSpace([]rune(joined[end:])[0])
			}
			if !leftOK || !rightOK {
				continue
			}
			offset = 0
			type replacement struct {
				start, end int
				value      string
			}
			var changes []replacement
			inserted := false
			for i, node := range nodes {
				text := texts[i]
				nodeEnd := offset + len(text)
				if nodeEnd > start && offset < end {
					lo, hi := max(0, start-offset), min(len(text), end-offset)
					wrap := func(value string) string {
						if value == "" {
							return ""
						}
						return `<w:t xml:space="preserve">` + html.EscapeString(value) + `</w:t>`
					}
					prefix := text[:lo]
					replacementText := wrap(prefix)
					// A literal space spacer cannot accommodate a changing title.
					// Alignment tabs follow the section margin, not a fixed page width.
					if !inserted && start > 0 && len(prefix)-len(strings.TrimRight(prefix, " ")) >= 4 {
						replacementText = wrap(strings.TrimRight(prefix, " ")) + `<w:ptab w:alignment="right" w:relativeTo="margin" w:leader="none"/>`
					}
					if !inserted {
						replacementText += `<w:fldChar w:fldCharType="begin" w:dirty="true"/><w:instrText xml:space="preserve"> STYLEREF ` + html.EscapeString(samples[title]) + ` \* MERGEFORMAT </w:instrText><w:fldChar w:fldCharType="separate"/>` + wrap(cache) + `<w:fldChar w:fldCharType="end"/>`
						inserted = true
					}
					replacementText += wrap(text[hi:])
					changes = append(changes, replacement{node[0], node[1], replacementText})
				}
				offset = nodeEnd
			}
			for i := len(changes) - 1; i >= 0; i-- {
				c := changes[i]
				paragraph = paragraph[:c.start] + c.value + paragraph[c.end:]
			}
			return paragraph
		}
		return paragraph
	})
}
