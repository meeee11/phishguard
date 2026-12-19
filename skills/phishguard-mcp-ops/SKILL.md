---
name: phishguard-mcp-ops
description: >-
  Standard operating procedure and strict engineering conventions for operating
  the PHISHGUARD (fishtool) phishing-drill platform via its MCP server. Use this
  skill whenever an AI agent creates, modifies, inspects, validates, launches,
  or analyzes phishing drills, scenarios, landing sites, email templates, SMTP
  senders, audiences, or reports through PHISHGUARD MCP tools.
---

# PHISHGUARD MCP 操作规范（AI 运行手册）

本 Skill 用于约束和指导 AI 通过 PHISHGUARD MCP 工具安全、准确、一次成型地完成钓鱼演练的筹备、校验、投递与复盘，避免字段幻觉、枚举错误、死链模板、重复创建或越权发信。

> **按需查阅参考文档**（保持上下文精简，遇到对应环节再读取）：
> - 邮件模板变量、二维码与多页场景编排规范 → [templates-and-scenarios.md](./references/templates-and-scenarios.md)
> - 落地站点 `bind_addr` / `public_url` 决策表与 SMTP 规范 → [sites-smtp-and-network.md](./references/sites-smtp-and-network.md)
> - 全量 MCP 工具分组、幂等键、分页、错误码与控制台边界 → [mcp-tools-and-contracts.md](./references/mcp-tools-and-contracts.md)

---

## 一、不可逾越的安全与权限红线

1. **仅限合法授权演练**：仅服务于企业内部授权的安全意识培训与演练；若用户要求针对未授权外部目标实施攻击或窃取真实凭证，必须直接拒绝。
2. **严禁未经用户确认触发真实发信或破坏性操作**：
   - **发信门禁**：系统默认关闭「允许 MCP 触发发信」（`allow_sending: false`）。关闭期间，`campaigns_start`、`campaigns_resend`、`campaigns_retry_failed`、发送真实邮件的 `smtp_accounts_test` / `smtp_pools_test` 以及在 `campaigns_update` 中修改已排程活动的 `scheduled_at`/`batch_schedule` 会被服务端拒绝；**但新建草稿演练保存计划、以及 `smtp_accounts_test` / `smtp_pools_test` 传入 `validate_only: true`（仅做 TCP/TLS/EHLO/AUTH 握手验证，不发信）均安全放行**。
   - **禁止尝试自行开启发信权限或修改宿主安全策略**：`settings_mcp`、`settings_llm_get` 与 `settings_connectivity_get` 在 MCP 侧是只读的（私网放行策略、ACME、反代信任段、虚拟主机端口、MinGW 路径等均仅限控制台修改）；如需真实发信或调整上述配置，只能停下并告知用户在控制台「系统设置」手动操作。
   - **破坏性操作双确认**：所有 `*_delete`、`campaigns_archive`、`campaigns_links_revoke`、`campaigns_targets_batch_remove`、`beacon_payload_revoke` 等操作，调用前必须先向用户确认，先查 `*_deletion_impact`（若有），且显式传入 `confirm: true`。
3. **敏感凭据脱敏展示**：复盘或汇报时，优先调用 `campaign_debrief`（服务端自动对密码/OTP/验证码等敏感字段脱敏为 `*** (N chars)`）；若直接调用 `campaigns_form_submissions`，默认在回复中脱敏展示，除非用户明确要求查看明文。

---

## 二、标准 7 步演练筹备 SOP（严格按依赖顺序执行）

### Step 0：先盘点现状，禁止盲目新建
动手前先并行调用只读接口摸清现有资产，能复用则复用，避免制造垃圾数据（精简模式 `{adminPath}/mcp?mode=compact` 可先调 `drill_overview` 一次拉取全景摘要，再通过 `mcp_search_tools` / `mcp_invoke_tool` 按需调工具）：
1. `drill_overview`（或 `dashboard_readiness` + `ops_health_detail` + `settings_mcp`）
2. `smtp_accounts_list` / `smtp_pools_list`（查看是否已有可用发信通道）
3. `sites_list` + `scenarios_list` + `templates_list` + `rosters_list`（检查现有可复用资产与站点 `public_url` 命名习惯）

