package templateprofile

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNormativeRunningMarginExtraction(t *testing.T) {
	t.Run("extracts_header_and_footer_cm_despite_other_clause_uncertainties", func(t *testing.T) {
		p := &Profile{
			PageSetup: PageSetupRule{HeaderMarginTwips: "851", FooterMarginTwips: "992"},
			Styles:    map[string]StyleRule{},
		}
		guide := []paragraph{
			{Text: "(1)页面设置：页边距设置：上、下、左、右页边距均为2.5cm。页眉：1.6cm，页眉从摘要页开始。页脚：2.1cm，从主体部分（引言或绪论）开始。"},
		}
		applyNormativeLayout(p, guide, nil)
		if p.PageSetup.HeaderMarginTwips != "907" || p.PageSetup.FooterMarginTwips != "1191" {
			t.Fatalf("got header=%q footer=%q, want 907 / 1191", p.PageSetup.HeaderMarginTwips, p.PageSetup.FooterMarginTwips)
		}
	})

	t.Run("extracts_chinese_unit_centimeters", func(t *testing.T) {
		p := &Profile{
			Styles: map[string]StyleRule{},
		}
		guide := []paragraph{
			{Text: "2. 页眉：1.5厘米，0.5磅双线分割。"},
			{Text: "3. 页脚：1.75厘米，插入宋体小五号字居中排列。"},
		}
		applyNormativeLayout(p, guide, nil)
		if p.PageSetup.HeaderMarginTwips != "851" || p.PageSetup.FooterMarginTwips != "992" {
			t.Fatalf("got header=%q footer=%q, want 851 / 992", p.PageSetup.HeaderMarginTwips, p.PageSetup.FooterMarginTwips)
		}
	})

	t.Run("skips_uncertain_or_conflicting_margins", func(t *testing.T) {
		p := &Profile{
			PageSetup: PageSetupRule{HeaderMarginTwips: "851", FooterMarginTwips: "992"},
			Styles:    map[string]StyleRule{},
		}
		guide := []paragraph{
			{Text: "页眉建议1.6cm，页脚：2.0cm或2.2cm。"},
		}
		applyNormativeLayout(p, guide, nil)
		if p.PageSetup.HeaderMarginTwips != "851" || p.PageSetup.FooterMarginTwips != "992" {
			t.Fatalf("uncertain margins must not override existing values, got %q / %q", p.PageSetup.HeaderMarginTwips, p.PageSetup.FooterMarginTwips)
		}

		guideConflict := []paragraph{
			{Text: "页眉：1.5cm。"},
			{Text: "页眉：1.8cm。"},
		}
		applyNormativeLayout(p, guideConflict, nil)
		if p.PageSetup.HeaderMarginTwips != "851" {
			t.Fatalf("conflicting margins must not override existing value, got %q", p.PageSetup.HeaderMarginTwips)
		}
	})

	t.Run("real_cq_template_extracts_body_running_margins", func(t *testing.T) {
		tplPath := filepath.Join("..", "..", "..", "uploads", "cq", "template.docx")
		if _, err := os.Stat(tplPath); err != nil {
			t.Skipf("real CQ template unavailable: %v", err)
		}
		profile, err := Build(context.Background(), tplPath, Options{})
		if err != nil {
			t.Fatalf("Build(%s) error = %v", tplPath, err)
		}
		if profile.PageSetup.HeaderMarginTwips != "907" || profile.PageSetup.FooterMarginTwips != "1191" {
			t.Fatalf("CQ template PageSetup header/footer = %q/%q, want 907/1191", profile.PageSetup.HeaderMarginTwips, profile.PageSetup.FooterMarginTwips)
		}
	})
}
