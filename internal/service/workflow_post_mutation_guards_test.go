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
	"github.com/paper-format-checker/backend/internal/core/templatecontract"
	"github.com/paper-format-checker/backend/internal/core/verify"
	"github.com/paper-format-checker/backend/internal/core/workflow"
)

func writeGuardTestDOCX(t *testing.T, path, docXML, relsXML string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create docx: %v", err)
	}
	zw := zip.NewWriter(f)
	if relsXML == "" {
		relsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="https://example.com/ref" TargetMode="External"/>
</Relationships>`
	}
	parts := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`,
		"_rels/.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`,
		"word/styles.xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`,
		"word/_rels/document.xml.rels": relsXML,
		"word/document.xml":            docXML,
	}
	for name, content := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
}

func TestVerifyFinalPostMutationDeliverable_AllowsAuthorizedContinuationHeaderAndTOCStructure(t *testing.T) {
	dir := t.TempDir()
	beforePath := filepath.Join(dir, "before.docx")
	afterOKPath := filepath.Join(dir, "after_ok.docx")
	afterLostBodyPath := filepath.Join(dir, "after_lost_body.docx")
	afterLostExtLinkPath := filepath.Join(dir, "after_lost_ext_link.docx")

	docBefore := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<w:body>
  <w:p><w:r><w:t>目录</w:t></w:r></w:p>
  <w:p><w:hyperlink w:anchor="__RefHeading___Toc224858170"><w:r><w:t>1 绪论....1</w:t></w:r></w:hyperlink></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TC "4,4 Simulation" \f C \l "2" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>
  <w:p><w:r><w:t>重要正文段落，绝不能丢失。</w:t></w:r></w:p>
  <w:p><w:hyperlink r:id="rId2"><w:r><w:t>外部参考链接</w:t></w:r></w:hyperlink></w:p>
  <w:p><w:r><w:t>续表3-1 实验结果对比（n=190）</w:t></w:r></w:p>
  <w:sectPr/>
</w:body></w:document>`

	docAfterOK := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<w:body>
  <w:p><w:r><w:t>目录</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TC "4.4 Simulation" \f C \l "2" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>
  <w:p><w:r><w:t>重要正文段落，绝不能丢失。</w:t></w:r></w:p>
  <w:p><w:hyperlink r:id="rId2"><w:r><w:t>外部参考链接</w:t></w:r></w:hyperlink></w:p>
  <w:sectPr/>
</w:body></w:document>`

	docAfterLostBody := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<w:body>
  <w:p><w:r><w:t>目录</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TC "4.4 Simulation" \f C \l "2" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>
  <w:p><w:hyperlink r:id="rId2"><w:r><w:t>外部参考链接</w:t></w:r></w:hyperlink></w:p>
  <w:sectPr/>
</w:body></w:document>`

	docAfterLostExtLink := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<w:body>
  <w:p><w:r><w:t>目录</w:t></w:r></w:p>
  <w:p><w:r><w:t>1 绪论</w:t></w:r></w:p>
  <w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TC "4.4 Simulation" \f C \l "2" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>
  <w:p><w:r><w:t>重要正文段落，绝不能丢失。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body></w:document>`

	writeGuardTestDOCX(t, beforePath, docBefore, "")
	writeGuardTestDOCX(t, afterOKPath, docAfterOK, "")
	writeGuardTestDOCX(t, afterLostBodyPath, docAfterLostBody, "")
	writeGuardTestDOCX(t, afterLostExtLinkPath, docAfterLostExtLink, "")

	preStruct, err := repaircontract.CaptureStructure(beforePath)
	if err != nil {
		t.Fatalf("CaptureStructure: %v", err)
	}
	preAST, err := paperast.Extract(beforePath)
	if err != nil {
		t.Fatalf("paperast.Extract: %v", err)
	}
	contract := repaircontract.Build(templatecontract.RuleSet{}, preAST)
	baseInput := func(out string) postMutationGuardInput {
		return postMutationGuardInput{
			OutputPath:                 out,
			Contract:                   contract,
			PreStruct:                  preStruct,
			PreAST:                     preAST,
			RebuiltNativeTOC:           true,
			RemovedContinuationHeaders: []string{"续表3-1 实验结果对比（n=190）"},
			TCSourceRepairs: []paperast.TCNumberRepair{
				{
					BeforeInstruction: `TC "4,4 Simulation" \f C \l "2"`,
					AfterInstruction:  `TC "4.4 Simulation" \f C \l "2"`,
				},
			},
		}
	}

	// 1. 合法授权场景应 0 fatal 且保持 Passed=true
	resOK := workflow.RunResult{
		Status:       workflow.StatusVerifiedPass,
		VerifyResult: verify.Result{Passed: true, ComplianceStatus: "pass"},
	}
	verifyFinalPostMutationDeliverable(context.Background(), baseInput(afterOKPath), &resOK)
	if !resOK.VerifyResult.Passed || len(resOK.VerifyResult.FatalIssues) != 0 {
		t.Fatalf("expected authorized mutations to pass, got passed=%t fatals=%+v", resOK.VerifyResult.Passed, resOK.VerifyResult.FatalIssues)
	}

	// 2. 删除普通正文段落仍必须触发 post_mutation_content_guard FATAL
	resBody := workflow.RunResult{
		Status:       workflow.StatusVerifiedPass,
		VerifyResult: verify.Result{Passed: true, ComplianceStatus: "pass"},
	}
	verifyFinalPostMutationDeliverable(context.Background(), baseInput(afterLostBodyPath), &resBody)
	if resBody.VerifyResult.Passed || len(resBody.VerifyResult.FatalIssues) == 0 || !strings.Contains(resBody.VerifyResult.FatalIssues[0].Kind, "content_guard") {
		t.Fatalf("expected body paragraph deletion blocked by content guard, got fatals=%+v", resBody.VerifyResult.FatalIssues)
	}

	// 3. 丢失外部 URL 超链接仍必须触发 post_mutation_structure_guard FATAL
	resExt := workflow.RunResult{
		Status:       workflow.StatusVerifiedPass,
		VerifyResult: verify.Result{Passed: true, ComplianceStatus: "pass"},
	}
	verifyFinalPostMutationDeliverable(context.Background(), baseInput(afterLostExtLinkPath), &resExt)
	if resExt.VerifyResult.Passed || len(resExt.VerifyResult.FatalIssues) == 0 || !strings.Contains(resExt.VerifyResult.FatalIssues[0].Kind, "structure_guard") {
		t.Fatalf("expected external URL hyperlink loss blocked by structure guard, got fatals=%+v", resExt.VerifyResult.FatalIssues)
	}
}

