# 格式诊断接口

`POST /api/v2/papers` 的创建任务请求仍使用原有 multipart 论文与模板字段，新增可选 `compliance_context` JSON。创建阶段返回只读诊断；调用原有 `POST /api/v2/jobs/:job_id/run` 才执行排版。旧客户端可以省略新字段。

```json
{
  "target": {
    "kind": "school",
    "name": "实际目标学校",
    "department": "实际学院",
    "degree": "实际学位类型",
    "year": "实际届别",
    "language": "zh",
    "stage": "blind_review"
  },
  "materials": [
    {
      "kind": "guide",
      "title": "官方原始规范标题",
      "source_url": "https://example.edu/official-guide",
      "version": "原文实际版本",
      "scope": "原文规定的学院、学位与提交阶段"
    }
  ]
}
```

示例值需要替换，不能直接用作学校规范。期刊目标使用 `kind: journal`、`name`、`article_type`、`language`、`stage`。学校目标还需要学院、学位和届别。目标不完整会列缺失项，不据此臆补规则。

材料种类：`guide`、`template`、`submission_rules`、`sample`、`reference_library`、`figure_sources`、`author_confirmation`、`funding`、`ethics_permissions`、`declarations`、`supplements`、`similarity_report`。每类最多一项，可记录 `title/source_url/version/published_at/scope/sha256`。总JSON上限32KiB；未知字段、重复种类、无效SHA及非HTTP(S)来源被拒绝。

这些字段只登记材料元数据，不会下载URL、读取客户端提供的本机路径，也不会把声明当成原始材料已经审核。所选模板与原论文的SHA由服务器实际读取计算；模板元数据声明的SHA若不匹配，会记录冲突并拒绝该任务排版。

创建、运行及查询响应均通过 `data.job.format_compliance` 返回：

- `context`：用户登记的目标和材料，官方性/时效性尚未验证。
- `source/template/output`：原稿、所选模板、最终DOCX的实际字节绑定；输出仅在生成后存在SHA。
- `material_requirements`：原始材料清单、条件适用范围与真实状态。
- `missing_materials`：尚未登记的材料；条件项同时标明何时需要，不一律强制。
- `checks`：与[格式工作方案](format-compliance-workflow-20261025.md)对应的C01—C24。状态为 `pass/fail/not_verified/missing/conflict/not_applicable`。
- `checks[].evidence`：实际运行的检查范围、位置、工具版本、时间、文件SHA及子项统计。逐属性期望/实测和来源保存在同一任务的 `verify_result_json.rule_audit`，可通过现有 `/jobs/:job_id/diff` 分页查看差异。
- `acceptance_status/accepted/production_accuracy_claim`：本诊断目前保持 `not_verified/false/false`；工程检查通过不等于整篇独立验收或95%生产准确率。

排版后的C04/C05/C06/C07/C11按真实审计覆盖追加观察，其他组缺证据时保留未验证；已确认失败的子项会令该组不通过。部分属性通过不会将整组标成通过；未使用的字体槽可在原子审计中为不适用，不能推导整组不适用。全页视觉、字体嵌入、CSL、可访问性、作者事实、投稿系统回执及独立人工检查尚未因此自动完成。

运行前与交付前重新核对源稿及模板字节。变更或关键文件不可读时保留原绑定与缺失/冲突证据、清除旧通过状态和旧下载入口，不删除原文件；字节冲突返回HTTP409。修改了文件后应新建任务，不能把旧报告用于新文件。此检查不增加人工审批步骤。

写入仍由现有角色计划和内容/结构保全合同执行。诊断层不新增题目改写、事实补全、单位换算、伦理声明生成、图片重采样、统一转CMYK或盲审内容删除，也不自动上传/投稿。
