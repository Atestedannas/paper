package templateprofile

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// CalloutParsedRule 表示从模板内嵌浮动文本框/VML 批注中解析出的显式格式要求。
type CalloutParsedRule struct {
	RawText                 string
	FontEastAsia            string
	FontASCII               string
	FontSizeHalfPt          string
	Bold                    bool
	BoldSet                 bool
	Alignment               string
	FirstLineChars          string
	LeftChars               string
	HangingChars            string
	RightIndentStepChars    string
	Line                    string
	LineRule                string
	BlankLineHint           bool
	TwoCharCenterTitleSpace bool
	HeadingNumberSpaceOne   bool
	FigureCaptionPosition   string
	TableCaptionPosition    string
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
	calloutMultiLinePattern = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*倍行距`)
	calloutIndentPattern    = regexp.MustCompile(`首行缩进\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
	calloutHangingPattern   = regexp.MustCompile(`悬挂缩进\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
	calloutStepIndentPat    = regexp.MustCompile(`依次(?:向?右|左)?缩进\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
	calloutLeftIndentPat    = regexp.MustCompile(`(?:向?右缩进|左缩进)\s*([一二三四两1-9])\s*个?(?:字符|字|格)`)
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

func inferExemplarHeadingLevel(trimmed string) int {
	clean := strings.TrimSpace(strings.Split(trimmed, "……")[0])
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
	if inTable {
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
	case compact == "参考文献":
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
	if inRefs && strings.HasPrefix(trimmed, "[") {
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
	if len([]rune(trimmed)) >= 20 {
		return "body"
	}
	return ""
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
	rawParas := collectOuterParagraphRawXMLs(documentXML)
	if len(rawParas) == 0 {
		return nil
	}
	startIdx, endIdx := resolveSampleParagraphBoundsWithGuide(rawParas, scope, targetSample)

	obs := make([]calloutParaObservation, 0, endIdx-startIdx)
	var inTOC, inRefs, inThanks, inAbsCN, inAbsEN bool

	for i := startIdx; i < endIdx && i < len(rawParas); i++ {
		host, callouts := ExtractParagraphHostAndCallouts(rawParas[i].raw)
		if !rawParas[i].inTable {
			compact := strings.Join(strings.Fields(host), "")
			lower := strings.ToLower(compact)
			switch {
			case compact == "摘要" || compact == "中文摘要":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = true, false, false, false, false
			case lower == "abstract":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, true, false, false, false
			case compact == "目录" || compact == "目次":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, true, false, false
			case compact == "参考文献":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, false, true, false
			case compact == "致谢" || compact == "谢辞":
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, false, false, true
			case inferExemplarHeadingLevel(host) == 1 && !strings.Contains(host, "……"):
				inAbsCN, inAbsEN, inTOC, inRefs, inThanks = false, false, false, false, false
			}
			role := inferExemplarHostRole(host, false, inTOC, inRefs, inThanks, inAbsCN, inAbsEN)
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
			role := inferExemplarHostRole(host, true, inTOC, inRefs, inThanks, inAbsCN, inAbsEN)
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
			if !IsInstructionCalloutText(c) {
				continue
			}
			parsed := ParseCalloutFormatRule(c)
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
