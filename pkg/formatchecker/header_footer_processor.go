package formatchecker

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gitee.com/greatmusicians/unioffice/document"
	"gitee.com/greatmusicians/unioffice/measurement"
	"gitee.com/greatmusicians/unioffice/schema/soo/wml"
)

type HeaderFooterProcessor struct {
	config HeaderFooterConfig
}

func NewHeaderFooterProcessor(config HeaderFooterConfig) *HeaderFooterProcessor {
	return &HeaderFooterProcessor{
		config: config,
	}
}

func (p *HeaderFooterProcessor) ProcessDocument(doc *document.Document) error {
	if err := p.applyPageSetup(doc); err != nil {
		return fmt.Errorf("failed to apply page setup: %w", err)
	}

	if err := p.applyHeaders(doc); err != nil {
		return fmt.Errorf("failed to apply headers: %w", err)
	}

	if err := p.applyFooters(doc); err != nil {
		return fmt.Errorf("failed to apply footers: %w", err)
	}

	if err := p.applyPageNumbers(doc); err != nil {
		return fmt.Errorf("failed to apply page numbers: %w", err)
	}

	return nil
}

func (p *HeaderFooterProcessor) applyPageSetup(doc *document.Document) error {
	section := doc.BodySection()

	pgMar := section.X().PgMar
	if pgMar == nil {
		// 原文档缺失 PgMar 节点时主动创建，确保无论原值是否存在都能强制写入模板页眉/页脚距离
		pgMar = wml.NewCT_PageMar()
		section.X().PgMar = pgMar
	}
	headerDist := p.config.HeaderDistance * measurement.Centimeter
	footerDist := p.config.FooterDistance * measurement.Centimeter

	headerTwips := uint64(headerDist * 20)
	footerTwips := uint64(footerDist * 20)

	headerVal := headerTwips
	pgMar.HeaderAttr.ST_UnsignedDecimalNumber = &headerVal

	footerVal := footerTwips
	pgMar.FooterAttr.ST_UnsignedDecimalNumber = &footerVal

	return nil
}

func (p *HeaderFooterProcessor) applyHeaders(doc *document.Document) error {
	// 统一应用页眉到整个文档，而非逐段处理
	section := doc.BodySection()
	
	// 创建页眉
	hdr := doc.AddHeader()
	p.buildHeaderParagraph(hdr, p.config.MainBodyHeader.LeftPage)
	section.SetHeader(hdr, wml.ST_HdrFtrDefault)
	
	return nil
}

// buildHeaderParagraph 构建页眉段落，应用字体、字号、下划线和对齐方式
func (p *HeaderFooterProcessor) buildHeaderParagraph(hdr document.Header, text string) {
	hdr.Clear()
	para := hdr.AddParagraph()
	
	// 设置对齐方式（默认分散对齐，匹配模板）
	para.Properties().SetAlignment(wml.ST_JcBoth)
	
	// 添加文本run
	run := para.AddRun()
	run.AddText(text)
	
	// 设置字体：默认宋体
	fontName := p.config.FontName
	if fontName == "" {
		fontName = "宋体"
	}
	
	// 设置字号：五号 = 10.5pt = 21 half-pt
	fontSize := p.parseFontSize(p.config.FontSize)
	
	rPr := run.X().RPr
	if rPr == nil {
		rPr = wml.NewCT_RPr()
		run.X().RPr = rPr
	}
	
	// 设置字体
	rPr.RFonts = wml.NewCT_Fonts()
	rPr.RFonts.EastAsiaAttr = &fontName
	rPr.RFonts.AsciiAttr = &fontName
	rPr.RFonts.HAnsiAttr = &fontName
	
	// 设置字号（半磅为单位）
	halfPt := uint64(fontSize)
	rPr.Sz = wml.NewCT_HpsMeasure()
	rPr.Sz.ValAttr.ST_UnsignedDecimalNumber = &halfPt
	rPr.SzCs = wml.NewCT_HpsMeasure()
	rPr.SzCs.ValAttr.ST_UnsignedDecimalNumber = &halfPt
	
	// 设置下划线
	if p.config.Underline {
		rPr.U = wml.NewCT_Underline()
		rPr.U.ValAttr = wml.ST_UnderlineSingle
	}
}



