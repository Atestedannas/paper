package templateprofile

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// CalloutParsedRule 表示从模板内嵌浮动文本框/VML 批注/审阅批注中解析出的显式格式要求。
type CalloutParsedRule struct {
	RawText                 string `json:"raw_text"`
	FontEastAsia            string `json:"font_east_asia,omitempty"`
	FontASCII               string `json:"font_ascii,omitempty"`
	FontSizeHalfPt          string `json:"font_size_half_pt,omitempty"`
	Bold                    bool   `json:"bold,omitempty"`
	BoldSet                 bool   `json:"bold_set,omitempty"`
	Alignment               string `json:"alignment,omitempty"`
	FirstLineChars          string `json:"first_line_chars,omitempty"`
	LeftChars               string `json:"left_chars,omitempty"`
	HangingChars            string `json:"hanging_chars,omitempty"`
	RightIndentStepChars    string `json:"right_indent_step_chars,omitempty"`
	Line                    string `json:"line,omitempty"`
	LineRule                string `json:"line_rule,omitempty"`
	BeforeLines             string `json:"before_lines,omitempty"`
	AfterLines              string `json:"after_lines,omitempty"`
	BlankLineHint           bool   `json:"blank_line_hint,omitempty"`
	TwoCharCenterTitleSpace bool   `json:"two_char_center_title_space,omitempty"`
	HeadingNumberSpaceOne   bool   `json:"heading_number_space_one,omitempty"`
	FigureCaptionPosition   string `json:"figure_caption_position,omitempty"`
	TableCaptionPosition    string `json:"table_caption_position,omitempty"`
}

// TemplateAnnotationClause 表示单个批注气泡拆分后的单主语规范条款。
type TemplateAnnotationClause struct {
	TargetRole string            `json:"target_role"`
	ClauseText string            `json:"clause_text"`
	Parsed     CalloutParsedRule `json:"parsed"`
}

// TemplateAnnotation 表示模板中识别到的一条标注（浮动标注形状、VML文本框或 Word 审阅批注）。
type TemplateAnnotation struct {
	SourceType     string                     `json:"source_type"`
	ParagraphIndex int                        `json:"paragraph_index"`
	HostText       string                     `json:"host_text,omitempty"`
	RawText        string                     `json:"raw_text"`
	Clauses        []TemplateAnnotationClause `json:"clauses,omitempty"`
}

// CalloutRoleBinding 记录某条浮动批注框与其锚定宿主段落角色的绑定关系。
type CalloutRoleBinding struct {
	Role           string
	ParagraphIndex int
	HostText       string
	CalloutText    string
	Parsed         CalloutParsedRule
	InTable        bool
}

type calloutParaObservation struct {
	idx      int
	host     string
	role     string
	callouts []string
	inTable  bool
}

type outerParagraphSpan struct {
	raw     string
	inTable bool
}

var (
	calloutPtSizePattern    = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(?:磅|pt)\b`)
	calloutFixedLinePattern = regexp.MustCompile(`固定值\s*(\d+(?:\.\d+)?)\s*磅`)
	calloutMultiLinePattern = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*倍行间?距`)
	calloutIndentPattern    = regexp.MustCompile(`首行缩进\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
	calloutHangingPattern   = regexp.MustCompile(`悬挂缩进\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
	calloutStepIndentPat    = regexp.MustCompile(`依次(?:向?右|左)?缩进\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
	calloutLeftIndentPat    = regexp.MustCompile(`(?:向?右缩进|左缩进)\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
	numberedRefEntryPattern = regexp.MustCompile(`^\[\d+\]\s*[^\[\]]+\[[JMDCNRSEBP](?:/[A-Z]+)?\]`)
	coverDateHostPattern    = regexp.MustCompile(`^\s*(?:(?:19|20)[0-9Xx]{2}|[Xx]{4})\s*年(?:\s*[0-9Xx]{0,2}\s*月)?(?:\s*[0-9Xx]{0,2}\s*日)?\s*$`)
)

var chineseSizeToHalfPt = []struct {
	name   string
	halfPt string
}{
	{"小初", "72"},
	{"小0", "72"},
	{"初号", "84"},
	{"小一", "48"},
	{"小1", "48"},
	{"一号", "52"},
	{"1号", "52"},
	{"小二", "36"},
	{"小2", "36"},
	{"二号", "44"},
	{"2号", "44"},
	{"小三", "30"},
	{"小3", "30"},
	{"三号", "32"},
	{"3号", "32"},
	{"小四", "24"},
	{"小4", "24"},
	{"四号", "28"},
	{"4号", "28"},
	{"小五", "18"},
	{"小5", "18"},
	{"五号", "21"},
	{"5号", "21"},
	{"小六", "13"},
	{"小6", "13"},
	{"六号", "15"},
	{"6号", "15"},
}

var calloutInstructionKeywords = []string{
	"宋体", "黑体", "楷体", "仿宋", "仿宋_GB2312", "楷体_GB2312", "雅黑", "Times New Roman", "TimesNewRoman", "Arial",
	"初号", "小初", "一号", "小一", "小1", "1号", "二号", "小二", "小2", "2号", "三号", "小三", "小3", "3号", "四号", "小四", "小4", "4号", "五号", "小五", "小5", "5号", "小六", "小6", "6号",
	"居中", "居左", "居右", "左对齐", "右对齐", "两端对齐", "首行缩进", "顶格", "加粗", "加黑", "粗体",
	"空一行", "行距", "固定值", "间隔两字符", "间隔一字符", "空一个字符",
	"下划线", "罗马字母", "阿拉伯数字", "依次右缩进", "依次缩进", "页眉为一级标题", "逐章单独编序", "横线取消", "只有一行",
	"不要调整", "直接填写", "根据实际情况", "填写全称", "选题题目", "用时请删除", "只填写", "初稿不写", "段前", "段后", "单倍行距", "删除另一个",
}

// ExtractParagraphHostAndCallouts 从单个 <w:p> XML 中分离宿主段落纯文本与内嵌浮动文本框批注（自动跳过 mc:Fallback 重复副本）。
func ExtractParagraphHostAndCallouts(paraXML string) (string, []string) {
	if strings.TrimSpace(paraXML) == "" {
		return "", nil
	}
	decoder := xml.NewDecoder(strings.NewReader("<root>" + paraXML + "</root>"))
	var (
		hostBuf       strings.Builder
		textboxBuf    strings.Builder
		fallbackDepth int
		textboxDepth  int
		ignoreDepth   int
		inCharText    bool
		callouts      []string
		seenCallouts  = map[string]bool{}
	)

	flushTextbox := func() {
		txt := strings.TrimSpace(strings.Join(strings.Fields(textboxBuf.String()), " "))
		textboxBuf.Reset()
		if txt != "" && !seenCallouts[txt] {
			seenCallouts[txt] = true
			callouts = append(callouts, txt)
		}
	}

	for {
		tok, err := decoder.Token()
		if err != nil {
			break
		}
		switch el := tok.(type) {
		case xml.StartElement:
			local := el.Name.Local
			if local == "Fallback" {
				fallbackDepth++
				continue
			}
			if fallbackDepth > 0 {
				continue
			}
			if local == "txbxContent" || local == "textbox" {
				if textboxDepth == 0 {
					textboxBuf.Reset()
				}
				textboxDepth++
				continue
			}
			if local == "instrText" || local == "delText" {
				ignoreDepth++
				continue
			}
			if local == "tab" && ignoreDepth == 0 {
				if textboxDepth > 0 {
					textboxBuf.WriteByte(' ')
				} else {
					hostBuf.WriteByte(' ')
				}
			}
			if local == "t" && ignoreDepth == 0 {
				inCharText = true
			}
		case xml.EndElement:
			local := el.Name.Local
			if local == "Fallback" && fallbackDepth > 0 {
				fallbackDepth--
				continue
			}
			if fallbackDepth > 0 {
				continue
			}
			if (local == "txbxContent" || local == "textbox") && textboxDepth > 0 {
				textboxDepth--
				if textboxDepth == 0 {
					flushTextbox()
				}
				continue
			}
			if (local == "instrText" || local == "delText") && ignoreDepth > 0 {
				ignoreDepth--
				continue
			}
			if local == "t" {
				inCharText = false
			}
			if local == "p" && textboxDepth > 0 {
				textboxBuf.WriteByte(' ')
			}
		case xml.CharData:
			if fallbackDepth > 0 || ignoreDepth > 0 || !inCharText {
				continue
			}
			if textboxDepth > 0 {
				textboxBuf.Write(el)
			} else {
				hostBuf.Write(el)
			}
		}
	}
	return strings.TrimSpace(hostBuf.String()), callouts
}

// IsInstructionCalloutText 判断文本框内容是否为教学/排版批注（而非论文真实业务图注或流程图节点）。
func IsInstructionCalloutText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len([]rune(trimmed)) > 160 {
		return false
	}
	hits := 0
	lower := strings.ToLower(trimmed)
	for _, kw := range calloutInstructionKeywords {
		if strings.Contains(lower, strings.ToLower(kw)) {
			hits++
		}
	}
	if hits >= 2 {
		return true
	}
	if hits == 1 && len([]rune(trimmed)) <= 28 {
		return true
	}
	return false
}

