# PHISHGUARD 构建管线、通信协议与遥测体系 v4 架构升级方案

> **文档状态**：规格修订版（v4.1 — 已补齐全部阻塞级契约与边界语义，可直接作为实施蓝图）  
> **适用范围**：载荷构建台、传输协议与密钥管理、服务端遥测与证据存储、配套前端交互、MCP 工具与 AI 辅助配置  
> **切换策略**：一次性迁移切换（不保留旧协议与旧 Schema 双轨兼容，存量数据通过带预检的迁移器一次性转换）

---

## 1. 背景与设计目标

对照当前仓库实现（`backend/internal/domain/agent`、`backend/internal/service/artifactbuild`、`backend/internal/service/beacon`、`backend/internal/peutil`），现行 v2 架构在继续演进时存在五类核心瓶颈：

1. **内层序列化 DSL 过度复杂**：`backend/internal/domain/agent/wire.go`（~695 行）与 `backend/internal/service/artifactbuild/codegen.go`（~707 行）在加密信封内部维护了 4 套报文格式与 `$field(...)` / `$records` 递归布局解析，维护成本高、边界易错。
2. **编译与配置强耦合导致缓存命中率低**：当前 `baseKey` 将业务策略、架构、回连端点、密钥、包装资产打包进同一个哈希，修改回连地址、轮换密钥或更换外观元数据都会触发完整重编译；同时打包阶段频繁写入临时磁盘文件。
3. **领域边界重叠与版本治理缺口**：`Arch` 在配置与配方中重复定义，外观配置与业务策略耦合，且缺少统一的不可变修订（Revision）历史、Diff 与回滚能力。
4. **协议与状态机细节不完整**：`ConnNonce` 未参与密钥派生与认证关联数据（AAD）；客户端依赖手写大整数运算而非系统标准密码库；服务端对限流、重放、瞬时错误与已吊销凭证统一返回 `410 Gone`，且序号占号与业务入库不在同一事务中。
5. **遥测与证据缺少内容寻址与服务端分页**：证据文件与数据库记录缺少原子一致性与配额淘汰机制，前端查询仍存在固定小分页拉取问题。

### 核心设计原则

1. **数据与引擎分离**：用固定通用运行时 + 确定性结构化中间表示（Program IR）替代按配置逐份生成动态源码。
2. **不可变修订 + 显式引用**：所有声明式配置共享同一套不可变 Revision 模型；`BuildRecipe` 显式钉住引用或声明 `latest`，并在构建快照中固化实际解析版本。
3. **默认极简 + 完整可定制**：提供带版本号的内置默认传输预设（90% 演练零配置开箱即用），同时完整支持自定义 `TransportProfile` 的不可变版本化、Diff 与回滚。
4. **内容寻址缓存（CAS）+ 全内存实例化**：缓存键完全由输入内容 SHA-256 决定，严格分离编译层（L0）、可执行包装层（L1）与逐目标实例化层（L2）。
5. **契约先行、跨语言可验证**：协议信封、编解码器、ConfigBlock、Program IR、条件求值语义全部提供精确规格与共享确定性测试向量，前后端与 AI 共享同一份 JSON Schema。

---

## 2. 总体架构与后端包边界

### 2.1 系统分层架构

```mermaid
flowchart TB
  subgraph Config["声明式配置层（统一不可变 Revision 治理）"]
    BP["BehaviorProfile\n行为与采集策略"]
    TP["TransportProfile\n内置预设(@v1) + 自定义版本"]
    PP["PackagingProfile\n目录树 / 归档 / 外观元数据"]
    BR["BuildRecipe\n唯一 Arch + 显式 Refs + 端点绑定"]
    BP --> BR
    TP --> BR
    PP --> BR
  end

  subgraph Pipeline["内容寻址构建管线（全内存 + 磁盘 CAS）"]
    ORCH["BuildOrchestrator\n解析 → Schema校验 → 编译IR"]
    L0["L0 RuntimeBase CAS\nruntime_ver + arch + toolchain"]
    L1["L1 PackagedBase CAS\nL0_sha256 + l1_metadata_hash (禁签)"]
    L2["L2 逐目标实例化\nConfigBlock注入 → 签名 → Checksum → 交付打包"]
    ORCH --> L0 --> L1 --> L2
  end

  subgraph Issuance["签发与审计"]
    ISS["IssuedRecord + BuildRecord\n完整快照 / 各阶段耗时 / 缓存命中层级"]
    ART["ArtifactStore (SHA-256 CAS)"]
    L2 --> ISS
    L2 --> ART
  end

  subgraph Telemetry["服务端遥测与证据接入"]
    LST["HTTP Listener\n体长上限(413) → Content-Type/锁定选 Codec"]
    CODEC["TransportCodec.Decode"]
    ENV["Envelope v4 Open\nECDH-P256 + HKDF + AES-256-GCM"]
    TX["单事务原子提交\n策略核验 + 序号窗口 + Run/Obs/EvidenceLinks"]
    HR["HostResolver\n服务端身份归并"]
    EVD["Evidence CAS\n先落Blob → 事务写Link → 配额/GC"]
    LST --> CODEC --> ENV --> TX
    TX --> HR
    TX --> EVD
  end

  BR --> ORCH
```

### 2.2 后端包结构（4 个核心业务包 + 独立底层 `peutil`）

将旧的 `domain/agent`、`service/artifactbuild`、`service/beacon` 整合重构为 4 个高内聚业务包；`backend/internal/peutil` **保持为独立公共底层包**（现有 PE 检查/工具接口继续复用），新增纯内存 `[]byte` API 并保留薄文件路径包装适配器：

