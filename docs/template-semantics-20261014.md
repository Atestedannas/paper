# 中文模板说明语义修复与验证

本批于 2026-10-14 开始，2026-10-15 完成检查；输出目录保留开始日期。所有改动在当前工作区，未提交、推送或部署。

## 依据与判断

本批参考 Microsoft 公开的 OOXML / Open XML SDK 文档和官方项目。它们可以证明 Word 属性的单位、作用范围和继承行为，不能证明中文自然语言理解达到某个准确率。中文语义处理的证据来自可复现的错误、独立预期负例和原生 DOCX 闭环。

- [SpacingBetweenLines.Line](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.spacingbetweenlines.line?view=openxml-3.0.1)：auto 的 line 按 1/240 行；物理行距按 1/20 磅。
- [LineSpacingRuleValues](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.linespacingrulevalues?view=openxml-3.0.1)：XML 值区分 auto、exact、atLeast。
- [Indentation](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.indentation?view=openxml-3.0.1) 与 [Word 缩进实施细则](https://learn.microsoft.com/en-us/openspecs/office_standards/ms-oi29500/138732dc-507a-4164-af66-808c2fd9f2f9)：字符单位和物理单位独立，且有继承和覆盖关系。
- [Microsoft Open XML SDK](https://github.com/dotnet/Open-XML-SDK)：参考其公开文档模型及编码语义；没有引入 .NET SDK 或新依赖。

## 已修复的原因及对应行为

### 主体范围、续句及脚本范围

旧编译器给整段先选一个角色，再搜所有字体、加粗、对齐词。正文与图题在同一段时，图题的居中可能进入正文。

现在先拆主语与属性子句，明确主体可切换角色；“图题、表题”可共享同一要求；无主语的属性只在已知范围内继承。未知主体会停止继承。角色名称与数值分别提取，不以学校名决定值。

例如“正文采用小四号宋体，行距固定值20磅，首行缩进两个字符，不加粗；图题采用五号宋体，居中。”分别得到正文24半磅/400 exact/200字符单位/不加粗，以及图题21半磅/居中；图题不改变正文的对齐。

正文内“英文和数字字体为 Times New Roman”只属于正文，不能传播给图题、标题等全部角色。全局西文字体说明只接受明确的全局句式。

字体与字号可分句提取，例如“正文字体为宋体，字号为小四号”。仿宋_GB2312 等名称保留全名。Arial Narrow 不再因包含 Arial 被降为 Arial；暂不支持可靠读取的名称变体保留复核。

### 语气、否定与冲突

“可采用”“建议”“或”“不要求”“无需”等不转为单一强制值；涉及的属性保留未解决证据。明确的“不加粗／不得加粗”可编码 false；否定居中不能推断成居左。混合否定范围不确定时，保守复核。

同段独立的肯定要求继续执行；不再因为另一个子句有“不得”就丢弃整段字体、字号、行距要求。旧分页、总体字体、表格内标题示例等分支也遵守语气保护，防止绕过新编译器。

相互矛盾的确定要求仍保留冲突；原有样例冲突保护没有取消。

### 中文说明区入口

此前新编译入口部分依赖英文占位符。现在明确的“排版说明／格式要求”等说明区可进入编译。正文说明小节里的独立行距、字号、缩进段落可以继承正文对象。

说明范围到真实正文、摘要、目录等边界关闭；图题、脚注、表格、页眉等其他对象会终止正文的无主语继承，避免脚注小五号和12磅行距污染正文。没有明确说明范围的自由论文散文不全篇扫描为规则。

### Word 单位及实际写回

- 固定20磅 → line=400 / exact；最小20磅 → line=400 / atLeast；1.5倍 → line=360 / auto。不可互相替代。
- 明确首行缩进会清理竞争的悬挂属性；左右字符缩进保持各自单位，未用字号猜 twips。
- 旧 ApplyFormatRules JSON 入口把0.74厘米猜成2字符的常数已移除：0.74cm → 420twips，2.54cm → 1440twips；字符值仍按百分字符。未知、矛盾、非法单位不猜。此旧入口当前无生产调用，因此不把它说成现有三模板复核下降的原因。

## 主要代码

- internal/core/templateprofile/normative_semantics.go：主体、续句、语气、未解决属性证据。
- internal/core/templateprofile/normative_layout.go：属性编译及旧分支保护。
- internal/core/templateprofile/body_evidence.go：已确认说明区入口、旧正文解析的属性范围保护。
- internal/core/templateprofile/profile.go：当前模板解析接入和旧 JSON 单位编码修复。

没有新增 OCR、外部模型调用、服务、API、依赖或审批流程；每次仍读当前选择的模板。

## 测试及实际结果

新增 normative_semantics_test.go、confirmed_guidance_test.go、format_rule_indent_test.go、semantic_guidance_test.go。重点覆盖：多角色串句、并列主体、属性续句、独立字号字体、脚本范围、可选和否定、旧分支旁路、长字体名、厘米单位、说明区边界及冲突保留。

原生 DOCX 闭环验证了“读取中文说明模板→分别修正文和图题→保存→重新读取验证→第二次幂等检查”。同时独立检查保存 XML 的正文对齐、图题居中/字号与文字内容。负例先出现失败，再在修复后通过。厘米18组测试中只纠正了一条原来错误的旧单位测试期望，没有修改冻结76例。

已通过：

- go test ./internal/core/... ./internal/service ./pkg/fileprocessor ./internal/eval
- go vet ./...
- go build ./...

日志：output/semantic-full-tests-final-20261014.log、semantic-vet-20261014.log、semantic-build-20261014.log。

三模板真实论文开发回归：

| 模板 | 计划节点 | 复核节点 | 格式/内容/结构自动验证问题 |
| --- | ---: | ---: | --- |
| 重庆文理 | 667 | 503 | 0 / 0 / 0 |
| 四川师大 | 667 | 414 | 0 / 0 / 0 |
| 南开 | 667 | 573 | 0 / 0 / 0 |

复核数量与上批相同，三套输出 ZIP 所有部件及整包 SHA-256 均与上批相同。本批修复由新增困难负例和中文说明模板闭环证明，不能宣称这三份既有输出格式又提高了多少。这是同一篇论文跨三模板，不是三篇独立论文。

冻结 engineering-v2 仍是76例、SHA-256 cee3ef87e680e728210c86354066f175208b6c0d533a1e30761d68a2c5e32a7d；强制原子288/288，整篇71/76=93.42%。5篇复核样本仍计未通过，新增测试没有并入原分母。

输出：output/template-semantics-20261014/，包括retest-final.log、frozen.json、三份role-report.json/role-output.docx、analysis/pareto.json、zip-comparison.json。

## 尚未证明的部分

- 生产整篇≥95%尚未达到或得到独立人工验证，工程原子100%不替代整篇指标。
- 未完成完整人工标签、全页面视觉验收或第三方系统验收。无标签的解析F1、检测F1仍未评估。
- 本批是有明确说明范围和支持语法的确定性语义编译，未声称任意学校自然语言都已理解；未支持或存在歧义的要求继续复核。
- 模板缺规则、目录高层级证据、复杂公式等既有问题仍保留。不能因减少复核而取消保护或改验收分母。
