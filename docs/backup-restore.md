# 备份、恢复、升级与运维维护

本文档涵盖 PHISHGUARD 运行期 `data/` 目录清单、SQLite 热备与恢复、Ed25519 签名 `.pgupdate` 原地升级、主密钥轮换、演练冷存储归档以及离线重置管理员密码。

---

## 1. `data/` 运行期目录清单

| 路径 | 重要性 | 说明 |
| :--- | :---: | :--- |
| `data/phishguard.db`（及 `-wal` / `-shm`） | **核心必备份** | SQLite 主数据库（组织、演练、模板、场景、日志、封禁名单、配置等） |
| `data/master.key` | **核心必备份** | 32 字节 AES-256-GCM 主密钥；**丢失后数据库中全部加密凭据将无法解密** |
| `data/config.toml` | **核心必备份** | 随机管理路径 `admin_path`、时区 `timezone` 与 `guard_max_buckets` |
| `data/attachments/` | 建议备份 | 上传的静态附件文件 |
| `data/site_assets/` | 建议备份 | 落地站点静态托管资源 |
| `data/beacon_keys/` | 建议备份 | 载荷加密回连 ECDH P-256 密钥环 |
| `data/evidence/` | 建议备份 | 反连采集证据内容寻址存储（`blobs/<aa>/<bb>/<sha256>`） |
| `data/archives/` | 建议备份 | 演练冷存储归档 ZIP 包 |
| `data/certs/` | 按需备份 | 落地站点及 ACME TLS 证书 |
| `data/backups/` | 自动生成 | `.pgupdate` 升级前自动保留的最近 5 份 SQLite 热备（`pre-update-*.db`） |
| `data/updates/` | 临时/记录 | 待安装 `.pgupdate` 暂存与最近升级记录（`last_update.json`） |
| `data/geoip/` / `data/builder_cache/` / `data/payload_artifacts/` | 可重建 | 离线 GeoIP 库与载荷构建缓存 |

> ⚠️ **备份原则**：`phishguard.db` 与 `master.key` 必须成对妥善保管，并设置仅运行用户可读权限（如 `chmod 600`）。

---

## 2. 数据库备份、整理与恢复

### 在线一致性热备（推荐，无需停服）
- **控制台入口**：**系统设置 → 运行与维护 → 运行概览 → 数据库运维与备份 → 下载备份 (.db)**；
- **API 端点**：`POST <admin_path>/api/settings/db/backup`；
- 底层使用 SQLite `VACUUM INTO` 生成单文件一致性快照（自动合并 WAL），下载为 `phishguard-backup-YYYYMMDD-HHMMSS.db`。

### 空间整理与数据保留
- **整理空间**：控制台点击 **整理空间**（`POST /api/settings/db/vacuum`）执行增量回收（`PRAGMA incremental_vacuum`）并汇报释放字节数。
- **数据保留策略**：**系统设置 → 运行与维护 → 运行概览 → 数据保留策略**（`GET/PUT /api/settings/retention`、`POST /api/settings/retention/run`）：
  - `auto_cleanup` **默认关闭**（后台仅每小时清理超过 24 小时宽限期的过期登录会话，绝不静默删业务日志）；
  - 默认保留天数：审计日志 `365` 天（7–3650）、站点访问日志 `180` 天（7–3650）、站内通知 `30` 天（1–365）。

### 离线完整备份与恢复
1. 停止 `phishguard` 进程，确保 WAL 落盘并无残余锁；
2. 打包整个 `data/` 目录（或单独备份 `phishguard.db` + `master.key` + `config.toml` 及上述资产目录）；
3. 恢复时先停止服务，清空目标 `data/phishguard.db-wal` 与 `-shm` 残留文件，放回备份的 `phishguard.db` 与对应的 `master.key` 后启动即可。

---

## 3. Ed25519 签名离线原地升级（`.pgupdate`）

