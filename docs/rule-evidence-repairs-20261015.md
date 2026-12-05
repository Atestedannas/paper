# 当前模板规则取证与误改保护修复 2026年10月15日

本批于2026年10月16日完成空行修复后的收口测试。

本批已修改代码，并用原工程集及同一篇公开中文原生论文跨三模板重跑。复核节点合计从1490降到1217；这是规则覆盖诊断的改善，不是整篇准确率。冻结工程集仍为原子288/288、整篇71/76（93.42%），尚未达到整篇95%。没有删除失败或复核样本，没有更改标签和分母。

## 本批修改

1. **补读当前模板的参考文献明文要求。** 支持编号前缀、中文“参考文献的格式说明／书写格式”段落及分句续接；提取字体、独立“字号”声明、固定行距和段前后距。重庆文理模板中的“宋体、居左、五号、固定22磅、段前后0行”现在可以进入确定规则，不再因缺少可采样的参考文献段落而整体漏过。示例小节会结束说明作用域，规则不扩散到正文或标题。
2. **保留否定、范围和冲突。** “不是小四号宋体”“不小于五号”“1.2～1.5倍”“四至五号”不会成为精确格式要求。范围涉及的属性保留复核，同句其他确定属性仍可执行。居中要求不能擦掉独立声明的缩进或缩进冲突。当前只覆盖已测试的表达，不声称理解任意自然语言。
3. **隔离目录缓存，补齐明确的目录级别。** 沿OOXML复杂域／简单域边界识别TOC缓存，跟踪跨段指令和嵌套PAGEREF；缓存不再被当成章标题或模板说明。只有完整TOC域加确定同级样式时保留目录样例。当前模板styles.xml里有明确同级目录样式、但缓存未出现该级别时，可读取该样式和继承链补规则；不从相邻层级外推缩进。样式ID／名称冲突、缺失和循环继承继续阻断对应证据。
4. **按实际文字使用的字体槽位取证。** 纳入中文标点、全角字符、hint及cs/rtl作用域；未知作用域保留复核。主题字体存在但当前模板无法解析时，不再误用同槽旧具体字体，也不能被其他样例投票覆盖成确定要求。纯中文样例不能独自证明应使用哪种西文字体。
5. **堵住渲染验证的错误通过。** 重复标题不再取第一个命中；目标全文必须完整且唯一，字体／字号检查覆盖全部目标片段。只检查到部分文字、后续片段字体错误、几何证据不完整时保留失败或复核。仅在同页、同基线且相邻的片段间合并证据，不跨行、跨页或跨栏拼接目标。
6. **空行与结构段分开计数。** 独立源文件对照发现，旧计数只检查普通文本是否为空，会把分节符宿主和说明文本框误当标题前空行。修复时用统一保护条件，遇到节、域、公式、绘图、书签等保护对象即停止计数；只采真实连续空段或明确“空一行”的既有注释，避免向学生论文额外插入这些伪空行。

主要实现位于`internal/core/templateprofile/{profile,body_evidence,normative_semantics,normative_layout,toc_identity,font_selection,effective_format,script_sampling,style_consensus}.go`与`internal/core/renderverify/{renderverify,text_style_target}.go`。新增原生DOCX保存重读测试位于`internal/core/templateapply/{reference_guide_roundtrip,declared_toc_roundtrip}_test.go`。

## 依据与验证方式

