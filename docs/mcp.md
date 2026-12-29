# MCP 服务参考

内置的 MCP（Model Context Protocol）端点是外部模型 / 自动化客户端操作本平台的编程入口。

- 端点：`{adminPath}/mcp`（`adminPath` 是首启随机生成的管理路径，见启动横幅 / `config.toml`）
  - **精简发现模式（控制台默认推荐）**：`{adminPath}/mcp?mode=compact` —— `tools/list` 仅暴露最多 6 个高频入口工具（`mcp_search_tools`、`mcp_invoke_tool`、`drill_overview`、`campaign_summary`、`campaign_debrief`；读写令牌额外包含 `audience_prepare_roster`），支持中英文同义词相关性排序搜索与智能 Schema 裁剪（命中 ≤ 5 项自动带出 `inputSchema`，> 5 项省略 Schema 节省 Token），按需检索并调用全部已开放工具，节省约 97% 上下文 Token，且经过完全一致的权限/发信/幂等/确认闸门。
  - **按客户端收敛分组**：`{adminPath}/mcp?groups=dashboard,campaigns,ops` —— 与服务端勾选分组取交集（只能收窄、绝不可越权扩大）。
- 传输：Streamable HTTP，单个 JSON-RPC 2.0 消息一次 POST 一问一答
- 鉴权：`Authorization: Bearer <token>`

服务默认**关闭**。在「系统设置 → MCP」启用、勾选要暴露的工具组、创建令牌后生效。关闭时端点对任何请求都答 404（与不存在的路径不可区分，外部无法探测其存在）。

---

## 1. 配置与令牌

| 步骤 | 位置 | 说明 |
|---|---|---|
| 启用 | 系统设置 → MCP → 启用端点 | 关闭时已创建的令牌一并失效 |
| 选组 | 同页「暴露的工具组」 | 只有勾选的组会出现在 `tools/list`；未勾选的组对客户端不可见、不可调用 |
| 建令牌 | 同页「创建令牌」 | 256 位随机；明文**只在创建时显示一次**，服务端只存 SHA-256 哈希；可勾选「只读」（只能调查询类工具） |
| 撤销 | 令牌行右侧「撤销」 | 立即失效；记录保留在列表里以便审计 |
| 允许发送 | 同页「允许 AI 发送」开关 | 默认关闭：只能建草稿（含草稿保存排程，不会自动上膛）与无损探活（`smtp_accounts_test` / `smtp_pools_test` 传 `validate_only: true`）；开启开关后 agent 才可执行启动、单发样信（`campaigns_test_send`）、修改已上膛活动排程、重发/重试与真发 SMTP 测试邮件 |
| 查看使用 | 令牌行的「最近使用」与调用统计卡片 | 首次使用后开始记录，持久化统计各工具、分组与令牌的调用次数、错误次数与平均耗时（支持 `mcp_tool_stats` 查询及控制台重置） |
| 设置只读 | — | `settings_mcp`、`settings_llm_get` 与 `settings_connectivity_get` 对 MCP 客户端只读（宿主安全边界、ACME、反代信任段、虚拟主机端口与编译器路径均仅限控制台修改）：agent 不能开启端点、扩大工具组、打开发送开关或放宽内网访问边界 |

安全边界：

- 令牌之间彼此独立，按用途分设（CI / 笔记本 / 一次性排障），撤一个不影响其余
- 工具调用在**进程内**分发到真实管理 API handler，与管理台请求共用同一套校验、审计、并发闸门和错误信封
- 每次 `tools/call` 使用一枚**一分钟有效期**的内存临时会话，不落库、不上线缆、无需撤销
- 每令牌 120 次/分钟；单次工具调用上限 15 分钟（EXE 编译以分钟计）
- **只读令牌**：创建时勾选「只读」后，`tools/list` 自动隐藏所有写工具，且只能调用查询类工具（GET 形状 + 若干文档化只读 POST），任何改状态的工具在服务端直接拒绝。探索与监控用只读令牌，写入另建可写令牌
- **同源校验**：如果请求携带 `Origin` 头（浏览器上下文），服务端校验其 Host 与当前服务端一致，拒绝跨站/DNS Rebinding 请求（标准非浏览器 MCP 客户端不带 `Origin` 头不受影响）
- **幂等重试**：全部变更类工具接受可选 `command_id`。同 id 同参数 → 重放首次结果（不会重复创建）；同 id 不同参数 → 拒绝；失败不入缓存，可用同一 id 修正后重试。查询类工具不接受该参数

---

## 2. 客户端配置

