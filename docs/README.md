# fishtool 文档 / 外部模型入口

本目录是 fishtool 的**全部文档**，也是**外部大模型（Claude / Cursor / agent 框架）操作本系统的唯一入口**。部署与运维说明、MCP 参考、面向自动化模型的配置剧本都在这里，无需到仓库其它位置再找。

> 产品功能与截图见仓库根目录 [README.md](../README.md)；若使用支持 Agent Skills 规范的 AI 客户端（Antigravity / Claude Code / Codex / Cursor 等），也可直接安装根目录 [skills/phishguard-mcp-ops/](../skills/phishguard-mcp-ops/SKILL.md)（见 [skills/README.md](../skills/README.md)）。本文档目录有意做成自包含：把这一整个目录连同**一个 MCP 访问令牌**交给模型，它就能完成配置与操作。

---

## 给外部模型：按这个顺序读

| 顺序 | 内容 | 用途 |
|---|---|---|
| 1 | `tools/list`（MCP 方法，不是文件） | 一次性拿到**当前实例实际暴露**的工具清单：工具名、描述、参数 schema。推荐使用 `{adminPath}/mcp?mode=compact`（仅暴露最多 6 个发现/组合入口，支持中英文排序搜索，节省 ~97% Token）与 `?groups=...` 收窄分组，另支持 `resources/list` 与 `prompts/list` |
| 2 | [agent-setup.md](agent-setup.md) | 从零把一台实例配到"可发演练"的**可执行剧本**：每一步的工具调用、断言、失败处理 |
| 3 | [mcp.md](mcp.md) | MCP 参考：端点与鉴权、协议面、工具组清单、错误契约、硬约束、排错 |
| 4 | [根 README 的「组织、人员与名单」章节](../README.md) | 目标身份的模型：一棵组织树（公司 → 部门）、一个人可有多条邮箱、归属是带时间范围的记录、名单可版本化并被演练绑定，以及"演练目标是加入时快照" |
| 5 | 按需：[scheduling.md](scheduling.md) · [custom-cpp-template.md](custom-cpp-template.md) · [postprocess-step-guide.md](postprocess-step-guide.md) · [backup-restore.md](backup-restore.md) · [api-contract.md](api-contract.md) | 发送与调度（批次/暂停恢复/自愈）语义 / 自定义 C++ 载荷模板 / 后处理步骤编写 / 备份与恢复 / HTTP API 契约（请求规则、响应类型、错误 Problem Details、幂等与并发） |
| 6 | 按需：[architecture-i18n-and-time.md](architecture-i18n-and-time.md) | 当前 i18n、错误契约、默认 UTC+8 时间表示、前后端统一类型生成与数据库结构规则 |

## 30 秒上手

前提（由人完成）：管理台「系统设置 → MCP」启用端点、勾选工具组、创建令牌。

```bash
# 1. 握手 + 看工具面（URL = 首启横幅里的 http://<host>:<port>/manage-<random> + /mcp）
curl -s http://127.0.0.1:8080/manage-xxxxxxxx/mcp \
  -H "Authorization: Bearer $FISHTOOL_MCP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}'

curl -s http://127.0.0.1:8080/manage-xxxxxxxx/mcp \
  -H "Authorization: Bearer $FISHTOOL_MCP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | jq '.result.tools[].name'

# 2. 确认连通与现状（一次聚合调用即可取代多项列表查询）
#    tools/call drill_overview {}

# 3. 配好"机器自身"的几项（全新实例只需一次）
#    settings_llm_get   { }                            -> 读私网策略（修改需在控制台）
#    llm_configs_create { "body": { ... } }            -> 建
#    llm_configs_probe  { "body": { "config_id": "<ID>" } } -> 探连通
#    llm_models_probe   { "body": { "config_id": "<ID>" } } -> 拉模型列表

# 4. 之后按 agent-setup.md 的剧本建 SMTP → 组织+人员(名单版本) → 场景 → 站点 → 演练
```

## 三条硬约束（模型必须遵守）

1. **发送目标只能是已获授权的演练名单。** 发送前用 `campaigns_targets_list` 核对；本系统是双用途安全工具，未授权使用被明令禁止（见根 README 的使用声明）。MCP 的发送能力由「系统设置 → MCP → 允许 AI 发送」控制，**默认关闭**：关闭时只能建草稿，启动/排程/重发/重试都会被服务端拒绝；开启即代表你授权 agent 在名单范围内自行发信。
2. **删除类工具必须显式 `confirm: true`**，且 ID 只能来自上一步工具的输出，禁止凭记忆拼写或拼接。缺失 `confirm` 的调用会被服务端直接拒答。
3. **不要绕过工具直接改数据库或配置文件。** 数据库通过 `schema.sql` 基线、`schema_migrations` 增量迁移与 `schema_stamp` 印章校验保障完整性，加密字段用主密钥加密——直改会破坏这些不变量。

## 排错

- 全部请求 404 → 端点未启用（系统设置 → MCP），或管理路径写错
- 401 → 令牌错误 / 已撤销 / 实例重建过：重新创建一枚
- 405 → 用了 GET/DELETE；本服务只接受 POST 的 JSON-RPC
- `-32602 unknown tool` → 工具名拼错，或所属工具组未在设置里勾选
- 想确认某个工具的确切参数 → 看 `tools/list` 里该工具的 `inputSchema`
- 业务失败看 `result.isError` + `content[0].text` 里的 problem `key`
- `disabled by the operator` → 发送开关未开（系统设置 → MCP）；`read-only token` → 用了只读令牌；`different arguments` → `command_id` 被复用到不同参数
