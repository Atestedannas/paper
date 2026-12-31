package roleclassify

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// BodyChildSpan 表示 word/document.xml 中 <w:body> 的直接子元素区间（<w:p> / <w:tbl> / <w:sectPr>）。
type BodyChildSpan struct {
	LocalName string
	Start     int
	End       int
	RawXML    string
}

// SkeletonNode 表示确定性结构索引中的单个顶层文档节点（脱敏于底层复杂样式 XML）。
type SkeletonNode struct {
	Index        int
	NodeType     string // "paragraph" | "table"
	Role         string
	Level        int
	Section      string
	Text         string
	RawXML       string
	NumberPrefix string
	HasMedia     bool
	HasCanvas    bool
	HasMath      bool
	HasSectPr    bool
	ParaID       string
}

// CoverMetadata 保存从封面区块精确抽取的结构化槽位值。
type CoverMetadata struct {
	TitleLines      []string
	FullTitle       string
	College         string
	Major           string
	ClassName       string
	StudentName     string
	StudentID       string
	Advisor         string
	AdvisorTitle    string
	DateText        string
	RawFields       map[string]string
	ExtraFieldsLost []string
}

// ContinuationTableGroup 描述“表X + 主表 + 续表X + 子表”的跨页拆分表格组合。
type ContinuationTableGroup struct {
	CaptionIndex     int
	MainTableIndex   int
	ContinueCapIndex int
	ContinueTblIndex int
	TableNumber      string
}

// SkeletonWarning 记录只告警不擅改的结构瑕疵（如缺图题、重号、缺封面字段）。
type SkeletonWarning struct {
	Kind    string
	Index   int
	Field   string
	Message string
}

// DocumentSkeleton 是全篇从头到尾的确定性结构扫描结果。
type DocumentSkeleton struct {
	DocxPath           string
	Nodes              []SkeletonNode
	Cover              CoverMetadata
	ContinuationTables []ContinuationTableGroup
	Warnings           []SkeletonWarning
	UsesDecimalHeading bool
}

var (
	skelTextTagPattern      = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
	skelMathTextPattern     = regexp.MustCompile(`(?s)<m:t(?:\s[^>]*)?>(.*?)</m:t>`)
	skelTxbxPattern         = regexp.MustCompile(`(?s)<w:txbxContent\b[^>]*>.*?</w:txbxContent>`)
	skelDelPattern          = regexp.MustCompile(`(?s)<w:(?:del|moveFrom)\b[^>]*>.*?</w:(?:del|moveFrom)>`)
	skelInlineAbsCNPattern  = regexp.MustCompile(`^摘\s*要\s*[：:]\s*(\S.*)$`)
	skelInlineAbsENPattern  = regexp.MustCompile(`(?is)^abstract\s*[：:]\s*(\S.*)$`)
	skelKeywordsCNPattern   = regexp.MustCompile(`^(?:关键词|关键字)\s*[：:]`)
	skelKeywordsENPattern   = regexp.MustCompile(`(?i)^key\s*words?\s*[：:]`)
	skelTableCapPattern     = regexp.MustCompile(`^表\s*(\d+(?:[-.．]\s*\d+)?)(?:\s*(.*))?$`)
	skelContTableCapPattern = regexp.MustCompile(`^续\s*表\s*(\d+(?:[-.．]\s*\d+)?)(?:\s*(.*))?$`)
	skelFigCapPattern       = regexp.MustCompile(`^图\s*(\d+(?:[-.．]\s*\d+)?)(?:\s*(.*))?$`)
	skelH1Pattern           = regexp.MustCompile(`^(?:第\s*([0-9一二三四五六七八九十百]+)\s*章\s*(.*)|([1-9]\d*)(?:\s+([^\d.\s].*)|([\p{Han}].*)))$`)
	skelH2Pattern           = regexp.MustCompile(`^([1-9]\d*\.[1-9]\d*)\s*([^\d.\s].*)$`)
	skelH3Pattern           = regexp.MustCompile(`^([1-9]\d*\.[1-9]\d*\.[1-9]\d*)\s*([^\d.\s].*)$`)
	skelH4Pattern           = regexp.MustCompile(`^([1-9]\d*\.[1-9]\d*\.[1-9]\d*\.[1-9]\d*)\s*([^\d.\s].*)$`)
	skelParenListPattern    = regexp.MustCompile(`^[（(]\d+[）)]`)
	skelCoverDatePattern    = regexp.MustCompile(`^20\d{2}\s*年`)
	skelRowPattern          = regexp.MustCompile(`(?s)<w:tr\b[^>]*>.*?</w:tr>`)
	skelCellPattern         = regexp.MustCompile(`(?s)<w:tc\b[^>]*>.*?</w:tc>`)
)