```jsonc
// Claude Code / Cursor 的 mcpServers（写入各自的配置）
{
  "mcpServers": {
    "phishguard": {
      "type": "http",
      "url": "http://host:8080/manage-xxxx/mcp?mode=compact",
      "headers": { "Authorization": "Bearer <创建令牌时得到的明文>" }
    }
  }
}
```

通用 HTTP 客户端可直接发 JSON-RPC：

```bash
curl -s http://host:8080/manage-xxxx/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

暴露到公网时请置于 HTTPS 反向代理之后；端点已经在随机管理路径下，未认证探测不会暴露路由结构。

---

## 3. 协议面

| 方法 | 说明 |
|---|---|
| `initialize` | 握手，返回协商后的 `protocolVersion`（支持 2025-06-18 / 2025-03-26 / 2024-11-05）、`capabilities`（`tools` / `resources` / `prompts`）、`serverInfo` 与内置操作指引 `instructions` |
| 通知（任意方法，无 `id`；如 `notifications/initialized`） | 202 无体 |
| `tools/list` | 列出已暴露工具组的工具（只读令牌自动隐藏写工具；`?mode=compact` 返回最多 6 个精简发现/组合入口工具），附带 `readOnlyHint` / `destructiveHint` / `idempotentHint` 标准注解 |
| `tools/call` | 执行一次工具调用（结构化请求体工具同时支持标准 `{"body": {...}}` 与顶层扁平参数；未知键名或缺必填项报错会自动附带允许的参数清单便于 1 轮自修复） |
| `resources/list` / `resources/read` | 读取内置权威规范文档：`phishguard://guides/drill-sop`、`phishguard://guides/template-variables`、`phishguard://guides/scenario-schema`、`phishguard://guides/builder-v4` |
| `prompts/list` / `prompts/get` | 获取高频标准化任务提示词：`prepare_phishing_drill`、`analyze_campaign_results`、`troubleshoot_delivery` |
| `ping` | 健康探测 |

约定：

- **不提供服务端推送流**：`GET` / `DELETE` 答 405（Streamable HTTP 规范允许无推送流、无会话状态）
- **不支持批量**：请求体必须是单个 JSON-RPC 对象（2025-06-18 已移除批量）
- 未知方法 → `-32601`；参数错误（缺必填、未知参数、工具不存在）→ `-32602`；报文无法解析 → `-32700`
- 工具执行失败**不是** JSON-RPC 错误：返回 `result.isError=true`，`content[0].text` 是管理 API 的 RFC 9457 problem 文档（含 `code` / `key` / `params` / `request_id`）——按 `key` 分支，不要解析散文
- 成功时 `structuredContent` 携带原始 JSON 对象（若响应是 JSON 对象）；文本 / CSV / JSON 响应 ≤ 2 MiB 原样返回，二进制产物 ≤ 256 KiB 以 `base64 (...)` 返回，大型 PDF / EXE / 归档 ZIP 请在 Web 控制台下载

---

## 4. 工具组（19 个 / 277 个工具）

