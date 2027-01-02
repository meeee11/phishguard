# 外部 AI 代理从零筹备演练剧本（MCP Playbook）

本文档面向通过内置 MCP 服务操作 PHISHGUARD 的外部大模型与自动化代理，提供从空白实例到「可发起授权演练并完成复盘」的标准 **7 步可执行剧本**。

> 所有工具名、字段与门控规则以当前实例 `tools/list`（及 [mcp.md](mcp.md)）为准；建议连接 `{adminPath}/mcp?mode=compact` 以降低上下文消耗，通过 `mcp_search_tools` 与 `mcp_invoke_tool` 按需调取非置顶工具。

---

## 前置条件与安全边界

- 管理员已在控制台 **系统设置 → AI 与 MCP → MCP 代理服务** 启用 MCP、勾选所需工具组（常规演练需 `overview`、`audience`、`content`、`sites`、`smtp`、`campaigns`），并签发 **读写令牌**。
- **关于发信门控（`allow_sending`）**：默认关闭。关闭时步骤 1–6 可完整筹备并预检草稿，以下操作会被服务端拒绝：
  - `campaigns_start`、`campaigns_test_send`、`campaigns_resend`、`campaigns_retry_failed`；
  - `smtp_accounts_test` / `smtp_pools_test` 未传 `validate_only: true` 的真实发信测试；
  - `campaigns_create` 传入 `status: "scheduled" | "running"`；
  - `campaigns_update` 将活动置为 `scheduled` / `running`，或在非 `draft` 活动上修改 `scheduled_at` / `batch_schedule` / `send_batch_size` / `send_interval_seconds`；
  - `campaigns_targets_add` 向非 `draft` 活动追加目标。
- **幂等键**：任意写工具均可传 `command_id`（按令牌维度 15 分钟有效），重试必须复用同一 `command_id` 与相同参数。

---

## 步骤 1：握手并盘点实例现状

先调用 `initialize`，随后执行 1 次聚合查询 `drill_overview`（返回 `readiness`、运行态、MCP 开关、现有资产摘要与近期演练）：

```json
{"name": "drill_overview", "arguments": {}}
```

**核验点**：
- 检查返回中的 `readiness` 与 `smtp_accounts` / `smtp_pools`：MCP 刻意不提供创建或修改 SMTP 账号的工具（避免明文凭据流经模型上下文），若尚无可用发件通道，请提示管理员先在控制台 **投递设施 → 发信配置** 创建 SMTP 账号或发送池。
- 若已有 SMTP 账号，可用只读验证核对配置与 DNS 解析：
  - `smtp_accounts_test` 传入 `{"id": "<smtp_id>", "validate_only": true}`（无需开启 `allow_sending`）；
  - `smtp_accounts_dns_check` 传入 `{"id": "<smtp_id>"}` 检查 MX / SPF / DMARC / DKIM 记录。

---

## 步骤 2：准备组织架构与演练名单（1 次组合调用）

使用组合工具 `audience_prepare_roster` 在一次调用中完成人员入库/更新、按 `org_path` 自动建立组织树，并组装为可复用的扁平化 **演练名单**（返回 `roster_id`）：

```json
{
  "name": "audience_prepare_roster",
  "arguments": {
    "command_id": "prep-roster-2027-q1",
    "roster_name": "2027-Q1 研发与财务抽测名单",
    "people": [
      {"display_name": "张明", "email": "zhang.ming@corp.example", "org_path": "星澜科技/研发部"},
      {"display_name": "李华", "email": "li.hua@corp.example", "org_path": "星澜科技/财务部"}
    ]
  }
}
```

**核验点**：
- 记录返回的 `roster_id`；
- 可随时用 `roster_members_list`（`{"id": "<roster_id>"}`）抽查名单成员与邮箱是否准确。

---

## 步骤 3：准备邮件模板与多页交互场景

### 方式 A：从模板中心一键实例化（最快）
1. 调用 `kits_list` 查看内置演练套件（`kind: "bundle"` 包含成对邮件与场景）；
2. 调用 `kits_instantiate` 传入 `kit_id` 生成独立可编辑的 `email_template_id` 与 `scenario_id`。

### 方式 B：从零编写模板与场景
1. **创建邮件模板**（`templates_create`）：
   - 可用核心变量：
     - 目标信息：`{{.DisplayName}}`、`{{.Email}}`、`{{.OrgName}}`、`{{.CampaignName}}`
     - 追踪链接：`{{.ClickURL}}`、命名入口格式 `{{.ClickURL:<格式名>}}`、带标签链接 `{{.ClickURL_<Label>}}`
     - 二维码：`{{.QRCode}}` / `{{.QRCodeURL}}`、带标签二维码 `{{.QRCode_<Label>}}` / `{{.QRCodeURL_<Label>}}`
     - 构建附件（当演练绑定载荷配方时）：`{{.AttachmentName}}`、`{{.AttachmentPassword}}`
   - **禁止手写 `{{.TrackingPixel}}`**：打开追踪像素由演练 `track_pixel` 开关在发送时自动注入（默认开启）。
   - 创建后调用 `templates_spam_check`（`{"id": "<template_id>"}`）检查反垃圾得分与链接完整性。