// ExtractBodyChildSpans 按 OOXML 层级深度精确切分 <w:body> 下的直接子元素（跳过嵌套表格/文本框段落）。
func ExtractBodyChildSpans(documentXML string) ([]BodyChildSpan, error) {
	decoder := xml.NewDecoder(strings.NewReader(documentXML))
	var (
		spans      []BodyChildSpan
		depth      int
		inBody     bool
		bodyDepth  int
		childStart = -1
		childName  string
	)
	for {
		offsetBefore := int(decoder.InputOffset())
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse document body spans: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if !inBody && el.Name.Local == "body" {
				inBody = true
				bodyDepth = depth
				continue
			}
			if inBody && depth == bodyDepth+1 {
				childStart = offsetBefore
				childName = el.Name.Local
			}
		case xml.EndElement:
			if inBody && depth == bodyDepth+1 && childStart >= 0 {
				offsetAfter := int(decoder.InputOffset())
				spans = append(spans, BodyChildSpan{
					LocalName: childName,
					Start:     childStart,
					End:       offsetAfter,
					RawXML:    documentXML[childStart:offsetAfter],
				})
				childStart = -1
				childName = ""
			}
			if inBody && depth == bodyDepth && el.Name.Local == "body" {
				inBody = false
			}
			depth--
		}
	}
	return spans, nil
}

