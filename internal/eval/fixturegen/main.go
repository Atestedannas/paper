package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type label struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Apply *bool  `json:"apply,omitempty"`
}

type property struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	Path string `json:"path"`
	Want string `json:"want"`
}

type fixture struct {
	ID          string                       `json:"id"`
	Template    string                       `json:"template"`
	Styles      string                       `json:"styles"`
	Input       string                       `json:"input"`
	InputStyles string                       `json:"input_styles,omitempty"`
	Nodes       []label                      `json:"nodes"`
	Rules       map[string]map[string]string `json:"rules"`
	Output      []property                   `json:"output"`
	Protected   []property                   `json:"protected_output,omitempty"`
	Preserve    []string                     `json:"preserve_paragraphs"`
}

type corpus struct {
	Version          string    `json:"version"`
	AnnotationStatus string    `json:"annotation_status"`
	Cases            []fixture `json:"cases"`
}

type baseline struct {
	Version   string `json:"corpus_version"`
	SHA       string `json:"corpus_sha256"`
	Cases     int    `json:"cases"`
	Roles     int    `json:"role_annotations"`
	Rules     int    `json:"rule_annotations"`
	Repair    int    `json:"repair_annotations"`
	Protected int    `json:"protected_annotations"`
	Decisions int    `json:"decision_annotations"`
}

func boolean(value bool) *bool { return &value }

func heading(id string) string {
	return fmt.Sprintf(`<w:p w14:paraId="%s"><w:pPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="32"/></w:rPr><w:t>1 绪论</w:t></w:r></w:p>`, id)
}

func bodyTemplate(eastAsia, ascii, halfPoints string) string {
	sample := func(id, text string) string {
		return fmt.Sprintf(`<w:p w14:paraId="%s"><w:pPr></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="%s" w:ascii="%s"/><w:sz w:val="%s"/></w:rPr><w:t>%s</w:t></w:r></w:p>`,
			id, eastAsia, ascii, halfPoints, text)
	}
	return heading("A001") +
		sample("A002", "这是普通正文示例，用于验证没有直接加粗声明时不能误判。") +
		sample("A003", "另一段普通正文示例，正文样本的预期是宋体小四并且不加粗。") +
		`<w:p w14:paraId="A004"><w:pPr></w:pPr><w:r><w:rPr><w:b/></w:rPr><w:t>正文详细格式要求（用时请删除此注）</w:t></w:r></w:p>` +
		`<w:p w14:paraId="A005"><w:pPr></w:pPr><w:r><w:rPr><w:b/></w:rPr><w:t>纸张：A4；一级标题采用黑体加粗。</w:t></w:r></w:p>`
}

func bodyInput(runProperties, text string) string {
	return heading("B001") +
		fmt.Sprintf(`<w:p w14:paraId="B002"><w:pPr></w:pPr><w:r><w:rPr>%s</w:rPr><w:t>%s</w:t></w:r></w:p>`, runProperties, text)
}

func referencesTemplate(line, lineRule string) string {
	return `<w:p w14:paraId="A101"><w:pPr></w:pPr><w:r><w:rPr></w:rPr><w:t>参考文献</w:t></w:r></w:p>` +
		fmt.Sprintf(`<w:p w14:paraId="A102"><w:pPr><w:spacing w:line="%s" w:lineRule="%s"/></w:pPr><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>[1] Template example.</w:t></w:r></w:p>`, line, lineRule) +
		`<w:p w14:paraId="A103"><w:pPr></w:pPr><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>[2] Undeclared spacing example.</w:t></w:r></w:p>`
}

func bodyCase(index int, presetName, eastAsia, ascii, halfPoints, variantName string) fixture {
	return fixture{
		ID:       fmt.Sprintf("gen-body-%02d-%s-%s", index, presetName, variantName),
		Template: fmt.Sprintf("gen-body-%02d-template.xml", index),
		Styles:   "normal.xml",
		Input:    fmt.Sprintf("gen-body-%02d-input.xml", index),
		Nodes: []label{
			{ID: "B001", Role: "heading_1"},
			{ID: "B002", Role: "body", Apply: boolean(true)},
		},
		Rules: map[string]map[string]string{
			"body": {
				"FontEastAsia":   eastAsia,
				"FontASCII":      ascii,
				"FontSizeHalfPt": halfPoints,
				"Bold":           "false",
				"BoldSet":        "true",
			},
		},
		Output: []property{
			{ID: "B002", Role: "body", Path: "r/rPr/rFonts/@eastAsia", Want: eastAsia},
			{ID: "B002", Role: "body", Path: "r/rPr/rFonts/@ascii", Want: ascii},
			{ID: "B002", Role: "body", Path: "r/rPr/sz/@val", Want: halfPoints},
			{ID: "B002", Role: "body", Path: "r/rPr/b/@val", Want: "false"},
		},
		Preserve: []string{},
	}
}

