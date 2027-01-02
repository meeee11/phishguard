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
   - 演练/站点/模板/SMTP/人员/场景页与流转（`scenario_page_update`、`scenario_transition_update`）等 `*_update` 工具：省略字段 = 保持原值；传 `""` = 清空该字段；**显式传 `null` 会触发 422 校验错误**。
   - 结构化请求体工具同时接受标准 `{"body": {...}}` 与顶层扁平字段；若传错键名或漏必填项，服务端 `-32602` 报错会自动附带允许的参数清单与扁平字段列表，便于 1 轮修正。
   - 系统设置 `settings_*_set`（PUT）与 `smtp_pools_update` 为**全量覆盖**语义：修改前必须先调用对应的 `*_get` 读取原对象，修改目标键后整包写回。
9. **乐观锁冲突（`expected_revision`）**：
   - `campaigns_update` / `templates_update` / `smtp_accounts_update` 等传入上次读取的 `updated_at`（UTC 毫秒整数），载荷构建器 v4 的 Profile / Recipe 更新传入整数 `revision`；若期间被他人修改，服务端返回 `409`，应重新读取最新快照后合并再写。
10. **错误解析与内置规范资源**：
    - 失败响应遵循 RFC 9457 Problem Details，优先判断 `key`（稳定错误码）和 `fields`（字段级校验错误映射），不要依赖中英文错误文案做字符串匹配。
    - 可随时通过 `resources/read` 读取 `phishguard://guides/drill-sop`、`phishguard://guides/template-variables`、`phishguard://guides/scenario-schema`、`phishguard://guides/builder-v4`。

---

## 二、常用 MCP 工具速查表（按领域分组）