// AnalyzeDocumentSkeleton 从头到尾扫描目标论文，生成确定性结构索引、封面槽位元数据、续表拆分关系与告警列表。
func AnalyzeDocumentSkeleton(docxPath string, profile *templateprofile.Profile) (*DocumentSkeleton, error) {
	pkg, err := ooxmlpkg.Open(docxPath)
	if err != nil {
		return nil, fmt.Errorf("open docx for skeleton: %w", err)
	}
	docRaw, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("missing word/document.xml")
	}
	docXML := string(docRaw)
	allSpans, err := ExtractBodyChildSpans(docXML)
	if err != nil {
		return nil, err
	}
	skeleton := &DocumentSkeleton{
		DocxPath: docxPath,
		Cover:    CoverMetadata{RawFields: map[string]string{}},
	}
	nodeIdx := 0
	for _, sp := range allSpans {
		if sp.LocalName != "p" && sp.LocalName != "tbl" && sp.LocalName != "sdt" {
			continue
		}
		nodeType := "paragraph"
		if sp.LocalName == "tbl" {
			nodeType = "table"
		} else if sp.LocalName == "sdt" {
			nodeType = "sdt"
		}
		hostXML := skelTxbxPattern.ReplaceAllString(sp.RawXML, "")
		text := skelExtractPlainText(hostXML)
		hasCanvas := sp.LocalName == "p" && (strings.Contains(sp.RawXML, "<mc:AlternateContent") || strings.Contains(sp.RawXML, "<wps:wsp") || strings.Contains(sp.RawXML, "<w:drawing") || strings.Contains(sp.RawXML, "<w:pict"))
		hasMedia := strings.Contains(sp.RawXML, "<w:drawing") || strings.Contains(sp.RawXML, "<w:pict") || strings.Contains(sp.RawXML, "<w:object")
		hasMath := strings.Contains(sp.RawXML, "<m:oMath")
		hasSectPr := strings.Contains(sp.RawXML, "<w:sectPr")
		skeleton.Nodes = append(skeleton.Nodes, SkeletonNode{
			Index:     nodeIdx,
			NodeType:  nodeType,
			Text:      text,
			RawXML:    sp.RawXML,
			HasMedia:  hasMedia,
			HasCanvas: hasCanvas,
			HasMath:   hasMath,
			HasSectPr: hasSectPr,
			ParaID:    ooxmlpkg.ParagraphParaID(sp.RawXML),
		})
		nodeIdx++
	}

	// 1. 定位封面+声明与前置正文（摘要/目录/首章）的分界
	coverEndIdx := detectSkeletonCoverEndIndex(skeleton.Nodes)
	extractCoverMetadataFromNodes(skeleton, coverEndIdx, profile)

	for i := 0; i < coverEndIdx && i < len(skeleton.Nodes); i++ {
		compact := strings.Join(strings.Fields(skeleton.Nodes[i].Text), "")
		if strings.Contains(compact, "原创性声明") || strings.Contains(compact, "独创性声明") || strings.Contains(compact, "本人郑重声明") || strings.Contains(compact, "本人以信誉声明") {
			skeleton.Nodes[i].Role = "declaration_region"
			skeleton.Nodes[i].Section = "cover"
			continue
		}
		skeleton.Nodes[i].Role = "cover_region"
		skeleton.Nodes[i].Section = "cover"
	}

	// 检查摘要前紧邻的与封面标题完全同名的冗余大标题行
	fullTitleCompact := strings.Join(strings.Fields(skeleton.Cover.FullTitle), "")
	firstContentIdx := coverEndIdx
	if fullTitleCompact != "" {
		for i := coverEndIdx; i < len(skeleton.Nodes) && i <= coverEndIdx+4; i++ {
			tCompact := strings.Join(strings.Fields(skeleton.Nodes[i].Text), "")
			if tCompact == "" {
				continue
			}
			if tCompact == fullTitleCompact {
				skeleton.Nodes[i].Role = "redundant_abstract_doc_title"
				skeleton.Nodes[i].Section = "abstract"
				firstContentIdx = i + 1
			}
			break
		}
	}

	// 2. 预扫描正文的十进制章节体系（1.1 / 2.1.1），用于防误判 `（1）` 条目与支持紧邻无空格标题
	decimalH2Count := 0
	for i := firstContentIdx; i < len(skeleton.Nodes); i++ {
		n := &skeleton.Nodes[i]
		if n.NodeType != "paragraph" {
			continue
		}
		trimmed := strings.TrimSpace(n.Text)
		if skelH2Pattern.MatchString(trimmed) && !strings.ContainsAny(trimmed, "。！？；") && len([]rune(trimmed)) <= 48 {
			decimalH2Count++
		}
	}
	skeleton.UsesDecimalHeading = decimalH2Count >= 2

	// 3. 主状态机扫全篇段落与表格
	state := "frontmatter"
	seenHeadingNums := map[int]map[string]int{1: {}, 2: {}, 3: {}, 4: {}}
	for i := firstContentIdx; i < len(skeleton.Nodes); i++ {
		n := &skeleton.Nodes[i]
		if n.Role != "" {
			continue
		}
		trimmed := strings.TrimSpace(n.Text)
		compact := strings.Join(strings.Fields(trimmed), "")
		lower := strings.ToLower(trimmed)
		lowerCompact := strings.ToLower(compact)

		if (n.NodeType == "paragraph" && trimmed == "" && !n.HasCanvas && !n.HasMedia && !n.HasMath && !strings.Contains(n.RawXML, "<w:fldChar")) ||
			(n.NodeType == "sdt" && (trimmed == "" || strings.Contains(n.RawXML, "Table of Contents"))) {
			n.Role = "wild_blank"
			n.Section = state
			continue
		}

		// 3.1 高确定性区域切换与前置/后置节点
		switch {
		case n.NodeType == "paragraph" && skelInlineAbsCNPattern.MatchString(trimmed):
			n.Role, n.Section = "inline_abstract_cn", "abstract_cn"
			state = "abstract_cn"
			continue
		case n.NodeType == "paragraph" && (compact == "摘要" || compact == "中文摘要"):
			n.Role, n.Section = "abstract_cn", "abstract_cn"
			state = "abstract_cn"
			continue
		case n.NodeType == "paragraph" && skelKeywordsCNPattern.MatchString(trimmed):
			n.Role, n.Section = "keywords_cn", "abstract_cn"
			continue
		case n.NodeType == "paragraph" && skelInlineAbsENPattern.MatchString(trimmed):
			n.Role, n.Section = "inline_abstract_en", "abstract_en"
			state = "abstract_en"
			continue
		case n.NodeType == "paragraph" && lowerCompact == "abstract":
			n.Role, n.Section = "abstract_en", "abstract_en"
			state = "abstract_en"
			continue
		case n.NodeType == "paragraph" && skelKeywordsENPattern.MatchString(trimmed):
			n.Role, n.Section = "keywords_en", "abstract_en"
			continue
		case n.NodeType == "paragraph" && (compact == "目录" || compact == "目次" || lower == "contents"):
			n.Role, n.Section = "toc_title", "toc"
			state = "toc"
			continue
		case n.NodeType == "paragraph" && (compact == "参考文献" || compact == "主要参考文献"):
			n.Role, n.Section = "references_title", "references"
			state = "references"
			continue
		case n.NodeType == "paragraph" && (compact == "致谢" || compact == "谢辞"):
			n.Role, n.Section = "acknowledgements_title", "acknowledgements"
			state = "acknowledgements"
			continue
		case n.NodeType == "paragraph" && (compact == "附录" || strings.HasPrefix(compact, "附录")):
			n.Role, n.Section = "appendix_title", "appendix"
			state = "appendix"
			continue
		}

		// 3.2 目录条目
		if state == "toc" && n.NodeType == "paragraph" && (strings.Contains(n.RawXML, "PAGEREF") || strings.Contains(trimmed, "…") || strings.Contains(trimmed, "...")) {
			n.Role, n.Section = "toc_entry", "toc"
			continue
		}

		// 3.3 自绘组合图/图片承载段（内部画布绝对保护）
		if n.NodeType == "paragraph" && n.HasCanvas {
			if !skelContTableCapPattern.MatchString(trimmed) && !skelTableCapPattern.MatchString(trimmed) && !skelFigCapPattern.MatchString(trimmed) {
				n.Role = "figure_canvas"
				n.Section = state
				continue
			}
		}

		// 3.4 表格与表题（含手工拆分“表X + 主表 + 续表X + 子表”识别）
		if n.NodeType == "paragraph" && skelTableCapPattern.MatchString(trimmed) && !strings.ContainsAny(trimmed, "。！？") {
			n.Role = "table_caption"
			n.Section = state
			if m := skelTableCapPattern.FindStringSubmatch(trimmed); len(m) >= 2 {
				n.NumberPrefix = strings.ReplaceAll(strings.ReplaceAll(m[1], " ", ""), "．", ".")
			}
			continue
		}
		if n.NodeType == "paragraph" && skelContTableCapPattern.MatchString(trimmed) {
			n.Role = "table_caption"
			n.Section = state
			continue
		}
		if n.NodeType == "paragraph" && skelFigCapPattern.MatchString(trimmed) && !strings.ContainsAny(trimmed, "。！？") {
			n.Role = "figure_caption"
			n.Section = state
			continue
		}
		if n.NodeType == "table" {
			n.Role = "data_table"
			n.Section = state
			continue
		}

		// 3.5 参考文献与致谢区条目
		if state == "references" && n.NodeType == "paragraph" {
			n.Role = "references"
			n.Section = "references"
			continue
		}
		if state == "acknowledgements" && n.NodeType == "paragraph" {
			n.Role = "acknowledgements"
			n.Section = "acknowledgements"
			continue
		}

		// 3.6 正文区标题识别（抗“（1）…”及冒号说明句误判）
		if n.NodeType == "paragraph" {
			if lvl, numStr := classifySkeletonHeading(trimmed, state, skeleton.UsesDecimalHeading); lvl >= 1 && lvl <= 4 {
				if lvl == 1 {
					state = "body"
				}
				n.Role = fmt.Sprintf("heading_%d", lvl)
				n.Level = lvl
				n.NumberPrefix = numStr
				n.Section = "body"
				if numStr != "" {
					if prevIdx, dup := seenHeadingNums[lvl][numStr]; dup {
						skeleton.Warnings = append(skeleton.Warnings, SkeletonWarning{
							Kind:    "duplicate_heading_number",
							Index:   n.Index,
							Field:   numStr,
							Message: fmt.Sprintf("第%d级标题序号 %q 重复（首次出现于节点 [%d]，当前节点 [%d]）", lvl, numStr, prevIdx, n.Index),
						})
					} else {
						seenHeadingNums[lvl][numStr] = n.Index
					}
				}
				continue
			}

			switch state {
			case "abstract_cn":
				n.Role, n.Section = "abstract_body", "abstract_cn"
			case "abstract_en":
				n.Role, n.Section = "abstract_en_body", "abstract_en"
			case "appendix":
				n.Role, n.Section = "appendix", "appendix"
			default:
				state = "body"
				n.Role, n.Section = "body", "body"
			}
		}
	}

	// 4. 扫描配对手工“续表”组与缺图题告警
	detectContinuationTables(skeleton)
	detectMissingFigureCaptionWarnings(skeleton)
	return skeleton, nil
}

