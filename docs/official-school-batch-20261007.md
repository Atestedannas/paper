# 官方高校材料测试批次：2026-10-07

## 来源核实与取得材料

| 学校 | 官方入口 | 已取得 | 用途与边界 |
|---|---|---|---|
| 中国农业大学 | https://jszx.cau.edu.cn/art/2025/9/2/art_30571_1079380.html | 本科模板 DOCX、12 页规范 PDF、两篇参考论文 PDF（75/92 页） | 两篇参考论文封面明确为电子信息硕士，不可作为本科模板的正确格式标签 |
| 常州大学 | https://jwc.cczu.edu.cn/2025/1119/c14599a404901/page.psp | 理工、经管文法两套规范与模板 DOCX | 规范说明与完整示例合并，适合测试范围隔离 |
| 新疆农业大学 | https://mee.xjau.edu.cn/2025/0228/c4983a106103/page.htm | 撰写规范与模板 DOCX | 作为第三所学校模板测试 |
| 华东交通大学 | https://jgxy.ecjtu.edu.cn/info/1011/9845.htm | 未取得附件 | 附件入口验证码，保留缺失，不计入已测试 |
| 南京农业大学 | https://info.njau.edu.cn/info/1011/2721.htm | 未取得附件 | 附件入口验证码 |
| 同济大学 | https://umi.tongji.edu.cn/info/1079/1987.htm | 未取得附件 | 已核实页面更新至 2026 年 4 月，附件入口验证码 |
| 吕梁学院 | https://pjb.llu.edu.cn/__local/0/47/01/6B8B8DDF04A52DB2B84E33B38E4_6AF0317E_3695EA6.pdf | 仅检索到 2025 优秀论文全文汇编目录，未下载成功 | 下载 HTTP 403；不能报为已取得大量论文 |

本批七个已取得文件的 URL、SHA256、类型、页数、学位适用范围见 `output/official-schools-20261007/manifest.json`。所有 `independent_labels` 均为 false。模板/规范/示例不算真实独立论文。被截断的初次下载保留为 .partial，不参与测试；最终两份 PDF 均无需修复即可打开。

## 已实现改进

`templateprofile/embedded_scope.go`：补充规范与完整示例合并文件的识别。必须具备首个非空标题为撰写/写作规范、单独封面论文标题、附近学号、后续独创/原创声明和摘要的组合证据，才从封面开始采样。多个候选封面、无声明/无摘要、普通论文均不自动截取。不依赖固定学校名称或格式数值。

前置规范保留为 Requirements 证据，避免说明自身的标题样式混入实际论文示例。未覆盖任意写作手册结构，未改页面设置提取算法，也未自动消解规范文本与示例本身的所有冲突。

测试入口增加 PAPER_PUBLIC_TEMPLATE_DIR 与 PAPER_PUBLIC_OUTPUT_DIR，可按当前目录逐次读取新模板，输出诊断包含实际 template_profile。默认产物放入子目录，避免下次把产物再次当模板。默认固定语料与分母不变。

## 测试口径

- 合并规范/示例的最小复现修复前失败，修复后通过；缺少结构证据、多个封面等负例保留原范围。
- 三所学校四套模板均以已有 Song 中文原生 DOCX 做跨模板开发回归，**不是四篇独立论文**。
- 中国农业大学两篇真实 PDF 通过系统 PythonPDFTextExtractor：75/92 页，规范化文本 77492/81494 字符，标题片段存在。这只验证文本取得，不是修改 DOCX 或人工格式验收。
- 初测和修复后日志分别保存 test.log / test-after.log，未删除历史结果。
- 独立章节树、逐项格式、页面标签均未取得；Precision/Recall/F1 与真实生产整篇准确率仍未评估。

批次目录：`output/official-schools-20261007/`。原工程指标仍单列为 288/288 强制原子、71/76 整篇，不以本批模板或 PDF 替换失败样本。

## 本批复核与验证结果

常州大学经管文法识别规范范围 [0,91)、示例范围 [91,511)，保留 89 条非空规范证据；理工类识别规范范围 [0,90)、示例范围 [90,503)，保留 88 条。索引为解析后的段落序号，含表格内段落，非页码。

经管文法复核 663→662，理工复核 589→588；每类应用 449 处，格式/内容/结构问题均 0。只是隔离了错误来源的一项歧义，不把此变化解释为整篇准确率提升。CAU 模板应用 31 处、复核 656，格式/内容/结构问题均 0。

受影响 core、service、pkg/fileprocessor、eval 包回归，以及 go vet ./...、go build ./... 均通过。scope-tests.log 包含正常论文不裁剪、无声明、无摘要、多个封面不擅自选取等检查。

LibreOffice 对当前 CAU 模板修复结果导出 114 页 PDF；抽查第 45 页表格，未见明显重叠或截断。render-review.json 明确全页验收尚未评估。本批两篇参考 PDF 的封面检查确认硕士学位层次。未进行第三方格式系统验收，也没有新增独立人工标注。

最终四模板测试全部执行完成，汇总见 batch-summary.json。新疆农业大学：{'template': 'xjau-template.docx', 'applied': 449, 'review_nodes': 588, 'format_issues': 0, 'content_issues': 0, 'structure_issues': 0, 'whole_document_pass': False, 'independent_labels': False}。
