# 演练发信调度、发送池与自愈机制

本文档说明 PHISHGUARD 演练投递调度器（`backend/internal/service/campaign/`）的发送模式、发送池策略、严格部门定向路由、At-Most-Once 锁语义、暂停恢复与崩溃自愈行为。

---

## 1. 四种作业类型与触发方式

排程配置保存在演练草稿上，**保存排程不会自动发信**；只有点击启动（`POST /api/campaigns/{id}/start`）或手动执行投递（`POST /api/campaigns/{id}/send`）才会正式上膛：

| 作业类型（`kind`） | 触发条件 | 行为说明 |
| :--- | :--- | :--- |
| **`immediate`** | 立即发送 / 失败重试 | 立即按 `send_batch_size`（默认 50）发出一批待发目标 |
| **`scheduled`** | 配置单个 `scheduled_at` 并启动 | 到点后触发首批投递，剩余目标自动按 `send_interval_seconds`（默认 60s）续批 |
| **`interval`** | 首批发送后仍有剩余 `pending` 目标 | 调度器自动排入下一批续发作业，直到全部目标投递完毕自动流转至 `completed` |
| **`batch_schedule`** | 配置多轮波次数组 `[{scheduled_at, batch_size, target_ids?}]` | 按时间先后逐轮投递：支持**点名波次**（指定 `target_ids`，同一目标不能跨波次重复）与**池子波次**（按 `batch_size` 从剩余未发目标顺序抽取） |

- **排程版本号（`schedule_version`）**：每次修改排程配置都会递增 `schedule_version`，旧版本号的待执行作业会被自动跳过，杜绝改期后旧作业误发。
- **波次明细查看**：在演练详情「日志与队列」页点击任意波次，可调用 `GET /api/campaigns/{id}/jobs/{jobId}/targets` 查看该波次包含的具体收件人（仅 HTTP 控制台接口提供）。

---

## 2. SMTP 发送池、严格部门定向路由与速率护栏

演练可绑定单个 **SMTP 账号**（`smtp_account_id`）或一个 **SMTP 发送池**（`smtp_pool_id`，二者互斥）：

### 发送池策略（`strategy`）
- **`round_robin`**：在健康成员间均衡轮询；
- **`weighted`**：平滑加权轮询（Smooth Weighted Round-Robin，按演练持久化权重游标）；
- **`failover`**：按 `priority` 优先级顺序选用首个健康成员。

### 物理护栏与熔断器
- 每个 SMTP 账号可独立配置 **每日上限（`daily_cap`）**、**每小时上限（`hourly_cap`）** 与 **最小单封间隔（`min_interval_sec`）**；服务启动时自动从数据库预热当日已发计数（按部署时区日切，默认 `Asia/Shanghai`）。
- 演练级单封随机抖动延迟 `send_per_email_interval_seconds` ~ `send_per_email_interval_max_seconds` 以账号 `min_interval_sec` 为不可突破的物理下限。
- **熔断机制**：某账号连续发生 **3 次** pre-DATA 传输级失败（连接超时、认证失败、被远端拒收）自动熔断 **5 分钟**；中继模式复用 SMTP 连接（单连接上限 50 封或空闲 30 秒自动重建）。

### 严格部门定向路由（`sender_routes`）
- 演练级 `sender_routes` 支持将组织节点（`org_unit_id`）映射到专属 `smtp_account_id`，按目标组织路径**最长前缀匹配**；
- **严格隔离保证**：若某部门绑定的专属账号触发熔断或达到发信上限，对应部门目标将保持 `pending` 等待恢复，**绝不漂移或回退到其他部门账号发出**，防止发件域名/身份错乱。

---

## 3. At-Most-Once 防重发与崩溃自愈

1. **并发上限**：全局最多 `8` 个并发演练 Worker（`maxCampaignWorkers = 8`），单批并发发送槽位上限 `8`（`batchSendConcurrency = 8`），单轮最多拉取 `25` 个到期作业。
2. **原子抢占租约**：发信前先在数据库原子将目标状态从 `pending` 置为 `claimed` 并写入 `claim_job_id` 与 `claim_at`，确保同一目标不会在并发重试中被发出两封。
3. **封禁邮箱前置拦截**：发信前先批量查询 `banned_emails` 表，命中的目标直接跳过并记录原因；发信过程中若远端返回 SMTP 5xx 永久收件人错误（如 `550 5.1.1 User unknown`），系统自动将其写入 `banned_emails`（`source: "auto"`）并同步至 `AccessGuard`，后续演练自动跳过且拒绝其表单/回连。
4. **租约超时回收与崩溃自愈**：后台每 5 分钟扫描超时（`sendLeaseTimeout = 15m`）的孤儿 `claimed` 目标与中断作业，将其标记为失败以便人工核查或安全重试；若批次连续异常触发停滞阈值，演练自动暂停并推送 `campaign_auto_paused` 告警。

---

## 4. 暂停、恢复、重试失败与追踪选项

- **暂停与恢复**：运行中演练随时可暂停（`POST /api/campaigns/{id}/pause`）；若暂停期间有波次已过期或存在未规划的剩余目标，直接恢复可能返回 `campaign.resume_has_unplanned`，需在投递页确认补充排程或立即发送。
- **失败重试（`POST /api/campaigns/{id}/retry-failed`）**：仅重置当前 `failed` 目标并创建限定于这批目标 ID 的 `immediate` 作业，**不会破坏后续尚未到点的 `batch_schedule` 波次**。
- **追踪与隐私开关**：
  - **注入邮件打开追踪像素（`track_pixel`）** 与 **提交时服务端不落盘真实密码（`redact_passwords`）** 集中配置在「新建演练」第 1 步与「编辑演练配置」弹窗中；
  - `track_pixel` 默认开启（发送 HTML 邮件时自动在正文末尾注入 1×1 像素），对反垃圾图片拦截极严的演练可按次关闭。