// StripInstructionCalloutsFromXML 使用深度平衡的 XML 扫描，从 document.xml 或 header/footer.xml 中安全移除
// 仅用于排版教学说明的浮动文本框（mc:AlternateContent / w:drawing / w:pict），100% 保留普通嵌入图片、校徽与非批注流程图。
func StripInstructionCalloutsFromXML(rawXML string) (string, int) {
	if strings.TrimSpace(rawXML) == "" || (!strings.Contains(rawXML, "txbxContent") && !strings.Contains(rawXML, "textbox")) {
		return rawXML, 0
	}
	decoder := xml.NewDecoder(strings.NewReader(rawXML))
	type candidateSpan struct {
		start int
		end   int
	}
	var (
		depth       int
		candStart   = -1
		candDepth   = -1
		candTag     string
		removeSpans []candidateSpan
	)
	isContainerTag := func(local string) bool {
		return local == "AlternateContent" || local == "drawing" || local == "pict"
	}
	shouldRemove := func(fragment string) bool {
		if !strings.Contains(fragment, "txbxContent") && !strings.Contains(fragment, "textbox") {
			return false
		}
		_, callouts := ExtractParagraphHostAndCallouts("<w:p>" + fragment + "</w:p>")
		if len(callouts) == 0 {
			return false
		}
		for _, c := range callouts {
			if !IsInstructionCalloutText(c) {
				return false
			}
		}
		return true
	}

	for {
		offsetBefore := int(decoder.InputOffset())
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// 若遇到非标准片段，不破坏原 XML
			return rawXML, 0
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if candStart < 0 && isContainerTag(el.Name.Local) {
				candStart = offsetBefore
				candDepth = depth
				candTag = el.Name.Local
			}
		case xml.EndElement:
			if candStart >= 0 && depth == candDepth && el.Name.Local == candTag {
				offsetAfter := int(decoder.InputOffset())
				fragment := rawXML[candStart:offsetAfter]
				if shouldRemove(fragment) {
					removeSpans = append(removeSpans, candidateSpan{start: candStart, end: offsetAfter})
				}
				candStart, candDepth, candTag = -1, -1, ""
			}
			depth--
		}
	}

	if len(removeSpans) == 0 {
		return rawXML, 0
	}
	var out strings.Builder
	out.Grow(len(rawXML))
	cursor := 0
	for _, sp := range removeSpans {
		if sp.start > cursor {
			out.WriteString(rawXML[cursor:sp.start])
		}
		cursor = sp.end
	}
	if cursor < len(rawXML) {
		out.WriteString(rawXML[cursor:])
	}
	return out.String(), len(removeSpans)
}

