# MCP 工具分组、契约与调用规范

PHISHGUARD 内置基于 **Streamable HTTP（JSON-RPC 2.0）** 的 MCP 服务端，提供 **8 个工具组 / 123 个工具**（63 读 / 60 写），以及 4 份内置文档资源与 3 套提示词，与 Web 控制台共享底层业务逻辑与校验规则。

---

## 一、连接方式、精简发现模式与鉴权

- **端点**：`POST <adminPath>/mcp`（默认关闭，需管理员在 **系统设置 → AI 与 MCP → MCP 代理服务** 启用）。
- **推荐查询参数**：
  - `?mode=compact`：精简模式，`tools/list` 仅直出最多 6 个高频入口——`mcp_search_tools`、`mcp_invoke_tool`、`drill_overview`、`campaign_summary`、`campaign_debrief` 以及（仅读写令牌可见）`audience_prepare_roster`；其他工具通过 `mcp_search_tools` 按中英文关键词/同义词检索并用 `mcp_invoke_tool` 执行。
  - `?groups=overview,campaigns,content`：客户端可进一步收窄分组（只能是服务端已启用分组的子集；合法分组名仅限下方 8 个分组）。
- **鉴权**：`Authorization: Bearer <token>`。只读令牌自动隐藏并拒绝全部写工具；读写令牌可调用写工具，但仍受发信门控与破坏性确认约束。
- **内置指南资源（`resources/list`）**：`phishguard://guides/drill-sop`、`phishguard://guides/template-variables`、`phishguard://guides/scenario-schema`、`phishguard://guides/builder`。
- **内置提示词（`prompts/list`）**：`prepare_phishing_drill`、`analyze_campaign_results`、`troubleshoot_delivery`。
- **运行配额**：单令牌 `120 req/min`、单 IP `300 req/min`；并发上限 16，慢工具（`builder_build`）并发上限 6，单次超时 15 分钟；文本响应上限 `2 MiB`，二进制上限 `256 KiB`。

---

## 二、全量 8 个工具组与 123 个工具一览

> 标记：`[写]` = 变更类；`[确认]` = 必传 `confirm: true`；`[发信]` = 受 `allow_sending` 门控（`*` 表示部分参数组合受控）。

### 1. `overview`（6：6 读 / 0 写）
- `drill_overview`（组合）、`global_search`、`ops_status`、`dashboard_timeseries`、`audit_logs_list`、`drop_events_list`

### 2. `audience`（15：8 读 / 7 写）
- `audience_prepare_roster`[写]（组合，返回 `roster_id`）
- `org_units_list`、`org_units_create`[写]、`org_units_update`[写]、`org_units_delete`[写][确认]、`org_unit_risk_trend`
- `persons_list`、`persons_get`、`persons_create`[写]、`persons_update`[写]、`persons_import`[写]、`persons_risk`、`persons_submissions`（自动脱敏）
- `rosters_list`、`roster_members_list`

### 3. `content`（31：13 读 / 18 写）
- 模板中心：`kits_list`、`kits_get`、`kits_create`[写]、`kits_instantiate`[写]
- 邮件模板：`templates_list`、`templates_get`、`templates_create`[写]、`templates_update`[写]、`templates_clone`[写]、`templates_delete`[写][确认]、`templates_spam_check`
- 附件只读：`attachments_list`
- 场景容器：`scenarios_list`、`scenarios_get`、`scenarios_blueprints`、`scenarios_create_from_blueprint`[写]、`scenarios_create`[写]、`scenarios_update`[写]、`scenarios_delete`[写][确认]、`scenarios_import`[写]、`scenarios_validate`、`scenarios_sandbox_render`、`scenarios_publish`[写]
- 场景页与流转：`scenario_pages_create`[写]、`scenario_page_get`、`scenario_page_update`[写]、`scenario_page_delete`[写][确认]、`scenario_transitions_list`、`scenario_transitions_create`[写]、`scenario_transition_update`[写]、`scenario_transition_delete`[写][确认]

### 4. `sites`（12：7 读 / 5 写）
- `sites_list`、`sites_get`、`sites_create`[写]、`sites_update`[写]、`sites_delete`[写][确认]、`sites_start`[写]、`sites_stop`[写]
- `check_port`、`sites_routes`、`sites_simulate`、`sites_probe_url`、`sites_callbacks_list`（自动脱敏）

