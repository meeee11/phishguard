# 演练程序生成与加密回连遥测（Payload Builder & Callback）

本文档介绍 PHISHGUARD **演练程序生成（Payload Builder）** 与 **反连管理（Callback Manager）** 的统一架构、C++17 多文件工作区、三层内容寻址缓存、ECDH P-256 加密回连协议与遥测归因模型。

> ⚠️ 所有生成的演练载荷仅限在**已获明确书面授权的**企业内部终端安全验证与钓鱼演练中使用，严禁用于任何未授权用途。

---

## 1. 四类不可变版本化载荷资源

载荷配置全部采用统一 `schema_version: 1` 与 JSON Schema 校验，修改任意资源均生成递增的不可变 `revision`，支持历史版本浏览、JSON-Pointer Diff、一键恢复（Restore）与乐观锁（`expected_revision`）：

| 资源类型 | API 路径前缀 | 职责 |
| :--- | :--- | :--- |
| **行为配置（`behavior`）** | `/api/builder/behavior` | C++17 主源码（`custom_source`，上限 8 MiB）、多文件工作区 `files`（含源码/头文件/`.rc`/静态库/`.a` 与 `resources/` 诱饵资产）以及白名单结构化编译选项 `compile` |
| **传输配置（`transport`）** | `/api/builder/transport` | 回连传输方式（`https_post`）、HTTP 方法（`POST`/`PUT`）、路径、自定义请求头、User-Agent、编解码（`raw`/`json_b64`/`form_b64`）与重试退避策略；内置 3 套只读预设：`builtin-https-raw@v1`（默认）、`builtin-https-json@v1`、`builtin-https-form@v1` |
| **外观与交付配置（`packaging`）** | `/api/builder/packaging` | PE 外观元数据（`icon_attachment_id`、`resources_attachment_id`、`strip_manifest`、`signature_attachment_id`、`version_info`）与交付结构（单文件 EXE 或 ZIP 压缩包、`aes256` 加密、固定/逐目标随机口令、`.lnk` 快捷方式、诱饵文档、模板文本、`rlo` 文件名变换） |
| **构建配方（`recipe`）** | `/api/builder/recipes` | 唯一决定目标架构（`x64`/`x86`）、输出文件名（默认 `agent.exe`）、回连端点（`listener_id` / `callback_host` / `callback_port`）并聚合 `behavior` / `packaging` / `transport` 引用的构建蓝图（引用支持 `pin: "latest"` 或锁定指定 `revision`） |

---

## 2. 多文件 C++17 工作区与内置共享头文件

### 工作区文件角色（`behavior.files`）
单工作区最多 64 个文件、单文件 ≤ 4 MiB、总计 ≤ 8 MiB、目录深度 ≤ 8：
- `source`（`.cpp` / `.cc` / `.cxx`）：参与 MinGW 编译；
- `header`（`.h` / `.hpp` / `.hh` / `.hxx`）：工作区内自定义头文件；
- `rc`（`.rc`）：调用 `windres` 编译为资源对象并链接；
- `archive`（`.a`）：附加静态库；
- `resource`（位于 `resources/` 目录下的任意文件，如 PDF/DOCX 诱饵）：自动打包为 PE `RT_RCDATA`（命名 `WS_<sha256[:8]>`），并由构建系统自动生成 **`agent_workspace.h`** 提供 `agentws::read` / `drop_temp` / `write_to` / `exists` / `size` 供运行时读取。

### 内置只读运行时头文件与自定义头文件库
构建环境内置 5 个只读头文件（`agent_runtime.h` 自动引入）：
- **`agent_runtime.h`**：解析内存配置块 `AGENTCFG`、管理载荷 ID/端点与加密回连发送接口；
- **`agent_win.h`**：Windows 系统身份/进程采集与高 DPI 感知屏幕截图（Per-Monitor DPI + `CAPTUREBLT`）；
- **`agent_crypto.h`**：ECDH P-256 + HKDF-SHA256 + AES-256-GCM 加密封装；
- **`agent_json.h`**：轻量 JSON 序列化工具；
- **`agent_pdf.h`**：内置 PDF 诱饵落地与打开辅助（`agentpdf::open_workspace` / `open_relative` / `open_rcdata`，不阻塞网络回连，缺失阅读器时回退 Explorer）；
- **自定义共享头文件库（`/api/builder/headers`）**：可在控制台「演练程序生成 → 共享头文件」维护跨行为配置复用的自定义 `.h` 文件（单文件 ≤ 1 MiB）。

### 白名单编译选项（`behavior.compile`）
为杜绝命令注入，不允许传入原始 Shell 标志，所有编译参数经严格白名单校验：
- `std`：`c++17` / `gnu++17` / `c++20` / `gnu++20`
- `optimization`：`O0` / `O1` / `O2` / `O3` / `Os`
- `subsystem`：`windows` / `console`
- `defines`（最多 64 项）、`include_dirs`（最多 32 项）、`libraries`（最多 64 个纯库名）
- `flags_preset`：`fno-exceptions`、`fno-rtti`、`static-libgcc`、`static-libstdc++`、`fvisibility-hidden`、`ffunction-sections`、`fdata-sections`

> 控制台支持通过右上角 **全局 AI Copilot（`Ctrl/Cmd+I`）** 在「演练程序生成」页面中直接辅助生成 C++ 源码或配置草稿，并在应用前展示差异预览与撤销回退。

---

## 3. MinGW 工具链与 L0 / L1 / L2 三层缓存

