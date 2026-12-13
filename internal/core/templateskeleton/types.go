package templateskeleton

// AbstractLayoutMode 描述模板中摘要/关键词的段落结构形态。
type AbstractLayoutMode string

const (
	// AbstractModeUnknown 表示模板未明确展示该模块的段落形态。
	AbstractModeUnknown AbstractLayoutMode = ""
	// AbstractModeInlinePrefix 表示标签前缀与正文在同一段，如“摘要：正文内容”。
	AbstractModeInlinePrefix AbstractLayoutMode = "inline_prefix"
	// AbstractModeStandaloneHeading 表示标题单独成段、正文另起段落。
	AbstractModeStandaloneHeading AbstractLayoutMode = "standalone_heading"
)

// CoverAction 取值定义。
const (
	CoverActionUnchanged     = "unchanged"
	CoverActionGrafted       = "grafted"
	CoverActionStyledInPlace = "styled_in_place"
)

// CoverFieldSlot 描述模板封面中的一个可填写槽位。
type CoverFieldSlot struct {
	CanonicalKey string `json:"canonical_key"`
	DisplayLabel string `json:"display_label"`
	SourceLabel  string `json:"source_label"`
	IsDate       bool   `json:"is_date,omitempty"`
	IsSubtitle   bool   `json:"is_subtitle,omitempty"`
}

// InlineSectionSkeleton 描述某一个摘要或关键词区段的模板排版形态与双 run 样式。
type InlineSectionSkeleton struct {
	Mode       AbstractLayoutMode `json:"mode,omitempty"`
	Prefix     string             `json:"prefix,omitempty"`
	ParagraphPPr string           `json:"-"`
	PrefixRPr  string             `json:"-"`
	BodyRPr    string             `json:"-"`
	Separator  string             `json:"separator,omitempty"`
	RawHeadingXML string          `json:"-"`
}

// TemplateSkeleton 存储从任意学校模板 .docx 中确定性抽取的结构骨架与原生 OOXML 样式。
type TemplateSkeleton struct {
	HasCover                bool             `json:"has_cover"`
	CoverElements           []string         `json:"-"`
	CoverHasVisualEmblem    bool             `json:"cover_has_visual_emblem"`
	CoverHasInfoTable       bool             `json:"cover_has_info_table"`
	CoverFieldSlots         []CoverFieldSlot `json:"cover_field_slots,omitempty"`
	IsPureCompletedExemplar bool             `json:"is_pure_completed_exemplar"`

	HasDeclaration      bool     `json:"has_declaration"`
	DeclarationElements []string `json:"-"`

	AbstractPageHasThesisTitle bool   `json:"abstract_page_has_thesis_title"`
	AbstractTitlePPr           string `json:"-"`
	AbstractTitleRPr           string `json:"-"`
	AbstractSubtitlePPr        string `json:"-"`
	AbstractSubtitleRPr        string `json:"-"`

	AbstractCN InlineSectionSkeleton `json:"abstract_cn"`
	KeywordsCN InlineSectionSkeleton `json:"keywords_cn"`
	AbstractEN InlineSectionSkeleton `json:"abstract_en"`
	KeywordsEN InlineSectionSkeleton `json:"keywords_en"`

	HasTOC                  bool            `json:"has_toc"`
	TOCHeadingElement       string          `json:"-"`
	TOCIncludedUnnumbered   map[string]bool `json:"toc_included_unnumbered,omitempty"`

	HeaderHasDynamicPlaceholder bool     `json:"header_has_dynamic_placeholder"`
	HeaderPlaceholderTokens     []string `json:"header_placeholder_tokens,omitempty"`
	TemplateSampleValues        map[string]string `json:"-"`
}

// HasAnySkeletonFeature 判断模板是否包含任何可对齐/可嫁接的结构骨架。
func (s *TemplateSkeleton) HasAnySkeletonFeature() bool {
	if s == nil {
		return false
	}
	return s.HasCover ||
		s.HasDeclaration ||
		s.AbstractPageHasThesisTitle ||
		s.AbstractCN.Mode != AbstractModeUnknown ||
		s.KeywordsCN.Mode != AbstractModeUnknown ||
		s.AbstractEN.Mode != AbstractModeUnknown ||
		s.KeywordsEN.Mode != AbstractModeUnknown ||
		s.HasTOC
}