// ParseCalloutFormatRule 从批注文本中解析确定性的 OOXML 格式参数与排版特征。
func ParseCalloutFormatRule(text string) CalloutParsedRule {
	rule := CalloutParsedRule{RawText: strings.TrimSpace(text)}
	if rule.RawText == "" {
		return rule
	}
	compact := strings.ReplaceAll(rule.RawText, " ", "")
	lower := strings.ToLower(compact)

	switch {
	case strings.Contains(compact, "华文中宋"):
		rule.FontEastAsia = "华文中宋"
	case strings.Contains(compact, "微软雅黑") || strings.Contains(compact, "雅黑"):
		rule.FontEastAsia = "微软雅黑"
	case strings.Contains(compact, "仿宋_gb2312") || strings.Contains(compact, "仿宋_GB2312"):
		rule.FontEastAsia = "仿宋_GB2312"
	case strings.Contains(compact, "楷体_gb2312") || strings.Contains(compact, "楷体_GB2312"):
		rule.FontEastAsia = "楷体_GB2312"
	case strings.Contains(compact, "仿宋"):
		rule.FontEastAsia = "仿宋"
	case strings.Contains(compact, "楷体"):
		rule.FontEastAsia = "楷体"
	case strings.Contains(compact, "黑体"):
		rule.FontEastAsia = "黑体"
	case strings.Contains(compact, "宋体"):
		rule.FontEastAsia = "宋体"
	}

	switch {
	case strings.Contains(lower, "timesnewroman"):
		rule.FontASCII = "Times New Roman"
	case strings.Contains(lower, "arial"):
		rule.FontASCII = "Arial"
	case strings.Contains(lower, "calibri"):
		rule.FontASCII = "Calibri"
	}

	for _, item := range chineseSizeToHalfPt {
		keyNoHao := strings.TrimSuffix(item.name, "号")
		if strings.Contains(compact, item.name) || (len([]rune(keyNoHao)) >= 2 && strings.Contains(compact, keyNoHao)) {
			rule.FontSizeHalfPt = item.halfPt
			break
		}
	}
	if rule.FontSizeHalfPt == "" {
		if m := calloutPtSizePattern.FindStringSubmatch(rule.RawText); len(m) == 2 {
			if pt, err := strconv.ParseFloat(m[1], 64); err == nil && pt >= 5 && pt <= 72 {
				rule.FontSizeHalfPt = strconv.Itoa(int(pt*2 + 0.5))
			}
		}
	}

	if strings.Contains(compact, "不加粗") || strings.Contains(compact, "非加粗") || strings.Contains(compact, "不加黑") || strings.Contains(compact, "非加黑") {
		rule.Bold = false
		rule.BoldSet = true
	} else if strings.Contains(compact, "加粗") || strings.Contains(compact, "粗体") || strings.Contains(compact, "加黑") {
		rule.Bold = true
		rule.BoldSet = true
	}

	switch {
	case strings.Contains(compact, "居中"):
		rule.Alignment = "center"
	case strings.Contains(compact, "两端对齐"):
		rule.Alignment = "both"
	case strings.Contains(compact, "右对齐") || strings.Contains(compact, "居右"):
		rule.Alignment = "right"
	case strings.Contains(compact, "左对齐") || strings.Contains(compact, "居左"):
		rule.Alignment = "left"
	}

	if strings.Contains(compact, "顶格不缩进") || strings.Contains(compact, "顶格") || strings.Contains(compact, "无缩进") {
		rule.FirstLineChars = "0"
	} else if m := calloutIndentPattern.FindStringSubmatch(compact); len(m) == 2 {
		if n := chineseDigitToInt(m[1]); n > 0 {
			rule.FirstLineChars = strconv.Itoa(n * 100)
		}
	}
	if m := calloutHangingPattern.FindStringSubmatch(compact); len(m) == 2 {
		if n := chineseDigitToInt(m[1]); n > 0 {
			rule.HangingChars = strconv.Itoa(n * 100)
		}
	}
	if m := calloutStepIndentPat.FindStringSubmatch(compact); len(m) == 2 {
		if n := chineseDigitToInt(m[1]); n > 0 {
			rule.RightIndentStepChars = strconv.Itoa(n * 100)
		}
	} else if m := calloutLeftIndentPat.FindStringSubmatch(compact); len(m) == 2 {
		if n := chineseDigitToInt(m[1]); n > 0 {
			rule.LeftChars = strconv.Itoa(n * 100)
		}
	}

	if m := calloutFixedLinePattern.FindStringSubmatch(compact); len(m) == 2 {
		if pt, err := strconv.ParseFloat(m[1], 64); err == nil && pt >= 8 && pt <= 60 {
			rule.Line = strconv.Itoa(int(pt*20 + 0.5))
			rule.LineRule = "exact"
		}
	} else if strings.Contains(compact, "单倍行距") {
		rule.Line = "240"
		rule.LineRule = "auto"
	} else if m := calloutMultiLinePattern.FindStringSubmatch(compact); len(m) == 2 {
		if mult, err := strconv.ParseFloat(m[1], 64); err == nil && mult >= 1.0 && mult <= 3.0 {
			rule.Line = strconv.Itoa(int(mult*240 + 0.5))
			rule.LineRule = "auto"
		}
	}

	if m := regexp.MustCompile(`段前\s*([一二三四两1-9])\s*行`).FindStringSubmatch(compact); len(m) == 2 {
		if n := chineseDigitToInt(m[1]); n > 0 {
			rule.BeforeLines = strconv.Itoa(n * 100)
		}
	}
	if m := regexp.MustCompile(`段后\s*([一二三四两1-9])\s*行`).FindStringSubmatch(compact); len(m) == 2 {
		if n := chineseDigitToInt(m[1]); n > 0 {
			rule.AfterLines = strconv.Itoa(n * 100)
		}
	}
	if strings.Contains(compact, "不设置段前段后") || strings.Contains(compact, "无段前段后") {
		rule.BeforeLines = "0"
		rule.AfterLines = "0"
	}
	if strings.Contains(compact, "空一行") {
		rule.BlankLineHint = true
	}
	if strings.Contains(compact, "中间间隔两字符") || strings.Contains(compact, "中间空两格") || strings.Contains(compact, "中间空两字符") {
		rule.TwoCharCenterTitleSpace = true
	}
	if strings.Contains(compact, "序号与文字间隔一字符") || strings.Contains(compact, "序号后空一个") || strings.Contains(compact, "间空一个字符") || strings.Contains(compact, "间隔一字符") {
		rule.HeadingNumberSpaceOne = true
	}
	if strings.Contains(compact, "表题在上") || strings.Contains(compact, "置于表格上方") {
		rule.TableCaptionPosition = "above"
	} else if strings.Contains(compact, "表题在下") || strings.Contains(compact, "置于表格下方") {
		rule.TableCaptionPosition = "below"
	}
	if strings.Contains(compact, "图题在下") || strings.Contains(compact, "置于图下方") {
		rule.FigureCaptionPosition = "below"
	} else if strings.Contains(compact, "图题在上") || strings.Contains(compact, "置于图上方") {
		rule.FigureCaptionPosition = "above"
	}
	return rule
}

func chineseDigitToInt(tok string) int {
	switch tok {
	case "一", "1":
		return 1
	case "二", "两", "2":
		return 2
	case "三", "3":
		return 3
	case "四", "4":
		return 4
	default:
		v, _ := strconv.Atoi(tok)
		return v
	}
}

