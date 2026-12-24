# 声明式载荷构建、v4 加密回连协议与遥测

本文描述 PHISHGUARD v4 载荷构建架构。旧版 `domain/agent`、`service/artifactbuild`、`service/beacon` 及「按配置生成 C++ 源码 / 固定槽位补丁」已整体移除；构建行为由四类声明式资源描述，服务端使用固定通用运行时，配置以确定性 TLV 注入 `AGENTCFG` PE 资源。

## 1. 四类声明式资源与统一 Revision 治理

| 资源 | 职责 | 数据表 / 接口 |
| :--- | :--- | :--- |
| **BehaviorProfile** | 采集模块与字段、动作序列、结构化 `ConditionNode` 条件、运行时选项 | `behavior_profiles` · `/api/builder/behavior-profiles` |
| **TransportProfile** | HTTP 传输形态（method/path/headers/UA）、`raw/json_b64/form_b64` 编解码器、重试退避策略；含系统只读内置预设 | `transport_profiles` · `/api/builder/transport-profiles` |
| **PackagingProfile** | 交付目录树、容器/ZIP 加密、PE 外观元数据（图标/资源/Manifest/版本信息/签名附件） | `packaging_profiles` · `/api/builder/packaging-profiles` |
| **BuildRecipe** | 唯一 `Arch` 定义处、显式 `refs`（`pinned` 或 `latest`）、端点绑定、输出名 | `build_recipes` · `/api/builder/recipes` |

- **不可变修订**：所有四类对象每次保存都在 `resource_revisions` 生成不可变快照（`content_sha256`、`config_json`、`note`、`created_by`）。REST 提供：
  - `GET /api/builder/{behavior|transport|packaging|recipe}/{id}/revisions`
  - `GET /api/builder/{behavior|transport|packaging|recipe}/{id}/revisions/{rev}`
  - `GET /api/builder/{behavior|transport|packaging|recipe}/{id}/diff?from=r1&to=r2`
  - `POST /api/builder/{behavior|transport|packaging|recipe}/{id}/restore`
- **并发控制**：更新必须传 `expected_revision`（或带版本条件的请求），冲突返回 `409`。`PUT /api/builder/recipes/{id}` 不会隐式升级未传入或保持 `pinned` 的引用。
- **内置传输预设**（只读、不可 PUT/DELETE，可克隆为自定义配置）：`builtin-https-raw@v1`、`builtin-https-json@v1`、`builtin-https-form@v1`。Recipe 省略 `refs.transport` 时默认绑定 `builtin-https-raw@v1`（`revision=1, pin=pinned`）。
- **能力与 Schema**：`GET /api/builder/catalog` 返回模块、动作、运行时版本、编解码器、交付节点类型与内置传输；`GET /api/builder/schemas/{kind}` 返回 Draft 2020-12 JSON Schema（前端用 Ajv2020 校验，Go 侧使用 `santhosh-tekuri/jsonschema/v6` 校验，AI 草稿走同一套 Schema + 语义校验）。
- **结构化 AI 草稿**：`POST /api/builder/ai/draft` 输入 `{kind, prompt, current?, config_id?, model?}`，服务端注入对应 Schema 与 Catalog，对模型输出做 1 轮失败路径回喂修复，返回 `{draft, validation_warnings, repaired, model}`；只做候选预览，不自动保存，并写 `ai_draft` 审计日志。

### BehaviorProfile 结构

```json
{
  "schema_version": 4,
  "source_mode": "declarative",
  "modules": [
    { "id": "id", "type": "system.identity", "fields": ["hostname", "username", "machine_id_hash"] },
    { "id": "os", "type": "system.os", "fields": ["os_version", "os_major", "os_build"] }
  ],
  "actions": [
    { "type": "collect", "params": { "instances": ["id", "os"] }, "when": {
      "op": "eq", "lhs": { "field": "env.has_desktop" }, "rhs": true, "case_insensitive": false
    }},
    { "type": "send", "params": { "what": "events" }, "on_error": "abort" },
    { "type": "exit" }
  ],
  "runtime": { "execution_timeout_sec": 120 }
}
```

- **采集模块**：`system.identity`（含规范字段 `machine_id_hash`，即归一化主机标识的 SHA-256）、`system.os`、`system.network`、`process.list`、`screen.capture`、`env.get`、`fs.stat`、`registry.get`、`custom.fields`。
- **动作**：`wait`、`collect`、`send`、`open_file`、`show_message`、`open_url`、`cleanup`、`exit`；支持 `when` 条件与 `on_error`（`abort|continue`）。
- **ConditionNode 精确语义**（Go 参考求值器与 C++ 运行时一致，共享真值表向量）：
  - `op`：`and | or | not | eq | neq | contains | regex | gt | gte | lt | lte | exists`；
  - 缺失字段视为 `null`：`exists`、`eq`、`contains`、`regex` 返回 `false`；`neq` 当且仅当 `rhs != null` 返回 `true`；
  - `eq/neq` 仅比较同类型值（string/int64/bool），禁止隐式强转；`contains` 两端必须为 string；`regex` 仅接受 RE2 兼容子集，非法正则在 Schema/保存阶段拒绝；
  - `case_insensitive` 仅用于 `eq/neq/contains` 的 ASCII 小写折叠；`and/or` 短路，`not` 严格 1 个子节点；AST 深度 ≤ 16。
