<div align="center">

<img src="docs/screenshots/phishguard-icon.svg" alt="PHISHGUARD" width="60" height="60" />

<h1>PHISHGUARD</h1>

<p><strong>自托管、单文件二进制的企业级钓鱼演练与安全意识工程化平台</strong></p>

<p><em>一套工具覆盖组织治理、多页交互场景、可控投递、SOC 实时战况大屏、C++ 载荷构建与合规归档</em></p>

<p>
  <img src="https://img.shields.io/badge/Platform-Linux%20%C2%B7%20Windows%20%C2%B7%20Docker-2563EB?style=flat-square&labelColor=3F3F46" alt="Platform" />
  <a href="https://github.com/meeee11/phishguard/releases"><img src="https://img.shields.io/badge/Version-v2.20.0-0D9488?style=flat-square&labelColor=3F3F46" alt="Version" /></a>
  <img src="https://img.shields.io/badge/Stack-Go%201.25%20%7C%20React%2019%20%7C%20SQLite-0F766E?style=flat-square&labelColor=3F3F46" alt="Stack" />
  <img src="https://img.shields.io/badge/MCP-123%20Tools%20%7C%20AI%20Copilot-7C3AED?style=flat-square&labelColor=3F3F46" alt="MCP" />
  <br />
  <img src="https://img.shields.io/badge/Security-Self--Hosted%20%7C%20AES--256--GCM%20%7C%20ECDH%20P--256%20%7C%20Ed25519-1E293B?style=flat-square&labelColor=3F3F46" alt="Security" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-AGPL--3.0-334155?style=flat-square&labelColor=3F3F46" alt="License" /></a>
</p>

<p>
  <strong>简体中文</strong> &nbsp;·&nbsp;
  <a href="README_EN.md">English</a> &nbsp;·&nbsp;
  <a href="#快速部署与首次演练">快速部署</a> &nbsp;·&nbsp;
  <a href="#界面预览">界面预览</a> &nbsp;·&nbsp;
  <a href="#系统架构与交互链路">系统架构</a> &nbsp;·&nbsp;
  <a href="https://github.com/meeee11/phishguard/releases">GitHub Releases</a>
</p>

<br />

<img src="docs/screenshots/01-dashboard.png" alt="PHISHGUARD 安全运营控制台" width="92%" />

</div>

<br />

> [!IMPORTANT]
> **授权使用声明 / AUTHORIZED USE ONLY**
> 本项目仅限**已获得明确书面授权的**企业安全意识培训、内部钓鱼演练与授权红队评估使用，严禁用于任何未授权攻击或凭据窃取。使用者须自行承担全部合规与法律责任。
> *For AUTHORIZED enterprise security training, internal phishing drills, and authorized red-team assessments ONLY. Unauthorized use is strictly prohibited.*

<details>
<summary><strong>目录导航（展开查看全部章节）</strong></summary>

