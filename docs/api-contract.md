# API 契约：请求与响应规范

适用范围：管理 API（`/api/**`）。受害者侧接口（`/flow/`、`/event/`、`/qr/`、站点托管页）
与 Beacon/C2 二进制协议有各自的极简契约，**不**套用本文件规则。

核心原则一句话：**统一命名、错误、分页、并发与幂等规则；保留各业务自己的类型化数据。
统一契约，不追求所有报文长得一模一样。**

## 1. 请求

### 1.1 公共规则

- JSON 字段 snake_case；ID 是不透明字符串；枚举是稳定字符串。
- 时间戳字段以 UTC 毫秒整数传输（与存储一致）；日期标签（如 `month=YYYY-MM`、`from`/`to=YYYY-MM-DD`）与无偏移排程墙钟输入按部署时区（默认 **UTC+8 / `Asia/Shanghai`**）解释，前端定时提交优先携带显式 `+08:00` 偏移（RFC3339）。
- 查询过滤、分页、排序放 URL 参数；创建/编辑/业务命令放各自的 JSON 对象，
  不接受"整个数据库行"式的更新 DTO。
- 文件上传（CSV 导入、附件）走 multipart/原始字节，不把文件内容塞进 JSON；CSV 导入用
  `POST /api/persons/import-csv`（file 字段 + roster_name 等 form 值），服务端解析并返回逐行诊断。
- 不使用 `{ "data": … }` 通用外壳，不建设 `{ "action": …, "params": … }` 万能接口。
- 身份从认证上下文取得，不信任请求体里的 actor 字段；路径 ID 与正文 ID 不重复表达。

### 1.2 缺省、null、空字符串

更新请求的三值语义：

| 取值 | 语义 |
|---|---|
| 字段缺省 | 不修改 |
| `""`（空字符串） | 显式清空该字段 |
| `null` | 一律 422 拒绝（当前契约没有可空字段） |

存储层中的 `''` 哨兵不改变 API 层的三值语义。

### 1.3 并发、幂等与追踪

| 标识 | 作用 | 现状 |
|---|---|---|
| `expected_revision` / 版本号 | 防并发编辑互相覆盖 | 已接入 campaign/smtp/template（值=updated_at 毫秒，0=不校验）、builder 四类资源（值=整数 revision，冲突返回 409）；批次排程另有 `schedule_version` |
| `command_id` | 昂贵非幂等命令的重复提交回放 | 已接入 send / persons import(-csv) / builder build；进程内 TTL，重启失效（持久 exactly-once 由任务系统承担） |
| `X-Request-ID` | 一次 HTTP 交换的诊断关联；不承担幂等 | 已实现（中间件生成/回显，错误体携带） |

两者不混用：编辑冲突是"状态变了"，用版本号；重复提交是"同一个命令发了两次"，用
command_id。浏览器超时不证明命令未执行，客户端不得自动用新 command_id 重做。

## 2. 成功响应

按业务类型分形，不做万能外壳：

| 类型 | 形状 |
|---|---|
| 单资源 | 直接返回类型化对象（200/201），无 `success:true` 之类的包装 |
| 分页集合 | `{ "data": [], "total": n, "page": 1, "page_size": n }`；page 从 1 起；空集为 `[]` 不为 null |
| 业务命令 | 返回类型化结果（导入计数、precheck 项、版本对象），不只返回"操作成功" |
| 后台任务 | 202 + 任务身份/状态快照；202 只承诺"已接纳"（如 `POST /api/campaigns/{id}/send`、`POST /api/settings/geoip/download`） |
| 无返回内容 | 204，无正文 |
| 文件/流 | 保留各自协议（CSV 带 BOM 与 Content-Disposition、演练报告 `GET /api/campaigns/{id}/report?format=pdf\|html\|docx\|json\|svg` 及 `&inline=1` 沙箱预览、SQLite 快照备份、SSE 事件流），不包进 JSON |

## 3. 错误响应（RFC 9457 Problem Details）

所有 `/api/**` 错误的 `Content-Type` 为 `application/problem+json`，由
`internal/api/response` 单一出口产出。示例：

```json
{
  "type": "urn:phishguard:problem:roster-version-in-use",
  "title": "Conflict",
  "status": 409,
  "detail": "该版本已被 3 个活动目标登记引用…",
  "request_id": "req_abc123",
  "code": "CONFLICT",
  "key": "roster.version_in_use",
  "params": { "count": 3 }
}
```

