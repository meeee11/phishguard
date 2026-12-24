# 声明式载荷构建、回连协议与交付配置

本文描述 PHISHGUARD 的 v2 载荷构建架构。旧版的「代码模板 + 后处理步骤」已整体移除；构建行为由三组版本化配置（Agent Profile、Delivery Profile、Build Recipe）描述，再由服务端编译、打包并签发逐目标载荷凭证。

## 1. 三层配置模型

| 配置 | 定义内容 | 对应表 / 接口 |
| :--- | :--- | :--- |
| **Agent Profile** | 采集哪些模块与字段、运行后的动作序列、回传报文格式与布局、运行时/可执行文件选项 | `agent_profiles` · `/api/builder/agent-profiles` |
| **Delivery Profile** | 交付目录树、节点类型、文件名/目录、RLO、压缩容器、ZIP AES-256 密码策略 | `delivery_profiles` · `/api/builder/delivery-profiles` |
| **Build Recipe** | 绑定监听器、架构、Agent Profile 版本、Delivery Profile 版本、输出文件名 | `build_recipes` · `/api/builder/recipes` |

每次构建生成 `payload_builds` 构建记录，并在事务中签发 `issued_payloads` 载荷凭证。凭证的 `payload_id`（16 字节）在编译时写入产物，因此邮件发给谁，对应产物就带有谁的唯一标识；回连入库时据此归因到 `(campaign, target)`。每个收件人可得到独立密码与独立产物。

### Agent Profile 结构

```json
{
  "schema_version": 1,
  "arch": "x64",
  "modules": [
    { "id": "id", "type": "system.identity", "fields": ["hostname", "username"] },
    { "id": "os", "type": "system.os", "fields": ["os_version"] }
  ],
  "actions": [
    { "type": "collect", "params": { "instances": ["id", "os"] } },
    { "type": "send", "params": { "what": "events" } },
    { "type": "exit" }
  ],
  "wire": {
    "transport": "https_post",
    "method": "POST",
    "path": "/api/v2/device/report",
    "content_type": "application/json",
    "body_format": "json",
    "layout": {
      "hostname": "$field(id.hostname)",
      "username": "$field(id.username)",
      "records": "$records"
    }
  }
}
```

- **采集模块**（`/api/builder/catalog` 返回最新目录）：`system.identity`、`system.os`、`system.network`、`process.list`、`screen.capture`、`env.get`、`fs.stat`、`registry.get`、`custom.fields`。每个模块可指定采集字段。
- **动作序列**：`wait`、`collect`、`send`、`open_file`、`show_message`、`open_url`、`cleanup`、`exit`。动作可使用 `when` 条件与 `on_error` 策略；条件 DSL 支持 `env.has_desktop`、`is_admin`、`os.major/minor/build`、比较与布尔运算。
- **回传布局**：`wire.layout` 支持 `$field(实例.字段)`、`$records`、`$now`、`$target_label`、`$payload_id`、`$run_id`（客户端进程会话 ID，16 位十六进制）；`body_format` 支持 `json`、`form`、`ndjson`、`multipart`。`form`/`multipart` 布局值为字符串字段，不支持嵌套；`multipart` 需提供带 boundary 的 `content_type`，证据/截图作为 `artifact:<category>` 分片上传。
- **运行时选项**：`runtime.anti_vm`、`runtime.sandbox_sleep_sec`、`runtime.wait_for_desktop`、`runtime.execution_timeout_sec`（超时后停止后续动作）；`cleanup` 动作支持 `paths` 删除相对路径和 `delete_self` 安排重启后删除自身。
- **配置版本**：每次保存 Agent/Delivery Profile 都会在 `agent_profile_revisions` / `delivery_profile_revisions` 生成不可变快照；配方记录并使用对应 revision，修改 profile 不会静默改变已保存配方的构建结果（需要更新配方才会切换到新 revision）。
- **自定义源码逃生口**：`source_mode: "custom"` 与 `custom_source` 可直接提供 C++ 源码，仍复用固定 v2 加密封装与运行时头文件；适用于声明式配置无法描述的任意行为。`/api/builder/generate-source` 可调用已配置 LLM 生成源码草稿。

### Delivery Profile 结构

- 节点类型：`executable`（编译后的 Agent）、`document`、`text`、`shortcut`（LNK）。节点可设置 `filename`、`directory`、`name_transform`（含 `rlo` 反转后缀）、`source`、`asset_id`、`content`、`target`、`arguments`、`working_dir`、`description`。
- 容器：`container.type` 可为空或 `zip`；`encryption: "aes256"`；`password_mode` 支持 `fixed` 与 `per_target`，密码随签发结果返回（`artifact_password`），并可通过模板变量 `{{AttachmentPassword}}` 与 `{{AttachmentName}}` 写入邮件正文。
- 构建产物附带 `manifest_json`（入口、路径、SHA-256、密码策略摘要），通过构建响应头 `X-Deliverable-Manifest-B64` 返回。
- LNK 写入相对目标路径；交付目录名与文件名经过清理，避免路径穿越。