### 编译器发现优先级
支持 `x86_64-w64-mingw32-{g++,g++-posix,g++-win32,clang++}`（x64）与 `i686-w64-mingw32-*`（x86）及配套 `windres`，默认并发上限 2：
1. 控制台 **系统设置 → 网络与工具链 → 证书与编译** 配置的路径；
2. 环境变量 `PHISHGUARD_MINGW_X64` / `PHISHGUARD_MINGW_X86`；
3. 系统 `PATH` 自动检索（完整版 Docker 镜像已预装 MinGW-w64）。

### 三层内容寻址缓存管线
- **L0 RuntimeBase**（内存 LRU 32 项 / 48 MiB + 磁盘 CAS 128 文件 / 512 MiB，Singleflight 防击穿）：按运行时版本、内置头文件摘要、架构、编译器指纹、C++ 源码、工作区代码文件、编译选项与自定义头文件计算哈希；产物内预埋 256 KiB 占位 `RT_RCDATA` 资源 `AGENTCFG`。
- **L1 PackagedBase**：基于 L0 叠加 `strip_manifest`、`version_info`、图标/参考 EXE 资源克隆以及 `resources/` 诱饵文件哈希，在内存中一次性完成 PE 资源修改、非零 COFF 时间戳写入与 PE Checksum 重算。**修改 `resources/` 内诱饵或图标仅重跑 L1，无需重新编译 C++（`compile_ms == 0`）**。
- **L2 逐目标签发与打包**：编码确定性 `AGCF` v1 TLV 配置块（16 字节头 `AGCF` + version `1` + flags + length + IEEE CRC32，最大载荷 256 KiB，包含 `payload_id`、`target_label`、`expires_at`、`endpoint`、`transport`），原地打补丁至 `AGENTCFG`，按需追加 Authenticode 签名与生成 `.lnk`/ZIP 交付包，并原子落库 `build_records` 与 `issued_payloads`。

---

## 4. 加密回连协议与编码规范

### 外层加密信封（`OuterMagic = 0x01`）
- **结构**：`magic(0x01)` | `suite(0x01 = ECDH P-256)` | `key_id_len(1)` | `key_id(1..64)` | `salt(16)` | `eph_pub(65 非压缩 P-256 公钥)` | `nonce(12)` | `plain_len(4 BE)` | `ciphertext + GCM tag(16)`
- **密钥派生**：`ECDH(eph_priv, listener_pub)` → `HKDF-SHA256(shared, salt, info="pg-env-v1" || header, 32)` → `AES-256-GCM(nonce, plaintext, AAD=header)`；最大明文 `12 MiB`。
- **三种 HTTP 传输编码（`codec`）**：
  - `raw`：`application/octet-stream`（请求体上限 `12 MiB`）
  - `json_b64`：`application/json`，格式 `{"data":"<unpadded base64url>"}`（上限 `16 MiB`）
  - `form_b64`：`application/x-www-form-urlencoded`，格式 `data=<unpadded base64url>`（上限 `16 MiB`）
  - 监听器 `codec_mode` 默认 `auto`，也可锁定为单一编码；服务端严格校验签发快照中的 `codec`、`method` 与 `path`。

### 内层帧格式（`InnerVersion = 1`）与防重放
- **帧头**：`version(1)` | `payload_id(16 字节 / 32 位小写 hex)` | `session(8)` | `seq(8 BE, >0)` | `msg_type(1)` | `flags(1)` | `body_len(4 BE)` | `body`
  - `MsgTypeEvents = 1`：JSON `{"records":[{"module","type","fields"}]}`，写入 `payload_observations`，并自动投影 `system.identity` / `system.os` / `system.network` 至主机归并表 `beacon_hosts`；首次绑定主机时自动为关联演练写入 `payload_executed` 行为事件。
  - `MsgTypeArtifact = 2`：二进制 TLV（`cat_len(2 BE)|cat|name_len(2 BE)|name|data`，上限 `16 MiB`），按 SHA-256 去重落盘至 `<data-dir>/evidence/blobs/<aa>/<bb>/<sha256>`。
- **防重放与状态码**：按 `(payload_id, session_id)` 维护 64 帧滑动序列窗口并与遥测数据原子提交；返回 `204`（接收或窗口内重复）、`410`（载荷已吊销/过期）、`403`（密钥或载荷未知、邮箱/IP 封禁）、`400`（格式/路径/窗口外序号错误）、`413`（超限）、`429`（触发限流，含 `Retry-After`）、`503`（服务繁忙）。

---

## 5. 反连监听、主机归并、证据配额与密钥环

- **HTTPS 监听器**：强制 TLS 1.2+（支持持久化或自签证书），并发连接上限 64、单 IP 上限 32、大帧（>1 MiB）并发槽位 8。
- **主机与单次回调双视图**：控制台 **程序与回连 → 反连管理** 支持在「按主机（`beacon_hosts`）」与「按反连运行会话（`payload_runs`）」之间切换，支持主机手动合并与 JSON 导出。
- **Evidence CAS 与自动 GC**：允许白名单扩展名（常见图片、PDF、文本/JSON/CSV/日志、Office、压缩包与 MP4）；单载荷每类别上限 100 份（超限清理至 80）、单演练上限 1000 份（清理至 900）、保留 90 天、全局上限 2 GiB、每 10 分钟执行 GC，已固定（Pin）的证据免于自动清理。
- **密钥环管理**：存放于 `<data-dir>/beacon_keys/`，支持在控制台或通过 `GET /api/builder/keyring`、`POST /api/builder/keyring/rotate`、`DELETE /api/builder/keyring/{keyID}` 查看、轮换与带引用保护地删除旧密钥。
- **MCP 工具覆盖**：`builder`（13 个工具）覆盖 Profile/Recipe 管理、工具链检测、构建预检与 `builder_build`；`beacon`（11 个工具）覆盖监听器启停、主机与单次回调查询及载荷吊销（`beacon_payload_revoke`）。
