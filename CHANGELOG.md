# 更新日志

本文件记录面向使用者的显著变更。内部重构与测试调整不逐一列出。

## v2.19.0（2026-12-29）

### Payload Builder v4、多文件 C++17 工作区 IDE 与加密回连遥测全面重构
- **四类不可变版本化载荷资源（SQLite v4–v7 迁移）**：重构旧版载荷构建与信标模块为 `BehaviorProfile`、`TransportProfile`（含 `@v1` 只读内置预设）、`PackagingProfile` 与 `BuildRecipe`；全量支持不可变 Revision、JSON-Pointer Diff、Restore 与乐观锁，配套 Draft 2020-12 Schema 与共享 Go/C++ 确定性测试向量。
- **多文件 C++17 工作区 IDE 与内置/自定义共享头文件**：
  - Behavior 工作区支持在控制台以目录树浏览、新建、上传多文件/目录，自动编译多 `.cpp`/`.rc`（`windres`）/静态库 `.a`，`resources/` 目录自动作为 `RT_RCDATA` 内嵌并由自动生成的 `agent_workspace.h`（`agentws::read`/`drop_temp`）供运行时读取；
  - 新增可选内置头文件 **`agent_pdf.h`**（`agentpdf::open_workspace` / `open_relative` / `open_rcdata`，先落盘打开不阻塞网络，无阅读器时 Explorer 兜底）及可持久化的自定义共享头文件库（`/api/builder/headers`）；
  - 三层内容寻址缓存（L0 编译 / L1 PE 外观与资源打包 / L2 逐目标 256 KiB TLV `AGENTCFG` 内存注入），改传输/端点/密钥/`resources/` 均实现 `compile_ms == 0` 零重编译；配方默认解析最新 Profile 修订并提供 3 步新手引导与封装预设。
- **ECDH P-256 信封 v4 协议与按单次回调遥测视图**：
  - 升级外层信封至 `0x04`（ECDH P-256 + HKDF-SHA256 + AES-256-GCM 完整头 AAD）与三种 `TransportCodec`（`raw`/`json_b64`/`form_b64`），单事务 64 帧滑动窗口防重放，支持密钥环查看/轮换/引用保护删除（`data/beacon_keys/`）；
  - 修复 Windows 高 DPI 缩放屏幕截屏不全问题（`agent_win.h` 启用 Per-Monitor DPI 感知与 `CAPTUREBLT`），支持 `.json` 证据与入库 SSE 实时推送；
  - 反连中心新增「按单次回调」主视图、`GET /api/telemetry/runs/{id}` 单次回调详情、按 `listener_id`/`q`/`run_id` 筛选与关联目标标签展示，支持 Evidence CAS 配额/Pin 与服务端 `HostResolver` 主机归并。

### 演练工作台体验升级与全仓统一命名为 PHISHGUARD
- **演练与素材管理体验重构**：新增演练编号（`campaigns.code`）与汇总指标条、可折叠侧栏与 5 节点拓扑条、合并目标状态标签页与发送日志/排程队列、升级风险诊断卡片与归因视图；模板列表默认展示邮件主题并新增特征与引用列；统一 SMTP 速率物理护栏并把按部门定向路由（`sender_routes`）下沉至演练活动配置。
- **全仓统一命名至 PHISHGUARD**：Go 模块名、主二进制（`phishguard`）、默认数据库（`phishguard.db`，保留 `fishtool.db` 自动回退兼容与旧 `fishtool:` AAD 解密回退）、Cookie、环境变量（`PHISHGUARD_*`）、Prometheus 指标、Problem Details URN 及 MCP Server 名称全部统一为 `PHISHGUARD`。

### MCP 工具面扩展至 19 组 / 277 工具与 Round-4 安全加固
- **补齐反连与载荷构建 MCP 工具**：新增 `beacon_runs_get` 及 `beacon_runs_list`（`listener_id`/`q`）、`beacon_observations_list`/`beacon_evidence_list`（`run_id`）筛选参数；新增 `builder_headers_list/create/update/delete` 与 `builder_keyring_list/rotate/delete`（轮换/删除强制 `confirm: true`），同步增强 `?mode=compact` 双语检索与 `phishguard://guides/builder-v4` 内置指南。
- **Round-4 审计加固**：移除 MCP 内部缓存与异步延迟确保配置关闭/令牌撤销零延迟生效；扩展敏感表单与事件出口脱敏覆盖全部直调工具；新增 `slowCallSem` 慢工具并发隔离、`idemOverflowed` 大响应幂等防重与 `audience_prepare_roster` 按令牌隔离的跨步幂等键。

## v2.18.0（2026-12-23）

### 端到端性能重构（S0–S3）与页面停留时长统计
- **演练目标统计物化与停留时长（`dwell_ms`）展示**：漏斗计数与页面停留时长直接物化至 `campaign_targets`；活动记录表、目标时间线抽屉及统计 CSV 导出均新增多语言**停留时长**展示，支持勾选导出与全量导出。
- **受害者热路径与 `runtime.js` 瘦身**：`flow/runtime.js` 全面改为外置内容寻址资产 `/assets/_rt.<hash>.js`（长效缓存）+ 精简 JSON 配置初始化；页面不可见时自动暂停心跳，并在隐藏/离开/提交或每 60 秒汇总上报累计 `active_ms` 与去重字段集合（保留含值 `input_blurred` 遥测），显著降低高频事件写放大。
- **SQLite、发信与推送优化**：优化 SQLite 写批与热点索引、收敛 `Dashboard` 冗余全库聚合查询、`mailer` 统一会话发信循环并改用 `Singleflight` 消除重复 MX 查询、SSE 推送批合并与大列表虚拟滚动优化。