- 自定义源码逃生口：`source_mode: "custom"` + `custom_source`（仍复用 v4 固定封装与运行时头文件，`#include` 经安全白名单校验）。

### PackagingProfile 与交付

- 节点类型：`executable`（固定通用运行时编译产物）、`document`、`text`、`shortcut`（LNK）；支持 `filename`、`directory`、`name_transform`（含 `rlo` 反转后缀）、`asset_id`、`content`、`target`、`arguments`、`working_dir`、`description`。
- 容器：`container.type = none|zip`，`encryption = none|aes256`，`password_mode = none|fixed|per_target`；逐目标密码随构建响应/签发记录返回（`artifact_password`），可通过邮件模板变量 `{{AttachmentPassword}}`、`{{AttachmentName}}` 使用。
- 外观元数据：图标附件、资源附件、`strip_manifest`、版本信息、签名附件（仅在 L2 阶段附加，不进入 L1 缓存键）。
- 构建产物附带 `manifest_json`（入口、路径、SHA-256、密码策略摘要），通过 `X-Deliverable-Manifest-B64` 响应头返回。

## 2. 回连协议 v4

协议分为四层，加密算法与帧布局固定由服务端实现，用户只配置业务行为、传输外形与包装外观。

### 2.1 外层信封（`magic=0x04, suite=0x01`）

所有多字节整数为大端序，`K = key_id_len ∈ [1,64]`、`P = plain_len`：

```text
offset 0      : magic(1)=0x04
offset 1      : suite(1)=0x01 (ECDH P-256 / HKDF-SHA256 / AES-256-GCM)
offset 2      : key_id_len(1)=K
offset 3      : key_id(K)              (默认 32 字符 hex = sha256(pub65)[:16] hex)
offset 3+K    : salt(16)               (每帧随机)
offset 19+K   : eph_pub(65)            (客户端临时未压缩 P-256 点)
offset 84+K   : nonce(12)              (每帧随机 AES-GCM nonce)
offset 96+K   : plain_len(4, uint32 BE)
offset 100+K  : ciphertext(P)
offset 100+K+P: tag(16)
```

- **AAD**：`header = raw[0 : 100+K]`（严格止于 `plain_len` 末尾，不含 ciphertext/tag）。
- **密钥派生**：`ikm = ECDH(eph_priv, server_pub)`（32 字节 X 坐标）；`info = "pg-env-v4" || header`；`session_key = HKDF-SHA256(ikm, salt=header.salt, info=info, len=32)`。
- **密钥环**：`data/beacon_keys/` 存 ECDH P-256 私钥；`key_id` 为公钥哈希前缀。仍被活跃/未过期签发凭证引用的密钥或当前活跃密钥禁止删除（`409`）；轮换与删除写审计日志。
- **内层帧头**（39 字节 BE）：
  `version(1)=1 | payload_id(16 raw) | session(8) | seq(8, >=1) | msg_type(1) | flags(1) | body_len(4) | body`
  - `msg_type=1`：规范事件 JSON `{"schema_version":4,"records":[{"module","type","fields":{...}}]}`；
  - `msg_type=2`：证据二进制 TLV `catLen(2)|cat|nameLen(2)|name|data`。

### 2.2 TransportCodec 与请求约束

- `raw`：`application/octet-stream`，请求体上限 **12 MiB**；
- `json_b64`：`application/json`，固定 `{"data":"<base64url 无填充>"}`，请求体上限 **16 MiB**；
- `form_b64`：`application/x-www-form-urlencoded`，固定 `data=<base64url 无填充>`，请求体上限 **16 MiB**；
- 超限直接返回 **`413`**；Listener `codec_mode` 为 `auto|raw|json_b64|form_b64`，非 `auto` 时强制锁定并与 `Content-Type` 匹配。
- 解密拿到 `payload_id` 并加载签发快照后，强制校验：实际 codec、HTTP method、规范化 path 与快照的 `TransportProfile` 完全一致，任一不符返回 **`400`**。

### 2.3 事务型序号窗口与状态码

