# 内置 MCP 服务端参考（Model Context Protocol）

PHISHGUARD 内置基于 **Streamable HTTP（JSON-RPC 2.0）** 的 MCP 服务端，无需额外部署胶水进程，即可让 Claude Desktop / Claude Code / Cursor / Codex / Antigravity 或自研 Agent 平台安全地编排与复盘演练。

---

## 1. 端点、协议版本与鉴权

- **端点地址**：`POST http(s)://<host>:<port><admin_path>/mcp`（仅支持 `POST`；未启用时返回 `404`；跨域 `Origin` 请求头返回 `403`）。
- **查询参数**：
  - `?mode=compact`（**强烈推荐**）：将 `tools/list` 精简为 2 个发现/调用元工具 + 最多 4 个高频组合入口，大幅节省上下文 Token；
  - `?groups=overview,campaigns`：按逗号分隔仅暴露所选工具组（与服务端已勾选分组取交集，**只能收窄、不可越权放大**）。
- **鉴权方式**：请求头 `Authorization: Bearer <token>`（256-bit 随机令牌，数据库仅保存 SHA-256 哈希）。
  - **只读令牌（`read_only: true`）**：隐藏并拒绝全部写操作工具；
  - **读写令牌（`read_only: false`）**：可使用已开放工具组中的读写工具，但仍受发信门控与删除二次确认约束。
- **协商协议版本**：支持 `2025-06-18`（推荐）、`2025-03-26`、`2024-11-05`。
- **控制台管理路径**：**系统设置 → AI 与 MCP → MCP 代理服务**（配置接口为 `GET/PUT /api/settings/mcp`、`GET /api/mcp/groups`、`GET /api/mcp/stats`、`POST /api/mcp/stats/reset`、`GET/POST /api/mcp/tokens`、`DELETE /api/mcp/tokens/{id}`）。

### 客户端配置示例（Compact 模式）

```json
{
  "mcpServers": {
    "phishguard": {
      "url": "http://127.0.0.1:8080/manage-xxxxxxxx/mcp?mode=compact",
      "headers": {
        "Authorization": "Bearer YOUR_MCP_TOKEN"
      }
    }
  }
}
```

---

## 2. 协议能力面

| JSON-RPC 方法 | 说明 |
| :--- | :--- |
| `initialize` | 协议版本握手与服务端能力声明 |
| `ping` | 轻量连通性探测 |
| `tools/list` | 列出当前令牌与分组权限下的可见工具（支持 `?mode=compact`） |
| `tools/call` | 执行工具调用；支持在参数顶层直接扁平传参或嵌套在 `body` 内 |
| `resources/list` / `resources/read` | 读取 4 份内置权威 Markdown 指南资源 |
| `prompts/list` / `prompts/get` | 获取 3 套标准化演练工作流提示词模板 |

### 内置资源（`resources/list`，4 份）

| URI | 用途 |
| :--- | :--- |
| `phishguard://guides/drill-sop` | 演练筹备与安全操作规范（SOP） |
| `phishguard://guides/template-variables` | 邮件模板变量白名单与使用规则 |
| `phishguard://guides/scenario-schema` | 多页场景页面类型、触发器与动作 Schema 指南 |
| `phishguard://guides/builder` | 载荷构建台资源契约与工作流 |

### 内置提示词（`prompts/list`，3 套）

| 名称 | 参数 | 用途 |
| :--- | :--- | :--- |
| `prepare_phishing_drill` | `theme`（必填）, `audience`, `channel` | 按主题筹备一套完整演练草稿 |
| `analyze_campaign_results` | `campaign_id`（必填） | 复盘演练漏斗、部门风险并输出宣教建议 |
| `troubleshoot_delivery` | `campaign_id` | 排查发信失败、熔断与预检阻塞项 |

---

## 3. Compact 精简发现模式（`?mode=compact`）

启用 `?mode=compact` 后，`tools/list` 仅直接返回以下最多 **6 个工具**：

