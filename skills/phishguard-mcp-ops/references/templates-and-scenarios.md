# 邮件模板与多页场景编排规范

本参考文档给出 PHISHGUARD 邮件模板与多页落地场景的完整字段、变量白名单与流转规则契约，与后端校验逻辑及内置 MCP 资源（`phishguard://guides/template-variables`、`phishguard://guides/scenario-schema`）严格一致。

---

## 一、邮件模板规范（`templates_create` / `templates_update`）

### 1. 请求体核心字段
- `name`（必填）：模板名称
- `subject`（必填）：邮件主题（支持变量替换）
- `html_body` / `text_body`（至少填一项）：建议同时提供精简纯文本 `text_body`，降低反垃圾评分
- `type`：分类标签（如 `phishing`、`credential`、`notice`、`survey` 等）
- `status`：仅限 **`active`** | **`draft`** | **`archived`**（严禁传 `inactive`）
- `link_labels`：逗号分隔的多链接标签列表，例如 `"立即核对,查看详情"`（仅在正文使用带标签变量时需要声明）
- `attachment_ids`：字符串数组，引用已在控制台上传的静态附件 ID（可用 `attachments_list` 查询）
- `build_recipe_id`：绑定载荷构建配方 ID（可选，从 `builder_recipes_list` 查询）

### 2. 合法模板变量白名单（区分大小写，严禁自造变量！）

| 变量占位符 | 含义与替换时机 | 使用注意 |
| :--- | :--- | :--- |
| `{{.DisplayName}}` | 目标人员姓名（无姓名时回退邮箱前缀） | 可用于主题与正文 |
| `{{.Email}}` | 目标人员邮箱 | 可用于主题与正文 |
| `{{.OrgName}}` | 演练归属组织名称 | 可用于落款与抬头 |
| `{{.CampaignName}}` | 演练活动名称 | 一般用于内部测试或提示 |
| `{{.ClickURL}}` / `{{.ClickURL:<格式名>}}` | 主追踪点击链接（自动适配站点自定义前缀与命名入口格式，优先使用） | 推荐替代手拼 `/r/{{.ClickToken}}` |
| `{{.ClickURL_<标签>}}` / `{{.ClickURL_<标签>:<格式名>}}` | 带标签的独立追踪链接 | `<标签>` 必须先声明在 `link_labels` 中 |
| `{{.TrackingBaseURL}}` | 绑定落地站点的对外基址（`public_url`） | 可与 `{{.ClickToken}}` 组合构造相对路径 |
| `{{.ClickToken}}` | 该目标唯一的点击追踪令牌 | 完整链接可写作 `{{.TrackingBaseURL}}/r/{{.ClickToken}}` |
| `{{.ClickToken_<标签>}}` | 带标签的独立点击令牌（按按钮区分点击来源） | `<标签>` 必须先声明在 `link_labels` 中 |
| `{{.QRCode}}` | 内联二维码 `<img src="cid:..." />` 完整标签 | 发信时自动生成 `/qr/<token>` 并内嵌 PNG；扫码单独记为 `qr_scanned` |
| `{{.QRCodeURL}}` | 仅输出 `cid:...` 地址 | 便于自定义 `<img src="{{.QRCodeURL}}" width="160" />` 样式 |
| `{{.QRCode_<标签>}}` / `{{.QRCodeURL_<标签>}}` | 带标签的独立二维码标签与 `cid:` 地址 | `<标签>` 必须先声明在 `link_labels` 中 |
| `{{.AttachmentName}}` | 演练绑定 BuildRecipe 时生成的逐目标载荷文件名 | 如 `VPN-Security-Update.zip` |
| `{{.AttachmentPassword}}` | 演练绑定加密 ZIP BuildRecipe 时生成的逐目标 AES-256 密码 | 仅在开启加密归档时有值 |
| `{{.OpenToken}}` | 打开追踪令牌（仅特殊场景用） | 日常无需手写 |

> **绝对禁忌**：
> 1. **不要手写 `{{.TrackingPixel}}`**：只要演练开启 `track_pixel: 1`，发信管道会自动在 HTML 末尾注入 1×1 打开追踪像素。
> 2. **不要写死 IP/域名**：不要写 `http://10.0.1.10:18088/login`，必须写 `{{.ClickURL}}` 或基于 `{{.TrackingBaseURL}}` 与 `{{.ClickToken}}` 拼接。
> 3. **不要使用未声明变量**：如 `{{.Name}}`、`{{display_name}}`、`{{.URL}}`、`{{link.主链接}}` 均会被服务端 422 拦截。
> 4. **避免纯文本放 `{{.QRCode}}`**：二维码仅在 `html_body` 中生效，`text_body` 应改用 `{{.ClickURL}}`。

### 3. 标准邮件正文片段示例
```html
<p>{{.DisplayName}} 您好：</p>
<p>请于今日 18:00 前登录统一身份平台完成账号安全核验：</p>
<p>
  <a href="{{.ClickURL}}"
     style="display:inline-block;padding:10px 20px;background:#0d9488;color:#ffffff;text-decoration:none;border-radius:6px;">
    立即前往核验
  </a>
</p>
<p>也可使用手机扫码快速完成验证：</p>
<p>{{.QRCode}}</p>
```

---

## 二、多页场景编排规范（`scenarios_*` / `scenario_pages_*` / `scenario_transitions_*`）

