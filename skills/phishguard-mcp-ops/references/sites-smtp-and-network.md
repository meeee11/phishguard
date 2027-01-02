# 落地站点网络、public_url 选型与 SMTP 发信规范

---

## 一、落地站点配置规范（`sites_create` / `sites_update`）

### 1. 请求体核心字段
- `name`（必填）：站点名称
- `scenario_id`：绑定的场景 ID（场景必须通过 `scenarios_validate`）
- `serving_mode`：**`port`**（独立端口模式，默认）或 **`domain`**（域名虚拟主机模式，复用共享虚拟主机入口，默认 80/443，可在控制台「系统设置」改为 8080/8443 等非特权端口）
- `scheme`：**`http`** 或 **`https`**（`domain` 模式默认 `https`，`port` 模式也支持原生 `https`，自定义 TLS 证书请在 Web 控制台上传或使用 ACME/自签证书）
- `bind_addr`：监听地址（`port` 模式下默认填 **`"0.0.0.0"`**）
- `port`：监听端口（`port` 模式必填，`1..65535`；避开控制台 `8080`，常用 `18080~18099` 或 `80/443`；建站前可用 `check_port` 探测本机端口是否空闲，但**不代表安全组放行**；启动后建议调 `sites_simulate` 验证策略/路由、调 `sites_probe_url` 自探活）
- `hostnames`：字符串数组（`domain` 模式必填，至少 1 个小写合法 FQDN，如 `["sso-check.example.com"]`）
- `public_url`：写入追踪链接 `{{.TrackingBaseURL}}` 的**对外访问基址**（不含末尾 `/` 和 `/r/...` 路径，例如 `http://10.0.1.10:18088` 或 `https://sso-check.example.com`）
- `config`（可选高级配置对象，非敏感字段，支持运行中零停机热更新）：
  - `entry_link`：自定义入口链接格式模板与严格隔离的站内会话传输模式（`session_mode`: `"cookie"` 仅认 `HttpOnly sid` Cookie + 同源 CSRF 防护 | `"url"` 仅认 URL/路径令牌；`formats` 可定义 `default` 及命名格式供 `{{.ClickURL}}` / `{{.ClickURL:<格式名>}}` 渲染）
  - `route_prefixes`：自定义 `open` / `click` / `qr` / `flow` / `event` / `assets` 路径前缀与 `hide_healthz` 开关
  - `response_headers`：自定义 HTTP 响应头数组 `[{"name","value"}]`（拒绝跳段/Cookie/Location 等危险头）
  - `fallback`：未命中/无令牌/演练结束后的兜底响应（`not_found` | `redirect` | `html` + `after_campaign_end`）
  - `access_policy`：访客围栏（`allow_cidrs` / `deny_cidrs` / `allow_regions` / `deny_regions` / `active_from` / `active_until` / `on_denied`；使用地域围栏前请确认控制台已安装离线 GeoIP 数据库）
  - `mounts`：额外子路径挂载（`scenario` 副场景 / `static_text` 伪装文本如 `/robots.txt` / `redirect` 重定向）
  - `callback_capture`：显式开关 + 白名单路径回调捕获配置（`enabled`、`max_per_minute`、`redact_keys`、`rules[]`：含 `path` 精确或 `/*` 前缀、`methods`、`capture_body`、`max_body_bytes`、`capture_headers`、`token_param` 默认 `t`、`cors_allow_origin` 支持空/`*`/`reflect`/指定源、`response_status`/`redirect_url`/`note`），适配授权 CORS / CSRF / `redirect_url` 回传演练留证

---

## 二、`bind_addr` 与 `public_url` 决策矩阵（重点）

邮件模板永远写 `{{.TrackingBaseURL}}/r/{{.ClickToken}}`，发信时系统把 `{{.TrackingBaseURL}}` 替换成站点的 `public_url`。因此必须按**收件人实际所在网络**正确填写：

