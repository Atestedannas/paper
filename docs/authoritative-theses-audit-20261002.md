# 高校论文库独立验收集 v1

日期：2026-10-02。按用户确认：新增独立真实论文验收集，冲突仍计未通过；原固定语料不变。

## 来源与下载

1. MR Rowe，2017，University of Sheffield，MPhil，光通信研究。[White Rose eTheses 官方记录](https://etheses.whiterose.ac.uk/id/eprint/18493/)。原生 DOCX，451 个直接正文段落，64 个媒体/嵌入文件。许可 CC BY-NC-ND 2.5；本地测试，修改输出不再分发。
2. Justine Bush，2020，University of Surrey，PsychD。[萨里大学官方记录](https://openresearch.surrey.ac.uk/esploro/outputs/doctoral/Does-professional-attribution-of-blame-for/99515698302346)。原生 DOCX，897 个直接正文段落，37 个媒体/嵌入文件。许可 CC BY-NC-SA 4.0。作为跨学科结构兼容性样本，不代表电气学科或中国高校总体。

下载地址、原件哈希和模板哈希冻结于 `internal/eval/testdata/authoritative-theses.json`。原件与修改输出分开保存于 `output/authoritative-theses-20261002/`，不纳入产品发布。爱丁堡候选文件要求登录、沈阳农业大学范文要求验证码，未下载、未计作测试通过。

## 验收口径

独立论文分母为 2；每篇分别执行重庆文理电气、四川师大自考、南开生科三套已下载模板，共 6 次兼容性试验。每次重新读取当前模板。三次均通过才算该论文整篇通过；任何待复核项、缺失目标或验证失败都计未通过。完整独立格式人工标注尚未完成，未来即使系统验证为零差异，也不能单靠自检认定全面准确。

该集合目前用于暴露问题，没有足够样本量、中文代表性或完整标注，不能据此声称生产准确率达到 95%。源论文是测试输入，目标模板是格式规范；权威来源不意味着输入的每个格式都正确。

## 本轮修复

萨里论文中存在套用标题样式的长段文本。原 AST 仅因大纲和样式便给出 0.99 标题置信度，可能把正文按标题自动修改。本轮保留大纲证据，但对超过已有 100 字符标题长度界限的冲突段落标为 unknown，并保留原文转复核。共 6 个冲突候选不再自动按标题修复；其中是否存在真实长标题仍由复核确认，不能把所有候选都说成正文错误。

新增直接大纲、继承大纲回归检查，验证原文保留、冲突不受信任、后续正常标题仍识别。公开论文测试支持通过 `PAPER_PUBLIC_THESIS_INPUT` 指定新论文，复用原流水线，无新 API、依赖或审批流程。

## 结果

| 论文 | 重庆文理：格式差异 / 复核节点 | 四川师大：格式差异 / 复核节点 | 南开：格式差异 / 复核节点 | 整篇验收 |
| --- | ---: | ---: | ---: | --- |
| Rowe 2017 | 14 / 307 | 14 / 432 | 14 / 432 | 未通过 |
| Bush 2020 | 0 / 532 | 0 / 605 | 0 / 605 | 未通过 |

Rowe 的 14 个问题均为重复标题缺少稳定 paraId 后的目标歧义。当前保护逻辑不允许仅按重复文本出现次序配对，避免删改或重排后误改其他段落。这些失败保留，未放宽验证。修复需要可验证的稳定身份或上下文定位依据。

六次核心内容、结构检查均为零问题。独立使用 XML 解析检查：可见文字串相同，媒体/嵌入文件逐文件 SHA-256 相同。检查涵盖内容与包文件完整性，不能替代页面渲染或完整格式人工验收。OCR 开关未改变。

- 新独立集合整篇通过：**0/2（0%）**；原子准确率暂不估计，缺少完整独立属性标注。
- 原冻结工程语料：原子 **288/288（100%）**；整篇 **71/76（93.42%）**；分母与语料身份保持不变。
- JSON 结果：`output/authoritative-theses-20261002/acceptance-report.json` 和 `frozen-accuracy.json`；修复前后日志均保留。

## 验证和复现

常规 `go test ./internal/core/... ./internal/service ./pkg/fileprocessor ./internal/eval -count=1`、`go vet ./...`、`go build ./...` 通过。公开样本测试 Bush 三个子测试通过；Rowe 三个子测试如实失败，不能把常规回归通过表述为所有真实样本通过。

PowerShell：

```powershell
$env:PAPER_PUBLIC_THESIS_DIR = Join-Path (Get-Location) 'output/public-theses-20261001'
$env:PAPER_PUBLIC_THESIS_INPUT = Join-Path (Get-Location) 'output/authoritative-theses-20261002/rowe-2017-original.docx'
go test ./internal/eval -run '^TestPublicThesisRolePipeline$' -count=1 -v -timeout 240s
# 替换输入文件名为 bush-2020-original.docx 可重跑另一篇。
```

距离 95% 的实质障碍：重复标题身份歧义、模板属性冲突、完整格式独立标注缺失，以及中文真实论文样本不足。下一轮应解决这些项目，不能通过添加容易样本稀释失败率。
