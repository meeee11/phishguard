# PHISHGUARD MCP 工具全景、协议契约与边界说明

> 适用版本：`v2.19.0`（当前内置注册表共 **19 个工具组 / 277 个工具**；支持 MCP `2025-06-18` / `2025-03-26` / `2024-11-05`、`?mode=compact` 精简发现模式（控制台默认推荐）、`?groups=...` 分组收窄以及内置 Resources / Prompts；具体暴露范围以实例 `tools/list` 实际返回为准）。

---

## 一、MCP 协议与服务端约束

1. **传输与鉴权**：Streamable HTTP JSON-RPC 2.0（`POST /<adminPath>/mcp`，`Authorization: Bearer <token>`）；默认推荐 `{adminPath}/mcp?mode=compact`（仅暴露最多 6 个高频入口：`mcp_search_tools`、`mcp_invoke_tool`、`drill_overview`、`campaign_summary`、`campaign_debrief` 以及读写令牌可见的 `audience_prepare_roster`，支持中英文同义词排序检索与 ≤5 命中自动带 Schema，节省约 97% 上下文 Token）与 `?groups=dashboard,campaigns,ops` 客户端收窄分组；携带 `Origin` 头时强制同源校验。
2. **令牌权限分级**：
   - **只读令牌（`read_only: true`）**：`tools/list` 仅暴露只读工具，调用任何变更类工具都会被服务端拒绝；在 `mcp_search_tools` 中命中隐藏写工具时会返回 `hidden_mutating` 提示。
   - **读写令牌**：可创建/修改资产，但涉及真实发信的动作仍受控制台全局开关 `allow_sending` 门控。
3. **发信门控（`allow_sending`）**：
   - 默认关闭；关闭期间，以下操作会被直接拒绝：`campaigns_start`、`campaigns_test_send`、`campaigns_resend`、`campaigns_retry_failed`、发送真实测试邮件的 `smtp_accounts_test` / `smtp_pools_test`，以及在 `campaigns_update` 中修改**已排程（非草稿）活动**的 `scheduled_at` 或 `batch_schedule`。
   - **关闭期间仍安全放行的操作**：在 `draft` 草稿状态下通过 `campaigns_create` / `campaigns_update` 保存 `scheduled_at` 或 `batch_schedule`（保持 `status: "draft"`、不会自动上膛入队），以及 `smtp_accounts_test` / `smtp_pools_test` 传入 `validate_only: true`（仅做 TCP/TLS/EHLO/AUTH 握手探活，不发真实邮件）。
   - `settings_mcp`、`settings_llm_get` 与 `settings_connectivity_get` 仅支持读取，不支持通过 MCP 修改（宿主机安全策略、ACME、反代信任段、共享虚拟主机端口与 MinGW 路径均仅限控制台修改）。
4. **限流与体积上限**：
   - 单令牌限速 **120 次/分钟**（超限返回 429）。
   - 单次工具响应上限：文本/JSON/CSV 最大 **2 MiB**，二进制（base64 前）最大 **256 KiB**；超大 PDF / EXE / 归档 ZIP 请引导用户在 Web 控制台下载。
   - 单次工具调用最长允许 **15 分钟**（适配 EXE 编译与冷存储归档）。
5. **分页上限（极易踩坑）**：
   - 所有分页列表接口（`page` 从 `1` 开始）的 `page_size` **最大为 `100`**。
   - 切勿一次传 `page_size: 500` 以为拿到全量；必须根据返回的 `total` 循环递增 `page` 直到取完。
6. **幂等键（`command_id`）**：
   - 所有变更类工具均支持可选参数 `command_id`（字符串）。
   - 同一逻辑动作在网络超时重试时传入相同 `command_id`，服务端直接重放首次结果，不会重复创建演练/模板/人员。
   - 切勿把同一个 `command_id` 用于不同参数的新操作（会直接被拒绝）。
7. **破坏性二次确认（`confirm: true`）**：
   - 标注 `destructiveHint: true` 的工具必须显式传 `confirm: true`，否则服务端拒绝执行。
8. **局部更新（PUT）与参数自修复**：
   - 演练/站点/模板/人员/场景页与流转（`scenario_page_update`、`scenario_transition_update`）等 `*_update` 工具：省略字段 = 保持原值；传 `""` = 清空该字段；**显式传 `null` 会触发 422 校验错误**。
   - 结构化请求体工具同时接受标准 `{"body": {...}}` 与顶层扁平字段；若传错键名或漏必填项，服务端 `-32602` 报错会自动附带允许的参数清单与扁平字段列表，便于 1 轮修正。
9. **乐观锁冲突（`expected_revision`）**：
   - `campaigns_update` / `templates_update` / `smtp_accounts_update` 等传入上次读取的 `updated_at`（UTC 毫秒整数），载荷构建器的 Profile / Recipe 更新传入整数 `revision`；若期间被他人修改，服务端返回 `409`，应重新读取最新快照后合并再写。
10. **错误解析与内置规范资源**：
    - 失败响应遵循 RFC 9457 Problem Details，优先判断 `key`（稳定错误码）和 `fields`（字段级校验错误映射），不要依赖中英文错误文案做字符串匹配。
    - 可随时通过 `resources/read` 读取 `phishguard://guides/drill-sop`、`phishguard://guides/template-variables`、`phishguard://guides/scenario-schema`、`phishguard://guides/builder`。

