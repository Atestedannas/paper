# 0005 人工标注闭环、独立留出集切分与置信度阈值校准策略

日期：2026-12-13。状态：已接受。来源：用户确定停止使用 AI 辅助判断，优先建立人工标注规范与独立留出集结构，再基于人工标注数据重定置信度阈值。

## 背景

`internal/eval/testdata/corpus.json`（`engineering-v2`）仅包含 76 个由工程人员编写的回归样例，其 `annotation_status` 为 `engineering_authored_not_human_reviewed`，不能作为真实高校论文的准确率证明。同时，现有 `atomic_quality` 中的 `page`、`table`、`header_footer`、`toc` 四类覆盖率为 `null`，`role_plan.go` 中的自动执行判断依赖经验常数 `0.85` 与未经校准的启发式分数及 `Trusted` 标志，而工作流侧的 `DeepSeekWebClient` 依赖网页 cookie 与 PoW 反爬验证且未经过留出集验证。

## 决策

1. **停用 AI 辅助判断（含标注与生产路径）**
   - 生产工作流 `newDeepSeekSemanticBlockClient` 固定返回 `nil`，不再因 `.env` 或环境变量中的 `DEEPSEEK_ENABLED=true` 发起角色仲裁或规则候选编译调用；保留旧客户端文件以备回滚但不触发调用。
   - 人工标注全过程（初稿、盲标、分歧定位、裁决）禁止使用 AI 生成或辅助提示，避免锚定偏差与循环验证。
   - 若未来考虑重新引入 AI，必须先替换为官方稳定 SDK/API，并依次通过三道闸门：**G1 可用性**（官方 API 调用成功率 $\ge 99\%$）、**G2 明确规则一致性**（约 20 条明确规则重复询问 5 次均 100% 正确且输出稳定一致）、**G3 独立留出集 A/B 检验**（各角色准确率不下降且误改率不上升，McNemar 检验核验）。

2. **独立建设 `internal/eval/humanset` 包，不修改 `engineering-v2` 语料**
   - `internal/eval/testdata/corpus.json` 与 `baseline.json` 保持完全冻结，不混合真实人工标注数据与工程合成回归样例，防止改变既有固定分母或制造虚假提升幅度。
   - 脱敏后的真实论文 DOCX 与三方标注 JSON 存放于仓库外部目录，通过 `PAPER_HUMANSET_DIR` 环境变量挂载；仓库内仅保留 Schema、校验器、一致性计算器以及明确标为 `example_not_counted` 的最小合成样例。

3. **按学校与模板整校切分 `dev` / `heldout`，并冻结留出集哈希**
   - 同一 `school_id` 或同一 `template_id` 严禁同时出现在 `dev` 和 `heldout` 两个集合中，避免同模板样式特征泄漏导致的虚高估计。
   - 所有 `heldout` 文档的 `source.docx`、`template.docx` 及三份标注 JSON 的 SHA-256 全部记录在 `manifest.json` 的 `heldout_files_sha256` 中，校验器在加载时强制核验。`heldout` 集仅在里程碑发布前运行一次，发现的失败案例只能记录并另收集同类样本加入 `dev` 集，不可直接对 `heldout` 调参。

4. **双人独立盲标 + 第三人裁决，按类别实行 $\kappa \ge 0.80$ 门槛**
   - 每篇论文必须具备 `annotator-a.json`、`annotator-b.json`、`adjudicated.json`，且三名参与人员互不相同。
   - 针对 `role`、`rule`、`output`、`page`、`table`、`header_footer`、`toc` 七个类别分别计算 Cohen's $\kappa$（单侧漏标以 `"<missing>"` 计入，全样本单一类别退化时返回 `Degenerate=true, Kappa=nil`）。任何类别 $\kappa < 0.80$ 时，禁止将该类别数据用于指标宣称或阈值校准，必须先修订 `docs/annotation/annotation-spec-v1.md`。

5. **样本量门槛与基于风险的置信度阈值校准**
   - **整文合规率样本量**：依据 Wilson 95% 双侧置信区间，要支持真实论文整文合规率下界 $\ge 95\%$，在零失败情形下至少需要 **73 篇**独立留出集论文（或如 300 篇中至多错 7 篇）。
   - **置信度阈值重定**：由于 `BuildRoleFormatPlan` 中 `Trusted` 段落会跳过数值阈值比较，校准流程从 `dev` 集导出全量 `(PredictedRole, Confidence, Trusted, ReviewReason, AutoApply, AnnotatedRole)`，按角色组（`cover`、`abstract`、`toc`、`heading`、`body`、`caption`、`references`）用 PAV 保序回归（$\ge 200$ 样本）或平滑 Platt 缩放（$< 200$ 样本）校准，并依据**自动执行子集错误率的 95% Wilson 上界 $\le 1\%$** 反推最低阈值，同时显式报告 `Trusted` 误判项。
   - 由于 0 错误下 95% Wilson 上界 $\le 1\%$ 仍需约 **380 个**自动执行样本，样本不足的小类或未达标分组在 `calibration.json` 中保持 `calibrated: false` 并自动回退默认阈值 `0.85`（配合人工复核），绝不强行下调阈值。

## 后果

- 短期内 `internal/core/templateapply/calibration.json` 默认处于未校准冻结状态（`uncalibrated-default-v1`，各组阈值均为 `0.85`），既有工程回归与生产行为完全保持稳定。
- 团队可立即按照 `annotation-spec-v1` 启动脱敏论文的离线双盲标注，通过 `go test ./internal/eval/humanset` 持续验证数据质量与一致性，待 `dev` 集积累达标后即可零代码改动地生成新的 `calibration.json`。
