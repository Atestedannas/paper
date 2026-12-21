# 固定格式评测

运行：

```powershell
go test ./internal/eval -run TestAccuracy -count=1 -v
# 可选：导出机器可读报告，路径的父目录需要已经存在。
$env:PAPER_EVAL_REPORT = Join-Path (Get-Location) 'accuracy-report.json'
go test ./internal/eval -run TestAccuracy -count=1
```

`testdata/corpus.json` 是独立预期，XML 文件是最小模板/学生论文样本。
测试将这些部件打包成 DOCX，通过实际模板提取、AST、角色冻结、执行计划和 DOCX
保存流程；预期值不从提取出的规则生成。输出属性使用标准库 `encoding/xml` 独立读取。
不请求 OCR、候选 LLM、数据库或本地上传目录，缺文件直接失败，不跳过。
这里的基线只服务于测试，不是生产模板规则缓存；实际规则仍从用户所选 DOCX 提取。

**当前 engineering-v2 是工程人员编写的最小回归案例，不是学校人工审核标注集，
不能将其通过率宣传为生产准确率。** 现有角色启发式分数也不是经过统计校准的概率。

当前工作区 v2 基线包含 76 个案例（9 个基础案例和 67 个参数变体），
固定 162 个角色、360 个规则属性、288 个输出属性、473 个保护项和 83 个执行决策。
版本号相同不足以证明样本相同；比较时必须核对 `corpus_sha256` 和固定分母。
本次新增指标未修改 corpus 或 baseline，不能将新增报告字段当作准确率提升。

## 原子与文档指标（2026-09-28）

`atomic_quality` 新增独立于原有五项指标的统计：

- `mandatory_format_atom_pass_rate`：满足独立 `output` 标注的格式属性 / 全部 `output` 标注。
  原子身份为“案例 ID + 段落 ID + XML 属性路径”；段落中所有匹配 run 均须满足该属性。
  期望值来自冻结标注，不由模板提取器或执行器生成。重复原子拒绝计数，缺失节点、
  缺失属性、失败或没有运行到的检查都留在分母中。当前按原生 OOXML 值精确比较。
- `document_all_pass_rate`：存在输出属性标注、所有原子通过、全案例回归通过且无执行复核
  的案例 / 全部案例。无输出标注或预期进入复核的负向案例也不被算成整篇通过。
  该值描述这些工程样例，不代表真实多高校论文的整篇准确率。
- `per_category`：字符、段落、标题编号等类别分别计数；没有独立格式标注的页面、表格、
  页眉页脚、目录报告 `null`，列入 `uncovered_categories`。部件保持检查不等于该部件格式验收。
- `atom_target_gt_99_met` 严格判断 **>99%**，恰好 99% 不达标；文档目标保留 **≥95%**。
  两个布尔值仅描述当前样例统计，不解除原有测试失败或人工复核。
- `production_acceptance_eligible` 当前为 `false`。还没有学校双人审核标注、完整类别覆盖、
  独立留出集及冻结渲染环境，不生成生产 99% 承诺或生产置信区间。

本次实测：原子 288/288；文档 71/76（93.42%）；原有五项指标分母保持不变。
新缺陷回归单独位于 `template_conflict_test.go`，验证“少数字号冲突仍被拦截、确定字体
仍然写入、正文内容不变、同路径替换模板后采用新值”，不混入旧基线制造提升幅度。

## 五项口径

| 报告字段 | 分子 / 固定分母 |
|---|---|
| role_accuracy | 角色完全一致的标注段落 / 全部角色标注段落；未知和缺失预测计入 |
| rule_extraction_accuracy | 可执行规则属性符合独立标注 / 全部规则属性标注；缺失规则算错 |
| repair_accuracy | 保存后所有对应 XML 值符合标注 / 全部待修复属性标注；未执行也不排除 |
| wrong_change_rate | 被意外改变或丢失的保护项 / 全部保护项；越低越好 |
| automatic_coverage | 无属性/流程复核的自动执行项 / 全部明确标注执行决策的段落 |