func (p *HeaderFooterProcessor) applyFooters(doc *document.Document) error {
	if p.config.PageNumberConfig.FrontMatterFormat == PageNumberNone &&
		p.config.PageNumberConfig.MainBodyFormat == PageNumberNone {
		return nil
	}

	var pageNumFtr document.Footer
	var hasPageNumFtr bool
	getPageNumFooter := func() document.Footer {
		if !hasPageNumFtr {
			pageNumFtr = doc.AddFooter()
			p.buildFooterPageNumberParagraph(pageNumFtr)
			hasPageNumFtr = true
		}
		return pageNumFtr
	}

	var emptyFtr document.Footer
	var hasEmptyFtr bool
	getEmptyFooter := func() document.Footer {
		if !hasEmptyFtr {
			emptyFtr = doc.AddFooter()
			emptyFtr.Clear()
			emptyFtr.AddParagraph()
			hasEmptyFtr = true
		}
		return emptyFtr
	}

	// 按节显式绑定页脚：对于 PageNumberNone 的前置/正文节绑定空页脚以阻断节间页脚继承
	paragraphs := doc.Paragraphs()
	structure := p.analyzeDocumentStructure(paragraphs)
	for i := range paragraphs {
		xPara := paragraphs[i].X()
		if xPara == nil || xPara.PPr == nil || xPara.PPr.SectPr == nil {
			continue
		}
		text := p.extractParagraphText(paragraphs[i])
		isFrontMatter := p.isFrontMatterPage(text, i, structure)
		isMainBody := p.isMainBodyPage(text, i, structure)

		sec := document.Section{Document: doc, WSection: xPara.PPr.SectPr}
		switch {
		case isFrontMatter:
			if p.config.PageNumberConfig.FrontMatterFormat == PageNumberNone {
				sec.SetFooter(getEmptyFooter(), wml.ST_HdrFtrDefault)
			} else {
				sec.SetFooter(getPageNumFooter(), wml.ST_HdrFtrDefault)
			}
		case isMainBody:
			if p.config.PageNumberConfig.MainBodyFormat == PageNumberNone {
				sec.SetFooter(getEmptyFooter(), wml.ST_HdrFtrDefault)
			} else {
				sec.SetFooter(getPageNumFooter(), wml.ST_HdrFtrDefault)
			}
		}
	}

	bodySection := doc.BodySection()
	if p.config.PageNumberConfig.MainBodyFormat == PageNumberNone {
		bodySection.SetFooter(getEmptyFooter(), wml.ST_HdrFtrDefault)
	} else {
		bodySection.SetFooter(getPageNumFooter(), wml.ST_HdrFtrDefault)
	}
	return nil
}

// buildFooterPageNumberParagraph 构建页脚动态 PAGE 页码域，按配置应用对齐、字体与字号。
func (p *HeaderFooterProcessor) buildFooterPageNumberParagraph(ftr document.Footer) {
	ftr.Clear()
	para := ftr.AddParagraph()

	switch strings.ToLower(strings.TrimSpace(p.config.PageNumberConfig.Position)) {
	case "left":
		para.Properties().SetAlignment(wml.ST_JcLeft)
	case "right":
		para.Properties().SetAlignment(wml.ST_JcRight)
	default:
		para.Properties().SetAlignment(wml.ST_JcCenter)
	}

	run := para.AddRun()
	fontName := strings.TrimSpace(p.config.FontName)
	if fontName == "" {
		fontName = "宋体"
	}
	halfPt := uint64(p.parseFontSize(p.config.FontSize))
	rPr := run.X().RPr
	if rPr == nil {
		rPr = wml.NewCT_RPr()
		run.X().RPr = rPr
	}
	rPr.RFonts = wml.NewCT_Fonts()
	rPr.RFonts.EastAsiaAttr = &fontName
	rPr.RFonts.AsciiAttr = &fontName
	rPr.RFonts.HAnsiAttr = &fontName
	rPr.Sz = wml.NewCT_HpsMeasure()
	rPr.Sz.ValAttr.ST_UnsignedDecimalNumber = &halfPt
	rPr.SzCs = wml.NewCT_HpsMeasure()
	rPr.SzCs.ValAttr.ST_UnsignedDecimalNumber = &halfPt

	run.AddField(document.FieldCurrentPage)
}