func referencesCase(index int, line, lineRule string) fixture {
	return fixture{
		ID:       fmt.Sprintf("gen-ref-%02d-%s-%s", index, lineRule, line),
		Template: fmt.Sprintf("gen-ref-%02d-template.xml", index),
		Styles:   "normal.xml",
		Input:    "references-input.xml",
		Nodes: []label{
			{ID: "B101", Role: "references_title"},
			{ID: "B102", Role: "references", Apply: boolean(true)},
		},
		Rules: map[string]map[string]string{
			"references": {
				"Line":           line,
				"LineRule":       lineRule,
				"FontSizeHalfPt": "21",
				"Bold":           "false",
				"BoldSet":        "true",
			},
		},
		Output: []property{
			{ID: "B102", Role: "references", Path: "pPr/spacing/@line", Want: line},
			{ID: "B102", Role: "references", Path: "pPr/spacing/@lineRule", Want: lineRule},
			{ID: "B102", Role: "references", Path: "r/rPr/sz/@val", Want: "21"},
			{ID: "B102", Role: "references", Path: "r/rPr/b/@val", Want: "false"},
		},
		Preserve: []string{},
	}
}

func protectionCase(id, inputFile, paragraphID, role string) fixture {
	return fixture{
		ID:       id,
		Template: "body-template.xml",
		Styles:   "normal.xml",
		Input:    inputFile,
		Nodes: []label{
			{ID: "B001", Role: "heading_1"},
			{ID: paragraphID, Role: role, Apply: boolean(false)},
		},
		Rules:    map[string]map[string]string{},
		Output:   []property{},
		Preserve: []string{paragraphID},
	}
}

// inputStylesName mirrors the eval harness: a case may ship its own input
// stylesheet (style-inheritance evidence) and otherwise uses the shared one.
func inputStylesName(tc fixture) string {
	if tc.InputStyles != "" {
		return tc.InputStyles
	}
	return "student-styles.xml"
}