var (
	exemplarTableCaptionLinePattern  = regexp.MustCompile(`^(?:示例[：:]\s*)?(?:续)?表\s*\d+(?:[-.．]\s*\d+)?(?:\s+\S.*|\S.*|$)`)
	exemplarFigureCaptionLinePattern = regexp.MustCompile(`^(?:示例[：:]\s*)?图\s*\d+(?:[-.．]\s*\d+)?(?:\s+\S.*|\S.*|$)`)
	exemplarSciH4Pattern             = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+\s*\S`)
	exemplarSciH3Pattern             = regexp.MustCompile(`^\d+\.\d+\.\d+(?:\s*\S|$)`)
	exemplarSciH2Pattern             = regexp.MustCompile(`^\d+\.\d+(?:\s*\S|$)`)
	exemplarSciH1Pattern             = regexp.MustCompile(`^(?:第\s*[0-9一二三四五六七八九十]+\s*章|\d+\s+\S)`)
	exemplarArtsH1Pattern            = regexp.MustCompile(`^[一二三四五六七八九十]+[\s、．.]+\S`)
	exemplarArtsH2Pattern            = regexp.MustCompile(`^[（(][一二三四五六七八九十]+[）)]\s*\S`)
	exemplarArtsH3Pattern            = regexp.MustCompile(`^\d+[.．、]\s*[^\d\s]`)
	exemplarArtsH4Pattern            = regexp.MustCompile(`^[（(]\d+[）)]\s*\S`)
)

// stripTOCLeaderSuffix 去除目录点线/省略号及后续页码，统一支持……、...、．．．、…。
func stripTOCLeaderSuffix(trimmed string) string {
	clean := trimmed
	for _, sep := range []string{"……", "...", "．．．", "…"} {
		if idx := strings.Index(clean, sep); idx >= 0 {
			clean = clean[:idx]
		}
	}
	return strings.TrimSpace(clean)
}

func inferExemplarHeadingLevel(trimmed string) int {
	clean := stripTOCLeaderSuffix(trimmed)
	switch {
	case exemplarSciH4Pattern.MatchString(clean):
		return 4
	case exemplarSciH3Pattern.MatchString(clean):
		return 3
	case exemplarSciH2Pattern.MatchString(clean):
		return 2
	case exemplarSciH1Pattern.MatchString(clean):
		return 1
	case exemplarArtsH1Pattern.MatchString(clean):
		return 1
	case exemplarArtsH2Pattern.MatchString(clean):
		return 2
	case exemplarArtsH4Pattern.MatchString(clean):
		return 4
	case exemplarArtsH3Pattern.MatchString(clean):
		return 3
	default:
		return 0
	}
}

func inferExemplarHostRole(hostText string, inTable, inTOC, inRefs, inThanks, inAbstractCN, inAbstractEN bool) string {
	trimmed := strings.TrimSpace(hostText)
	if trimmed == "" || trimmed == "……" || trimmed == "..." {
		return ""
	}
	if _, hostWithoutNote, _ := splitInlineInstructionNote(trimmed); hostWithoutNote != "" {
		trimmed = strings.TrimSpace(hostWithoutNote)
	}
	if inTable {
		if looksLikeCoverInfoTableCell(trimmed) {
			return "cover_field"
		}
		return "table_body"
	}
	compact := strings.Join(strings.Fields(trimmed), "")
	lowerCompact := strings.ToLower(compact)

	switch {
	case compact == "摘要" || compact == "中文摘要":
		return "abstract_cn"
	case lowerCompact == "abstract":
		return "abstract_en"
	case strings.HasPrefix(compact, "关键词：") || strings.HasPrefix(compact, "关键词:"):
		return "keywords_cn"
	case strings.HasPrefix(lowerCompact, "keywords:") || strings.HasPrefix(lowerCompact, "keywords：") || strings.HasPrefix(lowerCompact, "keyword:"):
		return "keywords_en"
	case compact == "目录" || compact == "目次":
		return "toc_title"
	case compact == "参考文献" || compact == "主要参考文献":
		return "references_title"
	case compact == "致谢" || compact == "谢辞":
		return "acknowledgements_title"
	}

	if inTOC && (strings.Contains(trimmed, "……") || strings.Contains(trimmed, "...")) {
		switch inferExemplarHeadingLevel(trimmed) {
		case 1:
			return "toc_1"
		case 2:
			return "toc_2"
		case 3:
			return "toc_3"
		default:
			if strings.HasPrefix(compact, "参考文献") || strings.HasPrefix(compact, "致谢") || strings.HasPrefix(compact, "附录") {
				return "toc_1"
			}
		}
	}

	if isExemplarCaptionText(trimmed, true) {
		return "table_caption"
	}
	if isExemplarCaptionText(trimmed, false) {
		return "figure_caption"
	}
	if (inRefs && strings.HasPrefix(trimmed, "[")) || numberedRefEntryPattern.MatchString(trimmed) {
		return "references"
	}
	if inThanks {
		return "acknowledgements"
	}
	if inAbstractCN {
		return "abstract_body"
	}
	if inAbstractEN {
		return "abstract_en_body"
	}

	if lvl := inferExemplarHeadingLevel(trimmed); lvl >= 1 && lvl <= 4 && len([]rune(trimmed)) <= 48 && !strings.HasSuffix(trimmed, "。") {
		return fmt.Sprintf("heading_%d", lvl)
	}
	if !inTable && coverDateHostPattern.MatchString(trimmed) {
		return "cover_date"
	}
	if len([]rune(compact)) <= 32 && !strings.HasSuffix(compact, "。") && isFrontCoverFieldText(compact, trimmed) {
		return "cover_field"
	}
	if isDeclarationFrontmatterText(compact) {
		return ""
	}
	if len([]rune(compact)) >= 20 {
		return "body"
	}
	return ""
}

func isFrontCoverFieldText(compact, trimmed string) bool {
	if looksLikeCoverInfoTableCell(trimmed) {
		return true
	}
	for _, prefix := range []string{
		"完成日期：", "完成日期:", "提交日期：", "提交日期:", "答辩日期：", "答辩日期:",
		"学生姓名：", "学生姓名:", "指导教师：", "指导教师:", "年级：", "年级:",
		"学号：", "学号:", "学院：", "学院:", "专业：", "专业:",
	} {
		if strings.HasPrefix(compact, prefix) {
			return true
		}
	}
	return false
}

func isDeclarationFrontmatterText(compact string) bool {
	for _, kw := range []string{
		"原创性声明", "本人所提交的学位论文", "本人郑重声明", "本人以信誉声明", "授权学校",
	} {
		if strings.Contains(compact, kw) {
			return true
		}
	}
	return false
}

// collectOuterParagraphRawXMLs 提取所有非文本框内部的原始 <w:p> XML，其段落索引与 collectParagraphs 完全对齐。
func collectOuterParagraphRawXMLs(documentXML string) []outerParagraphSpan {
	decoder := xml.NewDecoder(strings.NewReader(documentXML))
	var (
		spans          []outerParagraphSpan
		depth          int
		tableDepth     int
		textBoxDepth   int
		paragraphStart = -1
		paragraphDepth = -1
	)
	for {
		offsetBefore := int(decoder.InputOffset())
		tok, err := decoder.Token()
		if err == io.EOF {
			return spans
		}
		if err != nil {
			return spans
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if el.Name.Local == "tbl" && textBoxDepth == 0 {
				tableDepth++
			}
			if el.Name.Local == "txbxContent" {
				textBoxDepth++
			}
			if el.Name.Local == "p" && paragraphStart < 0 && textBoxDepth == 0 {
				paragraphStart = offsetBefore
				paragraphDepth = depth
			}
		case xml.EndElement:
			if el.Name.Local == "tbl" && textBoxDepth == 0 && tableDepth > 0 {
				tableDepth--
			}
			if el.Name.Local == "txbxContent" && textBoxDepth > 0 {
				textBoxDepth--
				depth--
				continue
			}
			if el.Name.Local == "p" && paragraphStart >= 0 && depth == paragraphDepth {
				offsetAfter := int(decoder.InputOffset())
				spans = append(spans, outerParagraphSpan{
					raw:     documentXML[paragraphStart:offsetAfter],
					inTable: tableDepth > 0,
				})
				paragraphStart, paragraphDepth = -1, -1
			}
			depth--
		}
	}
}

// ExtractCalloutRoleBindings 在指定范本范围内提取所有浮动批注框并绑定到其指向的宿主角色。
func ExtractCalloutRoleBindings(documentXML string, scope *TemplateScope, targetSample string) []CalloutRoleBinding {
	return ExtractCalloutAndCommentRoleBindings(documentXML, "", scope, targetSample)
}

// ExtractCalloutAndCommentRoleBindings 在指定范本范围内统一提取浮动标注气泡（DrawingML/VML）与 Word 审阅批注（comments.xml），
// 并经多主语拆分与宿主推断绑定到语义角色，供规则应用与双源交叉校验共用。
func ExtractCalloutAndCommentRoleBindings(documentXML, commentsXML string, scope *TemplateScope, targetSample string) []CalloutRoleBinding {
	rawParas := collectOuterParagraphRawXMLs(documentXML)
	if len(rawParas) == 0 {
		return nil
	}
	startIdx, endIdx := resolveSampleParagraphBoundsWithGuide(rawParas, scope, targetSample)

	var commentsByID map[string]string
	var commentRefPat *regexp.Regexp
	seenCommentIDs := map[string]bool{}
	if strings.TrimSpace(commentsXML) != "" {
		commentsByID = extractWordCommentsTextByID(commentsXML)
		commentRefPat = regexp.MustCompile(`<w:commentReference\b[^>]*\bw:id="([^"]+)"`)
	}

	obs := make([]calloutParaObservation, 0, endIdx-startIdx)
	commentTexts := map[string]bool{}
	var inTOC, inRefs, inThanks, inAbsCN, inAbsEN, enteredPostCover bool

	for i := startIdx; i < endIdx && i < len(rawParas); i++ {
		host, callouts := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		if len(commentsByID) > 0 {
			for _, m := range commentRefPat.FindAllStringSubmatch(rawParas[i].raw, -1) {
				cid := m[1]
				if seenCommentIDs[cid] {
					continue
				}
				seenCommentIDs[cid] = true
				if ctxt := strings.TrimSpace(commentsByID[cid]); ctxt != "" {
					callouts = append(callouts, ctxt)
					commentTexts[ctxt] = true
				}
			}
		}
		if !rawParas[i].inTable {
			effectiveHost := strings.TrimSpace(host)
			if _, hostWithoutNote, _ := splitInlineInstructionNote(effectiveHost); hostWithoutNote != "" {
				effectiveHost = strings.TrimSpace(hostWithoutNote)
			}
			compact := strings.Join(strings.Fields(effectiveHost), "")
			lower := strings.ToLower(compact)
			switch {
			case compact == "摘要" || compact == "中文摘要":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, enteredPostCover = true, false, false, false, false, true
			case lower == "abstract":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, enteredPostCover = false, true, false, false, false, true
			case compact == "目录" || compact == "目次":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, enteredPostCover = false, false, true, false, false, true
			case compact == "参考文献" || compact == "主要参考文献":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, enteredPostCover = false, false, false, true, false, true
			case compact == "致谢" || compact == "谢辞":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, enteredPostCover = false, false, false, false, true, true
			case inferExemplarHeadingLevel(effectiveHost) == 1 && !strings.Contains(effectiveHost, "……"):
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks, enteredPostCover = false, false, false, false, false, true
			}
			role := inferExemplarHostRole(effectiveHost, false, inTOC, inRefs, inThanks, inAbsCN, inAbsEN)
			if !enteredPostCover && role == "body" {
				role = ""
			}
			if strings.HasPrefix(compact, "关键词") || strings.HasPrefix(lower, "keywords") {
				inAbsCN, inAbsEN = false, false
			}
			obs = append(obs, calloutParaObservation{
				idx:      i,
				host:     host,
				role:     role,
				callouts: callouts,
				inTable:  false,
			})
		} else {
			role := "cover_field"
			if enteredPostCover {
				role = inferExemplarHostRole(host, true, inTOC, inRefs, inThanks, inAbsCN, inAbsEN)
			}
			obs = append(obs, calloutParaObservation{
				idx:      i,
				host:     host,
				role:     role,
				callouts: callouts,
				inTable:  true,
			})
		}
	}

	var bindings []CalloutRoleBinding
	for pos, item := range obs {
		if len(item.callouts) == 0 {
			continue
		}
		for _, c := range item.callouts {
			parsedWhole := ParseCalloutFormatRule(c)
			if !IsInstructionCalloutText(c) && !(commentTexts[c] && hasAnyParsedCalloutRule(parsedWhole)) {
				continue
			}
			clauses := SplitMultiSubjectCalloutClauses(c)
			if len(clauses) > 0 {
				usedExplicitSubject := false
				for _, cl := range clauses {
					if cl.TargetRole == "" {
						continue
					}
					if commentTexts[c] && !hasAnyParsedCalloutRule(cl.Parsed) {
						continue
					}
					usedExplicitSubject = true
					bindings = append(bindings, CalloutRoleBinding{
						Role:           cl.TargetRole,
						ParagraphIndex: item.idx,
						HostText:       item.host,
						CalloutText:    cl.ClauseText,
						Parsed:         cl.Parsed,
						InTable:        item.inTable,
					})
				}
				if usedExplicitSubject {
					continue
				}
			}
			parsed := parsedWhole
			role := item.role
			hostText := item.host
			if role == "" {
				role, hostText = resolveAdjacentCalloutTargetRole(c, obs, pos)
			}
			if role == "" {
				if parsed.TableCaptionPosition != "" {
					role = "table_caption"
				} else if parsed.FigureCaptionPosition != "" {
					role = "figure_caption"
				}
			}
			if overrideRole, blockBody := calloutMentionsNonBodySubject(c); blockBody {
				if role == "" || role == "body" || (overrideRole == "cover_date" && role == "cover_field") {
					if overrideRole != "" {
						role = overrideRole
					} else {
						continue
					}
				}
			}
			if role == "" {
				continue
			}
			bindings = append(bindings, CalloutRoleBinding{
				Role:           role,
				ParagraphIndex: item.idx,
				HostText:       hostText,
				CalloutText:    c,
				Parsed:         parsed,
				InTable:        item.inTable,
			})
		}
	}
	return bindings
}

