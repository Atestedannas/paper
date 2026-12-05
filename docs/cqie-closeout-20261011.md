# 重庆工程学院已发现问题修复记录

2026-10-11。本轮直接修复上一份报告中的页码换行、旧章节页眉、关键词西文字体及目录缓存问题，并以同一篇学生论文重新验证。原始论文及学校模板未覆盖；没有调用OCR、增加Go依赖或部署到服务器。

## 修改了什么

| 问题 | 代码处理 | 本篇最终结果 |
|---|---|---|
| 页码被拆为两行 | `pkg/fileprocessor/page_number_frames.go`：仅选择居中且只含PAGE字段与数值缓存的页脚文本框，扩大其宽度；同步处理DrawingML与VML备用表示。清除框内继承的首行、左右及悬挂缩进，保持原字段、编号格式和文字。 | 43页中，前置编号I–IV、主体编号1–35连续；无跨行页码，最大物理页面居中偏差约0.13磅。 |
| 第7章页眉仍显示第6章 | 复用动态STYLEREF页眉修复，并将内置标题的数值选择器转换为文档实际声明的样式名称，避免LibreOffice显示“引用源未找到”。 | 第38个物理页显示“7 结论”，没有字段错误。 |
| 中文关键词中的英文仍为宋体 | 从当前模板的明确“英文和数字字体为…”要求提取ASCII及hAnsi规则，保持中文字体独立；修复确定规则解除冲突后仍残留的整体复核标记。 | JavaScript、Vue3、MVVM为12磅Times New Roman；中文关键词内容仍为12磅宋体。标签按原有独立标签规则处理。 |
| 修改后目录页码过期 | 测试接入已有本地分页刷新，执行渲染、更新页码缓存、再次渲染核对；真实文档测试要求全部条目验证成功。 | 61/61条已验证、无未验证项、排版稳定。 |
| 页码刷新后目录节点“丢失” | `TOCEntryIdentity`使用内部书签目标与标题文字组成身份，要求更新前后均唯一，不包含可变化的页码缓存。重复链接、改变目标或标题仍拒绝自动定位。 | 刷新后原来55条定位误报消失，最终文件格式校验0项问题。 |
| 测试未覆盖最终输出 | 集成入口补上页眉页脚修复；服务在目录更新后重新验证角色定位和格式；增加最终文件测试并绑定SHA256。 | 最终DOCX格式、内容、结构校验各0项问题；再次执行页眉页脚修复文件哈希不变。 |

初版修复发现页码偏右约9磅，进一步查明为页脚继承两字符首行缩进，已在上述专用页码框内修复；中间失败文件和日志保留，交付以`verified`目录为准。

## 规则来源

用户明确确认了英文与数字使用Times New Roman，但原学校模板没有一条覆盖所有角色的通用西文字体文字要求。本轮生成了单独的`templates/reviewed-template.docx`，在规范区注明用户审订补充和来源；没有伪称是学校原文，也没有把该字体当作所有学校的默认值。

本轮输出选择的是这份审订模板。以后需要同样的补充规则，应选择这份模板；选择未经审订的原模板，不会隐式套用这条用户补充。提取代码另以Arial测试，验证字体值来自当前模板。

## 验证及范围

- 最终回归：`go test ./internal/core/... ./internal/service/... ./pkg/fileprocessor/... ./internal/eval/...`全部通过；`go vet ./...`、`go build ./...`通过。日志见`regression-verified.log`、`vet.log`、`build.log`。首次回归中的旧页眉字段期待值已随兼容修复更新，失败日志保留。
- 增加或更新测试：PAGE文本框与备用表示、非PAGE/非数值文本不修改、重复修复幂等、动态页眉样式、明确规则解除复核、目录身份在缓存更新后保持稳定、重复链接及更改标题/目标拒绝定位、最终文件重新读取验证。
- 实际闭环：原始DOC的既有转换副本 → 当前审订模板 → 段落修复 → 页眉页脚修复 → 本地目录刷新 → 最终DOCX校验 → LibreOffice PDF → 页码与字体坐标检查。
- 最终43页均已渲染成图片并记录哈希；查看了关键词、第7章页眉、罗马及阿拉伯页码的局部图片。全篇所有视觉属性的独立人工验收仍未完成，页面清单保持pending。
- 计划节点264、实际修改229、复核节点162。复核计数不是准确率分母，剩余复核没有删除或当作通过。不能据此宣称整篇生产准确率达到95%。
- 字体结论同时核对DOCX的文字片段属性及PDF实际字体；页码结论来自最终PDF，目录结论来自二次排版验证。Microsoft Word/WPS的实际交互显示本轮未运行。

## 最终文件与证据

工作区相对路径如下：

- `output/cqie-closeout-20261010/verified/199001016秦发强+毕业设计论文-reviewed-template-role-output.docx`
- `output/cqie-closeout-20261010/verified-pdf/199001016秦发强+毕业设计论文-reviewed-template-role-output.pdf`
- `output/cqie-closeout-20261010/templates/reviewed-template.docx`
- `output/cqie-closeout-20261010/template-provenance.json`
- `output/cqie-closeout-20261010/verified-page-audit.json`
- `output/cqie-closeout-20261010/verified-pages/pages.json`
- `output/cqie-closeout-20261010/verified-details.png`
- `output/cqie-closeout-20261010/verified-toc.log`
- `output/cqie-closeout-20261010/delivered-verification.log`

最终DOCX SHA256：`5b5556f177c73347551425a5db3ad8cff3b0ba9f70c2e8daad7750243af8714f`。

原始学生DOC SHA256仍为：`13e463708b1dd9dc418c48459476f78d5c2dc920042742693d7fc7344de0922b`。