func detectSkeletonCoverEndIndex(nodes []SkeletonNode) int {
	lastCoverHint := -1
	firstContent := len(nodes)
	for i, n := range nodes {
		compact := strings.Join(strings.Fields(n.Text), "")
		lower := strings.ToLower(strings.TrimSpace(n.Text))
		if skelInlineAbsCNPattern.MatchString(strings.TrimSpace(n.Text)) ||
			compact == "摘要" || compact == "中文摘要" ||
			skelInlineAbsENPattern.MatchString(strings.TrimSpace(n.Text)) ||
			lower == "abstract" ||
			compact == "目录" || compact == "目次" ||
			isSkeletonH1(strings.TrimSpace(n.Text)) {
			firstContent = i
			break
		}
		if n.NodeType == "table" || n.HasMedia ||
			strings.Contains(compact, "毕业论文") || strings.Contains(compact, "毕业设计") ||
			skelCoverDatePattern.MatchString(strings.TrimSpace(n.Text)) ||
			strings.Contains(compact, "原创性声明") {
			lastCoverHint = i
		}
	}
	// 如果摘要前正好紧跟与封面题目相同的重复标题段，边界停在该冗余大标题之前
	if firstContent < len(nodes) && lastCoverHint >= 0 {
		for i := firstContent - 1; i > lastCoverHint; i-- {
			if strings.TrimSpace(nodes[i].Text) != "" {
				return i
			}
		}
		return firstContent
	}
	if lastCoverHint >= 0 && lastCoverHint+1 < firstContent {
		return lastCoverHint + 1
	}
	return firstContent
}