func main() {
	target := flag.String("dir", filepath.Join("internal", "eval", "testdata"), "corpus directory")
	flag.Parse()
	if err := run(*target); err != nil {
		fmt.Fprintln(os.Stderr, "fixturegen:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	write := func(name, content string) error {
		content = strings.ReplaceAll(content, "\r\n", "\n")
		return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
	}

	bodyPresets := []struct{ name, eastAsia, ascii, halfPoints string }{
		{"song-tnr-24", "宋体", "Times New Roman", "24"},
		{"hei-tnr-28", "黑体", "Times New Roman", "28"},
		{"kai-tnr-21", "楷体_GB2312", "Times New Roman", "21"},
		{"fangsong-tnr-32", "仿宋", "Times New Roman", "32"},
		{"song-arial-24", "宋体", "Arial", "24"},
		{"song-cambria-30", "宋体", "Cambria", "30"},
	}
	bodyVariants := []struct{ name, rpr string }{
		{"wrong-bold", `<w:b/>`},
		{"wrong-eastasia", `<w:rFonts w:eastAsia="黑体"/>`},
		{"wrong-ascii", `<w:rFonts w:ascii="Arial" w:hAnsi="Arial"/>`},
		{"wrong-size", `<w:sz w:val="28"/>`},
		{"wrong-all", `<w:b/><w:rFonts w:eastAsia="黑体" w:ascii="Arial"/><w:sz w:val="28"/>`},
		{"bare-run", ""},
	}

	var cases []fixture
	index := 0
	for _, preset := range bodyPresets {
		for _, variant := range bodyVariants {
			index++
			if err := write(fmt.Sprintf("gen-body-%02d-template.xml", index), bodyTemplate(preset.eastAsia, preset.ascii, preset.halfPoints)); err != nil {
				return err
			}
			if err := write(fmt.Sprintf("gen-body-%02d-input.xml", index), bodyInput(variant.rpr, "这段正文的格式与学校模板不一致，需要按模板纠正。")); err != nil {
				return err
			}
			cases = append(cases, bodyCase(index, preset.name, preset.eastAsia, preset.ascii, preset.halfPoints, variant.name))
		}
	}

	type spacing struct{ line, rule string }
	var spacings []spacing
	for value := 240; value <= 480; value += 20 {
		spacings = append(spacings, spacing{fmt.Sprint(value), "exact"})
	}
	for value := 240; value <= 720; value += 60 {
		spacings = append(spacings, spacing{fmt.Sprint(value), "auto"})
	}
	for value := 240; value <= 480; value += 40 {
		spacings = append(spacings, spacing{fmt.Sprint(value), "atLeast"})
	}
	refIndex := 0
	for _, sp := range spacings {
		refIndex++
		if err := write(fmt.Sprintf("gen-ref-%02d-template.xml", refIndex), referencesTemplate(sp.line, sp.rule)); err != nil {
			return err
		}
		cases = append(cases, referencesCase(refIndex, sp.line, sp.rule))
	}

	protectionInputs := []struct {
		file string
		id   string
		body string
	}{
		{
			file: "gen-protect-local-italic-input.xml",
			id:   "gen-protect-local-italic",
			body: `<w:p w14:paraId="B002"><w:pPr></w:pPr><w:r><w:rPr></w:rPr><w:t>这段正文包含局部</w:t></w:r><w:r><w:rPr><w:i/></w:rPr><w:t>斜体强调</w:t></w:r><w:r><w:rPr></w:rPr><w:t>，不能直接抹掉。</w:t></w:r></w:p>`,
		},
		{
			file: "gen-protect-local-font-input.xml",
			id:   "gen-protect-local-font",
			body: `<w:p w14:paraId="B002"><w:pPr></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr><w:t>正文</w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/></w:rPr><w:t>局部黑体强调</w:t></w:r></w:p>`,
		},
	}
	for _, pt := range protectionInputs {
		if err := write(pt.file, heading("B001")+pt.body); err != nil {
			return err
		}
		cases = append(cases, protectionCase(pt.id, pt.file, "B002", "body"))
	}

	corpusPath := filepath.Join(dir, "corpus.json")
	existing, err := os.ReadFile(corpusPath)
	if err != nil {
		return err
	}
	var c corpus
	if err := json.Unmarshal(bytes.ReplaceAll(existing, []byte("\r\n"), []byte("\n")), &c); err != nil {
		return err
	}
	kept := c.Cases[:0]
	for _, tc := range c.Cases {
		if !strings.HasPrefix(tc.ID, "gen-") {
			kept = append(kept, tc)
		}
	}
	c.Cases = append(kept, cases...)

	encoded, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	corpusBytes := append(encoded, '\n')

	files := map[string][]byte{}
	for _, tc := range c.Cases {
		for _, name := range []string{tc.Template, tc.Styles, tc.Input, inputStylesName(tc)} {
			if _, ok := files[name]; ok {
				continue
			}
			data, readErr := os.ReadFile(filepath.Join(dir, name))
			if readErr != nil {
				return fmt.Errorf("read fixture %s: %w", name, readErr)
			}
			files[name] = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	hasher := sha256.New()
	hasher.Write(corpusBytes)
	for _, name := range names {
		fmt.Fprintf(hasher, "%d:%s:%d:", len(name), name, len(files[name]))
		hasher.Write(files[name])
	}

	bl := baseline{Version: c.Version, SHA: hex.EncodeToString(hasher.Sum(nil)), Cases: len(c.Cases)}
	for _, tc := range c.Cases {
		bl.Roles += len(tc.Nodes)
		for _, props := range tc.Rules {
			bl.Rules += len(props)
		}
		bl.Repair += len(tc.Output)
		bl.Protected += len(tc.Preserve) + len(tc.Protected)
		for _, node := range tc.Nodes {
			if node.Apply != nil {
				bl.Decisions++
			}
		}
		input, readErr := os.ReadFile(filepath.Join(dir, tc.Input))
		if readErr != nil {
			return readErr
		}
		bl.Protected += strings.Count(string(input), "<w:p ")
		bl.Protected += 4
	}

	if err := os.WriteFile(corpusPath, corpusBytes, 0o644); err != nil {
		return err
	}
	base, err := json.MarshalIndent(bl, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "baseline.json"), append(base, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("fixturegen: cases=%d (generated=%d) fixtures=%d sha=%s\n", bl.Cases, len(cases), len(files), bl.SHA)
	return nil
}