func hasAnyParsedCalloutRule(r CalloutParsedRule) bool {
	return r.FontEastAsia != "" || r.FontASCII != "" || r.FontSizeHalfPt != "" || r.BoldSet ||
		r.Alignment != "" || r.FirstLineChars != "" || r.LeftChars != "" || r.HangingChars != "" ||
		r.RightIndentStepChars != "" || (r.Line != "" && r.LineRule != "") ||
		r.BeforeLines != "" || r.AfterLines != "" || r.BlankLineHint ||
		r.TwoCharCenterTitleSpace || r.HeadingNumberSpaceOne ||
		r.FigureCaptionPosition != "" || r.TableCaptionPosition != ""
}

var calloutDeletionHintPattern = regexp.MustCompile(`[（(]\s*(?:正文删除此框|正文删除|用时请删除此注|用时请删除|打印时删除此框|成稿时删除)\s*[）)]`)

func stripCalloutDeletionHints(text string) string {
	return strings.TrimSpace(calloutDeletionHintPattern.ReplaceAllString(text, ""))
}

func calloutMentionsNonBodySubject(text string) (overrideRole string, blockBody bool) {
	compact := strings.Join(strings.Fields(stripCalloutDeletionHints(text)), "")
	lower := strings.ToLower(compact)
	switch {
	case strings.Contains(compact, "表注") || strings.Contains(compact, "表格注"):
		return "table_note", true
	case strings.Contains(compact, "图注") || strings.Contains(compact, "图片注"):
		return "figure_note", true
	case strings.Contains(compact, "脚注"):
		return "footnote", true
	case strings.Contains(compact, `英文“摘要”`) || strings.Contains(compact, `英文"摘要"`) || strings.Contains(compact, "英文摘要") || strings.Contains(lower, "abstract”") || strings.Contains(lower, `abstract"`):
		return "abstract_en_body", true
	case strings.Contains(compact, "英文标题") || strings.Contains(compact, "英文题目") || strings.Contains(compact, "英文论文题目"):
		return "title_en", true
	case strings.Contains(compact, "中文标题") || strings.Contains(compact, "中文题目"):
		return "title", true
	case strings.Contains(compact, "一、二级标题") || strings.Contains(compact, "一二级标题") || strings.Contains(compact, "一级、二级标题") ||
		strings.Contains(compact, "各级标题") || strings.Contains(compact, "章标题") || strings.Contains(compact, "节标题") || strings.Contains(compact, "标题均"):
		return "heading_1", true
	case strings.Contains(compact, "只填写年份和月份") || strings.Contains(compact, "填写年份和月份") ||
		strings.Contains(compact, "答辩的月份") || strings.Contains(compact, "封面日期") || strings.Contains(compact, "落款日期") ||
		(strings.Contains(compact, "年月") && (strings.Contains(compact, "初稿不写") || strings.Contains(compact, "答辩") || strings.Contains(compact, "封面"))):
		return "cover_date", true
	case strings.Contains(compact, "姓名用") || strings.Contains(compact, "作者姓名") || strings.Contains(compact, "指导教师") ||
		strings.Contains(compact, "学号") || strings.Contains(compact, "学院名称") || strings.Contains(compact, "专业名称"):
		return "cover_field", true
	case strings.Contains(compact, "表题") || strings.Contains(compact, "表标题") || strings.Contains(compact, "表头"):
		return "table_caption", true
	case strings.Contains(compact, "图题") || strings.Contains(compact, "图标题") || strings.Contains(compact, "图号和图名"):
		return "figure_caption", true
	}
	for _, kw := range []string{"表格", "参考文献", "封面", "页眉", "页脚", "页码", "页眉页脚", "关键词", "注释", "题注", "摘要页", "目录", "目次", "公式", "致谢", "谢辞", "附录"} {
		if strings.Contains(compact, kw) {
			return "", true
		}
	}
	return "", false
}