func extractCoverMetadataFromNodes(skeleton *DocumentSkeleton, coverEndIdx int, profile *templateprofile.Profile) {
	c := &skeleton.Cover
	for i := 0; i < coverEndIdx && i < len(skeleton.Nodes); i++ {
		n := skeleton.Nodes[i]
		if n.NodeType == "paragraph" {
			t := strings.TrimSpace(n.Text)
			if c.DateText == "" && skelCoverDatePattern.MatchString(t) && len([]rune(t)) <= 24 {
				c.DateText = t
			}
			continue
		}
		rows := skelRowPattern.FindAllString(n.RawXML, -1)
		capturingTitle := false
		for _, r := range rows {
			cells := skelCellPattern.FindAllString(r, -1)
			var vals []string
			for _, cell := range cells {
				vals = append(vals, strings.TrimSpace(skelExtractPlainText(cell)))
			}
			if len(vals) == 0 {
				continue
			}
			firstLabel := strings.Join(strings.Fields(vals[0]), "")
			if capturingTitle && firstLabel == "" && len(vals) >= 2 && vals[1] != "" {
				c.TitleLines = append(c.TitleLines, vals[1])
				continue
			}
			capturingTitle = false
			if (firstLabel == "题目" || firstLabel == "课题名称" || firstLabel == "论文题目") && len(vals) >= 2 {
				if vals[1] != "" {
					c.TitleLines = append(c.TitleLines, vals[1])
				}
				capturingTitle = true
				continue
			}
			for ci := 0; ci+1 < len(vals); ci += 2 {
				lbl := strings.Join(strings.Fields(vals[ci]), "")
				val := strings.TrimSpace(vals[ci+1])
				if lbl == "" || val == "" {
					continue
				}
				c.RawFields[lbl] = val
				switch {
				case strings.Contains(lbl, "学院"):
					c.College = val
				case strings.Contains(lbl, "专业"):
					c.Major = val
				case strings.Contains(lbl, "班级"):
					c.ClassName = val
				case lbl == "姓名" || strings.Contains(lbl, "学生姓名"):
					c.StudentName = val
				case strings.Contains(lbl, "学号"):
					c.StudentID = val
				case strings.Contains(lbl, "指导教师") || lbl == "导师":
					c.Advisor = val
				case strings.Contains(lbl, "职称"):
					c.AdvisorTitle = val
				}
			}
		}
	}
	c.FullTitle = strings.Join(c.TitleLines, "")
	if c.ClassName != "" {
		c.ExtraFieldsLost = append(c.ExtraFieldsLost, "班级")
	}
	// 根据模板要求的封面字段发出缺失提示
	required := []string{"职称"}
	if profile != nil && len(profile.RulePack.CoverRequiredFields) > 0 {
		required = profile.RulePack.CoverRequiredFields
	}
	for _, req := range required {
		if req == "职称" && c.AdvisorTitle == "" {
			skeleton.Warnings = append(skeleton.Warnings, SkeletonWarning{
				Kind:    "missing_cover_field",
				Index:   0,
				Field:   "职称",
				Message: "学生封面缺少模板要求的“职称”字段，已留空待人工补填",
			})
		}
	}
}