2. **创建并发布多页场景**：
   - 使用 `scenarios_blueprints` + `scenarios_create_from_blueprint`，或用 `scenarios_import` 原子导入完整多页 JSON（含页面与跳转规则）；
   - 调用 `scenarios_validate` 确认图结构无孤立页/循环引用；
   - 可用 `scenarios_sandbox_render` 在纯内存中干跑表单提交与页面跳转；
   - 调用 `scenarios_publish`（`{"id": "<scenario_id>"}`）发布不可变线上快照（未发布的草稿改动不会影响线上站点）。

---

## 步骤 4：创建并启动托管落地站点

1. 若采用独立端口模式，先调用 `check_port`（`{"port": 18080, "bind_addr": "0.0.0.0"}`）确认端口未被占用；
2. 调用 `sites_create` 绑定上一步的 `scenario_id`：
   - 独立端口模式：指定 `serving_mode: "port"`、`port`、`bind_addr`、`scheme` 与对受众可达的 `public_url`；
   - 共享域名模式：指定 `serving_mode: "domain"` 与站点域名（共享监听端口在控制台「系统设置 → 网络与工具链」管理）；
   - 可选在 `config.entry_link` 中自定义入口链接格式及 `session_mode`（`"url"` 或 `"cookie"`）；
3. 调用 `sites_start` 启动站点；
4. 验证可达性与路由策略：
   - 调用 `sites_routes` 核对编译后的有效路由表；
   - 调用 `sites_simulate` 对指定路径/来源 IP/UA 做无副作用访问仿真；
   - 调用 `sites_probe_url` 对站点 `public_url` 执行无副作用 `HEAD /<open_prefix>/probe` 探活。

---

## 步骤 5：创建演练草稿并执行发前预检

调用 `campaigns_create` 创建 `draft` 演练（绑定 `smtp_account_id` 或 `smtp_pool_id` 二选一、`email_template_id`、`site_service_id`、`roster_id`、`track_pixel: 1`、按合规需求设置 `redact_passwords: 0|1`）：

```json
{
  "name": "campaigns_create",
  "arguments": {
    "command_id": "create-camp-2027-q1",
    "name": "2027-Q1 统一身份密码到期演练",
    "status": "draft",
    "smtp_account_id": "<smtp_id>",
    "email_template_id": "<template_id>",
    "site_service_id": "<site_id>",
    "roster_id": "<roster_id>",
    "track_pixel": 1,
    "redact_passwords": 1,
    "send_batch_size": 20,
    "send_interval_seconds": 60
  }
}
```

**核验点**：
- 调用 `campaigns_targets_list` 确认入池目标人数与邮箱列表无误；
- 调用 `campaigns_precheck`（或 `campaign_summary`）核查是否 `ready: true` 且 `blockers: 0`；
- 如有阻塞项（例如站点未启动、模板无点击链接、SMTP 通道缺失），先修复并再次预检。

---

## 步骤 6：测试发信与正式启动（需授权与 `allow_sending` 开启）

> 若 `allow_sending` 关闭，到此为止所有筹备已就绪——向管理员汇报 `campaign_id`、目标人数与预检结果，由管理员在控制台审核后一键启动即可。

当且仅当管理员已显式授权并开启 `allow_sending`：
1. 可先调用 `campaigns_test_send` 向管理员自己的测试邮箱发一封预览邮件，核对收件排版与链接跳转；
2. 如需定时或分波次发信，先用 `campaigns_update`（带 `expected_revision`）设置 `scheduled_at` 或 `batch_schedule`（波次数组 `[{"scheduled_at":"...","batch_size":20}]`）；
3. 调用 `campaigns_start`（`{"id": "<campaign_id>"}`）启动或上膛排程；
4. 运行期可通过 `campaign_summary` 随时查看漏斗、作业状态与发信进度；如需中途暂停，调用 `campaigns_pause`；若有失败目标，排查原因后调用 `campaigns_retry_failed`。

---

## 步骤 7：复盘分析与收尾

1. 调用 `campaign_debrief`（`{"id": "<campaign_id>"}`）一次获取结构化 JSON 报告与自动脱敏的表单提交记录；
2. 结合 `campaigns_org_unit_stats` 查看各部门点击率/提交率排行，用 `campaigns_compare` 对比历次演练改进趋势；
3. 演练结束后，如需人工收口，调用 `campaigns_complete`（须带 `confirm: true`）；如需清理落地站点，调用 `sites_stop`。

---

## 失败处理原则

- **遇到 `409 Conflict`（乐观锁冲突）**：重新调用对应 `*_get` 拉取最新 `updated_at` / `revision`，合并修改后带新的 `expected_revision` 重试。
- **遇到 `422 Validation Error`**：读取响应中的 RFC 9457 `errors` / `key` 字段精准修正参数，切勿盲目重复相同请求。
- **遇到 `allow_sending` 拦截**：不要尝试绕过，直接暂停并提示管理员在控制台审批或手动启动。