- 每个 `(payload_id, session_id)` 维护 `payload_seq_windows(max_seq, bitmap)`；`seq == 0` 拒绝，窗口为 `[max_seq-63, max_seq]` 的 64 帧滑动窗口：
  - 新序号/合法乱序帧：在 **同一 SQLite 事务** 内更新窗口并写入 Run/Host/Observation/EvidenceLink；提交成功返回 **`204`**；
  - 窗口内重复帧：不写业务表，返回 **`204`**（幂等确认）；
  - 超界过旧重放：回滚、写 `drop_events`（`kind=scanner_suspected`，`detail` 以 `telemetry_replay:` 开头），返回 **`400`**。
- 状态机：吊销/过期 **`410`**；未知 key/绑定失败 **`403`/`400`**；并发/暂态失败 **`503 + Retry-After`**；限流 **`429`**。
- 服务端校验内容写入 `payload_runs`、`payload_observations`、`hosts`、`host_identities`、`host_payload_links`、`evidence_blobs/links`。

## 3. ConfigBlock、Program IR 与内容寻址构建管线

### 3.1 `AGENTCFG` 资源（`AGCF`）

固定写入 PE 的 `RT_RCDATA` 资源 `AGENTCFG`（容量 256 KiB）：

| 偏移 | 长度 | 内容 |
|---|---|---|
| 0 | 4 | ASCII `"AGCF"` |
| 4 | 2 | `version=4` (u16 BE) |
| 6 | 2 | `flags` (u16 BE, 保留 0) |
| 8 | 4 | `payload_len` (u32 BE, 上限 262144) |
| 12 | 4 | `crc32` (u32 BE, CRC-32 IEEE，覆盖 `raw[16:16+payload_len]`) |
| 16 | N | 确定性 TLV 编码的配置（端点、传输、运行时选项、Program IR） |

TLV 基础帧：`tag(u8) | len(u32 BE) | value(len)`；容器内按 tag 升序，重复列表使用同 tag 的 item 帧按顺序排列。顶层 tag：`0x01 payload_id`、`0x02 target_label`、`0x03 expires_at_unix_ms(i64)`、`0x10 endpoint`、`0x20 transport`、`0x30 runtime_options`、`0x40 modules`、`0x50 actions`（含 `ConditionNode` TLV）。字符串须为合法 UTF-8 且 ≤ 16 KiB；参数与字面量使用规范化 JSON 字节作为 TLV value。测试向量位于 `backend/internal/payload/proto/testdata/vectors_v4.json` 与 `program_vectors_v4.json`（含精确 ConfigBlock 字节、CRC32 与 20+ 条 ConditionNode 真值表）。

### 3.2 通用运行时与固定阶段顺序

`agent_runtime.h` 是固定通用运行时：启动时读取并校验 `AGENTCFG`，解析 TLV Program IR 后按动作序列执行模块采集、条件求值、v4 封装与 `TransportCodec` 发送；不再为每份配置生成业务 C++ 代码。

固定构建顺序：

```text
resolve(recipe, refs) → validate_schema → compile_tlv_config_block
→ L0 RuntimeBase CAS（通用运行时编译）
→ L1 PackagedBase CAS（仅图标/资源/Manifest/版本信息，严禁签名）
→ L2 纯内存注入 AGENTCFG → 可选签名附件 → RefreshChecksum
→ L2 交付树与 ZIP/密码打包 → 签发 IssuedRecord + ArtifactStore CAS + BuildRecord
```

#### 缓存键边界

| 层级 | 键组成 | 明确排除 |
|---|---|---|
| L0 | `sha256(runtime_version \| arch \| toolchain_fingerprint \| normalized_flags \| feature_set)`；`toolchain_fingerprint = sha256(compiler --version \| target_triple \| normalized_flags)` | 所有 Profile/Recipe/端点/密钥/包装资产 |
| L1 | `sha256(L0_key \| l1_metadata_hash)`；`l1_metadata_hash` **仅包含** `icon_asset_sha256`、`resources_asset_sha256`、`strip_manifest`、`version_info` | 签名附件、交付树、ZIP/密码、Behavior/Transport/Endpoint/KeyID |
| L2 | 不缓存，逐目标在内存注入/签名/校验和/交付打包 | — |

- 单例缓存为内存 LRU（32 项 / 48 MiB）+ 磁盘 CAS（`data/builder_cache/`），同一键使用 singleflight；L1 命中时 `compile_ms == 0`。
- `/api/builder/check` 仅做只读计划预览：解析引用与校验、探测 L0/L1 缓存层级（`cache_tier`/`estimated_hit_tier`），返回历史同构构建的 `p50_stage_ms` 与 `p50_total_ms`，**绝不触发实际构建**。
- 构建产物：手动 `source=manual` 留存到 `data/payload_artifacts/<payload_id>`，可通过 `GET /api/builder/payloads/{payload_id}/artifact` 下载；构建记录 `build_records` 保存命中层级、阶段耗时、解析引用快照与失败原因。
- PE 工具：`POST /api/builder/pe/inspect` 与 `/pe/transform` 支持签名检查、移除/提取/附加签名、替换图标、复制资源、剥离 Manifest 等（全部为内存/临时文件隔离处理）。