func isSkeletonH1(trimmed string) bool {
	ok, _ := matchSkeletonH1(trimmed)
	return ok
}

func matchSkeletonH1(trimmed string) (bool, string) {
	if trimmed == "" || len([]rune(trimmed)) > 48 || strings.ContainsAny(trimmed, "。！？；") {
		return false, ""
	}
	if skelCoverDatePattern.MatchString(trimmed) {
		return false, ""
	}
	m := skelH1Pattern.FindStringSubmatch(trimmed)
	if len(m) != 6 {
		return false, ""
	}
	if m[1] != "" {
		return true, m[1]
	}
	num := m[3]
	title := strings.TrimSpace(m[4] + m[5])
	if len(num) <= 2 && title != "" && !hasInitialDigitOrSign(title) &&
		!strings.HasPrefix(title, "年") && !strings.HasPrefix(title, "月") && !strings.HasPrefix(title, "日") &&
		!strings.HasPrefix(title, "例") && !strings.HasPrefix(title, "个") && !strings.HasPrefix(title, "倍") {
		return true, num
	}
	return false, ""
}

func classifySkeletonHeading(trimmed, state string, usesDecimal bool) (int, string) {
	if trimmed == "" || len([]rune(trimmed)) > 48 || strings.ContainsAny(trimmed, "。！？；") {
		return 0, ""
	}
	if skelCoverDatePattern.MatchString(trimmed) {
		return 0, ""
	}
	if usesDecimal && skelParenListPattern.MatchString(trimmed) {
		return 0, ""
	}
	// 无序号但带冒号结尾/分段观点的散文段落不是标题
	if state == "frontmatter" && !isSkeletonH1(trimmed) {
		return 0, ""
	}
	if m := skelH4Pattern.FindStringSubmatch(trimmed); len(m) == 3 {
		if !hasInitialDigitOrSign(m[2]) {
			return 4, m[1]
		}
	}
	if m := skelH3Pattern.FindStringSubmatch(trimmed); len(m) == 3 {
		if !hasInitialDigitOrSign(m[2]) {
			return 3, m[1]
		}
	}
	if m := skelH2Pattern.FindStringSubmatch(trimmed); len(m) == 3 {
		if !hasInitialDigitOrSign(m[2]) {
			return 2, m[1]
		}
	}
	if ok, num := matchSkeletonH1(trimmed); ok {
		return 1, num
	}
	return 0, ""
}

func hasInitialDigitOrSign(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	for _, r := range s {
		return (r >= '0' && r <= '9') || strings.ContainsRune("%％×+-=/.,，、", r)
	}
	return false
}