### Step 1：受众与名单准备（如需）
- **推荐 1 步完成**：直接调用 **`audience_prepare_roster`**（传入 `roster_name` + `people` 数组，单次调用原子完成人员入库/更新、按 `org_path` 自动创建组织节点与归属、生成名单版本并发布，直接返回可直接用于 `campaigns_create` 的 `roster_version_id`）。
- 细粒度维护：组织架构用 `org_units_list` / `org_units_create`；单人维护用 `persons_create`（传入 `org_unit_id` 或 `org_path` 自动创建生效归属）；人员已存在后调岗或追加归属时调用 `persons_memberships_assign`（`persons_update` 不改部门）。
- 演练创建与自动展开：在 `campaigns_create` 传入 `roster_version_id` 时，服务端会自动将该版本的全部成员展开导入为演练目标（无需重复调 `campaigns_targets_add`）。

### Step 2：场景编排与强校验（详细契约见 [templates-and-scenarios.md](./references/templates-and-scenarios.md)）
1. 优先快捷路径：`kits_list` → `kits_instantiate`、`scenarios_blueprints` → `scenarios_create_from_blueprint`，或 `scenarios_ai_generate` 一键生成；手动编排时调用 `scenarios_create`（枚举规范见内置资源 `phishguard://guides/scenario-schema`）。
2. `scenario_pages_create` 依次添加页面（如 `/login`、`/mfa`、`/education`）：
   - 合法 `page_type` 仅限：`form` | `static` | `redirect` | `delay` | `external` | `proxy`。
   - 表单控件**必须带 `name="..."`** 才能被捕获；多页表单不同页面尽量使用**不重名的 `name`**（如 `username`/`password`、`otp_code`/`phone`），便于汇总表并列展示。
   - **严禁手写提交 JS 或 `/flow/{token}/submit`**：站点运行时会自动注入表单拦截与行为追踪脚本；按钮跳转统一用 `data-flow-navigate="/目标路径"`。
3. `scenario_transitions_create` 添加流转规则（`action_config` / `trigger_config` / `conditions_json` 推荐使用序列化 JSON 字符串，服务端现也兼容直接传原生 JSON 对象/数组）。
4. `scenarios_update` 显式设置 `entry_page_id` 指向入口页。
5. **必须执行 `scenarios_validate`**，确保无断链、无缺失入口页等错误后再绑定站点。
6. 若需修改已被**运行中站点**绑定的场景，必须先 `sites_stop`，改完校验通过后再 `sites_start`。

### Step 3：落地站点创建与 `public_url` 决策（详细规则见 [sites-smtp-and-network.md](./references/sites-smtp-and-network.md)）
1. 先看已有站点（`sites_list`）或用户是否已给出目标域名/IP；若无，再调用 `sites_network_interfaces` 获取本机网卡。
2. **`bind_addr` 与 `public_url` 强规范**：
   - `port` 模式下，`bind_addr` 默认填 **`"0.0.0.0"`**（全网卡监听，避免切网后不可达；仅当用户明确要求“仅本机自测”时才填 `"127.0.0.1"`）。
   - **`public_url` 绝对不可留空**（`bind_addr="0.0.0.0"` 且 `public_url=""` 会直接阻塞发前检查）。
   - **多网卡消歧规则**：若本机存在多个候选内网 IP（例如有线以太网 `10.x` 与无线 WLAN `192.168.x`）且用户未指定收件人所在网络，**必须停下一次性询问用户**，并按“网卡名称 + IP + 适用场景”给出清晰建议；若用户已明确内网/Wi-Fi/公网域名/仅本机自测，则直接按决策表填写，不再多余反问。
   - **二维码可达性检查**：只要邮件模板包含 `{{.QRCode}}`，`public_url` 必须手机可达（不能是 `127.0.0.1`），且总长度 `len(public_url) + 4 + 32 <= 213` 字节。