| 分组 | 常用读工具 | 常用写工具 | 破坏性工具（需 `confirm: true`） |
| :--- | :--- | :--- | :--- |
| **概览与运维** | `drill_overview`, `dashboard_summary`, `dashboard_readiness`, `dashboard_timeseries`, `global_search`, `ops_health_detail`, `ops_status`, `check_port` | — | — |
| **组织与受众** | `org_units_list`, `org_units_get`, `org_unit_members`, `org_unit_risk_trend`, `persons_list`, `persons_get`, `persons_resolve_addresses`, `persons_risk`, `persons_submissions`, `rosters_list`, `roster_versions_list`, `roster_version_get`, `roster_version_diff` | `audience_prepare_roster`, `org_units_create`, `org_units_update`, `org_units_move`, `persons_create`, `persons_update`, `persons_import`, `persons_memberships_assign`, `rosters_create`, `roster_versions_create`, `roster_version_members_add`, `roster_version_publish` | `org_units_delete`, `persons_delete`, `rosters_delete`, `roster_version_delete` |
| **场景编排** | `scenarios_list`, `scenarios_get`, `scenarios_blueprints`, `scenarios_publish_status`, `scenarios_validate`, `scenarios_sandbox_render`, `scenarios_flow_graph`, `scenarios_export`, `scenario_page_get`, `scenario_transitions_list`, `kits_page_presets`, `flow_funnel`, `flow_branches`, `flow_journey`, `flow_status` | `scenarios_create`, `scenarios_ai_generate`, `scenarios_create_from_blueprint`, `scenarios_update`, `scenarios_publish`, `scenarios_duplicate`, `scenarios_import`, `scenario_pages_create`, `scenario_page_update`, `scenario_transitions_create`, `scenario_transition_update` | `scenarios_delete`, `scenario_page_delete`, `scenario_transition_delete` |
| **落地站点** | `sites_list`, `sites_get`, `sites_network_interfaces`, `sites_routes`, `sites_simulate`, `sites_timeline`, `sites_callbacks_list`, `sites_certificate_list`, `sites_probe_url`, `sites_tunnel_status` | `sites_create`, `sites_update`, `sites_start`, `sites_stop`, `sites_preview_link`, `sites_tunnel_start`, `sites_tunnel_stop`, `sites_tunnel_preview_link`, `sites_certificate_set` | `sites_delete`, `sites_callback_delete`, `sites_callbacks_clear`, `sites_certificate_delete` |
| **邮件模板与附件** | `templates_list`, `templates_get`, `templates_export`, `templates_spam_check`, `kits_list`, `kits_get`, `kits_export`, `attachments_list`, `attachments_get` | `templates_create`, `templates_update`, `templates_clone`, `templates_import`, `kits_create`, `kits_update`, `kits_clone`, `kits_instantiate`, `kits_import` | `templates_delete`, `kits_delete`, `attachments_delete` |
| **SMTP 与发信池** | `smtp_accounts_list`, `smtp_accounts_get`, `smtp_accounts_dns_check`, `smtp_pools_list`, `smtp_pools_get` | `smtp_accounts_create`, `smtp_accounts_update`, `smtp_accounts_set_default`, `smtp_accounts_clear_default`, `smtp_accounts_test`*, `smtp_pools_create`, `smtp_pools_update`, `smtp_pools_test`* | `smtp_accounts_delete`, `smtp_pools_delete` |
| **演练活动** | `campaign_summary`, `campaign_debrief`, `campaigns_report_json`, `campaigns_list`, `campaigns_get`, `campaigns_precheck`, `campaigns_deletion_impact`, `campaigns_jobs`, `campaigns_job_targets`, `campaigns_funnel`, `campaigns_link_stats`, `campaigns_war_room`, `campaigns_compare`, `campaigns_stats`, `campaigns_org_unit_stats`, `campaigns_form_submissions`, `campaigns_targets_list`, `campaigns_target_events`, `campaigns_logs`, `campaigns_links_list`, `campaigns_attachment_status` | `campaigns_create`, `campaigns_update`, `campaigns_clone`, `campaigns_test_send`*, `campaigns_targets_add`, `campaigns_links_generate`, `campaigns_start`*, `campaigns_pause`, `campaigns_complete`, `campaigns_cancel`, `campaigns_restore`, `campaigns_resend`*, `campaigns_retry_failed`* | `campaigns_delete`, `campaigns_archive`, `campaigns_target_remove`, `campaigns_targets_batch_remove`, `campaigns_links_revoke` |
| **载荷与回连** | `beacon_listeners_list`, `beacon_listeners_get`, `beacon_hosts_list`, `beacon_hosts_get`, `beacon_host_evidence`, `beacon_payload_evidence`, `beacon_runs_list`, `beacon_runs_get`, `beacon_observations_list`, `beacon_evidence_list`, `beacon_evidence_quota`, `builder_catalog`, `builder_schema_get`, `builder_toolchain`, `builder_defaults`, `builder_headers_list`, `builder_keyring_list`, `builder_behavior_profiles_list`, `builder_behavior_profile_get`, `builder_transport_profiles_list`, `builder_transport_profile_get`, `builder_packaging_profiles_list`, `builder_packaging_profile_get`, `builder_revisions_list`, `builder_revision_get`, `builder_revision_diff`, `builder_recipes_list`, `builder_recipe_get`, `builder_builds_list`, `builder_build_get`, `builder_payloads_list`, `builder_payload_get` | `beacon_listeners_create`, `beacon_listeners_update`, `beacon_listeners_start`, `beacon_listeners_stop`, `beacon_evidence_pin`, `builder_header_create`, `builder_header_update`, `builder_behavior_profile_create`, `builder_behavior_profile_update`, `builder_transport_profile_create`, `builder_transport_profile_update`, `builder_packaging_profile_create`, `builder_packaging_profile_update`, `builder_revision_restore`, `builder_recipe_create`, `builder_recipe_update`, `builder_check`, `builder_generate_source`, `builder_ai_draft` | `beacon_listeners_delete`, `beacon_payload_revoke`, `beacon_host_delete`, `beacon_host_merge`, `builder_header_delete`, `builder_keyring_rotate`, `builder_keyring_delete`, `builder_behavior_profile_delete`, `builder_transport_profile_delete`, `builder_packaging_profile_delete`, `builder_recipe_delete`, `builder_build` |
| **LLM 模型接口** | `llm_configs_list`, `llm_configs_get`, `llm_configs_probe`, `llm_models_probe` | `llm_configs_create`, `llm_configs_update`, `llm_generate` | `llm_configs_delete` |
| **治理与设置** | `settings_mcp`, `mcp_tool_stats`, `settings_geoip_status`, `settings_geoip_lookup`, `settings_llm_get`, `settings_connectivity_get`, `settings_notification_get`, `settings_webhooks_get`, `settings_retention_get`, `settings_ua_filters_get`, `settings_blocked_emails_get`, `settings_bounces_list`, `settings_access_guard_get`, `notifications_list`, `audit_logs_list`, `drop_events_list` | `settings_geoip_zones_set`, `settings_notification_set`, `settings_webhooks_set`, `settings_webhooks_test`, `settings_retention_set`, `settings_ua_filters_set`, `settings_blocked_emails_add`, `settings_bounces_add`, `settings_access_guard_set`, `settings_access_guard_ban_add`, `settings_access_guard_unban` | `settings_retention_run`, `settings_blocked_emails_remove`, `settings_bounces_remove`, `settings_access_guard_ban_remove` |

> 注：带 `*` 的工具受 `allow_sending` 全局开关限制（其中 `smtp_accounts_test` / `smtp_pools_test` 在传 `validate_only: true` 时免受限制）。

---

## 三、刻意不走 MCP 的操作（需引导用户到 Web 控制台完成）

MCP 仅传输纯 JSON，以下涉及二进制多段上传或宿主基础设施/安全根权限的操作**没有对应 MCP 工具**，遇到时应直接告知用户在控制台操作：
1. **上传附件文件**（`附件库 → 上传附件`）
2. **上传 CSV 文件导入人员**（MCP 请改用 `audience_prepare_roster` 或 `persons_import` 传 JSON 行）
3. **上传或维护落地站点静态资源与 Favicon**（如 Logo/Favicon 图片）
4. **EXE 载荷产物的二进制下载与图标/资源/签名附件上传**（MCP 支持配置管理、源码生成及 `builder_build` 触发构建并返回元数据，二进制产物需在 Web 控制台下载）
5. **开关 MCP 服务、调整暴露工具组、创建/吊销 MCP 令牌、开关「允许 MCP 触发发信」、修改私网放行策略（LLM/连通性）、ACME、反代信任 IP、共享虚拟主机端口、MinGW 路径与 SQLite VACUUM**（`系统设置`）
6. **下载超过 256 KiB 的归档 ZIP 包、PDF/Word/HTML 报告或大型附件**（AI 复盘请用 `campaign_debrief` 或 `campaigns_report_json`）
