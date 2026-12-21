# 论文格式人工标注规范（annotation-spec-v1）

- **规范版本**：`annotation-spec-v1`
- **角色词表版本**：`document-role-v1`（对齐 [roles.go](../../internal/core/documentrole/roles.go)）
- **适用范围**：真实脱敏论文与对应学校模板的人工标注、双盲一致性检验、独立留出集管理与置信度阈值校准。

## 1. 核心原则与禁止事项

1. **禁止照抄系统输出**：不得将本系统或任何外部解析器自动提取的角色、规则、输出属性直接复制为正确答案。所有标注必须依据**学校模板**原文与**学生原稿**源 OOXML 独立核对得出。
2. **禁止 AI 辅助**：标注初稿、分歧提示与裁决过程全程不使用大语言模型或 AI 辅助。
3. **独立留出集防泄漏**：数据集按 `school_id`（学校标识）和 `template_id`（模板标识）整校整模板切分到 `dev`（开发调参集）与 `heldout`（独立留出集）。同一所学校或同一套模板绝对不能跨集出现。
4. **留出集冻结纪律**：`heldout` 集的文件路径与 SHA-256 哈希在 `manifest.json` 的 `heldout_files_sha256` 中冻结。日常调参、阈值拟合、规则开发只能使用 `dev` 集；`heldout` 集仅限里程碑发布前运行一次，发现错误只能记录并另收集同类样本加入 `dev` 集，不得直接针对 `heldout` 样本改规则或调阈值。
5. **证据可溯源**：每一条标注（段落角色、规则属性、输出属性、页面、表格、页眉页脚、目录）都必须填写非空的 `evidence_note`，写明依据的学校模板条款编号、原文片段或页码。

## 2. 数据目录与文件布局

脱敏后的真实论文与标注数据不进入代码仓库，存放于仓库外由环境变量 `PAPER_HUMANSET_DIR` 指向的目录：

```text
$PAPER_HUMANSET_DIR/
  manifest.json
  docs/
    <doc_id>/
      source.docx          # 已脱敏的学生原稿
      template.docx        # 对应的学校模板
  annotations/
    <doc_id>/
      annotator-a.json     # 标注员 A 独立盲标结果
      annotator-b.json     # 标注员 B 独立盲标结果
      adjudicated.json     # 第三人裁决后的最终真值
```

仓库内的 [internal/eval/humanset/testdata/example](../../internal/eval/humanset/testdata/example) 仅存放用于测试校验器与流水线连通性的最小合成示例，其 `annotation_status` 固定为 `example_not_counted`，绝不计入任何真实论文整文合规率或校准阈值。

## 3. 标注流程与双盲一致性要求

1. **三人独立分工**：每篇论文必须由三名互不相同的成员完成：`annotator_a`（标注员 A）、`annotator_b`（标注员 B）、`adjudicator`（裁决人）。三人姓名/标识在校验时忽略大小写与首尾空白后必须两两不同。
2. **独立盲标**：标注员 A 与 B 各自独立阅读脱敏后的 `source.docx` 与 `template.docx`，填写 `annotator-a.json` 与 `annotator-b.json`。盲标完成前，A 与 B 不得查看对方标注，也不得查看系统预测结果。
3. **分歧裁决**：由裁决人对比 A 与 B 的差异，对照学校模板原文与源 OOXML 独立判定，生成 `adjudicated.json` 作为最终真值。
4. **按类别检验 Cohen's $\kappa$**：校验器分别对 `role`、`rule`、`output`、`page`、`table`、`header_footer`、`toc` 七个类别计算标注员 A 与 B 的 Cohen's $\kappa$。
   - 合格门槛：**$\kappa \ge 0.80$**。
   - 若某一类别的 $\kappa < 0.80$ 或出现全样本落入单一类别的退化情况，则该类别在未修订本规范并重新标注前**禁止计入评测指标或校准阈值**。

## 4. 脱敏规范

将真实学生原稿放入 `docs/<doc_id>/source.docx` 前，必须完成以下脱敏并保留原有格式、样式继承链与文档结构（不要破坏 `w14:paraId`、节属性、页眉页脚、表格结构与图片占位）：

