# 自定义 C++ 载荷构建、v4 加密回连协议与遥测

本文描述 PHISHGUARD v4 载荷构建架构。构建行为由四类资源描述：行为由用户提供 C++17 源码（`BehaviorProfile.custom_source`，支持可选多文件工作区 `files` 与白名单编译选项 `compile`），由服务端 MinGW-w64 编译；端点与传输配置在构建时以确定性 TLV 注入 `AGENTCFG` PE 资源。旧版声明式 Behavior 配置（模块/动作/条件解释器）已整体移除。

## 1. 四类资源与统一 Revision 治理

| 资源 | 职责 | 数据表 / 接口 |
| :--- | :--- | :--- |
| **BehaviorProfile** | C++17 行为源码（`custom_source`）、可选多文件工作区（`files`）与白名单编译选项（`compile`） | `behavior_profiles` · `/api/builder/behavior-profiles` |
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
- **能力与 Schema**：`GET /api/builder/catalog` 返回运行时版本、编解码器、交付节点类型与内置传输；`GET /api/builder/schemas/{kind}` 返回 Draft 2020-12 JSON Schema（前端使用内置 Schema 校验器，Go 侧使用 `santhosh-tekuri/jsonschema/v6` 校验，AI 草稿走同一套 Schema + 语义校验）。
- **结构化 AI 草稿**：`POST /api/builder/ai/draft` 支持 `transport`、`packaging`、`recipe`，输入 `{kind, prompt, current?, config_id?, model?}`，服务端注入对应 Schema，对模型输出做 1 轮失败路径回喂修复，返回 `{draft, validation_warnings, repaired, model}`；只做候选预览，不自动保存，并写 `ai_draft` 审计日志。Behavior 的 AI 源码生成走 `POST /api/builder/generate-source`。

### BehaviorProfile 结构

```json
{
  "schema_version": 4,
  "custom_source": "#include \"include/helper.h\"\nint main() {\n  if (!agentrt::load_config()) return 11;\n  std::wstring doc;\n  if (agentws::drop_temp(\"resources/decoy.pdf\", doc)) ShellExecuteW(NULL, L\"open\", doc.c_str(), NULL, NULL, SW_SHOW);\n  return helper_value();\n}\n",
  "compile": {
    "std": "c++17",
    "optimization": "O2",
    "subsystem": "windows",
    "defines": ["APP_DEMO=1"],
    "include_dirs": ["include/third_party"],
    "libraries": ["crypt32"],
    "flags_preset": ["fno-rtti"]
  },
  "files": [
    { "path": "include/helper.h", "content": "#pragma once\nint helper_value();\n" },
    { "path": "src/helper.cpp", "content": "#include \"include/helper.h\"\nint helper_value() { return 0; }\n" },
    { "path": "resources/decoy.pdf", "content_base64": "<标准 Base64 字符串>" }
  ]
}
```