func TestSyncRoleAssignmentsAfterLayoutPolish_PreservesProtectionAndUpdatesIndices(t *testing.T) {
	prev := []roleclassify.Assignment{
		{NodeID: "P:00000001", Index: 0, Role: "declaration_body", Text: "本人郑重声明", Confidence: 0.99, Trusted: false, ReviewReason: "front_matter_protected"},
		{NodeID: "P:00000002", Index: 1, Role: "wild_blank", Text: "", Confidence: 1.0, Trusted: false},
		{NodeID: "P:00000003", Index: 2, Role: "table_caption", Text: "续表3-1 实验结果", Confidence: 0.95, Trusted: true},
		{NodeID: "P:00000004", Index: 3, Role: "body", Text: "正文段落", Confidence: 0.98, Trusted: true},
		{NodeID: "fallback-1", Index: 4, Role: "body", Text: "无paraId段落", Confidence: 0.9, Trusted: false, ReviewReason: "mixed_run"},
	}
	postAST := paperast.Snapshot{
		Nodes: []paperast.Node{
			{NodeID: "p:00000001", Index: 0, NodeType: "paragraph", SourcePart: "word/document.xml", Text: "本人郑重声明"},
			{NodeID: "P:00000004", Index: 1, NodeType: "paragraph", SourcePart: "word/document.xml", Text: "正文段落"},
			{NodeID: "fallback-9", Index: 2, NodeType: "paragraph", SourcePart: "word/document.xml", Text: "无paraId段落"},
		},
	}

	synced := syncRoleAssignmentsAfterLayoutPolish(postAST, prev)
	if len(synced) != 3 {
		t.Fatalf("len(synced)=%d, want 3 (deleted blank & continuation caption dropped); got %+v", len(synced), synced)
	}
	if synced[0].Role != "declaration_body" || synced[0].Trusted || synced[0].ReviewReason != "front_matter_protected" || synced[0].Index != 0 {
		t.Fatalf("declaration protection not preserved: %+v", synced[0])
	}
	if synced[1].NodeID != "P:00000004" || synced[1].Index != 1 || synced[1].Role != "body" || !synced[1].Trusted {
		t.Fatalf("body assignment not updated properly: %+v", synced[1])
	}
	if synced[2].NodeID != "fallback-9" || synced[2].Index != 2 || synced[2].Trusted || synced[2].ReviewReason != "mixed_run" {
		t.Fatalf("fallback assignment not preserved by text queue: %+v", synced[2])
	}
}

