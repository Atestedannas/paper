package templateapply

import "testing"

func TestExtractQuickCoverSlotsAndResolveHeaderPlaceholders(t *testing.T) {
	// 纯段落封面提取
	paraCoverXML := `<w:document><w:body>` +
		`<w:p><w:r><w:t>题目：基于 Deep Learning 的格式审查</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>学院：计算机工程学院</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>专业：软件工程__</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>2026年5月</w:t></w:r></w:p>` +
		`</w:body></w:document>`

	meta := extractQuickCoverSlotsFromDocXML(paraCoverXML)
	if meta.FullTitle != "基于 Deep Learning 的格式审查" || meta.College != "计算机工程学院" || meta.Major != "软件工程" || meta.DateText != "2026年5月" {
		t.Fatalf("unexpected paragraph cover metadata: %+v", meta)
	}

	got := resolveStaticTemplateHeaderText("某某学院 202X届 XXX专业 本科毕业论文/设计 - 论文题目", meta)
	want := "计算机工程学院 2026届 软件工程专业本科毕业论文 - 基于 Deep Learning 的格式审查"
	if got != want {
		t.Fatalf("resolveStaticTemplateHeaderText() = %q, want %q", got, want)
	}

	// 英文单词间单空格必须保留
	gotEN := resolveStaticTemplateHeaderText("Chongqing University 202X届", meta)
	if gotEN != "Chongqing University 2026届" {
		t.Fatalf("expected English word spaces preserved, got %q", gotEN)
	}

	// 表格封面提取题目/学院/专业
	tblCoverXML := `<w:document><w:body><w:tbl>` +
		`<w:tr><w:tc><w:p><w:r><w:t>论文题目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>智能排版系统设计</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>学 院</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>信息学院</w:t></w:r></w:p></w:tc></w:tr>` +
		`<w:tr><w:tc><w:p><w:r><w:t>专 业</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>物联网工程</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl><w:p><w:r><w:t>2025年6月</w:t></w:r></w:p></w:body></w:document>`
	tblMeta := extractQuickCoverSlotsFromDocXML(tblCoverXML)
	if tblMeta.FullTitle != "智能排版系统设计" || tblMeta.College != "信息学院" || tblMeta.Major != "物联网工程" {
		t.Fatalf("unexpected table cover metadata: %+v", tblMeta)
	}
}