// StudentFrontMatter 描述学生原稿的前置区块边界、已有特征与规范化字段。
type StudentFrontMatter struct {
	HasCover                    bool `json:"has_cover"`
	CoverEndIndex               int  `json:"cover_end_index"`
	CoverHasVisualEmblem        bool `json:"cover_has_visual_emblem"`
	CoverHasInfoTable           bool `json:"cover_has_info_table"`
	CoverMatchesTemplateStructure bool `json:"cover_matches_template_structure"`

	HasDeclaration   bool   `json:"has_declaration"`
	DeclarationStart int    `json:"declaration_start"`
	DeclarationEnd   int    `json:"declaration_end"`

	AbstractPageHasTitle bool   `json:"abstract_page_has_title"`
	AbstractTitleIndex   int    `json:"abstract_title_index"`
	AbstractCNStart      int    `json:"abstract_cn_start"`
	AbstractCNEnd        int    `json:"abstract_cn_end"`
	AbstractCNText       []string `json:"-"`
	KeywordsCNStart      int    `json:"keywords_cn_start"`
	KeywordsCNEnd        int    `json:"keywords_cn_end"`
	KeywordsCNList       []string `json:"-"`

	AbstractENStart int      `json:"abstract_en_start"`
	AbstractENEnd   int      `json:"abstract_en_end"`
	AbstractENText  []string `json:"-"`
	KeywordsENStart int      `json:"keywords_en_start"`
	KeywordsENEnd   int      `json:"keywords_en_end"`
	KeywordsENList  []string `json:"-"`

	HasTOC       bool `json:"has_toc"`
	TOCStart     int  `json:"toc_start"`
	TOCEnd       int  `json:"toc_end"`

	BodyStartIndex  int               `json:"body_start_index"`
	ExtractedFields map[string]string `json:"extracted_fields,omitempty"`
}

// GraftReport 记录一次分区无损嫁接的结果、已执行动作和缺失封面字段。
type GraftReport struct {
	Changed                    bool     `json:"changed"`
	CoverAction                string   `json:"cover_action"`
	AppliedActions             []string `json:"applied_actions,omitempty"`
	MissingCoverFields         []string `json:"missing_cover_fields,omitempty"`
	ProtectedFrontElementCount int      `json:"protected_front_element_count"`
	PreservedInlinePrefixes    []string `json:"-"`
}

// CanonicalFieldDisplayOrder 控制前端展示缺失字段的固定阅读顺序。
var CanonicalFieldDisplayOrder = []struct {
	Key   string
	Label string
}{
	{Key: "title", Label: "论文题目"},
	{Key: "college", Label: "学院"},
	{Key: "major", Label: "专业"},
	{Key: "class", Label: "班级"},
	{Key: "student_id", Label: "学号"},
	{Key: "author", Label: "姓名"},
	{Key: "advisor", Label: "指导教师"},
	{Key: "date", Label: "日期"},
}

// CanonicalCoverFieldKey 将各校常见封面标签映射到规范化字段键。
func CanonicalCoverFieldKey(label string) (key string, displayLabel string) {
	compact := compactAllWhitespace(label)
	switch {
	case compact == "题目" || compact == "论文题目" || compact == "毕业论文题目" || compact == "毕业设计题目" || compact == "课题名称" || compact == "title":
		return "title", "论文题目"
	case compact == "副标题" || compact == "题目续行" || compact == "subtitle":
		return "subtitle", "副标题"
	case compact == "学院" || compact == "院系" || compact == "二级学院" || compact == "系别" || compact == "系" || compact == "所在学院" || compact == "college" || compact == "department":
		return "college", "学院"
	case compact == "专业" || compact == "所学专业" || compact == "专业名称" || compact == "major":
		return "major", "专业"
	case compact == "班级" || compact == "年级专业班级" || compact == "所在班级" || compact == "class":
		return "class", "班级"
	case compact == "学号" || compact == "学生学号" || compact == "studentid":
		return "student_id", "学号"
	case compact == "姓名" || compact == "作者" || compact == "作者姓名" || compact == "学生姓名" || compact == "学生" || compact == "author" || compact == "name":
		return "author", "姓名"
	case compact == "指导教师" || compact == "指导老师" || compact == "导师" || compact == "导师姓名" || compact == "advisor":
		return "advisor", "指导教师"
	case compact == "日期" || compact == "完成日期" || compact == "提交日期" || compact == "date":
		return "date", "日期"
	case compact == "届" || compact == "年级" || compact == "year":
		return "year", "届别"
	default:
		return "", ""
	}
}