func TestVerifyFinalPostMutationDeliverable_MergedTablesSkipsCellParagraphsButCatchesTokenLoss(t *testing.T) {
	dir := t.TempDir()
	beforePath := filepath.Join(dir, "before.docx")
	afterOKPath := filepath.Join(dir, "after_ok.docx")
	afterLostTokenPath := filepath.Join(dir, "after_lost.docx")

	docBefore := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>表3-1 实验汇总</w:t></w:r></w:p>
  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>样本A</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
  <w:p><w:r><w:t>续表3-1 实验汇总</w:t></w:r></w:p>
  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>样本B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
  <w:p><w:r><w:t>正文结尾段。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body></w:document>`

	docAfterOK := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>表3-1 实验汇总</w:t></w:r></w:p>
  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>样本A</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>样本B</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
  <w:p><w:r><w:t>正文结尾段。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body></w:document>`

	docAfterLost := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>
  <w:p><w:r><w:t>表3-1 实验汇总</w:t></w:r></w:p>
  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>样本A</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
  <w:p><w:r><w:t>正文结尾段。</w:t></w:r></w:p>
  <w:sectPr/>
</w:body></w:document>`

	writeGuardTestDOCX(t, beforePath, docBefore, "")
	writeGuardTestDOCX(t, afterOKPath, docAfterOK, "")
	writeGuardTestDOCX(t, afterLostTokenPath, docAfterLost, "")

	preStruct, err := repaircontract.CaptureStructure(beforePath)
	if err != nil {
		t.Fatalf("CaptureStructure: %v", err)
	}
	preAST, err := paperast.Extract(beforePath)
	if err != nil {
		t.Fatalf("paperast.Extract: %v", err)
	}
	contract := repaircontract.Build(templatecontract.RuleSet{}, preAST)

	makeIn := func(out string) postMutationGuardInput {
		return postMutationGuardInput{
			OutputPath:                 out,
			Contract:                   contract,
			PreStruct:                  preStruct,
			PreAST:                     preAST,
			MergedTables:               true,
			RemovedContinuationHeaders: []string{"续表3-1 实验汇总"},
		}
	}

	resOK := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true, ComplianceStatus: "pass"}}
	verifyFinalPostMutationDeliverable(context.Background(), makeIn(afterOKPath), &resOK)
	if !resOK.VerifyResult.Passed || len(resOK.VerifyResult.FatalIssues) != 0 {
		t.Fatalf("expected merged continuation table with repeated header removed to pass, got fatals=%+v", resOK.VerifyResult.FatalIssues)
	}

	resLost := workflow.RunResult{Status: workflow.StatusVerifiedPass, VerifyResult: verify.Result{Passed: true, ComplianceStatus: "pass"}}
	verifyFinalPostMutationDeliverable(context.Background(), makeIn(afterLostTokenPath), &resLost)
	if resLost.VerifyResult.Passed || len(resLost.VerifyResult.FatalIssues) == 0 || !strings.Contains(resLost.VerifyResult.FatalIssues[0].Message, "样本B") {
		t.Fatalf("expected missing table cell token 样本B to trigger fatal content guard, got fatals=%+v", resLost.VerifyResult.FatalIssues)
	}
}
