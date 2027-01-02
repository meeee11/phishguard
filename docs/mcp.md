# MCP 服务参考

内置的 MCP（Model Context Protocol）端点是外部模型 / 自动化客户端操作本平台的编程入口。

- 端点：`{adminPath}/mcp`（`adminPath` 是首启随机生成的管理路径，见启动横幅 / `config.toml`）
  - **精简发现模式（控制台默认推荐）**：`{adminPath}/mcp?mode=compact` —— `tools/list` 仅暴露最多 6 个高频入口工具（`mcp_search_tools`、`mcp_invoke_tool`、`drill_overview`、`campaign_summary`、`campaign_debrief`；读写令牌额外包含 `audience_prepare_roster`），支持中英文同义词相关性排序搜索与智能 Schema 裁剪（命中 ≤ 5 项自动带出 `inputSchema`，> 5 项省略 Schema 节省 Token），按需检索并调用全部已开放工具，节省约 97% 上下文 Token，且经过完全一致的权限/发信/幂等/确认闸门。
  - **按客户端收敛分组**：`{adminPath}/mcp?groups=overview,campaigns` —— 与服务端勾选分组取交集（只能收窄、绝不可越权扩大）。
- 传输：Streamable HTTP，单个 JSON-RPC 2.0 消息一次 POST 一问一答
- 鉴权：`Authorization: Bearer <token>`

服务默认**关闭**。在「系统设置 → AI 与 MCP → MCP 代理服务」启用、勾选要暴露的工具组、创建令牌后生效。关闭时端点对任何请求都答 404（与不存在的路径不可区分，外部无法探测其存在）。

---

## 1. 配置与令牌

| 步骤 | 位置 | 说明 |
|---|---|---|
| 启用 | 系统设置 → AI 与 MCP → MCP 代理服务 → 启用端点 | 关闭时已创建的令牌一并失效 |
| 选组 | 同页「暴露的工具组」 | 只有勾选的组会出现在 `tools/list`；未勾选的组对客户端不可见、不可调用 |
| 建令牌 | 同页「创建令牌」 | 256 位随机；明文**只在创建时显示一次**，服务端只存 SHA-256 哈希；可勾选「只读」（只能调查询类工具） |
| 撤销 | 令牌行右侧「撤销」 | 立即失效；记录保留在列表里以便审计 |
| 允许发送 | 同页「允许 AI 发送」开关 | 默认关闭：只能建草稿（含草稿保存排程，不会自动上膛）与无损探活（`smtp_accounts_test` / `smtp_pools_test` 传 `validate_only: true`）；开启开关后 agent 才可执行启动、单发样信（`campaigns_test_send`）、修改已上膛活动排程、重发/重试与真发 SMTP 测试邮件 |
| 查看使用 | 令牌行的「最近使用」与调用统计卡片 | 首次使用后开始记录，持久化统计各工具、分组与令牌的调用次数、错误次数与平均耗时（支持 `mcp_tool_stats` 查询及控制台重置） |
| 设置边界 | — | 系统设置、SMTP 账号凭据、TLS 私钥、Cloudflare Tunnel、LLM 端点与信标密钥环均仅限 Web 控制台管理，不通过 MCP 暴露 |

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
| `resources/list` / `resources/read` | 读取内置权威规范文档：`phishguard://guides/drill-sop`、`phishguard://guides/template-variables`、`phishguard://guides/scenario-schema`、`phishguard://guides/builder` |
| `prompts/list` / `prompts/get` | 获取高频标准化任务提示词：`prepare_phishing_drill`、`analyze_campaign_results`、`troubleshoot_delivery` |
| `ping` | 健康探测 |

约定：

- **不提供服务端推送流**：`GET` / `DELETE` 答 405（Streamable HTTP 规范允许无推送流、无会话状态）
- **不支持批量**：请求体必须是单个 JSON-RPC 对象（2025-06-18 已移除批量）
- 未知方法 → `-32601`；参数错误（缺必填、未知参数、工具不存在）→ `-32602`；报文无法解析 → `-32700`
- 工具执行失败**不是** JSON-RPC 错误：返回 `result.isError=true`，`content[0].text` 是管理 API 的 RFC 9457 problem 文档（含 `code` / `key` / `params` / `request_id`）——按 `key` 分支，不要解析散文
- 成功时 `structuredContent` 携带原始 JSON 对象（若响应是 JSON 对象）；文本 / CSV / JSON 响应 ≤ 2 MiB 原样返回，二进制产物 ≤ 256 KiB 以 `base64 (...)` 返回，大型 PDF / EXE / 归档 ZIP 请在 Web 控制台下载

