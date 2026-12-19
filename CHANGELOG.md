# 更新日志

本文件记录面向使用者的显著变更。内部重构与测试调整不逐一列出。

## v2.16.0（2026-12-19）

### 状态感知指挥台、演练链路健康拓扑与素材包迁移
- **仪表盘状态感知指挥台（[DashboardCommandDeck.tsx](frontend/src/modules/dashboard/DashboardCommandDeck.tsx)）**：有运行中演练时首屏自动置顶实时脉冲条（发送进度、最新 3 条命中事件、一键进入作战室 / 一键暂停）；空窗与筹备期自动切换为快速发起入口、高危部门 Top 3 与历史中招率走势，由新增部分索引 `idx_perf_ce_recent_hits` 支撑毫秒级查询。
- **演练详情 5 节点链路健康拓扑条（[CampaignPipelineTopology.tsx](frontend/src/modules/campaigns/CampaignPipelineTopology.tsx)）**：在演练详情顶部可视化展示「发件通道 → 投递队列 → 托管站点 → 场景流转 → 追踪/回调」红/黄/绿健康状态，支持 SSE 实时联动与点击异常节点直达修复位置。
- **整套演练素材包（`.pgbundle`）导入导出**：新增 `GET /api/campaigns/{id}/bundle` 与 `POST /api/campaigns/bundle/import` 及前端弹窗 [CampaignBundleImportModal.tsx](frontend/src/modules/campaigns/CampaignBundleImportModal.tsx)，一键打包迁移「邮件模板 + 场景流程 + 动态附件模板 + 站点静态资源」并自动剥离受众与敏感凭据。
- **自定义内网 / 出口 CIDR 地域映射**：支持在离线 GeoIP 库之上按最长前缀匹配配置企业内网/办公区网段标签，全局贯通 GeoIP 查询、SOC 作战大屏、表单提交溯源、系统设置与 MCP 工具。

### MCP 精简发现模式、工具面重构与 Agent 易用性升级（19 组 / 245 工具）
- **MCP 2025-06-18 协议与默认 Compact 精简发现模式**：完整兼容 MCP `2025-06-18` / `2025-03-26` / `2024-11-05`、`?groups=...` 客户端分组收窄、内置权威文档资源（`resources/list`）与标准化提示词（`prompts/list`）、同源 `Origin` 校验以及 `256 KiB` 二进制上下文保护上限；控制台接入片段默认推荐 `?mode=compact`，仅直出最多 6 个高频入口（`mcp_search_tools`、`mcp_invoke_tool`、`drill_overview`、`campaign_summary`、`campaign_debrief` 与读写令牌可见的 `audience_prepare_roster`），节省约 97% 上下文 Token。
- **工具精简与高杠杆组合工作流**：裁剪 27 个冗余/控制台专属/高危宿主放宽工具（`269 → 245`），新增 `campaigns_report_json`（结构化 JSON 报告）、`campaign_debrief`（1 次调用返回结构化报告 + 自动脱敏表单提交）与 `audience_prepare_roster`（1 次调用完成人员入库、组织路径建树、名单版本创建与发布）；并发化 `drill_overview` / `campaign_summary`；`mcp_search_tools` 支持中英文同义词相关性排序搜索与智能 Schema 裁剪（≤5 项自动带 Schema，>5 项默认省略）；`parseArgs` 报错自动附带允许参数与扁平字段列表，助力 Agent 1 轮自修复。

### 动态追踪文档附件（PDF / DOCX / ICS）
- **逐目标动态生成追踪附件（SQLite v8 · `internal/service/docgen`）**：附件库在原有静态文件之上新增三大动态追踪载体，发信与分发阶段为每名目标实时渲染专属副本并接入既有 `/r/<token>` 与 `/qr/<token>` 归因链：
  - **动态追踪 PDF（`pdf_doc`）**：内置 4 套企业视觉主题（`official_notice` / `it_guide` / `finance_check` / `security_alert`），支持 `{{.DisplayName}}` / `{{.OrgName}}` / `{{.Email}}` 插值、可点击追踪按钮、明文链接及矢量二维码内嵌；
  - **动态追踪 Word 模板（`docx_template`）**：上传自有 `.docx` 后自动扫描文档与外部超链接关系（`.rels`）中的占位符与二维码替换槽位，投递时无损替换生成每人独立文档；
  - **动态追踪日程邀请（`ics_invite`）**：按 RFC 5545 生成 `.ics` 会议邀请附件，支持自定义会议主题、议程、专属签到/入会追踪链接（`{{.ClickURL}}`）与 `VALARM` 会前提醒。
- **在线预览与全链路接入**：新增 `POST /api/attachments/dynamic`、`POST /api/attachments/{id}/preview` 与 MCP 工具 `attachments_create_dynamic`；控制台附件库重构为双入口（「上传附件」+「新建追踪文档」），支持实时样本预览、元数据编辑与 DOCX 静态/动态模式一键切换。

