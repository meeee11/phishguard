# 邮件模板与多页场景编排规范

本参考文档给出 PHISHGUARD 邮件模板与多页落地场景的完整字段、变量白名单与流转规则契约，全部与后端校验逻辑一一对应。

---

## 一、邮件模板规范（`templates_create` / `templates_update`）

### 1. 请求体核心字段
- `name`（必填）：模板名称
- `subject`（必填）：邮件主题（支持变量替换）
- `html_body` / `text_body`（至少填一项）：建议同时提供精简纯文本 `text_body`，降低反垃圾评分
- `type`：分类标签（如 `phishing`、`credential`、`notice`、`survey` 等）
- `status`：仅限 **`active`** | **`draft`** | **`archived`**（严禁传 `inactive`）
- `link_labels`：逗号分隔的多链接标签列表，例如 `"立即核对,查看详情"`（仅在正文使用带标签变量时需要声明）
- `attachment_ids`：字符串数组，引用已在控制台上传的附件 ID（可用 `attachments_list` 查询）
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
| `{{.ClickToken}}` | 该目标唯一的点击追踪令牌 | 完整链接写作 `{{.TrackingBaseURL}}/r/{{.ClickToken}}` |
| `{{.ClickToken_<标签>}}` | 带标签的独立点击令牌（按按钮区分点击来源） | `<标签>` 必须先声明在 `link_labels` 中 |
| `{{.QRCode}}` | 内联二维码 `<img src="cid:..." />` 完整标签 | 发信时自动生成 `/qr/<token>` 并内嵌 PNG；扫码单独记为 `qr_scanned` |
| `{{.QRCodeURL}}` | 仅输出 `cid:...` 地址 | 便于自定义 `<img src="{{.QRCodeURL}}" width="160" />` 样式 |
| `{{.QRCode_<标签>}}` / `{{.QRCodeURL_<标签>}}` | 带标签的独立二维码标签与 `cid:` 地址 | `<标签>` 必须先声明在 `link_labels` 中 |
| `{{.AttachmentName}}` | 演练绑定 BuildRecipe 时生成的逐目标载荷文件名 | 如 `VPN-Security-Update.zip` |
| `{{.AttachmentPassword}}` | 演练绑定加密 ZIP BuildRecipe 时生成的逐目标 AES-256 密码 | 仅在开启加密归档时有值 |
| `{{.OpenToken}}` | 打开追踪令牌（仅特殊场景用） | 日常无需手写 |

> **绝对禁忌**：
> 1. **不要手写 `{{.TrackingPixel}}`**：只要演练开启 `track_pixel: 1`，发信管道会自动在 HTML 末尾注入 1×1 打开追踪像素。
> 2. **不要写死 IP/域名**：不要写 `http://10.0.1.10:18088/login`，必须写 `{{.TrackingBaseURL}}/r/{{.ClickToken}}`。
> 3. **不要使用未声明变量**：如 `{{.Name}}`、`{{display_name}}`、`{{.URL}}`、`{{link.主链接}}` 均会被服务端 422 拦截。
> 4. **避免纯文本放 `{{.QRCode}}`**：二维码仅在 `html_body` 中生效，`text_body` 应改用 `{{.TrackingBaseURL}}/r/{{.ClickToken}}`。

