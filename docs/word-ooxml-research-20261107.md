# Word 原理与模板装配路线核验

2026-11-07。按用户要求查询 Microsoft 官方文档及开源项目官方资料，并对照当前仓库。本文是研究结论，没有修改生产代码、安装新依赖或证明生产准确率。

当前可复核的严格工程整文指标仍为 **71/76=93.42%**，来自固定工程语料；它不等于学生真实论文的生产合规率。本批跨校匹配和模板自检也不能直接提供一个可信的生产百分比。95%或99%需要独立标注、固定分母及整文/全页验收，不能用属性检查通过率替代。

## Microsoft 原始资料确认的关键规则

| 问题 | 官方事实及对本项目的含义 |
| --- | --- |
| 样式与直接格式 | Word按文档默认值、表格、编号、段落样式、字符样式、直接格式逐层应用属性；`basedOn`形成样式继承链。不能只看段落自身有没有`w:sz`、`w:spacing`，也不能把段落标记的字号当成所有可见run的字号。[RunStyle层级](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.runstyle?view=openxml-3.0.1)、[BasedOn](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.basedon?view=openxml-3.0.1) |
| 行距的单位 | `lineRule=auto`时`line`按1/240行解释；固定值/最小值按1/20磅解释。因此`360/auto`是1.5倍，不能改写成固定18磅或24磅。数值和计量方式必须成对解析、应用和校验。[Line](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.spacingbetweenlines.line?view=openxml-3.0.1) |
| 段前后间距的隐藏优先级 | `beforeLines/afterLines`按1/100行计算。Microsoft的Word实现说明进一步指出：较早样式层中的相关**非零行单位间距**可以覆盖后层的非行单位间距。因此只在段落写`before=120`，仍可能无法得到6磅。必须检查继承的行单位和自动间距，不能简单认为“direct格式总是赢”。[BeforeLines](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.spacingbetweenlines.beforelines?view=openxml-3.0.1)、[Word实现差异MS-OI29500 §2.1.60](https://learn.microsoft.com/en-us/openspecs/office_standards/ms-oi29500/264a0139-8174-4574-b20d-ab778e770931) |
| 自动段间距 | 自动间距可以使手写的`before/beforeLines`失效；省略自动间距属性又可能继续继承。明确的学校磅值规则需要同时解决这些竞争属性，而非只检查XML里是否出现目标数字。[BeforeAutoSpacing](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.spacingbetweenlines.beforeautospacing?view=openxml-3.0.1) |
| 标题和下一段的关系 | `keepNext`要求尽可能与下一段同页，且能形成跨多段的链，整链放不下时可能整体推到新页；省略也可能继承。目录标题宜与首条目录关联核验，不能给整个目录链盲目加`keepNext`。[KeepNext](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.keepnext?view=openxml-3.0.1) |
| 分节和奇偶页 | `sectPr/type`描述**当前节**相对前一节如何起排；`oddPage/evenPage/nextPage`不是等价的普通分页。规则既要写到正确节，还要核对页眉页脚、页码起点和实际渲染页。[SectionType](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.sectiontype?view=openxml-3.0.1) |
| 目录与页码缓存 | `updateFields`是让支持域计算的应用在打开时尝试更新的设置，不能证明服务端已经算好结果。Word区分“仅更新目录页码”和“更新整个目录”；后者会改变条目，因此需要分别验证文本与页码。[UpdateFieldsOnOpen](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.updatefieldsonopen?view=openxml-3.0.1)、[更新目录](https://support.microsoft.com/en-us/word/update-a-table-of-contents)、[TableOfContents.Update](https://learn.microsoft.com/en-us/office/vba/api/Word.TableOfContents.Update) |

对正在排查的TOC样式间距问题，官方文档支持“先查有效属性及单位竞争”的方向。它**不支持**在所有学校、所有共享样式上统一删除行单位。若尝试在受影响段落直接写对应`beforeLines/afterLines=0`以解除继承，仍要用原生排版测量章目录实际段前是否保持6磅；0不是一个可脱离上下文使用的通用重置指令。若选择修改或派生样式，必须证明作用域只覆盖本次已确认的目录段，不能连带改变正文。

## 值得借鉴的项目及边界

| 官方项目 | 可借鉴的具体做法 | 不应直接推导出的结论 |
| --- | --- | --- |
| [Microsoft Open XML SDK](https://github.com/dotnet/Open-XML-SDK) | 把DOCX当成有关联的部件包，使用明确元素、属性和包关系，并为输出做结构校验。 | 换成该SDK不自动带来学校规范覆盖、可靠角色识别或正确分页。 |
| [docx4j](https://github.com/plutext/docx4j) | 学习SDT内容控件、Custom XML数据绑定和块级装配。其官方材料明确讨论Word会拆分run，建议从表面变量替换迁移到内容控件；复杂内容可按绑定插入，并支持重复/条件结构。[官方迁移说明](https://www.docx4java.org/blog/2018/04/from-variablereplace-to-opendope-data-binding/) | 不能把任意学校示例稿直接当成已经标注好槽位的模板，也不能认为图片、编号和引用关系会由纯文本替换自动保全。 |
| [docxtpl](https://docxtpl.readthedocs.io/en/stable/) | 在Word里准备模板，分别使用段落、表格行、run等层级的标签；普通文本填充可保留当前位置样式，支持子文档装配。 | 该工具本身不负责从任意学生稿准确发现标题/正文。普通标签不能跨run/段落使用；`RichText`还可能移除模板原字符样式，XML转义也需处理。 |
| [Pandoc](https://pandoc.org/MANUAL.html#option--reference-doc) | 学习“结构AST与输出样式分开”的设计，以及统一语义角色映射到目标样式。 | `reference.docx`主要贡献样式、页面和页眉页脚，**其正文内容会被忽略**，不是完整学校封面骨架填充。官方也说明其中间模型不涵盖所有复杂结构，不能承诺任意复杂DOCX往返无损。[官方手册说明](https://pandoc.org/MANUAL.html#description) |

## 最相关的五步改进

1. **先修有效属性的语义。** `templateprofile`保留原生单位、继承来源及冲突；`templateapply`和最终检查共用同一对象。优先解决本轮已经复现的“目录段前磅值被继承行单位覆盖”等错误。验收要比较Word实际有效格式与渲染位置，不只比较写入值。

2. **把正文、标题1/2/3识别成结构树，并保留不确定性。** 对照`paperast → roleclassify → FormatPlan`，联合段落/字符样式、自动编号及级别、章节位置、邻居、字段/题注对象证据；字号和加粗仅是辅助信号。中英双语章标题需要先判断是否同一标题组，不能把两个相邻一级标题都强制另起页。低置信度进入复核，而非自动套正文。这是结合本项目代码及上述Word层级事实的工程建议，不是这些开源项目已经替本项目实现的能力。

3. **支持经过准备的“模板骨架填充”，继续保留原稿就地修复。** 用户提出的路线可行，适合官方封面、页眉页脚、前置表格、固定声明布局及明确内容槽。先为每个模板建立命名SDT/槽位：封面题目、作者信息、摘要、目录、正文块、参考文献、附录。学生稿先解析，再把原始富文本块绑定到槽位；不要按段号或大字符串直接替换。这与docx4j/docxtpl的模板准备思路一致。

4. **跨文档复制时同步处理关系图，禁止只搬文字。** 保留原始OMML、媒体、复杂表格、脚注/尾注、批注、书签与域；为跨包的`rId`、样式、编号、书签等建立冲突映射。Microsoft的富内容插入资料明确要求保留被内容引用的图片及关系部件，否则会出错。[OOXML包与关系说明](https://learn.microsoft.com/en-us/office/dev/add-ins/word/create-better-add-ins-for-word-with-office-open-xml)。仓库已有`templatecompile`、`blockmap`、`transplant`，不是从零重写；应先在其上增加明确槽位和无损约束。当前transplanter仍含整块重建、文本fallback和默认格式路径，不能仅开启模式开关就声称任意学生稿无损合规。

5. **用同一原稿做两路线对照，形成独立验收。** 对少量已审核学校模板，同时运行“就地修复”和“模板装配”，对比正文可见文本、OMML规范化结构、图片部件SHA、表格拓扑、引用/书签目标、目标样式和分节；再由明确版本的Word/WPS导出PDF，检查标题不孤悬、空白页/奇偶页、题注和越界，刷新目录后重新验证。分别报告角色识别、格式属性正确率、整文通过率、错误修改率、自动覆盖和人工复核率，不把拒绝修改算作格式已经合规。

建议实施顺序是第1、2步先稳定当前修复链，再对一个有完整人工审核的模板试点第3、4步，最后用第5步比较路线。在原稿含复杂对象、模板没有明确槽位或角色识别仍有歧义时，保留原稿修复路线。两条路线共用规则、证据和验收门，才有办法判断模板装配是否真的提高了结果质量。

本轮实际文件给出一个具体的下一步：英文目录`Summary and Prospect53`没有章号，但其超链接`_Toc168528809`指向正文`总结与展望`的一级标题。单靠目录文字前缀会漏掉这条章目录；现有AST已保留`HyperlinkAnchors`和`BookmarkNames`，应利用这个关系校正角色，并对缺失、重复或冲突链接保留复核。这比继续追加某个学校的标题关键词更有可检查的依据。证据位于`output/multischool-20261105/native-v12/unlabelled-chapter-link-gap.json`，属于尚未实现的关联判定。

本研究未试跑这些外部库、未独立验证全部学校规范、未完成真实论文人工整文验收，因此不提供生产99%的预计值或保证。
