# i18n 与时间架构

本文描述当前管理 API、受害者页面和前端共同遵守的错误与时间契约。HTTP 字段的完整定义见 [api-contract.md](api-contract.md)，数据库升级与备份见 [backup-restore.md](backup-restore.md)。

## 1. 错误与文案

### 1.1 领域值

具名消息由 `pkg/msg` 表达：

```go
type Message struct {
    Key    Key
    Params Params
}
```

- `Key` 是稳定的词典标识，不包含具体语言。
- `Params` 使用具名参数；值可以是字符串、数字、布尔值或它们的数组。
- 业务代码传递消息及其参数，不把某种语言的成品文案当作领域值。
- 机器分支使用 Problem Details 的 HTTP 状态、`code`、`type` 或 `key`，不解析 `detail` 文本。

### 1.2 管理 API

管理 API 的错误使用 `application/problem+json`，核心字段包括：

```json
{
  "type": "urn:fishtool:problem:campaign-resume-has-unplanned",
  "title": "Conflict",
  "status": 409,
  "detail": "人类可读说明",
  "request_id": "req_abc123",
  "code": "CONFLICT",
  "key": "campaign.resume_has_unplanned",
  "params": { "count": 3 }
}
```

- `detail` 是安全的人类可读说明，不承担程序分支。
- `key + params` 是细粒度展示契约。
- `fields` 携带 422 字段级校验键。
- `request_id` 与响应头 `X-Request-ID` 一致。
- 内部错误不向客户端返回 SQL、堆栈、驱动原始错误或秘密。

### 1.3 前端渲染

`frontend/src/api/client.ts` 将服务端错误解析为 `ApiError`，保留 `serverKey`、`serverParams`、`problemType`、`requestId` 和字段错误。

- 前端优先用 `server.<key>` 词典条目和具名参数渲染；`serverMirrors.test.ts` 守卫所有 `server.*` 镜像键真实存在于后端词典中，防止漂移。
- 词典未覆盖时使用服务端 `detail`，再按错误类别使用通用兜底。
- 界面不直接展示未解析的内部 key。
- `Accept-Language` 跟随控制台语言；文件下载等导航请求使用 `?lang=`。

### 1.4 服务端渲染

受害者页面、邮件、PDF 和 CSV 等由服务端输出的内容使用显式语言调用 `i18n.Render(lang, message)`。请求语言在 HTTP 边缘解析，不作为领域层的隐式依赖。

词典位于 `backend/pkg/i18n/translations/`：

| 文件 | 用途 | 插值 |
|---|---|---|
| `zh.json` / `en.json` | 客户端契约与受害者页面 | `{name}` |
| `server.zh.json` / `server.en.json` | PDF、CSV、邮件等服务端输出 | `%s` / `%d` 等格式 |

目录测试检查中英文键集合、参数和占位符的一致性。

## 2. 时间契约

### 2.1 唯一瞬时形态

`backend/internal/doctime.Instant` 包装 `time.Time`，存储与线路形态均为 Unix 毫秒：

| 层 | 形态 |
|---|---|
| SQLite | `INTEGER`，UTC Unix 毫秒 |
| JSON | 数字；未设置为 `null` |
| Go 内存 | `time.Time`，可携带用于日历分桶的 location |
| 前端普通时间字段 | `MillisTime = number \| null` |

零值表示“无瞬时”，不表示 Unix epoch。瞬时比较和排序使用整数运算，不依赖格式化文本或部署时区。

### 2.2 默认时区与日历分桶

全栈人类可读时间与日历边界**默认统一采用 UTC+8（`Asia/Shanghai`，无夏令时）**：

- 服务端启动时读取 `config.toml` 的 `timezone`（默认 `"Asia/Shanghai"`，空值或兜底使用 `util.ChinaLoc` 即固定 `UTC+8`），由 `util.Location()` / `util.Now()` 提供；Docker 镜像同步设置 `ENV TZ=Asia/Shanghai`。
- “哪一天”是日历问题，不是瞬时问题。需要按日或按月聚合的事件表使用显式 `<name>_date` 列，格式为 `YYYY-MM-DD`：
  - 时间戳和日期桶来自同一次时钟读数。
  - 日期桶按写入时的部署时区（默认 UTC+8）计算。
  - 聚合查询读取日期桶列，不对整数时间戳使用 `substr`、`date` 或 `julianday`。
  - 修改部署时区不改变已存瞬时的数值，也不重写已存日期桶；它只影响之后写入行的日历分桶。
- 发送池成员的每日上限（`daily_cap`）按部署时区日历日（默认 UTC+8 `00:00`）归零，避免按 UTC 零点在北京时间早 `08:00` 提前重置。
- CSV 单元格（`response.CSVTime`）、PDF 报表、以及导出压缩包/CSV 文件名时间戳均统一输出为部署时区（默认 UTC+8）墙钟时间。

### 2.3 排程

`scheduled_at`、发送任务 `run_at` 等排程字段使用瞬时。`batch_schedule` 是运营者编写的 JSON 批次计划，无时区偏移的墙钟字符串按服务端部署时区（默认 UTC+8）解析并在派发任务时转换为整数毫秒瞬时；前端提交的定时时间统一携带显式 `+08:00` 偏移（如 `2026-11-20T09:00:00+08:00`）。

### 2.4 前端展示与输入

少数端点直接返回预格式化的展示文本，而不是领域瞬时：运维快照的运行时间、站点预览过期时间和截图展示时间。这些字段在前端保持 `string`，其余普通时间字段使用 `MillisTime`。

- **`frontend`**：时间格式化与调度转换统一经 [format.ts](../frontend/src/lib/format.ts)（含 `DateTimePicker` 日历/快捷预设与审计日期筛选），固定按 **UTC+8（`+08:00`）** 展示与解析，不依赖浏览器系统时区。涉及时间算术时必须保留“未设置”状态，不能把 `null` 当作 0 参与计算。

## 3. 前后端类型

`backend/internal/genapitypes` 从显式 Registry 中的 Go wire 类型生成前后端契约文件，生成物提交到仓库并由单测守卫新鲜度：

- `frontend`：`go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts`（`v3_test.go` 校验漂移；另有 `internal/api/TestFrontendEndpointsMatchRoutes` 逐条核对 `frontend` 端点表与真实 Go `ServeMux`）。

新增 wire 类型需要显式加入对应 Registry。

## 4. 数据库结构与增量迁移

数据库由单一权威定义 `backend/internal/store/sqlite/migrations/schema.sql` 与追加式增量迁移列表（`backend/internal/store/sqlite/migrate.go`）共同维护：

- 空库在一个事务中执行完整 `schema.sql`、记录当前全部迁移版本至 `schema_migrations`、写入内容 SHA-256 印章至 `schema_stamp` 并校验外键；
- 存量库（`v2.12.0+`）启动时核对 `schema_migrations` / 已知历史基线印章，自动按序执行未应用的增量迁移（当前 `v1 → v11`）并更新印章与运行时性能索引（`perf_indexes`）；
- 检测到未知或损坏的结构印章时拒绝启动，保护数据一致性；
- `TestBaselineSchemaMatchesFullMigrationPath` 持续守卫「从基线逐版迁移」与「全新 `schema.sql` 建库」得到完全等价的表结构与索引。

## 5. 核心不变量

1. 错误领域值是 `key + params`，文案只在输出边界渲染。
2. 普通瞬时只有 UTC 整数毫秒一种存储和线路形态，`null` 表示未设置。
3. 日历聚合只读物化的日期桶列。
4. 时区只影响展示和未来日期桶，不重释已存瞬时。
5. schema、生成类型和词典由测试守住一致性。
