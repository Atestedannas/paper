package service

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func writeGuardTestDocx(t *testing.T, path string, bodyInner string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create docx: %v", err)
	}
	zw := zip.NewWriter(f)
	files := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"/>`,
		"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"><w:body>` +
			bodyInner + `<w:sectPr/></w:body></w:document>`,
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
}

func testBodyProfile() *templateprofile.Profile {
	return &templateprofile.Profile{
		Styles: map[string]templateprofile.StyleRule{
			"body": {
				FontEastAsia:   "宋体",
				FontASCII:      "Times New Roman",
				FontHAnsi:      "Times New Roman",
				FontSizeHalfPt: "24",
				Alignment:      "both",
				Line:           "360",
				LineRule:       "auto",
			},
		},
	}
}

func TestApplyVisualRepairsWithGuardsRollbackOnParagraphCountChange(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "paper.docx")
	origBody := `<w:p w14:paraId="11111111"><w:pPr><w:jc w:val="both"/><w:spacing w:line="360" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>正文第一段</w:t></w:r></w:p>`
	writeGuardTestDocx(t, docPath, origBody)
	origBytes, _ := os.ReadFile(docPath)

	astSnap, err := paperast.Extract(docPath)
	if err != nil {
		t.Fatalf("extract ast: %v", err)
	}
	if len(astSnap.Nodes) == 0 {
		t.Fatalf("expected at least 1 AST node")
	}
	assigns := []roleclassify.Assignment{{
		NodeID:     astSnap.Nodes[0].NodeID,
		Index:      astSnap.Nodes[0].Index,
		Text:       astSnap.Nodes[0].Text,
		Role:       "body",
		Confidence: 0.95,
	}}

	res, err := applyVisualRepairsWithGuards(context.Background(), docPath, testBodyProfile(), assigns,
		[]map[string]interface{}{{"node_id": assigns[0].NodeID, "action": "set_paragraph_alignment", "value": "left"}},
		func(path string, _ []map[string]interface{}) (int, error) {
			writeGuardTestDocx(t, path, origBody+`<w:p w14:paraId="22222222"><w:r><w:t>额外段落</w:t></w:r></w:p>`)
			return 1, nil
		},
	)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !res.RolledBack || res.Accepted {
		t.Fatalf("expected rollback on paragraph count change, got %+v", res)
	}
	afterBytes, _ := os.ReadFile(docPath)
	if string(afterBytes) != string(origBytes) {
		t.Fatalf("expected file restored verbatim after rollback")
	}
}

func TestApplyVisualRepairsWithGuardsRollbackOnStructureLoss(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "paper.docx")
	origBody := `<w:p w14:paraId="11111111"><w:bookmarkStart w:id="1" w:name="bm_1"/><w:r><w:t>带书签正文</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>`
	writeGuardTestDocx(t, docPath, origBody)
	origBytes, _ := os.ReadFile(docPath)

	astSnap, _ := paperast.Extract(docPath)
	assigns := []roleclassify.Assignment{{
		NodeID:     astSnap.Nodes[0].NodeID,
		Index:      astSnap.Nodes[0].Index,
		Text:       astSnap.Nodes[0].Text,
		Role:       "body",
		Confidence: 0.95,
	}}

	res, err := applyVisualRepairsWithGuards(context.Background(), docPath, testBodyProfile(), assigns,
		[]map[string]interface{}{{"action": "dummy"}},
		func(path string, _ []map[string]interface{}) (int, error) {
			writeGuardTestDocx(t, path, `<w:p w14:paraId="11111111"><w:r><w:t>带书签正文</w:t></w:r></w:p>`)
			return 1, nil
		},
	)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !res.RolledBack || !strings.Contains(res.RollbackReason, "结构") {
		t.Fatalf("expected rollback on bookmark loss, got %+v", res)
	}
	afterBytes, _ := os.ReadFile(docPath)
	if string(afterBytes) != string(origBytes) {
		t.Fatalf("expected file restored verbatim")
	}
}

func TestApplyVisualRepairsWithGuardsReappliesTemplateFormat(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "paper.docx")
	origBody := `<w:p w14:paraId="11111111"><w:pPr><w:jc w:val="both"/><w:spacing w:line="360" w:lineRule="auto"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman" w:hAnsi="Times New Roman"/><w:sz w:val="24"/></w:rPr><w:t>正文内容保持不变用于验证重压恢复模板格式。</w:t></w:r></w:p>`
	writeGuardTestDocx(t, docPath, origBody)

	profile := testBodyProfile()
	astSnap, _ := paperast.Extract(docPath)
	assigns := []roleclassify.Assignment{{
		NodeID:     astSnap.Nodes[0].NodeID,
		Index:      astSnap.Nodes[0].Index,
		Text:       astSnap.Nodes[0].Text,
		Role:       "body",
		Confidence: 0.95,
	}}
	if _, err := templateapply.ApplyRoleFormatPlan(context.Background(), docPath, profile, assigns); err != nil {
		t.Fatalf("seed apply: %v", err)
	}

	res, err := applyVisualRepairsWithGuards(context.Background(), docPath, profile, assigns,
		[]map[string]interface{}{{"action": "simulate_unioffice_resave"}},
		func(path string, _ []map[string]interface{}) (int, error) {
			// 模拟 unioffice 整体重存把字体改坏为黑体 28pt
			writeGuardTestDocx(t, path, `<w:p w14:paraId="11111111"><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>正文内容保持不变用于验证重压恢复模板格式。</w:t></w:r></w:p>`)
			return 1, nil
		},
	)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !res.Accepted || res.RolledBack {
		t.Fatalf("expected repair accepted after template reapply, got %+v", res)
	}
	issues, err := templateapply.ValidateRoleFormatPlan(context.Background(), docPath, profile, res.Assignments)
	if err != nil || len(issues) != 0 {
		t.Fatalf("expected 0 role format issues after reapply, got len=%d err=%v", len(issues), err)
	}
}