```text
backend/internal/
  peutil/                公共底层 PE 读写/资源/校验和包（升级为纯内存 API + 路径适配包装）
  payload/
    model/               纯领域模型、唯一能力注册表 (Catalog)、Draft 2020-12 JSON Schema 导出与校验
    proto/               Envelope v4、逻辑帧、TransportCodec、ECDH Keyring、
                         testdata/vectors_v4.json & testdata/program_vectors_v4.json
    build/               职责分文件隔离：
                         - ir.go           Program IR 确定性 TLV 编码与 ConfigBlock 封包
                         - runtime.go      go:embed 通用运行时源码与 toolchain 指纹
                         - cache.go        L0 / L1 磁盘 CAS + 内存 LRU + singleflight
                         - packaging.go    L1 元数据包装、L2 注入/签名/校验和、交付树打包
                         - orchestrator.go 构建编排、预检、缓存状态探测、阶段耗时审计
                         - issuance.go     凭证签发与 Artifact CAS
  telemetry/             Listener 网关与限流、HTTP 状态机与事务型序号窗口、
                         HostResolver 身份归并、Evidence CAS 与后台 GC、统一分页查询服务
```

### 2.3 持久层 9 个窄 Repository 接口拆分

保持 SQLite 单文件部署，将原巨型 `Store` 接口按聚合拆分为 **9 个窄接口**，服务层仅声明所需窄接口依赖：

| # | Repository 接口 | 负责聚合 |
| :-: | :--- | :--- |
| 1 | `RevisionRepo` | 统一不可变修订读写、列表、按版本查询、回滚基线 |
| 2 | `ProfileRepo` | `BehaviorProfile` / `TransportProfile` / `PackagingProfile` 主表与内置预设读取 |
| 3 | `RecipeRepo` | `BuildRecipe` CRUD 与乐观锁校验 |
| 4 | `BuildRepo` | `BuildRecord` 写入（含失败记录、命中层级与阶段耗时）、筛选分页 |
| 5 | `IssuedRepo` | `IssuedRecord` 签发、吊销、过期查询、按活动/密钥引用计数查询 |
| 6 | `KeyRepo` | 密钥环元数据、轮换状态与引用保护删除校验（私钥文件 0600 落盘） |
| 7 | `TelemetryRepo` | `Listener`、`PayloadRun`、`Observation`、事务型滑动序号窗口 |
| 8 | `HostRepo` | `Host`、`host_identities`、合并冲突日志与原子合并事务 |
| 9 | `EvidenceRepo` | `evidence_blobs`、`evidence_links`、引用计数原子增减与配额/TTL-LRU GC |

---

## 3. 领域模型 v4 与统一版本治理

### 3.1 四类声明式对象职责边界

```go
// 1) BehaviorProfile：纯业务逻辑，不含 Arch、包装外观、传输与端点
type BehaviorProfile struct {
    SchemaVersion int              `json:"schema_version"` // 4
    Modules       []ModuleInstance `json:"modules"`
    Actions       []ActionStep     `json:"actions"`        // When 使用结构化 ConditionNode AST
    Runtime       RuntimeOptions   `json:"runtime"`
}

// 结构化条件树（替代字符串表达式，Go 端 Schema 校验，运行时纯树遍历求值）
type ConditionNode struct {
    Op              string          `json:"op"`                         // and | or | not | eq | neq | contains | regex | exists
    LHS             *ValueRef       `json:"lhs,omitempty"`              // { "field": "id.domain" }
    RHS             any             `json:"rhs,omitempty"`              // string | int64 | bool | null
    CaseInsensitive bool            `json:"case_insensitive,omitempty"` // 仅用于 eq/neq/contains 字符串比较
    Nodes           []ConditionNode `json:"nodes,omitempty"`            // and/or (>=1 节点) | not (严格 1 节点)
}

// 2) TransportProfile：传输形态、编解码器与重试策略（同时支持内置预设与自定义版本化）
type TransportProfile struct {
    SchemaVersion int               `json:"schema_version"`      // 4
    Builtin       bool              `json:"builtin,omitempty"`   // true 表示系统只读内置预设
    Transport     string            `json:"transport"`           // https_post
    Method        string            `json:"method,omitempty"`    // POST | PUT（默认 POST）
    Path          string            `json:"path,omitempty"`      // 默认 /api/v1/telemetry
    Headers       map[string]string `json:"headers,omitempty"`
    UserAgent     string            `json:"user_agent,omitempty"`
    Codec         string            `json:"codec"`               // raw | json_b64 | form_b64
    Response      ResponsePolicy    `json:"response"`            // max_retries / base_backoff_ms / max_backoff_ms / jitter_pct
}

// 3) PackagingProfile：交付目录树、归档加密与外观元数据，不含采集逻辑与 Arch
type PackagingProfile struct {
    SchemaVersion int                   `json:"schema_version"` // 4
    Metadata      PackageMetadataConfig `json:"metadata"`       // 图标/资源/Manifest/版本信息 + 可选签名附件（L2 应用）
    Delivery      DeliveryProfileConfig `json:"delivery"`       // 交付节点树、压缩与密码策略
}

// 4) BuildRecipe：唯一组合器与唯一 Arch 定义处
type BuildRecipe struct {
    ID         string          `json:"id"`
    Revision   int             `json:"revision"`
    Name       string          `json:"name"`
    Arch       Arch            `json:"arch"`     // x64 | x86（全模型唯一 Arch 字段）
    Refs       RecipeRefs      `json:"refs"`
    Endpoint   EndpointBinding `json:"endpoint"` // listener_id + 可选 host/port 覆写
    OutputName string          `json:"output_name"`
}

type ResourceRef struct {
    ID       string `json:"id"`
    Revision int    `json:"revision,omitempty"` // pin=="pinned" 时必填；pin=="latest" 时由构建期动态解析
    Pin      string `json:"pin"`                // "pinned" | "latest"
}

type RecipeRefs struct {
    Behavior  ResourceRef  `json:"behavior"`
    Packaging ResourceRef  `json:"packaging"`
    Transport *ResourceRef `json:"transport,omitempty"` // 可选：nil 时自动解析默认内置预设 builtin-https-raw@v1
}
```

