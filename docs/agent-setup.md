# 外部大模型自动配置剧本（Agent Setup · MCP）

面向 AI 客户端的可执行剧本：把一台全新实例配到"可以开始演练"。

先决条件（由**人**完成，模型不要尝试自己做）：

1. 管理台「系统设置 → MCP」启用端点；
2. 勾选本剧本用到的工具组（至少 `ops` `settings` `smtp` `org-units` `persons` `rosters` `scenarios` `sites` `templates` `campaigns` `dashboard`；要编载荷再加 `exetools`，要用 AI 写模板再加 `llm`）；
3. 创建一枚令牌，把明文交给客户端（探索/监控用只读令牌，需要写入时另建可写令牌）；
4. 决定是否开启「允许 AI 发送」：关闭时剧本只能准备草稿，`campaigns_start` 会被服务端拒绝；开启后剧本可执行到发送。

工具语义、错误契约与硬约束见 [mcp.md](mcp.md)（默认推荐使用精简发现模式 `{adminPath}/mcp?mode=compact` 节省约 97% Token，并可通过 `resources/list` 与 `prompts/list` 读取内置 SOP）；如需可直接装入 AI 客户端（Antigravity / Claude Code / Codex / Cursor 等）的标准化操作 Skill，见 [skills/phishguard-mcp-ops/SKILL.md](../skills/phishguard-mcp-ops/SKILL.md)。**工具名与参数以 `tools/list` 的实际返回为准**——本剧本的调用是形状示例，字段冲突时以 schema 为准。

---

## 执行约定

- 每次调用都是 `tools/call`，参数写在 `arguments` 对象里；下文写作 `工具名 {参数}`。
- **ID 只能来自上一步的响应**。本文用 `<SMTP_ID>` 这类占位符标记"从上一响应里取"。
- 失败判定：JSON-RPC 层有 `error`（参数/方法问题）**或** `result.isError=true`（业务失败）。后者读 `content[0].text` 里的 `key` 分支处理，不要解析散文。
- 列表工具分页：默认 20 条，翻 `page` 直到拿不到新行。
- 任何删除类工具都必须带 `confirm: true`，且只在确认目标无误后使用。
- **发送由设置开关控制**：「系统设置 → MCP → 允许 AI 发送」关闭（默认）时，`campaigns_start`、排程、重发、重试都会被服务端拒绝，剧本停在预检并把结果交给人；开启后剧本可以继续执行发送步骤。

---

## 步骤 0 · 连通性与现状

```jsonc
initialize            { "protocolVersion": "2025-06-18" }
drill_overview        {}     // 1 次调用拿齐 readiness / ops / mcp(含 allow_sending) / 资产清单 / 近期演练
```

断言：`initialize` 返回 `serverInfo.name == "fishtool"`。`dashboard_readiness` 的未完成项就是后面的待办清单。

## 步骤 1 · 机器自身配置（全新实例只需一次）

```jsonc
// 1a. LLM 端点策略（只读；如需修改私网放行策略、反代信任 IP 或虚拟主机端口，请在控制台系统设置操作）
settings_llm_get          { }
settings_connectivity_get { }

// 1b. LLM 配置：AI 生成模板/场景前必须有
llm_configs_create { "body": { "name": "deepseek", "provider": "deepseek",
  "api_base": "https://api.deepseek.com", "api_key": "<KEY>",
  "api_format": "openai", "model": "deepseek-chat" } }
llm_configs_probe  { "body": { "config_id": "<LLM_ID>" } }   // isError = 端点或密钥不可用，不要继续
llm_models_probe   { "body": { "config_id": "<LLM_ID>" } }

// 1c. 访问防护：先读现状，改完写回（不要凭空构造；阈值有最小值护栏）
settings_access_guard_get { }
settings_access_guard_set { "value": { /* read 的输出，改你要改的字段 */ } }
settings_access_guard_unban { "rule": "form_ip", "key": "<IP 或令牌>" }

// 1d. 通知去重（可选）
settings_notification_get { }
settings_notification_set { "value": { "credential_alert_once": true } }
```