| 组 id | 覆盖 | 代表工具 |
|---|---|---|
| `campaigns` | 演练生命周期、一键摘要/脱敏复盘、结构化 JSON 报告、样信测试、目标与波次名单、多表单收集、链接热点、作战大屏与横向对比、分发链接、归档 / 恢复 | `campaign_summary` `campaign_debrief` `campaigns_report_json` `campaigns_create` `campaigns_precheck` `campaigns_test_send` `campaigns_start` `campaigns_jobs` `campaigns_job_targets` `campaigns_form_submissions` `campaigns_funnel` `campaigns_link_stats` `campaigns_war_room` `campaigns_compare` `campaigns_links_generate` `campaigns_archive` `campaigns_restore` |
| `sites` | 落地页托管（独立端口 HTTP/HTTPS + 共享域名 vhost）、端口检测、自定义路由/响应头/兜底/子路径挂载、白名单回调捕获（CORS/CSRF/redirect_url 留证与脱敏）、访问策略仿真、公网自探活、Cloudflare Quick/Named Tunnel 全生命周期管理、热更新证书与时间线 | `sites_create` `sites_start` `check_port` `sites_routes` `sites_simulate` `sites_callbacks_list` `sites_probe_url` `sites_tunnel_status` `sites_tunnel_start` `sites_tunnel_stop` `sites_tunnel_preview_link` `sites_certificate_set` `sites_timeline` |
| `smtp` | 发信账号、DNS 投递性诊断与发送池 | `smtp_accounts_create` `smtp_accounts_test` `smtp_accounts_dns_check` `smtp_pools_create` `smtp_pools_test` |
| `templates` | 邮件模板 CRUD、克隆、导入/导出、垃圾评分检测，以及模板市场（Kits）管理与一键实例化 | `templates_list` `templates_create` `templates_clone` `templates_export` `templates_import` `templates_spam_check` `kits_list` `kits_instantiate` |
| `scenarios` | 场景编排（AI 一键生成 / 蓝图 / 导入导出 / 页面与流转 / 沙箱推演 / 发布快照）与流程统计 | `scenarios_list` `scenarios_ai_generate` `scenarios_create_from_blueprint` `scenarios_sandbox_render` `scenarios_validate` `scenarios_publish` `scenario_pages_create` `scenario_transitions_create` |
| `attachments` | 静态附件库元数据查询与删除（上传二进制文件请在 Web 控制台操作） | `attachments_list` `attachments_get` `attachments_delete` |
| `org-units` | 组织树、任职记录查询/变更与部门风险趋势 | `org_units_list` `org_unit_members` `org_unit_risk_trend` |
| `persons` | 人员目录、JSON 批量导入、任职指派、风险画像与历史表单记录 | `persons_list` `persons_import` `persons_memberships_assign` `persons_risk` `persons_submissions` |
| `rosters` | 一键受众名单准备（`audience_prepare_roster`）、名单容器与版本管理 | `audience_prepare_roster` `rosters_create` `roster_version_publish` `roster_version_diff` |
| `notifications` | 应用内通知只读查看 | `notifications_list` |
| `audit` | 审计日志检索 | `audit_logs_list` |
| `drops` | 丢弃与排除（目标数对不上先看这） | `drop_events_list` |
| `beacon` | v4 回连监听器（codec_mode 锁定）、服务端身份归并主机、单次回调详情与运行/观测/证据分页查询（支持 `listener_id`/`run_id`/`q` 筛选）、证据配额与 Pin、主机合并、载荷吊销 | `beacon_listeners_create` `beacon_hosts_list` `beacon_host_merge` `beacon_host_evidence` `beacon_runs_list` `beacon_runs_get` `beacon_observations_list` `beacon_evidence_list` `beacon_evidence_quota` `beacon_evidence_pin` `beacon_payload_revoke` |
| `exetools` | v4 C++ 载荷构建（分组键保留以兼容 19 组契约）：Behavior（C++17 多文件工作区）/Transport/Packaging Profile 与配方的 CRUD、内置与自定义运行时头文件管理、ECDH 密钥环查询/轮换/删除、统一不可变修订列表/查看/Diff/Restore、Schema 查询与 AI 结构化草稿（transport/packaging/recipe）、构建/只读计划预检、历史构建、签发载荷、C++ 行为源码生成、工具链自检；`builder_build` 返回构建元数据（产物二进制在控制台下载，MCP 二进制响应上限 256 KiB） | `builder_catalog` `builder_schema_get` `builder_headers_list` `builder_header_create` `builder_keyring_list` `builder_keyring_rotate` `builder_behavior_profiles_list` `builder_transport_profiles_list` `builder_packaging_profiles_list` `builder_recipe_create` `builder_revisions_list` `builder_revision_diff` `builder_generate_source` `builder_ai_draft` `builder_build` `builder_check` `builder_builds_list` `builder_payloads_list` `builder_toolchain` |
| `llm` | LLM 端点管理、无状态探活、按配置拉模型与文本生成 | `llm_configs_create` `llm_configs_probe` `llm_models_probe` `llm_generate` |
| `settings` | 平台自身配置（全量结构化 Schema；`settings_mcp` / `settings_llm_get` / `settings_connectivity_get` / `mcp_tool_stats` 只读；含 GeoIP 内网网段地域映射、多通道 Webhook 与测试、退信抑制、拉黑邮箱、UA 过滤、Access Guard 封禁/解封与数据留存） | `settings_connectivity_get` `settings_geoip_status` `settings_geoip_zones_set` `settings_webhooks_set` `settings_webhooks_test` `settings_bounces_list` `settings_blocked_emails_add` `settings_access_guard_ban_add` `settings_retention_run` |
| `dashboard` | 一键全景概览（`drill_overview`）、总览 KPI、就绪度、趋势 | `drill_overview` `dashboard_summary` `dashboard_readiness` `dashboard_timeseries` |
| `search` | 全局搜索 | `global_search` |
| `ops` | 深度健康与运维状态 | `ops_health_detail` `ops_status` |