| 字段 | 契约 |
|---|---|
| `type` | 稳定问题身份。**派生而非手工维护**：有 `key` 时取 key，否则取 `code`，kebab-case 化为 `urn:phishguard:problem:<slug>`。只维护一个标识，URI 永远与它一致 |
| `title` | 每类问题固定不变（HTTP 状态文本），locale 无关；不要按实例拼 |
| `status` | 与 HTTP 状态一致；客户端分支判断用 HTTP 状态 |
| `detail` | 安全、本次实例化的人类可读说明；不用于程序分支 |
| `request_id` | 与响应头 `X-Request-ID` 一致 |
| `code` | 粗粒度状态类（`NOT_FOUND` / `CONFLICT` / `VALIDATION_ERROR` 等 10 个），用于粗分支 |
| `key` + `params` | **细粒度机器契约**：客户端用自己的字典渲染 key（前端 `ApiError.serverKey`），不解析 detail 文字 |
| `fields` | 422 逐字段错误：字段路径 → 本地化键列表 |
| `message` | **已废弃**的 `detail` 别名，供 MCP/脚本客户端读取 |

规则：

- 业务可加类型化扩展（如发送前检查的 400 附 `items/ready/blockers/warnings`），但不得
  覆盖或省略核心字段。
- 内部错误统一脱敏：SQL、堆栈、原始驱动错误、秘密不返回客户端，只留日志与 request_id。
- 默认拒绝与不泄露路由存在性：未认证的 `/api/**` 请求（含未知路径与错误方法）统一由 `apiGate` 返回 401，不泄露路由是否存在；认证通过后未知路径返回 404、方法不匹配返回 405。
- 400 = 报文/结构错误；422 = 已解析但违反业务校验；409 = 版本或状态冲突；
  401/403/404/429/503 保持真实语义。不用 HTTP 200 携带业务错误码。
- 反例（不采用）：`{ "code": 0, "message": "ok", "data": … }` 全 200 外壳——把 HTTP 成败、
  业务状态、任务完成状态混在一层。

## 4. 请求追踪

`X-Request-ID` 中间件为每个请求生成（或安全回显客户端提供的）ID，写入响应头、请求
context 与日志，并出现在错误体的 `request_id`。报障时提供该 ID 即可在日志中定位单次交换。

## 5. 实现入口

- 请求解码与更新语义：`internal/api/handler/crud`。
- 并发与幂等：`expected_revision` 对 campaign/smtp/template 使用 `updated_at` 毫秒值，对 builder 版本化资源使用整数 `revision`；`command_id` 由 `internal/api/shared` 提供 15 分钟进程内登记，同键同指纹回放、同键异体 409、在途 409 + `Retry-After`，失败结果不缓存。
- CSV：`internal/csvutil` 负责编码、分隔符、跨行引号和物理行号；`POST /api/persons/import-csv` 返回逐行诊断与跳过明细。
- 契约生成：在 `backend/` 下运行 `go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts`；Registry 显式登记生成类型，`v3_test.go` 校验漂移，另有 `internal/api/TestFrontendEndpointsMatchRoutes` 守卫 `frontend` 端点表与 Go 路由面一致。
- 前端入口：`frontend/src/api/client.ts`（及 `endpoints.ts`）的错误解析，对应 `ApiError.problemType / requestId / serverKey / fields / precheck / rowErrors`。
- 后端入口：`internal/api/response` 的 `WriteAppError`、`NewEnvelope` 和 `WriteProblemExtended`。

## 6. 与 MCP 端点的关系

MCP 端点（`{adminPath}/mcp`）**不在** `/api/` 子树，因此不受本文的会话鉴权规则约束（它用 Bearer 令牌）；但它的每一次工具调用都在进程内分发到本文描述的同一批管理 API，所以：

- 响应/错误信封、更新三值语义、`expected_revision` 与分页形状对工具调用**完全一致**；工具结果 `isError=true` 时，`content[0].text` 就是本文的 problem 文档。
- **`command_id` 幂等在 MCP 层统一实现**（按令牌 + 工具名/参数指纹，见 `internal/mcp/idempotency.go`），覆盖全部变更类工具；只有 send / persons import / import-csv / builder build 在 API 层另有原生实现。
- 以下约束属于 MCP 侧、不属于本文契约：只读令牌（变更类工具直接拒绝）、`allow_sending` 发送开关（关闭时拒绝启动/排程/重发/重试与真发测试邮件，`smtp_accounts_test` 传 `validate_only: true` 探活除外）、删除类工具的 `confirm: true` 闸门、按工具组裁剪 `tools/list`。
- multipart 端点（附件上传、CSV 导入、站点静态资源、EXE PE 工具）不映射为工具——JSON 工具参数无法承载文件体。

## 依据

- [RFC 9457](https://www.rfc-editor.org/info/rfc9457)：Problem Details 字段、扩展与媒体类型。
- [RFC 9110](https://httpwg.org/specs/rfc9110.html)：202（已接受未完成）、204（无正文）等状态语义。
- 项目字段命名、幂等键分工、分页形状是本仓库的设计决定，不是 RFC 要求。