| 工具 | 性质 | 说明 |
| :--- | :--- | :--- |
| `mcp_search_tools` | 只读元工具 | 支持中英文关键词与同义词相关性检索工具（`query` / `group` / `read_only` / `include_schema` / `limit` 默认 15 最大 40；命中 ≤ 5 项时自动内联 `inputSchema`） |
| `mcp_invoke_tool` | 委托执行 | 调用任意已授权工具，完整继承权限、发信门控、`confirm: true` 与 `command_id` 幂等保护 |
| `drill_overview` | 置顶组合（只读） | 一次拉取平台就绪度、运行态、MCP 设置、资产摘要与近期演练 |
| `campaign_summary` | 置顶组合（只读） | 一次拉取演练配置、预检（草稿/运行中）、漏斗与作业列表 |
| `campaign_debrief` | 置顶组合（只读） | 一次拉取结构化 JSON 报告与自动脱敏的表单提交明细 |
| `audience_prepare_roster` | 置顶组合（写） | 仅读写令牌可见；一次完成人员入库/建组织树/加入演练名单 |

---

## 4. 工具组与全部注册工具（8 工具组 / 123 工具）

> 标记说明：`[写]` 为变更类工具（只读令牌不可见）；`[确认]` 须显式传 `confirm: true`；`[发信]` 受 `allow_sending` 门控（带 `*` 表示部分参数组合受门控）。

| 工具组 | 数量（读/写） | 包含工具 |
| :--- | :---: | :--- |
| **`overview`** | 6（6/0） | `drill_overview`, `global_search`, `ops_status`, `dashboard_timeseries`, `audit_logs_list`, `drop_events_list` |
| **`audience`** | 15（8/7） | `audience_prepare_roster`[写], `org_units_list`, `org_units_create`[写], `org_units_update`[写], `org_units_delete`[写][确认], `org_unit_risk_trend`, `persons_list`, `persons_get`, `persons_create`[写], `persons_update`[写], `persons_import`[写], `persons_risk`, `persons_submissions`, `rosters_list`, `roster_members_list` |
| **`content`** | 31（13/18） | `kits_list`, `kits_get`, `kits_create`[写], `kits_instantiate`[写], `templates_list`, `templates_get`, `templates_create`[写], `templates_update`[写], `templates_clone`[写], `templates_delete`[写][确认], `templates_spam_check`, `attachments_list`, `scenarios_list`, `scenarios_get`, `scenarios_blueprints`, `scenarios_create_from_blueprint`[写], `scenarios_create`[写], `scenarios_update`[写], `scenarios_delete`[写][确认], `scenarios_import`[写], `scenarios_validate`, `scenarios_sandbox_render`, `scenarios_publish`[写], `scenario_pages_create`[写], `scenario_page_get`, `scenario_page_update`[写], `scenario_page_delete`[写][确认], `scenario_transitions_list`, `scenario_transitions_create`[写], `scenario_transition_update`[写], `scenario_transition_delete`[写][确认] |
| **`sites`** | 12（7/5） | `sites_list`, `sites_get`, `sites_create`[写], `sites_update`[写], `sites_delete`[写][确认], `sites_start`[写], `sites_stop`[写], `check_port`, `sites_routes`, `sites_simulate`, `sites_probe_url`, `sites_callbacks_list` |
| **`smtp`** | 7（5/2） | `smtp_accounts_list`, `smtp_accounts_get`, `smtp_accounts_test`[写][发信*], `smtp_accounts_dns_check`, `smtp_pools_list`, `smtp_pools_get`, `smtp_pools_test`[写][发信*] |
| **`campaigns`** | 28（13/15） | `campaigns_list`, `campaigns_get`, `campaign_summary`, `campaign_debrief`, `campaigns_create`[写][发信*], `campaigns_update`[写][发信*], `campaigns_clone`[写], `campaigns_delete`[写][确认], `campaigns_precheck`, `campaigns_start`[写][发信], `campaigns_test_send`[写][发信], `campaigns_pause`[写], `campaigns_complete`[写][确认], `campaigns_cancel`[写][确认], `campaigns_resend`[写][发信], `campaigns_retry_failed`[写][发信], `campaigns_targets_list`, `campaigns_targets_add`[写][发信*], `campaigns_targets_batch_remove`[写][确认], `campaigns_links_list`, `campaigns_links_generate`[写], `campaigns_links_revoke`[写][确认], `campaigns_jobs`, `campaigns_stats`, `campaigns_org_unit_stats`, `campaigns_form_submissions`, `campaigns_logs`, `campaigns_compare` |
| **`beacon`** | 11（5/6） | `beacon_listeners_list`, `beacon_listeners_create`[写], `beacon_listeners_update`[写], `beacon_listeners_delete`[写][确认], `beacon_listeners_start`[写], `beacon_listeners_stop`[写], `beacon_hosts_list`, `beacon_hosts_get`, `beacon_runs_list`, `beacon_runs_get`, `beacon_payload_revoke`[写][确认] |
| **`builder`** | 13（6/7） | `builder_profiles_list`, `builder_profiles_get`, `builder_profiles_create`[写], `builder_profiles_update`[写], `builder_profiles_delete`[写][确认], `builder_recipes_list`, `builder_recipe_get`, `builder_recipe_create`[写], `builder_recipe_update`[写], `builder_recipe_delete`[写][确认], `builder_toolchain`, `builder_check`, `builder_build`[写][确认] |