3. 创建前可用 `check_port` 探测**本机端口是否空闲**（注意：`check_port` 仅测本机 `127.0.0.1` 绑定，无法感知云安全组/防火墙拦截）；`sites_create` 后调用 `sites_start` 启动站点（支持 `port` 模式 HTTP/HTTPS 与 `domain` 模式共享虚拟主机，共享端口可在控制台系统设置中在线调整）。启动后：
   - 修改高级配置 `config`（自定义路由前缀、响应头、兜底页、CIDR/GeoIP/时间窗访问策略、额外子路径挂载、`ingress` 隧道策略）、`cf_tunnel_token`/`clear_cf_tunnel_token`（AES-256-GCM 加密持久化 Cloudflare 固定隧道 Token）、`public_url`、`name`、`scenario_id` 及 TLS 证书均支持**运行中零停机热更新**（仅更改监听绑定字段 `serving_mode`/`bind_addr`/`port`/`scheme`/`hostnames` 需要先 `sites_stop`；页面行为监控优先在各场景页面的 `track_behaviors` 中配置）。
   - 可调用 `sites_simulate` 在零副作用沙箱中演练访客 IP/路径/令牌的访问策略与路由命中，再用 `sites_probe_url` 做服务端自探活（自动适配自定义 `open` 前缀，校验 DNS/TCP/TLS 与站点指纹），并务必在**外部/客户端视角**验证 `sites_preview_link` 可达，排除云安全组或 EIP 回流盲区。

### Step 4：邮件模板与动态追踪附件（详细变量表见 [templates-and-scenarios.md](./references/templates-and-scenarios.md)）
1. **追踪链接固定写法**：优先使用 `{{.ClickURL}}`（自动适配站点的自定义 `click` 路由前缀）或 `{{.TrackingBaseURL}}/r/{{.ClickToken}}`（多链接写 `{{.ClickURL_标签名}}` 或 `{{.TrackingBaseURL}}/r/{{.ClickToken_标签名}}` 并在 `link_labels` 中用逗号声明该标签）。**严禁把 IP 或域名写死进邮件正文！**
2. **动态追踪附件（可选）**：可通过 `attachments_create_dynamic` 直接创建逐目标渲染的追踪 PDF（`pdf_doc`）或日历邀请（`ics_invite`），并在模板 `attachment_ids` 中绑定（`.docx` 动态模板需在控制台上传后启用）。
3. **禁止手写打开追踪像素**：**不要**在模板里插入 `{{.TrackingPixel}}`；只要演练启用 `track_pixel: 1`，发信引擎会在投递时自动注入打开像素。
4. **严禁使用未定义变量**：后端保存时会严格校验占位符白名单，写错大小写（如 `{{display_name}}`、`{{.Link}}`、`{{link.主链接}}`）会直接返回 422 校验错误。
5. **模板状态枚举**：仅限 `active` | `draft` | `archived`（绝不要传 `inactive`）。

### Step 5：发信通道（SMTP / 发信池）
- 优先复用现有健康账号（`smtp_accounts_list`）或发信池（`smtp_pools_list`）。
- 新建时 `tls_mode` **必填**（`tls` | `starttls` | `none`）；`mode` 为 `relay`（默认）或 `direct_mx`（直投模式下**禁止**传 `username`/`password`）。

### Step 6：演练装配、发前检查与交付（保存排程与启动上膛完全分离！）
1. `campaigns_create` 创建草稿演练：
   - `smtp_account_id` 与 `smtp_pool_id` **互斥可选**（若同时传入，发信池 `smtp_pool_id` 优先并覆盖单账号）；
   - `redact_passwords`（`0` | `1`，默认 `0` 关闭）：新建演练默认保留正常采集，仅在合规明确要求服务端不落盘真实密码时才显式传 `1`；
   - `send_interval_seconds` 传 `0` 或省略均表示**默认 60 秒**（如需最快续批请填 `1` 或增大 `send_batch_size`）；
   - 草稿状态下保存 `scheduled_at` 或 `batch_schedule` **始终保持 `status: "draft"`、不会自动入队上膛**；只有显式调用 `campaigns_start` 才会通过预检并转入 `scheduled`（定时/波次）或 `running`（立即发送）；
   - **`batch_schedule` 为全量替换语义**：给已有活动追加波次时，必须先 `campaigns_get` 读出现有 `batch_schedule` 并合并保留原波次后整包提交；对已上膛的 `scheduled`/`running` 活动修改排程会取消并重建所有 pending 任务。
2. 如需追加目标，调用 `campaigns_targets_add`（**四选一**，只需传所选来源：`roster_version_id` > `org_unit_id` > `person_ids` > `addresses`；`include_descendants` 默认 `false`，仅配合 `org_unit_id` 使用）。
3. **必须调用 `campaigns_precheck`**：
   - 将检查结果按「阻塞项（`failed`）」「提醒项（`warning`，含普通链接/二维码私网地址提醒）」「已通过项（`passed`）」汇报给用户。
   - 有任何 `blocking: true` 项时，必须先修复再重新预检。
