package verify

import (
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestVerifierProtectsCodeBoxesFormulasAndVMergeCells(t *testing.T) {
	profile := &templateprofile.Profile{
		RulePack: templateprofile.RulePack{TableStyle: "three-line"},
		Styles: map[string]templateprofile.StyleRule{
			"table_body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontSizeHalfPt: "21",
				Alignment:      "center",
			},
		},
	}

	t.Run("skips_codebox_dotted_and_formula_tables", func(t *testing.T) {
		doc := `<w:document><w:body>` +
			`<w:tbl><w:tblPr><w:tblBorders><w:top w:val="dotted" w:sz="4"/><w:left w:val="dotted" w:sz="4"/></w:tblBorders></w:tblPr><w:tr><w:tc><w:p><w:r><w:t>public function test() {}</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`<w:tbl><w:tblPr><w:tblBorders><w:top w:val="dotted" w:sz="4"/><w:left w:val="dotted" w:sz="4"/><w:insideH w:val="single" w:sz="6"/></w:tblBorders></w:tblPr><w:tr><w:tc><w:p><w:r><w:t>&lt;div class="row"&gt;</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>&lt;/div&gt;</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`<w:tbl><w:tr><w:tc><w:p><m:oMath><m:t>x=1</m:t></m:oMath></w:p></w:tc><w:tc><w:p><w:r><w:t>(1-1)</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`</w:body></w:document>`

		var res Result
		addTableFormattingIssues(doc, &res, profile)
		if len(res.RepairableIssues) != 0 {
			t.Fatalf("expected 0 repairable issues for codebox/formula tables, got %+v", res.RepairableIssues)
		}
	})

	t.Run("skips_empty_vmerge_placeholder_cells_in_data_table", func(t *testing.T) {
		doc := `<w:document><w:body>` +
			`<w:tbl><w:tblPr><w:jc w:val="center"/><w:tblW w:w="9070" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="12"/><w:bottom w:val="single" w:sz="12"/><w:insideH w:val="single" w:sz="6"/><w:left w:val="nil"/><w:right w:val="nil"/><w:insideV w:val="nil"/></w:tblBorders></w:tblPr>` +
			`<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>模块</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>用例</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>登录</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>正确密码</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:tcPr><w:vMerge/></w:tcPr><w:p/></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>错误密码</w:t></w:r></w:p></w:tc></w:tr>` +
			`</w:tbl></w:body></w:document>`

		var res Result
		addTableFormattingIssues(doc, &res, profile)
		if len(res.RepairableIssues) != 0 {
			t.Fatalf("expected 0 repairable issues when vMerge cell is empty, got %+v", res.RepairableIssues)
		}
	})

	t.Run("retains_issues_for_real_broken_data_table", func(t *testing.T) {
		doc := `<w:document><w:body>` +
			`<w:tbl><w:tblPr><w:jc w:val="center"/><w:tblW w:w="9070" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="4"/><w:left w:val="single" w:sz="4"/><w:bottom w:val="single" w:sz="4"/><w:right w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr>` +
			`<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:r><w:sz w:val="28"/><w:t>标题</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>数值</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>100</w:t></w:r></w:p></w:tc></w:tr>` +
			`</w:tbl></w:body></w:document>`

		var res Result
		addTableFormattingIssues(doc, &res, profile)
		if !hasVerifyIssueKind(res.RepairableIssues, "table_three_line_format") || !hasVerifyIssueKind(res.RepairableIssues, "table_cell_style_mismatch") {
			t.Fatalf("expected three-line & cell style issues on real broken table, got %+v", res.RepairableIssues)
		}
	})

	t.Run("rejects_line_spacing_mismatch_against_template", func(t *testing.T) {
		p := &templateprofile.Profile{
			RulePack: templateprofile.RulePack{TableStyle: "three-line"},
			Styles: map[string]templateprofile.StyleRule{
				"table_body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Line: "400", LineRule: "exact"},
			},
		}
		doc := `<w:document><w:body>` +
			`<w:tbl><w:tblPr><w:jc w:val="center"/><w:tblW w:w="9070" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="12"/><w:bottom w:val="single" w:sz="12"/><w:insideH w:val="single" w:sz="6"/><w:left w:val="nil"/><w:right w:val="nil"/><w:insideV w:val="nil"/></w:tblBorders></w:tblPr>` +
			`<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:pPr><w:spacing w:line="240" w:lineRule="auto"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>指标</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:spacing w:line="240" w:lineRule="auto"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>值</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:p><w:pPr><w:spacing w:line="240" w:lineRule="auto"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>结果</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:spacing w:line="240" w:lineRule="auto"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:ascii="Times New Roman" w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>1</w:t></w:r></w:p></w:tc></w:tr>` +
			`</w:tbl></w:body></w:document>`
		var res Result
		addTableFormattingIssues(doc, &res, p)
		if !hasVerifyIssueKind(res.RepairableIssues, "table_cell_style_mismatch") {
			t.Fatalf("expected table_cell_style_mismatch when cell line=240 != 400, got %+v", res.RepairableIssues)
		}
	})

	t.Run("font_slot_applies_by_script_and_allows_prose_left_alignment", func(t *testing.T) {
		p := &templateprofile.Profile{
			RulePack: templateprofile.RulePack{TableStyle: "three-line"},
			Styles: map[string]templateprofile.StyleRule{
				"table_body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Line: "400", LineRule: "exact"},
			},
		}
		// 纯中文单元格仅含 eastAsia="宋体"、用例表（含 vMerge）内 >=16 字文本允许 left 左对齐
		okDoc := `<w:document><w:body>` +
			`<w:tbl><w:tblPr><w:jc w:val="center"/><w:tblW w:w="9070" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="12"/><w:bottom w:val="single" w:sz="12"/><w:insideH w:val="single" w:sz="6"/><w:left w:val="nil"/><w:right w:val="nil"/><w:insideV w:val="nil"/></w:tblBorders></w:tblPr>` +
			`<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>模块名称</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>预期输出</w:t></w:r></w:p></w:tc></w:tr>` +
			`<w:tr><w:tc><w:tcPr><w:vMerge w:val="restart"/></w:tcPr><w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:jc w:val="center"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>用户管理</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:spacing w:line="400" w:lineRule="exact"/><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="21"/></w:rPr><w:t>点击保存后提示成功且返回列表页面查看最新结果</w:t></w:r></w:p></w:tc></w:tr>` +
			`</w:tbl></w:body></w:document>`
		var okRes Result
		addTableFormattingIssues(okDoc, &okRes, p)
		if len(okRes.RepairableIssues) != 0 {
			t.Fatalf("expected 0 issues for valid script-gated & prose-left cells, got %+v", okRes.RepairableIssues)
		}

		// 含 ASCII 数字的单元格若缺 w:ascii 仍报错；普通短文本数据单元格未居中仍报错
		badDoc := strings.Replace(okDoc, `>用户管理<`, `>Module1<`, 1)
		var badRes Result
		addTableFormattingIssues(badDoc, &badRes, p)
		if !hasVerifyIssueKind(badRes.RepairableIssues, "table_cell_style_mismatch") {
			t.Fatalf("expected table_cell_style_mismatch when ASCII cell lacks Times New Roman, got %+v", badRes.RepairableIssues)
		}

		shortLeftDoc := strings.Replace(okDoc, `点击保存后提示成功且返回列表页面查看最新结果`, `成功`, 1)
		var shortLeftRes Result
		addTableFormattingIssues(shortLeftDoc, &shortLeftRes, p)
		if !hasVerifyIssueKind(shortLeftRes.RepairableIssues, "table_cell_style_mismatch") {
			t.Fatalf("expected table_cell_style_mismatch for short non-prose cell aligned left, got %+v", shortLeftRes.RepairableIssues)
		}
	})

	t.Run("skips_frontmatter_signature_and_defense_admin_tables", func(t *testing.T) {
		p := &templateprofile.Profile{
			RulePack: templateprofile.RulePack{TableStyle: "three-line"},
			Styles: map[string]templateprofile.StyleRule{
				"table_body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "21", Alignment: "center", Line: "400", LineRule: "exact"},
			},
		}
		adminDoc := `<w:document><w:body>` +
			`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>作者签名：</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>导师签名：</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>答辩情况</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>答辩委员会意见</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
			`</w:body></w:document>`
		var res Result
		addTableFormattingIssues(adminDoc, &res, p)
		if hasVerifyIssueKind(res.RepairableIssues, "table_cell_style_mismatch") || hasVerifyIssueKind(res.RepairableIssues, "table_three_line_format") {
			t.Fatalf("frontmatter signature/defense admin tables should be protected, got %+v", res.RepairableIssues)
		}
	})

	t.Run("honors_mutation_ledger_approved_wide_table_shrink_only", func(t *testing.T) {
		p := &templateprofile.Profile{
			RulePack: templateprofile.RulePack{TableStyle: "three-line"},
			Styles: map[string]templateprofile.StyleRule{
				"table_body": {FontEastAsia: "宋体", FontASCII: "Times New Roman", FontSizeHalfPt: "24", Alignment: "center", Line: "240", LineRule: "auto"},
			},
		}
		makeTbl := func(sz string) string {
			return `<w:tbl><w:tblPr><w:jc w:val="center"/><w:tblW w:type="dxa" w:w="8000"/><w:tblLayout w:type="fixed"/><w:tblBorders><w:top w:val="single" w:sz="12"/><w:bottom w:val="single" w:sz="12"/></w:tblBorders></w:tblPr>` +
				`<w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/></w:tblGrid>` +
				`<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:tcPr><w:tcBorders><w:bottom w:val="single" w:sz="6"/></w:tcBorders></w:tcPr><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>列1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>列2</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>列3</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>列4</w:t></w:r></w:p></w:tc></w:tr>` +
				`<w:tr><w:tc><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>值1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>值2</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>值3</w:t></w:r></w:p></w:tc><w:tc><w:p><w:pPr><w:jc w:val="center"/><w:spacing w:line="240" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/><w:sz w:val="` + sz + `"/></w:rPr><w:t>值4</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
		}
		doc := `<w:document><w:body>` + makeTbl("18") + `</w:body></w:document>`

		// 未核准的 4 列表擅自降为 18 必须拦截
		var resUnapproved Result
		addTableFormattingIssuesWithLedger(doc, &resUnapproved, p, repaircontract.NewMutationLedger())
		if !hasVerifyIssueKind(resUnapproved.RepairableIssues, "table_cell_style_mismatch") {
			t.Fatalf("expected unapproved 4-col sz=18 table to trigger table_cell_style_mismatch")
		}

		// 经 MutationLedger 核准后应放行
		ledger := repaircontract.NewMutationLedger()
		ledger.RecordWideTableShrink(0, "18", "overflow_clamp_test")
		var resApproved Result
		addTableFormattingIssuesWithLedger(doc, &resApproved, p, ledger)
		if hasVerifyIssueKind(resApproved.RepairableIssues, "table_cell_style_mismatch") {
			t.Fatalf("expected ledger-approved wide table shrink to pass, got %+v", resApproved.RepairableIssues)
		}
	})
}
