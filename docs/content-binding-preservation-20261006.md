# 内容绑定保全补强（2026-10-06）

## 实现

`internal/core/repaircontract/content_binding.go` 在共享结构快照中增加三类多重集指纹，使用命名空间感知 XML 流式解析，无新增依赖。

- `structure_note_binding`：脚注/尾注 ID 与所在段落文字、标记顺序绑定，阻断数量不变的目标交换和标记移动。
- `structure_revision_content`：保留 ins/del/moveFrom/moveTo 类型、ID、作者、日期及文字，包括不可见 delText；去掉修订包装也不能静默通过。
- `structure_table_content`：保留外层表格中行、单元格、嵌套表格边界与文字，补充已有拓扑检查，阻断单元格文字交换。

字体、字号和 run 拆分不参与指纹。域缓存不参与文字绑定，允许本地分页刷新；域指令仍保留，域/目录目标验证沿用既有检查。异常沿用服务结构验证和备份恢复路径。未改 OCR 开关、API、依赖或模板读取策略。

负例注入工具增加 note_binding、revision_content、table_content 三类（共 11 类），原值、位置、期望值与来源仍必须显式提供。

## 验证与证据

- 新增七个损坏案例及一个正常格式/域刷新案例；修复前首批四例全部漏检，修复后通过。
- Python 负例矩阵生成测试覆盖全部 11 类，检查原件和未修改包部件不变。
- 真实中文 Song DOCX 套用 CQWU、SICNU、Nankai 三模板：格式/内容/结构问题均 0；复核分别 587、660、662，均不计整篇通过。
- 固定语料保持原分母：强制原子 288/288；整篇 71/76（93.421%）。新负例及模板变体未并入原分母。
- `go vet ./...`、`go build ./...` 通过。
- 回归初次误用了不存在的 internal/fileprocessor 包路径，日志如实保留；正确路径为 pkg/fileprocessor，另存 corrected 日志。

日志与产物：`output/content-bindings-20261006/`。

## LibreOffice 检查

本地 LibreOffice headless 将修复后的 song-cqwu-role-output.docx 导出为 115 页 PDF，未用 LibreOffice 重写 DOCX。PDF 全部 115 页已栅格化并记录哈希，位于 all-pages/pages.json；验收状态全部保持 pending。

人工式视觉抽查由模型查看 PDF 第 45 页表格和第 107 页双栏内容：未见明显文字截断或重叠。该抽查不是独立人工验收，也没有证明所有页面排版正确。

## 边界

这是前后保全，不修复原件错误。脚注/修订 ID 重编号会保守报错；相同文本上下文仍可能身份歧义。表格指纹绑定文字和嵌套边界，不覆盖所有图片、公式与坐标的绑定；域结果文本依赖原有域及渲染检查。允许增加对象的原策略保留。模板移植模式绕过共享结构保全的既有边界不变。

未引入参考文献推断修复或外部服务。没有独立完整人工标注和足量真实高校论文，不能宣称生产整篇准确率达到 95%。