### 服务端可选密码脱敏与站点白名单回调捕获
- **服务端密码不落盘选项（SQLite v9 · `internal/redact`）**：新增活动级与场景页面级 `redact_passwords` 开关（**新建演练默认关闭**，保留原有明文采集行为；按合规要求开启后，服务端在提交与输入事件落盘前即对密码类字段原地脱敏替换为 `[REDACTED]`，同时继续准确计数与触发流程分支/告警）。
- **站点白名单回调捕获（`site_callback_captures`）**：面向授权演练中的 **CORS 跨域外带、CSRF 跨站回执与 OAuth `redirect_url` 未校验开放重定向** 等高级演练链条，落地站点新增显式开关 + 白名单路径规则（支持精确路径 `/cb/oauth` 与前缀通配 `/cb/*`）：
  - 支持配置允许的 HTTP 方法、可选 Body 捕获（强制字节上限截断，默认 4 KiB / 上限 16 KiB）、白名单请求头捕获、自定义 CORS 响应策略（`*` / `reflect` / 指定 Origin）与捕获后重定向；
  - 内置敏感键（`password`/`token`/`secret`/`code`/`cookie`/`jwt`/`authorization` 等及自定义键）自动脱敏，支持携带 `?t=<token>` 自动归因到演练与目标、无令牌请求亦独立入表留证；
  - 站点详情新增「回调捕获」标签页（[SiteCallbacksTab.tsx](frontend/src/modules/sites/SiteCallbacksTab.tsx)）与检视抽屉，配套提供 MCP 工具 `sites_callbacks_list` / `sites_callbacks_delete` / `sites_callbacks_clear`。

### 架构模块化、数据库增量迁移与安全加固
- **增量数据库迁移（v1 → v11）与基线回归守卫**：在 `schema_stamp` 完整性校验基础上通过 `schema_migrations` 实现版本化原地增量升级，将站点配置、Cloudflare 隧道加密 Token、场景配置与发布快照从 `system_settings` 迁移至实体专属列与 `scenario_published_snapshots` 表并补齐 `site_assets` 级联删除，由 `TestBaselineSchemaMatchesFullMigrationPath` 守卫全新建库与增量迁移结构严格一致。
- **AI 落地页审美工艺与安全治理**：新增风格预设选择器（[AiStylePresetPicker.tsx](frontend/src/modules/scenarios/AiStylePresetPicker.tsx)）与系统设置三组导航变更反馈；新增 [csvutil/sanitize.go](backend/internal/csvutil/sanitize.go) 全面防御 CSV 公式注入；数据保留 `auto_cleanup` 保持**默认关闭**（后台仅执行无损维护与过期登录会话清理）。

### 全栈深度性能与内存占用优化
- **后端内存大幅瘦身与预压缩零堆直出**：
  - **SQLite 连接池与页缓存调优**：Reader 池上限收紧为 `max(4, min(8, NumCPU))`（空闲回收 5 分钟），Writer/Reader 页缓存调优为 16 MiB / 6 MiB（稳态页缓存 RSS 降至 ~40–64 MiB）；全局 `stmtCache` 扩至 512 并新增事务级 `txState` 语句缓存（上限 64）与多项热查询索引；
  - **GeoIP 与 PDF 字体零整库堆加载**：`internal/geoip` 改为 512 KiB VectorIndex + `file.ReadAt`（64 KiB 池化段缓冲 + Windows 安全热替换/删除）；PDF 字体改为 `sfnt.ParseReaderAt` 按需流式解析，轮廓缓存收紧至 4096；EXE 基底缓存增加 `48 MiB` LRU 字节上限；`mxCache` 与 `archiveOpLocks` 均改为有界/引用计数管理；
  - **运行时软内存上限**：默认启用 `debug.SetMemoryLimit(512 MiB)`（尊重 `GOMEMLIMIT`，支持 `FISHTOOL_MEM_LIMIT=512MiB|1GiB|off` 覆盖）；
  - **内嵌前端预压缩直出**：构建期并发预生成 `.br`（q11）与 `.gz`（l9）产物，服务端直接从 `embed.FS` `.rodata` 用 32 KiB 池化流输出，优先 `br > gzip > raw`，彻底消除首次请求压缩毛刺与 ~4.73 MiB 堆副本；
  - **受害者热路径与导出并发优化**：落地页 HTML 池化 Gzip-4 压缩与零拷贝脚本注入、资源先判 ETag 再读盘、异步事件写队列 8 ms 微批合并、流式分页 CSV 导出（O(1) 内存）与 6 路并发全局搜索。
- **前端 120fps 作战大屏与极致流畅度**：
  - **作战室 GPU 合成重构**：清除非合成 SVG 无限动画、高开销滤镜与多余 `will-change`，进度条改为 GPU `scaleX` 合成，数字滚动改为零重渲染 DOM ref `AnimatedNumber`，粒子 Canvas 批量绘制，标签页切后台自动暂停 rAF/定时器/SSE 刷新；
  - **编辑器、表格与首屏包体瘦身**：稳定 `DataTable` 行回调使 `React.memo` 全站生效；编辑器撤销栈增加 2 MiB 字节上限、草稿改用双 FNV-1a 指纹、AI 流式 chunk 合并防抖；解耦登录页与重型覆盖层依赖，首屏仅预加载 8 个文件（约 136 KB Brotli）。
