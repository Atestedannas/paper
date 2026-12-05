# 普通账号全流程联调（2026-10-27）

本次以普通账号、真实 HTTP、实际 Vue 页面和仓库 DOCX 样本联调。前端为 `D:/workpace/博客/paper/frontend`，后端为本工作树。服务仅监听本机：前端 `127.0.0.1:5173`，后端 `127.0.0.1:8002`。使用独立 PostgreSQL 数据库 `paper_codex_e2e_20261026_a1`，未使用原业务数据库，未设置管理员或免费服务账号绕过授权。

## 已验证的主链

| 环节 | 结果与证据 |
| --- | --- |
| 注册、登录与资料读取 | 真实注册普通账号，登录取得 access token 和 refresh cookie；角色 `user`，`is_free_user=false`，初始免费额度 2。 |
| 学校与模板 | 真实查询学校列表，选择已登记模板记录 UUID，上传实际 DOCX；无模板 ID 或非 DOCX 会在入口被拒绝。 |
| 上传与执行 | 上传经 Vite `/api` 代理到实际后端；生成真实 job 和修正稿，状态为 `manual_review`。 |
| 原稿、修正稿预览 | 两个 DOCX 均实际渲染；原稿下载 SHA256 与上传文件一致。浏览器预览分页为 13/15 页，不代表 Word/PDF 原生页数。 |
| 差异明细 | 浏览器完整加载 4 页、共 786/786 条审计明细，保留段落路径；去掉虚构统计与假差异兜底。 |
| 确认 | 原生可访问复选框触发真实 PATCH，确认状态写入后端并在刷新后保留；预览、差异和确认不扣额度。 |
| 修正稿下载 | API 主链首次下载额度 2→1；浏览器主链首次下载额度 1→0。每个 job 重复下载均不再扣额度，数据库仅生成对应的两条 `free_quota` 授权。 |
| 文件绑定 | 浏览器修正稿、重复下载文件与该 job 最终输出 SHA256 完全一致：`3300cc53409882753304c6456a9c1acb7cb5ba42dbc0c17c2e5389e5f0213783`。 |
| 刷新与历史恢复 | 刷新、历史页重新进入均恢复同一 job 和确认状态；输出 SHA256、updated_at 保持不变，未重新执行修正。 |
| 登录刷新与退出 | refresh cookie 可轮换 access token；退出后旧 access token 和 refresh cookie 均返回 401。 |
| 跨账号隔离 | 第二普通账号查询他人 job、查询他人订单、发起他人订单支付、取消他人订单均返回 404；自己的未支付测试订单可取消且状态持久化。 |
| 额度耗尽 | 第三个真实 job 下载返回 402、价格 9.9；页面创建绑定该论文的 `paper_download` 待支付订单，显示后端订单价格。未付款。 |
| 缺少商户配置 | 清空本地支付凭据后，`precreate/page/wap/auto` 创建支付均返回 400；浏览器显示支付链接生成失败、无二维码，订单保持未支付。 |

主链任务：API `9c847cd3-d47e-4c8a-8414-440143580ca3`；浏览器 `32634cc7-c099-4f85-b8ad-6f8ae7e84e58`；额度耗尽 `b432cf3d-483e-48ed-a0ac-e01a5ee31421`。

## 已修复的问题

- 权限 store 在路由初始化前读取 `router.options.routes`，导致上传入口运行时报错；改为生成路由时读取。
- 对比页未真正渲染 DOCX、只读取首批差异、展示硬编码数据；接入实际渲染和所有差异分页，显示真实合规状态。
- 原稿下载误用收费修正稿下载接口；改用不收费的原稿预览文件。
- 确认事件只绑定空装饰元素，点击文字无法确认；改为原生复选框，加入请求中保护及失败回滚。
- 历史入口和任务页未统一到 v2 当前任务；按 `latest_job_id` 恢复，已完成任务刷新不再自动 POST run。
- 额度耗尽时对比页没有支付入口；接入现有支付弹窗，服务类型为 `paper_download`、绑定 `paper_id`，支付成功只重试下载一次。
- 下载订单未使用独立下载价格，可能创建 0 元订单；补齐后端定价和前端正价检查。
- 订单详情、发起支付和取消订单缺少归属验证；在读取订单详情或执行操作前验证当前普通账号拥有订单。
- 支付宝缺配置/无效私钥时返回演示链接，产生伪成功界面；改为明确失败，覆盖三种创建模式。
- 修复小窗口工具栏挤压、文档预览裁切及只能查看局部页面的问题。

## 可检查证据

证据位于 `output/account-e2e-20261026/`，目录日期沿用本次联调最初创建时的命名。

- `http-flow-proof.json`：真实 HTTP 主链、普通账号属性、免费额度、文件校验、历史与 token 刷新。
- `browser-after-download-proof.json`、`browser-after-refresh-proof.json`、`browser-after-history-proof.json`、`browser-after-restart-proof.json`：浏览器实际下载与后端状态对应关系；最终服务重启后再次下载的 SHA256 也一致。
- `db-verification.json`：两个普通账号及两条真实下载授权。
- `exhausted-quota-proof.json`：真实 402、独立下载价格和未付款订单。
- `account-isolation-proof.json`：跨账号拒绝与退出撤销。
- `payment-configuration-proof.json`：缺少商户配置的真实失败响应及自己订单的取消结果。
- `browser-confirmed-preview.png`、`browser-docx-layout.png`、`browser-payment-gate.png`：实际浏览器截图。
- `frontend-final-tests.log`、`frontend-final-build.log`、`backend-final-tests.log`、`backend-final-vet.log`：工程回归结果，配套 `.exitcode` 文件记录退出码。

开发模式的原始后端日志可能含认证 SQL，仅用于本机调试，不作为公开证据或交付附件。

最终回归：前端 18 个测试文件、55 项测试通过，生产构建成功；后端 `go test ./internal/handler ./internal/service ./cmd/server` 通过；应用源码 `go vet ./cmd/... ./internal/... ./pkg/...` 通过。支付宝新增不联网用例覆盖 15 个缺配置/无效私钥负例、auto 降级失败，以及生产/沙箱共 6 个 RSA 签名正例。

全目录 `go vet ./...` 被历史 `output/abstract-padding-20261022` 与 `output/sample-boundaries-20261021` 中依赖包内符号的临时测试副本阻断，原始失败保存在 `backend-workspace-vet.log`。这些历史样本未修改，不能将应用包检查表述为整个工作目录检查通过。

## 验证边界

此结果证明本地普通账号业务主链与授权接线可用，不能代替生产环境验收。未执行真实扫码付款、商户回调或退款，也未验证微信/支付宝第三方登录；这些需要可用的商户/登录配置及回调环境。

本轮使用仓库已有论文和 reviewed 模板，不能据此证明模板为学校最新版。未在此账号联调中执行 PDF 独立验收；页面明确展示 `accepted=false`、`manual_review` 和 PDF 未验证状态。本次结果不构成“论文格式准确率达到 95%”的证据。
