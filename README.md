# PHISHGUARD（fishtool）

**自托管的企业钓鱼演练与安全意识培训平台** · Self-hosted Phishing Drill & Security Awareness Platform

`v2.16.0` · Go 1.25 · React 19 · 单文件二进制 · SQLite · 零外部运行时依赖

**简体中文** | [English](README_EN.md)

> ⚠️ **授权使用声明 / AUTHORIZED USE ONLY**
> 本项目仅限**已获得明确书面授权的**企业安全意识培训、内部钓鱼演练与授权红队评估使用，严禁用于任何未授权攻击或凭据窃取。使用者须自行承担全部合规与法律责任。
> **For AUTHORIZED enterprise security training, internal phishing drills, and penetration testing ONLY. Unauthorized use is strictly prohibited.**

---

## 目录

- [它解决什么问题](#它解决什么问题)
- [界面预览](#界面预览)
- [部署与快速上手](#部署与快速上手)
- [MCP 与 Agent Skill：交给外部 AI 运维](#mcp-与-agent-skill交给外部-ai-运维)
- [整体架构与双平面隔离](#整体架构与双平面隔离)
  - [用户访问与平台响应全链路](#用户访问与平台响应全链路)
- [演练的关键设计](#演练的关键设计)
  - [1. 组织、人员与名单：身份解耦与快照冻结](#1-组织人员与名单身份解耦与快照冻结)
  - [2. 生命周期与发前预检：排程保存与启动上膛分离](#2-生命周期与发前预检排程保存与启动上膛分离)
  - [3. 投递引擎：At-Most-Once、四阶段流水线与故障即暂停](#3-投递引擎at-most-once四阶段流水线与故障即暂停)
  - [4. 分批排程、波次检视与发送池路由](#4-分批排程波次检视与发送池路由)
  - [5. 追踪归因、多渠道分发与抗扫描降噪](#5-追踪归因多渠道分发与抗扫描降噪)
  - [6. 多页交互场景引擎、沙箱预演与自定义表单采集](#6-多页交互场景引擎沙箱预演与自定义表单采集)
  - [7. EXE 载荷两阶段构建与信标回连归因](#7-exe-载荷两阶段构建与信标回连归因)
  - [8. 评估复盘、三格式报告与可验证冷存储归档](#8-评估复盘三格式报告与可验证冷存储归档)
  - [9. SOC 实时作战指挥大屏：单屏态势指挥舱与抗噪声聚合](#9-soc-实时作战指挥大屏单屏态势指挥舱与抗噪声聚合)
- [性能架构与内存治理](#性能架构与内存治理)
- [安全基线与工程取舍](#安全基线与工程取舍)
- [命令行参数、反向代理与运维维护](#命令行参数反向代理与运维维护)
- [技术栈、目录结构与测试](#技术栈目录结构与测试)
- [文档索引](#文档索引)
- [合规与免责声明 / Compliance & Disclaimer](#合规与免责声明--compliance--disclaimer)
- [许可证 / License](#许可证--license)

---

## 它解决什么问题

一次严肃的企业钓鱼演练远不只是“群发一封带链接的邮件”。在真实环境中，操作员会立刻遇到一连串工程难题：

- **重复发信事故**：进程重启、网络抖动或并发调度导致同一个员工收到两封一模一样的钓鱼邮件，演练当场暴露；
- **组织变动污染历史**：员工离职、调岗或换邮箱后，回看上季度演练报告时部门统计全部错位；
- **安全网关假点击**：邮件安全网关和 IM 链接预览机器人提前抓取链接，把打开率/点击率彻底冲真为假；
- **单页模板过于简陋**：现代企业认证普遍包含登录 + MFA / 短信核验 / 二次确认，单页静态站点无法模拟真实链路；
- **演练规模与审计压力**：演练结束后需要给管理层输出脱敏报告、按合规要求归档冷存数据，并在跨部门演练中精准控制每批节奏。

**PHISHGUARD（fishtool）** 把整个演练闭环——**受众治理 → 模板与多页场景编排 → 预检与分批投递 → 落地托管与抗噪归因 → EXE/信标联动 → SOC 实时指挥大屏、统计分析、多格式报告与冷归档**——全部装进一个零外部依赖的单文件二进制中（前端通过 `go:embed` 内嵌，数据库为纯 Go SQLite）。

---

## 界面预览

> 截图取自本地演示实例（`v2.16.0` 嵌入式管理控制台 `frontend`，标准桌面 `1440×900` / 作战大屏 `1920×1080`，支持浅色 / 深色双模式、深钴蓝 / 经典靛紫双主题色、三档字号缩放与中英文切换）。

**SOC 实时作战指挥大屏（1920×1080 单屏态势指挥舱 · 120fps GPU 合成 · SSE 实时驱动 · 快捷键 `F` 全屏 / `P` 脱敏 / `M` 音效 / `Space` 动效 / `R` 刷新）**

![SOC 实时作战指挥大屏](docs/screenshots/14-war-room.png)

| 控制台总览 | 演练详情（7 任务标签 + 转化漏斗） |
|---|---|
| ![控制台](docs/screenshots/02-dashboard.png) | ![演练详情](docs/screenshots/04-campaign-detail.png) |

| 多页场景编排与快照热发布 | 落地站点托管与公网隧道 |
|---|---|
| ![场景编辑器](docs/screenshots/07-scenario-editor.png) | ![站点管理](docs/screenshots/08-sites.png) |

| 动态追踪附件（PDF / DOCX / ICS） | 站点白名单回调捕获（CORS / CSRF / OAuth） |
|---|---|
| ![动态追踪附件](docs/screenshots/09-attachments.png) | ![站点回调捕获](docs/screenshots/10-site-callbacks.png) |

| 演练活动管理 | 分发链接与二维码通道 |
|---|---|
| ![演练活动](docs/screenshots/03-campaigns.png) | ![分发链接](docs/screenshots/13-distribution-links.png) |

| 组织树与受众治理 | 系统设置（分组导航与运行概览） |
|---|---|
| ![组织架构](docs/screenshots/05-organization.png) | ![系统设置](docs/screenshots/12-settings.png) |

---

## 部署与快速上手

### 方式一：单文件生产构建（推荐）

纯 Go（免 CGO）支持开箱交叉编译：`linux/amd64`、`linux/arm64`、`linux/loong64`、`windows/amd64`。

```bash
# Linux / macOS（自动构建并嵌入控制台 frontend，产物输出至 dist/）
bash deploy/scripts/build.sh
bash deploy/scripts/build.sh --goos linux --goarch amd64 -o dist/fishtool-linux

# Windows PowerShell
.\deploy\scripts\build.ps1
.\deploy\scripts\build.ps1 -TargetOS linux -TargetArch amd64
```

### 方式二：Docker / Docker Compose

```bash
# 构建并运行（自动嵌入 frontend，内置 MinGW 支持在线编译 EXE，默认 TZ=Asia/Shanghai）
docker build -f deploy/Dockerfile -t fishtool .
docker run -d -p 8080:8080 -v fishtool-data:/data fishtool

# 生产推荐：只读根文件系统 + 能力裁剪 + 资源上限
docker compose -f deploy/docker-compose.yml up -d --build
```

> 不需要在线编译 EXE 时，构建镜像可传 `--target runtime-slim` 获取精简镜像。

### 方式三：本地源码开发

```bash
# 1. 启动后端（首次运行自动建库并在横幅打印随机管理路径与初始管理员凭据，仅显示一次）
cd backend && go run ./cmd/fishtool

# 2. 启动前端控制台（Vite :5174 自动代理 /api 至 :8080）
cd frontend && npm install && npm run dev
```

### 10 分钟跑通首次演练

| 步骤 | Web 控制台操作 | 等效 MCP 工具 |
| :---: | :--- | :--- |
| 0 | 用启动横幅账号登录 `http://<host>:8080/manage-xxx/` | 启用 MCP 并签发 Bearer 令牌 |
| 1 | 组织与受众 → 建组织树 → CSV 导入人员并发布名单版本 | `org_units_create` / `persons_import` / `roster_version_publish` |
| 2 | 发信配置 → 新建 SMTP 账号或发送池 → 无损握手探测 | `smtp_accounts_create` / `smtp_accounts_test` · `smtp_pools_test`（`validate_only: true`） |
| 3 | 邮件模板 → 编写含 `{{.TrackingBaseURL}}/r/{{.ClickToken}}` 的模板 | `templates_create` |
| 4 | 场景编排 → 拖拽建多页流程 → 沙箱预演 → 执行校验 | `scenarios_create` / `scenario_pages_create` / `scenarios_validate` |
| 5 | 落地站点 → 绑定场景、填写可达 `public_url` → 启动站点 | `sites_create` / `sites_start` |
| 6 | 演练活动 → 新建并绑定名单与排程 → 预检全绿 → 启动投递 | `campaigns_create` / `campaigns_precheck` / `campaigns_start` |
| 7 | 演练详情 → 查看波次名单、漏斗与表单 → 预览并导出 PDF / HTML / Word 报告 | `campaign_summary` / `campaign_debrief` / `campaigns_report_json` |

---

## MCP 与 Agent Skill：交给外部 AI 运维

PHISHGUARD 内置基于 Streamable HTTP + JSON-RPC 2.0 的 **MCP（Model Context Protocol）服务端**（完整兼容 `2025-06-18` / `2025-03-26` / `2024-11-05`，`19 个工具组 / 245 个工具`，内置 Resources 与 Prompts）。控制台默认推荐 **`?mode=compact` 精简发现模式**（`tools/list` 仅暴露 `mcp_search_tools`、`mcp_invoke_tool`、`drill_overview`、`campaign_summary`、`campaign_debrief`、`audience_prepare_roster` 最多 6 个高频入口，支持中英文同义词排序搜索与智能 Schema 裁剪，节省约 97% 上下文 Token）与 **`?groups=...` 客户端分组收窄**；配合仓库内置的 **Agent Skill**，外部 AI 客户端可以安全、规范地协助筹备演练、编排多页场景、执行预检与输出脱敏复盘；控制台同步提供按工具/分组/令牌维度的 MCP 调用次数与耗时统计。

### 安全设计
- **默认关闭 & 按组裁剪**：在控制台「系统设置 → MCP」启用端点、按需勾选暴露工具组并签发 Bearer 令牌；未勾选的工具组不会出现在 `tools/list` 中，客户端通过 `?groups=` 也只能收窄而绝不可越权扩大。
- **只读令牌与发信总闸分离**：支持签发严格只读令牌（`tools/list` 自动隐藏所有写工具）；全局开关「允许 AI 发送（`allow_sending`）」**默认关闭**——关闭期间 AI 只能创建草稿、保存排程计划、执行预检以及调用 `smtp_accounts_test` / `smtp_pools_test` 的 `validate_only: true` 无损探活，所有真实发信与上膛调用均被服务端拒绝。
- **防误删、幂等与同源保护**：所有删除/归档/撤销类工具强制显式传入 `confirm: true`；所有写操作支持 `command_id` 幂等重试；请求携带 `Origin` 头时执行同源 Host 校验防御 DNS Rebinding；二进制上下文回传上限 `256 KiB`；`settings_mcp`、`settings_llm_get` 与 `settings_connectivity_get` 在 MCP 侧严格只读（宿主安全边界、ACME、反代信任段、虚拟主机端口与编译器路径均仅限控制台运维修改），杜绝 AI 自我扩权或放宽内网访问边界。
- **令牌级审计归因**：每一次 MCP 调用都在审计日志记为 `admin via mcp:<令牌名>`。

### 客户端接入示例
```jsonc
{
  "mcpServers": {
    "fishtool": {
      "type": "http",
      "url": "http://127.0.0.1:8080/manage-xxxx/mcp?mode=compact",
      "headers": { "Authorization": "Bearer <创建令牌时生成的明文>" }
    }
  }
}
```

### AI 运维资料配套
- **开箱即用 Agent Skill**：[skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md)（7 步标准演练 SOP、变量白名单、多页场景流转契约、落地站点 `bind_addr`/`public_url` 决策矩阵；安装方式见 [skills/README.md](skills/README.md)）
- **从零配置可执行剧本**：[docs/agent-setup.md](docs/agent-setup.md)
- **MCP 协议与全量工具参考**：[docs/mcp.md](docs/mcp.md)

---

## 整体架构与双平面隔离

PHISHGUARD 在运行时严格拆分**管理平面**与**演练（受害者）平面**，两者拥有独立的 HTTP 路由器与网络监听器，受害者侧在结构上不可能触达任何管理接口：

```text
┌─────────────────────────────────────────────────────────────────────────┐
│ 管理平面（随机路径 /manage-<random>，独立监听器，原生 TLS / 反代接入）      │
│  ├── Web 控制台（React 19 / SOC 大屏，SSE 实时刷新，中英双语/双主题）     │
│  ├── REST 管理 API + 字段级 Before→After 审计日志 + 告警通知（四通道）    │
│  └── 内置 MCP 服务（/manage-<random>/mcp，19 工具组 / 245 工具，令牌隔离） │
└───────────────────────────────┬─────────────────────────────────────────┘
                                │ SQLite（WAL 单写并发读池 + 增量迁移 v1–v11 + 主密钥加密 + 印章校验）
┌───────────────────────────────▼─────────────────────────────────────────┐
│ 演练引擎（后台串行调度 + 发送流水线 + 沙箱 + 报告/归档）                  │
│  ├── 排程调度器（每活动独立串行 Worker，全局上限 8，版本隔离）            │
│  ├── 发送流水线（Load → Personalize → Build EXE → Deliver）              │
│  └── 发送池健康与路由（组织路由 / 熔断 / UTC+8 日配额 / 中继连接复用）    │
└───────────────────────────────┬─────────────────────────────────────────┘
                                │ 独立端口 HTTP/HTTPS · 可配虚拟主机端口 · Quick/Named Tunnel · C2 TLS
┌───────────────────────────────▼─────────────────────────────────────────┐
│ 演练平面（与管理面完全隔离，面向受演练目标，支持配置/证书零停机热更新）    │
│  ├── 追踪入口：可自定义前缀（默认 /o · /r · /qr · /flow · /event · /assets）│
│  ├── 访问策略与伪装：CIDR / 离线 GeoIP / 时间窗围栏 · 自定义响应头与子路径挂载│
│  ├── 抗噪防护：安全网关/扫描器/预览机器人识别 · 兜底伪装 · drop_events 分流│
│  └── 信标监听：多端口自签 TLS + RSA/AES-GCM 加密帧回连                    │
└─────────────────────────────────────────────────────────────────────────┘
```

### 用户访问与平台响应全链路

下面以一个受演练目标从“收到邮件”到“完成交互 / 载荷回连”的完整轨迹，说明**用户每一步触发的端点**以及**平台内部的校验、状态推进、落库与告警动作**：

```mermaid
sequenceDiagram
    autonumber
    actor U as 受演练用户
    participant S as 演练平面（落地站点 / C2）
    participant F as 流程引擎与存储（Flow / SQLite）
    participant C as 管理台（SSE / 四通道告警）

    Note over U,C: 阶段 1：打开邮件、点击链接或扫码
    U->>S: 打开邮件加载隐藏像素 · GET /o/{open_token}
    S->>F: SHA-256 查缓存/库校验令牌 + 扫描器 UA 识别，写入 email_opened
    F-->>C: SSE 实时刷新打开计数
    S-->>U: 200 OK（1×1 透明 GIF，HEAD 探针不计事件）

    U->>S: 点击链接 GET /r/{click_token} 或扫码 GET /qr/{qr_token}
    S->>F: IP 限流 + 校验站点归属（无效直接 404）+ 写入 link_clicked / qr_scanned
    F-->>S: 铸造或复用会话级 page_token（与原始点击令牌隔离）
    S-->>U: 302 Found → /{entry_path}?t={page_token}

    Note over U,C: 阶段 2：落地页渲染与页面微交互
    U->>S: 访问页面 · GET /{page_path}?t={page_token}
    S->>F: 校验 page_token 与 access_policy，创建/恢复 FlowSession，写入 page_visited
    F-->>S: 按 target/flow 转义回填变量 + 自动注入追踪与表单拦截脚本
    S-->>U: 200 OK（渲染仿真页；流程已完成则按 completion_path 重定向）

    U->>S: 聚焦/输入/10s 心跳/离开 · POST /event/{page_token}
    S->>F: IP 与心跳限流 + 白名单事件校验，写入 campaign_events
    S-->>U: 204 No Content（统一静默响应，不暴露令牌状态）

    Note over U,C: 阶段 3：表单提交、条件分支与实时告警
    U->>S: 提交表单 · POST /flow/{page_token}/submit（page_id + fields）
    S->>F: 限流与 500ms 去重 + 校验当前页（旧标签页记入 drop_events）+ 写入 form_submitted
    F-->>C: 推送 SSE + 触发站内通知与飞书/企微/钉钉/Webhook 告警
    F->>F: 求值布尔条件表达式树并推进 FlowSession 状态
    S-->>U: 200 JSON 动作指令（navigate 下一页 / alert 弹窗重填 / landing 宣教页 / redirect）

    opt 按钮跳转或延时自动流转
        U->>S: GET /flow/{page_token}/trigger?type=button_click|auto_timer
        S->>F: 校验会话与触发器规则，推进步骤并记录流转事件
        S-->>U: 200 JSON 下一步动作指令
    end

    opt 附件演练：执行逐目标专属 EXE 载荷
        U->>S: 加密回连 · C2 独立自签 TLS 端口（RSA + AES-GCM 帧）
        S->>F: session/seq 防重放 + 落库主机信息与截图，经编译审计归因到（演练, 目标）
        F-->>C: 管理台实时展示受控主机与截图证据
    end
```

| 用户动作 | 触发端点 | 平台核心处理与防呆机制 | 返回结果 |
| :--- | :--- | :--- | :--- |
| **打开邮件** | `GET /o/{open_token}` | 哈希查缓存校验令牌；扫描器 UA 打标；写入 `email_opened`；`HEAD` 探针直接放行不记事件 | `200` + 1×1 透明 GIF（`no-store`） |
| **点击链接 / 扫码** | `GET /r/{click_token}`<br>`GET /qr/{qr_token}` | IP 限流；无效或跨站令牌直接 `404`（不暴露入口结构）；`HEAD` 预检不消耗令牌；写入 `link_clicked`（含标签）/ `qr_scanned`；铸造/复用 `page_token` | `302 Found` → `/{entry_path}?t={page_token}` |
| **浏览落地页** | `GET /{page_path}?t={page_token}` | 校验 `access_policy`（`visited_or_current` / `current_only` / `open`）与完成态跳转；变量强制 HTML 转义；自动注入前端追踪与提交拦截脚本；写入 `page_visited` | `200` 仿真 HTML 或 `302` 重定向 |
| **页内交互 / 心跳** | `POST /event/{page_token}` | 独立 IP 与心跳限流（不挤占提交配额）；16 KiB 上限 + 白名单事件校验；写入 `campaign_events` | 统一 `204 No Content`（零信息泄漏） |
| **提交表单** | `POST /flow/{page_token}/submit` | IP 限流 + 500ms 防重放 + 校验 `page_id == CurrentPageID`（过期标签页拒收并记 `drop_events`）；脱离断连保护持久化提交字段；触发四通道告警与 SSE；求值条件分支 | `200 JSON` 动作指令（`navigate` / `alert` / `landing` / `end_flow` / `redirect` / `webhook`） |
| **点击按钮 / 定时** | `GET /flow/{page_token}/trigger` | 校验会话令牌与当前页触发器（`button_click` / `auto_timer`）；推进状态机 | `200 JSON` 下一步动作指令 |
| **运行 EXE 载荷** | C2 监听端口（TLS） | RSA 解包会话密钥 + AES-GCM 解密 + `session/seq` 防重放；扩展名白名单校验证据文件；通过编译审计回溯 `(演练, 目标)` | 加密确认帧；管理台实时入库主机与截图 |

---

## 演练的关键设计

以下 9 项核心设计决定了 PHISHGUARD 在真实企业演练中的准确性、安全性与可控性。

### 1. 组织、人员与名单：身份解耦与快照冻结

演练评估的核心前提是**人、邮箱、部门、名单版本四者职责清晰，且历史事实不可被后续人事变动篡改**：

- **组织树（`org_units`）**：支持「公司 → 多级部门」任意嵌套与整棵子树移动/重命名；当节点下存在子部门或生效成员时禁止删除，防止孤儿数据。
- **人员与邮箱解耦（`persons` + `person_addresses`）**：一人可拥有多条邮箱（工作/个人/其他），邮箱全局唯一。员工更换邮箱时不需要新建人员，历史跨演练风险画像保持连续。
- **带时间窗的部门归属（`org_unit_memberships`）**：归属不是人员表上的单个文本列，而是带生效区间 `[valid_from, valid_to)` 的独立记录。员工调岗后系统能准确回答“三个月前那次演练时他在财务部还是研发部”。
- **名单版本化（`rosters` → `roster_versions`）**：名单容器自身不直接存人，每次发布生成不可变版本（v1、v2…）并支持版本间增删 Diff；演练绑定具体版本后，报告可精确溯源“本次演练使用了哪一版名单”。
- **目标入池即快照冻结（`campaign_targets`）**：无论通过组织子树、名单版本、标签还是邮箱导入演练，目标加入活动瞬间即冻结当时的姓名、邮箱与组织路径快照。此后改部门名或调岗不会回写污染历史演练统计。
- **人员长期风险画像**：跨所有在线演练聚合单人的打开、点击、表单提交与回连记录，自动计算风险分级；支持中英文表头 CSV 批量导入（`org_path` 缺失节点自动建树，并可顺手生成名单版本）。

---

### 2. 生命周期与发前预检：排程保存与启动上膛分离

```text
                start（通过预检）
   ┌─────────┐ ─────────────────► ┌───────────┐  到点触发   ┌─────────┐
   │  draft  │                    │ scheduled │ ──────────► │ running │
   │（草稿）  │ ─── 立即发送 ─────► └───────────┘             │（运行中）│
   └─────────┘                                              └────┬────┘
        │                                                    ▲   │ 人工暂停 / 异常熔断 /
        │ 保存 scheduled_at / batch_schedule                 │   │ 进程重启 / 批次耗尽仍有余量
        ▼                                               恢复 │   ▼
   仍保持 draft（绝不隐式上膛）                              ┌─────────┐
                                                            │ paused  │
                                                            │（已暂停）│
                                                            └────┬────┘
                                                                 │ 不可逆终态
                                                     ┌───────────┴───────────┐
                                                     ▼                       ▼
                                               ┌───────────┐           ┌───────────┐
                                               │ completed │           │ cancelled │
                                               └───────────┘           └───────────┘
```

- **保存排程 ≠ 启动上膛**：在 `draft` 状态下配置或编辑 `scheduled_at`（定时启动）或 `batch_schedule`（手动批次表）只会持久化计划，状态始终保持 `draft`，不会自动入队发信任务。只有显式执行「启动」（`POST /api/campaigns/{id}/start`）并通过全量预检后，活动才真正上膛。
- **结构化发前预检（Precheck）**：启动前服务端逐项核查并区分「阻塞项（`blocking: true`）」与「非阻塞提醒（`warning`）」，每项自带 `owner` 指向修复页面：
  - **阻塞项**：活动状态合法性、SMTP 账号或发送池**逐成员**配置与 TLS 完整性、邮件模板存在性、落地站点运行态与有效 `public_url`、绑定场景校验结果（无断链/入口缺失）、待发目标数、批次排程与重复点名校验；
  - **非阻塞提醒**：普通追踪链接或 `{{.QRCode}}` 二维码使用私网/回环/链路本地 `public_url` 时的可达性警告、二维码容量上限校验（`len(public_url) + 4 + 32 ≤ 213` 字节）、直连 MX 发件域配置与收件方自托管冲突告警。

---

### 3. 投递引擎：At-Most-Once、四阶段流水线与故障即暂停

在安全演练场景中，**投递语义刻意设计为 `at-most-once`（至多一次），而不是 `at-least-once`**：宁可因为异常漏发一人等待人工确认，也绝不向同一目标发送两封重复钓鱼邮件。

**逐目标四阶段流水线**：

```text
[1. Load]        批次级预加载与缓存：SMTP 账号（解密一次）、模板、固定附件、站点基址
      │
[2. Personalize] 逐目标铸造唯一令牌（open / click / 多标签 click / qr），
      │          变量替换按上下文分三份（HTML 转义 / 邮件头去 CRLF / 纯文本原文），
      │          自动注入打开像素与内联二维码 CID
      │
[3. Build]       若模板绑定 C++ 代码模板，为该目标生成专属 EXE 载荷
      │
[4. Deliver]     发前二次复检目标未被移除 → SMTP 投递 → 写入唯一结果与发送日志
```

**防重复投递与异常自愈机制**：

- **两级原子认领 + 持久锁**：待发池仅捞取 `pending` 且无锁目标；任务级通过 CAS 认领，目标级持持久锁，投递成功后锁永不释放；中途移除的目标在发前二次复检阶段立刻拦截。
- **区分“入网前”与“入网后”失败**：仅当错误发生在邮件正文尚未进入网络前（连接、TLS 握手、认证、信封阶段 `PreDataError`），系统才会自动退避重试一次；一旦正文已进入网络（如 `DATA` 后超时或写库异常），**绝不自动重试**。
- **故障即暂停，绝不无人值守盲发**：服务崩溃、重启、批次跑完但仍有未覆盖目标、或失败导致队列清空时，活动一律自动转入 `paused` 并推送告警。已认领但结果未知的目标在重启对账时标记为 `failed`，由操作员确认后通过「重发失败」（重置状态与重新入队在同一事务完成）作为唯一回池路径。
- **清晰区分发信回执语义**：发信日志成功态明确标注为「**SMTP 已接收（SMTP Accepted）**」，客观反映“上游 SMTP 已受理”，不误导为“必然进入收件箱”。

---

### 4. 分批排程、波次检视与发送池路由

大规模演练必须模拟自然发信节奏，兼顾反垃圾信誉、SMTP 配额与中途止损窗口（完整规则见 [docs/scheduling.md](docs/scheduling.md)）：

- **三种排程模式**：
  1. **立即发送**：按 `send_batch_size` + `send_interval_seconds` 自动连续续批；
  2. **定时启动（`scheduled_at`）**：到点首批触发，后续自动续批；
  3. **手动分批排程（`batch_schedule`）**：逐波次排定发送时刻，支持两种波次语义——**点名式**（显式指定 `target_ids`，校验保证一人不跨批重复）与**池子式**（指定 `batch_size`，到点按入库顺序抓取最早 N 个待发目标）。
- **三层节奏解耦**：波次表管“哪批几点发谁”、批间隔管“自动续批的波次间隔”、每封间隔（含随机上限）管“同一波次内相邻两封邮件的随机错峰”。每个活动拥有独立串行 Worker（全局上限 8），多演练并行互不阻塞。
- **重排版本隔离**：修改已启动/已预约活动的排程时，旧任务全部作废、按新表重建并递增排程版本，恢复对账仅在同一版本内执行，旧波次的成功记录不会误压制新波次。
- **波次收件人检视**：在控制台「演练详情 → 发送日志 → 排程任务队列」（或 MCP `campaigns_job_targets`）点击任意波次，可按波次状态直接查看：
  - 点名波次 → 显式绑定的目标清单（`curated`）；
  - 未点名待发波次 → 按入库顺序实时推演的待发池预演名单（`pool_preview`）；
  - 执行中/已完成波次 → 该波次实际触发的逐封投递回执与失败原因（`executed_logs`）。
- **发送池（SMTP Pool）与中继优化**：
  - 逐封按 **`组织单元发件身份路由 → 账号健康度（连续失败熔断 / 按 UTC+8 零点重置的 daily_cap / 单账号限速）→ 池策略（轮询 / 故障转移 / 加权随机）`** 选择账号；路由指定账号不可用而触发池策略代发时，发信日志明确标注身份降级原因。
  - 中继模式在单批次内按账号复用 SMTP/TLS 连接（单连接满 50 封或 30 秒自动轮换），降低频繁握手开销；直连 MX 模式自行解析收件域 MX 直投 25 端口。
  - 配套提供 `validate_only` 纯握手探活（EHLO/STARTTLS/AUTH 后立即断开，不发真实邮件）、SMTP DNS 投递体检（SPF / DKIM / DMARC / MX）与退信抑制列表。

---

### 5. 追踪归因、多渠道分发与抗扫描降噪

- **全渠道统一归因**：

| 归因渠道 | 路径 / 载体 | 触发事件 | 关键细节 |
| :--- | :--- | :--- | :--- |
| **打开像素** | `/o/<token>`（1×1 透明 GIF） | `email_opened` | 由发信引擎按演练开关自动注入，模板无需手写 |
| **链接点击** | `/r/<token>` | `link_clicked` | 支持默认点击令牌 + `link_labels` 多按钮独立令牌分流统计 |
| **内联二维码** | `/qr/<token>`（`{{.QRCode}}` / `{{.QRCodeURL}}`） | `qr_scanned` | 发信时动态生成 PNG 内联 CID；扫码独立归因于点击之外 |
| **多页交互与表单** | `/flow/<token>/*` · `/event/<token>` | `page_visited` / `form_submitted` / `page_left` 等 | 关联会话状态机与 8 项分类行为开关（focus/blur/input/heartbeat/page_leave/link_click/download/button_click） |
| **页内链接与文件下载** | `/event/<token>` · `/assets/<name>?t=...&dl=1` | `page_link_clicked` / `file_downloaded` | 支持黑/白名单与元素/CSS/URL 三层可配置追踪；站内链自动续传 `?t=`（外链不泄露）；下载权威归因并触发告警 |
| **动态追踪附件** | 逐目标生成的 PDF / `.docx` / `.ics` 日程邀请 | `link_clicked` / `qr_scanned` | 发信时按目标实时渲染专属追踪按钮、超链接与矢量二维码，支持在线样本预览 |
| **站点白名单回调捕获** | 显式白名单路径（如 `/cb/oauth`、`/cb/cors-*`） | `site_callback_captures` 独立留证 | 适配授权 CORS / CSRF / `redirect_url` 未校验回传演练，限体积自动脱敏，`?t=` 自动归人、无令牌独立入表 |
| **非邮件分发链接** | 专属追踪 URL + 二维码 | 与邮件渠道共用同一归因链 | 面向企业微信 / 钉钉 / 飞书 / 短信分发，支持批量生成、撤销与导出 |
| **专属 EXE 附件 / 信标** | 逐目标下载或批量 ZIP + C2 加密回连 | 构建审计 + 主机信息与截图 | 通过编译审计精确归因到具体 `(演练, 目标)` |

- **可编程落地站点与零停机热更新**：支持独立端口 **HTTP/HTTPS** 与可配端口的共享域名虚拟主机（默认 `80/443`，可在线重绑 `8080/8443` 等非特权端口），内置自定义路由前缀（邮件模板 `{{.ClickURL}}` / `{{.QRCodeURL}}` 自动联动）、子路径多挂载（副场景 / `/robots.txt` 静态伪装 / 重定向）、**显式白名单路径回调捕获**（支持 CORS 策略、请求体截断、敏感键自动脱敏与 `?t=` 自动归人）、自定义响应头与兜底伪装、CIDR / 离线 GeoIP / 活动时间窗访问围栏与零副作用策略仿真器（`POST /api/site-services/{id}/simulate`），以及可在新建/编辑站点时一站式配置的 **Cloudflare Quick / Named Tunnel**（支持 AES-256-GCM 加密持久化 Connector Token、`TUNNEL_TOKEN` 环境变量安全注入与随站点启停自动联动）；配置与 TLS 证书支持运行中原子热更新，无需停站。
- **令牌存储与撤销**：数据库仅保存令牌的 SHA-256 哈希，热路径由内存缓存承接（消减 >95% 读库）；每次命中校验状态与过期时间，撤销或归档后立即失效。
- **抗邮件安全网关与扫描器降噪**：追踪入口内置可疑请求识别，覆盖主流漏洞扫描器、URL 沙箱、邮件安全网关（Mimecast / Proofpoint / Microsoft Defender / EOP 等）、IM 链接预览机器人（Slackbot / Discordbot / WhatsApp 等）以及空/极短异常 UA，对异常流量打标并将无效/被拦事件记录至 `drop_events` 供审计排查，防止安全网关预扫刷爆点击率。
- **事件冷热分层**：演练结束 90 天后，后台分批将 `campaign_events` 搬运至旁表 `campaign_events_archive`，所有统计、时间线与导出查询自动对两表做透明 `UNION`，保持热表轻量的同时查询体验无差异。

---

### 6. 多页交互场景引擎、沙箱预演与自定义表单采集

现代企业安全意识演练需要还原真实的多步交互链路（例如「SSO 账号密码页 → 提示口令有误二次核验 → 短信/OTP 验证码页 → 安全宣教落地页」）：

- **可视化状态机编排**：基于 React Flow 编排多页有向图，支持 **6 类页面**（`form`、`static`、`redirect`、`delay`、`external`、`proxy`）、**4 类触发器**（`form_submit`、`button_click`、`auto_timer`、`page_load`）、**嵌套布尔条件表达式树**（`and / or / not`、正则匹配、区间、跨字段比较）与 **6 类动作**（`navigate`、`landing`、`end_flow`、`redirect`、`alert`、`webhook`）。
- **会话访问策略（`access_policy`）**：支持 `visited_or_current`（允许回看已访问页，默认）、`current_only`（严格锁步禁止回退跳跃）与 `open`（自由访问），并支持配置 `completion_path` 指定访客完成流程后重访时的落地宣教页。
- **零侵入运行时脚本注入与可视化追踪配置**：页面作者只需编写标准 HTML `<form>`、`<a>`、下载链接与 `name="..."` 属性（按钮跳转用 `data-flow-navigate="/path"`），无需手写任何追踪 JS；页面编辑器内置可视化「网页跟踪项与细粒度规则」扫描面板，支持黑/白名单、按元素/CSS 选择器/URL 逐项开关、自定义统计标签与星标转化目标（同步支持 `data-no-track` / `data-track-goal` 内联属性），运行时自动注入拦截、站内 `?t=` 续传与 `/assets/` 下载归因，模板变量回填默认强制 HTML 转义。
- **模板中心（Template Hub `/kits`）**：内置测试样板与团队自定义资产库，统一管理整套方案（邮件 + 场景）、独立邮件模板、独立场景流程与单页样板，支持一键实例化、从演练打包与 JSON 导入导出。
- **多页自定义表单双视图与可选密码不落盘**：不限定字段名称，支持采集任意自定义表单项；针对口令/OTP/密钥类敏感字段自动打码，抽屉内支持**逐字段独立显隐**；提供活动级与页面级「服务端密码脱敏不落盘（`redact_passwords`）」开关（**新建演练默认关闭**，合规严格场景可显式开启，服务端落盘前即替换为 `[REDACTED]`）；提供「按目标汇总」与「按提交记录」双视图及多页表单切片筛选。
- **发布快照热更新 + 纯内存沙箱预演**：
  - 静态图校验自动检测入口缺失、死端、无效目标页（阻塞错误）与孤儿页、纯闭环（告警）；支持发布不可变场景快照（`scenario_published_snapshots`），允许运行中站点无缝热发布新版本而不中断在线访客；
  - 内置纯内存沙箱仿真引擎，**无需启动落地站点、不写入任何生产数据**即可模拟目标邮箱变量插值、表单提交、弹窗提示、条件分支、计时器跳转，并实时探测所点击链接/下载/按钮是否命中追踪规则；支持风格预设驱动的 AI 一键生成；画布与页面编辑器均支持撤销/重做（带 2 MiB 内存上限）与本地草稿自动防丢。

---

### 7. EXE 载荷两阶段构建与信标回连归因

针对需要评估终端执行风险的授权红队/附件演练：

- **两阶段高速构建（载荷构建工作台）**：模板首次构建时使用 MinGW 编译一次通用基座二进制，后续对演练内每个目标仅需**微秒级写入专属槽位补丁**即可产出每人唯一的 EXE 载荷；若自定义模板不满足槽位契约则自动回退完整编译，兼顾性能与灵活性；内置可控私网策略的 TCP 连通测试（`POST /api/exetools/check-connectivity`）。
- **可组合后处理管线**：支持反虚拟机检测、载荷加密、PDF 捆绑、PE 图标/资源/Manifest 修改、RLO、代码签名与 ZIP 打包；内置标准 C++ Beacon 模板（回连库内字符串编译期派生密钥加密、剥离符号表）。
- **加密信标回连与归因（反连管理）**：反连监听器支持多端口自签 TLS 与服务重启自动恢复；载荷与监听器之间使用 **TLS + RSA 包裹会话密钥 + AES-GCM 帧加密**，并通过 GCM 明文内 `session/seq` 水位防重放，证据文件强制路径语法校验与扩展名白名单；每一台回连受控端及截图均通过构建审计精准关联回 `(演练, 目标)`。

---

### 8. 评估复盘、三格式报告与可验证冷存储归档

- **多维分析视角**：单次演练漏斗（含独立文件下载转化）、页内链接与下载热点榜（`GET /api/campaigns/{id}/link-stats`）、场景分支转化与逐目标可读时间线；多演练横向对比（`/api/analytics/campaigns/compare`）与组织单元纵向风险趋势（`/api/org-units/{id}/risk-trend`）。
- **四格式原生演练报告**：同一数据源原生生成 **PDF**、**独立自包含 HTML**（支持控制台沙箱 iframe 内联预览与交互筛选）、**Word（`.docx`，纯 Go 零依赖原生 OOXML）**与 **JSON**，内置高分矢量/PNG 图表、落地页链接/下载热点表、ATT&CK（含 `T1204.002`）映射与处置建议，**所有报告格式严格隐藏明文口令字段**。
- **冷存储归档与可验证恢复**：
  - 已完成/已取消的演练可一键归档为服务器端与可下载的 ZIP 归档包，内含 `manifest.json`、完整 PDF 报告、逐表 CSV 与证据文件，并记录**逐文件 SHA-256 校验和**；
  - 归档校验通过后自动剪枝在线重表并执行 SQLite `VACUUM` 释放空间；归档后的历史数据不再参与在线人员风险画像重算；
  - 支持从服务端副本或重新上传 ZIP 恢复演练（解压内置单文件与总量上限防 ZIP 炸弹）；恢复后原有追踪链接继续保持已撤销状态，防止历史链接被意外激活。

---

### 9. SOC 实时作战指挥大屏：单屏态势指挥舱与抗噪声聚合

面向安全运营中心（SOC）演练大屏与会议室实时投影，PHISHGUARD 内置独立路由的 **1920×1080 单屏态势指挥舱（Live SOC War Room）**，在零滚动单视口内聚合全链路演练实况：

- **战术 HUD 单屏布局**：采用三翼标题栏、HUD 边角框与独立隔离的 1 秒战术时钟，将高频时钟重绘与主面板解耦；顶部五列核心 KPI 横条直显投递进度、打开率、点击/扫码率、凭据提交率与载荷回连中招数。
- **全景战术可视化矩阵**：
  - **轨道式综合暴露风险反应堆（Orbital Threat Reactor）**：综合计算 0–100 风险评分、风险态势等级与中位响应 / 中位失陷时长；
  - **六阶段杀伤链漏斗（6-Stage Kill-Chain Conduit）**：以 GPU 合成导流条串联「已投递 → 打开邮件 → 点击/扫码 → 下载文件 → 提交凭据 → 载荷执行」与逐段转化率；
  - **单调样条实时态势脉冲图（Monotone Spline Pulse Waveform）**：零依赖 SVG 平滑呈现打开、点击、提交三条近时脉冲曲线；
  - **部门暴露风险榜 & GeoIP / 终端画像**：实时展示 Top 部门点击/提交占比、离线 `ip2region` 地域热点与操作系统/客户端环形分布；
  - **实时战况动态（Live Masked Threat Feed）**：支持按全部/提交/点击/打开过滤，默认启用投影脱敏掩码邮箱与 IP，新凭据提交触发入场高亮与可选 Web Audio 双音提示；
  - **底部波次与防噪护盾条（Wave & Shield Dock）**：实时汇总投递中/待发/已完成波次、下一波次时间以及扫描过滤、重复拦截与黑名单计数。
- **120fps GPU 合成、快捷键与 SSE 实时驱动**：全屏动效严格走 GPU 合成通道（`scaleX` 进度条、零重渲染 DOM ref `AnimatedNumber`、批量 Canvas 粒子绘制、切后台自动暂停 rAF/定时器/SSE）；支持 `F`（全屏）、`P`（隐私脱敏开关，默认开启防投影泄密）、`M`（音效开关）、`Space`（动态效果暂停/恢复）、`R`（立即刷新）；由主题级 SSE 推送驱动增量刷新（断线自动降级轮询），消除双路重复轮询开销。
- **抗心跳洪水（Heartbeat-Flood-Immune）后端聚合**：`GET /api/campaigns/{id}/war-room` 按 9 类高信号事件（`email_sent` / `email_opened` / `link_clicked` / `qr_scanned` / `page_link_clicked` / `file_downloaded` / `form_submitted` / `flow_completed` / `payload_executed`）分阶段独立查询聚合，彻底避免高频 `page_heartbeat` / `input_*` 微交互冲掉核心转化信号，并在首次提交等指标中剔除疑似扫描器流量；热并发通过 `singleflight` 读缓存直接命中。

---

## 性能架构与内存治理

为支撑万级受众分批演练、高并发受害者落地访问与 120fps 实时作战大屏刷新，PHISHGUARD 在保持**单文件纯 Go 二进制与零外部依赖**的前提下，对全栈五个核心层面实施了系统性性能与内存治理：

- **SQLite 存储、事务语句缓存与低 RSS 预算**：WAL 读写连接分离（Reader 上限 `max(4, min(8, NumCPU))`、5 分钟空闲回收、Writer 16 MiB / Reader 6 MiB 页缓存，稳态页缓存 RSS 压低至 **~40–64 MiB**）；全局 512 条预编译语句缓存叠加**事务级 `txState` 语句缓存**（异步批写入同 SQL 每批只编译一次）；运行时增量索引与 7 项热路径组合索引；单遍 CTE 漏斗聚合与 8 ms 微批异步写入。
- **零整库堆加载的 GeoIP、字体与软内存护栏**：`ip2region` 离线库采用 **512 KiB VectorIndex + `file.ReadAt`**（64 KiB 池化段缓冲，彻底消除约 118 MiB 整库堆占用并支持 Windows 安全热替换/删除）；PDF 报告字体改用 `sfnt.ParseReaderAt` 流式读取；EXE 基座缓存设 `48 MiB` LRU 字节硬顶；服务端默认启用 `debug.SetMemoryLimit(512 MiB)`（遵循 `GOMEMLIMIT`，支持 `FISHTOOL_MEM_LIMIT` 覆盖）。
- **演练平面与受害者热路径**：分片低争用 Guard 限流器、预编译无锁 Flow 表达式与会话/密码字段缓存、零拷贝 ASCII 脚本注入与池化 Gzip-4 落地页响应、静态资源先判 ETag 再读盘、SiteHost 虚拟主机分发以及 Aho-Corasick DFA 扫描器特征匹配。
- **管理 API、流式导出、SSE 与零堆拷贝预压缩 SPA**：War Room / Dashboard 启用带事件失效的 `singleflight` 读缓存；构建期并发预生成 `.br`（q11）与 `.gz`（l9），服务端直接从 `embed.FS` `.rodata` 池化流式直出（优先 `br > gzip > raw`，额外 Go 堆占用 **0 MiB**）；大表 CSV 导出改为 O(1) 内存按页流式写出；全局搜索 6 路并发查询；按主题索引并预装帧的 SSE 广播器。
- **前端 120fps GPU 合成、流畅交互与极简首屏**：基于 Vite 8（Rolldown）分包合并与按需懒加载，登录首屏剥离 Radix / `cmdk` / 图标包等重型依赖，**首屏仅预加载 8 个文件（135.8 KB Brotli / 157.5 KB Gzip）**，总内嵌传输体积降至 **917.2 KB Brotli**（141 文件，较 Gzip 基线 **-22.4%**）；作战大屏全量采用 GPU 合成与零重渲染 `AnimatedNumber`，切后台自动暂停 rAF/定时器/SSE；自研 `useVirtualWindow` 覆盖大表格、组织树、名单 Diff 与实时战况流。

| 层面 | 核心优化与实测指标 | 关键特征 / 对比改善 |
| :--- | :--- | :--- |
| **SQLite 存储与内存** | Reader 池 `4–8` + 页缓存 `16/6 MiB` + 事务级 `stmtCache` | 稳态页缓存 RSS 由 ~288–544 MiB 降至 **~40–64 MiB**；`GetPersonRiskProfile` **0.527 ms (56×)**、`GetCampaignFunnel` **2.93 ms (8.6×)** |
| **GeoIP / 字体 / 进程内存** | GeoIP 512 KiB VectorIndex `ReadAt` · 字体 `ReaderAt` · `GOMEMLIMIT=512MiB` | 消除 ~118 MiB GeoIP + ~45 MiB 字体常驻堆；EXE 基座缓存 48 MiB 硬顶 |
| **API & SSE & 搜索** | `WarRoomCold` **3.57 ms** / 缓存命中 **39.6 ns** · `BrokerFanOut128` **5.38 µs** | 6 路并发全局搜索；O(1) 内存分页流式 CSV 导出 |
| **内嵌前端资产** | 构建期预压 135 对 `.br`/`.gz`，`.rodata` 池化流式直出 | 总传输 **917.2 KB Brotli**（**-22.4%**）；服务端额外堆副本 **4.73 MiB → 0 MiB** |
| **受害者热路径** | `GuardAllow` **20.5 ns** · `VhostDispatch` **48.7 ns** · `PixelOpen` **201 ns** | 8 ms 微批异步写库 + ETag 前置短路 + 落地页池化 Gzip-4 |
| **报告与 EXE 构建** | `RenderPDF` **3.95 ms (24×)** · `RenderDOCX` **26.3 ms (30×)** · EXE 补丁 **45.3 µs** | 并发冷启 `singleflight` 去重；动态 PDF/DOCX/ICS 附件逐目标毫秒级生成 |
| **前端打包与首屏** | 首屏预加载 **8 文件 / 135.8 KB Brotli（157.5 KB Gzip）** | 首屏零 `radix-*` / `cmdk` / `DataTable` / `CodeMirror` / `xyflow`；生产构建 **~1.2 s** |
| **前端 120fps 渲染** | 作战大屏全 GPU 合成 + 零 `setState` 数字滚动 + 后台休眠 | `DataTable` 全站 `React.memo` 生效；编辑器防抖 + 2 MiB 撤销栈预算 + 双指纹草稿 |

---

## 安全基线与工程取舍

| 维度 | 实现与取舍 |
| :--- | :--- |
| **管理面防护与合规声明** | 随机管理路径（`/manage-<random>`）、单管理员凭据（首次启动横幅仅打印一次）、登录强制授权勾选与内置双语《免责声明与使用条款》《数据与隐私说明》《AGPL-3.0 开源许可》弹窗（登录页/侧栏/系统设置随时可查）、IP + 账号双档登录限流、CSP（内联脚本哈希白名单）、`X-Frame-Options`、原生 TLS（自动启用 `Secure` Cookie 与 HSTS） |
| **出站安全（`safeweb`）** | Webhook / 反向代理 / 告警通知共享同一出站校验：拨号时重解析 DNS 并直连目标 IP，阻断 DNS Rebinding 与环回、私网、`0.0.0.0/8`、CGNAT/云元数据 `100.64.0.0/10`、`240.0.0.0/4`、NAT64 及 IPv4-mapped IPv6 等非公网地址（LLM 端点与载荷构建连通探测默认允许本地/内网地址以适配靶场演练，均可在系统设置中一键切回仅公网） |
| **凭据与主密钥** | SMTP 密码、LLM Key、DKIM 私钥、Webhook 签名密钥与 Cloudflare 固定隧道 Token 均经本地 `master.key`（AES-256-GCM）加密落库；提供离线 `fishtool rotate-master-key` 命令原子轮换主密钥并全量验签 |
| **反代信任边界** | 默认不信任任何转发头，仅在通过 `-trusted-proxies` 或系统设置显式声明可信代理网段后采信 `X-Forwarded-For` |
| **时间与时区模型** | 底层所有时间戳与调度 `run_at` 统一为 **UTC 毫秒整数**（免疫夏令时与跨时区比较偏差）；前端展示、排程选择器、发送池 `daily_cap` 跨日归零、日历分桶、报告与导出文件名默认统一为 **UTC+8（`Asia/Shanghai`）**（可在 `data/config.toml` 配置 `timezone`） |
| **数据库增量迁移与印章校验** | 基于 `schema.sql` 权威基线 + `schema_migrations` 版本化增量迁移（v1 → v11）+ `schema_stamp` 完整性校验；支持从 `v2.12.0+` 备份后自动原地平滑升级，并由 `TestBaselineSchemaMatchesFullMigrationPath` 守卫结构严格一致 |
| **隐私脱敏、数据留存与四通道告警** | 新建演练默认关闭密码不落盘与自动清理（`redact_passwords=0`、`auto_cleanup=false`），可按合规需求显式开启服务端密码脱敏不落盘；后台默认仅执行无损 `PRAGMA optimize` / `incremental_vacuum` 与过期登录会话清理，绝不静默删业务数据；支持站内通知与 **飞书 / 企业微信 / 钉钉 / 通用 Webhook** 四通道推送、在线快照下载与全量 CSV 公式注入转义 |

---

## 命令行参数、反向代理与运维维护

### 命令行入口

```text
fishtool [-addr 0.0.0.0:8080] [-data-dir data] [-db-path ""] [-dev]
         [-log-level info] [-trusted-proxies ""] [-tls-cert ""] [-tls-key ""] [-version]
fishtool version
fishtool rotate-master-key --data-dir <数据目录>
```

| 参数 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `-addr` | `0.0.0.0:8080` | 管理面监听地址 |
| `-data-dir` | `data` | 运行时数据目录（含库、主密钥、附件、证据、归档、证书与按日滚动日志） |
| `-db-path` | `<data-dir>/fishtool.db` | 指定 SQLite 文件路径 |
| `-dev` | `false` | 开发模式（不托管内嵌前端） |
| `-log-level` | `info` | 日志级别：`debug` / `info` / `warn` / `error` |
| `-trusted-proxies` | 空 | 可信反向代理 IP/CIDR 列表（亦可在系统设置热更新，优先于启动参数） |
| `-tls-cert` / `-tls-key` | 空 | 管理面原生 TLS 证书与私钥（须成对提供） |
| `-version` / `version` | `false` | 输出版本号、Commit、构建时间与平台信息后退出 |
| `FISHTOOL_MEM_LIMIT`（环境变量） | `512MiB` | Go 运行时软内存上限（遵循 `GOMEMLIMIT`，支持 `512MiB` / `1GiB` / `off`） |

### Nginx 反向代理参考

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Host $host;
}
```

### 管理员密码维护与备份升级

- **在线修改密码**：管理员登录后在侧栏底部点击「修改登录密码」（`POST /api/auth/change-password`），修改后自动签发新会话并吊销其他浏览器会话；MCP 不暴露改密能力。
- **服务器离线/应急改密**：使用无外部依赖的 Python 3 脚本（默认要求停服并自动备份数据库）：
  ```bash
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --confirm-stopped
  # 如需在线模式改密（旧会话缓存存在至多 30 秒窗口）：
  python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --online
  ```
- **备份与升级**：数据目录 `data/` 包含 `fishtool.db`、`master.key`、`config.toml`、`attachments/`、`evidence/`、`archives/`、`site_assets/`、`certs/`、`geoip/` 与 `tools/`。在线快照通过控制台「系统设置 → 运行概览」（`POST /api/settings/db/backup`）安全导出；支持从 `v2.12.0+` 自动执行版本化增量迁移（v1 → v11），升级前建议先整目录备份，详见 [docs/backup-restore.md](docs/backup-restore.md)。

---

## 技术栈、目录结构与测试

| 层 | 核心技术 |
| :--- | :--- |
| **后端** | Go 1.25 · 标准库 `net/http` · 纯 Go SQLite（`modernc.org/sqlite`） |
| **前端（`frontend`）** | React 19 · TypeScript 6 · Vite 8（Rolldown） · Tailwind CSS 4 · TanStack Query / Table · Radix UI · React Router 7 · React Flow · CodeMirror 6 · 零依赖 SVG 图表 |
| **交付与版本管理** | 前端 `go:embed` 单二进制 · 多阶段 Dockerfile · 根目录 `VERSION` 单一真源（`deploy/scripts/sync-version.mjs`） |

```text
├── VERSION                    # 全仓版本号唯一真源
├── LICENSE                    # GNU AGPL-3.0 开源协议
├── SECURITY.md                # 安全漏洞反馈与合法授权边界
├── backend/
│   ├── cmd/fishtool/          # 服务入口（含 version / rotate-master-key）
│   ├── cmd/genapitypes/       # Go wire 类型 → TypeScript 契约生成器
│   ├── internal/
│   │   ├── api/               # 管理路由、中间件、DTO 与资源 handler
│   │   ├── mcp/               # 内置 MCP：JSON-RPC + 19 组 / 245 工具（含 compact 发现、Resources/Prompts）
│   │   ├── service/           # campaign / mailer / sitehost / flow / docgen / beacon /
│   │   │                      #   exebuild / exetools / notification / events / llm
│   │   ├── store/             # SQLite 存储层（WAL 读池 + 事务 stmtCache + 增量迁移 v1–v11）
│   │   ├── domain/            # 领域模型与状态不变量
│   │   ├── redact/ csvutil/   # 服务端敏感字段脱敏与 CSV 公式注入转义
│   │   ├── frontend/          # go:embed 预压缩（.br/.gz）前端零堆直出目录
│   │   └── config/ crypto/ auth/ geoip/ report/ version/
│   └── pkg/                   # i18n、validator、safeweb、apperr、qrcode…
├── frontend/src/              # 嵌入式管理控制台（模块、设计系统、API 契约、i18n）
├── skills/                    # 面向 AI 客户端的 Agent Skills（phishguard-mcp-ops）
├── deploy/                    # Dockerfile、compose、构建/测试/版本同步/改密脚本
├── docs/                      # 运维、调度、MCP、API 与架构文档
└── dist/                      # 本地构建与分发目录（gitignore）
```

### 运行测试

```bash
# 后端全量测试（含版本一致、路由表、契约新鲜度、调度/抗噪/沙箱/归档单测）
cd backend && go test ./...

# 前端全套守卫（类型检查 + ESLint + 死导出检测 + Vitest + 构建）
cd frontend && npm run typecheck && npm run lint && npm run check:dead-exports && npm test && npm run build

# 一键脚本（Bash / PowerShell）
bash deploy/scripts/test.sh && bash deploy/scripts/test-frontend.sh
# Windows PowerShell：.\deploy\scripts\test.ps1 与 .\deploy\scripts\test-frontend.ps1
```

---

## 文档索引

| 文档 | 内容 |
| :--- | :--- |
| [docs/README.md](docs/README.md) | 文档总入口与外部大模型阅读顺序 |
| [docs/scheduling.md](docs/scheduling.md) | 发送与调度语义（波次、防重复锁、暂停恢复、重排隔离、崩溃自愈） |
| [docs/mcp.md](docs/mcp.md) | MCP 端点、令牌权限、调用统计、工具组（19 组 / 245 工具）与错误契约 |
| [docs/agent-setup.md](docs/agent-setup.md) | 外部 AI 从零配置实例的可执行剧本 |
| [skills/phishguard-mcp-ops/SKILL.md](skills/phishguard-mcp-ops/SKILL.md) | 面向 AI 代理的标准化操作 Skill（7 步 SOP 与模板/站点/SMTP/MCP 防呆契约） |
| [docs/api-contract.md](docs/api-contract.md) | HTTP API 约定（RFC 9457 错误信封、幂等键、乐观锁并发） |
| [docs/backup-restore.md](docs/backup-restore.md) | 备份、恢复、迁移与冷存储归档包规范 |
| [docs/architecture-i18n-and-time.md](docs/architecture-i18n-and-time.md) | 架构约定、双语 i18n、默认 UTC+8 时间模型与契约生成 |
| [docs/custom-cpp-template.md](docs/custom-cpp-template.md) | 自定义 C++ 载荷模板编写规范 |
| [docs/postprocess-step-guide.md](docs/postprocess-step-guide.md) | EXE 后处理步骤扩展指南 |
| [CHANGELOG.md](CHANGELOG.md) | 版本变更记录 |
| [SECURITY.md](SECURITY.md) | 安全策略、漏洞反馈与部署安全基线 |

---

## 合规与免责声明 / Compliance & Disclaimer

本项目（PHISHGUARD / fishtool）为双用途安全评估工具，定位与 GoPhish 等企业安全意识演练平台一致，**仅用于经明确书面授权的**企业安全意识培训、内部钓鱼演练、红队评估及安全研究。

使用本软件前，使用者必须确认并遵守以下条款：

- **书面授权前提**：仅对已获得目标组织**明确书面授权**的系统、域名与人员范围开展演练；
- **法律法规遵守**：严格遵守所在国家与地区的网络安全、数据保护、个人信息与反电信诈骗相关法律法规；
- **内部审批与最小影响**：演练前完成必要的内部合规审批（如安全、法务、HR 部门），妥善保管演练数据，严禁用于任何未授权攻击、凭据窃取或恶意传播；
- **风险自担**：本软件按“现状（AS IS）”提供，不附带任何明示或暗示的担保。因未授权使用、违规部署或滥用本软件引发的一切法律责任与直接/间接损失，均由使用者自行承担，项目作者与贡献者不承担任何责任。

> **English Notice**: PHISHGUARD (fishtool) is a dual-use security awareness and phishing simulation platform intended **solely for authorized** enterprise security training, internal drills, and penetration testing with explicit prior written authorization. Users are solely responsible for complying with all applicable laws, regulations, and organizational policies. The software is provided "AS IS" without warranty of any kind; the authors and contributors assume no liability for any unauthorized use, misuse, or resulting damages.

安全漏洞反馈请参见 [SECURITY.md](SECURITY.md)。

---

## 许可证 / License

Copyright © 2026 `meeee11`.

本项目采用 **[GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)** 协议开源。

- 你可以自由使用、学习、修改与分发本软件；
- 若你分发修改后的版本，或通过网络将修改后的版本作为在线服务（SaaS）向他人提供访问，须按 AGPL-3.0 协议以相同许可公开相应源代码并保留版权与许可声明；
- 完整条款详见根目录 [LICENSE](LICENSE) 文件。