var annotationClauseMarkerPattern = regexp.MustCompile(`(?:[“"]?(?:正标题|副标题|英文标题|英文题目|英文论文题目|中文标题|中文题目|摘要内容|“?摘要[：:]?”?|关键词内容|“?关键词[：:]?”?|英文摘要内容|英文[“"]?摘要[”"]?|“?Abstract[：:]?”?|“?Key\s*words[：:]?”?|“?目录”二字|目录内容|一、二级标题|一二级标题|一级、二级标题|各级标题|章标题|节标题|一级标题|二级标题|三级标题|四级标题|表标题|图标题|图题|图注|图片注|表注|表格注|脚注|表头及内容|表格内容|注释标题|参考文献标题|参考文献内容|文献顶格|致谢标题|致谢内容|附录标题|附录内容|页眉|页脚|选题题目|封面|姓名用|作者姓名|指导教师|学号|学院名称|专业名称)[：:]?)`)

// SplitMultiSubjectCalloutClauses 将单个气泡中可能包含多个对象说明的文本（例如“正标题：… 副标题：…”、“致谢内容：… 附录标题：…”）
// 拆分为按主语精准定位的规范条款列表，彻底解决“气泡挂载在邻近错误段落导致规则张冠李戴”的问题。
func SplitMultiSubjectCalloutClauses(rawText string) []TemplateAnnotationClause {
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		return nil
	}
	rawLocs := annotationClauseMarkerPattern.FindAllStringIndex(trimmed, -1)
	if len(rawLocs) == 0 {
		return nil
	}
	locs := make([][]int, 0, len(rawLocs))
	for _, loc := range rawLocs {
		if isLikelyClauseSubjectMarker(trimmed, loc[0], loc[1]) {
			locs = append(locs, loc)
		}
	}
	if len(locs) == 0 {
		return nil
	}
	var segments []string
	if len(locs) == 1 {
		segments = []string{trimmed}
	} else {
		for idx, loc := range locs {
			start := loc[0]
			if idx == 0 && start > 0 && len([]rune(strings.TrimSpace(trimmed[:start]))) < 8 {
				start = 0
			}
			end := len(trimmed)
			if idx+1 < len(locs) {
				end = locs[idx+1][0]
			}
			seg := strings.TrimSpace(trimmed[start:end])
			if seg != "" {
				segments = append(segments, seg)
			}
		}
	}
	out := make([]TemplateAnnotationClause, 0, len(segments))
	for _, seg := range segments {
		compactSeg := strings.Join(strings.Fields(seg), "")
		if strings.HasPrefix(compactSeg, "一、二级标题") || strings.HasPrefix(compactSeg, "一二级标题") || strings.HasPrefix(compactSeg, "一级、二级标题") {
			parsed := ParseCalloutFormatRule(seg)
			out = append(out,
				TemplateAnnotationClause{TargetRole: "heading_1", ClauseText: seg, Parsed: parsed},
				TemplateAnnotationClause{TargetRole: "heading_2", ClauseText: seg, Parsed: parsed},
			)
			continue
		}
		role := matchExplicitCalloutSubjectRole(seg)
		if role == "" {
			continue
		}
		out = append(out, TemplateAnnotationClause{
			TargetRole: role,
			ClauseText: seg,
			Parsed:     ParseCalloutFormatRule(seg),
		})
	}
	return out
}

// isLikelyClauseSubjectMarker 过滤气泡从句中被当作宾语/范围引用的角色词（如“写到二级标题或三级标题为止”），
// 仅保留位于句首/分隔符后或带显式冒号的条款主语起点。
func isLikelyClauseSubjectMarker(text string, start, end int) bool {
	marker := text[start:end]
	hasColon := strings.HasSuffix(marker, "：") || strings.HasSuffix(marker, ":")
	if !hasColon {
		rest := strings.TrimLeft(text[end:], " \t\u3000”\"")
		for _, objSuffix := range []string{"为止", "或", "及", "和", "与", "的", "中", "内", "以上", "以下", "之间", "下", "上"} {
			if strings.HasPrefix(rest, objSuffix) {
				return false
			}
		}
	}
	if start > 0 && !hasColon {
		prefix := text[:start]
		// 若紧邻前面出现 2 个及以上空白字符，视为并列新条款起点
		if strings.HasSuffix(prefix, "  ") || strings.HasSuffix(prefix, "\t") || strings.HasSuffix(prefix, "\u3000") {
			return true
		}
		trimmedPrefix := strings.TrimRight(prefix, " \t")
		if trimmedPrefix != "" {
			last := rune(0)
			for _, r := range trimmedPrefix {
				last = r
			}
			switch last {
			case '\n', '\r', '。', '；', ';', '、', '）', ')', '！', '!', '？', '?':
				return true
			default:
				return false
			}
		}
	}
	return true
}

