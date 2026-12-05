# 模板证据作用域与混合正文修复（2026-10-14）

## 实际判断

方案中字体采样、公式规则入口和保留局部强调的基础格式修复有实现价值。不能据原文预计消除 400+ 节点，也不能把减少复核称为生产准确率提高。

核查发现：FontHint 并不在 combinationFields；相关复核主要由有效样式解析中的 mixed 汇总产生。未声明值本来就不会被 retainPropertyConflicts 当作不同声明参与冲突。hAnsi 不是 Basic Latin 的别名。

## 已修改

1. **字体采样作用域**：aggregateStyleRules 使用实际 run 的脚本证据；存在相应可见文字样例时，不让其他脚本中未使用的字体槽位声明造成冲突。原 Sources 不变；没有任何相应文字样例时保留声明和分歧，不猜学校规则。hint 敏感的非 ASCII/CJK 字符保留候选，不使用简化脚本函数证明槽位不存在。FontCS 未作这种推断。
2. **hint 保全**：混合 run 的 hint 是观察记录，不是必须统一的模板要求；保留各 run 原 hint，不从样例多数值重新写整段。也堵住有 Sources 却缺少汇总 hint 证据的路径。明确的 literal/explicit_requirement 规则仍遵守既有接口语义。没有按中英文比例重算 hint。
3. **公式规则**：formula/formula_number 接入规则键；识别模板中的显示 OMML 样例，仅抽取段落属性；支持明确的“公式居中”“编号右对齐”等文字，以及既有参考文献字体字号说明。执行和验证都剔除公式字符格式，保留 OMML/编号文字。孤立编号不靠形似推断为有效样例；模板占位保护仍有效。没有公式规则时继续复核。
4. **混合正文**：模板当前 body 规则至少具有一项已解决的明确基础格式说明，且原保护原因仅为混合正文格式/强调时，才允许这一专用路径。确定段落属性和 run 的字体/普通字号可以执行；加粗、斜体、颜色、上下标、下划线、删除线等保留。按 run 的可见脚本设置支持的字体槽位，不写复杂文字字号/字体或 hint。只接受简单文本 run；域、书签、批注边界、修订、绘图、显式 cs/rtl 等继续复核。身份缺失或歧义不能绕过。写回前逐 run 对比除允许字体/字号外的受保护签名；保存后重新读取验证与幂等检查。
5. **报告保护**：保存后验证失败的属性进入 VerifiedFormatPlan 的复核列表；不能因为计划 Apply=true 就显示已解决。公开语料报告从验证后的计划统计复核。

主要源码：

- internal/core/templateprofile/script_sampling.go、effective_format.go、executable_style.go、formula_style.go、normative_layout.go、profile.go
- internal/core/templateapply/mixed_body.go、role_plan.go、verified_plan.go
- internal/core/documentrole/template_notes.go
- internal/eval/public_thesis_test.go

## 没有采用的推断

- 没有把“字符数 × 字号”当成通用、已证明的 Word 缩进等价关系。当前规则不足以保证字体度量、字符单位和实际布局一致；保留原单位及真实冲突。
- 没有直接继承低级目录样式或外推缩进。相邻级别样式不必相同，无当前模板证据不能替代目标级规则。
- 缺少学校规则继续未验证/复核，仍使整篇未通过。不能单列后排除失败分母。
- 混合正文不是全面开放；纯样例、不明确的规则及复杂边界仍保守保护。未修改冻结语料的期望标签。

## 核验依据

- [Microsoft：rFonts 字体槽位与 hint、cs/rtl 的作用](https://learn.microsoft.com/en-us/openspecs/office_standards/ms-oi29500/aef3c9a6-5d6c-434b-90b7-85e761fd8e62)。Basic Latin 使用 ascii；其他 Unicode 区段及 hint/lang/cs/rtl 有条件分配，所以不能由“中文/英文比例”重算整个段落 hint。本次也未实现完整 Word 排字引擎。
- [Microsoft：ind 的 Word 实现说明](https://learn.microsoft.com/en-us/openspecs/office_standards/ms-oi29500/138732dc-507a-4164-af66-808c2fd9f2f9)。字符单位还涉及覆盖/继承行为；本次不把单位相似当成确定性规范等价。

## 实测结果

前次基线为 output/root-cause-20261014/final；本批最终报告为 output/evidence-scope-20261014，retest-final.log 对应最终语料重跑。

| 当前所选模板 | 前次复核节点 | 本次复核节点 | 本次复核节点－属性对 |
| --- | ---: | ---: | ---: |
| 重庆文理 | 503 | 503 | 289 |
| 四川师大 | 489 | 414 | 540 |
| 南开 | 589 | 573 | 2201 |
| 合计 | 1581 | 1490 | 3030 |

每套计划仍为 667 节点；是同一篇公开论文在三套模板下的开发检查，不是三篇独立论文。减少 91 个复核节点，约 5.76%，不是预计的数百节点。部分原来整段保护的段落现在可执行确定属性，因而暴露更多独立属性冲突，节点－属性对不能和节点数混用。三套模板的格式验证、可见内容保全、结构保全问题均为 0，但仍有复核，不能计为整篇通过。

三个模板都仍有 73 个 formula 缺规则节点；重庆文理仍有 171 个 references 缺规则节点；四川师大仍有 51 个 toc_entry 缺规则节点。新增入口不会制造模板中不存在的规则。本批真实论文中混合保护原因从每套 94 变为 24，不等于每套 70 个全部验收通过：其他冲突仍计复核。

冻结工程集保持 engineering-v2、SHA-256 cee3ef87e680e728210c86354066f175208b6c0d533a1e30761d68a2c5e32a7d：76 例、强制原子 288/288；整篇 71/76（93.42%），既有 5 篇复核保留。工程标签不是独立人工生产标注，生产 ≥95% 未评估。

## 验证范围

- 缺陷测试先复现再修复：混合 hint、脚本采样、实际字体分歧、显示公式抽取与段落写回、混合正文基础修复、复杂边界拒绝及验证报告。
- 新增负例不并入 76 例冻结指标；样例字号/字体未修改冻结期望。
- 已通过 core 全包、service、pkg/fileprocessor、eval 测试，go vet ./...、go build ./...。
- 三套输出相对前次输出，除 word/document.xml 外所有 ZIP 部件字节一致。独立 audit_outputs.py 在公开列出的格式元素白名单外做 XML 结构/属性/文本比较，结果一致。该脚本是本批对照审计，不是全生产流程逐属性授权门禁；不能称整份 document.xml 字节相同。
- 原件有 paraId 的 1244 个段落逐 run hint 对照，三套输出均无 hint 序列变化。
- 公式回归直接断言 OMML/编号 run 保留；混合正文断言斜体变量及强调、hint、复杂字体值保留；复杂边界整段 XML 原样保留，且输出报告继续复核。
- 本批没有完成全页面渲染及人工视觉验收，不由程序零问题推出视觉全部正确。

未增加 OCR、服务、API、依赖或审批；没有使用学校固定参数或旧缓存执行，没有删除失败样本。后续需继续补当前模板规范证据、独立人工标签和全页面验收。