---

## 4. 工具组（8 个 / 124 个工具）

| 组 id | 数量 | 覆盖 | 代表工具 |
| :--- | :---: | :--- | :--- |
| `overview` | 6 | 全景概览（`drill_overview`）、全局搜索、运行状态、投递趋势、审计日志与丢弃事件排查 | `drill_overview` `global_search` `ops_status` `dashboard_timeseries` `audit_logs_list` `drop_events_list` |
| `audience` | 16 | 一键受众名单准备（`audience_prepare_roster`）、组织树与部门风险趋势、人员目录/批量导入/风险画像/历史提交（自动脱敏）、名单与版本只读查询 | `audience_prepare_roster` `org_units_list` `org_units_create` `org_unit_risk_trend` `persons_list` `persons_import` `persons_risk` `persons_submissions` `rosters_list` `roster_versions_list` `roster_version_get` |
| `content` | 31 | 模板市场（Kits 查询/创建/实例化）、邮件模板 CRUD/克隆/垃圾评分检测、附件库只读 ID 查询、多页场景编排（蓝图/原子导入/页面与流转 CRUD/图校验/沙箱推演/热发布） | `kits_list` `kits_instantiate` `templates_create` `templates_spam_check` `attachments_list` `scenarios_list` `scenarios_create_from_blueprint` `scenarios_import` `scenarios_validate` `scenarios_sandbox_render` `scenarios_publish` `scenario_pages_create` `scenario_transitions_create` |
| `sites` | 12 | 落地站点托管（独立端口 HTTP/HTTPS + 共享域名 vhost）、启停、端口探测、有效路由、访问策略无副作用仿真、公网自探活与白名单回调留证查看 | `sites_list` `sites_create` `sites_update` `sites_start` `sites_stop` `check_port` `sites_routes` `sites_simulate` `sites_probe_url` `sites_callbacks_list` |
| `smtp` | 7 | 发信账号与发信池只读查看、`validate_only` 纯握手探活（与授权下测试发信）、DNS 投递体检（MX/SPF/DMARC/DKIM） | `smtp_accounts_list` `smtp_accounts_get` `smtp_accounts_test` `smtp_accounts_dns_check` `smtp_pools_list` `smtp_pools_get` `smtp_pools_test` |
| `campaigns` | 28 | 演练全生命周期、一键摘要/脱敏复盘、预检、样信测试、目标与批量移除、分发链接、批次任务、多维统计/脱敏表单提交/投递日志与跨演练对比 | `campaign_summary` `campaign_debrief` `campaigns_create` `campaigns_precheck` `campaigns_test_send` `campaigns_start` `campaigns_pause` `campaigns_targets_add` `campaigns_links_generate` `campaigns_jobs` `campaigns_stats` `campaigns_form_submissions` `campaigns_logs` `campaigns_compare` |
| `beacon` | 11 | 加密回连监听器管理、服务端身份归并主机与单次回调运行详情查询（附带观测与证据）、载荷吊销 | `beacon_listeners_list` `beacon_listeners_create` `beacon_listeners_start` `beacon_listeners_stop` `beacon_hosts_list` `beacon_hosts_get` `beacon_runs_list` `beacon_runs_get` `beacon_payload_revoke` |
| `builder` | 13 | 统一 `kind` 化载荷 Profile CRUD（`behavior`/`transport`/`packaging`）、构建配方 CRUD、工具链自检、只读构建计划预检与触发构建（返回元数据，二进制产物在控制台下载） | `builder_profiles_list` `builder_profiles_get` `builder_profiles_create` `builder_profiles_update` `builder_profiles_delete` `builder_recipes_list` `builder_recipe_create` `builder_toolchain` `builder_check` `builder_build` |