### 5. `smtp`（7：5 读 / 2 写）
- `smtp_accounts_list`、`smtp_accounts_get`、`smtp_accounts_test`[写][发信*]（`validate_only: true` 无损探活不受发信门控限制）、`smtp_accounts_dns_check`
- `smtp_pools_list`、`smtp_pools_get`、`smtp_pools_test`[写][发信*]（`validate_only: true` 放行）

### 6. `campaigns`（28：13 读 / 15 写）
- 概览与复盘：`campaigns_list`、`campaigns_get`、`campaign_summary`（组合）、`campaign_debrief`（组合，自动脱敏）
- 生命周期：`campaigns_create`[写][发信*]、`campaigns_update`[写][发信*]、`campaigns_clone`[写]、`campaigns_delete`[写][确认]、`campaigns_precheck`、`campaigns_start`[写][发信]、`campaigns_test_send`[写][发信]、`campaigns_pause`[写]、`campaigns_complete`[写][确认]、`campaigns_cancel`[写][确认]、`campaigns_resend`[写][发信]、`campaigns_retry_failed`[写][发信]
- 目标与分发：`campaigns_targets_list`、`campaigns_targets_add`[写][发信*]、`campaigns_targets_batch_remove`[写][确认]、`campaigns_links_list`、`campaigns_links_generate`[写]、`campaigns_links_revoke`[写][确认]
- 作业、统计与对比：`campaigns_jobs`、`campaigns_stats`、`campaigns_org_unit_stats`、`campaigns_form_submissions`（自动脱敏）、`campaigns_logs`、`campaigns_compare`

### 7. `beacon`（11：5 读 / 6 写）
- 监听器：`beacon_listeners_list`、`beacon_listeners_create`[写]、`beacon_listeners_update`[写]、`beacon_listeners_delete`[写][确认]、`beacon_listeners_start`[写]、`beacon_listeners_stop`[写]
- 主机、回调与吊销：`beacon_hosts_list`、`beacon_hosts_get`、`beacon_runs_list`、`beacon_runs_get`、`beacon_payload_revoke`[写][确认]

### 8. `builder`（13：6 读 / 7 写）
- Profile：`builder_profiles_list`、`builder_profiles_get`、`builder_profiles_create`[写]、`builder_profiles_update`[写]、`builder_profiles_delete`[写][确认]（通过 `kind: "behavior" | "transport" | "packaging"` 区分）
- Recipe：`builder_recipes_list`、`builder_recipe_get`、`builder_recipe_create`[写]、`builder_recipe_update`[写]、`builder_recipe_delete`[写][确认]
- 编译与构建：`builder_toolchain`、`builder_check`、`builder_build`[写][确认]（仅返回构建元数据，不直接内联大二进制）

---

## 三、通用参数、幂等与错误契约

1. **扁平与嵌套参数兼容**：支持直接把字段写在 `arguments` 顶层，或包在 `body` 对象内；不可同时传入大小写冲突的重复键。
2. **分页上限**：`page` 从 `1` 开始，`page_size` 最大 `100`；始终检查 `page * page_size < total`。
3. **乐观锁（`expected_revision`）**：演练、模板等使用对象的 `updated_at`（UTC 毫秒）；Builder Profile/Recipe 使用整数 `revision`；冲突时返回 `409 Conflict`。
4. **全量写操作幂等（`command_id`）**：任意写工具传唯一 `command_id`（15 分钟 TTL，按令牌隔离）；同键不同参数将被拒答。
5. **常见错误键处理**：
   - `404`（HTTP）：MCP 未启用或管理路径有误；
   - `401` / `403`：令牌无效/撤销，或携带了跨源 `Origin`；
   - `422`：查看 RFC 9457 响应体中的 `key` 与 `errors` 修正字段；
   - `disabled by the operator`：发信门控 `allow_sending` 未开启，停下由管理员确认。

---

## 四、明确留在 Web 控制台的能力边界（MCP 不暴露）

以下操作请直接引导管理员在 Web 控制台完成：
- **系统设置**：封禁名单（封禁 IP / 封禁邮箱）、防护规则（限流与 UA 过滤）、通知与 Webhook（按渠道事件订阅）、数据保留与热备、可信代理、GeoIP、ACME/MinGW、系统自更新（`.pgupdate`）、大模型与 MCP 开关/令牌/统计；
- **敏感凭据与大文件**：创建或修改 SMTP 账号密码/DKIM 私钥、上传 TLS 证书或 Cloudflare Tunnel Token、上传二进制附件或站点静态资源、CSV 人员导入、演练冷归档下载与载荷密钥环轮换。
