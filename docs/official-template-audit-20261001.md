# 官方高校模板准确率修复与测试（2026-10-01）

本轮使用 2026-09-29 下载的官方材料，完成两份模板的受控正文修复测试和完整文件处理入口测试。它们不是两篇真实学生论文，不能用来宣称整篇论文准确率达到 95%。没有修改原评测样本或分母。

## 来源和适用范围

| 材料 | 官方页面 | 实際测试范围 |
|---|---|---|
| 四川师范大学，2026 年自学考试本科论文材料 | [继续教育学院公告（2026-06-18）](https://crjy.sicnu.edu.cn/p/100/?StId=st_app_news_i_x639174007811673719) | 该公告附件的正文模板；不推广为全日制本科通用规范 |
| 重庆文理学院，电气工程学院 2024 年材料 | [学院附件页面（2024-10-14）](https://dq.cqwu.edu.cn/article_380496.html) | 此学院版本的正文模板；不推广为全校通用规范 |
| 重庆人文科技学院，2019 年转载的写作要求 | [官方页面（2019-07-04）](https://gsxy.cqrk.edu.cn/2019_07/04_00/content-10027.shtml) | 已下载、转换、解析；材料以规范说明为主，未提取到可执行正文样式，不计为通过 |

重庆工程学院检索到旧规定，但此次未取得可用于测试的相应模板附件；重庆理工大学此次未取得可下载的官方 DOCX。没有把未测试学校计入成功数。

原件、转换件、输入、输出和日志保留在 `output/official-templates-20260929/`。旧 DOC 用本机已有 LibreOffice 转为 DOCX，原件保留；转换后的测试结果不等同于对原始 DOC 渲染的验收。

| 文件 | 官方下载地址 | SHA-256 |
|---|---|---|
| sicnu-self-study-2026.docx | [附件](https://crjy.sicnu.edu.cn/files/637049298271947099/news/639183461730442115_d.docx) | `ce4e60e75b3fc4a33d708ded567200692d646dfc22729c89480013af203a5283` |
| cqwu-electrical-2024.doc | [附件](https://dq.cqwu.edu.cn/SITE_ATTACHE/dq_cqwu_edu_cn/2024-10-14/upload/file/20241014/tUir_1728881002332093504.doc) | `24a3bf873bc52f64c154d3692748de197892f22510c961729a3d49c8aa294a3e` |
| cqwu-electrical-2024.docx | 本地转换 | `15611de6690a559dc57d45d28ebed6fdf056b4324054e77434272d6ce1c237c4` |
| cqrk-writing-2019.doc | [附件](https://site.cqrk.edu.cn/ewebeditor/uploadfile/2019/07/04/20190704162250995.doc) | `9266f5de6e75c39f4a7eb411b9487f2047ae365c9b8f2ad00c28a51aa86f824e` |
| cqrk-writing-2019.docx | 本地转换 | `0e9dc792b823e15259b37d390081e2d5e91a8923bd881be595a4a7015e06d189` |

## 已修复问题

- 模板正文起点遗漏不编号的“引言”和带终止标点的“1. 标题”；纯“正文文字”占位内容没有标点，曾被排除，导致四川师范大学附件无法提取正文规则。增加有限的标题与占位识别，并测试目录、普通叙述和数字单位不会误触发。
- 旧格式验证器把 `<w:b w:val="false"/>` 读成加粗，导致正确输出被误报。读取使用已有 OnOff 解析，保留显式关闭状态；修复写入复用已有三态加粗函数。
- 旧格式规范将 `firstLineChars=200` 当作 200 twips。增加原生字符单位及声明标志，贯通提取、合并、修复、保存和比较；字符声明优先，显式零不会丢失，不按固定字体大小猜测换算。
- 移除旧模板加载器按路径复用的缓存；同一加载器读取被替换的模板时采用新文件，并有回归测试。

没有增加依赖、API、审批步骤或学校固定生产规则。学校名称和独立核对的期望值只用于测试。模板属性冲突继续单独复核，确定属性继续自动修复并验证。

## 实测结果

| 检查 | 四川师范大学附件 | 重庆文理学院附件 |
|---|---:|---:|
| 提取的正文样本段落 | 11 | 17 |
| 受控正文六项原子断言 | 6/6 | 6/6 |
| 修复保存后内容保持 | 通过 | 通过 |
| 核心修复重复执行稳定性 | 通过 | 通过 |
| 完整文件处理入口最终差异数 | 0 | 0 |
| 独立读取完整入口输出 XML 的六项断言 | 6/6 | 6/6 |

六项分别为中文字体、普通字号、对齐、行距数值、行距模式、首行字符缩进。输入包含刻意注入错误的正文；输出与期望独立核对。修复前，重庆文理学院完整流程因加粗、首行缩进两项误判被最终检查阻断；修复后为零差异，验收阈值未调整。

四川师范大学模板的西文字体冲突、重庆文理学院模板的孤行控制冲突仍保留为复核属性，没有把冲突伪装成已确定规则。零差异指验证器管理的确定属性，不代表所有模板属性或整篇视觉排版均已通过。

独立输出检查：`output/official-templates-20260929/independent-output-check.json`。核心明细：各学校的 `*-probe-report.json`。完整流程明细：`final-verification.log` 和 `*-pipeline-after.log`。

冻结工程语料重新评测：原子 **288/288（100%）**，文档 **71/76（93.42%）**，误改 **0/473**。两套分母未替换，整篇目标 **≥95% 仍未达到**；报告仍标记 `production_acceptance_eligible=false`。语料 SHA-256：`cee3ef87e680e728210c86354066f175208b6c0d533a1e30761d68a2c5e32a7d`。新官方样本单独统计，没有混入旧分母制造提升。

报告：`output/accuracy-official-20261001.json`。相关 core、service、fileprocessor、eval 测试以及 `go vet ./...`、`go build ./...` 均通过。

## 本地复现

在仓库根目录使用 PowerShell，先运行核心测试生成受控输入，再运行完整文件处理测试。默认测试不联网，也不会要求下载附件。

```powershell
$env:PAPER_OFFICIAL_TEMPLATE_DIR = Join-Path (Get-Location) 'output/official-templates-20260929'
$env:OCR_ENABLED = 'false'
go test ./internal/eval -run '^TestOfficialTemplateBodyRepair$' -count=1 -v
go test ./pkg/fileprocessor -run '^TestOfficialTemplateFinalVerification$' -count=1 -v
go test ./pkg/fileprocessor -run '^(TestTemplateLoaderReadsReplacedFile|TestFirstLineNativeUnits|TestNativeTemplateFormatRoundTrip)$' -count=1
```

本轮仅在测试进程设置 OCR 环境变量，没有修改 `.env`。未执行可选 OCR／视觉验收，也未重启服务、部署或发布模板。
