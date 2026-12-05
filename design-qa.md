# 论文页面视觉核验

final result: blocked

记录日期：2026-10-26。已修复并复核本次选定的两页页眉越界；整篇模板合规、全部页面目视和独立人工验收尚未完成。此次核验对象是论文页面，不是浏览器原型；没有网页交互、控制台或完整可访问性通过声明。

## 实际视觉来源与状态

最初的模板来源为 `output/cqie-closeout-20261010/template-pdf/reviewed-template.pdf`，对应仓库中的用户复核补充模板，不把它称为当前官网最新规范。其第12页中文摘要、第14页目录，与旧候选PDF第4、6页，已在当前任务重新渲染为单张并排图并实际打开：

- `output/pdf-visual-integration-20261025/comparison/pair-001-comparison.png`
- `output/pdf-visual-integration-20261025/comparison/pair-002-comparison.png`

模板包含黄色强调、箭头和规范批注，它们是说明材料，不能机械要求论文也复制这些标注。其目录页的右页眉也出现换行，不能把全部源像素直接当黄金结果。

修复比较的source visual truth是原候选 `output/native-rule-check-20261025/song-cqie-after-final-wps.pdf`，SHA `9c33d8654349e24af1350ca1bf3a5e4a3c764256a8db3ba09ea3226c3cbddd08`；target是新候选 `output/header-spacer-20261026/song-header-gap-final-wps.pdf`，SHA `66ba9857161620b381a364c88e2e5d5884daac4753a5527d2cfca2b555a84bd9`。原候选是缺陷基线；规范依据仍须来自适用模板与原始条款。

viewport：PDF物理页595.30×841.90pt，同一108DPI，双方页面图893×1263px；不缩放拉伸、不伪装CSS viewport或deviceScaleFactor。全幅合成图1810×1299px。状态为同一论文的第6、7页目录，比较范围限定为页眉布局，内容和原始部件保全另有字节证据。

## 核验步骤与健康状态

1. 模板与论文的同角色页面对比：已捕获并实际查看；发现参考示例含标注且本身有不适宜直接照搬的页眉换行，正式适用性仍待确认。
2. 缺陷基线检查：PDF机器观察发现第6、7页右页眉“目录”的bbox越出页面；当前截图确认文字不可见，属P1布局缺陷。
3. 实施局部修复：将普通双标签之间跨run的一段留白合并为一个Tab，保留文字、run格式与其他部件。仅 `word/header6.xml`改变；其他ZIP部件字节一致。
4. 重新导出与复核：受控只读WPS 12.1.0.29161重新导出42页，越界候选2→0；已打开下面两张全幅及两张重点图，确认“目录”回到右页边界内。该P1在本范围已解决。
5. 整篇验收：待完成；本轮没有独立人工标注或全部规范裁决，不能把局部修复视为整篇通过。

## 全幅与重点证据

- 第6页全幅：`output/header-spacer-20261026/render-comparison/pair-001-comparison.png`，SHA `1f330040110ce79fa2acc7c45c101b74233379e544dfda35b2fabdd21dd43bea`。
- 第7页全幅：`output/header-spacer-20261026/render-comparison/pair-002-comparison.png`，SHA `416dbf2893016dad8b93d85aaeee7695a5d328076157414663bebeb342954f2e`。
- 页眉重点：`output/header-spacer-20261026/pair-001-header-detail.png`及`pair-002-header-detail.png`。从对应并排图原像素矩形 `[0,0,1810,165]`裁切，无缩放，已实际打开。
- 独立检查 `output/header-spacer-20261026/independent-scope-proof.json`：42页均重新栅格化比较，只有第6、7页像素变化，变化框均为 `[758,67,893,82]`，位于页眉区域；其余40页栅格完全一致。此项是机器范围证据，不冒充对40页作过人工验收。

## 五项检查面

第6页页眉重点，左为缺陷基线，右为修复后当前导出：

![第6页页眉前后并排证据](C:/Users/user/.config/superpowers/worktrees/paper/docx-closed-loop-task1/output/header-spacer-20261026/pair-001-header-detail.png)

第7页对应状态，左为缺陷基线，右为修复后当前导出：

![第7页页眉前后并排证据](C:/Users/user/.config/superpowers/worktrees/paper/docx-closed-loop-task1/output/header-spacer-20261026/pair-002-header-detail.png)

| 检查面 | 当前证据与边界 |
| --- | --- |
| 字体排印 | 两页修复后标签清楚可见，149条按页字体资源观察有嵌入流；不是149种字体，也未证明字体程序有效性或全部学校字体要求 |
| 间距版式 | 4个连续Tab压成1个，右标签和横线回到页眉范围，选定两页正文区域无像素变化；没有据此裁决所有分节、行距和页码规则 |
| 色彩 | 当前目录页为黑色正文/白色背景；模板黄色说明不属于论文必须复制的正文标识；完整目标色彩规范尚未裁决 |
| 图件质量 | 选定目录页没有图件，本局部视觉对比不评图像质量；整篇机器报告含20次图像绘制及实际PPI/色彩观察，原图压缩史仍未知 |
| 文字内容 | 页眉“目录”和左标签保留；非页眉部件字节不变。目录标题与页码缓存本身的正确性需独立核验，未自动改写或更新其内容 |

## 修复历史与后续检查

本次P1依据当前截图及PDF边界候选发现，原因追到真实格式写入函数；修改代码后生成新候选、重新导出、重新抓图，完成同状态复查。没有把编译或测试通过充当视觉迭代。

后续需要确认正式目标/原始规范，完成与最终源文件SHA绑定的全部页面目视、目录真实目标页、引用、图表、可访问性及独立人工复核。95%生产准确率仍未验收；本记录不改变冻结语料及人工结论。