---

## 二、全量 MCP 工具速查表（8 个工具组 / 124 个工具）

| 分组 | 读工具 | 写工具 | 破坏性工具（需 `confirm: true`） |
| :--- | :--- | :--- | :--- |
| **`overview`（概览与审计 · 6）** | `drill_overview`, `global_search`, `ops_status`, `dashboard_timeseries`, `audit_logs_list`, `drop_events_list` | — | — |
| **`audience`（组织与受众 · 16）** | `org_units_list`, `org_unit_risk_trend`, `persons_list`, `persons_get`, `persons_risk`, `persons_submissions`, `rosters_list`, `roster_versions_list`, `roster_version_get` | `audience_prepare_roster`, `org_units_create`, `org_units_update`, `persons_create`, `persons_update`, `persons_import` | `org_units_delete` |
| **`content`（模板与场景 · 31）** | `kits_list`, `kits_get`, `templates_list`, `templates_get`, `templates_spam_check`, `attachments_list`, `scenarios_list`, `scenarios_get`, `scenarios_blueprints`, `scenarios_validate`, `scenarios_sandbox_render`, `scenario_page_get`, `scenario_transitions_list` | `kits_create`, `kits_instantiate`, `templates_create`, `templates_update`, `templates_clone`, `scenarios_create_from_blueprint`, `scenarios_create`, `scenarios_update`, `scenarios_import`, `scenarios_publish`, `scenario_pages_create`, `scenario_page_update`, `scenario_transitions_create`, `scenario_transition_update` | `templates_delete`, `scenarios_delete`, `scenario_page_delete`, `scenario_transition_delete` |
| **`sites`（站点托管 · 12）** | `sites_list`, `sites_get`, `check_port`, `sites_routes`, `sites_simulate`, `sites_probe_url`, `sites_callbacks_list` | `sites_create`, `sites_update`, `sites_start`, `sites_stop` | `sites_delete` |
| **`smtp`（发信与探活 · 7）** | `smtp_accounts_list`, `smtp_accounts_get`, `smtp_accounts_dns_check`, `smtp_pools_list`, `smtp_pools_get` | `smtp_accounts_test`*, `smtp_pools_test`* | — |
| **`campaigns`（演练活动 · 28）** | `campaigns_list`, `campaigns_get`, `campaign_summary`, `campaign_debrief`, `campaigns_precheck`, `campaigns_targets_list`, `campaigns_links_list`, `campaigns_jobs`, `campaigns_stats`, `campaigns_org_unit_stats`, `campaigns_form_submissions`, `campaigns_logs`, `campaigns_compare` | `campaigns_create`, `campaigns_update`, `campaigns_clone`, `campaigns_start`*, `campaigns_test_send`*, `campaigns_pause`, `campaigns_resend`*, `campaigns_retry_failed`*, `campaigns_targets_add`, `campaigns_links_generate` | `campaigns_delete`, `campaigns_complete`, `campaigns_cancel`, `campaigns_targets_batch_remove`, `campaigns_links_revoke` |
| **`beacon`（反连遥测 · 11）** | `beacon_listeners_list`, `beacon_hosts_list`, `beacon_hosts_get`, `beacon_runs_list`, `beacon_runs_get` | `beacon_listeners_create`, `beacon_listeners_update`, `beacon_listeners_start`, `beacon_listeners_stop` | `beacon_listeners_delete`, `beacon_payload_revoke` |
| **`builder`（载荷构建 · 13）** | `builder_profiles_list`, `builder_profiles_get`, `builder_recipes_list`, `builder_recipe_get`, `builder_toolchain`, `builder_check` | `builder_profiles_create`, `builder_profiles_update`, `builder_recipe_create`, `builder_recipe_update` | `builder_profiles_delete`, `builder_recipe_delete`, `builder_build` |

> 注：带 `*` 的工具受 `allow_sending` 全局开关限制（其中 `smtp_accounts_test` / `smtp_pools_test` 在传 `validate_only: true` 时免受限制）；`builder_profiles_*` 通过 `kind` 参数统一操作 `behavior` / `transport` / `packaging` 三类配置。

---

## 三、刻意不走 MCP 的操作（需引导用户到 Web 控制台完成）

以下涉及二进制上传、大文件导出或凭据/宿主基础设施权限的操作**没有对应 MCP 工具**，遇到时应直接告知用户在控制台操作：
1. **上传附件文件、CSV 人员文件、站点静态资源与 Favicon**（人员导入请改用 `audience_prepare_roster` 或 `persons_import` 传 JSON 行）
2. **下载 EXE/ZIP 载荷二进制、PDF/Word/HTML 报告、演练冷归档 ZIP 包或大型附件**（AI 复盘请用 `campaign_debrief`）
3. **新增/修改/删除 SMTP 账号凭据与发信池、上传 TLS 私钥证书、配置 Cloudflare Tunnel Token、管理 LLM 端点与信标 ECDH 密钥环**
4. **全部系统设置**（MCP 开关与令牌、通知/Webhook、数据留存、UA 过滤、GeoIP、Access Guard、私网策略、ACME、反代信任 IP、共享虚拟主机端口、MinGW 路径与 SQLite 维护）
