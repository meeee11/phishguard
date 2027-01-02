# HTTP 管理端 API 契约

本文档说明 PHISHGUARD 管理控制台 HTTP API（挂载于 `<admin_path>/api/...`）的通用约定、认证与 CSRF、乐观锁、幂等保护、RFC 9457 错误信封以及前后端类型同步机制。

---

## 1. 鉴权、会话与 CSRF

- **登录会话**：`POST <admin_path>/api/auth/login` 签发 `HttpOnly` + `SameSite=Strict` 会话 Cookie，以及配套的 Double-Submit CSRF Cookie。
- **写操作保护**：所有变更请求（`POST` / `PUT` / `PATCH` / `DELETE`）均需在请求头携带与 CSRF Cookie 一致的 `X-CSRF-Token`；跨源请求会被同源策略拦截。
- **公共只读探针**：`<admin_path>/api/auth/me`、`/healthz`（进程健康检查，不依赖管理路径）。
- **请求追踪**：服务端自动注入并回传 `X-Request-ID`，可用于关联服务端日志与审计记录。

---

## 2. 命名、时间与部分更新语义

- **字段命名**：JSON 请求与响应字段统一使用 `snake_case`。
- **时间戳表示**：持久化与响应中的时间点统一使用 **UTC Unix 毫秒整数**（`doctime.Instant`，未发生时为 `null`）；客户端输入的预约时间（如 `scheduled_at`、波次 `scheduled_at`）使用标准 **RFC 3339** 字符串（推荐带时区偏移，如 `+08:00` 或 `Z`）。详见 [architecture-i18n-and-time.md](architecture-i18n-and-time.md)。
- **三态部分更新（PATCH / PUT）**：
  - 字段**省略（`null` / 不传）**：保持原值不变；
  - 字段传**空字符串 `""` 或空数组 `[]`**：显式清空（除非该字段为必填）；
  - 字段传**新值**：覆盖更新。
- **写后不回显密钥**：SMTP 密码、DKIM 私钥、LLM API Key、Webhook 签名密钥与 Cloudflare Tunnel Token 均为 write-only，响应仅返回 `*_set: true|false` 布尔标记，清空需显式传 `clear_secret: true`（或对应清除参数）。

---

## 3. 并发控制与幂等性

### 乐观锁（`expected_revision`）
- **演练活动、SMTP 账号、邮件模板**等支持 `expected_revision`（传上次读取到的 `updated_at` 毫秒值；传 `0` 或省略则跳过校验）；
- **载荷构建台（`behavior` / `transport` / `packaging` / `recipe`）**支持整型 `expected_revision`（对应当前不可变修订号 `revision`）；
- 若服务端版本已推进，请求返回 `409 Conflict`（不覆盖他人改动），调用方需重新拉取后合并重试。

### 幂等键（`command_id`）
- **HTTP 层**：`POST /api/campaigns/{id}/send`、`POST /api/people/import` 与 `POST /api/people/import-csv` 支持 `command_id`（防止网络超时重试导致重复发信或重复导入）；
- **MCP 层**：通过 `<admin_path>/mcp` 调用的**全部写操作工具**（包括 `builder_build`、`audience_prepare_roster` 等）均由 MCP 服务端统一支持 `command_id`（按令牌隔离，15 分钟 TTL，同键不同参数拒答）。

---

## 4. 标准响应结构与分页

- **分页列表**：统一返回 `PaginatedResponse<T>`：
  ```json
  {
    "data": [],
    "total": 42,
    "page": 1,
    "page_size": 20
  }
  ```
  *(部分接口如 `GET /api/settings/banned-emails` 会在同层附带汇总字段，如 `counts: { total, auto, manual }` 与 `dropped`)*
- **报告导出**：`GET /api/campaigns/{id}/report?format=pdf|html|docx|json|svg` 统一支持 5 种原生格式。
- **封禁与推送设置核心端点**：
  - 封禁 IP 与限流：`GET/PUT /api/settings/access-guard`、`POST/DELETE /api/settings/access-guard/bans`（支持 IPv4/IPv6/CIDR、`hours` 或 `permanent: true`）、`POST /api/settings/access-guard/unban`；
  - 封禁邮箱：`GET/POST/DELETE /api/settings/banned-emails`（支持 `q` / `source=auto|manual` / 分页）；
  - 多渠道 Webhook：`GET/PUT /api/settings/webhooks`、`POST /api/settings/webhooks/test`（每渠道携带 `events: WebhookEventType[]`，启用时至少 1 项）。
- **扁平化演练名单端点**：`GET/POST /api/rosters`、`GET/PUT/DELETE /api/rosters/{id}`、`GET/POST /api/rosters/{id}/members`、`DELETE /api/rosters/{id}/members/{personId}`、`POST /api/rosters/{id}/members/batch-delete`、`POST /api/rosters/{id}/members/import-org`、`GET /api/rosters/{id}/export`、`GET /api/rosters/{id}/usage`。

---

## 5. RFC 9457 Problem Details 错误信封

所有 `4xx` / `5xx` 错误统一返回 `Content-Type: application/problem+json`：

```json
{
  "type": "urn:phishguard:problem:smtp-in-use-campaigns",
  "title": "Conflict",
  "status": 409,
  "detail": "该 SMTP 账号正被 2 个演练活动使用，无法删除",
  "key": "smtp.in_use_campaigns",
  "params": {
    "count": 2
  },
  "request_id": "req_01j9..."
}
```

- 校验失败（`422 Unprocessable Entity`）额外附带 `errors`（字段名 → 本地化错误提示映射），前端 `useFieldErrors` 自动高亮对应表单控件；
- `detail` 按请求头 `Accept-Language` 自动渲染中文或英文；`key` 与 `params` 稳定不变，适合程序化判断。

---

## 6. 前后端契约与类型自动生成

PHISHGUARD 通过自动化测试保证 HTTP 路由表、前端端点定义与 TypeScript 类型严格零漂移：

1. **后端 DTO → 前端 TS 类型**：修改后端 `dto` 或 `domain` 结构后，执行：
   ```bash
   cd backend
   go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts
   ```
   `go test ./internal/genapitypes` 中的 `TestGeneratedFileIsFresh` 会在文件漂移时直接失败。
2. **前后端路由一致性**：`backend/internal/api` 的 `TestFrontendEndpointsMatchRoutes` 会解析 `frontend/src/api/endpoints.ts`，校验每条前端调用的方法与路径都在后端 `server_routes.go` 中真实注册。
3. **前后端共享 DTO**：HTTP 接口与 MCP 服务端（[mcp.md](mcp.md)）共用同一套校验与业务服务层，不维护重复的影子校验逻辑。