func TestVerifyFinalPostMutationDeliverable(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "paper.docx")
	tbl1 := `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>CellA</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	tbl2 := `<w:tbl><w:tr><w:tc><w:p><w:r><w:t>CellB</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	body := `<w:p w14:paraId="11111111"><w:bookmarkStart w:id="1" w:name="b1"/><w:r><w:t>正文段落内容保持不变。</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` + tbl1 + tbl2
	writeGuardTestDocx(t, docPath, body)

	profile := testBodyProfile()
	preAST, _ := paperast.Extract(docPath)
	var assigns []roleclassify.Assignment
	for _, n := range preAST.Nodes {
		if n.NodeType == "paragraph" && strings.Contains(n.Text, "正文段落") {
			assigns = append(assigns, roleclassify.Assignment{
				NodeID:     n.NodeID,
				Index:      n.Index,
				Text:       n.Text,
				Role:       "body",
				Confidence: 0.95,
			})
		}
	}
	_, _ = templateapply.ApplyRoleFormatPlan(context.Background(), docPath, profile, assigns)
	preAST, _ = paperast.Extract(docPath)
	preStruct, _ := repaircontract.CaptureStructure(docPath)

	contract := repaircontract.Contract{
		Blocked: []repaircontract.BlockedAction{{Action: "visible_content_rewrite"}},
	}

	// 场景 1：合并续表（减少表格个数但单元格内容守恒）-> 应放行
	mergedBody := `<w:p w14:paraId="11111111"><w:bookmarkStart w:id="1" w:name="b1"/><w:r><w:t>正文段落内容保持不变。</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>CellA</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>CellB</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	writeGuardTestDocx(t, docPath, mergedBody)
	_, _ = templateapply.ApplyRoleFormatPlan(context.Background(), docPath, profile, assigns)
	res1 := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
	verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
		OutputPath:      docPath,
		Profile:         profile,
		Contract:        contract,
		RoleAssignments: assigns,
		PreStruct:       preStruct,
		PreAST:          preAST,
		MergedTables:    true,
	}, &res1)
	if res1.Status != workflow.StatusVerifiedPass || !res1.VerifyResult.Passed {
		t.Fatalf("expected merged table with preserved content to pass, got status=%s fatal=%+v repairable=%+v",
			res1.Status, res1.VerifyResult.FatalIssues, res1.VerifyResult.RepairableIssues)
	}

	// 场景 2：后置修改丢失书签 + 篡改字体 -> 必须降级 manual_review 且记录 structure guard fatal
	writeGuardTestDocx(t, docPath, `<w:p w14:paraId="11111111"><w:r><w:rPr><w:rFonts w:eastAsia="黑体"/><w:sz w:val="28"/></w:rPr><w:t>正文段落内容保持不变。</w:t></w:r></w:p>`+tbl1+tbl2)
	res2 := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
	verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
		OutputPath:      docPath,
		Profile:         profile,
		Contract:        contract,
		RoleAssignments: assigns,
		PreStruct:       preStruct,
		PreAST:          preAST,
	}, &res2)
	if res2.Status != workflow.StatusManualReview || res2.VerifyResult.Passed || len(res2.VerifyResult.FatalIssues) == 0 {
		t.Fatalf("expected manual_review with fatal structure guard, got %+v", res2)
	}

	// 场景 3：合并续表（MergedTables=true）但故意丢弃 CellB -> 必须触发 post_mutation_content_guard
	droppedBody := `<w:p w14:paraId="11111111"><w:bookmarkStart w:id="1" w:name="b1"/><w:r><w:t>正文段落内容保持不变。</w:t></w:r><w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:tbl><w:tr><w:tc><w:p><w:r><w:t>CellA</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	writeGuardTestDocx(t, docPath, droppedBody)
	_, _ = templateapply.ApplyRoleFormatPlan(context.Background(), docPath, profile, assigns)
	res3 := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
	verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
		OutputPath:      docPath,
		Profile:         profile,
		Contract:        contract,
		RoleAssignments: assigns,
		PreStruct:       preStruct,
		PreAST:          preAST,
		MergedTables:    true,
	}, &res3)
	if res3.Status != workflow.StatusManualReview || res3.VerifyResult.Passed || len(res3.VerifyResult.FatalIssues) == 0 ||
		res3.VerifyResult.FatalIssues[0].Kind != "post_mutation_content_guard" {
		t.Fatalf("expected post_mutation_content_guard on dropped cell token, got %+v", res3)
	}
}