> **Catalog 与观测 Schema 对齐**：在 `payload/model` 的唯一能力注册表中，为 `identity` 采集模块补齐可选规范字段 `machine_id_hash`（SHA-256 归一化主机标识），并将观测记录 `schema_version` 升至 `4`，确保 `HostResolver` 所依赖的身份信号与采集器输出完全一致。

### 3.2 内置默认传输预设 + `TransportProfile` 版本化协同机制

- **带版本后缀的内置只读预设（消除未来升级冲突）**：在数据库迁移/初始化阶段一次性写入（而非每次启动 upsert），ID 显式带版本后缀，后续若需调整默认参数可发布 `@v2` 而不破坏 `@v1` 快照：
  - `builtin-https-raw@v1`（系统默认）：`POST /api/v1/telemetry` + `codec=raw` + 标准退避；
  - `builtin-https-json@v1`：`POST /api/v1/telemetry` + `codec=json_b64` + 标准退避；
  - `builtin-https-form@v1`：`POST /api/v1/telemetry` + `codec=form_b64` + 标准退避。
- **内置条目只读、可一键克隆**：禁止直接 `PUT` / `DELETE` 内置预设；提供一键克隆为自定义 `TransportProfile`，自定义条目享有完整不可变 Revision、Diff、Restore 与 Recipe 钉住能力。
- **Recipe 缺省回退**：创建 `BuildRecipe` 时若省略 `refs.transport`，服务端默认绑定 `{ id: "builtin-https-raw@v1", revision: 1, pin: "pinned" }`，开箱零负担。

### 3.3 统一 Revision 治理规范

- **不可变修订表**：`resource_revisions(kind, resource_id, revision, content_sha256, config_json, note, created_by, created_at)`。
- **并发与引用保护**：
  - 更新接口强制校验 `expected_revision`（兼容 `If-Match` / `ETag`），冲突返回 `409 Conflict`；
  - `PUT /api/builder/recipes/{id}` 严禁隐式改动未传入或保持 `pinned` 的引用版本；
  - `pin == "latest"` 在构建期解析最新 Revision，并将解析结果 `(id, revision, content_sha256)` 固化进 `BuildRecord` 与 `IssuedRecord` 快照。
- **统一 REST 接口**：
  - `GET /api/builder/{kind}/{id}/revisions`
  - `GET /api/builder/{kind}/{id}/revisions/{rev}`
  - `GET /api/builder/{kind}/{id}/diff?from={r1}&to={r2}`
  - `POST /api/builder/{kind}/{id}/restore`（基于历史修订追加一条新 Revision，并写入 `revision_restored` 审计日志）

---

## 4. 协议与传输层 v4 规格

### 4.1 四层解耦总览

| 层级 | 职责 | v4 契约 |
| :--- | :--- | :--- |
| **L1 逻辑消息** | 业务数据语义 | 固定 2 种帧：`MsgType=1` 规范事件 JSON `{schema_version:4, records:[{instance,type,fields}]}`；`MsgType=2` 二进制证据 TLV（`catLen(2)\|cat\|nameLen(2)\|name\|data`）。彻底删除 `body_format` 与 `Wire.Layout`。 |
| **L2 加密信封** | 机密性、完整性、密钥轮换 | 纯 **ECDH P-256** + `HKDF-SHA256` + `AES-256-GCM`，明确字节偏移与严格 AAD 边界。 |
| **L3 传输编码** | HTTP 请求自洽与反放大保护 | `TransportCodec`（`raw` / `json_b64` / `form_b64`）+ 请求体上限拦截（`413`）+ 解密后 `codec/method/path` 三重策略校验。 |
| **L4 响应状态机** | 事务级幂等与生命周期控制 | `204`（提交成功或窗口内重复幂等）、`410`（仅吊销或过期）、`429/503`（退避重试）、`400/403/413`（丢弃/拒绝）。 |

### 4.2 信封 v4 精确字节布局与密码参数

彻底消除图示歧义，定义精确字节偏移（所有多字节整数均为 **大端序 Big-Endian**，设 `K = key_id_len ∈ [1, 64]`、`P = plain_len ∈ [39, 12 MiB]`）：

| 字段 | 字节偏移 | 长度（字节） | 格式 / 取值 | 纳入 AAD |
| :--- | :--- | :--- | :--- | :-: |
| `magic` | `0` | `1` | 固定 `0x04` | 是 |
| `suite` | `1` | `1` | `0x01` = ECDH-P256 / HKDF-SHA256 / AES-256-GCM | 是 |
| `key_id_len` | `2` | `1` | `K`，范围 `1..64` | 是 |
| `key_id` | `3` | `K` | UTF-8 密钥 ID（默认 32 字符 hex = 128-bit 公钥哈希前缀） | 是 |
| `salt` | `3 + K` | `16` | 每帧 CSPRNG 随机 16 字节 | 是 |
| `eph_pub` | `19 + K` | `65` | 客户端临时 P-256 非压缩公钥点 `0x04 \|\| X(32) \|\| Y(32)` | 是 |
| `nonce` | `84 + K` | `12` | 每帧 CSPRNG 随机 12 字节 AES-GCM Nonce | 是 |
| `plain_len` | `96 + K` | `4` | `uint32 BE`，内层明文帧精确长度 `P` | 是 |
| **`ciphertext`** | `100 + K` | `P` | AES-256-GCM 密文 | **否** |
| **`tag`** | `100 + K + P` | `16` | AES-256-GCM 认证标签 | **否** |