> **刻意排除在 MCP 之外的高危能力**：创建/修改 SMTP 账号密码、修改系统设置（如封禁名单/防护规则/Webhook/可信代理/自更新/MCP 开关）、管理后台登录账户与令牌——这些操作须由管理员在控制台亲自执行。

---

## 5. 安全硬约束、限流与幂等

- **发信门控（`allow_sending`，默认 `false`）**：关闭时拒绝 `campaigns_start`、`campaigns_test_send`、`campaigns_resend`、`campaigns_retry_failed`；拒绝未设 `validate_only: true` 的 `smtp_accounts_test` / `smtp_pools_test`；拒绝 `campaigns_create` 直接设 `status: "scheduled"|"running"`；拒绝在非 `draft` 活动上调用 `campaigns_targets_add` 或修改状态/排程/批次字段。
- **删除与高危二次确认**：所有标有 `[确认]` 的工具必须显式传 `confirm: true`。
- **敏感字段自动脱敏**：`campaigns_form_submissions`、`persons_submissions`、`campaign_debrief` 与 `sites_callbacks_list` 自动在服务端出口遮蔽密码/令牌/口令类敏感值。
- **限流与并发隔离**：单令牌 `120 req/min`、单 IP `300 req/min`；最大并发调用 `16`，慢工具（如 `builder_build`）独立并发槽位上限 `6`，单次调用超时 `15m`；文本响应上限 `2 MiB`，二进制上限 `256 KiB`。
- **全量写操作幂等**：任意写工具均支持 `command_id`（按令牌隔离，15 分钟 TTL、最多缓存 512 项、重放体上限 `128 KiB`）；同 `command_id` 不同参数将被拒答。
- **实时审计与统计**：所有 MCP 调用均写入操作审计日志（记录操作令牌与参数摘要），调用统计可在控制台 **系统设置 → AI 与 MCP → MCP 代理服务** 实时查看与重置（HTTP 接口 `GET /api/mcp/stats`、`POST /api/mcp/stats/reset`）。

---

## 6. 控制台内置全局 AI Copilot 策略

控制台右侧停靠的全局 AI 助手（`Ctrl/Cmd+I`）在「顾问对话」中复用同一套 MCP 调度内核，但强制实行 **41 工具三层 fail-closed 策略**（不依赖外部 MCP 端点开关，且 `allow_sending` 永久锁定为 `false`，单次工具输出截断上限 `16 KiB`，超时 `90s`）：

| 层级 | 工具数 | 策略与涵盖范围 |
| :--- | :---: | :--- |
| **Tier 1 自动执行（只读）** | 24 | `drill_overview`、`global_search`、演练/预检/漏斗/部门统计、模板/套件/场景/站点/发信/组织/人员/名单只读查询 |
| **Tier 2 人工审批（写操作）** | 17 | 创建/更新/克隆邮件模板、实例化/创建模板套件、创建/更新/克隆演练草稿与向草稿添加目标、创建/导入场景、创建/更新站点、创建组织/人员与 `audience_prepare_roster`（动态拦截将活动改为非草稿或修改排程） |
| **Tier 3 永久禁止** | 其余全部 | 一切删除类、发信/启动/测试发信类、站点启停、SMTP 测试以及全部 `beacon` / `builder` 执行类工具 |