**刻意不暴露的端点**：
- **Multipart 文件上传与静态资产维护**：附件上传、CSV 导入、站点静态资源上传/Favicon 绑定、GeoIP 上传、EXE PE 二进制处理工具（签名 / 图标 / 资源 / Manifest）。
- **大体积二进制 / 归档与导出文件**：PDF / Word / HTML 报告、EXE/ZIP 载荷、演练冷归档 ZIP 与大型附件（请在控制台操作；AI 复盘请使用 `campaign_debrief` 与分页结构化 JSON）。
- **凭据、私钥与宿主机系统设置**：全部系统设置（MCP 开关、通知/Webhook、数据留存、UA 过滤、GeoIP、Access Guard、私网策略、ACME、反代信任段、共享端口、MinGW 路径）、SMTP 账号凭据配置、TLS 私钥上传、Cloudflare Tunnel Token、LLM 端点配置与 ECDH 密钥环管理均仅限 Web 控制台操作，防止敏感凭据或基础设施权限进入外部模型上下文。
- **AI 套娃与纯 UI 辅助接口**：内置 LLM 生成接口（外部 AI 直接编写内容即可）、前端画布/删除影响弹窗/预览链接/铃铛通知等。

> 为什么 multipart 与凭据不走 MCP：MCP 工具参数是进入外部模型上下文的纯 JSON，既不适合传输大体积二进制，也不应让 TLS 私钥、SMTP 密码、LLM API Key、Webhook Secret 或 Tunnel Token 暴露在对话历史里。人员导入提供 JSON 行工具（`audience_prepare_roster` / `persons_import`），场景编排提供原子 JSON 导入（`scenarios_import`），兼顾效率与安全边界。

---

## 5. 硬约束

1. **删除必须 `confirm: true`**：所有删除类工具在 schema 里带一个必填布尔 `confirm`，缺省或 `false` 直接拒答（`isError`，不会触达 API）。
2. **只发已授权的名单，发送能力由服务端开关控制**：`campaigns_start` 前必须 `campaigns_precheck` 通过，并核对 `campaigns_targets_list` 与授权名单一致。草稿状态下通过 `campaigns_create` 或 `campaigns_update` 保存 `scheduled_at` / `batch_schedule` 仅保存计划（状态保持 `draft`，不会自动入队发信），必须显式调用 `campaigns_start` 才会上膛。发送本身受「系统设置 → AI 与 MCP → MCP 代理服务 → 允许 AI 发送」约束，默认关闭：关闭时 `campaigns_start`、`campaigns_test_send`、`campaigns_resend`、`campaigns_retry_failed`、真发信模式的 `smtp_accounts_test` / `smtp_pools_test`（传 `validate_only: true` 可无损探活），以及对已激活（`scheduled`/`running`）活动改排程或尝试直接设 `status: scheduled|running` 一律被拒。开启后 agent 可全自动发送——开启即代表你作出了授权决定。
3. **ID 只能来自工具输出**：所有 `*_id` 参数都是不透明字符串，来源于上一步 list / get 的响应。不要猜测、不要拼接、不要复用其它实例的 ID。
4. **禁止绕过工具直改数据库**：`schema_stamp` 完整性守卫与主密钥加密不变量会因直改而破坏，导致平台运行时状态脱钩。

---

## 6. 排错

| 现象 | 原因 / 处理 |
|---|---|
| 任意请求 404 | 端点未启用（系统设置 → AI 与 MCP → MCP 代理服务），或 `adminPath` 写错 |
| 401 `invalid or revoked token` | 令牌错误 / 已撤销 / 数据库已重建；重新创建 |
| 405 | 用了 `GET` / `DELETE`；本服务只接受 `POST` |
| `-32602 unknown tool` | 工具名拼错，或它所属的组未在设置里勾选 |
| 429 | 超过每令牌 120 次/分钟 |
| `isError` + `key: settings.mcp_*` | 管理 API 返回的业务错误；按 `key` 查词典 |
| 二进制结果报「exceeds the 256 KiB in-context cap」 | 二进制产物过大，避免撑爆上下文；请在控制台下载 |
| `isError`: "disabled by the operator" | 发送开关未开启（系统设置 → AI 与 MCP → MCP 代理服务 → 允许 AI 发送）；不可启动、单发样信、重发、重试或改已激活排程（草稿保存排程允许） |
| `isError`: "read-only token" | 用的是只读令牌，改不了状态；写入请另建可写令牌 |
| `isError`: "different arguments" | 同一个 `command_id` 被用于不同的参数；改用新的 id |
| `-32602 unknown argument: command_id` | 查询类工具不接受幂等键；只在变更类工具上使用 |