- **精确 AAD 边界**：`header_bytes = raw[0 : 100+K]`（严格止于 `plain_len` 末尾，不包含 `ciphertext` 与 `tag`）。
- **纯 ECDH P-256 密钥派生**：
  - Go 侧使用标准库 `crypto/ecdh.P256()`；Windows 客户端使用标准平台 API `BCRYPT_ECDH_P256_ALGORITHM` + HMAC-SHA256（RFC 5869 HKDF）+ `BCRYPT_AES_ALGORITHM`（GCM 模式）。
  - `ikm = ECDH(eph_priv, server_pub)`（32 字节共享 X 坐标）；
  - `info = []byte("pg-env-v4") || header_bytes`（9 字节固定 ASCII 前缀拼接完整 `100+K` 字节头部）；
  - `session_key = HKDF-SHA256(ikm, salt=header.salt, info=info, len=32)`。
- **KeyID 与 KeyRepo 不变量**：
  - `key_id = hex.EncodeToString(sha256.Sum256(uncompressed_pub_65B)[:16])`（32 字节 ASCII hex，128-bit 抗碰撞强度）；
  - **删除保护不变量**：`KeyRepo.DeleteKey(key_id)` 若命中当前活跃密钥，或存在任意 `status='active'` 且未过期的 `issued_payloads_v4` 引用该 `key_id`，**必须拒绝并返回 `409 Conflict`**；轮换与删除均写入审计日志。
- **内层帧头**（39 字节固定大端序）：
  `version(1)=0x01 | payload_id(16) | session_id(8) | seq(8, uint64 >= 1) | msg_type(1) | flags(1) | body_len(4) | body`

### 4.3 `TransportCodec`、请求上限与三重校验

1. **前置体长限制（防内存放大）**：
   - 在解码前通过 `http.MaxBytesReader` 强制截断：`raw` 上限 **12 MiB**，`json_b64` / `form_b64` 上限 **16 MiB**（覆盖 Base64 约 4/3 膨胀）；超限直接返回 **`413 Payload Too Large`**。
2. **`Content-Type` 参数解析与固定载体格式**：
   - 使用 `mime.ParseMediaType(r.Header.Get("Content-Type"))` 提取主媒体类型（忽略 `; charset=utf-8` 等附加参数与大小写）。
   - `raw`：`application/octet-stream`，Body 即原始信封字节。
   - `json_b64`：`application/json`，固定 JSON 对象 `{"data":"<base64url>"}`，**无填充 `RawURLEncoding`（RFC 4648 §5）**，拒绝额外未知大字段。
   - `form_b64`：`application/x-www-form-urlencoded`，固定表单键 `data=<base64url>`（无填充 `RawURLEncoding`）。
3. **Listener `codec_mode` 字段**：
   - `Listener` 模型、数据库、REST API 与前端 UI 新增 `codec_mode` 字段，枚举 `auto | raw | json_b64 | form_b64`（迁移及新建默认 `auto`）。
   - 当 `codec_mode != "auto"` 时强制锁定单一解码器；为 `auto` 时按上述 `Content-Type` 映射分发。
4. **解密后策略三重校验**：
   - 解密拿到 `payload_id` 并加载 `IssuedRecord` 快照中的 `TransportProfile` 后，**必须校验**：
     - 实际使用的 `codec_id == snapshot.transport.codec`；
     - `strings.EqualFold(r.Method, snapshot.transport.method)`；
     - 规范化后的 `r.URL.Path == snapshot.transport.path`；
   - 任一不匹配返回 `400 Bad Request` 并记录拦截日志，防止降级或跨端点滥用。

### 4.4 事务型序号窗口与 HTTP 状态机

为彻底杜绝「先占号后处理失败导致重传静默丢数」和「先处理后占号导致并发重放重复入库」，规定如下**单事务原子提交协议**：

1. **证据 Blob 前置幂等落盘**：若 `msg_type == 2`，先将二进制内容流式写入临时文件、计算 SHA-256 并原子重命名至 Evidence CAS（若同哈希文件已存在则直接复用，天然幂等）。
2. **单 SQLite 事务（`BEGIN IMMEDIATE`）内原子执行**：
   - 加载或初始化 `payload_seq_windows(payload_id, session_id)`（初始 `max_seq = 0, bitmap = 0`）；
   - 按 64 位滑动窗口 `[max_seq - 63, max_seq]` 判定当前 `seq`：
     - `seq == 0`：非法 → 回滚，返回 **`400 Bad Request`**；
     - `seq > max_seq`：令 `delta = seq - max_seq`，若 `delta >= 64` 则 `bitmap = 1` 否则 `bitmap = (bitmap << delta) | 1`，更新 `max_seq = seq` → 继续执行业务入库；
     - `max_seq - 63 <= seq <= max_seq`：令 `bit = uint64(1) << (max_seq - seq)`：
       - 若 `bitmap & bit != 0`：**窗口内重复帧** → 不写业务表、直接结束事务并返回 **`204 No Content`**（幂等确认）；
       - 若 `bitmap & bit == 0`：**合法乱序到达帧** → 置位 `bitmap |= bit`，继续执行业务入库；
     - `seq < max_seq - 63`：**超界过旧重放** → 回滚、记 `drop_events`，返回 **`400 Bad Request`**（客户端按 4xx 丢弃，不误判为成功提交）。
   - 在**同一事务**内完成：`Upsert Run` → `HostResolver` 更新 `hosts` / `host_identities` → 写入 `observations` 或 `evidence_blobs(ref_count+1)` + `evidence_links` → 更新演练事件统计。
   - 事务提交成功 → 返回 **`204 No Content`**；若提交因锁争用/I/O 失败 → 窗口自动回滚，返回 **`503 Service Unavailable` + `Retry-After`**（客户端安全重试；已落盘的孤立 CAS Blob 由后台 GC 回收）。