- 主行为源码 `custom_source` 编译为 `agent.cpp`（≤ 8 MiB，必须实现 `int main()`），编译时自动补前置 `#include "agent_runtime.h"` 与 `#include "agent_workspace.h"`（已包含则不重复）。
- 自定义源码的 `#include` 由编译器按 C++ 预处理器规则解析，**不做 `#include` 或内联汇编白名单拦截**；编译器子进程运行在 **phishguard 服务器本机**，因此拥有构建权限的控制台账号 / MCP 写令牌应视为具备编译任意代码的高权限主体。
- 内置只读头文件共 5 个（会显示在控制台「头文件与 API」内置列表，并在编译时自动写入编译临时目录）：
  - `agent_runtime.h`：固定传输/加密/配置能力，`agentrt::load_config()` / `agentrt::config()`、`agentrt::Sink`/`Record`/`Field`、`records_json()`、`send_events_frame()`、`send_pending_artifacts()`，以及 `agent_win.h` 中的主机/系统/进程/网络/截图辅助函数（自动前置包含）；
  - `agent_win.h` / `agent_crypto.h` / `agent_json.h`：Win32 采集工具、BCrypt 加密与编码、轻量 JSON DOM；
  - **`agent_pdf.h`（诱饵 PDF 释放与打开助手，`namespace agentpdf`，按需 `#include "agent_pdf.h"`，不会自动前置包含）**：
    - `agentpdf::PdfOpenResult` 结构：`{ dropped, opened, shell_code, fallback_used, path }`；
    - `agentpdf::open_workspace(ws_path, launch = true)`：从工作区 `resources/` 内嵌资源释放到 `%TEMP%\pg_<pid>_<原文件名>` 并调用 `ShellExecuteW("open")` 用系统默认阅读器打开；
    - `agentpdf::open_rcdata(L"资源名", L"保存文件名.pdf", launch = true)`：读取任意命名 `RT_RCDATA` PE 资源（如 `windres` 或 `resources_attachment_id` 合并进来的资源）释放并打开；
    - `agentpdf::open_relative(rel_path, launch = true)`：直接打开与 EXE 同目录（如 ZIP 解压后同级）的 PDF 文件，不复制到临时目录；
    - `agentpdf::from_bytes(ptr, size, file_name, launch = true)`：从内存字节数组释放并打开；`agentpdf::remove_file(full_path)`：显式删除已释放的临时文件。
    - **行为与安全细节**：先落盘立即打开，**绝不在打开 PDF 前发起网络请求**（避免 C2 不可达时退避等待导致受害者看不到文件）；文件名自动去除 `\`/`/`/`:` 防目录穿越；无默认 PDF 关联程序（`SE_ERR_NOASSOC`）时回退用 `explorer.exe /select,"路径"` 选中文件，不弹 cmd 黑窗；**不会启动后自动删除**释放出的 PDF（阅读器异步读取文件，避免删早导致打不开）。
- 行为逻辑完全由源码实现，不存在声明式模块/动作/条件解释器。

### Behavior 工作区（`files`）与目录树

- **不可变快照**：工作区文件内嵌在 `BehaviorProfile.files` 中，随 Behavior 的不可变 Revision 一起版本化（`pinned`/`latest`、Diff、Restore 原生生效，无额外数据库表）。
- **路径与存储规则**：每个文件以 `path`（相对 POSIX 路径，用 `/` 分隔）+ `content`（UTF-8 文本）或 `content_base64`（标准 Base64，二进制用）表示，二者互斥。配额：最多 **64** 个文件、单文件解码后 ≤ **4 MiB**、整个工作区解码后总计 ≤ **8 MiB**、路径 ≤ 200 字节且目录深度 ≤ 8。
- **路径安全限制**：拒绝绝对路径、`..` / `.` 段、空段、反斜杠残留、盘符与 `:`（防 NTFS ADS）、控制字符、Windows 禁止字符（`:*?"<>|`）、首尾空格或结尾点、Windows 设备保留名（`CON`/`NUL`/`COM1` 等）及运行时保留文件名（`agent.cpp`、`agent.exe`、`rsrc_stub.s`、`agent_workspace.h`、5 个内置头名、`.pgbuild`）。同时拦截大小写不敏感重名与“文件同时是其它文件父目录”冲突；与全局自定义头文件同名也会在预检时报错。
- **两类用途与目录约定**（严格按目录隔离以保证缓存正确性）：
  - **`resources/` 目录（运行期内嵌资源）**：不写入编译临时目录（因此**不能**被 `#include`），在 **L1 打包阶段**作为 `RT_RCDATA` 资源（名称 `WS_<SHA-256(path)前16位大写hex>`，语言 `0x0409`）批量合并进 EXE。**修改 `resources/` 内文件内容只使 L1 失效（L0 命中、`compile_ms=0`，不会重跑 g++）**；只有新增/删除/重命名资源路径才会改变 `agent_workspace.h` 映射表并触发一次 L0 重编译。
  - **`resources/` 以外的所有文件（编译期文件）**：按相对路径连同子目录一起写入编译临时目录（`<tmpDir>/<path>`）。`.cpp`/`.cc`/`.cxx` 自动加入 g++ 编译链接（与 `agent.cpp` 一起链接，多个 `main` 由链接器报错）；`.a` 静态库自动按路径顺序传给链接器；`.rc` 自动调用 MinGW `windres`（优先取编译器同目录 `windres` / `<triple>-windres`，以 `-I <tmpDir> -F pe-x86-64|pe-i386 -O coff` 编译为 `.o` 后链接）；其它文件（`.h/.hpp/.inc/.ipp` 等）保留在临时目录中供 `#include "相对路径"` 引用（g++ 带 `-I<tmpDir>`，子目录 `.cpp` 也可从根引用头文件）。这类文件全部计入 L0 缓存键。
- **自动生成的 `agent_workspace.h`（`namespace agentws`）**：编译前自动生成并写入编译目录，内置 `path -> 资源名` 映射表及自包含 Win32 辅助函数（读资源用 `FindResourceExW(..., 0x0409)` 优先 + `FindResourceW` 回退）：
  - `agentws::file_count()` / `agentws::exists(path)`；
  - `agentws::read(path, std::vector<uint8_t>& out)` / `agentws::size(path)`；
  - `agentws::write_to(path, const std::wstring& dst_full_path)`；
  - `agentws::drop_temp(path, std::wstring& out_full_path)`（释放到 `%TEMP%`，文件名自动加进程 PID 前缀避免与已打开文件占用冲突）。
  - 内嵌资源查找语言与 `winres` 写入语言一致为 `0x0409`（非中文/非英文区域机器均可稳定读取）。
