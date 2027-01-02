# 安全策略 / Security Policy

## 1. 合法授权使用边界 / Authorized Use Only

**PHISHGUARD** 是一款自托管的企业钓鱼演练与安全意识培训平台，定位与 GoPhish 等安全评估工具一致。

- 本软件**仅限**在获得目标组织**明确书面授权**的前提下，用于安全意识培训、内部演练、红队评估及安全研究。
- **严禁**用于任何未授权的网络钓鱼、凭据窃取、恶意代码分发或其他违反法律法规的活动。
- 平台默认启用随机管理路径、登录强制授权确认、单管理员强口令（PBKDF2-SHA256 210,000 次迭代）、静态敏感凭据 AES-256-GCM 加密、`safeweb` 出站非公网阻断（大模型端点与连通探测可在系统设置中按需调整私网策略）、同源与 CSRF 校验以及完整操作审计日志，以降低误配置与滥用风险。

> **English Notice**: PHISHGUARD is strictly intended for **authorized** enterprise security awareness training, phishing drills, and penetration testing with explicit written consent. Unauthorized use is strictly prohibited.

---

## 2. 漏洞反馈方式 / Reporting a Vulnerability

如果你在 PHISHGUARD 中发现了安全漏洞（例如鉴权绕过、SSRF/路径穿越、XSS、命令注入、凭据泄露等）：

1. **请勿**在公开 Issue、讨论区或 Pull Request 中直接披露漏洞细节或利用代码。
2. 请优先通过本仓库的 **GitHub Security Advisories（Private Vulnerability Reporting）** 提交私密漏洞报告：
   - 入口：https://github.com/meeee11/phishguard/security/advisories/new
3. 提交时请尽量附带：
   - 受影响的版本号（可通过 `phishguard -version` 获取）与部署形态（单二进制 / Docker / 反向代理配置）；
   - 最小复现步骤或概念验证（PoC）；
   - 预期影响范围与修复建议（如有）。

我们会尽快确认复现，并在修复完成后统筹发布安全更新与致谢说明。

---

## 3. 安全部署基线建议 / Hardening Recommendations

- **隔离网络暴露面**：管理控制台（默认 `:8080`）仅监听内网地址（`-addr 127.0.0.1:8080`），通过带 TLS 与访问控制的反向代理暴露，并显式配置 `-trusted-proxies`（或原生配置 `-tls-cert` / `-tls-key`）。
- **按需裁剪与最小授权**：
  - 不需要在线编译 EXE 载荷时，优先使用精简镜像 `docker build -f deploy/Dockerfile --target runtime-slim`；
  - 内置 MCP 服务（8 组 / 123 工具）默认关闭，启用时优先签发只读令牌、最小化工具组授权，并保持「允许触发实际邮件投递（高风险）」关闭直至演练正式授权；
  - 控制台内置全局 AI Copilot 实行三层 fail-closed 策略（只读自动执行、写操作需人工点击确认、发信与删除永久拦截）。
- **善用封禁名单与凭据脱敏**：在 **系统设置 → 安全与过滤 → 封禁名单** 中将高管/免测/敏感邮箱加入「封禁邮箱」（发信自动跳过 + 表单/回连静默拦截），并在创建演练时按合规要求开启「提交时服务端不落盘真实密码」。
- **保护数据目录与主密钥**：妥善备份并严格限制 `data/`（含 `master.key`、`phishguard.db`、`backups/`、`beacon_keys/`）的文件权限；怀疑主密钥泄露时及时停服执行 `phishguard rotate-master-key`。
- **定期验证并升级**：关注 [CHANGELOG.md](CHANGELOG.md) 中的安全修复，使用经过 Ed25519 签名的 `.pgupdate` 更新包或最新 Release 备份后升级。
