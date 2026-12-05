# 分层验收工具与英文目录保护

2026-10-06。已实现代码，不把工程测试通过当作生产整篇95%达标。

## 研究依据与取舍

阅读了 [GROBID端到端评测](https://grobid.readthedocs.io/en/latest/End-to-end-evaluation/)、[acl-org/aclpubcheck](https://github.com/acl-org/aclpubcheck) 和 [BEA 2025论文](https://aclanthology.org/2025.bea-1.26/)。采用独立参考标签、固定集合、分层指标和逐页证据的思路。本轮没有复制其代码、引入外部在线服务或套用ACL固定页边距；这些项目不能代替中国高校模板及人工标准答案。

## 生产修复：英文目录链接错配

新增负例复现：英文目录Introduction和Methods互换书签目标，链接数量及目标集合完全相同，旧结构检查错误通过。现在通过条目可见文字与解析后的链接目标建立对应关系，原有数量和目标检查继续保留。新增structure_link_binding问题经现有ValidateStructurePreserved接入服务结构保护。

正常TOC制表符后的页码、PAGEREF简单域和拆分指令域缓存可刷新；字体字号变化不改变链接身份。重复且完全相同的标签与目标、链接移动位置不属于本批完整定位保证；不能用本检查代替书签正文位置和最终打印页码验收。当前模板移植模式原本跳过结构保护，本批不宣称覆盖此模式。

## 工具入口

### 逐属性负例

`scripts/docx_negative_matrix.py`接受原生DOCX和显式JSON计划：每个案例记录category、part、xpath、operation、before、wrong、expected、rule_source。支持字体、字号、缩进、标题身份、参考文献、题注、页眉页脚、英文目录八类；操作为修改指定属性或文本，空文本可模拟内容删除。所有案例从同一原件独立生成。

计划中的source_sha256必须匹配；XPath必须唯一；原值必须吻合；拒绝无变化注入、重复ID、路径型ID、覆盖已有输出目录。输出记录原件及副本SHA和未覆盖类别。原件不改；同一篇的多个负例不是多个独立论文。工具支持类别不等于每类已取得足量真实样本。

```powershell
python scripts/docx_negative_matrix.py source.docx
python scripts/docx_negative_matrix.py source.docx --plan plan.json --output new-run
python scripts/test_negative_matrix.py
```

第一条命令只输出边界清点：双栏、OMML、复杂合并表格、脚注、尾注、修订、批注及交叉引用。计数仅证明元素存在，不证明格式正确。示例属性案例：

```json
{"id":"body-size","category":"size","part":"word/document.xml","xpath":"//w:p[@w14:paraId='B001']/w:r/w:rPr/w:sz","operation":"attribute","attribute":"w:val","before":"24","wrong":"32","expected":"24","rule_source":"填写学校规范条款与版本；本例数值仅为示意"}
```

### 全页证据

`scripts/render_page_evidence.py`使用已有PyMuPDF，将已有PDF的所有页输出PNG及SHA，所有页面状态初始pending。输出绑定PDF哈希，拒绝覆盖目录，不调用OCR。DOCX先由现有本地LibreOffice流程生成PDF。

```powershell
python scripts/render_page_evidence.py final.pdf new-page-evidence
```

实际已将ACL公开论文11页全部渲染到output/acceptance-tools-20261006/acl-all-pages。生成图片不是视觉验收；11页均仍待复核，没有自动填写verified。

### 独立验收门禁

`scripts/acceptance_gate.py`分别读取冻结manifest和结果JSON。命令行必须提供事先保存的manifest SHA，改变样本/标签/配额后不能沿用旧SHA。禁止重复文档ID、重复原件SHA、重复thesis_id（同一论文不同版本也不能当独立样本），未知结果文档报错。整个结果缺失仍保留分母。

```powershell
python scripts/acceptance_gate.py manifest.json results.json --expected-manifest-sha256 FROZEN_SHA --output report.json
python scripts/test_acceptance_gate.py
```

退出码0只用于符合配置验收条件；证据缺失或未达标退出1。`docs/acceptance-manifest.example.json`是待采集的空配置，默认300篇、至少3所高校各30篇中文原生DOCX及明确复杂度最低配额；这些配额是可调整后冻结的初始执行配置，不是已经采集的数量。上下文没有授权用置信区间下界95%替代原门槛，因此require_wilson_lower_95默认false。

manifest每篇需：id、thesis_id、institution、language、native_docx、boundaries、source_path/source_sha256、template_path/template_sha256、label_path/label_sha256、label_status=adjudicated、annotation_complete、两个不同reviewers、atoms、detections及chapter_edges。

atoms包含稳定id、mandatory、expected，可用protected=true声明不能改的属性。detections是预先标注的位置/问题类型键，chapter_edges是父节点/子节点/层级键；不得用系统自己预测的标签填入manifest。空标签数组与缺失标签字段含义不同。

结果每篇需相同id与输入/模板SHA、output_path/output_sha256、pdf_path/pdf_sha256、render_source_sha256、原子实际值及status=verified、content_preserved、structure_preserved、review_items、detections、chapter_edges、rendered_page_count和pages。pages逐页提供number、image、evidence_sha256、status；复核完成前保持pending。路径相对相应JSON文件目录，也可使用绝对路径。

配置要求第三方时还需third_party的status=passed、report_path/report_sha256及匹配的输出/模板SHA。账号仍需实际授权；脚本不会伪造第三方结论。

门禁实际读取文件校验SHA，并用PDF库复核真实页数，不能把11页报告为1页以遗漏未检查页面。完整标注或观测缺失时检测Precision/Recall/F1、章节边F1和生产准确率为null；无正例和无预测时F1也为null。原子缺失计未通过，保护属性变化计失败，任一复核/内容/结构/页面问题使整篇未通过。原子>99%与整篇≥95%独立判断；Wilson区间只对完整文档标签报告。

这些校验能验证文件一致性和申报完整性，不能证明评审人员资质、诚实性或主观判断正确。完整独立人工标注仍需真实人员。

2026-11-12 补充：`label_path` 现在必须指向 `schema_version: independent-format-label-v1` 的 JSON，不能用哈希正确的空 CSV 或任意文件代替。文件中的 `id/source_sha256/template_sha256/label_status/annotation_complete/reviewers/atoms/detections/chapter_edges` 必须与冻结 manifest 同篇记录一致；两个以上不同审核人的 `review_records` 必须各有 `reviewer`、`status: complete`，以及完整、无重复的 `atom_ids/detections/chapter_edges` 覆盖记录。原子按 ID 比较全部预期字段，审核人和检测/章节标签的顺序不影响结果。待审核包保留 `pending` 和空记录，不能填写虚构的姓名或完成状态。此校验能阻止错绑、空表及部分覆盖被申报完整，仍不能证明填表者确实独立审核。

原子预期、实际值及标注记录现在按 JSON 类型严格比较：`false` 不等于 `0`，`true` 不等于 `1`，缺失 `value` 不能代替显式 `null`；嵌套值同样适用。数值 `1` 与 `1.0` 也不自动合并，上游须先统一单位和数值表示再冻结预期，不能在验收时更改标准答案。不可序列化值及 NaN/Infinity 不计通过。

## 验证记录

- 英文目录链接互换在修复前实测失败，修复后检出；正常字体与TOC页码刷新通过，含简单域和拆分复杂域。
- 负例工具八类注入、原件不变、其他部件不变、四类复杂元素清点、歧义定位拒绝均通过。
- 门禁10项测试通过，覆盖缺标签/缺页/缺运行结果、原子99%不达标、重复样本、配额不足和缺失实体文件。
- 实际空验收配置被拒绝，生产准确率为null；真实11页PDF谎报1页的负例被拒绝。
- 真实宋飞扬DOCX使用三套学校模板重新修复：格式/内容/结构差异均0；仍有587/660/662个复核节点，不能算整篇通过。
- 现有GitHub准确率工作流加入结构保全及Python门禁回归，不联网下载论文，不启用OCR。矩阵/PDF工具使用本机已有lxml/PyMuPDF，未增加生产Go依赖。

日志与报告在output/acceptance-tools-20261006/。固定76篇工程集分母不变；新工具与样本不混入该分母。3—5高校足量原生中文论文、完整人工标签和第三方账号仍未齐备，当前代码完成的是采集清点、注入、证据与验收执行机制，不能声称已完成这些外部条件。
