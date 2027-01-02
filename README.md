# PHISHGUARD

**自托管的企业钓鱼演练与安全意识培训平台** · Self-hosted Enterprise Phishing Drill & Security Awareness Platform

`v2.19.0` · Go 1.25 · React 19 · 单文件二进制 · SQLite · 零外部运行时依赖

**简体中文** | [English](README_EN.md)

> ⚠️ **授权使用声明 / AUTHORIZED USE ONLY**
> 本项目仅限**已获得明确书面授权的**企业安全意识培训、内部钓鱼演练与授权红队评估使用，严禁用于任何未授权攻击或凭据窃取。使用者须自行承担全部合规与法律责任。
> **For AUTHORIZED enterprise security training, internal phishing drills, and authorized red-team assessments ONLY. Unauthorized use is strictly prohibited.**

---

## 目录

- [平台定位与核心能力](#平台定位与核心能力)
- [界面预览](#界面预览)
- [快速部署与首次演练](#快速部署与首次演练)
- [系统架构与交互链路](#系统架构与交互链路)
- [核心工程设计](#核心工程设计)
  - [1. 组织、人员与不可变名单快照](#1-组织人员与不可变名单快照)
  - [2. 发前预检、隔离金丝雀测试与 At-Most-Once 投递](#2-发前预检隔离金丝雀测试与-at-most-once-投递)
  - [3. 可编程落地站点、入口链接格式与严格会话隔离](#3-可编程落地站点入口链接格式与严格会话隔离)
  - [4. 多页交互场景引擎、沙箱自动预演与表单脱敏](#4-多页交互场景引擎沙箱自动预演与表单脱敏)
  - [5. SOC 实时作战指挥大屏、多格式报告与冷归档](#5-soc-实时作战指挥大屏多格式报告与冷归档)
  - [6. C++ 载荷构建、v4 加密回连与遥测归因](#6-c-载荷构建v4-加密回连与遥测归因)
  - [7. 内置 MCP 服务与 Agent Skill](#7-内置-mcp-服务与-agent-skill)
  - [8. 签名离线升级与性能内存治理](#8-签名离线升级与性能内存治理)
- [安全基线](#安全基线)
- [命令行、反向代理与运维维护](#命令行反向代理与运维维护)
- [技术栈、目录结构与测试](#技术栈目录结构与测试)
- [文档索引](#文档索引)
- [合规与免责声明 / Compliance & Disclaimer](#合规与免责声明--compliance--disclaimer)
- [许可证 / License](#许可证--license)

---

## 平台定位与核心能力

真实的企业安全意识演练不仅要“发出一批邮件”，还要系统性解决**防重复发信、人事变动不污染历史报表、安全网关预扫降噪、多步骤交互流程还原、合规脱敏归档**等工程难题。

**PHISHGUARD** 将完整的演练闭环打包为单个纯 Go 二进制（通过 `go:embed` 内嵌预压缩 React 19 控制台，底层采用纯 Go SQLite，零外部数据库或中间件依赖）：

| 模块 | 核心能力 |
| :--- | :--- |
| **受众治理** | 多级组织树、人员/邮箱解耦、带时间窗的部门归属、不可变版本化名单与 Diff、入池快照冻结、跨演练个人风险画像 |
| **模板与多页场景** | 可视化 React Flow 状态机（6 类页面 / 4 类触发器 / 布尔表达式树）、快照零停机热发布、纯内存沙箱 + 虚拟光标自动预演、模板中心与分屏实时预览 |
| **可编程落地站点** | 独立端口 HTTP/HTTPS + 可配共享域名虚拟主机、可自定义入口链接格式、**严格隔离的 Cookie / URL 会话传输**、自定义前缀/子路径挂载/响应头/兜底、白名单回调捕获（CORS/CSRF/OAuth）、CIDR/GeoIP/时间窗围栏、策略仿真器、Cloudflare Quick/Named Tunnel |
| **预检、金丝雀与投递** | 排程保存与启动上膛分离、结构化发前预检、**隔离式金丝雀测试（Canary）实时链路验收**、At-Most-Once 四阶段投递、点名/池子双模式分批波次、SMTP 发送池路由与中继连接复用 |
| **态势、报告与归档** | 1920×1080 120fps SOC 实时作战指挥大屏（抗心跳洪水聚合）、PDF / 自包含 HTML / Word (`.docx`) / JSON 四格式原生报告（严格隐藏明文口令）、SHA-256 可验证冷存储 ZIP 归档与恢复 |
| **C++ 载荷构建与回连** | 四类不可变版本化资源（Behavior/Transport/Packaging/Recipe），支持多文件 C++17 工作区 IDE、`resources/` 内嵌资源、`agent_pdf.h` 与自定义共享头文件；L0/L1/L2 内容寻址缓存、ECDH P-256 信封 v4 + 3 种 TransportCodec、按单次回调与主机双视图遥测 + Evidence CAS 配额/GC |
| **AI 自动化与运维** | 内置 Streamable HTTP MCP 服务端（19 工具组 / 277 工具、`?mode=compact` 精简发现）、配套 Agent Skill、Ed25519 签名 `.pgupdate` 离线原地升级 |

---

## 界面预览

> 截图取自本地 `v2.19.0` 演示实例（标准桌面 `1440×900` / 作战大屏 `1920×1080`，支持浅色/深色主题、深钴蓝/经典靛紫配色、三档字号与中英双语切换）。

**SOC 实时作战指挥大屏（单屏零滚动 HUD · 120fps GPU 合成 · SSE 实时推送 · 快捷键 `F` 全屏 / `P` 脱敏 / `M` 音效 / `Space` 动效 / `R` 刷新）**

![SOC 实时作战指挥大屏](docs/screenshots/14-war-room.png)

| 控制台总览 | 演练详情（5 节点拓扑 + 漏斗 + 风险诊断） |
|---|---|
| ![控制台](docs/screenshots/02-dashboard.png) | ![演练详情](docs/screenshots/04-campaign-detail.png) |

| 载荷构建台（v4 多文件 C++17 工作区 IDE） | 反连管理（按单次回调视图 + 关联目标 + 监听器） |
|---|---|
| ![载荷构建台](docs/screenshots/15-builder.png) | ![反连管理](docs/screenshots/16-beacon.png) |

| 多页场景编排与快照热发布 | 邮件模板（默认主题展示 + 分屏实时预览） |
|---|---|
| ![场景编辑器](docs/screenshots/07-scenario-editor.png) | ![邮件模板](docs/screenshots/11-templates.png) |

| 落地站点托管、入口链接与公网隧道 | 站点白名单回调捕获（CORS / CSRF / OAuth） |
|---|---|
| ![站点管理](docs/screenshots/08-sites.png) | ![站点回调捕获](docs/screenshots/10-site-callbacks.png) |

| 演练活动管理（演练编号与汇总指标条） | 多渠道分发链接与二维码 |
|---|---|
| ![演练活动](docs/screenshots/03-campaigns.png) | ![分发链接](docs/screenshots/13-distribution-links.png) |

| 组织树与受众治理 | 系统设置（MCP 19 组 / 277 工具 / 安全与更新） |
|---|---|
| ![组织架构](docs/screenshots/05-organization.png) | ![系统设置](docs/screenshots/12-settings.png) |

---

## 快速部署与首次演练

### 方式一：下载 GitHub Release 开箱即用包（推荐）

前往 [GitHub Releases](https://github.com/meeee11/phishguard/releases) 下载对应平台压缩包（Windows 为 `.zip`，Linux `amd64`/`arm64` 为 `.tar.gz`），包内已自带单文件二进制、`START-HERE.txt`、完整中英文文档（`README` / `docs/`）、MCP Agent Skill（`skills/`）与离线改密脚本，解压即可运行：

```bash
# Linux（amd64 / arm64）
tar xzf phishguard-v2.19.0-linux-amd64.tar.gz
cd phishguard-v2.19.0-linux-amd64
./phishguard

# Windows PowerShell（或直接双击解压目录中的 phishguard.exe）
Expand-Archive phishguard-v2.19.0-windows-amd64.zip -DestinationPath .
.\phishguard-v2.19.0-windows-amd64\phishguard.exe
```

> 首次启动会自动初始化 `data/` 目录，并在终端横幅打印随机管理路径（`/manage-xxxx/`）与一次性管理员账号密码；Windows 下按回车可隐藏终端窗口继续后台运行。

### 方式二：源码单文件生产构建

纯 Go（免 CGO），支持交叉编译 `linux/amd64`、`linux/arm64`、`linux/loong64`、`windows/amd64`：

```bash
# Linux / macOS（自动构建并内嵌 frontend，产物输出至 dist/）
bash deploy/scripts/build.sh
bash deploy/scripts/build.sh --goos linux --goarch amd64 -o dist/phishguard-linux

# Windows PowerShell
.\deploy\scripts\build.ps1
.\deploy\scripts\build.ps1 -TargetOS linux -TargetArch amd64
```

### 方式三：Docker / Docker Compose

```bash
# 完整镜像（含 MinGW，支持在线构建 EXE，默认 TZ=Asia/Shanghai）
docker build -f deploy/Dockerfile -t phishguard .
docker run -d -p 8080:8080 -v phishguard-data:/data phishguard

# 生产推荐：只读根文件系统 + 能力裁剪 + 资源上限
docker compose -f deploy/docker-compose.yml up -d --build
```

> 若无需在线编译 EXE，可追加 `--target runtime-slim` 构建精简镜像。

### 方式四：本地源码开发

```bash
# 1. 启动后端（首次运行自动建库并在 stderr 打印随机管理路径与初始凭据，仅显示一次）
cd backend && go run ./cmd/phishguard

# 2. 启动前端控制台（Vite :5174 自动代理 /api 至 :8080）
cd frontend && npm install && npm run dev
```

### 首次演练 8 步闭环

| 步骤 | Web 控制台操作 | 等效 MCP 工具 |
| :---: | :--- | :--- |
| 0 | 用启动横幅账号登录 `http://<host>:8080/manage-xxx/` | 启用 MCP 并签发 Bearer 令牌 |
| 1 | **受众管理**：建组织树 → CSV 导入人员并发布名单版本 | `audience_prepare_roster`（或分步 `org_units_*` / `persons_import` / `roster_version_publish`） |
| 2 | **发信配置**：新建 SMTP 账号或发送池 → 执行无损握手探活 | `smtp_accounts_create` / `smtp_accounts_test`（`validate_only: true`） |
| 3 | **邮件模板**：使用 `{{.ClickURL}}`（或命名格式 `{{.ClickURL:path}}`）编写邮件 | `templates_create` / `templates_spam_check` |
| 4 | **场景编排**：拖拽构建多页流程 → 沙箱自动预演 → 静态校验 | `scenarios_create` / `scenario_pages_create` / `scenarios_validate` |
| 5 | **落地站点**：绑定场景、配置入口链接与会话模式（Cookie / URL）与 `public_url` → 启动 | `sites_create` / `sites_start` / `sites_simulate` / `sites_probe_url` |
| 6 | **预检与金丝雀验收**：新建演练并绑定名单/排程 → 预检全绿 → 向内部测试箱发金丝雀（Canary）实测全链路 | `campaigns_create` / `campaigns_precheck` / `campaigns_test_send` |
| 7 | **正式投递与复盘**：启动演练 → SOC 大屏 / 波次检视实时盯盘 → 导出 PDF / HTML / Word 报告并冷归档 | `campaigns_start` / `campaign_summary` / `campaign_debrief` / `campaigns_archive` |

---

## 系统架构与交互链路

PHISHGUARD 在运行时严格拆分**管理平面**与**演练（受害者）平面**，两者拥有独立的 HTTP 路由器与网络监听器，受害者流量在结构上无法触达任何管理接口：

```text
┌───────────────────────────────────────────────────────────────────────────┐
│ 管理平面（随机路径 /manage-<random>，独立监听器，支持原生 TLS / 反代）       │
│  ├── 嵌入式 Web 控制台（React 19 / SOC 大屏，SSE 实时刷新，中英双语）        │
│  ├── 管理 REST API + 字段级 Before→After 审计 + 四通道告警 + 离线签名升级    │
│  └── 内置 MCP 服务（/manage-<random>/mcp，19 工具组 / 277 工具，令牌隔离）  │
└──────────────────────────────────┬────────────────────────────────────────┘
                                   │ SQLite（WAL 单写并发读池 + 统一 schema.sql + master.key 加密 + 印章校验）
┌──────────────────────────────────▼────────────────────────────────────────┐
│ 演练引擎（每活动串行 Worker + 四阶段流水线 + 沙箱 + 金丝雀 + 报告/冷归档）    │
│  ├── 排程调度器（独立串行 Worker，全局上限 8，版本隔离）                     │
│  ├── 发送流水线（Load → Personalize → Build EXE → Deliver）                 │
│  └── 发送池路由（组织发件身份 / 失败熔断 / UTC+8 日配额 / 中继连接复用）     │
└──────────────────────────────────┬────────────────────────────────────────┘
                                   │ 独立端口 HTTP/HTTPS · 共享域名 vhost · Cloudflare Tunnel · C2 TLS
┌──────────────────────────────────▼────────────────────────────────────────┐
│ 演练平面（与管理面完全隔离，配置与 TLS 证书支持零停机原子热更新）             │
│  ├── 邮件首跳入口：/o/{tok} · /r/{tok} · /qr/{tok} · 自定义自然入口链接格式   │
│  ├── 站内严格隔离会话：Cookie 模式（HttpOnly sid + 同源 CSRF）或 URL 参数模式 │
│  ├── 访问策略与扩展：CIDR / 离线 GeoIP / 时间窗 · 子路径挂载 · 白名单回调捕获  │
│  └── 抗噪与回连：安全网关/预览机器人打标分流 · C2 多端口自签 TLS 加密帧       │
└───────────────────────────────────────────────────────────────────────────┘
```

### 访客交互全链路（支持严格 Cookie 模式与 URL 模式）

邮件首跳（`click` / `qr` 令牌）在两种模式下均兼容自然格式（如 `{entry}?state={token}`、`/sso/{token}`）与经典 `/r/{token}`、`/qr/{token}`；**首跳换发 `page` 会话后，站内所有页面与交互严格遵循站点所选会话模式，互不混用**：

```mermaid
sequenceDiagram
    autonumber
    actor U as 受演练用户
    participant S as 演练平面（落地站点 / C2）
    participant F as 流程引擎与存储（Flow / SQLite）
    participant C as 管理台（SSE / 四通道告警）

    Note over U,C: 阶段 1：邮件打开、首跳点击或扫码
    U->>S: 加载打开像素 · GET /o/{open_token}（自动注入于 </body> 前）
    S->>F: SHA-256 查缓存/库 + 扫描器识别，写入 email_opened
    F-->>C: SSE 实时刷新打开计数
    S-->>U: 200 OK（1×1 透明 GIF，HEAD 探针不计事件）

    U->>S: 首跳点击（自然格式如 /{entry}?state={click}、/sso/{click} 或 /r/{click} / /qr/{qr}）
    S->>F: IP 限流 + 站点归属校验 + 写入 link_clicked / qr_scanned，铸造会话级 page_token
    alt 站点为 Cookie 会话模式
        S-->>U: 302 Found → /{entry_path} + Set-Cookie sid={page_token} (HttpOnly, SameSite=Lax)
    else 站点为 URL 会话模式
        S-->>U: 302 Found → /{entry_path}?{url_param}={page_token}
    end

    Note over U,C: 阶段 2：落地页渲染与页内遥测（Cookie / URL 严格隔离）
    U->>S: 访问落地页 · Cookie 模式 GET /{page}（带 sid） / URL 模式 GET /{page}?{param}={tok}
    S->>F: 仅按当前模式校验 page_token 与 access_policy，创建/恢复 FlowSession，写入 page_visited
    F-->>S: 变量 HTML 转义回填 + 引用外置 /assets/_rt.<hash>.js 与 JSON 配置（绝不向 HTML 泄露会话令牌）
    S-->>U: 200 OK（渲染仿真页）

    U->>S: 失焦输入/链接点击/下载/60s 可见汇总与离开停留时长 · Cookie: POST /event（同源校验） / URL: POST /event/{tok}
    S->>F: 独立 IP 限流 + 事件白名单校验，物化停留时长 dwell_ms 与核心事件至 SQLite
    S-->>U: 204 No Content（静默响应，不暴露令牌状态）

    Note over U,C: 阶段 3：表单提交、状态流转与实时告警
    U->>S: 提交表单 · Cookie: POST /flow/submit（同源校验） / URL: POST /flow/{tok}/submit
    S->>F: 限流与 500ms 去重 + 校验当前页（过期页记 drop_events）+ 可选密码脱敏 + 写入 form_submitted
    F-->>C: 推送 SSE + 触发站内通知与飞书/企微/钉钉/Webhook 告警
    F->>F: 求值布尔条件表达式树并推进 FlowSession
    S-->>U: 200 JSON 动作指令（navigate / alert / feedback / landing / redirect / end_flow）

    opt 按钮触发或定时流转
        U->>S: Cookie: GET /flow/trigger（同源校验） / URL: GET /flow/{tok}/trigger
        S->>F: 校验当前页声明的触发器与策略，推进流程
        S-->>U: 200 JSON 下一步指令
    end

    opt 附件演练：执行逐目标 EXE 载荷
        U->>S: 加密回连 · C2 独立自签 TLS 端口（ECDH P-256 + HKDF + AES-256-GCM v4 帧）
        S->>F: 64 帧事务序号窗防重放 + 落库主机/单次回调/观测与 HiDPI 截图，经编译审计归因到 (演练, 目标)
        F-->>C: 管理台实时展示单次回调、受控主机与截图证据
    end
```

| 动作 | Cookie 模式端点（站内仅认 `sid` Cookie） | URL 模式端点（站内仅认 URL/路径令牌） | 关键防呆与安全机制 |
| :--- | :--- | :--- | :--- |
| **打开邮件** | `GET /o/{open_token}` | `GET /o/{open_token}` | `HEAD` 探针不计事件；返回 `no-store` 1×1 GIF；扫描器打标 |
| **首跳点击 / 扫码** | 自然格式（如 `/sso/{click}`、`{entry}?state={click}`）或 `/r/{click}`、`/qr/{qr}` | 同左（两种模式均支持全部首跳形式） | 无效或跨站令牌返回 `404`；`HEAD` 不消耗令牌；签发独立 `page_token` |
| **访问落地页** | `GET /{page_path}`（仅校验 `HttpOnly sid` Cookie） | `GET /{page_path}?{url_param}={tok}`（支持 `?t=`，不读 Cookie） | 校验 `access_policy` 与完结页跳转；HTML 源码绝不内联令牌 |
| **页内微交互** | `POST /event`（含 `/event/`，校验同源 + `sid` Cookie） | `POST /event/{tok}` | 跨模式路径直接 `404`；跨站请求静默丢弃；独立限流 + 16 KiB 上限 |
| **表单提交** | `POST /flow/submit`（校验同源 + `sid` Cookie） | `POST /flow/{tok}/submit` | 跨模式路径 `404`；跨站 `Origin`/`Sec-Fetch-Site` 返回 `403`；500ms 去重 + 过期页拦截 |
| **按钮 / 定时触发** | `GET /flow/trigger`（校验同源 + `sid` Cookie） | `GET /flow/{tok}/trigger` | 仅放行页面 HTML 已声明的 `button_click` 或配置好的 `auto_timer` |
| **静态资源下载** | `GET /assets/{name}`（带 `sid` Cookie + 前端事件去重） | `GET /assets/{name}?{param}={tok}&dl=1` | 客户端/服务端 2 秒窗口共享去重键，避免下载事件双计 |

> 上述内置前缀（`/o`、`/r`、`/qr`、`/flow`、`/event`、`/assets`）均可在站点「路由与入口配置」中自定义。

---

## 核心工程设计

### 1. 组织、人员与不可变名单快照

- **组织树（`org_units`）**：支持「公司 → 多级部门」任意嵌套与整棵子树迁移；存在子部门或生效成员时禁止删除。
- **人员与邮箱解耦（`persons` + `person_addresses`）**：一人可关联多条全局唯一邮箱，更换邮箱无需重建档案，跨演练风险轨迹持续关联。
- **时间窗归属（`org_unit_memberships`）**：部门归属按 `[valid_from, valid_to)` 记录，准确还原任意历史演练时点员工所在部门。
- **版本化名单与入池冻结（`roster_versions` → `campaign_targets`）**：名单每次发布生成不可变版本并支持版本 Diff；目标入池瞬间即冻结姓名、邮箱与组织路径快照，杜绝后续人事变更污染历史统计。

### 2. 发前预检、隔离金丝雀测试与 At-Most-Once 投递

- **排程保存 ≠ 启动上膛**：草稿期保存 `scheduled_at` 或手动分批 `batch_schedule` 不会隐式入队，必须通过结构化预检（区分阻塞项与非阻塞提醒，含入口链接模板格式校验、QR 容量校验、直连 MX 域冲突提示）并显式启动后才上膛。
- **隔离式金丝雀测试（Canary）**：正式开跑前可向最多 10 个内部测试邮箱发送真实追踪链接与二维码，独立写入 `campaign_canary_*` 表并通过 SSE 实时展示送达、打开、点击、扫码、访问、下载、提交与回调状态——**零污染正式演练受众与统计**。
- **At-Most-Once 四阶段流水线**：`Load → Personalize → Build EXE → Deliver`。采用任务级 CAS + 目标级持久锁；仅对邮件正文入网前的 `PreDataError` 自动重试一次，`DATA` 进入网络后绝不自动重发；异常或进程重启一律自动 `paused` 并告警，仅由操作员确认后通过「重发失败」显式回池。
- **分批排程与发送池路由**：支持立即续批、定时启动与点名/池子双语义手动波次（详见 [docs/scheduling.md](docs/scheduling.md)）；波次收件人可按阶段实时检视；SMTP 发送池按「组织路由 → 健康熔断 / UTC+8 日配额 / 单账号限速 → 轮询/故障转移/加权」选路，中继模式单连接复用 50 封或 30 秒自动轮换，配套提供 `validate_only` 纯握手探活、SPF/DKIM/DMARC/MX 体检与硬退信抑制表。

### 3. 可编程落地站点、入口链接格式与严格会话隔离

- **可自定义入口链接格式（`entry_link`）**：在站点配置中定义多套相对 URL 模板（如 `default: {entry}?state={token}`、`path: /sso/{token}`），邮件模板通过 `{{.ClickURL}}` / `{{.ClickURL:<格式名>}}` 自动渲染，分发链接同步适配；入口令牌使用无偏拒绝采样的 Base62 短码（20 字符），服务端按哈希识别首跳且对已发出的历史格式天然兼容。
- **站内会话严格隔离（Cookie vs URL）**：
  - **Cookie 模式**：首跳校验后写入 `HttpOnly; SameSite=Lax`（HTTPS 下自动 `Secure`）的 `sid` Cookie 并 302 至干净地址；站内页面、资源、`POST /<flow>/submit`、`GET /<flow>/trigger` 与 `POST /<event>` **仅认 `sid` Cookie** 并强制同源 CSRF 防护（校验 `Sec-Fetch-Site`、`Origin`、`Referer`），拒绝任何 URL/路径传 token 请求；HTML/JS 中完全不出现会话令牌；反代（`proxy`）页面自动双向隔离 `sid` Cookie，防止泄露给上游或被上游 `Set-Cookie` 覆盖。
  - **URL 模式**：站内仅认配置的 URL 参数（`?<url_param>=` / `?t=`）与路径令牌路由，不读 `sid` Cookie，拒绝无 token 的 Cookie 端点。
- **完整站点托管能力**：支持独立端口 HTTP/HTTPS、可在线重绑端口的共享域名虚拟主机、自定义前缀、子路径挂载（副场景 / 静态文本 / 重定向）、**显式白名单回调捕获**（CORS 策略 / 请求体限长 / 敏感键自动脱敏 / `?t=` 自动归人）、CIDR / 离线 GeoIP / 时间窗访问围栏、无副作用请求仿真器（`POST /api/site-services/{id}/simulate`）以及一站式 **Cloudflare Quick / Named Tunnel**；站点配置与 TLS 证书支持运行中零停机热更新。
- **抗扫描降噪与事件分层**：内置邮件安全网关、URL 沙箱与 IM 链接预览机器人特征识别（Aho-Corasick DFA），异常或被拦流量记入 `drop_events`；演练结束 90 天后自动分批归档历史事件至 `campaign_events_archive` 并透明 `UNION` 查询。

### 4. 多页交互场景引擎、沙箱自动预演与表单脱敏

- **可视化状态机编排**：基于 React Flow 编排 6 类页面（`form` / `static` / `redirect` / `delay` / `external` / `proxy`）、4 类触发器（`form_submit` / `button_click` / `auto_timer` / `page_load`）、嵌套布尔条件树与 7 类动作；支持 `visited_or_current` / `current_only` / `open` 三档访问策略与完结页重定向。
- **外置内容寻址客户端运行时（`/assets/_rt.<hash>.js`）**：页面作者只需编写标准 HTML 表单与链接，无需手写追踪代码；服务端将 `runtime.js` 作为可长效缓存的独立静态资产挂载，页面仅注入轻量 JSON 配置与外链脚本（配套 Vitest/jsdom 行为测试），页面不可见时自动暂停心跳并在离开/提交/每 60 秒汇总上报停留时长（`dwell_ms`，在活动记录与 CSV 中直接展示），页面编辑器内置可视化追踪项扫描与规则配置。
- **纯内存沙箱自动预演 + 快照热发布**：静态图校验拦断链/入口缺失；支持不可变发布快照（`scenario_published_snapshots`）零中断热更新在线站点；纯内存沙箱支持**虚拟光标自动步进预演**（受严格 CSP SHA-256 哈希保护）、规则命中实时诊断，模板/场景/模板中心均支持可折叠分屏实时预览与画廊视图。
- **自定义表单与可选密码不落盘**：不限字段名，支持按目标与按提交记录双视图；敏感字段默认掩码并支持逐字段显隐；提供演练级/页面级 `redact_passwords` 开关（默认关闭，开启后在客户端与服务端双重替换为 `[REDACTED:len=N]` 后落盘）。

### 5. SOC 实时作战指挥大屏、多格式报告与冷归档

- **SOC 实时作战大屏（Live War Room）**：1920×1080 单视口零滚动 HUD，整合 0–100 综合暴露风险反应堆、六阶段杀伤链漏斗、平滑脉冲曲线、部门风险榜、离线 `ip2region` 地域热点与默认开启投影掩码的实时战况流；采用 GPU 合成与后台自动休眠，后端按 9 类高信号事件分阶段聚合，彻底免疫高频心跳/输入微交互淹没核心指标。
- **四格式原生报告**：同一数据源生成 **PDF**、**独立自包含 HTML**（支持控制台内联沙箱预览）、**Word（`.docx`，纯 Go OOXML）**与 **JSON**，含图表、页内链接/下载热点与 ATT&CK 映射，所有格式均严格隐藏明文口令。
- **可验证冷存储归档**：已结束演练一键打包为含 `manifest.json`、PDF 报告、逐表 CSV、证据文件与逐文件 SHA-256 校验和的 ZIP 归档包，校验通过后剪枝重表并执行 `VACUUM`；支持防 ZIP 炸弹校验恢复，恢复后历史追踪令牌保持撤销态。

### 6. C++ 载荷构建、v4 加密回连与遥测归因

- **四类资源**：BehaviorProfile（C++17 行为源码 `custom_source` + 可选不可变**工作区 `files`** 与**白名单编译选项 `compile`**，服务端 MinGW-w64 编译）、TransportProfile（POST/PUT、路径/头/UA、`raw|json_b64|form_b64` 编解码与退避策略，含 `@v1` 只读内置预设）、PackagingProfile（EXE/LNK/ZIP 交付树、AES-256 固定/逐目标密码、图标/资源/Manifest/版本/签名元数据）与 BuildRecipe（唯一 Arch 与显式 pinned/latest 引用）；统一不可变 Revision、Diff、Restore 与乐观锁。
- **构建工作区与目录树**：Behavior 工作区支持在控制台以**目录树**浏览、新建、上传文件/目录与编辑；`resources/` 以外文件按相对子路径暂存到编译目录（支持多级 `#include`、多个 `.cpp` 联合编译链接、`.a` 静态库自动链接、`.rc` 经 `windres` 编译）；`resources/` 下文件自动作为 `RT_RCDATA` 资源内嵌进 EXE，由自动生成的 `agent_workspace.h` 提供 `agentws::read` / `agentws::drop_temp` 运行时读取与释放，并新增可选内置头 **`agent_pdf.h`**（`agentpdf::open_workspace` / `open_rcdata` / `open_relative` 一键释放并打开 PDF、无默认阅读器时 Explorer 兜底、先打开不阻塞网络），改 `resources/` 内容只重做 L1 内存资源打包不重编译 C++。结构化 `compile` 支持标准/优化级别/子系统/宏/包含目录/额外库/白名单编译开关，全程 argv 不经 shell。
- **固定运行时头与三层内容寻址缓存**：Behavior 源码连同 `agent_runtime.h` 编译；L0 按源码/工作区代码与头映射/编译选项/工具链指纹哈希寻址、L1 含 PE 外观元数据与 `resources/` 资源内容的打包基座、L2 逐目标内存注入 `AGENTCFG` 256 KiB 载荷 ConfigBlock（端点/传输配置）+ 签名 + 校验和 + 交付打包；传输/端点/密钥变更命中 L1/L2，`compile_ms == 0`；只读构建计划预览缓存层级与历史 p50 耗时。
- **固定 v4 加密回连**：外层 `0x04` 信封采用 ECDH P-256 + HKDF-SHA256 + AES-256-GCM（完整头部 AAD），三种 TransportCodec 与 12/16 MiB 请求上限；单事务 64 帧滑动序号窗口、`204/410/429/503/400/403/413` 状态机；服务端 HostResolver（`machine_id_hash` + 复合指纹 + 克隆冲突检测）、Evidence CAS 引用计数/Pin/配额 GC 与服务端分页遥测查询。
- **AI 生成与迁移**：`POST /api/builder/generate-source` 生成 C++ 行为源码，`POST /api/builder/ai/draft` 为 transport/packaging/recipe 注入 Schema 并自动修复一次；SQLite v4 一次性迁移带零写入预检、热备、wire/pkg 哈希去重与旧协议凭证停用。

### 7. 内置 MCP 服务与 Agent Skill

PHISHGUARD 内置基于 Streamable HTTP + JSON-RPC 2.0 的 **MCP（Model Context Protocol）服务端**（兼容 `2025-06-18` / `2025-03-26` / `2024-11-05`，`19 个工具组 / 277 个工具`，含 Resources 与 Prompts）：

- **精简发现与权限隔离**：默认推荐 `?mode=compact`（`tools/list` 仅暴露最多 6 个高频入口，支持中英同义词检索与 Schema 裁剪，节省约 97% 上下文 Token），配合 `?groups=...` 仅能收窄暴露范围。
- **安全护栏**：默认关闭；支持严格只读令牌；全局 `allow_sending` 默认关闭（关闭时仅允许筹备草稿、预检与 `validate_only` 探活）；破坏性操作强制 `confirm: true`；写操作支持 `command_id` 幂等；带 `Origin` 头时执行同源校验防 DNS Rebinding；宿主基础设施边界（MCP 开关、内网策略、ACME、反代信任段、虚拟主机端口、编译器路径）在 MCP 侧严格只读；审计日志记为 `admin via mcp:<令牌名>`。

```jsonc
{
  "mcpServers": {
    "phishguard": {
      "type": "http",
      "url": "http://127.0.0.1:8080/manage-xxxx/mcp?mode=compact",
      "headers": { "Authorization": "Bearer <创建令牌时生成的明文>" }
    }
  }
}
```

配套资源：[skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md) · [skills/README.md](skills/README.md) · [docs/agent-setup.md](docs/agent-setup.md) · [docs/mcp.md](docs/mcp.md)

### 8. 签名离线升级与性能内存治理

- **签名离线原地升级（`.pgupdate`）**：提供配套签名打包工具 `cmd/packupdate`（生成 Ed25519 密钥对、打包与验签）；控制台「系统设置 → 系统更新」支持上传或拉取 `.pgupdate` 更新包，服务端校验 Ed25519 签名、版本/架构兼容性与二进制 SHA-256，升级前自动执行一致性 SQLite 备份，并以原子替换 + `-wait-pid` 优雅拉起新进程。
- **全栈性能与低内存预算**：

| 层面 | 核心机制 |
| :--- | :--- |
| **SQLite 与存储** | WAL 读写分离连接池（Reader 上限 `max(4, min(8, NumCPU))`，页缓存 `16/6 MiB` 稳态 ~40–64 MiB）、512 条全局 + 事务级 `stmtCache`、统一 `schema.sql` 与 `schema_stamp` 守卫、8 ms 微批异步写入 |
| **零堆冗余与内存护栏** | 离线 `ip2region` 采用 512 KiB VectorIndex + `file.ReadAt`（消除 ~118 MiB 堆驻留）；PDF 字体流式 `ReaderAt`；EXE 基座缓存 48 MiB LRU 硬顶；默认 `GOMEMLIMIT=512MiB`（可通过 `PHISHGUARD_MEM_LIMIT` 调整） |
| **演练与管理热路径** | 分片低争用限流器、Aho-Corasick DFA 扫描器匹配、令牌正负双缓存、池化 Gzip-4 响应、静态资源 ETag 前置短路、War Room / Dashboard `singleflight` 读缓存、O(1) 内存流式 CSV 导出 |
| **零堆拷贝预压缩前端** | Vite 8（Rolldown）按需拆包，构建期预压 `.br`/`.gz` 直接从 `embed.FS` `.rodata` 流式直出（0 MiB 额外堆副本）；作战大屏全 GPU 合成 + 后台休眠 + 虚拟滚动 |

---

## 安全基线

| 维度 | 实现说明 |
| :--- | :--- |
| **管理面防护与合规** | 随机管理路径（`/manage-<random>`）、首次启动凭据仅打印一次至 stderr、登录强制授权勾选与双语法律声明弹窗、IP + 账号双档限流、严格 CSP（脚本 SHA-256 哈希白名单）、`X-Frame-Options`、原生 TLS（自动启用 `Secure` Cookie 与 HSTS） |
| **站内会话与 CSRF** | 彻底消除 HTML 内联令牌；Cookie 模式采用 `HttpOnly; SameSite=Lax` Cookie + `Sec-Fetch-Site`/`Origin`/`Referer` 同源防护，与 URL 模式严格隔离 |
| **出站 SSRF 防护（`safeweb`）** | Webhook / 反向代理 / 通知通道共享拨号时 DNS 重解析直连校验，阻断 DNS Rebinding 及环回/私网/云元数据/CGNAT/NAT64/IPv4-mapped IPv6（LLM 与载荷连通测试默认允许靶场内网，支持一键收紧为仅公网） |
| **主密钥与敏感凭据** | SMTP 密码、LLM Key、DKIM 私钥、Webhook 密钥与 Cloudflare 固定隧道 Token 均以本地 `master.key`（AES-256-GCM）加密存储；提供离线 `phishguard rotate-master-key` 原子轮换 |
| **反代信任与时间模型** | 默认不信任转发头，仅对 `-trusted-proxies` 或系统设置中显式声明的可信网段采信 `X-Forwarded-For`；底层持久化与调度统一为 UTC 毫秒整数，展示与日配额重置默认 `Asia/Shanghai`（可在 `data/config.toml` 配置 `timezone`） |
| **数据留存与审计** | 默认不开启自动删库与密码脱敏；全量 CSV 导出自动防公式注入；站点配置与业务变更记录字段级审计日志 |

---

## 命令行、反向代理与运维维护

### 命令行入口

```text
phishguard [-addr 0.0.0.0:8080] [-data-dir data] [-db-path ""] [-dev]
         [-log-level info] [-trusted-proxies ""] [-tls-cert ""] [-tls-key ""] [-version]
phishguard version
phishguard rotate-master-key --data-dir <数据目录>

# 离线签名更新包打包/验签工具（开发/发布侧）
go run ./cmd/packupdate -gen-key
go run ./cmd/packupdate -binary <phishguard二进制> -priv-key <私钥> -out phishguard.pgupdate
go run ./cmd/packupdate -verify phishguard.pgupdate -pub-key <公钥>
```

| 参数 / 环境变量 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `-addr` | `0.0.0.0:8080` | 管理面监听地址 |
| `-data-dir` | `data` | 运行时数据目录（库、主密钥、附件、证据、归档、证书、GeoIP、按日滚动日志） |
| `-db-path` | `<data-dir>/phishguard.db` | 自定义 SQLite 数据库路径 |
| `-dev` | `false` | 开发模式（不托管内嵌前端） |
| `-log-level` | `info` | 日志级别：`debug` / `info` / `warn` / `error` |
| `-trusted-proxies` | 空 | 可信反向代理 IP/CIDR 列表（系统设置热更新优先于启动参数） |
| `-tls-cert` / `-tls-key` | 空 | 管理面原生 TLS 证书与私钥（成对提供） |
| `-version` / `version` | `false` | 打印版本、Commit、构建时间与平台信息后退出 |
| `PHISHGUARD_MEM_LIMIT` | `512MiB` | Go 运行时软内存上限（遵循 `GOMEMLIMIT`，支持 `512MiB` / `1GiB` / `off`） |

### Nginx 反向代理参考

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Host $host;
}
```

### 密码维护、备份与升级

- **在线改密**：侧栏底部「修改登录密码」（`POST /api/auth/change-password`），成功后自动吊销其他会话；MCP 不暴露改密接口。
- **离线应急改密**：无外部依赖的 Python 3 脚本（默认要求停服并自动备份数据库）：
  ```bash
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --confirm-stopped
  # 在线改密模式（旧会话缓存存在至多 30 秒窗口）：
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --online
  ```
- **备份与升级**：数据目录 `data/` 包含 `phishguard.db`、`master.key`、`config.toml`、`attachments/`、`evidence/`、`archives/`、`site_assets/`、`certs/`、`geoip/` 与 `tools/`。可通过控制台「系统设置 → 运行概览」下载一致性快照，或通过「系统设置 → 系统更新」应用签名的 `.pgupdate` 包；数据库采用统一 `schema.sql` 与 `schema_stamp` 完整性印章守卫，详见 [docs/backup-restore.md](docs/backup-restore.md)。

---

## 技术栈、目录结构与测试

| 层 | 核心技术 |
| :--- | :--- |
| **后端** | Go 1.25 · 标准库 `net/http` · 纯 Go SQLite（`modernc.org/sqlite`） |
| **前端（`frontend`）** | React 19 · TypeScript 6 · Vite 8（Rolldown） · Tailwind CSS 4 · TanStack Query / Table · Radix UI · React Router 7 · React Flow · CodeMirror 6 · 零依赖 SVG 图表 |
| **构建与契约** | 前端 `go:embed` 单二进制 · `VERSION` 单一版本真源 · `cmd/genapitypes` 自动生成前后端 TypeScript 契约 |

```text
├── VERSION                    # 全仓版本号唯一真源
├── LICENSE                    # GNU AGPL-3.0 开源协议
├── SECURITY.md                # 安全漏洞反馈与授权使用边界
├── backend/
│   ├── cmd/phishguard/          # 主服务 CLI（含 version / rotate-master-key）
│   ├── cmd/genapitypes/       # Go wire 类型 → TypeScript 契约生成器
│   ├── cmd/packupdate/        # Ed25519 签名 .pgupdate 离线更新打包/验签工具
│   ├── internal/
│   │   ├── api/               # 管理路由、中间件、DTO 与资源 handler
│   │   ├── mcp/               # 内置 MCP（JSON-RPC、19 组 / 277 工具、compact 发现）
│   │   ├── service/           # campaign / mailer / sitehost / flow (含嵌入 runtime.js) /
│   │   │                      #   notification / events / llm
│   │   ├── payload/           # model / proto / build（含工作区编译、L0/L1 CAS、AGENTCFG 与 agent_workspace.h）
│   │   ├── telemetry/         # v4 回连解封、主机身份归并（HostResolver）与 Evidence CAS
│   │   ├── store/             # SQLite 存储层（WAL 读池 + 事务 stmtCache + 统一 schema.sql & 印章校验）
│   │   ├── updater/           # 签名离线更新校验、备份与原子替换
│   │   ├── domain/            # 领域模型与状态不变量
│   │   ├── frontend/          # go:embed 预压缩（.br/.gz）零堆直出前端
│   │   └── astcheck/ auth/ builtin/ config/ crypto/ csvutil/ geoip/ guard/ peutil/ redact/ report/ secret/ version/
│   └── pkg/                   # i18n、validator、safeweb、apperr、proxytrust、qrcode…
├── frontend/src/              # 嵌入式管理控制台（模块、设计系统、生成契约、i18n、Vitest 测试）
├── skills/                    # AI 客户端 Agent Skill（phishguard-mcp-ops）
├── deploy/                    # Dockerfile、docker-compose、构建/测试/改密/版本同步脚本
└── docs/                      # 运维、调度、MCP、API 与架构文档
```

### 运行测试

```bash
# 后端全量测试与静态检查（含版本一致、路由、契约新鲜度、AST 守卫、调度/会话/沙箱/归档单测）
cd backend && go test ./... && go vet ./...

# 前端全套守卫（类型检查 + ESLint + 死导出检测 + Vitest 含 flow/runtime.js 行为测试 + 构建）
cd frontend && npm run typecheck && npm run lint && npm run check:dead-exports && npm test && npm run build

# 一键脚本
bash deploy/scripts/test.sh && bash deploy/scripts/test-frontend.sh
# Windows PowerShell：.\deploy\scripts\test.ps1 与 .\deploy\scripts\test-frontend.ps1
```

---

## 文档索引

| 文档 | 内容 |
| :--- | :--- |
| [docs/README.md](docs/README.md) | 文档总入口与外部 AI 推荐阅读顺序 |
| [docs/scheduling.md](docs/scheduling.md) | 发送与调度语义（波次、防重复锁、暂停恢复、重排隔离、崩溃自愈） |
| [docs/mcp.md](docs/mcp.md) | MCP 端点、令牌权限、调用统计、工具组与错误契约 |
| [docs/agent-setup.md](docs/agent-setup.md) | 外部 AI 从零配置实例的可执行剧本 |
| [skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md) | AI 代理标准化操作 Skill（7 步 SOP 与全套防呆契约） |
| [docs/api-contract.md](docs/api-contract.md) | HTTP API 约定（RFC 9457 错误信封、幂等键、乐观锁并发） |
| [docs/backup-restore.md](docs/backup-restore.md) | 备份、恢复、迁移与冷存储归档包规范 |
| [docs/architecture-i18n-and-time.md](docs/architecture-i18n-and-time.md) | 架构约定、双语 i18n、默认 UTC+8 时间模型与契约生成 |
| [docs/agent-builder.md](docs/agent-builder.md) | C++ 载荷构建、v4 加密回连协议、遥测与交付配置 |
| [CHANGELOG.md](CHANGELOG.md) | 版本变更记录 |
| [SECURITY.md](SECURITY.md) | 安全策略、漏洞反馈与部署安全基线 |

---

## 合规与免责声明 / Compliance & Disclaimer

本项目（PHISHGUARD）为双用途安全评估工具，定位与 GoPhish 等企业安全意识演练平台一致，**仅用于经明确书面授权的**企业安全意识培训、内部钓鱼演练、红队评估及安全研究。

使用本软件前，使用者必须确认并遵守以下条款：

- **书面授权前提**：仅对已获得目标组织**明确书面授权**的系统、域名与人员范围开展演练；
- **法律法规遵守**：严格遵守所在国家与地区的网络安全、数据保护、个人信息与反电信诈骗相关法律法规；
- **内部审批与最小影响**：演练前完成必要的内部合规审批（如安全、法务、HR 部门），妥善保管演练数据，严禁用于任何未授权攻击、凭据窃取或恶意传播；
- **风险自担**：本软件按“现状（AS IS）”提供，不附带任何明示或暗示的担保。因未授权使用、违规部署或滥用本软件引发的一切法律责任与直接/间接损失，均由使用者自行承担，项目作者与贡献者不承担任何责任。

> **English Notice**: PHISHGUARD is a dual-use security awareness and phishing simulation platform intended **solely for authorized** enterprise security training, internal drills, and penetration testing with explicit prior written authorization. Users are solely responsible for complying with all applicable laws, regulations, and organizational policies. The software is provided "AS IS" without warranty of any kind; the authors and contributors assume no liability for any unauthorized use, misuse, or resulting damages.

安全漏洞反馈请参见 [SECURITY.md](SECURITY.md)。

---

## 贡献者 / Contributors

感谢所有为 PHISHGUARD 做出贡献的开发者（完整统计见 [GitHub Contributors](https://github.com/meeee11/phishguard/graphs/contributors)）：

- [@meeee11](https://github.com/meeee11)
- [@liuzx012](https://github.com/liuzx012)

---

## 许可证 / License

Copyright © 2026 `meeee11`.

本项目采用 **[GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)** 协议开源。

- 你可以自由使用、学习、修改与分发本软件；
- 若你分发修改后的版本，或通过网络将修改后的版本作为在线服务（SaaS）向他人提供访问，须按 AGPL-3.0 协议以相同许可公开相应源代码并保留版权与许可声明；
- 完整条款详见根目录 [LICENSE](LICENSE) 文件。