- **API 返回与快照体积治理**：
  - `GET /api/builder/behavior-profiles`（列表接口）对含工作区的 Profile 自动把 `files` 项替换为 `{path, size, sha256, role}` 摘要（不返回 `content`/`content_base64` 字节）；`GET /api/builder/behavior-profiles/{id}`（详情接口）与 Revision 查询返回完整内联内容，控制台选中 Behavior 时自动拉详情填充编辑器。
  - 保存 Behavior Profile 的 JSON 请求体上限单独放宽到 **24 MiB**（其它 Profile 仍为 4 MiB；全局上限 32 MiB）。文本走 `content`、二进制走 `content_base64`。
  - 逐目标写入的 `issued_payloads` / `payload_builds` 快照中的 `behavior_snapshot.files` 一律存 `{path, size, sha256, role}` 摘要而非 Base64 字节，避免按目标数放大 SQLite 体积。

### 编译命令与选项（`compile`）

- 编译选项以结构化字段 `compile` 配置，后端在白名单映射后用 `exec.CommandContext` **argv 数组**传给 g++（不经 shell）。允许的键：
  - `std`：`c++17`（默认）/ `gnu++17` / `c++20` / `gnu++20`；
  - `optimization`：`O0` / `O1` / `O2`（默认）/ `O3` / `Os`；
  - `subsystem`：`windows`（默认，`-mwindows`）/ `console`（`-mconsole`，便于调试输出）；
  - `defines`：`NAME` 或 `NAME=value`（≤64 个，严格字符白名单，禁止空格与额外 flag 逃逸，宏名不可重复）→ `-D...`；
  - `include_dirs`：工作区相对目录（≤32 个，禁止绝对路径/`..`/`resources/`）→ `-I...`；
  - `libraries`：裸库名（正则 `^[A-Za-z0-9_][A-Za-z0-9_+-]{0,63}$`，≤64 个）→ `-l<name>`，排在基础系统库之前；
  - `flags_preset`：固定白名单 key：`fno-exceptions`、`fno-rtti`、`static-libgcc`、`static-libstdc++`、`fvisibility-hidden`、`ffunction-sections`、`fdata-sections`。
- **明确禁止自由 flags 字符串**：`-fplugin`、`-specs`、`-B`、`-wrapper`、`-Wl,-plugin`、`@file` response file 等可在编译服务器加载外部代码或改写的参数不在模型中暴露，非法键或未知 preset 直接被 Schema / 语义校验拒绝。
- **MCP 安全边界**：`builder_behavior_profile_create/update` 的 `config` 可传 `files` 与 `compile`，但必须通过上述同一套 `ValidateBehaviorProfile` 白名单与 `jsonschema/v6` 校验；宿主级命令钩子或替换编译器命令字符串不开放。
- AI 源码生成 `POST /api/builder/generate-source` 额外接受可选 `workspace_paths: string[]`，会把工作区文件路径和 `agentws` 用法追加进系统提示词，方便 AI 写出匹配当前工作区的 `main()`。

### PackagingProfile 与交付

- 节点类型：`executable`（`BehaviorProfile` C++ 源码编译产物）、`document`、`text`、`shortcut`（LNK）；支持 `filename`、`directory`、`name_transform`（含 `rlo` 反转后缀）、`asset_id`、`content`、`target`、`arguments`、`working_dir`、`description`。
- 容器：`container.type = none|zip`，`encryption = none|aes256`，`password_mode = none|fixed|per_target`；逐目标密码随构建响应/签发记录返回（`artifact_password`），可通过邮件模板变量 `{{.AttachmentPassword}}`、`{{.AttachmentName}}` 使用。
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

## 3. ConfigBlock 与内容寻址构建管线

### 3.1 `AGENTCFG` 资源（`AGCF`）

固定写入 PE 的 `RT_RCDATA` 资源 `AGENTCFG`（容量 256 KiB）：

| 偏移 | 长度 | 内容 |
|---|---|---|
| 0 | 4 | ASCII `"AGCF"` |
| 4 | 2 | `version=4` (u16 BE) |
| 6 | 2 | `flags` (u16 BE, 保留 0) |
| 8 | 4 | `payload_len` (u32 BE, 上限 262144) |
| 12 | 4 | `crc32` (u32 BE, CRC-32 IEEE，覆盖 `raw[16:16+payload_len]`) |
| 16 | N | 确定性 TLV 编码的配置（端点、传输） |