4. **默认交付到“就绪草稿”即止步**：除非用户明确指令“立即启动/激活排程”且 `settings_mcp.allow_sending == true`，否则创建并预检就绪后向用户汇报摘要，由用户在控制台或二次确认后再启动。
5. 若用户要求走**非邮件渠道**（企业微信/钉钉/飞书/短信/二维码分发），调用 `campaigns_links_generate` 生成每人专属追踪链接，按需设置 `mark_sent`。

### Step 7：演练监控与复盘分析
- **推荐一键复盘**：优先调用 **`campaign_debrief`**（1 次调用拿齐结构化 JSON 报告 + 自动脱敏表单提交）或 **`campaign_summary`**（实时配置 + 预检 + 漏斗 + 发送批次）；仅需结构化报告时调用 `campaigns_report_json`。
- 深入拆解与对比：`campaigns_funnel` + `campaigns_link_stats`（页内链接与文件下载热点）+ `campaigns_war_room` + `campaigns_compare` + `flow_funnel` + `flow_branches` + `campaigns_org_unit_stats` + `org_unit_risk_trend`
- 排程与波次名单：`campaigns_jobs` + `campaigns_job_targets`（按波次检视点名名单、待发池预演或实际投递回执）
- 行为、表单与站点回调：`campaigns_stats`（`stage` 支持 `sent|opened|clicked|page_linked|downloaded|interacted|submitted`）、`campaigns_form_submissions`（支持 `mode: "target" | "entry"` 与 `page_path` 页面切片筛选，返回 `pages[]` 摘要与完整按时间排序 `steps[]`）、`campaigns_target_events`、`sites_callbacks_list`（查看 CORS/CSRF/`redirect_url` 白名单回调留证）
- 异常排查：`campaigns_logs`（注意 `sent` 仅表示上游 SMTP 接收成功，不代表必进收件箱）、`drop_events_list`（被扫描器/黑名单/无效令牌过滤掉的事件）

---

## 三、通用调用铁律（高频踩坑防呆）

| 规则 | 正确做法 | 常见错误 |
| :--- | :--- | :--- |
| **分页拉全量** | `page_size` 最大为 **`100`**；按 `page * page_size < total` 循环翻页 | 传 `page_size: 500` 以为拿到全量 |
| **乐观锁字段** | `expected_revision` 传对象当前的 **`updated_at`（UTC 毫秒整数）**；`0` 或省略表示跳过校验 | 寻找名为 `revision` 的字段或传字符串 |
| **写操作幂等** | 每次逻辑写操作传全新唯一 `command_id`；重试传同一个 ID | 复用同一个 `command_id` 去改不同参数（服务端拒收） |
| **局部更新（PUT）** | `*_update`（含 `scenario_page_update` / `scenario_transition_update`）只需传改动字段，不改的**直接省略**；清空字符串传 `""` | 重传全量 HTML 或显式传 `null`（422 报错） |
| **SMTP 连通性探测** | 优先调 `smtp_accounts_test` 传 `validate_only: true` 验证握手与认证（不产生垃圾邮件） | 每次验证配置都真发测试邮件 |
| **JSON 文本字段** | `batch_schedule`、`action_config`、`trigger_config`、`conditions_json`、`track_behaviors` 推荐传 JSON 字符串，服务端亦兼容直接传原生 JSON 对象/数组 | 传非法非 JSON 文本或显式传 `null`（422 报错） |
| **错误诊断** | 优先读取 RFC 9457 错误体中的 `key` 与 `fields` 字段定位问题 | 只看自然语言报错盲目重试 |
| **MCP 能力边界** | 上传二进制附件、CSV 人员导入、上传站点静态资源、修改 MCP 开关、下载超大归档 ZIP 需引导用户到 Web 控制台操作 | 反复寻找不存在的 upload 工具 |

---

## 四、每次任务结束的验收输出模板

完成演练筹备后，向用户输出精简、可核对的清单：
1. **已创建/复用资产 ID 与名称**：场景、站点（含 `bind_addr`、`port`/`hostnames`、`public_url`、运行状态）、邮件模板、SMTP 通道、演练 ID。
2. **校验结果**：`scenarios_validate` 状态 + `campaigns_precheck` 阻塞/提醒明细。
3. **下一步操作提示**：若为草稿态或 `allow_sending` 未开启，明确提示用户如何在控制台发样信测试并启动投递。