3. **凭证生命周期状态码**：
   - `IssuedRecord.Status == "revoked"` 或已超过 `ExpiresAt` → 返回 **`410 Gone`**；
   - 命中 IP/凭证速率限制或并发槽满 → 返回 **`429 Too Many Requests` / `503` + `Retry-After`**；
   - 未知 `key_id` 或解封失败 → 返回 **`403` / `400`**。

---

## 5. `ConfigBlock`、Program IR 编码契约与构建管线

### 5.1 `ConfigBlock` 二进制契约

`ConfigBlock` 是 Go 构建器与通用运行时之间的唯一配置注入接口，写入独立资源块（固定名称 `AGENTCFG`），所有整数均为 **Big-Endian**：

| 字段 | 偏移 | 长度 | 说明 |
| :--- | :--- | :--- | :--- |
| `magic` | `0` | `4` | 固定 ASCII `"AGCF"` (`0x41 0x47 0x43 0x46`) |
| `version` | `4` | `2` | `uint16 BE`，固定 `4` |
| `flags` | `6` | `2` | `uint16 BE`，保留位（默认 `0`） |
| `payload_len` | `8` | `4` | `uint32 BE`，上限 `262144`（256 KiB） |
| `crc32` | `12` | `4` | `uint32 BE`，**CRC-32 IEEE (`0xEDB88320`)**，覆盖 `raw[16 : 16+payload_len]` |
| `payload_bytes` | `16` | `payload_len` | 确定性 TLV 编码的完整运行时配置（含端点、传输与 Program IR） |

### 5.2 Program IR 确定性 TLV 编码与 `ConditionNode` 求值语义

- **基础帧元**：每个 TLV 节点固定为 `tag(u8) | length(u32 BE) | value(length bytes)`；同一容器内按 Tag 升序排列以保证确定性编码；所有字符串必须为合法 UTF-8 且单字段长度 ≤ `16 KiB`；AST 嵌套深度 ≤ `16`。
- **顶层 Tag 分配**：
  - `0x01` `payload_id`（UTF-8，32 字节 hex）
  - `0x02` `target_label`（UTF-8，≤ 255 字节）
  - `0x03` `expires_at_unix_ms`（`int64 BE`，0 表示永不过期）
  - `0x10` `endpoint`（嵌套 TLV：`host` / `port(u16)` / `key_id` / `server_pub(65B)`）
  - `0x20` `transport`（嵌套 TLV：`method` / `path` / `codec_id(u8)` / `user_agent` / `headers` / `response_policy`）
  - `0x30` `runtime_options`（嵌套 TLV：超时等通用运行参数）
  - `0x40` `modules`（有序列表：每项含 `instance_id`、`module_type_id(u16)`、字段选择位图/键列表、规范化参数 TLV）
  - `0x50` `actions`（有序列表：每项含 `action_type_id(u8)`、`on_error(u8)`、参数 TLV、可选 `ConditionNode` TLV）
- **`ConditionNode` 精确求值语义**（Go 预演器与运行时严格一致）：
  - **缺失字段语义**：当 `lhs.field` 在当前采集上下文中不存在时求值为 `null`（不抛错）：`exists` 返回 `false`；`eq / contains / regex` 返回 `false`；`neq` 当且仅当 `rhs != null` 时返回 `true`。
  - **类型规则（禁止隐式模糊强转）**：`eq` / `neq` 仅在同类型间成立（`string` vs `string`、`int64` vs `int64`、`bool` vs `bool`），字符串比较默认区分大小写，开启 `case_insensitive=true` 时按 ASCII 小写折叠；`contains` 要求两端均为 `string`；`regex` 使用 RE2 兼容子集（不合法正则在 Schema 校验阶段直接拒绝，绝不进入 IR）。
  - **逻辑短路**：`and` 遇 `false` 短路，`or` 遇 `true` 短路，`not` 严格接收 1 个子节点。

### 5.3 跨语言测试向量矩阵

在 `backend/internal/payload/proto/testdata/` 下维护两套确定性测试向量，纳入 Go CI 与客户端测试双侧对拍：
1. `vectors_v4.json`：信封 v4（固定临时私钥/salt/nonce、AAD 篡改拒绝）、3 种 `TransportCodec` 往返、内层帧与 Artifact TLV、滑动序号窗口（正常/乱序/重复/超界）。
2. `program_vectors_v4.json`：典型 `BehaviorProfile + TransportProfile + Endpoint` 编译为 `ConfigBlock` 的精确字节与 CRC32-IEEE 校验值、以及 20+ 条 `ConditionNode` 边界求值真值表（缺失字段、类型不匹配、大小写折叠、嵌套 `and/or/not`、正则匹配）。

### 5.4 构建阶段顺序与 L0 / L1 / L2 精确缓存边界

**强制固定执行顺序**（解决签名与 `ConfigBlock` 注入冲突）：

```text
1. resolve(recipe, refs) → 2. validate_schema → 3. compile_config_block (IR + Transport + Endpoint)
   → 4. L0 RuntimeBase CAS (编译产物，纯通用运行时)
   → 5. L1 PackagedBase CAS (仅应用图标/资源/Manifest/版本信息，严禁包含签名！)
   → 6. L2 纯内存注入 AGENTCFG ConfigBlock
   → 7. L2 可选签名附加（若 PackagingProfile.Metadata 配置了签名资产）
   → 8. L2 RefreshChecksum（纯内存重算 PE 校验和）
   → 9. L2 交付树与归档打包（目录结构、ZIP 压缩与逐目标密码）
   → 10. 签发 IssuedRecord + ArtifactStore CAS + 写入 BuildRecord 审计
```

