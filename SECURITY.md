# 安全策略 / Security Policy

## 1. 合法授权使用边界 / Authorized Use Only

**PHISHGUARD（fishtool）** 是一款自托管的企业钓鱼演练与安全意识培训平台，定位与 GoPhish 等安全评估工具一致。

- 本软件**仅限**在获得目标组织**明确书面授权**的前提下，用于安全意识培训、内部演练、红队评估及安全研究。
- **严禁**用于任何未授权的网络钓鱼、凭据窃取、恶意代码分发或其他违反法律法规的活动。
- 平台默认启用随机管理路径、管理员登录强制授权勾选及内置双语免责声明/数据隐私/AGPL-3.0 许可弹窗、单管理员凭据、`safeweb` 出站非公网阻断（其中大模型端点与载荷连通探测支持在系统设置中按需切换私网/仅公网策略）、同源校验与完整操作审计日志，以降低误配置与滥用风险。

> **English Notice**: PHISHGUARD (fishtool) is strictly intended for **authorized** enterprise security awareness training, phishing drills, and penetration testing with explicit written consent. Unauthorized use is strictly prohibited.

---

## 2. 漏洞反馈方式 / Reporting a Vulnerability

如果你在 PHISHGUARD 中发现了安全漏洞（例如鉴权绕过、SSRF/路径穿越、XSS、命令注入、凭据泄露等）：

1. **请勿**在公开 Issue、讨论区或 Pull Request 中直接披露漏洞细节或利用代码。
2. 请优先通过本仓库的 **GitHub Security Advisories（Private Vulnerability Reporting）** 提交私密漏洞报告：
   - 入口：`https://github.com/meeee11/fishtool/security/advisories/new`
3. 提交时请尽量附带：
   - 受影响的版本号（可通过 `fishtool -version` 获取）与部署形态（单二进制 / Docker / 反向代理配置）；
   - 最小复现步骤或概念验证（PoC）；
   - 预期影响范围与修复建议（如有）。

我们会尽快确认复现，并在修复完成后统筹发布安全更新与致谢说明。

---

## 3. 安全部署基线建议 / Hardening Recommendations

- **隔离网络暴露面**：管理控制台（默认 `:8080`）仅监听内网地址（`-addr 127.0.0.1:8080`），通过带 TLS 与访问控制的反向代理暴露，并显式配置 `-trusted-proxies`。
- **按需裁剪能力**：若不需要在线编译 EXE 载荷，优先使用精简镜像 `docker build -f deploy/Dockerfile --target runtime-slim`；MCP 服务默认保持关闭，开启时优先签发只读令牌并最小化工具组授权。
- **保护数据目录与主密钥**：妥善备份并严格限制 `data/`（含 `master.key`、`fishtool.db`）的文件权限；怀疑主密钥泄露时及时停服执行 `fishtool rotate-master-key`。
- **定期升级**：关注 `CHANGELOG.md` 中的安全修复，按文档说明备份后升级至最新稳定版本。
