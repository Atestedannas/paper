# PDF与模板视觉检查

本次接入只读PDF检查与论文页对比，作为已有DOCX角色计划、格式写入和内容/结构保全之外的证据。它们不调用Codex技能作为生产API；服务使用嵌入的Python检查器和已有渲染适配器，本地对比脚本用于AI或人工查看实际页面。

## 最终PDF预检

设置 `PDF_PREFLIGHT_ENABLED=true`，并明确配置部署方管理的 `PDF_PREFLIGHT_PYTHON` 和 `LIBREOFFICE_BIN`。Python需要 `pypdf`、`pdfplumber`。实际路径由部署环境提供；本次测试使用Codex依赖加载器返回的Python，未调用用户桌面安装的LibreOffice。

预检在最后一个版式写入者之后执行。每次导出使用新的目录，避免误认遗留PDF；记录DOCX SHA、PDF SHA和实际页数；检查源稿、PDF及检查报告是否在过程中发生变化。缺工具或导出失败时如实返回待复核，不把“没有报告”算通过。

`verify_result.render_result.pdf_preflight`保存完整报告，任务响应 `job.format_compliance.pdf_diagnostics`保存精简统计。C10/C24证据同时关联DOCX和PDF的实际SHA。

机器观察包括：

- 每页字体资源及嵌入字体程序流，含Type0后代字体及Form资源；记录数不是字体种类数，嵌入流存在不证明程序有效或视觉未替换。
- 每次图片实际绘制的像素、色彩空间、坐标和有效X/Y PPI，考虑CTM、旋转及Form。没有目标规范或原图时不设置统一300dpi门限，也不宣称已证明图片没有压缩。
- 可见页面框外的文字或图件候选。该检测不证明页面内无重叠、遮挡、缺字或阅读顺序问题。

单独读取现有PDF可运行：

```powershell
& '<明确的Python绝对路径>' internal/core/pdfpreflight/audit.py '<实际PDF>'
```

成功stdout只输出JSON，损坏/加密文件失败返回非0；Go适配器另验证schema、实际SHA、页数、数据范围、取消、超时和输出大小。视觉状态固定为 `not_verified`，不能由该机器报告生成全篇通过结论。

## 同尺度模板对比

```powershell
& '<明确的Python绝对路径>' scripts/compare_document_visuals.py '<模板PDF>' '<论文PDF>' '<新证据目录>' --pair 12:4 --source-role abstract --target-role abstract --content-state layout_only --dpi 108
```

页对必须明确指定。脚本保留相同物理DPI，不拉伸，生成源页、目标页和同一张并排图，记录PDF/PNG SHA、页号、物理尺寸、像素尺寸和比较范围。不同尺寸、角色或明确不同状态标 `not_comparable`；相同尺寸与声明角色也只代表可开始比较，不自动得到合规分数。

生成的 `design-qa.md`先保持 `final result: blocked`，待实际检查字体排印、间距版式、色彩、图件和内容后，另记有证据的发现、适用性依据、修复与重新捕获。模板说明批注、示例内容和真实论文长度差异不能直接当排版错误；模板本身出现问题时要回到规范条款核实。

本脚本不代替浏览器产品流程审计，也不证明可访问性或全页合规。需要最后交付论文时，仍须检查与最终文件绑定的全部页面和独立验收项。

## 已经由视觉证据促成的一处真实修复

2026-10-26，CQIE工程候选第6/7页的页眉“目录”位于页面右边界外。PDF检查先报告2处候选；随后当前任务生成并打开了模板/论文并排图，确认右侧页眉标签不可见。

根因在 `repairLayoutBounds`：同一段空格被Word拆到多个run，旧逻辑逐个替换成Tab，留下4个Tab却只有1个右制表位。现在对两个普通标签之间的一个留白区做token级合并，保留文字与run属性；多列、域、修订和不确定结构不走该普通文本路径。

真实修复仅改变 `word/header6.xml`，其余ZIP部件字节一致；源文件保留。受控只读WPS导出仍为42页，当前PDF越界候选2→0，第6/7页前后并排图已实际打开确认标签回到边界内。渲染器实际为Kingsoft WPS 12.1.0.29161，不因兼容COM名称而称作Microsoft Word。局部问题修复没有被计作95%生产准确率或整篇视觉通过。

工程证据分别保存于 `output/pdf-visual-integration-20261025/`、`output/header-spacer-20261026/`；开始日期跨过午夜，后续修复记录使用客户端2026-10-26日期。原有冻结评测分母和人工结论均未改变。