func (p *HeaderFooterProcessor) setSectionPageNumber(sectPr *wml.CT_SectPr, format PageNumberFormat, startNum int) {
	if sectPr == nil {
		return
	}
	if format == PageNumberNone {
		sectPr.PgNumType = nil
		return
	}
	pgNum := wml.NewCT_PageNumber()
	switch format {
	case PageNumberRoman:
		pgNum.FmtAttr = wml.ST_NumberFormatUpperRoman
	case PageNumberArabic:
		pgNum.FmtAttr = wml.ST_NumberFormatDecimal
	default:
		pgNum.FmtAttr = wml.ST_NumberFormatDecimal
	}
	if startNum <= 0 {
		startNum = 1
	}
	start := int64(startNum)
	pgNum.StartAttr = &start
	sectPr.PgNumType = pgNum
}

func (p *HeaderFooterProcessor) applyPageNumbers(doc *document.Document) error {
	paragraphs := doc.Paragraphs()
	structure := p.analyzeDocumentStructure(paragraphs)

	for i := range paragraphs {
		xPara := paragraphs[i].X()
		if xPara == nil || xPara.PPr == nil || xPara.PPr.SectPr == nil {
			continue
		}
		text := p.extractParagraphText(paragraphs[i])
		isFrontMatter := p.isFrontMatterPage(text, i, structure)
		isMainBody := p.isMainBodyPage(text, i, structure)

		switch {
		case isFrontMatter:
			p.setSectionPageNumber(xPara.PPr.SectPr, p.config.PageNumberConfig.FrontMatterFormat, p.config.PageNumberConfig.FrontMatterStartNum)
		case isMainBody:
			p.setSectionPageNumber(xPara.PPr.SectPr, p.config.PageNumberConfig.MainBodyFormat, p.config.PageNumberConfig.MainBodyStartNum)
		}
	}

	// 确保文档末节（正文节）始终写入页码格式与起始页码
	if bodySect := doc.BodySection().X(); bodySect != nil {
		p.setSectionPageNumber(bodySect, p.config.PageNumberConfig.MainBodyFormat, p.config.PageNumberConfig.MainBodyStartNum)
	}
	return nil
}

func (p *HeaderFooterProcessor) formatPageNumber(num int, format PageNumberFormat) string {
	switch format {
	case PageNumberRoman:
		return p.toRomanNumerals(num)
	case PageNumberArabic:
		return strconv.Itoa(num)
	default:
		return strconv.Itoa(num)
	}
}