func matchExplicitCalloutSubjectRole(seg string) string {
	compact := strings.Join(strings.Fields(seg), "")
	lower := strings.ToLower(compact)
	switch {
	case strings.HasPrefix(compact, "选题题目") || strings.Contains(compact, "论文题目") || strings.HasPrefix(compact, "封面论文题目"):
		return "cover_title"
	case strings.HasPrefix(compact, "正标题"):
		return "title"
	case strings.HasPrefix(compact, "副标题"):
		return "subtitle"
	case strings.HasPrefix(compact, "英文标题") || strings.HasPrefix(compact, "英文题目") || strings.HasPrefix(compact, "英文论文题目"):
		return "title_en"
	case strings.HasPrefix(compact, "中文标题") || strings.HasPrefix(compact, "中文题目"):
		return "title"
	case strings.HasPrefix(compact, "各级标题") || strings.HasPrefix(compact, "章标题") || strings.HasPrefix(compact, "节标题"):
		return "heading_1"
	case strings.HasPrefix(compact, "姓名用") || strings.HasPrefix(compact, "作者姓名") || strings.HasPrefix(compact, "指导教师") ||
		strings.HasPrefix(compact, "学号") || strings.HasPrefix(compact, "学院名称") || strings.HasPrefix(compact, "专业名称"):
		return "cover_field"
	case strings.HasPrefix(compact, "摘要内容") || strings.HasPrefix(compact, "中文摘要正文"):
		return "abstract_body"
	case strings.HasPrefix(compact, "“摘要") || strings.HasPrefix(compact, "\"摘要") || strings.HasPrefix(compact, "摘要标题"):
		return "abstract_cn"
	case strings.HasPrefix(compact, "关键词内容"):
		return "keywords_cn_body"
	case strings.HasPrefix(compact, "“关键词") || strings.HasPrefix(compact, "\"关键词"):
		return "keywords_cn"
	case strings.HasPrefix(lower, "英文摘要内容"):
		return "abstract_en_body"
	case strings.HasPrefix(lower, "“abstract") || strings.HasPrefix(lower, "\"abstract"):
		return "abstract_en"
	case strings.HasPrefix(lower, "“keywords") || strings.HasPrefix(lower, "\"keywords"):
		return "keywords_en"
	case strings.HasPrefix(compact, "“目录”二字") || strings.HasPrefix(compact, "\"目录\"二字") || strings.HasPrefix(compact, "目录标题"):
		return "toc_title"
	case strings.HasPrefix(compact, "目录内容"):
		return "toc_entry"
	case strings.HasPrefix(compact, "一级标题"):
		return "heading_1"
	case strings.HasPrefix(compact, "二级标题"):
		return "heading_2"
	case strings.HasPrefix(compact, "三级标题"):
		return "heading_3"
	case strings.HasPrefix(compact, "四级标题"):
		return "heading_4"
	case strings.HasPrefix(compact, "表头及内容") || strings.HasPrefix(compact, "表格内容"):
		return "table_body"
	case strings.HasPrefix(compact, "表题") || strings.HasPrefix(compact, "表标题") || strings.HasPrefix(compact, "表头"):
		return "table_caption"
	case strings.HasPrefix(compact, "图题") || strings.HasPrefix(compact, "图标题") || strings.HasPrefix(compact, "图号和图名"):
		return "figure_caption"
	case strings.HasPrefix(compact, "表注") || strings.HasPrefix(compact, "表格注"):
		return "table_note"
	case strings.HasPrefix(compact, "图注") || strings.HasPrefix(compact, "图片注"):
		return "figure_note"
	case strings.HasPrefix(compact, "脚注"):
		return "footnote"
	case strings.HasPrefix(compact, `英文“摘要”`) || strings.HasPrefix(compact, `英文"摘要"`) || strings.HasPrefix(compact, "英文摘要"):
		return "abstract_en_body"
	case strings.HasPrefix(compact, "参考文献标题"):
		return "references_title"
	case strings.HasPrefix(compact, "文献顶格") || strings.HasPrefix(compact, "参考文献内容"):
		return "references"
	case strings.HasPrefix(compact, "致谢标题"):
		return "acknowledgements_title"
	case strings.HasPrefix(compact, "致谢内容"):
		return "acknowledgements"
	case strings.HasPrefix(compact, "附录标题"):
		return "appendix_title"
	case strings.HasPrefix(compact, "附录内容"):
		return "appendix"
	}
	return ""
}