复核项目始终保留在覆盖率分母里；部分属性修复但仍有冲突的段落计为复核。
`reviewed` 给出数量，`per_role` 给出各角色分子/分母，防止大量正文掩盖小类错误。
未标注执行决策的上下文段落仅参与角色评测，不混入自动覆盖率分母。
空分母以 JSON null 表示，不输出虚假的 100%。

每项失败输出 `stage | rule_id | role | location | expected | actual | xml_path`。
另外独立检查同一原稿重复生成的整包字节一致，以及对输出重新识别、再修复后的整包
字节一致。这里证明的是该原生段落修复路径在这些案例上的稳定性，不代表包含可选
渲染、LLM 或服务器操作的所有流程均已证明幂等，也不代表视觉验收已通过。

## 标注与扩充

1. 从实际错误中提取脱敏最小样例，保留造成错误的样式、继承链、正文上下文。
2. 独立核对模板要求、段落角色和源 XML，填写角色、规则属性、期望输出与保护项。
   不能把本系统的提取结果直接复制成正确答案。
3. 参考文献行距同时标注数值与模式。未知、未声明、互相冲突分别处理；真实冲突
   应标注被阻塞的属性，以及仍然可以修复的其他属性。
4. `baseline.json` 固定样例哈希、版本和五项分母。改变样例或口径时必须显式审核并
   更新版本/基线；不能自动接受新输出作为基线。LF/CRLF 不改变哈希。
5. 真实论文加入前记录模板版本、标注者、复核者与复核日期；当前所有样例的
   `annotation_status` 明确为 `engineering_authored_not_human_reviewed`。
   学校人工复核与独立留出测试集仍需实际建立，不得伪填完成。

PR 流程 `format-accuracy.yml` 执行评测和相关安全测试，保存 JSON 报告；现有部署
流程也包含固定评测命令。配置仓库分支保护为必需检查仍属于仓库管理员设置。

## 人工标注集与阈值校准

真实脱敏论文的双盲人工标注规范、独立留出集校验与阈值重定工具位于 `internal/eval/humanset`，
与上述 `engineering-v2` 工程语料完全隔离，不修改 `corpus.json` 与 `baseline.json`。

- 标注规范与决策记录：`docs/annotation/annotation-spec-v1.md`、`docs/adr/0005-human-annotation-heldout-split.md`
- 脱敏论文与三方标注 JSON 存放在仓库外，通过环境变量 `PAPER_HUMANSET_DIR` 指定路径；仓库内 `internal/eval/humanset/testdata/example` 仅作校验器示例（`annotation_status=example_not_counted`），不计入任何指标。
- 运行校验与单测（不调用 AI）：

```powershell
go test ./internal/eval/humanset -count=1 -v
```

- 从外部标注集的 `dev` 集导出校准记录并计算分组阈值（严格排除 `heldout`）：

```powershell
$env:PAPER_HUMANSET_DIR = 'D:\path\to\humanset'
$env:PAPER_CALIBRATION_EXPORT = Join-Path (Get-Location) 'output\calibration-dev.json'
go test ./internal/eval/humanset -run TestExportCalibrationData -count=1 -v
python scripts/calibrate_thresholds.py --input output\calibration-dev.json --output output\calibration-report.json --emit-go-config internal\core\templateapply\calibration.json
```

- 无 AI 标注辅助 CLI 工具（`cmd/humanset_tool`）：

```powershell
# 盘点学校模板 DOCX（按 SHA-256 去重）并生成人工核对清单
go run ./cmd/humanset_tool template-checklist -template school_id:template_id:path\to\template.docx -out output\templates-checklist.md
# 为脱敏后的 source.docx 生成空白三方标注 JSON 与段落 NodeID 对照表
go run ./cmd/humanset_tool skeleton -dir D:\path\to\humanset -doc-id doc-01 -source docs/doc-01/source.docx -annotator-a 张三 -annotator-b 李四 -adjudicator 王五
# 刷新 manifest.json 中的文件哈希并冻结留出集
go run ./cmd/humanset_tool freeze-manifest -dir D:\path\to\humanset
# 校验防泄漏切分、三方独立性、NodeID 对齐与七大类别 Cohen's kappa
go run ./cmd/humanset_tool validate -dir D:\path\to\humanset
```