## 4. 服务端遥测、身份归并与 Evidence CAS

- **HostResolver**：全量在服务端执行并携带 `resolver_version`。优先级：`machine_id_hash`（若采集器已输出）> `hostname+username+domain+sorted MACs` 复合指纹 > `payload_id` 兜底。相同 machine id 出现不同主机名/用户时记录 `host_merge_conflicts` 并降级走复合指纹，避免克隆镜像误合并。
- **主机合并**：`POST /api/telemetry/hosts/{id}/merge` 单事务迁移 runs/observations/evidence_links/host_identities 并写审计日志。
- **Evidence CAS**：文件按 SHA-256 原子落盘（`data/evidence/blobs/ab/cd/<sha>`），`evidence_blobs` 存引用计数，`evidence_links` 关联 payload/run/host/campaign/category/name/pinned。支持 Pin/Unpin、四级配额（单文件 16 MiB、单 payload+category、单 campaign、全局 + 90 天 TTL）及孤儿 Blob 清理；删除 Campaign/Payload 事务内递减 ref_count 并 GC 磁盘文件。
- **统一服务端分页**：
  - `GET /api/telemetry/hosts?page=&page_size=&campaign_id=&listener_id=&q=&activity=&sort=`
  - `GET /api/telemetry/runs?page=&page_size=&campaign_id=&payload_id=&host_id=`
  - `GET /api/telemetry/observations?page=&page_size=&campaign_id=&payload_id=&host_id=&module_type=`
  - `GET /api/telemetry/evidence?page=&page_size=&campaign_id=&payload_id=&host_id=&category=&pinned=`
  - 额外：`/telemetry/evidence/quota`、`POST /telemetry/evidence/{id}/pin`、`GET /telemetry/evidence/{id}/content`、`GET /telemetry/payloads/{payloadId}/evidence`、`POST /telemetry/hosts/{id}/merge`。

## 5. SQLite v4 一次性迁移

- 使用增量 migration 版本 4（`payload_v4_architecture`）；升级前自动热备数据库并执行零写入预检：校验旧 `agent_profiles.actions[].when` 均可解析为 `ConditionNode`、校验旧配方引用的 profile 存在。发现非法条件默认中止并列出 `(profile_id, action_index, raw_when)`；仅当显式设置 `FISHTOOL_SKIP_INVALID_WHEN=1` 时记录告警并跳过。
- 确定性转换：内置传输以 `@v1` ID 种子化；旧 `wire` 规范化后按 `wire_hash` 去重并生成 `tp-mig-<hash12>`（等价内置预设则直接引用内置 ID）；旧 `(executable metadata, delivery)` 组合按 `pkg_hash` 去重生成 `pp-mig-<hash12>`；`build_recipes` 保留原 ID 避免 campaign 外键断链；旧 listener 统一置为 `stopped`；旧 host 回填 `host_identities`；旧证据文件在启动时迁入 CAS 并回填 `evidence_links.campaign_id`；旧 active 凭证统一置 `expired` 仅作历史只读查询；生成首对 v4 ECDH 活跃密钥。
- Campaign 归档/恢复按 v4 表维护 `evidence_links` 引用计数与 CAS 文件。

## 6. 控制台、MCP 与审计

- 控制台「载荷构建」页为 3 步线性主流程：架构与行为 → 包装与传输（内置默认 `builtin-https-raw@v1` 可展开切换/克隆/自定义）→ 端点绑定与只读构建计划预览（缓存层级、p50 耗时、交付树）；四类对象均有 `rN · 版本历史` 抽屉（查看/结构化 Diff/Restore）；AI 草稿采用 Staged Candidate 预览后采纳，不自动覆盖。
- 遥测观测页服务器分页切换 Host/Run/Observation/Evidence，支持主机合并、证据 Pin 与配额条。
- MCP 工具组 `beacon` 暴露监听器、遥测 hosts/runs/observations/evidence/quota/merge/pin 与载荷吊销；工具组 `exetools`（分组键保留以兼容 19 组契约）承载 `builder_*` 工具：catalog/schema/defaults/toolchain、三类 Profile 与 Recipe CRUD、修订浏览/Diff/Restore、`builder_build`（返回构建元数据，产物二进制在控制台下载）、`builder_check`、`builder_ai_draft`、构建历史、签发载荷与 LLM 源码生成。
- 构建、配置增删改/恢复、AI 草稿、密钥轮换/删除、主机合并/删除、证据 Pin、载荷吊销等动作全部写入审计日志。

> 本功能仅用于经明确书面授权的安全演练与红队评估。请勿用于未授权目标。