**刻意不暴露的端点**：
- **Multipart 文件上传与静态资产维护**：附件上传、CSV 导入、站点静态资源上传/Favicon 绑定、GeoIP 上传、EXE PE 二进制处理工具（签名 / 图标 / 资源 / Manifest）。
- **大体积二进制 / 冗余批量 CSV / SVG 导出**：PDF / Word / SVG 报告、EXE/ZIP 载荷、附件原字节及大段原始 CSV（避免撑爆 LLM 上下文，请在控制台下载；AI 请使用 `campaign_debrief`、`campaigns_report_json` 与分页结构化 JSON）。
- **宿主机基础设施与全局安全红线写操作**：修改 MCP 开关、放宽 LLM/连通性内网访问策略、ACME 证书配置、反向代理信任 IP、共享虚拟主机端口、MinGW 编译器路径以及 SQLite VACUUM 等操作。

> 为什么 multipart 不走 MCP：协议没有「客户端 → 服务端」的文件原语，tool arguments 就是一个 JSON 对象，二进制只在反方向存在（tool result 的 image / audio / embedded-resource blob）。唯一的带内替代是把文件 base64 后塞进字符串参数——`/mcp` 受 32 MB 请求体上限（≈24 MB 原文件），且客户端侧要把整个文件读进模型上下文（1 MB ≈ 几十万 token），大文件不可行、载荷与私钥进上下文也不安全。服务端也不接受主机路径参数（客户端与服务端通常不同机，且 agent 不得访问主机文件系统）。
>
> 注意**不是所有「上传」都是 multipart**：证书是 PEM 文本（`sites_certificate_set`）、人员导入有 JSON 行版本（`persons_import` / `audience_prepare_roster`）、载荷构建另有 `builder_generate_source` 与 `builder_ai_draft`——这些都在工具面里。

---

## 5. 硬约束

1. **删除必须 `confirm: true`**：所有删除类工具在 schema 里带一个必填布尔 `confirm`，缺省或 `false` 直接拒答（`isError`，不会触达 API）。
2. **只发已授权的名单，发送能力由服务端开关控制**：`campaigns_start` 前必须 `campaigns_precheck` 通过，并核对 `campaigns_targets_list` 与授权名单一致。草稿状态下通过 `campaigns_create` 或 `campaigns_update` 保存 `scheduled_at` / `batch_schedule` 仅保存计划（状态保持 `draft`，不会自动入队发信），必须显式调用 `campaigns_start` 才会上膛。发送本身受「系统设置 → MCP → 允许 AI 发送」约束，默认关闭：关闭时 `campaigns_start`、`campaigns_test_send`、`campaigns_resend`、`campaigns_retry_failed`、真发信模式的 `smtp_accounts_test` / `smtp_pools_test`（传 `validate_only: true` 可无损探活），以及对已激活（`scheduled`/`running`）活动改排程或尝试直接设 `status: scheduled|running` 一律被拒。开启后 agent 可全自动发送——开启即代表你作出了授权决定。
3. **ID 只能来自工具输出**：所有 `*_id` 参数都是不透明字符串，来源于上一步 list / get 的响应。不要猜测、不要拼接、不要复用其它实例的 ID。
4. **禁止绕过工具直改数据库**：`schema_stamp` 完整性守卫与主密钥加密不变量会因直改而破坏，导致平台运行时状态脱钩。

---

## 6. 排错

| 现象 | 原因 / 处理 |
|---|---|
| 任意请求 404 | 端点未启用（系统设置 → MCP），或 `adminPath` 写错 |
| 401 `invalid or revoked token` | 令牌错误 / 已撤销 / 数据库已重建；重新创建 |
| 405 | 用了 `GET` / `DELETE`；本服务只接受 `POST` |
| `-32602 unknown tool` | 工具名拼错，或它所属的组未在设置里勾选 |
| 429 | 超过每令牌 120 次/分钟 |
| `isError` + `key: settings.mcp_*` | 管理 API 返回的业务错误；按 `key` 查词典 |
| 二进制结果报「exceeds the 256 KiB in-context cap」 | 二进制产物过大，避免撑爆上下文；请在控制台下载 |
| `isError`: "disabled by the operator" | 发送开关未开启（系统设置 → MCP → 允许 AI 发送）；不可启动、单发样信、重发、重试或改已激活排程（草稿保存排程允许） |
| `isError`: "read-only token" | 用的是只读令牌，改不了状态；写入请另建可写令牌 |
| `isError`: "different arguments" | 同一个 `command_id` 被用于不同的参数；改用新的 id |
| `-32602 unknown argument: command_id` | 查询类工具不接受幂等键；只在变更类工具上使用 |