| 演练场景 | `serving_mode` | `bind_addr` | `public_url` 填法 | 注意事项 |
| :--- | :--- | :--- | :--- | :--- |
| **正式企业外网 / 含手机扫码** | `domain` | （共享监听） | `https://<仿真域名>` | 域名 DNS 解析到服务器，在控制台配 ACME 自动证书或上传证书；无端口更逼真 |
| **正式内网（有内部域名）** | `domain` 或 `port` | `0.0.0.0` | `http(s)://<内网域名>[:端口]` | 确认企业内网 DNS 解析生效且防火墙放行端口 |
| **办公局域网（无域名，仅 IP）** | `port` | `0.0.0.0` | `http://<办公有线网卡IP>:<端口>` | 选收件人 PC 能访问的网段 IP（通常为以太网口而非 VMware/代理虚拟网卡），放行宿主机防火墙 |
| **同 Wi-Fi / 热点测试** | `port` | `0.0.0.0` | `http://<WLAN网卡IP>:<端口>` | 仅连同一 Wi-Fi 的终端可达；4G/5G 手机不可达 |
| **内网穿透临时演示** | `port` | `127.0.0.1` 或 `0.0.0.0` | `https://<穿透公网域名>` | 用 frp / Cloudflare Tunnel 把本地端口映射到公网 HTTPS 地址 |
| **纯本机自测联调** | `port` | `127.0.0.1` | `http://127.0.0.1:<端口>` | 仅本机浏览器可访问；发前检查会对私网/回环地址输出非阻塞提醒 |

### AI 自动选址决策流程（减少无谓反问，杜绝盲目猜错）
1. **优先复用**：先调 `sites_list` 检查是否已有运行中或已配置好的站点；若用户要求在同一环境下新建站点，默认沿用已有站点相同的网段/域名风格。
2. **明确即执行**：若用户 Prompt 里已经给出域名、IP 或说明“仅本机自测”，直接按上表配置，不要重复提问。
3. **无已知地址时一次确认**：若环境中无现有站点参考且用户未告知目标域名/IP，一次性请用户给出收件人可达的域名或 IP（不要随意猜测局域网 IP）。
4. **二维码长度与可达性红线**：
   - 模板含 `{{.QRCode}}` 时，`len(public_url) + len("/qr/") + 20 <= 213` 字节；若 `public_url` 为私网/回环 IP，须提前向用户说明外网/手机扫码会打不开。

### 站点启停与热更新约束
- 刚创建的站点处于 `stopped` 状态，必须调用 `sites_start` 启动后，演练发前检查 `site_service` 才能通过。
- **零停机热更新**：站点运行期间，修改 `config`（入口链接与会话模式/路由前缀/响应头/兜底/访问策略/子路径挂载/回调捕获）、`public_url`、`name`、`scenario_id` 均**即时生效无需停站**（TLS 证书热更新与 Cloudflare Tunnel 在控制台操作）。
- **需停站的操作**：仅修改监听绑定字段（`serving_mode` / `bind_addr` / `port` / `scheme` / `hostnames`）前需先 `sites_stop`，改完后再 `sites_start`；已绑定场景的页面与流转编辑可通过 `scenarios_publish` 零停机发布新快照。

---

## 三、SMTP 发信通道与演练绑定规范

### 1. 只读检视与探活（MCP 侧）
- 为避免明文 SMTP 密码或授权码进入模型上下文，SMTP 账号与发送池的新建/编辑/删除仅在 Web 控制台「发信配置」完成。
- MCP 侧提供 `smtp_accounts_list`、`smtp_accounts_get`、`smtp_pools_list`、`smtp_pools_get` 检视可用通道，并可通过：
  - `smtp_accounts_dns_check` 检查发信域名的 MX / SPF / DMARC / DKIM 记录；
  - `smtp_accounts_test` / `smtp_pools_test` 传入 `validate_only: true` 执行无损 TCP/TLS/EHLO/AUTH 握手探活（在 `allow_sending: false` 时也可安全执行）。

### 2. 演练绑定与按部门路由约束
- 演练默认通道只能绑定 `smtp_account_id` 或 `smtp_pool_id` **其中之一**（同时传入时 `smtp_pool_id` 优先并覆盖单账号）；切换时需将另一个置为 `""`（空字符串，不要传 `null`）。
- **按部门指定发信邮箱（`sender_routes`）**：在 `campaigns_create` / `campaigns_update` 上按演练独立配置 `[{"org_unit_id": "...", "smtp_account_id": "..."}]`，同时兼容单账号演练、发送池演练及多波次分批排程（`batch_schedule`）。采用**严格隔离**语义：命中部门（含子部门）的目标仅由指定邮箱发送，不跨号代发；未命中部门的目标走演练默认通道。局部更新演练时省略 `sender_routes` 保持原路由不变，传 `[]` 清空。
