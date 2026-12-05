# 格式诊断流程接入记录

2026-10-25。本次把上一版专家诊断与C01—C24方案接入实际后端工作流，保留现有排版执行与内容/结构保护，不用工程测试通过率冒充95%生产准确率。没有提交、部署或改写原论文。

## 已实现

1. 创建任务即输出只读诊断：可登记目标学校/学院/学位/年份或期刊/文章类型、语言、提交阶段，及12类原始材料；返回条件适用范围、缺失清单和24组检查。材料元数据不等于官方来源已审核。
2. 源稿与模板由服务器计算SHA，记录模板名称与版本。运行前和交付前重新核对；客户端声明与实际模板不符、源稿/模板变更会保留冲突、拒绝沿用旧规则，HTTP409。关键文件不可读时保存缺失证据并返回原读取错误。
3. 实际规则审计按组附证据，绑定最终文件SHA、位置、检查范围、方法与版本。真实原子失败会显示不通过；局部通过、没有运行的工具和未经人工复核的项目不会升级成整组通过。旧审计SHA不匹配时拒绝作为当前文件证据。
4. 预检失效处理在同一事务更新job和Paper，清除旧通过、确认标记、统计及新旧下载引用，并绑定当前latest_job_id，封住历史文件名猜测回退；保留原文件和旧实体产物。事务失败会回滚，不产生两套出口状态。
5. 修复混排校验口径：核心属性检查、逐属性审计和结构化汇总使用同一字体槽适用性证据；确证未用的槽保留期望值和实际值、标不适用。局部强调保留复核，真实高ANSI错误、未知字体作用域、复杂文字及中文TNR反例不放行。合法正文分节段落可安全修复，sectPr原字节保全；异常分节结构拒绝写入。

持久化复用 `verify_result_json.format_compliance`，`WorkflowJobView`直接返回同名字段，无需新数据库列。创建和查询接口均有合约测试；本checkout没有前端源码，未宣称结果页UI已修改。[请求和响应说明](format-compliance-api.md)。

完整合规的独立验收尚未完成，因此新诊断保持 `acceptance_status=not_verified`、`accepted=false`、`production_accuracy_claim=false`。它不替代既有独立生产验收门，也不修改冻结语料及分母。

## 实际验证

| 检查 | 结果及证据 |
| --- | --- |
| 完整工程回归 | `go test ./internal/core/... ./internal/eval ./internal/service ./internal/handler ./pkg/fileprocessor -count=1` 通过；`output/format-diagnosis-20261025/full-regression.log`，退出码0 |
| 最终接线及事务回归 | formatcheck、verify、workflow、service、handler全部通过；`final-regression.log`，退出码0 |
| 静态检查 | 同范围 `go vet` 通过；`vet.log`，退出码0 |
| HTTP合约 | 旧请求兼容，目标材料传递，返回24组；伪造accepted/checks被400拒绝且不落盘，绑定冲突返回409；`handler-contract.log` |
| 输入与旧证据边界 | 覆盖变更、源/模板缺失、运行中缺失、旧JSON、损坏JSON、两套下载引用、latest_job_id及事务回滚；人工结论未被自动填充 |
| 字体与结构反例 | unused字体槽、真实/未知字体、TNR中文、复杂文字、局部强调及分节安全测试通过；不以填补空字体槽消除差异 |

以上均为工程验证，不构成生产准确率计算。

## 一份真实样本经过服务链路

使用已有CQIE转换原稿与用户复核补充模板，不将其称为学校最新官方规范：

- 原稿SHA：`170f3b6433ff87796f5c8e5473b680c92c619267af6bbf35df13bff567c4687c`。
- 模板SHA：`9d0b07c8ef72a1b26f0ce6b3ebde2891c19ef2d46ff0c49ebf91f33275fd0c1b`。
- 实际服务输出SHA：`99b99074b336f63d33f190041cf3b49d084637636223038aa82b0488f37e3dfc`。
- `TestWorkflowComplianceRealSample`真实创建任务、运行排版、持久化再查询，通过。结果 `manual_review`、`verify_passed=false`；24组中C01缺失，其他组未验证；实际审计子项已绑定最终SHA，没有任何整组自动通过。
- 实际完整服务校验仍有5项repairable提示、276项warning，fatal=0。包括题注序列、前置页码、图与题注保持关系、浮动图及目录页码缓存，不能宣称全文已合规。

证据：`output/format-diagnosis-20261025/real-service-cqie.log`、`real-service-cqie/job-view.json`、`real-service-cqie/job-verification.json`。本测试禁用DeepSeek及外部Python视觉调用；没有启动Office或上传材料。此份新服务输出尚未渲染，不能沿用其他SHA的页面截图。

本轮前序角色管线CQIE候选的15处残留属性/安全问题已修至0，实际只重写一个合法分节正文段，14处未使用字体槽的诊断消失但那些段落没有被改写。独立XML及原生WPS前后渲染证明位于 `output/cqie-font-scope-20261025/`、`output/font-scope-review-20261025/`、`output/native-rule-check-20261025/`。这些证据只对应各自文件SHA，不替代上面完整服务候选的验收。

## 当前限制

正式目标及独立人工标注仍未补齐。官方规范最新性、投稿字段、CSL、字体嵌入、可访问性、全页视觉及作者最终确认没有因新增清单而完成；未自动生成伦理、贡献、基金或数据声明。前序最新USTC模板48个公式已按明确规范应用段前/后6磅，工程证据另见 `output/formula-rules-20261025-current/README.md`，也未当作95%生产验收。

冻结manifest SHA仍为 `572aefbd92c7962a8805a23d4bf3021d984e785324c6c24952bcfeb603fa9051`。未把planned-300、规则覆盖率、执行率或本次工程通过数写成生产准确率。
