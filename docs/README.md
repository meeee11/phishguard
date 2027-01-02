# PHISHGUARD 文档总入口 / 外部模型指南

本目录汇总 PHISHGUARD 的**全部技术与运维文档**，同时也是**外部 AI 模型（Claude / Cursor / Codex / Antigravity 及自建 Agent 框架）操作本系统的唯一文档入口**。

> 产品定位与界面截图见根目录 [README.md](../README.md)（英文版见 [README_EN.md](../README_EN.md)）。若客户端支持 Agent Skills 规范，可直接安装 [skills/phishguard-mcp-ops/](../skills/phishguard-mcp-ops/SKILL.md)（说明见 [skills/README.md](../skills/README.md)）。本目录自包含：将本目录连同**一枚 MCP 访问令牌**交给外部模型，即可完成从零筹备到复盘的完整操作。

---

## 给外部模型：推荐阅读顺序

| 顺序 | 内容 | 用途 |
| :--- | :--- | :--- |
| 1 | `tools/list`（MCP 方法） | 获取**当前实例实际暴露**的工具名、描述与 `inputSchema`。强烈推荐使用 `{adminPath}/mcp?mode=compact`（仅直出 2 个发现/调用元工具 + 最多 4 个高频组合工具，支持中英文同义词搜索）并配合 `?groups=...` 收窄分组，同时支持 `resources/list`（4 份内置指南）与 `prompts/list`（3 套提示词） |
| 2 | [agent-setup.md](agent-setup.md) | 从零把一台实例筹备到「可发演练」并完成复盘的**可执行 7 步剧本** |
| 3 | [mcp.md](mcp.md) | 内置 MCP 服务端权威参考：端点与鉴权、**8 工具组 / 123 工具**、Compact 模式、控制台全局 Copilot 三层策略、错误契约与排错 |
| 4 | [README.md#1-组织树人员库与演练名单](../README.md#1-组织树人员库与演练名单) | 目标身份模型：统一组织树（`org_units`）、人员与多邮箱（`people` / `person_addresses`）、时间窗归属（`memberships`）、扁平化**演练名单**（`rosters` / `roster_members`）以及演练目标入池快照冻结 |
| 5 | 按需：[scheduling.md](scheduling.md) · [agent-builder.md](agent-builder.md) · [backup-restore.md](backup-restore.md) · [api-contract.md](api-contract.md) | 发送调度与发送池路由语义 / C++17 载荷工作区与加密回连遥测 / 备份、升级、主密钥轮换与改密 / HTTP 管理 API 契约与类型生成 |
| 6 | 按需：[architecture-i18n-and-time.md](architecture-i18n-and-time.md) | 双语错误契约、UTC 毫秒与默认 UTC+8 时间规则、SQLite 基线与前端架构约定 |

---

## 30 秒接入 MCP

前提（由管理员在控制台完成）：进入 **系统设置 → AI 与 MCP → MCP 代理服务**，启用 MCP 端点、按需勾选工具组并创建 Bearer 访问令牌。

```bash
# 1. 握手（URL = 首启横幅中的 http://<host>:<port>/manage-<random> + /mcp）
curl -s "http://127.0.0.1:8080/manage-xxxxxxxx/mcp?mode=compact" \
  -H "Authorization: Bearer $PHISHGUARD_MCP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}'

# 2. 查看精简模式工具面（含 mcp_search_tools / mcp_invoke_tool + 核心组合工具）
curl -s "http://127.0.0.1:8080/manage-xxxxxxxx/mcp?mode=compact" \
  -H "Authorization: Bearer $PHISHGUARD_MCP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | jq '.result.tools[].name'

# 3. 一次调用摸清平台就绪态、资产与近期演练
#    tools/call drill_overview {}
```

---

## 三条硬约束（外部模型必须遵守）

1. **发送目标严格限定在已获书面授权的演练名单内**。发信前须经 `campaigns_targets_list` 与 `campaigns_precheck` 核对；MCP 发信能力由控制台 **「系统设置 → AI 与 MCP → MCP 代理服务 → 允许触发实际邮件投递（高风险）」**（`allow_sending`）控制，**默认关闭**：关闭时仅允许筹备草稿与只读验证，任何启动、发信、测试发信、重发、重试或向运行中演练加目标都会被服务端直接拒绝。
2. **删除与不可逆状态变更工具必须显式传入 `confirm: true`**，且目标 ID 必须来自上一步工具的真实返回，严禁凭记忆拼接。
3. **不要绕过工具直接修改 SQLite 数据库或 `config.toml`**。敏感字段由主密钥 AES-256-GCM 加密，数据库通过统一 `schema.sql` 与 `schema_stamp` 校验完整性，直接改库可能破坏不变量。

---

## 常见排错速查

| 现象 | 原因与处理 |
| :--- | :--- |
| 全部请求返回 `404` | MCP 端点未启用（系统设置 → AI 与 MCP → MCP 代理服务），或随机管理路径拼错 |
| 返回 `401` | Bearer 令牌无效、已撤销，或实例已重建：重新签发一枚令牌 |
| 返回 `403` | 请求携带了跨源 `Origin` 请求头（Streamable HTTP 要求同源或省略 `Origin`） |
| 返回 `405` | 使用了 `GET`/`DELETE`；本服务仅接受 `POST` JSON-RPC 2.0 |
| `-32602 unknown tool` | 工具名拼错、所属工具组未启用，或使用了 `?groups=` 收窄范围 |
| `disabled by the operator` | 管理员未开启 `allow_sending`（允许触发实际邮件投递） |
| `read-only token` | 当前令牌为只读令牌，无法调用写操作工具 |
| `different arguments` | 复用同一个 `command_id` 传入了不同参数，请为新操作生成新的 `command_id` |
