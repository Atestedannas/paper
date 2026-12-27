package templateprofile

import "testing"

func TestExplicitBodyPropertiesSupportsNumericSizesAndColloquialSpacing(t *testing.T) {
	props := explicitBodyProperties("正文字体宋体，小4号，多倍行距1.5，段首空两格，两端对齐。")
	if props["FontEastAsia"] != "宋体" {
		t.Errorf("FontEastAsia = %q, want 宋体", props["FontEastAsia"])
	}
	if props["FontSizeHalfPt"] != "24" {
		t.Errorf("FontSizeHalfPt = %q, want 24 (小4)", props["FontSizeHalfPt"])
	}
	if props["Line"] != "360" || props["LineRule"] != "auto" {
		t.Errorf("Line/LineRule = %q/%q, want 360/auto", props["Line"], props["LineRule"])
	}
	if props["FirstLineChars"] != "200" {
		t.Errorf("FirstLineChars = %q, want 200 (段首空两格)", props["FirstLineChars"])
	}

	props2 := explicitBodyProperties("字号小5号，1.5倍行间距，首行缩进2个汉字。")
	if props2["FontSizeHalfPt"] != "18" {
		t.Errorf("FontSizeHalfPt = %q, want 18 (小5)", props2["FontSizeHalfPt"])
	}
	if props2["Line"] != "360" || props2["LineRule"] != "auto" {
		t.Errorf("Line/LineRule = %q/%q, want 360/auto", props2["Line"], props2["LineRule"])
	}
	if props2["FirstLineChars"] != "200" {
		t.Errorf("FirstLineChars = %q, want 200 (首行缩进2个汉字)", props2["FirstLineChars"])
	}
}

func TestExtractKeywordSeparatorsFromGuide(t *testing.T) {
	profile := &Profile{Styles: map[string]StyleRule{}}
	guide := []paragraph{
		{Text: "中文关键词之间用中文分号间隔，3-5个。"},
		{Text: "英文关键词之间用英文逗号和两个空格间隔。"},
	}
	extractKeywordSeparatorsFromGuide(profile, guide)
	if profile.RulePack.KeywordSeparatorCN != "；" {
		t.Errorf("KeywordSeparatorCN = %q, want ；", profile.RulePack.KeywordSeparatorCN)
	}
	if profile.RulePack.KeywordSeparatorEN != ",  " {
		t.Errorf("KeywordSeparatorEN = %q, want %q", profile.RulePack.KeywordSeparatorEN, ",  ")
	}
}

func TestExtractKeywordFormatExtendedGuideAndExemplars(t *testing.T) {
	t.Run("guide with dunhao fullwidth-space and uppercase label", func(t *testing.T) {
		p := &Profile{Styles: map[string]StyleRule{}}
		extractKeywordSeparatorsFromGuide(p, []paragraph{
			{Text: "关键词之间用顿号分隔，最后一个不加标点。"},
			{Text: "英文关键词“KEY WORDS”大写，关键词之间用英文逗号隔开。"},
		})
		if p.RulePack.KeywordSeparatorCN != "、" {
			t.Errorf("KeywordSeparatorCN = %q, want 、", p.RulePack.KeywordSeparatorCN)
		}
		if p.RulePack.KeywordSeparatorEN != ", " {
			t.Errorf("KeywordSeparatorEN = %q, want %q", p.RulePack.KeywordSeparatorEN, ", ")
		}
		if p.RulePack.KeywordLabelEN != "KEY WORDS" {
			t.Errorf("KeywordLabelEN = %q, want KEY WORDS", p.RulePack.KeywordLabelEN)
		}
	})

	t.Run("exemplar samples detect comma, double space, and semicolon", func(t *testing.T) {
		p := &Profile{Styles: map[string]StyleRule{}}
		raw := []outerParagraphSpan{
			{raw: `<w:p><w:r><w:t>关键词：深度学习  格式检查  自动化</w:t></w:r></w:p>`},
			{raw: `<w:p><w:r><w:t>KEY WORDS: Keywords1, Keywords2, Keywords3</w:t></w:r></w:p>`},
		}
		extractKeywordFormatFromExemplars(p, raw, 0, len(raw))
		if p.RulePack.KeywordSeparatorCN != "  " {
			t.Errorf("KeywordSeparatorCN = %q, want double space", p.RulePack.KeywordSeparatorCN)
		}
		if p.RulePack.KeywordSeparatorEN != ", " || p.RulePack.KeywordLabelEN != "KEY WORDS" {
			t.Errorf("EN = (%q, %q), want (', ', 'KEY WORDS')", p.RulePack.KeywordLabelEN, p.RulePack.KeywordSeparatorEN)
		}

		p2 := &Profile{Styles: map[string]StyleRule{}}
		raw2 := []outerParagraphSpan{
			{raw: `<w:p><w:r><w:t>关键字：蛹虫草，虫草素，腺苷</w:t></w:r></w:p>`},
			{raw: `<w:p><w:r><w:t>Key words:XXXX;XXXX;XXXX</w:t></w:r></w:p>`},
		}
		extractKeywordFormatFromExemplars(p2, raw2, 0, len(raw2))
		if p2.RulePack.KeywordLabelCN != "关键字" || p2.RulePack.KeywordSeparatorCN != "，" {
			t.Errorf("CN = (%q, %q), want ('关键字', '，')", p2.RulePack.KeywordLabelCN, p2.RulePack.KeywordSeparatorCN)
		}
		if p2.RulePack.KeywordLabelEN != "Key words" || p2.RulePack.KeywordSeparatorEN != ";" {
			t.Errorf("EN = (%q, %q), want ('Key words', ';')", p2.RulePack.KeywordLabelEN, p2.RulePack.KeywordSeparatorEN)
		}
	})
}