## 步骤 2 · 发信通道（SMTP）

```jsonc
smtp_accounts_create { "body": { "name": "QQ", "host": "smtp.qq.com", "port": 465,
  "username": "you@example.com", "password": "<授权码>", "from_name": "IT服务",
  "from_address": "you@example.com", "tls_mode": "tls" } }
// 无损握手探活（EHLO/STARTTLS/AUTH，不发真邮件，且允许在 allow_sending=false 时调用）：
smtp_accounts_test { "account_id": "<SMTP_ID>", "body": { "validate_only": true } }
// 如需真发一封测试邮件（需允许 AI 发送）：
smtp_accounts_test { "account_id": "<SMTP_ID>", "body": { "test_email": "you@example.com" } }
```

断言：`smtp_accounts_test` 成功并返回延迟/TLS 诊断。常见失败：QQ/163 用了登录密码而不是授权码；端口与 TLS 模式不匹配（465=隐式 TLS，587=STARTTLS）。

## 步骤 3 · 组织与人员（演练对象的唯一来源）

```jsonc
// 一步完成：导入/更新人员 + 自动建立 org_path 组织节点 + 创建并发布名单版本，直接返回 roster_version_id
audience_prepare_roster {
  "roster_name": "9月名单",
  "people": [
    { "email": "a@example.com", "display_name": "张三", "org_path": "授权演练单位/财务部" }
  ],
  "publish": true
}
```

CSV 列名支持 `email`(必填) / `name` / `org_path` / `tags` / `status`（中英文均可）；**`org_path` 第一段是公司根，必须与已有根节点同名**，否则会新建一棵树，人挂在新建的根下、按上面的 `org_unit_id` 查不到。`persons_import` 接受 JSON 行数组（CSV 文件请在控制台导入）。

断言：`persons_list { "q": "a@example.com" }` 返回 1 条，`rosters_list` 里有「9月名单」，`roster_versions_list` 里新增一版。

## 步骤 4 · 场景（落地页流程）

```jsonc
// 推荐通过 resources/read 读取 phishguard://guides/scenario-schema 获取权威枚举，或用 scenarios_blueprints / kits_list 快速复用
scenarios_create   { "body": { "name": "密码过期", "description": "登录页 -> 成功页" } }
scenario_pages_create { "scenario_id": "<SCENARIO_ID>", "body": {
  "path": "/password-expired", "title": "请更新密码", "page_type": "form",
  "html_content": "<form>...<input name=\"password\">...</form>" } }
scenario_pages_create { "scenario_id": "<SCENARIO_ID>", "body": {
  "path": "/done", "title": "修改成功", "page_type": "static",
  "html_content": "<p>...</p>" } }
scenario_transitions_create { "scenario_id": "<SCENARIO_ID>", "page_id": "<FORM_PAGE_ID>",
  "body": { "trigger_type": "form_submit", "action_type": "navigate",
            "action_config": "{\"path\":\"/done\"}" } }
scenarios_update   { "scenario_id": "<SCENARIO_ID>", "body": { "entry_page_id": "<FORM_PAGE_ID>" } }
scenarios_validate { "scenario_id": "<SCENARIO_ID>" }
```

字段要点（写错名字不会报"未知字段"，只会得到校验失败）：

- 页面用 **`path`**（受害者可见的 URL 段，服务端会规范化）和 **`html_content`**；没有 `name`/`content` 这两个字段。
- **输入框必须有 `name` 属性**才能被采集。
- 跳转用 **`trigger_type`**（`form_submit` / `button_click` / `auto_timer` / `page_load`）+ **`action_type`**（`navigate` / `redirect` / `landing` / `alert` / `webhook` / `end_flow`）。
- **`trigger_config` / `conditions_json` / `action_config` 推荐使用 JSON 字符串（服务端也兼容直接传原生 JSON 对象/数组）**——`navigate` / `landing` / `end_flow` 的路径写在 `action_config` 里，例如 `"{\"path\":\"/done\"}"`。
- 入口页通过 `scenarios_update.entry_page_id` 设定；`scenarios_validate` 报错（入口缺失 / 死端 / 完成目标页缺失）必须修复，警告（孤儿页 / 闭环）按需处理。
- 修改页面/跳转前必须停掉绑定该场景的站点（运行中场景拒绝变更，返回 409）。`scenario_page_update` 与 `scenario_transition_update` 均支持**局部更新（PATCH 语义）**，仅传要修改的字段即可，无需重传整份 `html_content`。