### 3. 标准邮件正文片段示例
```html
<p>{{.DisplayName}} 您好：</p>
<p>请于今日 18:00 前登录统一身份平台完成账号安全核验：</p>
<p>
  <a href="{{.TrackingBaseURL}}/r/{{.ClickToken}}"
     style="display:inline-block;padding:10px 20px;background:#2563eb;color:#ffffff;text-decoration:none;border-radius:6px;">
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
- `layout_html` / `theme_css`：可选全局外框与样式（留空则各页自带完整 HTML）
- `access_policy`：控制多标签页/回退访问策略，合法值：
  - `visited_or_current`（推荐默认：允许回看已访问页和当前页）
  - `current_only`（严格锁定仅当前步骤页）
  - `open`（允许任意顺序访问）
- `completion_path`：流程结束后若访客再次打开链接，重定向的目标页路径（如 `"/education"`）
- `entry_page_id`：创建完页面后通过 `scenarios_update` 指定入口页 ID
- `status`：`active` | `draft` | `archived`

### 2. 场景页面（`scenario_pages_create` / `scenario_page_update`）
- `path`（必填）：页面路径，以 `/` 开头（如 `/login`、`/mfa`、`/survey`、`/education`）
- `title`（必填）：人类可读标题（会直接展示在演练漏斗、多表单页面切片和抽屉卡片中，如 `SSO 账号登录页`）
- `page_type`（必填）：合法枚举：
  - `form`：表单收集页（登录页、MFA 页、问卷/核对页）
  - `static`：静态展示页（安全宣教页、结果通知页）
  - `redirect`：自动跳转页
  - `delay`：延时过渡页
  - `external` / `proxy`：外链或反代页
- `html_content`：页面 HTML 正文
- `track_behaviors`：**JSON 数组字符串**（服务端亦兼容直接传原生 JSON 数组），合法元素子集（8 项）：`focus`、`blur`、`input`、`heartbeat`、`page_leave`、`link_click`、`download`、`button_click`
  - 留空 `""` 使用系统默认行为采集集合；传 `"[]"` 关闭本页所有行为采集
- `config_json`：可选页面扩展配置 JSON 对象，除页面类型配置外支持 `tracking` 细粒度追踪规则：
  - `tracking.mode`：`"all_except"`（黑名单，默认）或 `"only_selected"`（白名单）
  - `tracking.rules`：按 `href` / `id` / `text` / `selector` / `url_contains` / `url_prefix` 精确控制 `track`（`true`/`false`）、`label`（自定义统计标签）与 `goal`（是否关键转化目标）
  - `tracking.exclude_fields`：排除不采集输入行为的字段名数组
  - `tracking.preserve_token_on_excluded`：默认 `true`，被忽略的站内链接仍自动透传 `?t=` 保持身份归因（外链绝不携带 `?t=`）
  - HTML 元素也支持内联属性 `data-no-track`、`data-track="1"`、`data-track-label="..."`、`data-track-goal="1"` 覆盖规则
- `require_token`：`1`（要求携带追踪会话令牌，默认推荐）或 `0`
- `sort_order`：整数排序值（`0, 1, 2...`），决定多表单页筛选标签的展示顺序

### 3. 页面 HTML 编写强约束
1. **每个需要采集的输入控件必须带 `name` 属性**：
   - 支持任意自定义字段（`username`、`password`、`otp_code`、`phone`、`emp_no`、`id_card`、`department` 等），演练「凭证与表单」页会自动动态建列展示。
   - 含关键词 `pass / pwd / secret / token / otp / pin / cvv / code / auth / key / card / ssn` 的字段名会自动触发默认打码保护。
   - **多表单防覆盖最佳实践**：如果一个场景有多个 `form` 页，尽量避免不同页面使用完全相同的 `name`（例如第 1 页用 `password`，第 2 页用 `otp_code` / `backup_phone`），这样「按人员汇总」宽表能一眼看到全部字段。
2. **禁止在页面里手写提交接口逻辑**：
   - 运行时引擎会自动向页面注入脚本，监听 `<form>` 的 `submit` 事件并提交到 `/flow/{token}/submit`，然后按后端流转规则执行跳转/弹窗/结束。
   - `<form>` 标签只需写标准 HTML（如 `<form method="post">` + `<button type="submit">登录</button>`），**不要**写 `action="http://..."` 外链提交或自定义 `fetch`。
3. **按钮跳转写法**：非表单提交的按钮跳转，在元素上加 `data-flow-navigate="/目标路径"`，并在后端配置 `trigger_type: "button_click"` 流转规则。

### 4. 页面流转规则（`scenario_transitions_create`）
所有 `trigger_config`、`conditions_json`、`action_config` 推荐使用 **JSON 字符串**（无条件留 `""` 或 `"{}"`；服务端亦兼容直接传原生 JSON 对象）：

- 合法 `trigger_type`：`form_submit` | `button_click` | `auto_timer` | `page_load`
- 合法 `action_type` 与对应 `action_config` JSON 字符串格式：
  - `navigate`（跳至场景内下一页）：`'{"path":"/mfa"}'`
  - `landing` / `end_flow`（进入终点/宣教页并标记流程完成）：`'{"path":"/education"}'`
  - `redirect`（外部 URL 跳转并结束流程）：`'{"url":"https://example.com"}'`
  - `feedback`（内联或弹窗反馈，适合模拟“密码错误请重试”）：`'{"message":"用户名或密码错误，请重新输入","feedback_mode":"inline"}'`
  - `pipeline`（顺序执行多步动作）：`'{"steps":[{"type":"feedback","message":"正在核验...","feedback_mode":"inline"},{"type":"navigate","path":"/mfa"}]}'`
  - `webhook`：`'{"url":"https://..."}'`
- `priority`：**数值越大优先级越高**（例如有条件重试规则设 `20`，无条件兜底规则设 `10`）。
- 常见条件表达式（`conditions_json` 字符串示例）：
  - 单条规则：`'{"field":"$input.password","op":"is_not_empty"}'` 或 `'{"field":"$input.otp_code","op":"regex","value":"^[0-9]{6}$"}'`
  - 组合规则：`'{"logic":"and","rules":[{"field":"$input.username","op":"contains","value":"@"},{"field":"$input.password","op":"is_not_empty"}]}'`

### 5. 必做校验
场景页面与流转全部建完并设置好 `entry_page_id` 后，**必须调用 `scenarios_validate`**；存在任何 error 必须修复后再启动绑定站点。
