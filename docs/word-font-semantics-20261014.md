# Word 公开实现资料与字体漏检修复（2026-10-14）

## 核对依据

- 微软 Word 实现说明 MS-OI29500 §2.1.88：https://learn.microsoft.com/en-us/openspecs/office_standards/ms-oi29500/aef3c9a6-5d6c-434b-90b7-85e761fd8e62
- 微软开源 Open XML SDK： https://github.com/dotnet/Open-XML-SDK
- 已阅读的 SDK 文档包实现： https://github.com/dotnet/Open-XML-SDK/blob/main/src/DocumentFormat.OpenXml/Packaging/WordprocessingDocument.cs

SDK 的文档包实现可作为包处理的参考，不是 Word 排版引擎。本次字体修复依据微软实现说明中的 Basic Latin 字体槽位规则，没有引入 SDK 依赖。

## 已修复

有效格式汇总此前只对 ASCII 字母与数字检查 ASCII 字体槽位。当英文 run 使用 Times New Roman、独立括号或运算符 run 使用 Courier New 时，后者可能被忽略，错误汇总为字体一致。

现在可见 ASCII 标点和符号同样参与汇总；字体不一致时保留 mixed 证据，不自行选最长 run，也不整段覆盖中文字体。空白与控制字符仍不作为可见字形证据。本次不声称实现完整 Unicode 字体选择算法，复杂文字、语言和 hint 的全部例外仍需分别验证。

## 验证

- 新增四组符号、每组一致/不一致两种字体，共八种组合。
- 修复前括号、运算符、纯标点三组负例失败；含数字的 [1] 是原有可识别的对照。
- 修复后 templateprofile、templateapply、ooxmlpatch、eval 包测试通过。
- go vet ./...、go build ./... 通过。

未执行新的 Word 桌面渲染或全页面视觉验收。未修改 OCR 开关、学校规则来源或历史评测分母。新增回归用例不计作独立人工标注，也不据此宣称整篇准确率达到 95%。