## 2. 固定的 v2 加密回连协议

密码学与帧结构**固定由服务端实现**，用户自定义的是业务布局与传输，而不是加密算法，以便服务端验签、防重放与升级密钥。

### 外层信封（`0x03`）

```text
0x03 | ver(1) | keyIdLen(1) | keyId | connNonce(16) |
RSA-2048(PKCS#1 v1.5) 封装的会话密钥(256) | GCM nonce(12) |
plainLen(4 BE，作为 AAD) | AES-256-GCM 密文 | tag(16) | 4KB 对齐随机填充
```

- 密钥环位于 `data/beacon_keys/`，文件名带 `key_id`，通过 `/api/builder/keyring` 查看、轮换与删除；`issued_payloads.key_id` 记录签发所用公钥，密钥轮换期间旧载荷仍可被对应私钥解密。仍被活跃签发载荷引用的密钥不允许删除。
- 构建可通过 `expires_in_sec` 设置载荷有效期（0 表示不过期），过期后回连被拒绝。
- 服务端校验 magic、版本、`key_id`、`plainLen` 上限与 GCM tag，再解析内层帧。

### 内层明文帧

```text
ver(1)=1 | payload_id(16 raw) | session(8) | seq(8 BE) |
msgType(1) | flags(1) | bodyLen(4 BE) | body
```

- `msgType=1` 为事件消息（按 Wire Profile 解码），`msgType=2` 为 artifact/证据消息。
- 重放防护持久化到 `payload_replay_sessions(payload_id, session_id)`：序号必须严格递增，重启后仍拒绝重放。
- 服务端还会校验载荷状态（吊销/过期）、`key_id` 一致性、访问防护（C2 IP/载荷规则）、邮箱黑名单，并写入 `payload_runs`、`payload_observations`、`beacon_hosts`、`host_payload_links` 与 `beacon_evidence`。
- 主机以指纹聚合，可同时关联多个载荷与目标；证据文件按安全文件名与扩展名白名单落盘，支持通过 `/api/beacon/evidence/{id}` 下载。

## 3. 两阶段构建与产物处理

- **基座缓存**：同一运行时、模块/动作、架构、监听地址、密钥、编译器与外观配置只编译一次基座，产物中保留固定大小的槽位标记，逐目标仅做微秒级槽位补丁；若标记缺失或使用自定义源码，则自动回退完整编译。缓存按内容哈希键控，最多 32 项/48 MiB。
- **安全校验**：编译器路径经过白名单校验；自定义源码的 `#include` 经过安全头文件校验；条件表达式不会直接拼接为用户可注入的任意 C++。
- **PE 工具**：`/api/builder/pe/inspect` 与 `/api/builder/pe/transform` 支持检查签名、移除/提取/附加签名、替换图标、复制资源、剥离 Manifest 等；签名 blob 不作为可信签名使用，仅用于外观与资源处理。
- **构建失败记录**：`payload_builds.result` 与 `error_message` 记录失败原因，便于排查编译器或布局问题。
- **手动产物留存**：`source=manual` 的构建产物会写入 `data/payload_artifacts/<payload_id>`，可通过 `GET /api/builder/payloads/{payload_id}/artifact` 再次下载；MCP `builder_build` 的元数据响应也包含该下载路径。
- **预检**：`/api/builder/check` 会执行代码生成与布局校验，自定义源码还会做编译检查；声明式配置仅检查工具链、代码生成和附件可解析性，不重复完整编译。
- **归档与删除**：Campaign 归档会同时归档/剪枝 `payload_runs`、`payload_observations`、`host_payload_links`、`beacon_evidence` 与重放会话，恢复时校验 payload 归属并还原证据元数据；归档导出会移除 `artifact_password` 并脱敏 snapshot 中的 password 字段。

## 4. 控制台、MCP 与审计

- 控制台「载荷构建」页提供构建、Agent/Delivery Profile JSON 编辑、配方管理、历史构建、签发载荷与 PE 工具；「反连主机」页提供监听器、主机聚合、观测/证据浏览、载荷吊销与主机删除。
- MCP 工具组 `beacon` 暴露监听器、主机与证据查询；工具组 `exetools`（分组键保留以兼容 19 组契约）现已承载 `builder_*` 工具：配置 CRUD、`builder_build`（返回构建元数据，产物二进制请从控制台下载，MCP 二进制响应上限 256 KiB）、`builder_check`、构建历史、签发载荷、LLM 源码生成。
- 构建、轮换密钥、删除主机、吊销载荷等动作全部写入审计日志。

> 本功能仅用于经明确书面授权的安全演练与红队评估。请勿用于未授权目标。