TLV 基础帧：`tag(u8) | len(u32 BE) | value(len)`；容器内按 tag 升序。顶层 tag：`0x01 payload_id`、`0x02 target_label`、`0x03 expires_at_unix_ms(i64)`、`0x10 endpoint`、`0x20 transport`。字符串须为合法 UTF-8 且 ≤ 16 KiB。测试向量位于 `backend/internal/payload/proto/testdata/vectors_v4.json` 与 `config_vectors_v4.json`（含精确 ConfigBlock 字节、CRC32 与 TLV 解码校验）。

### 3.2 自定义源码运行时与固定阶段顺序

`agent_runtime.h` 是固定头文件，仅包含配置解析、v4 封装、`TransportCodec` 发送与采集辅助函数；BehaviorProfile 的 `custom_source` 由 MinGW-w64 与 `agent_runtime.h` 一起完整编译为可执行体，行为逻辑由源码中的 `main()` 实现。

固定构建顺序：

```text
resolve(recipe, refs) → validate_schema → compile_tlv_config_block
→ L0 RuntimeBase CAS（编译 custom_source + agent_runtime.h）
→ L1 PackagedBase CAS（仅图标/资源/Manifest/版本信息，严禁签名）
→ L2 纯内存注入 AGENTCFG → 可选签名附件 → RefreshChecksum
→ L2 交付树与 ZIP/密码打包 → 签发 IssuedRecord + ArtifactStore CAS + BuildRecord
```

#### 缓存键边界

| 层级 | 键组成 | 明确排除 |
|---|---|---|
| L0 | `sha256(runtime_version \| arch \| toolchain_fingerprint \| base_flags \| custom_source_sha256 \| compile_opts_digest \| custom_headers_digest \| workspace_build_input_digest + agent_workspace.h_digest \| [windres_fingerprint])`（存在 `.rc` 时才加 windres 指纹） | Recipe/端点/密钥/签名附件/ZIP 密码；`resources/` 文件字节与路径映射表路径以外的内容 |
| L1 | `sha256(L0_key \| l1_metadata_hash)`；`l1_metadata_hash` **仅包含** `icon_asset_sha256`、`resources_asset_sha256`、`strip_manifest`、`version_info`、`ws_res`（`resources/` 全部文件内容哈希） | 签名附件、交付树、ZIP/密码、端点、密钥、编译期代码文件 |
| L2 | 不缓存，逐目标在内存注入/签名/校验和/交付打包 | — |

- 单例缓存为内存 LRU（32 项 / 48 MiB）+ 磁盘 CAS（`data/builder_cache/`，128 文件 / 512 MiB 上限），同一键使用 singleflight，单次缓存条目超过 24 MiB 不落缓存。
- 命中层级语义：`L1` 命中表示已包装基座直接复用；只改 `resources/` 内容或只改包装元数据时 L0 基座复用但需重做 L1 内存打包，此时 `hit_tier = L0` 且 `compile_ms == 0`（`compile_ms` 只在实际执行 C++ 编译时非零）。
- `/api/builder/check` 仅做只读计划预览：解析引用与校验（含工作区路径/自定义头冲突、`windres` 可用性、编译选项白名单）、探测 L0/L1 缓存层级（`cache_tier`/`estimated_hit_tier`），返回历史同构构建的 `p50_stage_ms` 与 `p50_total_ms`，**绝不触发实际构建**。
- 构建产物：手动 `source=manual` 留存到 `data/payload_artifacts/<payload_id>`，可通过 `GET /api/builder/payloads/{payload_id}/artifact` 下载；构建记录 `build_records` 保存命中层级、阶段耗时、解析引用快照与失败原因。

## 4. 服务端遥测、身份归并与 Evidence CAS

