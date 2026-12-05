# 格式检查增强路线图

参考开源项目：WordFormat、Paper Format Agent、CN106886509/CN111488724A专利

## 📋 当前覆盖情况

### ✅ 已完整覆盖（48+项）
- 页面设置：A4尺寸、页边距、页眉页脚距离（每节4项）
- 页眉：存在性、内容、字体下划线、对齐
- 页码：域、居中、罗马/阿拉伯格式
- 题注：图表编号、字体、对齐、序号连续性
- 正文、前言、标题、参考文献基础检查

## 🎯 待补充检测项（按优先级排序）

### P0 - 高频错误，影响验收（来自WordFormat流水线设计）

#### 1. 表格格式深度检查
**当前状态**：只检查题注格式  
**缺失项**：
- 表格边框样式（三线表：顶线1.5磅，中线0.75磅，底线1.5磅）
- 单元格内文字字号（五号宋体）
- 表格居中对齐
- 表格宽度（不超过页面宽度）
- 跨页表格续表标注

**检测规则**：
```
table.border_top: 1.5pt (single line)
table.border_middle: 0.75pt
table.border_bottom: 1.5pt
table.border_vertical: none (三线表无竖线)
table.cell_font: 宋体 10.5pt (五号)
table.alignment: center
table.width: <= page_width - margins
table.continued_caption: "表X-X（续）" on subsequent pages
```

#### 2. 段落首行缩进（来自CN106886509专利）
**当前状态**：未检查  
**缺失项**：
- 正文段落首行缩进2字符
- 摘要、参考文献不缩进
- 标题不缩进

**检测规则**：
```
body_paragraph.first_line_indent: 2 characters (420 twips)
abstract.first_line_indent: 0
reference.first_line_indent: 0 (悬挂缩进除外)
heading.first_line_indent: 0
```

#### 3. 行距精确检查（来自Paper Format Agent报告体系）
**当前状态**：部分检查  
**缺失项**：
- 正文固定值20磅（1.25倍）
- 标题段前段后间距
- 参考文献固定值16磅

**检测规则**：
```
body.line_spacing: 20pt (fixed) or 1.25倍行距
heading1.spacing_before: 0.5 line
heading1.spacing_after: 0.5 line
reference.line_spacing: 16pt (fixed)
```

#### 4. 页码起始和连续性（Paper Format Agent内容指纹护栏）
**当前状态**：只检查格式  
**缺失项**：
- 前言部分从I开始
- 正文部分从1开始
- 跨节页码连续性
- 页码不重复、不跳号

**检测规则**：
```
front_matter.page_start: I (Roman numeral)
main_body.page_start: 1 (Arabic)
page_number.continuity: no gaps, no duplicates across sections
```

### P1 - 中频错误，影响专业性（来自DocFormBench定位与执行分离）

#### 5. 公式编号和引用
**当前状态**：未检查  
**缺失项**：
- 公式居中，编号右对齐
- 公式编号格式（章节号-序号）
- 公式字体（Times New Roman + 宋体）

**检测规则**：
```
formula.alignment: center
formula.number_alignment: right
formula.number_format: (章节号-序号) 如 (2-1)
formula.font_latin: Times New Roman
formula.font_cjk: 宋体
```

#### 6. 目录格式
**当前状态**：未检查  
**缺失项**：
- 目录标题（黑体三号居中）
- 目录条目字体（宋体小四）
- 目录层级缩进
- 页码右对齐、前导点

**检测规则**：
```
toc.title: "目录", 黑体, 三号, center
toc.entry_font: 宋体, 小四 (12pt)
toc.indent_level1: 0
toc.indent_level2: 2 characters
toc.page_number: right-aligned with dot leaders
```

#### 7. 封面格式
**当前状态**：未检查  
**缺失项**：
- 学校名称（黑体二号）
- 论文标题（黑体二号）
- 学生信息对齐（姓名、学号、学院等）
- 下划线长度和位置

**检测规则**：
```
cover.school_name: 黑体, 二号 (22pt), center
cover.title: 黑体, 二号, center
cover.student_info: 宋体, 三号, alignment with underline
cover.underline_length: consistent across fields
```

### P2 - 低频错误，细节优化（来自WordFormat配置设计）

#### 8. 参考文献悬挂缩进
**当前状态**：只检查字体字号  
**缺失项**：
- 悬挂缩进2字符
- 参考文献间距

**检测规则**：
```
reference.hanging_indent: 2 characters
reference.spacing_between: 0 (段前段后0行)
```

#### 9. 脚注和尾注
**当前状态**：未检查  
**缺失项**：
- 脚注字号（小五号）
- 脚注编号格式
- 脚注分隔线

**检测规则**：
```
footnote.font_size: 9pt (小五)
footnote.number_format: ①②③ or [1][2][3]
footnote.separator: 5cm horizontal line
```

#### 10. 附录格式
**当前状态**：未检查  
**缺失项**：
- 附录标题（附录A、附录B）
- 附录编号独立
- 附录图表编号（图A-1、表B-2）

**检测规则**：
```
appendix.title: "附录A", 黑体, 三号
appendix.figure_number: 图A-1, 图A-2
appendix.table_number: 表B-1, 表B-2
```

## 🔧 实现策略

### 阶段1：P0高频错误修复（1-2周）
1. 表格深度检查（边框、字体、对齐）
2. 段落首行缩进检查
3. 行距精确检查
4. 页码连续性检查

### 阶段2：P1中频错误补充（2-3周）
5. 公式编号和引用
6. 目录格式
7. 封面格式

### 阶段3：P2细节优化（1周）
8. 参考文献悬挂缩进
9. 脚注和尾注
10. 附录格式

## 📈 预期效果

**当前准确率**：76/76合成案例100%，真实论文PASS=69/FAIL=0/REVIEW=3  
**目标准确率**：95%以上（在真实多样本上）

**关键指标**：
- P0修复后：预计覆盖80%真实错误
- P1补充后：预计覆盖90%真实错误
- P2优化后：预计覆盖95%+真实错误

## 🎯 下一步行动

1. **立即实现P0-1：表格格式深度检查**
2. 在format_validator.go中添加checkTableFormatting函数
3. 在真实样本上验证检测效果
4. 迭代修复下一个P0项

---

**参考来源**：
- WordFormat（Python，Apache-2.0）：流水线和配置设计
- Paper Format Agent（MIT）：规则提取和报告体系
- Paper Format Agent（PyPI）：内容指纹护栏
- CN106886509/CN111488724A：分模块检测清单
- DocFormBench/DocFormFlow（arXiv）：定位与执行分离