### 启动控制台体验重构与全栈代码精简（净删 1,858 行）
- **控制台启动横幅与 Windows 交互体验**：重设计启动横幅布局，自动过滤虚拟网卡地址（WSL/Hyper-V/Docker/VPN 保留真实局域网 IP），优化 Windows 终端编码与回车隐藏后台运行体验。
- **全栈冗余与旧兼容清理**：
  - 彻底移除站级遗留 `site_services.track_behaviors`、`overlayArchivedFunnel`、僵尸软删除（`scenarios`/`scenario_transitions` 改为硬删）及 7 个只写不读的 Schema 列；
  - 消除 6 个冗余/零调用 HTTP 端点、`s.mux` 重复注册的 ~180 条路由、33 个冗余 Store 子接口及 MCP 影子 DTO；
  - 清理前端废弃 `/org` 别名路由、旧 `page_type`、本地画布坐标覆盖及多余工具副本，统一提取共享图表曲线/脱敏/存储 Hook。
- **5 处隐蔽缺陷修复**：修复匿名页渲染缓存键跨站碰撞、`Accept-Encoding: gzip;q=0` 误下发压缩（统一 `q=` 权重解析并同步支持 `Accept-Language`）、报告超限错误占位符乱码、MCP 提示词旧版 `pipeline` 示例、以及明暗主题切换时色块边框失配。

### 发布包体验升级
- **GitHub Release 完整开箱发布包**：各平台发布包（`.zip` / `.tar.gz`）除单文件二进制外，现随包内置 `START-HERE.txt`、`README.md` / `README_EN.md`、`CHANGELOG.md`、`LICENSE`、`SECURITY.md`、完整 `docs/` 手册、`skills/phishguard-mcp-ops/` Agent Skill 与离线应急改密脚本 `scripts/change-admin-password.py`，下载解压即可上手。

## v2.17.0（2026-12-23）

### 发信调度独立并发、入口链接与严格会话传输
- **SMTP 发送池独立并发与严格组织定向路由**：每个发件账号按各自独立间隔并行调度，互不阻塞；支持单账号配额与加权独立流水线，且按组织定向路由时严格隔离，单账号熔断后不会将对应组织收件人漂移至其他账号发送。
- **可编程入口链接格式与严格会话隔离**：托管站点支持自定义入口链接格式，并可选 **Cookie 模式** 或 **URL 参数模式** 进行站内会话传输；邮件首跳统一兼容，站内会话按所选模式严格隔离。
- **发前隔离金丝雀验收（Canary）**：新增演练启动前独立金丝雀测试，支持实时追踪送达、打开、点击等链路遥测并通过 `campaign.canary` SSE 实时推送，避免轮询开销。
- **目标批量重发**：新增 `POST /api/campaigns/{id}/targets/batch-resend` 单请求批量重发接口，替代前端逐条循环调用。

### 场景沙箱自动预演、签名离线升级与预览体验升级
- **多页场景纯内存沙箱自动预演**：场景编辑器新增交互式沙箱自动演示（含虚拟光标与严格 CSP 哈希校验），无需绑定托管站点即可完整验收多步分支、反馈与表单流转。
- **Ed25519 签名 `.pgupdate` 离线原地升级**：内置 `cmd/packupdate` 签名打包工具与服务端校验/暂存/SQLite 备份/原子替换升级流程，控制台系统设置提供版本检查、备份列表与一键应用入口。
- **分屏实时预览与画廊视图**：邮件模板、多页场景与演练素材中心统一支持可折叠分屏实时预览与画廊卡片视图，场景目录画廊新增 `entry_html` 内联预览彻底消除 N+1 请求；移除动态文档附件生成模块，聚焦静态附件与 EXE 载荷管线。

### 全栈去兼容重构、架构精简与性能跃升（净删 8,400+ 行冗余）
- **SQLite 全新 Schema 与高频查询优化**：将历史增量迁移与兼容分支收敛至全新统一 `schema.sql`（纯毫秒时间戳与严格约束），新增复合索引、优化写锁粒度并修复多轮深度审计发现的并发与边界缺陷（全量 `go test` 与核心 7 包 `-race` 全绿）。
- **API / MCP 契约与类型生成收口**：统一 HTTP/MCP 共享 DTO，补全 `genapitypes` 覆盖全部新增接口，完善 `ReadCache` 精准失效与单飞防击穿。
- **前端首屏极致瘦身与渲染优化**：
  - 默认生产构建关闭 sourcemap（`dist/` 体积由 ~14.4 MB 降至 **3.6 MB**，支持 `VITE_SOURCEMAP=1` 按需开启）；
  - 3,878 条中英文文案按路由拆分为 9 个互斥命名空间并随路由懒加载，首屏 i18n 加载由 ~265 KB 降至 **28 KB**（降幅约 89%）；
  - `@codemirror/theme-one-dark` 仅暗色模式按需加载，细化 `radix-layer` / `ds-primitives` / `ds-overlays` 拆包；
  - 修复画廊卡片 `React.memo()`、记忆化内联表格 `columns` 与选项数组、防抖大列表搜索与元数据解析，死导出检查扩展至 `src/modules/` 且 allowlist 归零。

> ⚠️ **升级说明**：`v2.17.0` 移除了旧版本数据库增量迁移与历史兼容层，建议全新建库部署；如需保留旧数据请先通过导出的模板/场景/素材包或归档快照完成迁移。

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