func (p *HeaderFooterProcessor) toRomanNumerals(num int) string {
	if num <= 0 {
		return ""
	}

	romanNumerals := []struct {
		value   int
		numeral string
	}{
		{1000, "M"}, {900, "CM"}, {500, "D"}, {400, "CD"},
		{100, "C"}, {90, "XC"}, {50, "L"}, {40, "XL"},
		{10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"},
	}

	result := ""
	for _, rn := range romanNumerals {
		for num >= rn.value {
			result += rn.numeral
			num -= rn.value
		}
	}

	return result
}

func (p *HeaderFooterProcessor) setPageNumberForParagraph(para document.Paragraph, pageNumber string) error {
	xPara := para.X()
	if xPara == nil || xPara.PPr == nil || xPara.PPr.SectPr == nil {
		return nil
	}

	trimmed := strings.TrimSpace(pageNumber)
	if trimmed == "" {
		return nil
	}
	if start, err := strconv.Atoi(trimmed); err == nil {
		p.setSectionPageNumber(xPara.PPr.SectPr, PageNumberArabic, start)
		return nil
	}
	if start := parseRomanNumeral(trimmed); start > 0 {
		p.setSectionPageNumber(xPara.PPr.SectPr, PageNumberRoman, start)
		return nil
	}
	return nil
}

func parseRomanNumeral(s string) int {
	values := map[rune]int{
		'I': 1, 'V': 5, 'X': 10, 'L': 50,
		'C': 100, 'D': 500, 'M': 1000,
	}
	upper := strings.ToUpper(strings.TrimSpace(s))
	if upper == "" {
		return 0
	}
	total := 0
	prev := 0
	runes := []rune(upper)
	for i := len(runes) - 1; i >= 0; i-- {
		val, ok := values[runes[i]]
		if !ok {
			return 0
		}
		if val < prev {
			total -= val
		} else {
			total += val
			prev = val
		}
	}
	return total
}

func (p *HeaderFooterProcessor) analyzeDocumentStructure(paragraphs []document.Paragraph) *HeaderFooterDocumentStructure {
	structure := &HeaderFooterDocumentStructure{
		AbstractStart:   -1,
		AbstractEnd:     -1,
		KeywordsStart:   -1,
		KeywordsEnd:     -1,
		TOCStart:        -1,
		TOCEnd:          -1,
		MainBodyStart:   -1,
		ReferencesStart: -1,
	}

	for i, para := range paragraphs {
		text := p.extractParagraphText(para)
		trimmedText := strings.TrimSpace(text)

		if strings.Contains(trimmedText, "摘要") && len(trimmedText) < 20 && structure.AbstractStart < 0 {
			structure.AbstractStart = i
		}

		if strings.Contains(trimmedText, "关键词") && len(trimmedText) < 30 {
			structure.KeywordsStart = i
			structure.KeywordsEnd = i
		}

		if strings.Contains(trimmedText, "目录") && len(trimmedText) < 15 {
			structure.TOCStart = i
		}

		if structure.TOCStart >= 0 && structure.TOCEnd < 0 {
			if matched, _ := regexp.MatchString(`^(第一章|1\s+|1\.)`, trimmedText); matched {
				structure.TOCEnd = i
				structure.MainBodyStart = i
			}
		}

		if strings.Contains(trimmedText, "参考文献") || strings.Contains(trimmedText, "References") {
			structure.ReferencesStart = i
		}
	}

	return structure
}

type HeaderFooterDocumentStructure struct {
	AbstractStart   int
	AbstractEnd     int
	KeywordsStart   int
	KeywordsEnd     int
	TOCStart        int
	TOCEnd          int
	MainBodyStart   int
	ReferencesStart int
}

func (p *HeaderFooterProcessor) isAbstractPage(text string, index int, structure *HeaderFooterDocumentStructure) bool {
	if structure.AbstractStart < 0 {
		return false
	}
	return index >= structure.AbstractStart && (structure.AbstractEnd < 0 || index <= structure.AbstractEnd)
}

func (p *HeaderFooterProcessor) isMainBodyPage(text string, index int, structure *HeaderFooterDocumentStructure) bool {
	if structure.MainBodyStart < 0 {
		return false
	}
	return index >= structure.MainBodyStart && (structure.ReferencesStart < 0 || index < structure.ReferencesStart)
}

func (p *HeaderFooterProcessor) isFrontMatterPage(text string, index int, structure *HeaderFooterDocumentStructure) bool {
	if structure.AbstractStart < 0 {
		return false
	}
	return index >= structure.AbstractStart && (structure.MainBodyStart < 0 || index < structure.MainBodyStart)
}

func (p *HeaderFooterProcessor) extractParagraphText(para document.Paragraph) string {
	var text strings.Builder
	for _, run := range para.Runs() {
		text.WriteString(run.Text())
	}
	return text.String()
}

func (p *HeaderFooterProcessor) parseFontSize(size string) float64 {
	sizeMap := map[string]float64{
		"初号": 42, "小初": 36, "一号": 26, "小一": 24,
		"二号": 22, "小二": 18, "三号": 16, "小三": 15,
		"四号": 14, "小四": 12, "五号": 10.5, "小五": 9,
		"六号": 7.5, "小六": 6.5, "七号": 5.5, "八号": 5,
	}

	if val, ok := sizeMap[size]; ok {
		return val * 2
	}

	if val, err := strconv.ParseFloat(size, 64); err == nil {
		return val * 2
	}

	return 21
}