func TestApplyVisualRepairsWithGuardsErrorAndMissingBaseline(t *testing.T) {
	t.Run("repairErr sets RolledBack and restores file", func(t *testing.T) {
		dir := t.TempDir()
		docPath := filepath.Join(dir, "paper.docx")
		origBody := `<w:p w14:paraId="11111111"><w:r><w:t>正文</w:t></w:r></w:p>`
		writeGuardTestDocx(t, docPath, origBody)
		origBytes, _ := os.ReadFile(docPath)

		astSnap, err := paperast.Extract(docPath)
		if err != nil {
			t.Fatalf("extract ast: %v", err)
		}
		assigns := []roleclassify.Assignment{{
			NodeID: astSnap.Nodes[0].NodeID, Index: astSnap.Nodes[0].Index,
			Text: astSnap.Nodes[0].Text, Role: "body", Confidence: 0.95,
		}}

		res, err := applyVisualRepairsWithGuards(context.Background(), docPath, testBodyProfile(), assigns,
			[]map[string]interface{}{{"action": "boom"}},
			func(path string, _ []map[string]interface{}) (int, error) {
				_ = os.WriteFile(path, []byte("corrupted"), 0600)
				return 1, context.DeadlineExceeded
			},
		)
		if err == nil {
			t.Fatalf("expected repair error propagated")
		}
		if !res.RolledBack || res.Accepted || !strings.Contains(res.RollbackReason, "执行失败") {
			t.Fatalf("expected RolledBack=true with reason, got %+v", res)
		}
		afterBytes, _ := os.ReadFile(docPath)
		if string(afterBytes) != string(origBytes) {
			t.Fatalf("expected file restored verbatim on repairErr")
		}
	})

	t.Run("invalid baseline fails closed without calling applyFn", func(t *testing.T) {
		dir := t.TempDir()
		badPath := filepath.Join(dir, "broken.docx")
		if err := os.WriteFile(badPath, []byte("not a zip docx"), 0600); err != nil {
			t.Fatal(err)
		}
		called := false
		res, err := applyVisualRepairsWithGuards(context.Background(), badPath, testBodyProfile(), nil,
			[]map[string]interface{}{{"action": "noop"}},
			func(_ string, _ []map[string]interface{}) (int, error) {
				called = true
				return 1, nil
			},
		)
		if err != nil {
			t.Fatalf("expected conservative rollback without error, got %v", err)
		}
		if called {
			t.Fatalf("applyFn must not be called when baseline snapshots fail")
		}
		if !res.RolledBack || res.Accepted || res.RollbackReason == "" {
			t.Fatalf("expected fail-closed RolledBack result, got %+v", res)
		}
	})
}