## 步骤 5 · 站点（落地页托管）

```jsonc
sites_create { "body": { "name": "登录页托管", "serving_mode": "port", "port": 8081,
  "bind_addr": "0.0.0.0", "public_url": "http://<对外IP>:8081",
  "scenario_id": "<SCENARIO_ID>" } }
sites_start  { "site_id": "<SITE_ID>" }
sites_routes { "site_id": "<SITE_ID>" }     // 断言：场景页已注册
```

`public_url` 是邮件里链接的基址，必须是**受害者可达**的地址；通配监听地址下预检会拦下未配置的公开地址，若填写了内网/环回/链路本地地址（如 `192.168.x.x` / `10.x.x.x` / `127.0.0.1`），预检也会给出 `site_url_reachability` 告警提醒。

## 步骤 6 · 邮件模板

```jsonc
templates_list   { "q": "密码" }
templates_create { "body": { "name": "密码过期提醒", "subject": "【安全提醒】密码即将过期",
  "html_body": "<p>{{.DisplayName}} 您好……</p>", "type": "credential" } }
```

可用变量：`{{.DisplayName}}`、`{{.Email}}`、`{{.OrgName}}`、追踪链接 `{{.ClickURL}}`（或 `{{.TrackingBaseURL}}/r/{{.ClickToken}}`）与二维码 `{{.QRCode}}`。**打开像素不用手写**——由活动的追踪开关统一注入。如需附带逐目标动态追踪 PDF 或 `.ics` 日程邀请，可先调 `attachments_create_dynamic` 并在模板 `attachment_ids` 中引用。AI 起草（可选）：`llm_generate { "body": { "prompt": "..." } }`。

## 步骤 7 · 活动（串联；发送受开关控制）

```jsonc
rosters_list          { "q": "9月名单" }
roster_versions_list  { "roster_id": "<ROSTER_ID>" }    // 取要绑定的 version id
campaigns_create { "body": { "name": "Q3 演练",
  "smtp_account_id": "<SMTP_ID>", "email_template_id": "<TPL_ID>",
  "site_service_id": "<SITE_ID>", "roster_version_id": "<VERSION_ID>",
  "track_pixel": 1, "send_batch_size": 50,
  "send_interval_seconds": 60, "scheduled_at": "2026-09-10T10:00:00+08:00" } }

// 草稿保存 scheduled_at / batch_schedule 后仍保持 status=draft，不会自动上膛；
// 需显式调用 campaigns_start 才会转为 scheduled 并入队排程任务。
// 发送前自检：状态 / SMTP / 模板 / 站点 / 目标逐项校验
campaigns_precheck { "campaign_id": "<CAMPAIGN_ID>" }
// 断言：ready == true 且 blockers 为空；warnings 逐条向人说明（含内网 public_url 告警）
campaigns_targets_list { "campaign_id": "<CAMPAIGN_ID>", "page_size": 100 }

// —— 若「允许 AI 发送」未开启，到此为止，把预检结果与目标清单交给人；开启后继续： ——
campaigns_start { "campaign_id": "<CAMPAIGN_ID>" }
```

## 步骤 8 · 等待与报告

```jsonc
campaigns_jobs        { "campaign_id": "<CAMPAIGN_ID>" }   // 轮询批次进度直到收尾
campaigns_job_targets { "campaign_id": "<CAMPAIGN_ID>", "job_id": "<JOB_ID>" } // 查看指定波次的计划/实际收件人
campaigns_funnel      { "campaign_id": "<CAMPAIGN_ID>" }   // 转化漏斗
campaigns_form_submissions { "campaign_id": "<CAMPAIGN_ID>", "mode": "target" } // 多页表单收集（支持 entry 模式与 page_path 过滤）
campaigns_logs        { "campaign_id": "<CAMPAIGN_ID>", "page_size": 100 }
```