适用于内网或断网部署的单文件原地升级（容器环境或设置 `PHISHGUARD_DISABLE_SELF_UPDATE=1` 时自动禁用，容器环境请通过重建镜像升级）：

### 制作与验签 `.pgupdate` 更新包（构建机操作，切勿泄露私钥）

```bash
# 1. 生成 Ed25519 签名密钥对（仅需一次）
cd backend
go run ./cmd/packupdate -gen-key -priv-out update-signing.key -pub-out update-signing.pub

# 2. 将编译好的目标平台二进制打包并签名
go run ./cmd/packupdate \
  -binary ../dist/phishguard-linux-amd64 \
  -version 2.19.1 -os linux -arch amd64 \
  -priv-key update-signing.key \
  -notes "安全修复与性能优化"

# 3. 验证离线包完整性与签名
go run ./cmd/packupdate -verify phishguard-2.19.1-linux-amd64.pgupdate -pub-key update-signing.pub
```

### 在控制台应用升级
1. 进入 **系统设置 → 系统更新**，配置信任的 Ed25519 公钥（优先级：编译期内嵌公钥 > 环境变量 `PHISHGUARD_UPDATE_PUBKEY` > 系统设置）；
2. 上传 `.pgupdate`（上限 160 MiB，系统自动验签、校验平台与 SHA-256 并执行新二进制探针自检）；
3. 输入当前管理员密码确认升级：系统会先在 `data/backups/` 自动生成 SQLite 热备（保留最新 5 份），随后原子替换二进制并平滑重启（若通过 systemd 等外部守护进程托管，可设 `PHISHGUARD_EXTERNAL_SUPERVISOR=1` 由守护进程拉起）。

---

## 4. 主密钥轮换（`rotate-master-key`）

怀疑 `data/master.key` 泄露或按企业合规周期要求轮换主密钥时，请**先停止服务**再执行：

```bash
./phishguard rotate-master-key -data-dir ./data
# 若数据库路径自定义：
./phishguard rotate-master-key -data-dir ./data -db-path /path/to/phishguard.db
```

- 命令会加独占文件锁（`.rotate.lock`）与数据库独占事务，重加密全部敏感字段（含 `notification_webhooks` 等系统配置中的加密密钥）；
- 旧密钥会备份为 `data/master.key.old`，确认启动正常且各项集成可用后请安全销毁旧密钥副本。

---

## 5. 演练冷存储归档与素材包迁移

- **演练冷归档**：仅限 `completed` / `cancelled` 演练；调用 `POST /api/campaigns/{id}/archive` 将演练全部表行、CSV 导出、PDF 报告与证据打包为 `format_version: 1` ZIP（写入 `data/archives/`，强校验所有 SHA-256 后再清理活表数据并回收空间）。可下载保存或随时通过 `POST /api/campaigns/{id}/restore` 原样恢复。
- **素材包（`.pgbundle`）**：`GET /api/campaigns/{id}/bundle` 导出「邮件模板 + 场景 + 附件 + 站点静态资源」，自动剥离全部目标、凭据、密钥与遥测，便于跨环境安全复用。

---

## 6. 离线 / 应急重置管理员密码

遗忘管理员密码时，使用仓库与发布包内置的零依赖 Python 3 脚本（密码长度要求 12–1024 位，使用 PBKDF2-SHA256 210,000 次迭代，会自动先备份数据库、撤销全部历史会话并写入审计日志）：

```bash
# 推荐：停服后离线重置
python3 deploy/scripts/change-admin-password.py --data-dir ./data --confirm-stopped

# 从标准输入非交互式读取密码
printf '%s' "$NEW_ADMIN_PASS" | python3 deploy/scripts/change-admin-password.py --data-dir ./data --confirm-stopped --password-stdin

# 无法停服时支持在线模式（--online）
python3 deploy/scripts/change-admin-password.py --data-dir ./data --online
```
