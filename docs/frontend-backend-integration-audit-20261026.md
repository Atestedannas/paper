# 前后端对接检查

结论：主要API路径已匹配，但当前源码的业务链路尚未完整接通，不能判为“对接正常”。本次检查没有修改前后端业务代码，没有执行支付或向线上上传论文。

## 检查对象与运行状态

- 前端：`D:/workpace/博客/paper/frontend`，分支 `feature/preview-compare`。
- 当前后端工作树：`C:/Users/user/.config/superpowers/worktrees/paper/docx-closed-loop-task1`，分支 `feature/preview-compare-api`。
- 另有后端主检出：`D:/workpace/博客/paper/backend`，分支 `arch/template-shell-fill`。本报告以当前工作树接口为准，未证明主检出或线上部署已包含本工作树全部改动。
- 本机8002、8000、5173、5174、3000、3001等常见前后端端口均无监听；5432数据库端口有监听。没有为了检查而启动会自动迁移数据库的Go main。
- 开发环境前端API基址为空，由Vite将 `/api` 和 `/uploads`代理到 `localhost:8002`；生产API基址为 `https://api.liyian.top`。
- 只读线上探测：`/health`返回200；无token访问v2任务查询返回401；带开发Origin的上传CORS预检返回204，允许Authorization、Content-Type及凭据。基础网络可达，未据此声明登录及文件处理全链路通过。

## 已匹配的契约

上传、运行、任务查询、预览、差异、确认及下载均使用 `/api/v2`的对应路径与正确HTTP方法；前端支持Bearer、Blob响应及基础错误解析。上传字段 `file`为后端接受的别名。创建/运行使用嵌套 `job`，查询返回直接job，当前解包有兼容处理。运行调用同步，前端配置10分钟请求超时。

## 已确认问题

| 优先级 | 问题及证据 | 影响与修复方向 |
| --- | --- | --- |
| P1 | 对比页只有空预览容器：`PreviewCompareView.vue:166/190`；获取Blob后只建URL，两个容器引用没有渲染实现，未调用已有docx-preview渲染能力 | 文件请求成功也不显示实际论文；应接入真实DOCX渲染、加载/错误状态与清理 |
| P1 | “下载原稿”在同文件570—580调用 `downloadPaperJob`，实际路径是 `/jobs/:id/download` | 返回的是修正稿并会进入修正稿收费闸口；应使用原稿预览Blob或原文件接口，不能仅更名为原稿 |
| P1 | 前端src完全没有 `compliance_context`、`format_compliance`、`pdf_diagnostics`消费/提交；对比页211按 `summary.passed`显示“格式已达标” | 新24组诊断、缺失材料、独立验收状态和PDF结果尚未展示，工程通过与完整合规口径混用 |
| P1 | `PaperUpload.vue:55/459`允许DOC/PDF，后端v2仅DOCX；708—740的自定义JSON/导入模板模式可能不发必需的 `template_id` | 相应入口会被后端400拒绝；需统一支持范围，或先编译/注册模板取得ID，再创建论文任务 |
| P2 | 对比页536将分类生成 `{key,label,count}`，模板216/222/223却读 `category/percent/className` | 分类名称与进度条缺值。用真实后端summary执行源函数已复现 |
| P2 | 对比页432直接赋snake_case summary，只有diff成功才正常化；436起仍有23处、47项、合规true的固定回退 | diff失败时字段缺失；没summary时会显示不存在的修正/合规。两种分支均已用原始源函数复现 |
| P2 | 对比页509仅取第一页200条，忽略总数；520将每项page写死0，250/287仍显示“第0页” | 大文档审计被截断且位置误导；应分页并使用后端真实段落/部件定位，不伪造页码 |
| P2 | `PaperJobView.vue:367/368`挂载即调用startJob，300直接POST run，不先查询现状 | 刷新/返回任务页会重新排版；后端预检会清旧确认、统计及下载引用。应先GET，只对明确未运行任务启动 |
| P2 | `HistoryView.vue:145`跳旧format-check，149缺manual_review映射；`FormatCheckView.vue:255`取旧check-result | v2审计不写旧check_results，历史页可能显示零问题或将待复核显示成“已上传”；应按latest_job_id走v2结果 |
| 条件风险 | 上传前仍可能创建check_and_fix付款订单；当前后端创建免费、下载收费；对比页下载遇402只有错误提示 | 支付时序及入口需统一；本次未执行付款，不能断言发生了双扣 |

补充：当前后端确认接口会保存confirmed，但下载处理器没有把confirmed作为强制前置条件；确认主要由部分前端按钮控制。因此不能声称“任务页未确认会被后端409拦截”。应先统一业务规则，再决定是否在后端强制确认。

另有文案字段未接：对比页使用未定义paperTitle、旧school_standard及示例姓名/文件/页数回退。后端已有paper_title、school_name、template_name等字段，应直接映射实际数据。

## 验证结果与证据边界

- 前端全量Vitest：14个测试文件、37项测试通过。
- 前端生产构建通过，输出写入本工作树的QA目录，没有覆盖前端原dist。
- 后端前端必需路由及工作流handler相关测试通过。
- 独立复现直接提取实际Vue setup函数，用真实后端summary及本地API替身执行，复现错误原稿端点、分类字段错形、diff不可用统计错形、无数据假合规四项；前端源文件SHA `40f44ebe9276bc0e852af9f8091181b53921518578cd9b4d04730354b43574cc`，执行前后未变。没有发送HTTP或付款。

上述单测和函数复现不等于已登录的浏览器端到端测试。当前未做真实账号下“上传→排版→前后预览→完整差异→确认→授权下载”的全链路验证；也未核实线上前端和线上API的部署提交版本。

证据目录：`output/frontend-backend-check-20261026/`，包括 `frontend-tests.log`、`frontend-build.log`、`backend-contract-tests.log`、`remote-readonly-probes.json`、`source-function-reproductions.json`及只读复现脚本。首先应修复预览、原稿下载、新合规结果展示和上传参数，再补对应测试与完整联调。