### 1. 场景容器（`scenarios_create` / `scenarios_update`）
- `name`（必填）、`description`
- `layout_html` / `theme_css`：可选全局外框与样式。使用 `layout_html` 时必须用 `{{.content}}` 与 `{{.page.Title}}`（不可写 `{{CONTENT}}`）；`theme_css` 会自动注入 `<head>`（不可写 `{{.theme_css}}`）。
- `access_policy`：控制多标签页/回退访问策略，合法值：
  - `visited_or_current`（推荐默认：允许回看已访问页和当前页）
  - `current_only`（严格锁定仅当前步骤页）
  - `open`（允许任意顺序访问）
- `completion_path`：流程结束后若访客再次打开链接，重定向的目标页路径（如 `"/education"`）
- `entry_page_id`：创建完页面后通过 `scenarios_update` 指定入口页 ID
- `status`：`active` | `draft` | `archived`

### 2. 场景页面（`scenario_pages_create` / `scenario_page_update`）
- `path`（必填）：页面路径，以 `/` 开头（如 `/login`、`/mfa`、`/survey`、`/education`）
- `title`（必填）：人类可读标题（直接展示在演练漏斗、多表单页面切片和抽屉卡片中，如 `SSO 账号登录页`）
- `page_type`（必填）：合法枚举：`form` | `static` | `redirect` | `delay` | `external` | `proxy`
- `html_content`：页面 HTML 正文，允许页面变量：`{{.target.DisplayName}}`、`{{.target.Email}}`、`{{.target.OrgPath}}`、`{{.target.Tags}}`、`{{.campaign.OrgName}}`、`{{.campaign.Name}}`、`{{.page.Title}}`、`{{.page.Path}}`、`{{.flow.<field>}}`、`{{.flow.page_submit_count}}`、`{{.flow.total_submit_count}}`、`{{.var.<key>}}`
- `track_behaviors`：JSON 数组字符串（或原生 JSON 数组），合法元素子集（8 项）：`focus`、`blur`、`input`、`heartbeat`、`page_leave`、`link_click`、`download`、`button_click`；留空 `""` 使用默认集合，传 `"[]"` 关闭本页所有行为采集
- `config_json`：可选页面扩展配置 JSON，支持 `tracking` 细粒度追踪规则（`mode`: `"all_except"` | `"only_selected"`、`rules`、`exclude_fields`、`preserve_token_on_excluded`）
- `require_token`：`1`（要求携带追踪会话令牌，默认推荐）或 `0`
- `sort_order`：整数排序值（`0, 1, 2...`）

### 3. 页面 HTML 编写与运行时属性约定
1. **每个需要采集的输入控件必须带 `name` 属性**：
   - 含关键词 `pass / pwd / secret / token / otp / pin / cvv / code / auth / key / card / ssn` 的字段名会自动触发默认打码保护；
   - **多表单防覆盖**：不同 `form` 页尽量避免重复字段名（如第 1 页用 `username`/`password`，第 2 页用 `otp_code`/`phone`）。
2. **禁止在页面里手写提交接口逻辑**：
   - 运行时脚本（`/assets/_rt.<hash>.js`）自动拦截标准 `<form method="post">` 提交至 `/flow/{token}/submit`，不要手写 `fetch`/XHR 或外链 `action`。
3. **内置运行时 HTML 属性**：
   - 内联重试错误槽位：`<div data-flow-error role="alert" style="display:none"></div>`（配合 `allow_retry` / `inline` 反馈）
   - 延时倒计时占位：`<span data-flow-countdown>5</span>`（用于 `delay` / `auto_timer` 页）
   - 按钮触发：`data-flow-navigate="/目标路径"` 或 `data-flow-action="<action>"`（勿将静态动作按钮放进 `<form>` 内）
   - 多表单标识：`data-flow-form="<form_id>"`
   - 细粒度追踪覆盖：`data-no-track`、`data-track="1"`、`data-track-label="..."`、`data-track-goal="1"`

### 4. 页面流转规则（`scenario_transitions_create`）
所有 `trigger_config`、`conditions_json`、`action_config` 推荐使用 **JSON 字符串**（无条件留 `""` 或 `"{}"`；服务端亦兼容直接传原生 JSON 对象）：

- 合法 `trigger_type`：`form_submit` | `button_click` | `auto_timer` | `page_load`
- 合法 `action_type` 与对应 `action_config`：
  - `navigate`（跳至场景内下一页）：`'{"path":"/mfa"}'`
  - `landing` / `end_flow`（进入终点/宣教页并标记完成）：`'{"path":"/education"}'`
  - `redirect`（外部 URL 跳转并结束流程）：`'{"url":"https://example.com"}'`
  - `feedback`（内联或弹窗反馈，如模拟密码错误重试）：`'{"message":"用户名或密码错误，请重新输入","feedback_mode":"inline"}'`
  - `pipeline`（顺序执行多步动作）：`'{"steps":[{"type":"feedback","message":"正在核验...","feedback_mode":"inline"},{"type":"navigate","path":"/mfa"}]}'`
  - `webhook`：`'{"url":"https://..."}'`
- `priority`：**数值越大优先级越高**（有条件重试设 `20`，无条件兜底设 `10`）。
- 常见条件表达式（`conditions_json`）：
  - 单条规则：`'{"field":"$input.password","op":"is_not_empty"}'` 或 `'{"field":"$input.otp_code","op":"regex","value":"^[0-9]{6}$"}'`
  - 组合规则：`'{"logic":"and","rules":[{"field":"$input.username","op":"contains","value":"@"},{"field":"$input.password","op":"is_not_empty"}]}'`

### 5. 必做校验
场景页面与流转建完并设置 `entry_page_id` 后，**必须调用 `scenarios_validate`**；存在任何 error 必须修复后再启动绑定站点或调用 `scenarios_publish`。
