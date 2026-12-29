# 备份与恢复（phishguard）

phishguard 的全部运行时状态都在一个数据目录里（默认 `data/`，可用 `-data-dir` 改）。本文说明如何备份、迁移与恢复。

## 数据目录内容

| 文件 / 目录 | 作用 | 丢失后果 |
|---|---|---|
| `phishguard.db`（+ `-wal` / `-shm`） | SQLite 主库：活动、目标、模板、场景、人员库、审计日志、会话 | **全部业务数据丢失** |
| `master.key` | 敏感字段加密主密钥（SMTP 密码、DKIM 私钥、LLM API Key、Webhook 密钥、Cloudflare 固定隧道 Token） | 已存的上述加密凭据**无法解密**，需重新录入 |
| `beacon_keys/` | 信标 v4 加密回连的 ECDH P-256 密钥环目录（含活跃密钥指针 `active` 与私钥 PEM） | 已分发 v4 载荷的加密回连无法解密（新构建不受影响） |
| `builder_cache/` | 载荷构建 L0/L1 内容寻址磁盘缓存（可再生） | 仅首次重编需重跑 MinGW，无业务数据损失 |
| `payload_artifacts/` | 手动构建（`source=manual`）留存的可下载载荷产物 | 历史手动构建包无法再次下载（构建记录与配置仍在） |
| `config.toml` | 管理路径、时区配置（默认 `Asia/Shanghai` / UTC+8） | 管理路径变化（管理端 URL 改变） |
| `attachments/` | 附件与 EXE 构建引用的原料文件 | 附件无法下载、部分构建步骤失败 |
| `evidence/` | 信标回传的证据文件（截图等） | 历史截图丢失（DB 记录仍在） |
| `archives/` | 归档演练的服务器端 ZIP（事件、日志、证据与报告快照） | 归档演练无法从服务器副本恢复（可从已下载的 ZIP 上传恢复） |
| `site_assets/` | 站点资源（场景页引用的 `/assets/` 图片、字体、样式） | **全部站点资源 404**，场景页图片字体丢失 |
| `certs/` | 域名模式站点的上传证书与 ACME 缓存 | HTTPS 站点证书失效，需重传证书或等待 ACME 重新签发 |
| `geoip/` | 离线 IP 归属地数据库（ip2region `.xdb` 文件） | 归属地解析降级（可在控制台重新下载或离线上传） |
| `tools/` | 平台托管的辅助二进制工具（如按需安装的 `cloudflared`） | Cloudflare Quick / Named Tunnel 不可用（可在控制台重新下载安装） |
| `beacon_tls.pem` | 信标监听器自签 TLS 证书 | 自动重建（在途回连短暂中断） |
| `phishguard-*.log` | 运行日志（滚动保留 30 天） | 仅排障历史丢失 |

**关键点**：`master.key` 与数据库必须来自同一次备份。只恢复数据库而换了主密钥，所有加密字段（SMTP 密码、DKIM 私钥、LLM Key、Webhook 密钥与 Cloudflare 固定隧道 Token）将解密失败。

## 备份步骤

1. **停机备份（最简单、最安全）**：
   ```bash
   # 优雅停机（Ctrl+C 或信号），确认进程退出后：
   tar czf phishguard-backup-$(date +%Y%m%d).tar.gz data/
   # Docker 部署：数据在卷里
   docker run --rm -v phishguard-data:/data -v $PWD:/backup alpine \
     tar czf /backup/phishguard-backup.tar.gz /data
   ```

2. **在线备份（不能停机时）**：SQLite 处于 WAL 模式，直接拷贝 `phishguard.db` 可能拿到不一致快照。可直接在控制台「系统设置 → 运行概览」一键下载一致性 SQLite 数据库快照（`POST /api/settings/db/backup`），或在服务器使用 SQLite 自带的备份接口：
   ```bash
   sqlite3 data/phishguard.db ".backup 'phishguard.db.backup'"
   ```
   控制台运维面板同时支持配置审计日志/访问日志/事件归档/通知的数据留存天数（`auto_cleanup` **默认关闭**，绝不静默删除业务数据，后台默认仅执行无损 `PRAGMA optimize` / `incremental_vacuum` 与过期登录会话清理），并可按需手动执行留存清理与 `VACUUM` 压缩。
   再连同 `master.key`、`beacon_keys/`、`config.toml`、`attachments/`、`evidence/`、`archives/`、`site_assets/`、`certs/` 一起打包（这些均为静态文件，可直接在线拷贝）。