// ExtractAllTemplateAnnotations 从模板 .docx 统一抽取所有标注信息（DrawingML 标注气泡、VML 文本框、Word comments.xml 批注），
// 并完成多主语条款拆分与语义角色对齐，供模板规则编译与上传解析展示共享。
func ExtractAllTemplateAnnotations(templatePath string) ([]TemplateAnnotation, error) {
	zr, err := zip.OpenReader(templatePath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	var docXML, commentsXML string
	for _, f := range zr.File {
		switch f.Name {
		case "word/document.xml":
			rc, openErr := f.Open()
			if openErr == nil {
				b, _ := io.ReadAll(rc)
				_ = rc.Close()
				docXML = string(b)
			}
		case "word/comments.xml":
			rc, openErr := f.Open()
			if openErr == nil {
				b, _ := io.ReadAll(rc)
				_ = rc.Close()
				commentsXML = string(b)
			}
		}
	}
	if strings.TrimSpace(docXML) == "" {
		return nil, fmt.Errorf("missing word/document.xml in template")
	}
	return extractAllTemplateAnnotationsFromXML(docXML, commentsXML)
}

func extractAllTemplateAnnotationsFromXML(docXML, commentsXML string) ([]TemplateAnnotation, error) {
	rawParas := collectOuterParagraphRawXMLs(docXML)
	var annotations []TemplateAnnotation
	for idx, rp := range rawParas {
		host, callouts := ExtractParagraphHostAndCallouts(rp.raw)
		srcType := "drawing_callout"
		if strings.Contains(rp.raw, "<v:textbox") && !strings.Contains(rp.raw, "<wps:txbx") {
			srcType = "vml_textbox"
		}
		for _, c := range callouts {
			if strings.TrimSpace(c) == "" {
				continue
			}
			clauses := SplitMultiSubjectCalloutClauses(c)
			annotations = append(annotations, TemplateAnnotation{
				SourceType:     srcType,
				ParagraphIndex: idx,
				HostText:       host,
				RawText:        c,
				Clauses:        clauses,
			})
		}
	}

	if strings.TrimSpace(commentsXML) != "" {
		comments := extractWordCommentsTextByID(commentsXML)
		commentRefPat := regexp.MustCompile(`<w:commentReference\b[^>]*\bw:id="([^"]+)"`)
		seenComment := map[string]bool{}
		for idx, rp := range rawParas {
			host, _ := ExtractParagraphHostAndCallouts(rp.raw)
			for _, m := range commentRefPat.FindAllStringSubmatch(rp.raw, -1) {
				cid := m[1]
				if seenComment[cid] {
					continue
				}
				seenComment[cid] = true
				if ctxt := strings.TrimSpace(comments[cid]); ctxt != "" {
					annotations = append(annotations, TemplateAnnotation{
						SourceType:     "word_comment",
						ParagraphIndex: idx,
						HostText:       host,
						RawText:        ctxt,
						Clauses:        SplitMultiSubjectCalloutClauses(ctxt),
					})
				}
			}
		}
	}
	return annotations, nil
}

func extractWordCommentsTextByID(commentsXML string) map[string]string {
	out := map[string]string{}
	commentPat := regexp.MustCompile(`(?s)<w:comment\b[^>]*\bw:id="([^"]+)"[^>]*>(.*?)</w:comment>`)
	tPat := regexp.MustCompile(`(?s)<w:t\b[^>]*>(.*?)</w:t>`)
	for _, m := range commentPat.FindAllStringSubmatch(commentsXML, -1) {
		if len(m) != 3 {
			continue
		}
		var sb strings.Builder
		for _, tm := range tPat.FindAllStringSubmatch(m[2], -1) {
			sb.WriteString(tm[1])
		}
		out[m[1]] = strings.TrimSpace(sb.String())
	}
	return out
}

func resolveSampleParagraphBounds(total int, scope *TemplateScope, targetSample string) (int, int) {
	if scope != nil {
		pick := strings.TrimSpace(targetSample)
		if pick == "" {
			pick = scope.SelectedSample
		}
		if pick == SampleArts && scope.ArtsSampleRange[1] > scope.ArtsSampleRange[0] {
			return clampBounds(scope.ArtsSampleRange[0], scope.ArtsSampleRange[1], total)
		}
		if pick == SampleScience && scope.ScienceSampleRange[1] > scope.ScienceSampleRange[0] {
			return clampBounds(scope.ScienceSampleRange[0], scope.ScienceSampleRange[1], total)
		}
		if scope.EmbeddedSampleRange[1] > scope.EmbeddedSampleRange[0] {
			return clampBounds(scope.EmbeddedSampleRange[0], scope.EmbeddedSampleRange[1], total)
		}
	}
	return 0, total
}

func resolveSampleParagraphBoundsWithGuide(rawParas []outerParagraphSpan, scope *TemplateScope, targetSample string) (int, int) {
	lo, hi := resolveSampleParagraphBounds(len(rawParas), scope, targetSample)
	if lo > 0 {
		return lo, hi
	}
	if start := detectImplicitGuideSampleStart(rawParas); start > 0 && start < hi {
		return start, hi
	}
	return lo, hi
}

func detectImplicitGuideSampleStart(rawParas []outerParagraphSpan) int {
	hasGuideHeader := false
	nonEmptyCount := 0
	for i := 0; i < len(rawParas) && nonEmptyCount < 15; i++ {
		if rawParas[i].inTable {
			continue
		}
		host, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		compact := strings.Join(strings.Fields(host), "")
		if compact == "" {
			continue
		}
		nonEmptyCount++
		if strings.Contains(compact, "撰写规范") || strings.Contains(compact, "写作规范") ||
			strings.Contains(compact, "写作要求") || strings.Contains(compact, "撰写要求") ||
			strings.Contains(compact, "格式要求") || strings.Contains(compact, "排版要求") {
			hasGuideHeader = true
			break
		}
	}
	if !hasGuideHeader {
		return 0
	}
	for i := 10; i < len(rawParas); i++ {
		if rawParas[i].inTable {
			continue
		}
		host, _ := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		compact := strings.Join(strings.Fields(host), "")
		if compact == "" || len([]rune(compact)) > 30 {
			continue
		}
		if !(strings.Contains(compact, "毕业论文") || strings.Contains(compact, "毕业设计") || strings.Contains(compact, "学位论文")) {
			continue
		}
		if strings.Contains(compact, "规范") || strings.Contains(compact, "要求") || strings.Contains(compact, "办法") || strings.Contains(compact, "通知") || strings.Contains(compact, "细则") {
			continue
		}
		hasFrontMarker := false
		for j := i + 1; j < len(rawParas) && j <= i+120; j++ {
			if rawParas[j].inTable {
				continue
			}
			t, _ := ExtractParagraphHostAndCallouts(rawParas[j].raw)
			c := strings.Join(strings.Fields(t), "")
			if c == "目录" || c == "目次" || c == "摘要" || strings.HasPrefix(c, "摘要（") || strings.HasPrefix(c, "摘要(") {
				hasFrontMarker = true
				break
			}
		}
		if !hasFrontMarker {
			continue
		}
		start := i
		for k := i - 1; k >= 0 && k >= i-10; k-- {
			t, _ := ExtractParagraphHostAndCallouts(rawParas[k].raw)
			c := strings.Join(strings.Fields(t), "")
			if strings.Contains(c, "学号") || strings.Contains(c, "分类号") || strings.Contains(c, "学校代码") || strings.Contains(c, "密级") {
				start = k
			}
		}
		return start
	}
	return 0
}

func isExemplarCaptionText(trimmed string, isTable bool) bool {
	if trimmed == "" || len([]rune(trimmed)) > 60 {
		return false
	}
	if strings.HasSuffix(trimmed, "。") || strings.HasSuffix(trimmed, "；") || strings.Contains(trimmed, "：") && !strings.HasPrefix(trimmed, "示例") {
		return false
	}
	if isTable {
		return exemplarTableCaptionLinePattern.MatchString(trimmed)
	}
	return exemplarFigureCaptionLinePattern.MatchString(trimmed)
}

func clampBounds(lo, hi, total int) (int, int) {
	if lo < 0 {
		lo = 0
	}
	if hi > total || hi <= lo {
		hi = total
	}
	return lo, hi
}

func resolveAdjacentCalloutTargetRole(callout string, obs []calloutParaObservation, pos int) (string, string) {
	compact := strings.ReplaceAll(callout, " ", "")
	if strings.Contains(compact, "表头") || strings.Contains(compact, "表内") {
		return "table_body", ""
	}
	if strings.Contains(compact, "表格") || strings.Contains(compact, "表题") {
		return "table_caption", ""
	}
	if strings.Contains(compact, "图题") || strings.Contains(compact, "图逐章") {
		return "figure_caption", ""
	}
	if strings.Contains(compact, "参考文献") {
		return "references", ""
	}
	if strings.Contains(compact, "关键词") || strings.Contains(compact, "分号") || strings.Contains(compact, "3～5个") || strings.Contains(compact, "3-5个") {
		for j := pos - 1; j >= 0 && j >= pos-2; j-- {
			if strings.HasPrefix(obs[j].role, "keywords_") {
				return obs[j].role, obs[j].host
			}
		}
	}
	if strings.Contains(compact, "居中") || strings.Contains(compact, "三号") || strings.Contains(compact, "小三") || strings.Contains(compact, "四号") || strings.Contains(compact, "空一行") {
		for j := pos + 1; j < len(obs) && j <= pos+2; j++ {
			if obs[j].role != "" && obs[j].role != "body" {
				return obs[j].role, obs[j].host
			}
		}
	}
	if pos > 0 && obs[pos-1].role != "" {
		return obs[pos-1].role, obs[pos-1].host
	}
	if pos+1 < len(obs) && obs[pos+1].role != "" {
		return obs[pos+1].role, obs[pos+1].host
	}
	return "", ""
}