#### 缓存键精确定义与可复现约束

| 缓存层级 | 缓存键精确组成 | 明确排除项（变更绝不击穿该层） |
| :--- | :--- | :--- |
| **L0 RuntimeBase** | `sha256(runtime_version \| arch \| toolchain_fingerprint \| normalized_build_flags \| feature_set)` | 所有 Profile、Recipe、端点、密钥、包装资产 |
| **L1 PackagedBase** | `sha256(L0_sha256 \| l1_metadata_hash)`，其中 `l1_metadata_hash` **仅包含**：`icon_asset_sha256`、`resources_asset_sha256`、`strip_manifest`、`version_info` | **排除**：签名附件、`Delivery` 交付树、ZIP 压缩与密码、`BehaviorProfile`、`TransportProfile`、`Endpoint`、`KeyID` |
| **L2 逐目标成品** | 不缓存 | — |

- **`toolchain_fingerprint` 与可复现构建**：指纹定义为 `sha256(compiler_version_output | target_triple | normalized_flags)`；L0 编译时统一传入路径归一化参数（如 `-ffile-prefix-map`）并固定归一化 COFF 时间戳，确保相同源码与工具链在同机/跨机均产生稳定可比对的 `L0_sha256`。
- **纯内存 `peutil`**：`peutil` 新增 `PatchResourcesBytes` / `InjectRCDATABytes` / `AddSignatureBytes` / `RefreshChecksum` 等纯内存接口，L1/L2 全程零临时文件 I/O。

---

## 6. 服务端遥测、身份归并、Evidence CAS 与一次性迁移

### 6.1 服务端 `HostResolver`

- 归并逻辑全量留在服务端并记录 `resolver_version`，升级策略无需重发构建。
- `host_identities(kind, value_hash, host_id, confidence, first_seen_at, last_seen_at)` 按优先级匹配：`machine_id_hash` > `hostname+username+domain+macs` > `payload_id` 兜底。
- 当相同 `machine_id_hash` 出现显著不同的 `hostname+macs`（如克隆镜像）时，写入 `host_merge_conflicts` 日志并降级走复合指纹匹配，避免误合并。
- 提供显式合并 API `POST /api/telemetry/hosts/{id}/merge`（单事务迁移 `runs / observations / evidence_links / host_identities` 并写入 `host_merged` 审计日志）。

### 6.2 内容寻址证据库（Evidence CAS）与配额 GC

```sql
CREATE TABLE evidence_blobs (
    sha256     TEXT PRIMARY KEY,
    size_bytes INTEGER NOT NULL,
    mime_type  TEXT NOT NULL DEFAULT 'application/octet-stream',
    rel_path   TEXT NOT NULL,
    ref_count  INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);

CREATE TABLE evidence_links (
    id          TEXT PRIMARY KEY,
    payload_id  TEXT NOT NULL,
    run_id      TEXT NOT NULL,
    host_id     TEXT NOT NULL,
    campaign_id TEXT NOT NULL DEFAULT '',
    category    TEXT NOT NULL,
    name        TEXT NOT NULL,
    blob_sha256 TEXT NOT NULL REFERENCES evidence_blobs(sha256),
    pinned      INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);
```

- **四级配额 + Pinned 上限**：
  - 单文件上限：`16 MiB`；
  - 单 `(payload_id, category)` 数量/体积上限；
  - 单 `campaign_id` 体积上限；
  - 全局证据池上限 + 默认保留 TTL（如 90 天）；
  - **`pinned` 独立上限**（如单活动最多 50 条或 512 MiB，全局上限可配置），防止恶意或误操作无限 Pin 耗尽磁盘。
- **级联删除与孤儿 Blob 清理**：删除 Campaign 或 Payload 时在事务内同步删除关联 `evidence_links` 并原子递减 `evidence_blobs.ref_count`；后台 GC 定期清理超配额/过期（`pinned=0`）链接，删除所有 `ref_count == 0` 的 DB 行与磁盘文件，并扫盘清除超过宽限期（如 1 小时）的无主临时/孤立 Blob。

### 6.3 统一服务端分页查询 API

替换前端现有的 `page=1&page_size=100` 拉全量模式：
- `GET /api/telemetry/hosts?page=&page_size=&campaign_id=&q=&sort=`
- `GET /api/telemetry/runs?page=&page_size=&campaign_id=&payload_id=&host_id=`
- `GET /api/telemetry/observations?page=&page_size=&campaign_id=&payload_id=&host_id=&module_type=`
- `GET /api/telemetry/evidence?page=&page_size=&campaign_id=&payload_id=&host_id=&category=&pinned=`

### 6.4 SQLite v4 一次性迁移与确定性映射规则

> **执行前提**：遵循项目不篡改历史 `schema.sql` 原则，通过独立增量迁移版本执行；启动前自动热备数据库至 `data/backups/pre-v4-<timestamp>.db`。

#### 预检（Dry-Run Preflight，零写入）
迁移开启事务前先扫描全量旧数据：
1. 校验所有旧 `agent_profiles.actions[].when` 能否解析为合法 `ConditionNode` AST。若存在任意无法解析的表达式，**默认中止迁移（零写入）**并输出精确清单 `(profile_id, action_index, raw_when)`；仅当显式传入 `--skip-invalid-when` 标志时记录迁移告警与审计日志并跳过该条 `when`。
2. 校验旧 `build_recipes` 引用的 `agent_profile_id` / `delivery_profile_id` 与磁盘证据文件存在性，输出预检报告。