- [平台定位与核心能力](#平台定位与核心能力)
- [界面预览](#界面预览)
- [快速部署与首次演练](#快速部署与首次演练)
- [系统架构与交互链路](#系统架构与交互链路)
- [核心工程设计](#核心工程设计)
  - [1. 组织树、人员库与演练名单](#1-组织树人员库与演练名单)
  - [2. 发前预检、发送池定向路由与 At-Most-Once 投递](#2-发前预检发送池定向路由与-at-most-once-投递)
  - [3. 可编程落地站点、入口链接格式与严格会话隔离](#3-可编程落地站点入口链接格式与严格会话隔离)
  - [4. 多页交互场景引擎、沙箱自动预演与表单脱敏](#4-多页交互场景引擎沙箱自动预演与表单脱敏)
  - [5. SOC 实时作战指挥大屏、多格式报告与冷归档](#5-soc-实时作战指挥大屏多格式报告与冷归档)
  - [6. C++ 载荷构建、加密回连与遥测归因](#6-c-载荷构建加密回连与遥测归因)
  - [7. 统一封禁名单、多渠道事件推送与拦截审计](#7-统一封禁名单多渠道事件推送与拦截审计)
  - [8. 全局 AI 助手、内置 MCP 服务与离线原地升级](#8-全局-ai-助手内置-mcp-服务与离线原地升级)
- [安全基线](#安全基线)
- [命令行、反向代理与运维维护](#命令行反向代理与运维维护)
- [技术栈、目录结构与测试](#技术栈目录结构与测试)
- [文档索引](#文档索引)
- [合规与免责声明 / Compliance & Disclaimer](#合规与免责声明--compliance--disclaimer)
- [许可证 / License](#许可证--license)

</details>

---

## 平台定位与核心能力

真实的企业安全意识演练不仅要“发出一批邮件”，还要系统性解决**防重复发信、人事变动不污染历史报表、安全网关预扫降噪、多步骤交互流程还原、合规脱敏归档**等工程难题。

**PHISHGUARD** 将完整的演练闭环打包为单个纯 Go 二进制（通过 `go:embed` 内嵌预压缩 React 19 控制台，底层采用纯 Go SQLite，零外部数据库或中间件依赖）：

| 模块 | 核心能力 |
| :--- | :--- |
| **组织与目标** | 多级组织树（公司 → 部门）、人员与邮箱解耦、带时间窗的组织归属、扁平化**演练名单**（按部门导入/搜索/导出）、入池目标快照冻结、跨演练个人与部门风险画像 |
| **模板与多页场景** | React Flow 可视化状态机（6 类页面 / 4 类触发器 / 布尔条件树）、快照零停机热发布、纯内存沙箱 + 虚拟光标自动预演、模板中心与分屏实时预览、`.pgbundle` 演练素材包迁移 |
| **可编程落地站点** | 独立端口 HTTP/HTTPS + 可配共享域名虚拟主机、可自定义入口链接格式、严格隔离的 Cookie / URL 会话传输、自定义路由前缀/静态挂载/响应头/兜底、白名单回调捕获（CORS/CSRF/OAuth）、CIDR/GeoIP/时间窗围栏、策略仿真器、Cloudflare Tunnel |
| **发信配置与投递** | 排程保存与启动上膛分离、结构化发前预检、At-Most-Once 投递管线、立即/定时/多轮波次（点名或池子）、SMTP 发送池（轮询/加权/主备）与严格隔离的按部门定向路由、物理发信速率护栏、中继连接复用 |
| **态势、报告与归档** | 1920×1080 120fps SOC 实时作战指挥大屏（SSE 实时推送）、原生 PDF / 自包含 HTML / Word (`.docx`) / JSON / SVG 报告（严格隐藏明文密码）、SHA-256 可验证冷存储 ZIP 归档与恢复 |
| **演练程序生成与反连** | 4 类不可变版本化资源（行为 / 传输 / 封装 / 配方）、多文件 C++17 工作区 IDE、`resources/` 内嵌 `RT_RCDATA`、`agent_pdf.h` 与自定义共享头文件、L0/L1/L2 内容寻址缓存、ECDH P-256 加密信封 + 3 种 TransportCodec、主机/单次回调双视图遥测 + Evidence CAS 配额与 GC |
| **安全治理与推送** | 统一 **封禁 IP（支持单 IP/CIDR 与临时/永久）** 与 **封禁邮箱（自动 5xx 硬退信 + 手动添加，发信跳过 + 采集拦截双生效）**、访问限流与扫描器 UA 过滤、操作审计与拦截日志、飞书/企微/钉钉/通用 Webhook **按渠道独立订阅 6 类事件（含可选实时点击链接推送）** |
| **AI 自动化与运维** | 控制台全局上下文感知 AI Copilot（`Ctrl/Cmd+I`，41 工具三层 fail-closed 策略）、内置 Streamable HTTP MCP 服务端（**8 工具组 / 123 工具**，`?mode=compact` 精简发现）、配套 Agent Skill、Ed25519 签名 `.pgupdate` 离线原地升级 |

---

## 界面预览

> 全部截图取自 `v2.20.0` 演示实例（标准桌面 `1440×900` @ 1.5× / 作战大屏 `1920×1080`，支持浅色/深色/跟随系统主题、**青翠绿 / 深钴蓝 / 经典靛紫**三套主题色、三档字号与中英双语切换）。

**SOC 实时作战指挥大屏（单屏零滚动 HUD · 120fps GPU 合成 · SSE 实时推送 · 园区 GeoIP 分布 · 快捷键 `F` 全屏 / `P` 脱敏 / `M` 音效 / `Space` 动效 / `R` 刷新）**

![SOC 实时作战指挥大屏](docs/screenshots/02-war-room.png)

**演练详情总览（5 节点链路健康拓扑 · 6 级转化漏斗 · 风险态势评估与高危部门排行）**

![演练详情总览](docs/screenshots/03-campaign-detail.png)

| 多页交互场景状态机（React Flow 编排与快照热发布） | 邮件模板与分屏实时预览（变量插值与多链接追踪） |
|---|---|
| ![多页交互场景状态机](docs/screenshots/04-scenario-flow.png) | ![邮件模板与分屏实时预览](docs/screenshots/05-templates-studio.png) |

| 可编程落地站点（实时行为时间线 · Tunnel · 反代配置） | 站点白名单回调捕获（OAuth / CORS / CSRF 规则与自动脱敏） |
|---|---|
| ![可编程落地站点](docs/screenshots/06-sites-programmable.png) | ![站点白名单回调捕获](docs/screenshots/07-site-callbacks.png) |

| 演练程序生成（多文件 C++17 工作区 IDE · RT_RCDATA PDF · 编译参数） | 加密反连管理（TLS 监听节点 · 在线主机 · 目标归因遥测） |
|---|---|
| ![演练程序生成](docs/screenshots/08-builder-ide.png) | ![加密反连管理](docs/screenshots/09-beacon-telemetry.png) |

| 组织架构树、人员库与演练名单（历史时间切片） | 内置 Streamable HTTP MCP 代理服务（8 组 / 123 工具与实时调用统计） |
|---|---|
| ![组织架构与目标治理](docs/screenshots/10-organization.png) | ![内置 MCP 代理服务与 AI 治理](docs/screenshots/11-ai-mcp.png) |

---

## 快速部署与首次演练

### 方式一：下载 GitHub Release 开箱即用包（推荐）

前往 [GitHub Releases](https://github.com/meeee11/phishguard/releases) 下载对应平台压缩包（Windows 为 `.zip`，Linux `amd64`/`arm64` 为 `.tar.gz`）。每个发布包均内置单文件二进制、`START-HERE.txt`、完整中英文文档（`README` / `docs/`）、MCP Agent Skill（`skills/`）与离线改密脚本，解压即可运行：

```bash
# Linux（amd64 / arm64）
tar xzf phishguard-v2.20.0-linux-amd64.tar.gz
cd phishguard-v2.20.0-linux-amd64
./phishguard

# Windows PowerShell（或直接双击解压目录中的 phishguard.exe）
Expand-Archive phishguard-v2.20.0-windows-amd64.zip -DestinationPath .
.\phishguard-v2.20.0-windows-amd64\phishguard.exe
```

> 首次启动会自动初始化 `data/` 目录（含 `config.toml`、`master.key` 与 `phishguard.db`），并在终端横幅打印随机管理路径（`/manage-<hex>/`）与一次性管理员账号密码；Windows 下按回车可隐藏终端窗口继续后台运行。

### 方式二：源码单文件生产构建

纯 Go（`CGO_ENABLED=0`，免 CGO），支持交叉编译 `linux/amd64`、`linux/arm64`、`windows/amd64` 等平台：

```bash
# Linux / macOS（自动构建内嵌前端并输出单二进制与文档包至 dist/）
bash deploy/scripts/build.sh
bash deploy/scripts/build.sh --goos linux --goarch amd64 -o dist/phishguard-linux

# Windows PowerShell
.\deploy\scripts\build.ps1
.\deploy\scripts\build.ps1 -TargetOS linux -TargetArch amd64
```

### 方式三：Docker / Docker Compose

```bash
# 完整镜像（含 MinGW-w64 交叉编译器，支持在线构建 EXE，默认 TZ=Asia/Shanghai）
docker build -f deploy/Dockerfile -t phishguard .
docker run -d -p 8080:8080 -v phishguard-data:/data phishguard

# 精简镜像（无需在线编译 EXE 时推荐，体积更小）
docker build -f deploy/Dockerfile --target runtime-slim -t phishguard:slim .

# 生产编排（默认只读根文件系统、drop ALL capabilities、限制内存/CPU 与日志轮转）
docker compose -f deploy/docker-compose.yml up -d
```

> **注意**：底层采用单写者 SQLite，请勿对同一 `/data` 卷水平扩容多副本（`--scale`）。

### 方式四：本地前后端热更新开发

```bash
# 终端 1：启动后端开发模式（不提供内置前端静态资源）
cd backend
go run ./cmd/phishguard -dev -addr 127.0.0.1:8080 -data-dir ./data

# 终端 2：启动 Vite 前端（默认端口 5174，自动读取 data/config.toml 中的随机管理路径并代理 API）
cd frontend
npm ci
npm run dev
```

### 5 分钟完成首次演练

1. **登录与基础核验**：使用首启横幅中的地址与凭据登录控制台，确认顶部左侧导航正常。
2. **准备组织与演练名单**：进入 **演练筹备 → 组织与目标**，建立组织树并导入员工（支持 CSV/JSON），按需编组为可复用的 **演练名单**。
3. **准备发信与落地设施**：
   - 在 **投递设施 → 发信配置** 添加 SMTP 账号或发送池，完成连通性校验与 DNS（MX/SPF/DMARC/DKIM）检查；
   - 在 **演练筹备 → 模板中心** 一键实例化内置演练套件，或在 **邮件模板** / **场景编排** 自定义模板与多页流程，并在 **落地站点** 绑定场景后启动站点。
4. **新建演练与发前预检**：进入 **工作台 → 演练活动 → 新建演练**，按三步完成基础信息（含「打开追踪像素」与「不落盘真实密码」开关）、资源绑定与目标选定；创建为草稿后进入详情页查看 **发前预检** 与 5 节点拓扑条，按需发送一封测试邮件确认排版与链接可达。
5. **执行投递与实时监测**：在演练详情「投递配置」选择立即/定时/多轮波次并启动；打开 **战况大屏** 实时观察投递与命中动态；演练结束后一键导出 PDF/HTML/Word/JSON 报告或冷归档。

---

## 系统架构与交互链路

```mermaid
flowchart LR
  subgraph Admin["管理控制台（随机管理路径 /manage-xxxx/）"]
    UI["React 19 + Vite 8 + Tailwind 4<br/>全局 AI Copilot / 战况大屏 / 6 栏设置"]
    MCP["Streamable HTTP MCP<br/>8 组 / 123 工具 / ?mode=compact"]
  end

  subgraph Core["PHISHGUARD 单文件 Go 1.25 内核"]
    API["Admin HTTP API + SSE Broker<br/>Cookie Session + CSRF + 审计"]
    Sched["投递调度器（8 并发 Worker）<br/>SMTP 发送池 / 部门定向路由 / 熔断"]
    Flow["多页场景状态机 + 沙箱引擎"]
    Build["MinGW-w64 构建台<br/>L0 / L1 / L2 CAS + AGCF TLV"]
    Guard["AccessGuard 64 分片限流<br/>封禁 IP(CIDR) + banned_emails + UA 过滤"]
    Notif["通知中心 + 4 渠道 Webhook<br/>6 类事件按渠道独立订阅"]
    DB[("SQLite WAL 分离连接池<br/>主密钥 AES-256-GCM 加密")]
  end

  subgraph Edge["演练目标交互面"]
    Site["托管落地站点（独立端口 / 共享域名 / Tunnel）<br/>/o /r /qr /flow /event /assets + 白名单回调"]
    Beacon["HTTPS 反连监听器（TLS 1.2+）<br/>ECDH P-256 信封 + 64 帧防重放"]
  end

  UI & MCP --> API
  API --> DB
  Sched -->|"SMTP / Direct MX"| Edge
  Site --> Guard --> Flow --> DB
  Beacon --> Guard --> DB
  Flow & Sched --> Notif
  Build --> DB
```

### 访客交互全链路（支持严格 Cookie 模式与 URL 模式）

邮件首跳（`click` / `qr` 令牌）在两种模式下均兼容自然格式（如 `{entry}?state={token}`、`/sso/{token}`）与经典 `/r/{token}`、`/qr/{token}`；**首跳换发 `page` 会话后，站内所有页面与交互严格遵循站点所选会话模式，互不混用**：

```mermaid
sequenceDiagram
    autonumber
    actor U as 受演练用户
    participant S as 演练平面（落地站点 / C2）
    participant F as 流程引擎与存储（Flow / SQLite）
    participant C as 管理台（SSE / 四通道推送）

    Note over U,C: 阶段 1：邮件打开、首跳点击或扫码
    U->>S: 加载打开像素 · GET /o/{open_token}（按演练可选，默认注入于 </body> 前）
    S->>F: SHA-256 查缓存/库 + 扫描器识别，写入 email_opened
    F-->>C: SSE 实时刷新打开计数
    S-->>U: 200 OK（1×1 透明 GIF，HEAD 探针不计事件）

    U->>S: 首跳点击（自然格式如 /{entry}?state={click}、/sso/{click} 或 /r/{click} / /qr/{qr}）
    S->>F: IP 限流/封禁校验 + 站点归属校验 + 写入 link_clicked / qr_scanned，铸造会话级 page_token
    F-->>C: SSE 实时刷新点击计数（订阅了 link_clicked 的 Webhook 渠道同步推送）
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
    S->>F: 限流/封禁校验 + 500ms 去重 + 校验当前页（过期页记 drop_events）+ 可选密码脱敏 + 写入 form_submitted
    F-->>C: 推送 SSE + 触发站内通知与按渠道订阅的飞书/企微/钉钉/Webhook 推送
    F->>F: 求值布尔条件表达式树并推进 FlowSession
    S-->>U: 200 JSON 动作指令（navigate / alert / feedback / landing / redirect / end_flow）

    opt 按钮触发或定时流转
        U->>S: Cookie: GET /flow/trigger（同源校验） / URL: GET /flow/{tok}/trigger
        S->>F: 校验当前页声明的触发器与策略，推进流程
        S-->>U: 200 JSON 下一步指令
    end

    opt 附件演练：执行逐目标 EXE 载荷
        U->>S: 加密回连 · C2 独立自签 TLS 端口（ECDH P-256 + HKDF + AES-256-GCM 帧）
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

### 1. 组织树、人员库与演练名单

- **身份与组织解耦**：系统维护统一组织树（`org_units`）、人员实体（`persons`）、多邮箱地址（`person_addresses`）与带生效/结束时间窗的组织归属记录（`memberships`），支持员工转岗、兼职与离职而不篡改历史演练归属。
- **扁平化演练名单（`rosters` / `roster_members`）**：可按部门批量导入、搜索、增删成员并导出 CSV，直观管理不同专项演练受众集合，支持随时查看名单被哪些演练引用。
- **入池快照冻结**：演练添加目标（来自演练名单、组织节点、人员库或直接粘贴邮箱）时，将目标邮箱、姓名与当时的 `org_path_snapshot` 冻结写入 `campaign_targets`，确保后续组织架构调整不会改写历史演练报表。

### 2. 发前预检、发送池定向路由与 At-Most-Once 投递

- **发前预检**：启动前自动核验发信通道、邮件模板、落地站点在线状态、目标非空、排程合法性与追踪像素配置，明确区分阻塞项（Blocker）与告警项（Warning）。
- **发送池与严格部门定向路由**：支持单个 SMTP 账号或发送池（`round_robin` / `weighted` 平滑加权 / `failover` 主备），支持每账号独立的每日/每小时上限与最小间隔物理护栏；配置 `sender_routes`（`org_unit_id → smtp_account_id`）按最长路径前缀匹配时实行**严格隔离**——若某部门绑定账号熔断（连续 3 次 pre-DATA 失败熔断 5 分钟）或达上限，对应收件人不会漂移到其他账号发出。
- **At-Most-Once 投递管线**：通过数据库租约（`claimed` / `claim_job_id`，15 分钟租约超时自动回收）保证单目标最多发一次；支持立即发送、单次定时、自动续批与多轮 `batch_schedule`（点名波次或池子波次），并支持 `schedule_version` 防旧作业复活。详见 [docs/scheduling.md](docs/scheduling.md)。

### 3. 可编程落地站点、入口链接格式与严格会话隔离

- **双托管模式 + 公网隧道**：支持独立端口（HTTP / HTTPS）与共享域名虚拟主机（默认共享 80/443，可在「系统设置 → 网络与工具链」改为非 root 端口如 8080/8443 并支持 ACME 自动签发），同时内置 Cloudflare Quick/Named Tunnel。
- **入口链接格式与会话模式**：支持自定义追踪前缀（默认 `/o`、`/r`、`/qr`、`/flow`、`/event`、`/assets`）、可编程入口链接格式（`{{.ClickURL:<格式>}}`）与两种严格隔离的会话传递模式——**URL 参数模式**（默认 `?t=`）与 **HttpOnly Cookie 模式**。
- **访问围栏、仿真器与白名单回调捕获**：支持 CIDR 白/黑名单、离线 GeoIP（含自定义企业内网网段标注）、时间窗围栏与 `sites_simulate` 无副作用策略仿真；支持显式开启的**白名单回调捕获（`site_callback_captures`）**，按路径/方法/CORS 策略捕获并自动脱敏 CORS/CSRF/OAuth 演练回执。

### 4. 多页交互场景引擎、沙箱自动预演与表单脱敏

- **状态机与零停机热发布**：支持 6 类页面（`form` / `static` / `redirect` / `delay` / `external` / `proxy`）、4 类触发器（`form_submit` / `button_click` / `auto_timer` / `page_load`）与嵌套布尔条件树（含 HTTP 决策检查与管线动作）；线上站点锁定不可变发布快照（`scenario_published_snapshots`），草稿修改后需显式发布才热切换。
- **纯内存沙箱自动预演**：场景编辑器内置交互沙箱与虚拟光标自动演示，无需绑定线上站点即可验收完整多页流转与行为追踪（外置内容寻址脚本 `/assets/_rt.<hash>.js` + 停留时长 `dwell_ms` 统计）。
- **演练追踪与隐私选项**：在新建或编辑演练时集中配置 **「注入邮件打开追踪像素」**（默认开启，可针对严格反垃圾网关按演练关闭）与 **「提交时服务端不落盘真实密码」**（开启后密码字段在落盘与通知前即替换为 `[REDACTED:len=N]`，同时保留长度证明与流程判定）。

### 5. SOC 实时作战指挥大屏、多格式报告与冷归档

- **SOC 实时作战大屏**：全屏零滚动指挥 HUD，通过 SSE 实时推送投递进度、行为漏斗、部门风险排行、地域分布与最新命中流，内置隐私脱敏模式（快捷键 `P`）方便投屏演示。
- **多格式原生报告**：支持实时导出 **PDF**、**自包含 HTML**、**Word (`.docx`)**、**结构化 JSON** 与 **SVG** 报告，全部严格脱敏明文密码字段，并防止 CSV 公式注入。
- **冷存储归档与素材包迁移**：已完成/已取消的演练可一键冷归档为带 `manifest.json` 与全量 SHA-256 校验的 ZIP 归档包并回收数据库空间，随时支持原样恢复；通过 `.pgbundle` 演练素材包可一键导出/导入「邮件模板 + 场景 + 附件 + 站点资源」并自动剥离所有目标、凭据与遥测数据。

### 6. C++ 载荷构建、加密回连与遥测归因

- **四类不可变版本化载荷资源**：`Behavior`（多文件 C++17 工作区 IDE + `resources/` 自动内嵌 `RT_RCDATA` + Allowlist 编译选项）、`Transport`（含 `builtin-https-raw@v1` / `json` / `form` 三套只读预设）、`Packaging`（图标/资源克隆/Manifest 剥离/VersionInfo/Authenticode 签名/LNK 快捷方式/AES-256 ZIP）与 `Recipe`（架构/端点/引用绑定）。
- **零重编译缓存与内存配置注入**：L0 编译基底 → L1 PE 外观封装 → L2 逐目标 256 KiB `AGCF` TLV 内存补丁，修改端点、密钥或内嵌诱饵文件无需重编 C++ 源码。
- **端到端加密协议与双视图遥测**：采用 ECDH P-256 + HKDF-SHA256（`pg-env-v1`）+ AES-256-GCM 完整头 AAD 信封（`OuterMagic=0x01`），支持 `raw` / `json_b64` / `form_b64` 三种编码与 64 帧滑动窗口防重放；反连管理支持「按主机」与「按单次回调」双视图、Evidence SHA-256 CAS 配额/GC 与载荷密钥环管理。详见 [docs/agent-builder.md](docs/agent-builder.md)。

### 7. 统一封禁名单、多渠道事件推送与拦截审计

- **统一封禁名单（系统设置 → 安全与过滤 → 封禁名单）**：
  - **封禁 IP**：融合系统限流自动封禁与管理员手动添加，支持单 IP（IPv4/IPv6）与 CIDR 网段、临时期限（1h / 24h / 7 天 / 30 天）或永久封禁，附带封禁原因与一键解封；
  - **封禁邮箱（`banned_emails`）**：融合 SMTP 5xx 永久硬退信自动加入与管理员手动添加，**发信时自动跳过，同时落地页表单与 C2 回连一并静默拦截**，支持按来源筛选、搜索、分页与解封。
- **防护规则（系统设置 → 安全与过滤 → 防护规则）**：集中管理表单/C2/匿名访问 5 项限流自动封禁阈值与邮件安全网关扫描器 UA 正则过滤规则（内置实时样本测试器）。
- **多渠道 Webhook 按事件订阅（系统设置 → 通知与 Webhook）**：支持飞书、企业微信、钉钉与通用 JSON Webhook（HMAC-SHA256 签名，仅允许公网 HTTPS 防 SSRF），**每个渠道独立勾选订阅事件**：
  - 演练行为：`点击链接`（默认不勾选，勾选后仅实时推往对应 Webhook，不刷爆站内小铃铛，且自动排除扫描器并支持单目标首次去重）、`附件下载`、`凭据提交`；
  - 演练与防护：`演练完成`、`异常暂停`、`表单限流`。
- **操作审计与拦截日志（系统治理 → 审计与拦截）**：集中追踪全部管理员与 MCP 操作变更记录，并在 **拦截日志** 标签页审查扫描器过滤、重复提交、邮箱拦截与无效令牌等丢弃流水（支持按演练筛选、脱敏与 CSV 导出）。

### 8. 全局 AI 助手、内置 MCP 服务与离线原地升级

- **上下文感知全局 AI Copilot（`Ctrl/Cmd+I`）**：右侧停靠全局面板，自动感知当前所在页面（邮件模板 / 场景页面 / 场景列表 / 载荷构建台 / 全局模式），并在顾问对话中内置 **41 工具三层 fail-closed 安全策略**（24 项只读查询自动执行、17 项草稿/资产写操作需管理员在卡片上显式点击确认、全部发信与删除操作永久拦截）。
- **内置 Streamable HTTP MCP 服务端**：挂载于 `{adminPath}/mcp`，默认关闭，支持只读/读写令牌、工具组收窄（`?groups=...`）与 `?mode=compact` 精简发现模式（**8 工具组 / 123 工具** + 4 份内置指南资源 + 3 套标准提示词），配套 [skills/phishguard-mcp-ops/](skills/phishguard-mcp-ops/SKILL.md) Agent Skill。详见 [docs/mcp.md](docs/mcp.md)。
- **Ed25519 签名离线原地升级（`.pgupdate`）**：提供 `cmd/packupdate` 签名打包工具，控制台「系统设置 → 系统更新」支持上传验签、探针预检、自动 SQLite 热备（保留最近 5 份于 `data/backups/`）与原子替换平滑重启。

---

## 安全基线

- **入口隔离与会话安全**：随机管理路径（`/manage-<hex>/`）、HttpOnly + SameSite=Strict 会话 Cookie、写操作 Double-Submit CSRF 校验、强密码策略（12–1024 位，PBKDF2-SHA256 210,000 次迭代）与登录限流防爆破。
- **静态加密与主密钥轮换**：所有 SMTP 密码、DKIM 私钥、LLM API Key、Webhook 密钥与 Cloudflare Tunnel Token 均使用 32 字节主密钥（`data/master.key`）进行带上下文 AAD 的 AES-256-GCM 加密存储，支持离线 `phishguard rotate-master-key` 一键轮换。
- **出站 SSRF 防护**：Webhook、站点代理、URL 探活、GeoIP 下载等出站请求默认经 `safeweb` 严格拦截回环、内网、链路本地与云元数据地址（LLM 端点与连通探测可在系统设置中按需调整私网策略）。
- **合规透明**：管理员登录显式确认授权边界，全量后台及 MCP 变更写入审计日志，数据保留清理默认关闭（`auto_cleanup: false`），不自动删除审计、访问日志或通知。详见 [SECURITY.md](SECURITY.md)。

---

## 命令行、反向代理与运维维护

### 主程序命令行参数（`phishguard`）

```bash
phishguard [flags]
phishguard version
phishguard rotate-master-key [-data-dir data] [-db-path ""]
```

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `-addr` | `0.0.0.0:8080` | 管理控制台监听地址（生产环境建议 `127.0.0.1:8080` 配合 TLS 反代） |
| `-data-dir` | `data` | 运行期数据目录（存放 `config.toml`、`master.key`、`phishguard.db`、`attachments/`、`evidence/`、`archives/`、`backups/`、`updates/` 等） |
| `-db-path` | `<data-dir>/phishguard.db` | 自定义 SQLite 数据库路径 |
| `-trusted-proxies` | `""` | 逗号分隔的可信反向代理 IP/CIDR 列表（仅对命中来源信任 `X-Forwarded-For` / `X-Real-IP`） |
| `-tls-cert` / `-tls-key` | `""` | 管理控制台原生 HTTPS PEM 证书与私钥（需成对提供） |
| `-log-level` | `info` | 日志级别：`debug` / `info` / `warn` / `error` |
| `-dev` | `false` | 开发模式（不提供内嵌前端静态资源） |
| `-healthcheck` | `false` | 探测本地 `/healthz` 并以状态码 `0/1` 退出（用于容器健康检查） |
| `-version` | `false` | 输出版本、构建提交与运行时信息后退出 |

### 关键环境变量与 `config.toml`

- **`data/config.toml`**：`admin_path`（随机管理路径）、`timezone`（默认 `Asia/Shanghai`）、`guard_max_buckets`（限流桶上限，默认 `4096`）。
- **常用环境变量**：
  - `GOMEMLIMIT` / `PHISHGUARD_MEM_LIMIT`：Go 软内存上限（默认 `512MiB`，支持 `1GiB` / `off`）；
  - `PHISHGUARD_MINGW_X64` / `PHISHGUARD_MINGW_X86`：覆盖 MinGW-w64 交叉编译器路径；
  - `PHISHGUARD_UPDATE_PUBKEY` / `PHISHGUARD_DISABLE_SELF_UPDATE` / `PHISHGUARD_EXTERNAL_SUPERVISOR`：控制 `.pgupdate` 升级验签公钥、禁用原地升级或交由外部进程守护重启；
  - `PHISHGUARD_REPORT_FONT`：自定义 PDF 报告字体文件路径。

### 备份恢复与应急改密

- 控制台 **系统设置 → 运行与维护** 支持一键在线热备数据库（`VACUUM INTO`）与空间整理（Incremental Vacuum），并可配置日志保留天数。
- 遗忘管理员密码时可使用随包脚本离线重置：`python3 deploy/scripts/change-admin-password.py --data-dir ./data --confirm-stopped`。
- 完整运维手册见 [docs/backup-restore.md](docs/backup-restore.md)。

---

## 技术栈、目录结构与测试

### 核心技术栈

- **后端**：Go `1.25.0`（纯 Go `CGO_ENABLED=0`）、`modernc.org/sqlite`（WAL 分离连接池）、内置预压缩静态资产（Brotli + Gzip）、SSE 事件总线、Streamable HTTP MCP
- **前端**：React `19.2`、TypeScript `6.0`、Vite `8.0`、Tailwind CSS `4.3`、TanStack Query `5`、React Router `7`、React Flow `12`、Radix UI、CodeMirror `6`、Vitest `4`

### 仓库目录结构

```text
.
├── backend/
│   ├── cmd/
│   │   ├── phishguard/       # 主服务入口、启动横幅与 rotate-master-key 子命令
│   │   ├── packupdate/       # Ed25519 .pgupdate 签名打包与验签工具
│   │   └── genapitypes/      # Go DTO → TypeScript 类型生成器
│   ├── internal/             # API 路由与处理器、领域模型、SQLite 存储、发信调度、场景引擎、载荷构建、遥测、MCP、AccessGuard、GeoIP、升级器
│   └── pkg/                  # 错误信封、契约键、多语言翻译、代理信任、safeweb SSRF 防护、参数校验
├── frontend/
│   ├── src/
│   │   ├── api/              # 端点表、自动生成类型 generated.ts、TanStack Query 键与客户端
│   │   ├── design-system/    # 组件库、主题色与 Modal/Sheet 原语
│   │   ├── i18n/             # 9 命名空间按路由懒加载中英双语文案
│   │   └── modules/          # 控制台、演练、模板中心、组织与目标、邮件模板、场景编排、附件、站点、发信、反连、载荷构建、全局 AI、审计、通知、设置、作战室
│   └── scripts/              # 版本同步与死导出静态检测
├── deploy/                   # Dockerfile（完整/精简多阶段）、docker-compose.yml 与构建/测试/发布/改密脚本
├── docs/                     # 全部技术与使用手册（含外部大模型入口与界面截图）
└── skills/                   # 面向 AI 客户端的 phishguard-mcp-ops Agent Skill
```

### 运行测试与质量门禁

```bash
# 后端格式、静态检查与全量单测（含路由契约、类型同步、死导出 AST 校验与数据库测试）
cd backend && go vet ./... && go test ./...

# 重新生成前端 TypeScript API 类型
cd backend && go run ./cmd/genapitypes -out ../frontend/src/api/generated.ts

# 前端类型检查、ESLint、零死导出校验与 Vitest 全量单测
cd frontend && npm run typecheck && npm run lint && npm run check:dead-exports && npm test

# 或直接运行打包脚本
bash deploy/scripts/test.sh
bash deploy/scripts/test-frontend.sh
```

---

## 文档索引

| 文档 | 内容 |
| :--- | :--- |
| [docs/README.md](docs/README.md) | 文档总入口与外部 AI 模型阅读顺序 |
| [docs/agent-setup.md](docs/agent-setup.md) | 通过 MCP 从零配置并运行演练的可执行 7 步剧本 |
| [docs/mcp.md](docs/mcp.md) | 内置 MCP 服务端权威参考（8 组 / 123 工具、Compact 发现、Copilot 策略与排错） |
| [docs/agent-builder.md](docs/agent-builder.md) | C++17 载荷工作区、L0/L1/L2 缓存、ECDH P-256 加密回连协议与遥测归因 |
| [docs/scheduling.md](docs/scheduling.md) | 演练投递调度、发送池与部门定向路由、波次、暂停恢复与崩溃自愈语义 |
| [docs/api-contract.md](docs/api-contract.md) | HTTP 管理端 API 契约、乐观锁、幂等键、RFC 9457 错误信封与类型生成 |
| [docs/backup-restore.md](docs/backup-restore.md) | 数据目录清单、备份恢复、`.pgupdate` 升级、主密钥轮换、演练冷归档与离线改密 |
| [docs/architecture-i18n-and-time.md](docs/architecture-i18n-and-time.md) | 双语错误契约、UTC 毫秒与默认 UTC+8 时间规则、SQLite 架构与前端工程约定 |
| [skills/README.md](skills/README.md) | 适用于 Antigravity / Claude Code / Codex / Cursor 的 Agent Skill 安装说明 |
| [SECURITY.md](SECURITY.md) | 授权使用边界、私密漏洞报告渠道与安全部署基线 |
| [CHANGELOG.md](CHANGELOG.md) | 版本更新日志 |

---

## 合规与免责声明 / Compliance & Disclaimer

PHISHGUARD 是一款开源的双用途企业安全评估与意识培训软件。下载、部署或使用本软件即表示您确认：

1. 您已就目标组织、收件人范围、测试时间窗与演练形式取得**明确书面授权**；
2. 您不会将本软件用于任何未经授权的网络钓鱼、社会工程攻击、恶意软件分发或数据窃取活动；
3. 本软件按“现状（AS IS）”提供，不附带任何明示或暗示担保；作者与贡献者不对任何误用、违规操作或直接/间接损失承担责任。

---

## 许可证 / License

本项目基于 [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) 开源发布。
