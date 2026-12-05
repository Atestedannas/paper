# 外部改进建议核验与代码落实

2026-10-31。已查询并读取7个上游项目的原始README，同时逐项核验本仓库源码、冻结标注及实际输出。结论：独立规则断言、可定位JSON证据、原件只读检查和版本化规则包值得借鉴；“改统计便能达到95%”“9小时解锁生产就绪”没有实证支持。

## 上游原文核验

| 项目与原始资料 | 确认可借鉴的机制 | 本项目采用范围及限制 |
| --- | --- | --- |
| [W3C Specberus](https://github.com/w3c/specberus#8-writing-rules) | 单条规则的check(context)、profile组合和分级验证事件 | 复用已有V2编译规则和独立断言。它主要检查W3C HTML技术报告，不提供学校DOCX格式准确率保证；规则执行完成也不代表验证通过。 |
| [Thesis Skills](https://github.com/quzhiii/thesis-skills/blob/main/README.zh-CN.md) | 规则包、结构化报告、readiness、版本化交接 | 借鉴规则及来源清单、JSON报告、回归流程。通用包需要按目标规范校准，不能把generic字体或章节要求当作校规。 |
| [paper-format-check](https://github.com/Stephen-pc/paper-format-check/blob/main/README.md) | OOXML解析/判定/编排分层、原件只读、定位证据、真正比较0项不得通过 | 原文“查什么”与“已知限制”对编号连续性有不一致；已知限制明确连续性、章号、页码域和纸张尺寸尚未实现，真实语料误报率未验收。不能当作现成95%题注校验器。 |
| [manulint](https://github.com/chenmei24/manulint#readme) | 文献编号、嵌入图片有效分辨率等只读提示 | 上游明确分数未经验证，示例为合成材料，退出0不等于科学验证。仅考虑格式证据，不自动修改p值、论述或其他内容。 |
| [RuleDoc](https://github.com/xiaoyu-778/ruledoc#readme) | 显式选择规则、注册加载、处理器链 | 其流程含Pandoc转换；不将重建DOCX直接接入本系统，避免破坏已有公式、域、书签和关系。采用可组合断言思路即可。 |
| [WordFormat](https://github.com/AfishInLake/WordFormat#readme) | 结构JSON、检查/修复分步、XML结构优先于模型、分语言字体和逐节设置 | 借鉴结构证据和人工复核接口，不因换成ONNX或采用某种模型而宣称提升。需要用本系统原件独立核验。 |
| [Flint](https://github.com/openpreserve/flint#readme) | 用Schematron检查其他验证器的XML结果、标准化报告 | 面向PDF/EPUB保存与有效性，不直接验证论文排版。暂不引入Java/Schematron新引擎；复用现有OOXML和PDF验证器。 |

网页连接器不可用后，通过官方GitHub REST只读取得全部README，未安装或运行上游代码。原件、blob SHA、内容SHA及来源位置保存于 `output/external-advice-20261031/sources/`。上表是机制可行性评估，未做7个工具的对照准确率实验。

## 五个冻结文档的真实含义

76个工程回归全部符合预期；五个文档未全自动完成，共涉及六个原本就标为 `apply:false` 的节点。

| 案例 | 原始证据 | 核验结论 |
| --- | --- | --- |
| body-bold-instructions-and-local-emphasis | 一段局部加粗，另一段引用未定义的Missing样式 | 需保护两个节点，不能一律正文覆盖。 |
| gen-protect-local-italic | 段落内部分文字斜体 | 无授权消除局部强调，保留正确。 |
| gen-protect-local-font | 宋体正文中有局部黑体 | 没有明确统一指令，保留正确。 |
| reference-conflict-partial-repair | 模板同时要求320/exact、360/auto；字号可确定为21 | 两个行距属性已同时阻断；原999/exact保全，仅执行可确定的字号。不是line与lineRule只写了一项。 |
| heading-hierarchy-and-prose | 第1章后直接出现2.1错误父级，没有第2章 | 层级冲突，应复核；不能凭空补章或把子图3.11(a)当标题。 |

建议中的 `src/engine/rules/heading_detect.py`、`section_format.py` 不存在于本仓库。主修复链是Go。原始XML、标注和哈希的逐例独立核验保存在 `output/external-advice-20261031/frozen-case-audit.json`。

将三个正确保留文档改算通过会把71/76改成74/76，但改变了“整篇已自动验证完成”的定义，没有改善输出。也不能把缺少独立标注的四类0/0解释为五份失败的根因。

## 已有能力和真实缺口

V2真实服务已经共用 `templatecontract.Build → ExecutionProfile → Build/ApplyRoleFormatPlan → ValidateRoleFormatPlan`。已有规则ID、位置、模板/输出SHA、expected/before/written/actual审计；已有冻结回归和保存后反证。这不代表V1遗留检查器的全部解析路径已经统一，仍应按实际入口核验。

page/table/header_footer/toc在全仓有工程测试；冻结的独立原子格式标注只有221字符、66段落、1标题，四类布局原子的分母确实为0。补工程测试、补独立原子标注和真实生产验收是三项不同工作，不能互相充当分母。

77/83统计的是有执行标注的段落决策中无需复核的数量，不是四类布局的覆盖率。此冻结集按原标签同时满足全部预期保护行为时，严格全自动文档指标仍为71/76，不能通过强制应用来合理提升。

## 已落实的改动

1. 工程报告新增 `decision_quality`：83/83执行决策符合冻结预期，其中6/6预期复核正确。范围明确为执行决策，不是文档合规；71/76、77/83、288/288和冻结SHA保持原样。
2. 新增验收反证：即使value与期望一致，`deferred_to_human`也不能替代verified；即使原子通过，pending review也不能隐藏。生产门的判定逻辑未放宽。
3. CI覆盖完整core、eval、service、handler、fileprocessor，并执行应用范围vet；保留go test JSON事件和冻结报告。使用pipefail，测试失败不会被tee吞掉。
4. CI安装与本机相同的pypdf6.10.0，使真实PDF页数/损坏文件的反证不再因缺少库而跳过。官方PyPI元数据已确认Python>=3.9及通用wheel。

上述改动提高可检查性和防回归能力，本身不作为生产准确率上涨的证据。页眉区域错误已于2026-11-04完成完整HTTP与102页WPS原生复验，正文页眉从“摘要/插图清单”恢复实际章名；另补严格99%目标门控，未放宽验收。实际结果、保全证据与未完成项见 `docs/accuracy-99-system-audit-20261104.md`。

## 不采用的危险简化

- 1.5倍行距不能固定换成24pt。OOXML在auto模式下使用240分之一行单位，1.5倍为360；exact/atLeast使用点的二十分之一。[Microsoft行距说明](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.spacingbetweenlines.line?view=openxml-3.0.1)
- 两字符缩进不能普遍固定为420twips；字符单位和实际字体/文档网格有关，应保留字符单位或在有完整证据时换算。
- 三线表、A4、二级目录1cm、每类至少3个样本等不能作为所有学校的默认硬要求；单条明确规范也可以成为有效证据。
- 正文研究表的行列数不能被要求等同模板示例；需要保全源表拓扑和数据。
- 为七种边界各加一两个工程样例，不能自动满足独立论文、学校、人工标注及全页证据的生产配额。

未改冻结材料、期望标签、生产验收阈值；未安装上游格式化器、提交论文、推送代码或部署远端。