- 替换真实姓名、学号、手机号、邮箱、身份证号、导师姓名、致谢中的真实人名与真实企业/课题编号为等长或相近长度的脱敏占位文本（例如“张某某”“20210001”“李教授”）。
- 删除或替换文档属性（`docProps/core.xml`、`docProps/app.xml`）中的真实作者、单位账号与本地路径。
- 检查图片与页眉页脚中是否包含个人证件照、手写签名扫描件或真实姓名，如有则替换为通用占位图或脱敏文字。
- `school_id` 与 `template_id` 可保留学校代号（如 `cqie-2025`）用于切分防泄漏，但不得包含学生个人信息。

## 5. 标注单位与段落角色词表

### 5.1 标注单位（稳定 `NodeID`）
段落级标注的 `node_id` 必须使用 `paperast.Extract` 对 `source.docx` 解析出的稳定节点标识，通常为 `p:<UPPER_PARA_ID>`（来自 `w:p` 的 `w14:paraId`）。对无 `w14:paraId` 的段落，以 AST 导出的稳定 `NodeID` 为准。不得按肉眼段落序号手工猜测编号。

### 5.2 允许的角色词表（`document-role-v1`）
仅允许使用 [roles.go](../../internal/core/documentrole/roles.go) 定义的 `Names` 集合：

- **封面与前置声明**：`cover`、`cover_title`、`cover_date`、`title`、`originality_declaration_title`、`originality_declaration`、`authorization_declaration_title`、`authorization_declaration`、`declaration_signature`、`declaration_signature_dual`、`declaration_date`、`ai_tool_declaration_title`、`ai_tool_declaration`、`taskbook_title`、`taskbook`、`review_form_title`、`review_form`、`defense_results_title`、`defense_results`
- **摘要与关键词**：`abstract_title`、`abstract_body`、`abstract_cn`、`abstract_en_title`、`abstract_en`、`abstract_en_body`、`keywords_cn`、`keywords_en`
- **目录**：`toc_title`、`toc_entry`
- **正文与标题**：`heading_1`、`heading_2`、`heading_3`、`heading_4`、`body`、`body_paragraph`
- **图表与公式**：`table_caption`、`figure_caption`、`formula`、`formula_number`
- **后置部分**：`references_title`、`references`、`acknowledgements_title`、`acknowledgements`、`appendix_title`、`appendix`
- **模板说明与未定**：`template_note`、`template_example`、`unknown`

### 5.3 封面 · 声明 · 摘要 · 目录 · 正文边界判定规则

标注边界时遵循**序列一致**原则：论文前置区到正文的边界不可倒退或错位，以下典型难例必须按规则统一标注：

| 难例场景 | 正确角色 | 判定依据与注意要点 |
|---|---|---|
| 封面上的论文中文题目（位于封面信息表或封面上部，可能多行） | `title` | 封面学校名称/“本科毕业论文”标为 `cover_title`；封面日期标为 `cover_date`；其余封面字段（学院/专业/学号/姓名/导师）标为 `cover` |
| 摘要页顶部再次出现的论文大标题（紧邻“摘 要”之前） | `title` | 属于论文题名槽位，不可误标为 `heading_1` 或 `cover_title` |
| 独立成段的“摘 要”“Abstract”标题 | `abstract_title` / `abstract_en_title` | 仅当标题独立成段时使用（独立英文摘要标题人工标 `abstract_en_title`，评测对比时与 `roleclassify` 产出的 `abstract_en` 等价）；若“摘要：……”与正文写在同一段，历史兼容标为 `abstract_cn` / `abstract_en` |
| 中文摘要正文段 / 英文摘要正文段 | `abstract_body` / `abstract_en_body` | 位于对应摘要标题之后、关键词之前的所有摘要自然段均应标为对应 `*_body`，不得标为普通 `body` |
| “关键词：……” / “Key words:” 段 | `keywords_cn` / `keywords_en` | 标为关键词角色，结束当前摘要正文区 |
| 独立成段的“目 录”标题 | `toc_title` | 不可与封面或正文一级标题混淆 |
| 目录区内的章节索引行（含 TOC 域或手工引导符页码行） | `toc_entry` | 无论是否为自动 TOC 域，目录区内的条目一律标 `toc_entry`，不得标为 `heading_1`..`heading_4` |
| 从目录之后正式出现的第 1 章/引言标题（如“1 绪论”“第1章 引言”） | `heading_1` | 若存在中英文双语章标题，主标题与对应译标题按学校模板与**章标题组**规则分别标注，并在 `evidence_note` 中注明 |
| 致谢/参考文献之前的普通正文中出现的“表1-1所示”“如图2-1”等叙述句 | `body`（或 `body_paragraph`） | 正文中引用图表的说明句不是题注，不得误标为 `table_caption` / `figure_caption` |
| 无法依据当前学校模板与上下文唯一确定的边界段 | `unknown`（或 `apply: false`） | 宁可显式标 `unknown` 或 `apply: false` 进入复核，不得强行标成 `body` |

