# 架构约定：多语言、时间语义、类型生成与数据库基线

本文档记录 PHISHGUARD 贯穿前后端的核心工程约定，帮助二次开发者与维护者保持代码一致性。

---

## 1. 双语架构与服务端错误镜像

### 后端（`backend/pkg/i18n/` & `backend/pkg/msg/`）
- 所有面向客户端的业务错误通过 `msg.M(key, params)` 构造结构化消息键，由 HTTP 错误中间件按请求头 `Accept-Language`（支持 `q=` 权重解析）渲染为简体中文（`zh.json`）或英文（`en.json`），最终以 RFC 9457 `application/problem+json` 返回。
- 错误响应始终携带稳定的 `key` 与 `params`，供前端或自动化客户端按机器语义处理。

### 前端（`frontend/src/i18n/`）
- 文案拆分为 **9 个按路由懒加载的命名空间分片**（`core` / `campaign` / `audience` / `templates` / `scenarios` / `sites` / `smtp` / `builder` / `settings`），分别位于 `frontend/src/i18n/chunks/zh-CN/` 与 `en-US/`，显著降低首屏加载体积。
- **质量守卫测试**：
  - `frontend/src/i18n/i18n.test.ts`：校验中英文键集合完全一致、占位符匹配，并静态扫描 `frontend/src/` 确保**零未引用死文案键**；
  - `frontend/src/i18n/serverMirrors.test.ts`：校验前端 `server.*` 错误镜像键与后端 `pkg/contract/keys.go` 及翻译文件保持同步。

---

## 2. 时间表示与时区边界

- **内部存储与 API 传输**：全部持久化时间戳统一使用 **UTC Unix 毫秒整数**（后端类型为 `doctime.Instant`，未发生时序列化为 `null`；前端生成类型为 `MillisTime = number | null`）。
- **外部输入解析**：预约发信等接口接收标准 RFC 3339 字符串，服务端解析后转存 UTC 毫秒。
- **日历统计与展示时区**：
  - 部署实例默认时区为 **`Asia/Shanghai`（UTC+8）**，可在 `data/config.toml` 的 `timezone` 字段（或容器 `TZ` 环境变量）调整；
  - 控制台趋势图按日分桶（`*_date`）、SMTP 账号 `daily_cap` 每日清零边界以及导出的日期字段，均严格按配置时区日切，避免跨午夜错位；
  - 前端统一通过 `frontend/src/lib/format.ts`（`formatDateTime`、`formatRelativeTime`、`toDatetimeLocalValue`、`toRFC3339`）进行格式化与本地表单双向转换。

---

## 3. SQLite 架构与统一基线

- **纯 Go 零 CGO 驱动**：基于 `modernc.org/sqlite`，启用 WAL 日志模式、**读写分离连接池**（1 个 Writer 连接 + `max(4, min(8, NumCPU))` 个 Reader 连接，5 分钟空闲回收）、后台非阻塞 `PASSIVE` WAL Checkpointer 与 `PRAGMA auto_vacuum = INCREMENTAL`。
- **统一基线 Schema**：全新建库直接执行 `backend/internal/store/sqlite/migrations/schema.sql`（当前版本 `version = 1`），通过 `schema_migrations` 与 `schema_stamp` 保障数据库结构完整性；全部主键与外键均开启 `PRAGMA foreign_keys = ON`。
- **写放大控制**：落地页高频访问日志、心跳停留时长与首次追踪事件经 `sitehost` 异步微批队列（8 ms 聚合窗口）在单事务内批量提交；大列表导出（CSV / 归档 NDJSON）采用游标分页流式写出，内存恒定 O(1)。
- **软内存限制**：运行时默认设置 `512 MiB` 软内存上限（尊重 `GOMEMLIMIT` 或 `PHISHGUARD_MEM_LIMIT` 覆盖）。

---

## 4. 前后端类型契约与前端工程结构

- **技术栈**：Go `1.25.0`；前端 React `19.2` + TypeScript `6.0` + Vite `8.0` + Tailwind CSS `4.3` + TanStack Query `5` + React Router `7` + Vitest `4`。
- **单源类型生成**：`backend/cmd/genapitypes` 反射后端 DTO 与枚举（含 `WEBHOOK_EVENT_TYPES`、`SSE_EVENT_TYPES`、`MCP_GROUPS` 等）输出 `frontend/src/api/generated.ts`；配合 `TestGeneratedFileIsFresh` 与 `TestFrontendEndpointsMatchRoutes` 构成编译期到路由期的闭环守卫。
- **前端内嵌预压缩**：`npm run build:embed` 产物输出至 `backend/internal/frontend/frontend_dist` 并并发预生成 `.br` 与 `.gz` 静态文件，Go 服务端直接从 `embed.FS` 流式返回（`br > gzip > raw`）。
- **零死导出门禁**：
  - 后端：`backend/internal/astcheck` 自动拦截不可达导出符号；
  - 前端：`npm run check:dead-exports`（`frontend/scripts/check-unused-exports.mjs`）静态扫描全量模块与设计系统，保持 0 死导出。
- **版本一致性**：根目录 `VERSION`（当前 `2.20.0`）为唯一版本真源，通过 `node deploy/scripts/sync-version.mjs` 同步至前后端版本文件与 `README.md` / `README_EN.md`（由 `go test ./internal/version` 中的 `TestVersionConsistency` 守卫）。