func TestVerifyFinalPostMutationDeliverableFailClosedAndScopedTOC(t *testing.T) {
	contract := repaircontract.Contract{
		Blocked: []repaircontract.BlockedAction{{Action: "visible_content_rewrite"}},
	}

	t.Run("PreStructErr fails closed", func(t *testing.T) {
		dir := t.TempDir()
		docPath := filepath.Join(dir, "paper.docx")
		writeGuardTestDocx(t, docPath, `<w:p w14:paraId="11111111"><w:r><w:t>正文</w:t></w:r></w:p>`)
		preAST, _ := paperast.Extract(docPath)
		res := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
		verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
			OutputPath:   docPath,
			Contract:     contract,
			PreStructErr: os.ErrNotExist,
			PreAST:       preAST,
		}, &res)
		if res.Status != workflow.StatusManualReview || res.VerifyResult.Passed ||
			len(res.VerifyResult.FatalIssues) == 0 || res.VerifyResult.FatalIssues[0].Kind != "post_mutation_structure_guard" {
			t.Fatalf("expected fatal post_mutation_structure_guard when PreStructErr != nil, got %+v", res)
		}
	})

	t.Run("PreASTErr fails closed", func(t *testing.T) {
		dir := t.TempDir()
		docPath := filepath.Join(dir, "paper.docx")
		writeGuardTestDocx(t, docPath, `<w:p w14:paraId="11111111"><w:r><w:t>正文</w:t></w:r></w:p>`)
		preStruct, _ := repaircontract.CaptureStructure(docPath)
		res := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
		verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
			OutputPath: docPath,
			Contract:   contract,
			PreStruct:  preStruct,
			PreASTErr:  os.ErrNotExist,
		}, &res)
		if res.Status != workflow.StatusManualReview || res.VerifyResult.Passed ||
			len(res.VerifyResult.FatalIssues) == 0 || res.VerifyResult.FatalIssues[0].Kind != "post_mutation_content_guard" {
			t.Fatalf("expected fatal post_mutation_content_guard when PreASTErr != nil, got %+v", res)
		}
	})

	t.Run("RefreshedTOCPageCache allows toc_entry change but blocks cover tamper", func(t *testing.T) {
		dir := t.TempDir()
		docPath := filepath.Join(dir, "paper.docx")
		coverPara := `<w:p w14:paraId="C0000001"><w:r><w:t>基于深度学习的图像识别研究</w:t></w:r></w:p>`
		tocTitlePara := `<w:p w14:paraId="T0000000"><w:r><w:t>目录</w:t></w:r></w:p>`
		tocPara := `<w:p w14:paraId="T0000001"><w:r><w:t>1 绪论....1</w:t></w:r></w:p>`
		bodyPara := `<w:p w14:paraId="B0000001"><w:r><w:t>正文段落内容保持不变。</w:t></w:r></w:p>`
		writeGuardTestDocx(t, docPath, coverPara+tocTitlePara+tocPara+bodyPara)
		preAST, _ := paperast.Extract(docPath)
		preStruct, _ := repaircontract.CaptureStructure(docPath)
		foundTOCEntry := false
		for i := range preAST.Nodes {
			if strings.Contains(preAST.Nodes[i].Text, "基于深度学习") {
				preAST.Nodes[i].SemanticRole = "cover_title"
			}
			if preAST.Nodes[i].SemanticRole == "toc_entry" {
				foundTOCEntry = true
			}
		}
		if !foundTOCEntry {
			t.Fatalf("test fixture did not extract toc_entry from real TOC section: %+v", preAST.Nodes)
		}

		// 仅更新目录页码 -> 应放行
		writeGuardTestDocx(t, docPath, coverPara+tocTitlePara+`<w:p w14:paraId="T0000001"><w:r><w:t>1 绪论....5</w:t></w:r></w:p>`+bodyPara)
		resOK := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
		verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
			OutputPath:            docPath,
			Contract:              contract,
			PreStruct:             preStruct,
			PreAST:                preAST,
			RefreshedTOCPageCache: true,
		}, &resOK)
		if resOK.Status != workflow.StatusVerifiedPass || !resOK.VerifyResult.Passed {
			t.Fatalf("expected toc_entry page refresh allowed, got %+v", resOK)
		}

		// 同时篡改封面标题 -> 必须触发 post_mutation_content_guard
		writeGuardTestDocx(t, docPath, `<w:p w14:paraId="C0000001"><w:r><w:t>被误删修改的封面标题</w:t></w:r></w:p>`+tocTitlePara+`<w:p w14:paraId="T0000001"><w:r><w:t>1 绪论....5</w:t></w:r></w:p>`+bodyPara)
		resBad := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
		verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
			OutputPath:            docPath,
			Contract:              contract,
			PreStruct:             preStruct,
			PreAST:                preAST,
			RefreshedTOCPageCache: true,
		}, &resBad)
		if resBad.Status != workflow.StatusManualReview || resBad.VerifyResult.Passed ||
			len(resBad.VerifyResult.FatalIssues) == 0 || resBad.VerifyResult.FatalIssues[0].Kind != "post_mutation_content_guard" {
			t.Fatalf("expected cover tamper caught even when RefreshedTOCPageCache=true, got %+v", resBad)
		}
	})

	t.Run("AuthorizedTextRewrites allows targeted TOC sync but blocks unauthorized TOC deletion", func(t *testing.T) {
		dir := t.TempDir()
		docPath := filepath.Join(dir, "paper.docx")
		toc1 := `<w:p w14:paraId="T0000001"><w:r><w:t>1.1 背景介绍：</w:t></w:r></w:p>`
		toc2 := `<w:p w14:paraId="T0000002"><w:r><w:t>1.2 研究意义</w:t></w:r></w:p>`
		body := `<w:p w14:paraId="B0000001"><w:r><w:t>正文保持不变。</w:t></w:r></w:p>`
		writeGuardTestDocx(t, docPath, toc1+toc2+body)
		preAST, _ := paperast.Extract(docPath)
		preStruct, _ := repaircontract.CaptureStructure(docPath)

		rewrites := []repaircontract.AuthorizedTextRewrite{{
			Before: "1.1 背景介绍：", After: "1.1 背景介绍", Reason: "toc_text_sync",
		}}

		// 仅执行授权改动 -> 放行
		writeGuardTestDocx(t, docPath, `<w:p w14:paraId="T0000001"><w:r><w:t>1.1 背景介绍</w:t></w:r></w:p>`+toc2+body)
		resOK := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
		verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
			OutputPath:             docPath,
			Contract:               contract,
			PreStruct:              preStruct,
			PreAST:                 preAST,
			AuthorizedTextRewrites: rewrites,
		}, &resOK)
		if resOK.Status != workflow.StatusVerifiedPass || !resOK.VerifyResult.Passed {
			t.Fatalf("expected authorized TOC rewrite allowed, got %+v", resOK)
		}

		// 同时误删未授权的 toc2 -> 必须拦截
		writeGuardTestDocx(t, docPath, `<w:p w14:paraId="T0000001"><w:r><w:t>1.1 背景介绍</w:t></w:r></w:p>`+body)
		resBad := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true}}
		verifyFinalPostMutationDeliverable(context.Background(), postMutationGuardInput{
			OutputPath:             docPath,
			Contract:               contract,
			PreStruct:              preStruct,
			PreAST:                 preAST,
			AuthorizedTextRewrites: rewrites,
		}, &resBad)
		if resBad.Status != workflow.StatusManualReview || resBad.VerifyResult.Passed ||
			len(resBad.VerifyResult.FatalIssues) == 0 || resBad.VerifyResult.FatalIssues[0].Kind != "post_mutation_content_guard" {
			t.Fatalf("expected unauthorized TOC deletion caught, got %+v", resBad)
		}
	})
}