#### 确定性转换规则表

| 存量对象 | 目标 v4 表 | 确定性映射与去重规则 |
| :--- | :--- | :--- |
| 内置传输种子 | `transport_profiles` | 写入 `builtin-https-raw@v1` / `builtin-https-json@v1` / `builtin-https-form@v1`（`builtin=1, revision=1`） |
| 旧 `agent_profiles`（行为） | `behavior_profiles` + `resource_revisions` | 保留原 `id` 与 `name`，提取 `modules / actions(AST) / runtime`，生成 `r1` |
| 旧 `agent_profiles.wire` | `transport_profiles` + `resource_revisions` | 将提取的 `method / path / headers / user_agent / codec` 规范化后计算 `wire_hash = sha256(...)`：若等价于内置预设则直接引用该内置预设；否则**跨全表按 `wire_hash` 去重**，生成确定性自定义 ID `tp-mig-<wire_hash[:12]>`（`r1`） |
| 旧 `agent_profiles.executable` × `delivery_profiles` | `packaging_profiles` + `resource_revisions` | 枚举旧 `build_recipes` 引用的所有 `(executable_metadata, delivery_profile_id)` 组合（以及未被任何 Recipe 引用的孤立 `delivery_profile` 配空元数据），按规范化组合哈希 `pkg_hash = sha256(metadata \| delivery)` **去重**并生成确定性 ID `pp-mig-<pkg_hash[:12]>`（`r1`）。同一 `delivery_profile` 被不同外观的多个 Agent 引用时，准确拆分出对应数量的 `PackagingProfile` 互不覆盖 |
| 旧 `build_recipes` | `build_recipes`（v4） | **严格保留原 `id`**（确保所有现有 `campaigns.build_recipe_id` 外键零断链），写入唯一 `Arch` 与显式 `refs`（钉住迁移生成的对应 `r1`） |
| 旧 `listeners` | `listeners` | 新增列 `codec_mode = 'auto'`，并将所有原 `status = 'running'` 的旧 Listener **统一置为 `stopped`**，防止旧协议端点静默继续运行 |
| 旧 `hosts` | `hosts` + `host_identities` | 按旧 `hosts` 的 `hostname / username / domain / macs / machine_hash` **回填 `host_identities` 索引表**，确保 v4 首次回连正确归并到历史主机而非拆成重复主机 |
| 旧 `evidence` | `evidence_blobs` + `evidence_links` | 读取磁盘文件计算 SHA-256 迁入 CAS；**通过 `evidence.payload_id JOIN issued_payloads.payload_id` 回填 `evidence_links.campaign_id`**，保障按演练活动筛选历史证据不丢失；磁盘缺失的孤儿记录记告警并跳过 |
| 旧 `issued_payloads` | `issued_payloads`（只读历史） | 将存量 `status='active'` 旧协议凭证统一置为 `expired`（保留历史观测与演练报表只读可查），并自动生成首对 v4 `ECDH P-256` 活跃密钥 |

---

## 7. 前端 Schema 驱动交互、契约同步与结构化 AI

### 7.1 JSON Schema 双端一致性约束

- **单一 Schema 源**：后端提供 `GET /api/builder/schemas/{behavior|transport|packaging|recipe}`（JSON Schema Draft 2020-12）与 `GET /api/builder/catalog`。
- **双端校验库对齐**：Go 侧统一采用支持 Draft 2020-12 的校验库（`santhosh-tekuri/jsonschema/v6`），前端采用 `ajv`（`Ajv2020`）；约束仅使用标准 Draft 2020-12 关键字与 RE2 兼容正则子集，禁止非标 `format` 方言。
- **Schema 黄金快照测试**：将生成的 4 份 Schema（含递归 `$defs.ConditionNode` 定义）纳入 Go 单元测试快照校验，防止无意破坏前端表单渲染与 AI 校验契约。

### 7.2 渐进式前端交互设计

1. **构建配方 3 步线性主流程**：
   - **第 1 步（架构与行为）**：选 `Arch` + 选/编辑 `BehaviorProfile`（可视化积木与 JSON 双视图，含 `ConditionNode` 可视化条件树）；
   - **第 2 步（包装与传输）**：选/编辑 `PackagingProfile`（可视化交付目录树）；传输栏默认展示「`内置默认：HTTPS Raw (@v1)`」，点击可展开切换其他内置预设、一键克隆或选择自定义 `TransportProfile` 版本；
   - **第 3 步（端点绑定与构建计划预览）**：绑定 Listener 与输出文件名，右侧展示**只读构建计划预览**——仅查询 L0/L1 缓存是否存在（**绝不触发实际构建**），并展示历史同构构建的 **p50 阶段耗时**、预计缓存命中层级与交付树预览。
2. **版本治理抽屉**：4 类对象均提供右上角 `rN · 版本历史` 抽屉（修订列表、只读查看、结构化 Diff、Restore）；Recipe 的 `pinned` 引用落后于最新版时行内提示「当前钉住 r1 · 最新 r3 [查看差异] [升级]」。
3. **遥测观测页**：主机、运行、观测、证据全量切换服务端分页与过滤；新增主机合并操作、证据 Pin 开关与配额占用条。

### 7.3 结构化 AI 草稿生成

- 新增 `POST /api/builder/ai/draft`，输入 `{ kind, prompt, current?, config_id?, model? }`：
  1. 服务端注入对应 `kind` 的 JSON Schema 与 `Catalog`；
  2. 对 LLM 输出运行同一套 Draft 2020-12 Schema + 语义校验器；失败时将精确错误路径回喂做 1 轮自动修复；
  3. 写入 `builder_ai_draft` 审计日志，返回 `{ draft, validation_warnings, repaired, model }`。
