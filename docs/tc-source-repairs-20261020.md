# 目录重建源域修复与新版验收证据（2026-10-20）

本轮没有达到或证明生产准确率95%。`frozen` 的71/76、planned-300的统计估计、生产验收门是不同口径；本轮没有修改任何历史标签、原验收样本配额或冻结清单。工程测试通过数不作为生产准确率。

## 修复的实际缺陷

之前修正了英文目录的显示缓存，但对应隐藏TC源域仍存有旧数字。TC负责生成目录条目；只改显示缓存会在重建时恢复旧错误。本轮将数字修复接到源域，并在最终审计中重查。正文列表编号是授权依据，不从错误目录自行推导正确数字。

| 源段落 | 源TC旧值 | 源TC新值 |
| --- | --- | --- |
| p:384BD6B0 | 1.5 Conclusion | 2.3 Conclusion |
| p:329AE9B8 | 1.5 Conclusion | 3.4 Conclusion |
| p:0884F62F | 4,4 Simulation verification of the improved strategy | 4.4 Simulation verification of the improved strategy |
| p:180C2510 | 1.5 Conclusion | 4.5 Conclusion |

仅在原稿给出唯一正文段、解析成功的原生编号、相符目录域/TC类别、级别、重叠书签和双语标题时自动写回数字。拆分到多个instrText的指令保持原有节点；失败回滚，不改标题正文、目录缓存或其他域。写回前重查当前书签范围与同范围TC唯一性，修复合约拒绝缺失范围、伪造授权及额外标题改写。

并行复核修复了三个验收漏洞：相邻完整TOC域的去重状态独立；裸`TOC \f`可明确收集全部TC，与没有`\f`区别；唯一源TC标签与缓存不一致、同范围多TC歧义都必须复核，不能因缓存恰好匹配正文而放行。六条英文目录异名现在有显式TC来源可追溯，这只验证生成绑定，不证明英文翻译质量。

实现位于paperast的TC解析/规划/完整性门、templateapply的限范围写回、repaircontract的独立授权以及service最终审计。新增反例覆盖拆分域、缺失/歧义书签、无过滤TC类别、旧源标签、相邻目录域以及重复执行。

## 真实文档与重建验证

输入为`output/toc-page-tabs-20261020/hgnu-tabs.docx`，SHA256：

`204140d5ac4df51a566b8a3dd18fff3c6c325403aaf78c35d8a97558356fa1ee`

输出为`output/tc-source-20261020/hgnu-tc.docx`，SHA256：

`8ea0836cd352d8b221dbf56fe9f321dff55b5ac6e3b149cd198687e1b7b42748`

从相同输入重新执行最终代码，`hgnu-tc-recheck.docx`哈希相同；第二次对已修复文件执行为0项修改。真实测试仍仅报1项语义目录问题：两个不同源位置的“3.1 Master-slave control strategy”。保留复核，没有按相似文本删除用户的TC标记。

独立Python XML比对确认：仅word/document.xml中上述4段的instrText数字改变；显示文本、缓存目录、其他XML属性/节点及所有其他包部件未变。这是前一候选到本候选的增量保全证明，不冒充从原始论文到最终输出的全流程保全证明。

本机注册的Word.Application实际路径指向Kingsoft/WPS，构建12.1.0.29161。COM返回的名称虽为Microsoft Word，本报告明确按**WPS验证**记录，未验证Microsoft Word。以只读方式分别打开前后候选，读取4处原生ListString、重建英文目录并导出PDF，全程未保存DOCX。修复前重建恢复3个错误1.5和1个4,4；修复后重建得到2.3、3.4、4.4、4.5，均与WPS正文原生编号及程序推导一致。

两个重建PDF均115页；相同PDFium后端逐页像素比对，仅第17页改变，其他114页相同。已目视检查前后第17页：数字修复可见，剩余重复3.1可见。该检查不等于115页完整目视验收。此前LibreOffice渲染118页，不能将不同排版引擎的页数当成同一验收结果。

证据：

- `output/tc-source-20261020/independent-xml-verification.json`
- `output/tc-source-20261020/word-rebuild.json`及可复现只读脚本`verify-word.ps1`
- `output/tc-source-20261020/rebuild-render-comparison.json`、前后第17页PNG
- `output/tc-source-20261020/final-real-recheck.log`（真实输入修复4处、剩余复核1处、格式校验与幂等）
- `output/tc-source-20261020/final-regressions.log`、`final-vet.log`（core、eval、service测试和vet通过）

## 接入原生产验收门

仍使用`output/role-boundaries-20261018/actual-manifest.json`，冻结SHA：

`572aefbd92c7962a8805a23d4bf3021d984e785324c6c24952bcfeb603fa9051`

新候选`output/acceptance-tc-20261020/candidate-results.json`仍只有同一`id=song-hgnu`、同一原论文。源文档及模板SHA均实际校验。新版DOCX在未执行显式目录重建前另导出的`wps-candidate-direct.pdf`已生成全部115页图像，PDF与每页图像哈希接入gate；全部页面仍为pending。

历史612个待审节点保守携带，并加入剩余TC问题节点，合计613。这是历史清单的携带数，不是新版重新诊断了613个缺陷。新版没有全流程保全证明时，content_preserved与structure_preserved仍为null。未填造人工标签、必检原子、独立审核人或第三方报告。

本机没有fitz；渲染工具缺fitz时改用现有pypdfium2，gate真实页数检查改用现有pypdf。没有新增安装依赖，没有放宽页面/哈希/验收规则。12项Python回归通过，覆盖真实PDF页数、损坏PDF拒绝、逐页PNG尺寸与SHA、全部pending及禁止覆盖原证据目录。实际fitz后端本轮未验证。

实际执行gate退出1，`accepted=false`、documents=0/1、`production_accuracy=null`。115页和哈希检查通过；artifact_errors只剩缺失独立标签文件、缺失第三方报告。样本/学校/边界配额、人工标签、必检项、全文逐页验收、从原稿到新版的全流程保全仍未完成。参见`output/acceptance-tc-20261020/candidate-gate-report.json`。

TC/TOC语义依据：[微软TC域文档](https://support.microsoft.com/en-us/word/field-codes-tc-table-of-contents-entry-field)、[微软TOC域文档](https://support.microsoft.com/en-us/word/field-codes-toc-table-of-contents-field)。