- **HostResolver**：全量在服务端执行并携带 `resolver_version`。优先级：`machine_id_hash`（若采集器已输出）> `hostname+username+domain+sorted MACs` 复合指纹 > `payload_id` 兜底；相同 machine id 出现不同主机名/用户时自动降级走复合指纹，避免克隆镜像误合并。
- **主机合并**：`POST /api/telemetry/hosts/{id}/merge` 单事务迁移 runs/observations/evidence_links/host_identities 并写审计日志。
- **Evidence CAS**：文件按 SHA-256 原子落盘（`data/evidence/blobs/ab/cd/<sha>`），`evidence_blobs` 存引用计数，`evidence_links` 关联 payload/run/host/campaign/category/name/pinned；支持截图（含高 DPI 全屏捕获）、`.json` 等证据入库并推送 SSE 实时刷新，内置 Pin/Unpin、四级配额（单文件 16 MiB、单 payload+category、单 campaign、全局 + 90 天 TTL）及孤儿 Blob 清理；删除 Campaign/Payload 事务内递减 ref_count 并 GC 磁盘文件。
- **统一服务端分页与单次回调视图**：
  - `GET /api/telemetry/hosts?page=&page_size=&campaign_id=&listener_id=&q=&activity=&sort=`
  - `GET /api/telemetry/runs?page=&page_size=&campaign_id=&listener_id=&payload_id=&host_id=&q=`
  - `GET /api/telemetry/runs/{id}`（单次回调详情：运行记录、关联主机及本次回调的 observations/evidence）
  - `GET /api/telemetry/observations?page=&page_size=&campaign_id=&payload_id=&host_id=&run_id=&module_type=`
  - `GET /api/telemetry/evidence?page=&page_size=&campaign_id=&payload_id=&host_id=&run_id=&category=&pinned=`
  - 额外：`/telemetry/evidence/quota`、`POST /telemetry/evidence/{id}/pin`、`GET /telemetry/evidence/{id}/content`、`GET /telemetry/payloads/{payloadId}/evidence`、`POST /telemetry/hosts/{id}/merge`、`GET/POST/PUT/DELETE /api/builder/headers`、`GET/POST/DELETE /api/builder/keyring`。

## 5. SQLite v4 一次性迁移

- 使用增量 migration 版本 4（`payload_v4_architecture`）；升级前自动热备数据库并执行零写入预检（校验旧配方引用的 profile 存在）。
- 确定性转换：内置传输以 `@v1` ID 种子化；旧 `wire` 规范化后按 `wire_hash` 去重并生成 `tp-mig-<hash12>`（等价内置预设则直接引用内置 ID）；旧 `(executable metadata, delivery)` 组合按 `pkg_hash` 去重生成 `pp-mig-<hash12>`；旧 `agent_profiles` 保留 ID 并以 `custom_source`（缺失时写入最小骨架）生成仅含 C++ 源码的 BehaviorProfile，旧声明式 modules/actions 不再迁移；`build_recipes` 保留原 ID 避免 campaign 外键断链；旧 listener 统一置为 `stopped`；旧 host 回填 `host_identities`；旧证据文件在启动时迁入 CAS 并回填 `evidence_links.campaign_id`；旧 active 凭证统一置 `expired` 仅作历史只读查询；生成首对 v4 ECDH 活跃密钥。
- Campaign 归档/恢复按 v4 表维护 `evidence_links` 引用计数与 CAS 文件。

## 6. 控制台、MCP 与审计

- 控制台「载荷构建」页提供 3 步引导、多文件 C++17 工作区 IDE（含内置/自定义共享头文件管理）、包装与传输预设（默认 `builtin-https-raw@v1`）以及默认解析最新 Profile 修订的构建配方与只读构建计划预览（缓存层级、p50 耗时、交付树）；四类对象均有 `rN · 版本历史` 抽屉（查看/结构化 Diff/Restore）；AI 生成采用 Staged Candidate 预览后采纳，不自动覆盖。
- 遥测观测页默认提供「按单次回调」与「按主机」双视图，支持关联目标列、单次回调抽屉、主机合并、证据 Pin 与配额条。
- MCP 工具组 `beacon` 暴露监听器、遥测 hosts/runs（含 `beacon_runs_get` 单次回调详情与 `listener_id`/`q`/`run_id` 筛选）/observations/evidence/quota/merge/pin 与载荷吊销；工具组 `exetools`（分组键保留以兼容 19 组契约）承载 `builder_*` 工具：catalog/schema/defaults/toolchain、内置/自定义头文件（`builder_headers_list` / `builder_header_create/update/delete`）、ECDH 密钥环（`builder_keyring_list/rotate/delete`）、三类 Profile 与 Recipe CRUD、修订浏览/Diff/Restore、`builder_build`（返回构建元数据，产物二进制在控制台下载）、`builder_check`、`builder_generate_source`（C++ 行为源码生成）、`builder_ai_draft`（transport/packaging/recipe 草稿）、构建历史与签发载荷。
- 构建、配置增删改/恢复、AI 草稿、头文件变更、密钥轮换/删除、主机合并/删除、证据 Pin、载荷吊销等动作全部写入审计日志。

> 本功能仅用于经明确书面授权的安全演练与红队评估。请勿用于未授权目标。
