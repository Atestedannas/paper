# 论文格式修改 Go 后端

面向高校毕业论文/学位论文的自动化格式检查与确定性 OOXML 修复后端服务。

## 核心架构

系统采用三层确定性架构：

1. **文档结构解析（`internal/core/paperast` / `internal/core/roleclassify`）**：解析 `.docx` OOXML 节点并识别封面、摘要、关键词、目录、多级标题、正文、图表题注、参考文献、致谢与附录等角色。
2. **模板规则提取（`internal/core/templateprofile`）**：从高校 `.docx` 模板样本与说明文字中提取页面设置、字体字号、行距、缩进、页眉页脚、页码体系与规则证据链，支持人工审阅确认。
3. **确定性修复与合规校验（`internal/core/templateapply` / `internal/core/verify` / `internal/core/renderverify`）**：按角色格式计划就地修改 OOXML，执行幂等复检、内容/结构保全门禁与可选的 LibreOffice PDF 版面体检。

## 配置与安全说明

- 所有敏感配置（数据库连接、JWT 密钥、支付商户密钥、微信/支付宝回调地址、邮件 SMTP 凭据、API Key 等）必须通过运行时环境变量或受保护的外部 `.env` 文件注入。
- **严禁**在 `README.md`、源码、测试夹具或提交记录中写入明文密码、API Key、卡密、私钥或测试生产凭据。
- 管理员账号不再由数据库迁移自动创建，请通过受控运维流程创建并授权。
- 静态资源仅白名单开放 `uploads/images` 与 `uploads/avatars`（禁用目录列表）；学生原稿、修正稿、预览 PDF 缓存与受保护模板均通过带鉴权与归属校验的业务接口提供下载。

## 运行与部署

- 本地构建：`go build ./cmd/... ./internal/... ./pkg/...`
- 启动前请确保 `JWT_SECRET`、`DATABASE_*`、`MAX_FILE_SIZE` 等必要环境变量已配置；可选设置 `MAX_WORKFLOW_UPLOAD_BYTES`（默认 `50MB`）控制单篇工作流论文/模板上传上限。
- 健康检查：`GET /health`

## 论文格式准确度与 OCR 辅助

在后端 `.env` 中设置 `OCR_ENABLED=false`（本工作区默认），修改后重启后端。
设置为 `true` 并配置 `PYTHON_SERVICE_URL` 可启用 Python OCR/渲染视觉辅助。
关闭时跳过工作流模板注册、PDF 位置证据和视觉复核；原生 DOCX 规则解析、段落角色识别与格式应用仍运行。
未设置开关的旧部署继续沿用 `PYTHON_SERVICE_URL` 是否配置的行为；无效开关值按关闭处理。
该开关控制可选视觉服务，不禁用其他用途的 Python、Word 或 LibreOffice 工具。

模板样例按章节角色选择，避免摘要、封面或脚注被用作正文规则证据。
自动行距的 `w:line` 按 240 分之一行解释，固定/最小行距按 twips 解释。
参考文献、致谢、附录允许不同先后顺序，正文格式不会覆盖脚注。

回归检查：`go test ./internal/core/... ./internal/service ./pkg/fileprocessor ./pkg/formatchecker ./pkg/aiclassifier`。
这些测试验证已知错误，不能代替按学校分组、人工标注的真实论文准确率评估。