## 6. 七大标注类别字段定义

每份标注 JSON（`annotator-a.json`、`annotator-b.json`、`adjudicated.json`）均须包含顶层字段 `spec_version`、`doc_id`、`annotator`、`role`（`annotator_a` / `annotator_b` / `adjudicator`）、`annotated_at`，以及下列七类数组：

1. **`nodes`**（段落角色与执行决策）：
   - `node_id`（必填，源 DOCX 段落节点 ID）
   - `role`（必填，合法 `document-role-v1` 角色）
   - `apply`（可选布尔值，`true` 表示应当自动就地修复，`false` 表示应当保留原样进入人工复核）
   - `evidence_note`（必填，模板依据与判断说明）
2. **`rules`**（学校模板规则属性）：
   - `role`（必填）、`property`（必填，如 `FontEastAsia`、`FontSizeHalfPt`、`FirstLineIndentChars`、`LineSpacingTwips`、`LineRule`、`Alignment` 等）、`want`（必填期望值）、`evidence_note`（必填）
3. **`output`**（期望输出 OOXML 原子属性）与 **`protected_output`**（保护项，不可被意外修改）：
   - `node_id`（必填）、`role`（必填）、`path`（必填 OOXML 属性路径，如 `r/rPr/rFonts/@eastAsia`、`pPr/ind/@firstLineChars`）、`want`（必填）、`evidence_note`（必填）
4. **`page`**（页面设置，补齐原 `uncovered_categories`）：
   - `section_id`（必填，如 `sect-1`、`sect-body`）、`property`（如 `pgSz/@w`、`pgSz/@h`、`pgMar/@top`、`pgMar/@bottom`、`pgMar/@left`、`pgMar/@right`、`pgNumType/@fmt`、`pgNumType/@start`）、`want`（必填）、`evidence_note`（必填）
5. **`table`**（表格语义分类与格式，补齐原 `uncovered_categories`）：
   - `table_id`（必填，如 `body:table:1`）、`kind`（必填，仅允许 `data_table`、`layout_table`、`figure`）、`property`（必填，如 `semantic_kind`、`tblBorders/top/@sz`、`tblBorders/insideH/@sz`、`tblHeader`、`cantSplit`、`caption_text`）、`want`（必填）、`evidence_note`（必填）
   - 封面信息表、签名表、排版网格表必须标 `layout_table`，严禁误标 `data_table`。
6. **`header_footer`**（页眉页脚，补齐原 `uncovered_categories`）：
   - `part`（必填，如 `word/header1.xml`、`word/footer1.xml` 或节范围如 `sect-2:header:default`）、`property`（必填，如 `text`、`odd_even_diff`、`first_page_diff`、`link_to_previous`、`page_num_format`、`font_east_asia`、`size_half_pt`、`alignment`）、`want`（必填）、`evidence_note`（必填）
7. **`toc`**（目录结构与格式，补齐原 `uncovered_categories`）：
   - `target_id`（必填，如 `toc:field`、`toc:title`、`toc:entry:level1`）、`property`（必填，如 `has_native_toc_field`、`max_levels`、`tab_leader`、`font_east_asia`、`size_half_pt`、`line_spacing_twips`）、`want`（必填）、`evidence_note`（必填）

## 7. 最低样本量与发布验收纪律

- **整篇真实论文整文合规率**（Wilson 95% 双侧置信区间下界 $\ge 95\%$）：若全数通过，至少需要 **73 篇**独立留出集论文；若存在失败，按 `scripts/accuracy_confidence.py` 计算下界（例如 300 篇中至少通过 293 篇）。
- **分组置信度阈值重定**：某一角色组要证明自动执行部分错误率 95% Wilson 上界 $\le 1\%$，该组在 `dev` 集中至少需要约 **380 个**自动执行段落样本。样本不足的小类（如封面、目录）必须保持默认阈值 `0.85` 与人工复核，不得强行下调阈值。
- **严禁虚填完成**：未完成双人盲标、裁决或任一类别 $\kappa < 0.80$ 时，不得将 `annotation_status` 标为 `human_reviewed`，也不得宣称满足生产验收条件。