字体槽位、hint、cs/rtl及主题／具体字体的层级关系依据[Microsoft Word rFonts实现说明](https://learn.microsoft.com/en-us/openspecs/office_standards/ms-oi29500/aef3c9a6-5d6c-434b-90b7-85e761fd8e62)。行距和缩进保持OOXML原生单位，依据[SpacingBetweenLines.Line](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.spacingbetweenlines.line?view=openxml-3.0.1)与[Indentation](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.indentation?view=openxml-3.0.1)。具体学校取值来自本次实际读取的模板原文，不来自微软文档或学校预设。

分节属性可以存放在一节最后一个段落的属性中，依据[Open XML SDK SectionProperties说明](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.sectionproperties?view=openxml-3.0.1)。因此“该段普通文本为空”不足以证明它是学校要求的排版空行；停止跨越结构边界是本系统的保守取证策略。

先以负例复现，再修复并验证：明文说明漏读、示例作用域、否定／范围、显式缩进、目录缓存污染和身份冲突、字体作用域及未知主题、重复渲染目标与后续片段错误。原生DOCX测试执行读取模板→修复→保存→重读→验证，并独立核对目标XML、周围内容、普通／复杂字号隔离及对象保全。

通过的命令：

```powershell
go test ./internal/core/... ./internal/service ./pkg/fileprocessor ./internal/eval -count=1
go test ./internal/core/templateprofile ./internal/core/templateapply ./internal/core/renderverify ./internal/core/verify -count=1
go vet ./...
go build ./...
```

公开样本测试另设绝对路径`PAPER_PUBLIC_THESIS_DIR`、`PAPER_PUBLIC_OUTPUT_DIR`和`PAPER_EVAL_REPORT`，运行`go test ./internal/eval -run 'TestAccuracy|TestPublicThesisRolePipeline' -count=1 -v`。未设置这些环境变量的普通测试不能替代公开样本实测。

## 同分母的结果

| 模板 | 计划节点 | 上批复核 | 本批复核 | 修复返回计数 | 保存重读格式／内容／结构问题 |
| --- | ---: | ---: | ---: | ---: | --- |
| 重庆文理电气 | 667 | 503 | 332 | 523 | 0／0／0 |
| 四川师大自考 | 667 | 414 | 312 | 509 | 0／0／0 |
| 南开生科 | 667 | 573 | 573 | 500 | 0／0／0 |
| 合计 | 2001 | 1490 | 1217 | 1532 | 0／0／0 |

确定属性修复和其他属性复核可同时存在。“修复返回计数”沿用函数返回值，可能包含空段操作，不作为独立原子分母。重庆文理减少171个缺失参考文献规则节点；四川师大减少51个缺失目录规则节点及51个由目录缓存混入标题造成的冲突节点。南开没有下降，没有为了得到改善数字而放宽证据。

本批是宋飞扬公开论文《MMC-MTDC输电系统建模与控制策略研究》分别套用三模板，**是一篇论文的三次兼容性测试，不是三篇独立论文**。来源、授权和原件信息沿用`docs/public-thesis-audit-20261002.md`。

冻结工程集SHA-256仍为`cee3ef87e680e728210c86354066f175208b6c0d533a1e30761d68a2c5e32a7d`，76例、288原子。五个未整篇通过样本包含预期保护／复核，不能把它们改成静默通过来达到95%。该工程集尚无独立人工完整验收；页面、表格、页眉页脚、目录原子分母仍为0，不能把这些类别写成100%。

## 交付位置与边界

最终输出、三份角色报告、冻结结果、Pareto、测试日志和独立源文件对照审计位于`output/rule-evidence-closeout-20261015/`。本批中间结果另留在`output/rule-evidence-20261015/`；修复空行前的版本保留在`output/rule-evidence-final-20261015/`，不覆盖旧结果。复核节点和逐属性证据见最终目录下`analysis/review-nodes.csv`、`review-properties.csv`及`pareto.json`。

保留每次读取当前模板、确定属性自动修复并验证、冲突属性复核及原OCR开关；未增加API、Go依赖、审批或服务架构。本批没有把字符缩进按字号简单换成twips，也没有用无证据的目录级别回退、公式默认值或参考文献豁免减少分母。

独立源文件对照审计记录在`independent-source-output-audit.json/.md`。修复空行前的源文件对照发现，四川师大误增1个、南开误增5个空段；追溯模板发现其中包含分节符宿主和说明框，而不是可以直接复制的纯空行。修复后从原件重跑，三份输出的额外空段均为0，段落与原文本节点数保持。不能把此前profile的空段计数当作学校明文要求。

收口版的1244个既有段落、9758个文本节点顺序、83个媒体文件字节、158个公式节点、正文域与超链接、10个表格的拓扑及277个单元格内容绑定均通过独立对照。空段位置、原模板结构和两版输出的差异详见`blank-padding-evidence.json/.md`；南开参考文献前的两个普通空段位于分节宿主之前，不能跨节采成该标题当前页的空行要求。

既有流程仍新增5个页眉STYLEREF域及settings更新域标记，严格非document.xml字节对照保留这6项差异；不能说“整个ZIP字节不变”或通用XML变更白名单已通过。原件没有脚注、尾注、批注和修订，这些真实文档类别仍标未覆盖。

LibreOffice已将重庆文理输出121页、四川师大输出200页全部渲染成PNG；证据位于`render-cqwu/`与`render-sicnu/`，`pages.json`绑定PDF及每页PNG的SHA-256。仅抽查重庆文理第78页、四川师大第16／17／18／107页，**没有完成全部页面视觉验收**。抽查确认四川师大目录“参考文献55”与目标页脚88不符；英文目录另有罗马页码换行问题需复核，已保留失败／待复核记录。该测试只调用角色核心修复，没有调用服务中的`refreshLocalTOC`；不能把生成PDF当成目录缓存已刷新或服务级验收。南开本批没有重新渲染。

完整独立人工标注、所有页面视觉验收和第三方格式检测仍未完成。渲染成功表示能生成页面，不能证明孤行、题注关系、分页及所有学校要求均正确；新负例也不加入冻结指标分母。