## 恢复步骤

1. 在目标机器准备空的 `data/` 目录（或全新部署后停机）；
2. 把备份解压 / 拷贝回 `data/`——**必须完整包含 `phishguard.db` + `master.key`**（建议连 `beacon_keys/`、`config.toml`、`attachments/`、`evidence/`、`archives/`、`site_assets/`、`certs/` 一并恢复）；
3. 启动服务：
   ```bash
   ./phishguard -data-dir data
   ```
4. 验证：用备份前的管理员凭据登录（管理路径也在备份的 `config.toml` 里）；抽查一条 SMTP 配置能否正常测试发送（验证主密钥配对）。

## 迁移到新机器与版本升级

等价于“恢复”：整目录拷贝 + 启动二进制。**数据库结构模型（统一基线 + 版本化增量迁移）**：数据库以 `schema.sql` 作为基线（写入 `schema_stamp` 完整性印章），并通过 `schema_migrations` 自动执行版本化增量升级（当前已包含 v1–v7，如演练编号、按部门路由、Payload Builder v4、运行时共享头文件等）；每次自动迁移前都会先创建一致性热备（`phishguard.db.pre-migrate-<时间戳>.bak`）并执行零写入预检。若检测到过旧（早于 `v2.17.0`）或损坏的库结构会拒绝启动以防数据错乱；跨大版本迁移请先整目录备份或通过导出的模板、场景、`.pgbundle` 素材包与演练归档快照迁移。

## 演练归档包（第二层备份）

归档（演练详情 → 归档）会把该演练的事件、发送日志 / 批次、流会话、构建审计、信标受害者、丢弃事件与证据文件打包成 `data/archives/campaign-*.zip`，**并从在线库剪枝**。归档包不是额外副本，而是这些行在系统里的唯一来源：

- **整目录备份必须包含 `archives/`**，否则恢复后的归档演练将无法打开（列表可见，恢复会报「服务器压缩包缺失」）；
- 归档演练的详情页可随时**下载 ZIP**；下载的 ZIP 与服务器副本内容相同，服务器副本丢失时可**上传恢复**（同一实例、同一演练 ID）；
- 删除演练会连同其服务器端 ZIP 一起删除，下载过的副本不受影响；
- 归档包内含 `manifest.json` 与逐文件 SHA-256，恢复前会完整校验；损坏的包会被拒绝，不会写入部分数据。

因此，对归档演练而言，「下载并异地保存 ZIP」是比整目录备份更细粒度、也更必要的保留手段。

## 修改与重置管理员密码

已登录管理员可直接在控制台侧栏点击「修改登录密码」（`POST /api/auth/change-password`），验证当前密码后更新哈希、签发新会话并撤销其他浏览器中的历史会话。MCP 不暴露改密工具。

若遗忘当前密码或需要服务器离线操作，由服务器操作员运行 Python 3 脚本（默认采用离线模式，先停止 phishguard 服务或容器）：

```bash
python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --confirm-stopped
```

需要在线修改时，用 `--online` 替代 `--confirm-stopped`：

```bash
python3 deploy/scripts/change-admin-password.py --data-dir /path/to/data --online
```

也可以用 `--db-path /path/to/phishguard.db` 直接指定数据库。脚本只使用 Python 标准库，交互输入不会回显，新密码至少 12 个字符；自动化运行可增加 `--password-stdin`，从标准输入读取一行密码。

脚本会在修改前通过 SQLite 备份接口在数据库旁创建 `phishguard.db.password-backup-<时间戳>`，随后在一个事务中更新密码哈希并撤销该管理员的全部活动会话。它不改变管理员用户名或状态，也不修改 `master.key` 和 schema 印章。离线和在线操作分别写入 `auth_password_changed_offline` / `auth_password_changed_online` 审计记录。

在线模式下，新密码立即用于后续登录；但已经进入进程缓存的旧会话可能继续使用最多 30 秒，正在进行的旧密码登录也可能与修改产生竞态。需要立即阻断全部旧会话时，必须使用离线模式。离线修改完成后重新启动服务，使用新密码登录。

## 注意事项

- **不要**只备份数据库文件而漏掉 `master.key` / `beacon_keys/`；
- WAL/SHM 临时文件不需要备份（恢复时自动重建）；
- 备份包含受害者数据（证据截图、主机信息）与演练凭据，按敏感数据管理其存放与保留期限；
- 建议备份频率与演练节奏一致（每次大型演练前强制一次）。