- 前端沿用已在邮件模板与场景页验证成熟的 **可折叠 AI Studio + Staged Candidate 预览条（采纳替换 / 放弃候选）+ 撤销** 交互。

---

## 8. 三阶段演进计划、关联交付物与验收门禁

调整依赖顺序，将 `payload/model` 前置至阶段 1，确保每个阶段内部自洽、零依赖倒置，且在阶段 2 切换完成前旧接口与 UI 保持可用：

### 阶段 0：安全基线（实施前）
- 确认 `git status` 中上一轮「邮件模板 / 场景 / 站点指南与 AI 升级」所有测试与门禁全绿，提交至 Git 形成回滚基线；
- 备份现有演示库 `backend/data/fishtool.db` 作为迁移演练样本。

### 阶段 1：契约模型 + 协议 v4 + 构建内核（不破坏现有线上链路）
- **交付范围**：
  1. 新建 `backend/internal/payload/model`（4 类对象、内置预设定义、Catalog 含 `machine_id_hash`、Draft 2020-12 JSON Schema 导出与快照测试）；
  2. 新建 `backend/internal/payload/proto`（精确偏移 Envelope v4、纯 `ECDH P-256` Keyring + 引用删除保护、`TransportCodec` + 体长 `413` 限制、共享向量 `vectors_v4.json` & `program_vectors_v4.json`）；
  3. 升级 `backend/internal/peutil` 增加纯内存 `[]byte` API（保留路径适配）；
  4. 新建 `backend/internal/payload/build`（确定性 TLV Program IR、`ConfigBlock` CRC32-IEEE、通用运行时、L0/L1/L2 严格顺序与 `l1_metadata_hash`、`toolchain_fingerprint`、磁盘+内存 CAS）；
  5. 旧包此时保持不动，确保现有服务和前端测试持续全绿。
- **验收门禁**：
  - `vectors_v4.json` 与 `program_vectors_v4.json` 在 Go 与客户端双侧 100% 通过；
  - Windows E2E 回归通过（覆盖 L1 元数据 + L2 `ConfigBlock` 注入 + 签名 + `RefreshChecksum` 验签有效）；
  - 实测修改 `BehaviorProfile`、`TransportProfile`、`Endpoint`、`KeyID`、交付密码/目录树时，**均满足 `compile_ms == 0`**（分别命中 L1 或 L0 缓存）。

### 阶段 2：持久层拆分、一次性迁移、服务端遥测与旧包切换
- **交付范围**：
  1. 实现 9 个窄 Repository 接口与 SQLite v4 增量迁移 + 带预检的一次性数据转换器（含 `wire_hash` / `pkg_hash` 去重、`host_identities` 回填、`evidence_links.campaign_id` 回填、旧 Listener 停用）；
  2. 新建 `backend/internal/telemetry`（`Listener.codec_mode`、单事务滑动序号窗口与 `204/410/429/503/400/413` 状态机、`HostResolver` + 合并 API、Evidence CAS + 四级配额/Pin 上限 + 级联 GC、统一分页查询 API）；
  3. 切换 HTTP Handler、更新 `backend/internal/mcp/tools.go` 与 `backend/internal/mcp/resources_prompts.go`，补充全部审计日志事件；
  4. 删除已废弃的旧 `domain/agent`（含 `wire.go`）、旧 `service/artifactbuild`（含 4 套内层序列化生成）、旧 `service/beacon`。
- **验收门禁**：
  - 使用阶段 0 备份的真实演示库跑通 Dry-Run 预检与正式一次性迁移（0 外键断链、历史演练/主机/证据均可按活动查询）；
  - 并发重试/乱序/超界重放/事务失败回滚测试全绿（验证绝不静默丢数、绝不重复入库）；
  - 活跃凭证引用密钥删除返回 `409`；全量 `go test ./...` 通过。

### 阶段 3：前端 Schema 驱动构建台、版本抽屉、AI 草稿与文档同步
- **交付范围**：
  1. 同步更新 `frontend/src/api/builder.ts`、`frontend/src/api/endpoints.ts` 与生成类型；
  2. 重构载荷构建台为 3 步线性主流程 + 内置默认传输预设一键切换/克隆 + 侧滑 Revision/Diff/Restore 抽屉 + 构建计划与历史 p50 耗时/缓存状态预览；
  3. 遥测管理页全量切换服务端分页，补齐 Listener `codec_mode`、主机合并与 Evidence Pin/配额条；
  4. 上线 `POST /api/builder/ai/draft` 与 Staged Candidate 交互；
  5. 同步更新 `docs/agent-builder.md`、`docs/api-contract.md` 与 `docs/mcp.md`。
- **验收门禁**：
  - 前端 `npx tsc -b`、`npm run check:dead-exports`（0 死导出）、`npx eslint .`（0 错误 0 警告）、全量 `npx vitest run`（含 `i18n.test.ts`）与 `npm run build:embed` 全绿；
  - 后端 `go build` 与端到端联调通过。

---

## 9. 决策检查清单（开工前确认）

- [x] **切换策略**：接受一次性迁移切换，不保留旧协议与旧表双轨兼容。
- [x] **传输配置**：同时支持内置只读版本化默认预设（`@v1`，Recipe 可缺省即用）与自定义 `TransportProfile` 完整不可变版本治理。
- [x] **阻塞规格修订**：已补齐阶段依赖顺序、L1/L2 签名与缓存键边界、单事务序号窗口、信封精确偏移与纯 ECDH、Program IR / ConfigBlock / ConditionNode 契约、确定性迁移规则及 Codec 路由上限。
- [ ] **开工确认**：确认后立即执行阶段 0（验证当前改动全绿 → 提交 Git → 备份数据库），随后启动阶段 1 实现。