func detectContinuationTables(skeleton *DocumentSkeleton) {
	nodes := skeleton.Nodes
	for i := 0; i+3 < len(nodes); i++ {
		if nodes[i].Role != "table_caption" {
			continue
		}
		t1Idx := nextNonBlankSkeletonNode(nodes, i+1)
		if t1Idx < 0 || nodes[t1Idx].NodeType != "table" {
			continue
		}
		contIdx := nextNonBlankSkeletonNode(nodes, t1Idx+1)
		if contIdx < 0 || nodes[contIdx].NodeType != "paragraph" || !skelContTableCapPattern.MatchString(strings.TrimSpace(nodes[contIdx].Text)) {
			continue
		}
		t2Idx := nextNonBlankSkeletonNode(nodes, contIdx+1)
		if t2Idx < 0 || nodes[t2Idx].NodeType != "table" {
			continue
		}
		if tableFirstHeaderRowSignature(nodes[t1Idx].RawXML) == "" ||
			tableFirstHeaderRowSignature(nodes[t1Idx].RawXML) != tableFirstHeaderRowSignature(nodes[t2Idx].RawXML) {
			skeleton.Warnings = append(skeleton.Warnings, SkeletonWarning{
				Kind:    "continuation_table_mismatch",
				Index:   contIdx,
				Field:   nodes[i].NumberPrefix,
				Message: fmt.Sprintf("续表 [%d] 与主表 [%d] 表头或列数不完全一致，已保留分表待人工确认", t2Idx, t1Idx),
			})
			continue
		}
		nodes[t1Idx].Role = "split_continuation_table"
		nodes[contIdx].Role = "split_continuation_table"
		nodes[t2Idx].Role = "split_continuation_table"
		skeleton.ContinuationTables = append(skeleton.ContinuationTables, ContinuationTableGroup{
			CaptionIndex:     i,
			MainTableIndex:   t1Idx,
			ContinueCapIndex: contIdx,
			ContinueTblIndex: t2Idx,
			TableNumber:      nodes[i].NumberPrefix,
		})
	}
}

func nextNonBlankSkeletonNode(nodes []SkeletonNode, start int) int {
	for i := start; i < len(nodes); i++ {
		if nodes[i].Role != "wild_blank" {
			return i
		}
	}
	return -1
}

func tableFirstHeaderRowSignature(tableXML string) string {
	rows := skelRowPattern.FindAllString(tableXML, 1)
	if len(rows) == 0 {
		return ""
	}
	cells := skelCellPattern.FindAllString(rows[0], -1)
	if len(cells) == 0 {
		return ""
	}
	var parts []string
	for _, c := range cells {
		parts = append(parts, strings.Join(strings.Fields(skelExtractPlainText(c)), ""))
	}
	return fmt.Sprintf("%d:%s", len(cells), strings.Join(parts, "|"))
}

func detectMissingFigureCaptionWarnings(skeleton *DocumentSkeleton) {
	nodes := skeleton.Nodes
	for i, n := range nodes {
		if n.Role != "figure_canvas" {
			continue
		}
		hasCaption := false
		for j := i - 1; j >= 0 && j >= i-2; j-- {
			if nodes[j].Role == "wild_blank" {
				continue
			}
			if nodes[j].Role == "figure_caption" {
				hasCaption = true
			}
			break
		}
		if !hasCaption {
			for j := i + 1; j < len(nodes) && j <= i+2; j++ {
				if nodes[j].Role == "wild_blank" {
					continue
				}
				if nodes[j].Role == "figure_caption" {
					hasCaption = true
				}
				break
			}
		}
		if !hasCaption {
			skeleton.Warnings = append(skeleton.Warnings, SkeletonWarning{
				Kind:    "missing_figure_caption",
				Index:   n.Index,
				Message: fmt.Sprintf("第 [%d] 节点图形/流程图下方缺少图题注（未自动编造，请人工核查）", n.Index),
			})
		}
	}
}

func skelExtractPlainText(fragment string) string {
	cleaned := skelDelPattern.ReplaceAllString(fragment, "")
	var buf strings.Builder
	for _, m := range skelTextTagPattern.FindAllStringSubmatch(cleaned, -1) {
		if len(m) == 2 {
			buf.WriteString(html.UnescapeString(m[1]))
		}
	}
	for _, m := range skelMathTextPattern.FindAllStringSubmatch(cleaned, -1) {
		if len(m) == 2 {
			buf.WriteString(html.UnescapeString(m[1]))
		}
	}
	return buf.String()
}
