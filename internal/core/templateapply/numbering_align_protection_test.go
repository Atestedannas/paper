package templateapply

import (
	"strings"
	"testing"
)

func TestRewriteSimpleParagraphProtectsRichInlineObjects(t *testing.T) {
	transform := func(s string) (string, bool) {
		return strings.ReplaceAll(s, "【1】", "[1]"), strings.Contains(s, "【1】")
	}

	cases := []struct {
		name string
		xml  string
	}{
		{
			name: "hyperlink",
			xml:  `<w:p><w:r><w:t>【1】参考 </w:t></w:r><w:hyperlink r:id="rId5"><w:r><w:t>https://example.org</w:t></w:r></w:hyperlink></w:p>`,
		},
		{
			name: "revision_ins",
			xml:  `<w:p><w:ins w:id="1"><w:r><w:t>【1】新增文献</w:t></w:r></w:ins></w:p>`,
		},
		{
			name: "revision_del",
			xml:  `<w:p><w:r><w:t>【1】</w:t></w:r><w:del w:id="2"><w:r><w:delText>旧文本</w:delText></w:r></w:del></w:p>`,
		},
		{
			name: "comment_range",
			xml:  `<w:p><w:commentRangeStart w:id="3"/><w:r><w:t>【1】批注段落</w:t></w:r><w:commentRangeEnd w:id="3"/></w:p>`,
		},
		{
			name: "sdt",
			xml:  `<w:p><w:sdt><w:sdtContent><w:r><w:t>【1】控件段落</w:t></w:r></w:sdtContent></w:sdt></w:p>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, _, _, changed := rewriteSimpleParagraphPreservingBookmarks(tc.xml, transform)
			if changed {
				t.Fatalf("expected %s paragraph skipped, got changed output: %s", tc.name, out)
			}
			if out != tc.xml {
				t.Fatalf("expected %s paragraph preserved verbatim", tc.name)
			}
		})
	}

	// 普通段落仍应正常规范化
	plain := `<w:p><w:r><w:t>【1】普通参考文献条目</w:t></w:r></w:p>`
	out, _, after, changed := rewriteSimpleParagraphPreservingBookmarks(plain, transform)
	if !changed || after != "[1]普通参考文献条目" || !strings.Contains(out, "[1]普通参考文献条目") {
		t.Fatalf("expected plain paragraph normalized, changed=%v after=%q out=%s", changed, after, out)
	}

	// 多 Run 混排（例如英文期刊斜体）就地替换【1】→[1]，同时 100% 保留斜体 Run
	mixed := `<w:p><w:r><w:t>【1】Smith A. </w:t></w:r><w:r><w:rPr><w:i/></w:rPr><w:t>Nature</w:t></w:r><w:r><w:t>, 2024.</w:t></w:r></w:p>`
	outMixed, _, afterMixed, changedMixed := rewriteSimpleParagraphPreservingBookmarks(mixed, transform)
	if !changedMixed || afterMixed != "[1]Smith A. Nature, 2024." || !strings.Contains(outMixed, `<w:r><w:rPr><w:i/></w:rPr><w:t>Nature</w:t></w:r>`) {
		t.Fatalf("expected mixed-rPr paragraph updated in place keeping italic run, changed=%v after=%q out=%s", changedMixed, afterMixed, outMixed)
	}

	// 【 与 】 各自完全落在不同 rPr 的 Run 内，LCS 拆分后就地替换且各自完整保留原 rPr
	mixedCross := `<w:p><w:r><w:t>【</w:t></w:r><w:r><w:rPr><w:i/></w:rPr><w:t>1】</w:t></w:r><w:r><w:t>Nature</w:t></w:r></w:p>`
	outCross, _, afterCross, chCross := rewriteSimpleParagraphPreservingBookmarks(mixedCross, transform)
	if !chCross || afterCross != "[1]Nature" || !strings.Contains(outCross, `<w:r><w:t>[</w:t></w:r><w:r><w:rPr><w:i/></w:rPr><w:t>1]</w:t></w:r><w:r><w:t>Nature</w:t></w:r>`) {
		t.Fatalf("expected split bracket edit to preserve italic rPr in place, changed=%v out=%s", chCross, outCross)
	}
	// 真正横跨不同 rPr 的连续替换编辑块必须 fail-closed 跳过
	crossSpanTransform := func(s string) (string, bool) {
		return strings.ReplaceAll(s, "【1】", "X"), strings.Contains(s, "【1】")
	}
	if outSpan, _, _, chSpan := rewriteSimpleParagraphPreservingBookmarks(mixedCross, crossSpanTransform); chSpan || outSpan != mixedCross {
		t.Fatalf("expected cross-rPr contiguous edit skipped, changed=%v out=%s", chSpan, outSpan)
	}

	// 多 Run 但全部文本 Run 共享完全相同的 rPr（拼写拆 Run）仍应正常规范化
	sameRPr := `<w:p><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>【1】</w:t></w:r><w:r><w:rPr><w:sz w:val="21"/></w:rPr><w:t>张三. 论文[J].</w:t></w:r></w:p>`
	outSame, _, afterSame, changedSame := rewriteSimpleParagraphPreservingBookmarks(sameRPr, transform)
	if !changedSame || afterSame != "[1]张三. 论文[J]." || !strings.Contains(outSame, `<w:sz w:val="21"/>`) {
		t.Fatalf("expected uniform-rPr split runs normalized, changed=%v after=%q out=%s", changedSame, afterSame, outSame)
	}

	// Run 内含 tab / br / cr / sym 时必须跳过，避免重建丢子元素
	for _, tc := range []struct {
		name string
		xml  string
	}{
		{name: "run_tab", xml: `<w:p><w:r><w:tab/><w:t>【1】含制表符条目</w:t></w:r></w:p>`},
		{name: "run_br", xml: `<w:p><w:r><w:t>【1】第一行</w:t><w:br/><w:t>第二行</w:t></w:r></w:p>`},
		{name: "run_cr", xml: `<w:p><w:r><w:cr/><w:t>【1】含回车</w:t></w:r></w:p>`},
		{name: "run_sym", xml: `<w:p><w:r><w:sym w:font="Wingdings" w:char="F06C"/><w:t>【1】符号</w:t></w:r></w:p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, _, _, ch := rewriteSimpleParagraphPreservingBookmarks(tc.xml, transform)
			if ch || out != tc.xml {
				t.Fatalf("expected %s skipped, changed=%v out=%s", tc.name, ch, out)
			}
		})
	}

	// 局部书签：编辑完全位于书签外/内时就地改写且书签原位不动；编辑横跨书签边界时必须跳过
	partialStart := `<w:p><w:r><w:t>【1】</w:t></w:r><w:bookmarkStart w:id="9" w:name="bm9"/><w:r><w:t>局部内容</w:t></w:r><w:bookmarkEnd w:id="9"/></w:p>`
	outPS, _, afterPS, chPS := rewriteSimpleParagraphPreservingBookmarks(partialStart, transform)
	if !chPS || afterPS != "[1]局部内容" || !strings.Contains(outPS, `<w:r><w:t>[1]</w:t></w:r><w:bookmarkStart w:id="9" w:name="bm9"/><w:r><w:t>局部内容</w:t></w:r><w:bookmarkEnd w:id="9"/>`) {
		t.Fatalf("expected partialStart updated in place keeping bookmark position, changed=%v out=%s", chPS, outPS)
	}
	partialEnd := `<w:p><w:bookmarkStart w:id="10" w:name="bm10"/><w:r><w:t>【1】前部</w:t></w:r><w:bookmarkEnd w:id="10"/><w:r><w:t>后部</w:t></w:r></w:p>`
	outPE, _, afterPE, chPE := rewriteSimpleParagraphPreservingBookmarks(partialEnd, transform)
	if !chPE || afterPE != "[1]前部后部" || !strings.Contains(outPE, `<w:bookmarkStart w:id="10" w:name="bm10"/><w:r><w:t>[1]前部</w:t></w:r><w:bookmarkEnd w:id="10"/><w:r><w:t>后部</w:t></w:r>`) {
		t.Fatalf("expected partialEnd updated in place keeping bookmark position, changed=%v out=%s", chPE, outPE)
	}
	crossBM := `<w:p><w:r><w:t>【</w:t></w:r><w:bookmarkStart w:id="12" w:name="bm12"/><w:r><w:t>1】跨书签</w:t></w:r><w:bookmarkEnd w:id="12"/></w:p>`
	// LCS 将 【→[ 与 】→] 各自原地替换，书签位置 100% 保持原位
	outCrossBM, _, afterCrossBM, chCrossBM := rewriteSimpleParagraphPreservingBookmarks(crossBM, transform)
	if !chCrossBM || afterCrossBM != "[1]跨书签" || !strings.Contains(outCrossBM, `<w:r><w:t>[</w:t></w:r><w:bookmarkStart w:id="12" w:name="bm12"/><w:r><w:t>1]跨书签</w:t></w:r><w:bookmarkEnd w:id="12"/>`) {
		t.Fatalf("expected split bracket edit to preserve bookmark position, changed=%v out=%s", chCrossBM, outCrossBM)
	}
	// 真正横跨书签边界的连续替换编辑块必须 fail-closed 跳过
	if outCrossBMSpan, _, _, chCrossBMSpan := rewriteSimpleParagraphPreservingBookmarks(crossBM, crossSpanTransform); chCrossBMSpan || outCrossBMSpan != crossBM {
		t.Fatalf("expected cross-bookmark contiguous edit skipped, changed=%v out=%s", chCrossBMSpan, outCrossBMSpan)
	}
	fullBM := `<w:p><w:pPr><w:tabs><w:tab w:val="right" w:pos="9000"/></w:tabs><w:rPr><w:b/></w:rPr></w:pPr><w:bookmarkStart w:id="11" w:name="bm11"/><w:r><w:t>【1】整段书签</w:t></w:r><w:bookmarkEnd w:id="11"/></w:p>`
	outBM, _, afterBM, chBM := rewriteSimpleParagraphPreservingBookmarks(fullBM, transform)
	if !chBM || afterBM != "[1]整段书签" || !strings.Contains(outBM, `name="bm11"`) || strings.Contains(outBM, `<w:r><w:rPr><w:b/></w:rPr>`) {
		t.Fatalf("expected full-paragraph bookmark rewritten without leaking pPr/rPr into run, changed=%v after=%q out=%s", chBM, afterBM, outBM)
	}

	// 跨 rPr 边界仅删除常规 run 开头的冗余空白：应保留加粗标签 run 并在常规 run 内原地消除空白
	kwCross := `<w:p><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">关键词： </w:t></w:r><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr><w:t xml:space="preserve">  机器学习；深度学习</w:t></w:r></w:p>`
	outKW, _, afterKW, chKW := rewriteSimpleParagraphPreservingBookmarks(kwCross, func(vis string) (string, bool) {
		return "关键词：机器学习；深度学习", true
	})
	if !chKW || afterKW != "关键词：机器学习；深度学习" || !strings.Contains(outKW, `<w:rPr><w:b/></w:rPr>`) || !strings.Contains(outKW, `<w:rPr><w:rFonts w:eastAsia="宋体"/></w:rPr>`) {
		t.Fatalf("expected cross-rPr whitespace trim preserving both runs' rPr, changed=%v after=%q out=%s", chKW, afterKW, outKW)
	}
}
