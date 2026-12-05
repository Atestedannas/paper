package templateprofile

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const explicitRightPageBodyRequirement = "正文部分应从另页右页开始，每一章应另起页。"

func rightPageRequirementTemplate(t *testing.T, guide, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "right-page-requirement.docx")
	para := func(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }
	var document strings.Builder
	if guide != "" {
		document.WriteString(para("排版说明") + para(guide))
	}
	document.WriteString(`<w:p><w:pPr><w:sectPr><w:type w:val="nextPage"/></w:sectPr></w:pPr></w:p>`)
	document.WriteString(para("1 绪论") + para(body) + para("第2章 结果分析") + para("这是实际的正文样例，用于验证章节分页与格式说明的边界。"))
	writeDocxEntries(t, path, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + document.String() + `</w:body></w:document>`})
	return path
}

func TestExtractRightPageBodyRequirement(t *testing.T) {
	path := rightPageRequirementTemplate(t, explicitRightPageBodyRequirement, "这是正文样例，正文的研究内容不能当作排版要求。")
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(%q) error = %v", path, err)
	}
	body := profile.Sections["body_start"]
	if !body.PageBreakBefore || !body.SectionBreak || body.SectionBreakType != "oddPage" {
		t.Errorf("Extract(%q).Sections[body_start] = %+v, want page break and oddPage section from explicit guide", explicitRightPageBodyRequirement, body)
	}
	if source := body.DetectedFrom; !strings.Contains(source, explicitRightPageBodyRequirement) {
		t.Errorf("Extract(%q).Sections[body_start].DetectedFrom = %q, want original guide wording", explicitRightPageBodyRequirement, source)
	}
	if chapter := profile.Sections["heading_1"]; !chapter.PageBreakBefore {
		t.Errorf("Extract(%q).Sections[heading_1] = %+v, want chapter page break", explicitRightPageBodyRequirement, chapter)
	}
}

func TestExtractRightPageRequirementRejectsUnconfirmedWording(t *testing.T) {
	for _, text := range []string{
		"正文部分不应从另页右页开始，每一章不应另起页。",
		"正文部分不必从另页右页开始，每一章不要求另起页。",
		"建议正文部分应从另页右页开始，每一章应另起页。",
		"正文部分可从另页右页开始，每一章可另起页。",
		"正文部分应从另页右页开始的实验组用于比较阅读速度，每一章应另起页的效果另行分析。",
	} {
		t.Run(text, func(t *testing.T) {
			profile, err := Extract(rightPageRequirementTemplate(t, text, "这是普通正文样例。"))
			if err != nil {
				t.Fatalf("Extract(%q) error = %v", text, err)
			}
			if body := profile.Sections["body_start"]; body.SectionBreakType != "nextPage" {
				t.Errorf("Extract(%q).Sections[body_start] = %+v, want sample nextPage without mandatory right-page promotion", text, body)
			}
			if chapter := profile.Sections["heading_1"]; chapter.PageBreakBefore {
				t.Errorf("Extract(%q).Sections[heading_1] = %+v, want no mandatory chapter page break", text, chapter)
			}
		})
	}
}

func TestExtractRightPageRequirementDoesNotPromoteBodyQuotation(t *testing.T) {
	profile, err := Extract(rightPageRequirementTemplate(t, "", explicitRightPageBodyRequirement))
	if err != nil {
		t.Fatalf("Extract(body quotation %q) error = %v", explicitRightPageBodyRequirement, err)
	}
	if body := profile.Sections["body_start"]; body.SectionBreakType != "nextPage" || profile.Sections["heading_1"].PageBreakBefore {
		t.Errorf("Extract(body quotation %q).Sections = %+v, want original nextPage and no guide-derived chapter pagination", explicitRightPageBodyRequirement, profile.Sections)
	}
}

func TestExtractArchivedRightPageBodyRequirement(t *testing.T) {
	path := os.Getenv("PAPER_RIGHT_PAGE_TEMPLATE")
	if path == "" {
		t.Skip("set PAPER_RIGHT_PAGE_TEMPLATE to the archived template for the source-bound extraction check")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", path, err)
	}
	const sourceSHA = "2e8a23c8664122220129de83099816a207c7a7c8187c6311cef116c702e41dec"
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != sourceSHA {
		t.Fatalf("ReadFile(%q) SHA256 = %q, want archived requirement source %q", path, got, sourceSHA)
	}
	profile, err := Extract(path)
	if err != nil {
		t.Fatalf("Extract(%q) error = %v", path, err)
	}
	if body := profile.Sections["body_start"]; body.SectionBreakType != "oddPage" || !body.SectionBreak || !strings.Contains(body.DetectedFrom, explicitRightPageBodyRequirement) {
		t.Errorf("Extract(%q).Sections[body_start] = %+v, want source-backed oddPage body start", path, body)
	}
	if chapter := profile.Sections["heading_1"]; !chapter.PageBreakBefore {
		t.Errorf("Extract(%q).Sections[heading_1] = %+v, want explicit every-chapter page break", path, chapter)
	}
}
