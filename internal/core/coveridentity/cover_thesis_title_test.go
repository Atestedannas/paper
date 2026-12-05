package coveridentity

import (
	"strings"
	"testing"
)

func titleFixture() string {
	p := func(id, text string) string {
		return `<w:p w14:paraId="` + id + `"><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	return `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` + p("AB000001", "本科生毕业设计（论文）") + p("AB000002", "输电系统建模与控制策略研究") + p("AB000003", "Research on Power Transmission Control") + p("AB000004", "作者：某某") + p("AB000005", "毕业设计（论文）原创性声明") + p("AB000006", "输电系统建模与控制策略研究") + `</w:body></w:document>`
}

func TestCoverTitleIdentityRejectsAmbiguityAndProtectedContent(t *testing.T) {
	base := titleFixture()
	doc, err := Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	targets := Targets(doc)
	if len(targets) != 2 {
		t.Fatalf("Targets(valid cover)=%+v, want 2", targets)
	}
	for name, changed := range map[string]string{
		"duplicate ID":            strings.Replace(base, `AB000006`, `AB000002`, 1),
		"moved after declaration": strings.Replace(base, "本科生毕业设计（论文）", "毕业设计（论文）原创性声明", 1),
		"different text":          strings.Replace(base, "输电系统建模与控制策略研究", "输电系统建模与控制策略分析", 1),
		"field":                   strings.Replace(base, `<w:t>输电系统`, `<w:fldChar w:fldCharType="begin"/><w:t>输电系统`, 1),
		"revision":                strings.Replace(base, `<w:t>输电系统建模与控制策略研究</w:t>`, `<w:ins><w:t>输电系统建模与控制策略研究</w:t></w:ins>`, 1),
		"math":                    strings.Replace(base, `<w:t>输电系统`, `<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"/><w:t>输电系统`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			current, err := Parse(changed)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Rebind(current, targets[0]); err == nil {
				t.Errorf("Rebind(%s)=nil, want refusal", name)
			}
		})
	}
	inserted := strings.Replace(base, `<w:body>`, `<w:body><w:p><w:r><w:t>学校名称</w:t></w:r></w:p>`, 1)
	current, err := Parse(inserted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Rebind(current, targets[0]); err != nil {
		t.Errorf("Rebind(unrelated insertion)=%v, want stable identity", err)
	}
}

func TestCoverTitleBannerAndNestedTableIdentity(t *testing.T) {
	if IsBanner("毕业论文自动校正系统的设计与研究") {
		t.Error("IsBanner(actual research title)=true, want false")
	}
	base := titleFixture()
	nested := strings.Replace(base, `<w:body>`, `<w:body><w:tbl><w:tr><w:tc><w:p w14:paraId="AD000001"><w:r><w:t>封面学校名称</w:t></w:r></w:p>`, 1)
	nested = strings.Replace(nested, `</w:body>`, `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>内层作者表</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:tc></w:tr></w:tbl></w:body>`, 1)
	doc, err := Parse(nested)
	if err != nil {
		t.Fatal(err)
	}
	got := Targets(doc)
	if len(got) != 2 || got[0].Container != "table_cell" || !strings.Contains(got[0].Path, "/tbl[1]/tr[1]/tc[1]/p[3]") {
		t.Errorf("Targets(nested cover)=%+v, want native cell path and two titles", got)
	}
}

func TestCoverTitleRebindRequiresOriginalCellAnchorAndCoverBoundary(t *testing.T) {
	base := titleFixture()
	start, end := strings.Index(base, "<w:body>")+len("<w:body>"), strings.Index(base, `</w:body>`)
	block := base[start:strings.Index(base, `<w:p w14:paraId="AB000005"`)]
	p := func(id, text string) string {
		return `<w:p w14:paraId="` + id + `"><w:r><w:t>` + text + `</w:t></w:r></w:p>`
	}
	table := func(contents string) string { return `<w:tbl><w:tr><w:tc>` + contents + `</w:tc></w:tr></w:tbl>` }
	wrap := func(contents string) string { return base[:start] + contents + base[end:] }
	anchor, other := p("AD000001", "封面院校名称"), p("AD000002", "另一张表单")
	source, err := Parse(wrap(table(anchor+block) + table(other)))
	if err != nil {
		t.Fatal(err)
	}
	targets := Targets(source)
	if len(targets) != 2 {
		t.Fatalf("source targets=%+v, want 2", targets)
	}
	for name, changed := range map[string]string{
		"group moved to other table": wrap(table(anchor) + table(other+block)),
		"group after body chapter":   wrap(p("AD000003", "1 Introduction") + table(anchor+block)),
		"foreign body ancestor":      strings.ReplaceAll(wrap(table(anchor+block)), "w:body", "x:body"),
		"foreign cell ancestor":      strings.ReplaceAll(wrap(table(anchor+block)), "w:tc", "x:tc"),
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := Parse(changed)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Rebind(doc, targets[0]); err == nil {
				t.Fatal("unsafe move/foreign ancestry accepted")
			}
		})
	}
	doc, err := Parse(wrap(table(p("AD000004", "新增无关封面注记")+anchor+block) + table(other)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Rebind(doc, targets[0]); err != nil {
		t.Fatalf("stable anchor after insertion: %v", err)
	}
}

func TestCoverTitleOnlyIsolatedDecorativeVMLLineIsSafe(t *testing.T) {
	base := titleFixture()
	line := `<w:r><w:pict><v:line xmlns:v="urn:schemas-microsoft-com:vml" id="line" from="0,0" to="1,0"/></w:pict></w:r>`
	for name, decoration := range map[string]string{
		"isolated line":              line,
		"image payload":              strings.Replace(line, `<v:line`, `<v:imagedata`, 1),
		"line child":                 strings.Replace(line, `to="1,0"/>`, `to="1,0"><v:fill/></v:line>`, 1),
		"line with text in same run": strings.Replace(line, `</w:r>`, `<w:t>附带文本</w:t></w:r>`, 1),
		"drawing":                    `<w:r><w:drawing/></w:r>`,
	} {
		t.Run(name, func(t *testing.T) {
			changed := strings.Replace(base, `</w:t></w:r></w:p><w:p w14:paraId="AB000003"`, `</w:t></w:r>`+decoration+`</w:p><w:p w14:paraId="AB000003"`, 1)
			doc, err := Parse(changed)
			if err != nil {
				t.Fatal(err)
			}
			got := len(Targets(doc)) == 2
			if got != (name == "isolated line") {
				t.Fatalf("trusted=%v, want %v", got, name == "isolated line")
			}
		})
	}
}