- 批次全部发出 ≠ 活动结束：`campaigns_jobs` 收尾后需人确认再 `campaigns_complete`。
- 活动转 `paused` 且没有失败批次时**不要盲目重排**：先 `campaigns_logs` 与 `campaigns_jobs` 排因（SMTP 熔断 / 目标被移除 / 排程过期）。
- 「目标数对不上」先看 `drop_events_list { "campaign_id": ... }`——被丢弃 / 排除的输入与原因（黑名单 / 重复提交 / 扫描器 / 令牌异常）。
- 报告：推荐直接调用 `campaign_debrief`（1 次调用拿到结构化 JSON 报告 + 自动脱敏表单提交）或 `campaigns_report_json`（结构化 JSON 报告）；另可用分页接口（`campaigns_funnel` / `campaigns_stats` / `campaigns_form_submissions` / `sites_callbacks_list`）。PDF / Word / HTML / 归档 ZIP 等大文件请到 Web 控制台下载。
- 报告只呈现聚合特征：它会点名需要改密的账号，但**不包含任何明文口令**。

---

## 完整剧本（客户端侧伪代码）

```text
1  工具 = tools_list()
    断言 需要的组都在（steps 用到的工具名都能找到）；缺组 -> 请人到设置页勾选
    读 settings_mcp.allow_sending：false -> 只能准备草稿，发送步会失败，先告知人

2  initialize；drill_overview（1 步拿齐 readiness / ops / mcp / 现有资产）
    待办 = readiness 的未完成项

3  settings_llm_get 读 -> llm_configs_create -> llm_configs_probe（失败即停）
   settings_access_guard_get -> 改 -> set

4  smtp_accounts_create -> smtp_accounts_test(validate_only=true)（失败即停）

5  audience_prepare_roster（1 步建人 + 组织路径 + 建名单版本 + 发布，返回 roster_version_id）

6  kits_instantiate / scenarios_create_from_blueprint / scenarios_ai_generate
   （或手动 scenarios_create -> scenario_pages_create -> scenario_transitions_create -> scenarios_update(entry_page_id)）
   -> scenarios_validate（有错误即停） -> scenarios_sandbox_render

7  sites_create -> sites_start -> sites_simulate -> sites_probe_url

8  templates_create（或 llm_generate 起草后再建）-> templates_spam_check

9  campaigns_create（绑定 roster_version_id / SMTP / 模板 / 站点）
   campaigns_precheck -> 断言 ready
   campaigns_targets_list -> 与授权名单逐条核对
   >>> 停下来，把预检与目标清单交给人 <<<

10 campaigns_start 之后（需已开启发送开关）：campaign_summary 跟踪进度
   需要复盘报告时：campaign_debrief / campaigns_report_json
```

## 做不到的部分

- **创建 / 撤销 MCP 令牌、开关端点、打开「允许 AI 发送」、改工具组，以及修改私网放行策略/反代信任段/共享虚拟主机端口/MinGW 路径**：只能在管理台「系统设置」操作（防止 agent 自己扩大权限或放宽内网安全边界；`settings_mcp` / `settings_llm_get` / `settings_connectivity_get` 对 agent 只读）
- **multipart 上传与静态资源维护**：附件、CSV 文件、站点静态资源/Favicon、EXE PE 工具——请在控制台完成（证书 PEM、人员 JSON 行都有对应工具）
- **修改管理员凭据**：MCP 不提供改密入口；已登录管理员可在控制台侧栏点击「修改登录密码」（`POST /api/auth/change-password`），遗忘密码或需离线重置时由服务器操作员运行 `deploy/scripts/change-admin-password.py`，见 [backup-restore.md](backup-restore.md)
- **执行 shell / 访问主机文件系统**：MCP 只暴露管理 API 的语义面
