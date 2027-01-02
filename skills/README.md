# PHISHGUARD Agent Skills

本目录存放面向 AI 编码/运维代理（Antigravity、Claude Code、Codex、Cursor 等支持 [Agent Skills](https://agentskills.io/) 规范的客户端）的标准操作技能包，与仓库根下的 MCP 文档（[docs/mcp.md](../docs/mcp.md)、[docs/agent-setup.md](../docs/agent-setup.md)）配套使用。

## 包含的 Skill

| Skill | 路径 | 用途 |
| :--- | :--- | :--- |
| `phishguard-mcp-ops` | [`phishguard-mcp-ops/SKILL.md`](phishguard-mcp-ops/SKILL.md) | 通过 PHISHGUARD 内置 MCP 服务（8 工具组 / 123 工具）安全、规范地筹备、校验、投递与复盘钓鱼演练（含 7 步 SOP、模板变量白名单、多页场景流转契约、落地站点 `bind_addr`/`public_url` 决策矩阵、SMTP 规范与全量 MCP 工具契约） |

## 如何使用 / 安装

按你使用的 AI 客户端，将 `skills/phishguard-mcp-ops/` 整个目录复制到对应的技能目录即可：

- **Antigravity / 通用项目级技能**：复制到项目的 `.agents/skills/phishguard-mcp-ops/`（或全局 `~/.agents/skills/phishguard-mcp-ops/`）
- **Claude Code**：复制到 `.claude/skills/phishguard-mcp-ops/`（或全局 `~/.claude/skills/phishguard-mcp-ops/`）
- **Cursor**：复制到 `.cursor/skills/phishguard-mcp-ops/`（或全局 `~/.cursor/skills/phishguard-mcp-ops/`）
- **其他不支持自动发现 Skill 的外部大模型**：直接把 [`phishguard-mcp-ops/SKILL.md`](phishguard-mcp-ops/SKILL.md) 与 `references/` 目录中的 Markdown 文档作为系统提示或上下文提供给模型。

> 提示：使用前需由管理员在 PHISHGUARD 控制台 **系统设置 → AI 与 MCP → MCP 代理服务** 启用端点、按需勾选工具组并创建 Bearer 令牌；默认关闭「允许触发实际邮件投递（高风险）」，仅允许筹备草稿与无损探活。
