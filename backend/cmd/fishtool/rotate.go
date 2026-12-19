package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fishtool/internal/api/shared"
	"fishtool/internal/crypto"
	"fishtool/internal/secret"
	"fishtool/internal/service/notification"
	"fishtool/internal/store/sqlite"

	_ "modernc.org/sqlite"
)

func runRotateMasterKey(args []string) int {
	fs := flag.NewFlagSet("rotate-master-key", flag.ExitOnError)
	dataDir := fs.String("data-dir", "data", "directory holding master.key and the database")
	dbPath := fs.String("db-path", "", "SQLite database path; defaults to <data-dir>/fishtool.db")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "参数错误: %v\n", err)
		return 2
	}
	failUnchanged := func(format string, a ...any) int {
		fmt.Fprintf(os.Stderr, "\n"+format+"\n数据库与 master.key 均未改动。\n", a...)
		return 1
	}

	resolvedDB := *dbPath
	if resolvedDB == "" {
		resolvedDB = filepath.Join(*dataDir, "fishtool.db")
	}
	fmt.Printf("轮换 master key\n数据目录: %s\n数据库:   %s\n", filepath.Clean(*dataDir), filepath.Clean(resolvedDB))

	// Guard against running rotation while the server is active or concurrently rotating.
	lockPath := filepath.Join(*dataDir, ".rotate.lock")
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法获取轮换锁 %s（可能已有轮换进程运行中）: %v\n", lockPath, err)
		return 1
	}
	_, _ = fmt.Fprintf(lockFile, "%d\n", os.Getpid())
	_ = lockFile.Close()
	defer os.Remove(lockPath)
	if _, err := os.Stat(resolvedDB + "-wal"); err == nil {
		if walInfo, serr := os.Stat(resolvedDB + "-wal"); serr == nil && walInfo.Size() > 0 {
			fmt.Fprintln(os.Stderr, "警告: 检测到非空 SQLite WAL 文件，请确认 fishtool 主服务已完全停止后再执行轮换。")
		}
	}

	oldKey, err := crypto.LoadMasterKey(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取当前 master.key 失败: %v\n", err)
		return 1
	}
	newToken, err := secret.Token(256)
	if err != nil || len(newToken) < 32 || strings.Trim(newToken, "0") == "" {
		fmt.Fprintf(os.Stderr, "生成新密钥失败: %v\n", err)
		return 1
	}
	oldSvc, newSvc := shared.NewSecretService(oldKey), shared.NewSecretService(crypto.DeriveKeyFromToken(newToken))

	sep := "?"
	if strings.Contains(resolvedDB, "?") {
		sep = "&"
	}
	db, err := sql.Open("sqlite", resolvedDB+sep+"_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return failUnchanged("打开数据库失败: %v", err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return failUnchanged("开启事务失败: %v", err)
	}
	defer tx.Rollback()

	rotated := 0
	for _, sc := range shared.SecretColumns() {
		n, err := rotateRowsTx(tx, fmt.Sprintf("SELECT id, %s FROM %s WHERE %s <> ''", sc.Column, sc.Table, sc.Column), nil,
			fmt.Sprintf("UPDATE %s SET %s = ? WHERE id = ?", sc.Table, sc.Column), oldSvc, newSvc, sc.Label, sc.Table, false)
		if err != nil {
			return failUnchanged("轮换 %s.%s 失败: %v", sc.Table, sc.Column, err)
		}
		rotated += n
		fmt.Printf("  %-36s %d 行已重加密\n", sc.Table+"."+sc.Column, n)
	}
	n, err := rotateNotificationWebhooksTx(tx, oldSvc, newSvc)
	if err != nil {
		return failUnchanged("轮换 system_settings Webhook 密钥失败: %v", err)
	}
	rotated += n
	fmt.Printf("  %-36s %d 项已重加密\n", "system_settings.webhook_secrets", n)

	n, err = rotateRowsTx(tx, `SELECT key, value_json FROM system_settings WHERE key LIKE ? AND value_json <> ''`,
		[]any{sqlite.SiteCFTunnelTokenKeyPrefix + "%"}, `UPDATE system_settings SET value_json = ? WHERE key = ?`,
		oldSvc, newSvc, shared.LabelSiteCFTunnelToken, "site_cf_tunnel", true)
	if err != nil {
		return failUnchanged("轮换 system_settings Cloudflare 隧道 Token 失败: %v", err)
	}
	rotated += n
	fmt.Printf("  %-36s %d 项已重加密\n", "system_settings.cf_tunnel_tokens", n)

	newKeyTmp, err := stageMasterKeyFiles(*dataDir, newToken)
	if err != nil {
		return failUnchanged("预写新密钥文件失败: %v", err)
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(newKeyTmp)
		_ = os.Remove(filepath.Join(*dataDir, "master.key.old"))
		return failUnchanged("提交数据库事务失败: %v", err)
	}
	if rotated == 0 {
		fmt.Println("  没有已加密的行(空库或尚未录入凭据),仍将更换密钥文件")
	}
	if err := os.Rename(newKeyTmp, filepath.Join(*dataDir, "master.key")); err != nil {
		fmt.Fprintf(os.Stderr, "\n更换 master.key 失败: %v\n数据库已用新密钥重加密，新密钥已安全保存在 %s ——\n请勿重启服务，手动将 master.key.new 重命名为 master.key 即可完成切换。\n", err, newKeyTmp)
		return 1
	}
	fmt.Printf("\n完成: %d 项密文已重加密,master.key 已更换。\n提示: 旧密钥备份 %s 确认服务正常启动后请尽快安全删除。\n", rotated, filepath.Join(*dataDir, "master.key.old"))
	return 0
}

func sealAndVerify(newSvc *shared.SecretService, plain, label, ctxName string) (string, error) {
	reEnc, err := newSvc.Encrypt(plain, label)
	if err != nil {
		return "", fmt.Errorf("encrypt %s: %w", ctxName, err)
	}
	if back, err := newSvc.Decrypt(reEnc, label); err != nil || back != plain {
		return "", fmt.Errorf("verify %s failed under new key", ctxName)
	}
	return reEnc, nil
}

func rotateRowsTx(tx *sql.Tx, selectSQL string, args []any, updateSQL string, oldSvc, newSvc *shared.SecretService, label, scope string, trimVal bool) (int, error) {
	var updates [][2]string
	err := func() error {
		rows, err := tx.Query(selectSQL, args...)
		if err != nil {
			return fmt.Errorf("read rows: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, enc string
			if err := rows.Scan(&id, &enc); err != nil {
				return fmt.Errorf("scan row: %w", err)
			}
			if trimVal {
				if enc = strings.TrimSpace(enc); enc == "" {
					continue
				}
			}
			ctxName := fmt.Sprintf("%s id=%s", scope, id)
			plain, err := oldSvc.Decrypt(enc, label)
			if err != nil {
				return fmt.Errorf("decrypt %s (label=%s): %w", ctxName, label, err)
			}
			reEnc, err := sealAndVerify(newSvc, plain, label, ctxName)
			if err != nil {
				return err
			}
			updates = append(updates, [2]string{id, reEnc})
		}
		return rows.Err()
	}()
	if err != nil {
		return 0, err
	}
	for _, u := range updates {
		if _, err := tx.Exec(updateSQL, u[1], u[0]); err != nil {
			return 0, fmt.Errorf("update %s id=%s: %w", scope, u[0], err)
		}
	}
	return len(updates), nil
}

func rotateOneWebhookSecret(oldSvc, newSvc *shared.SecretService, secretEnc, legacyPlain *string, ctxName string) (bool, error) {
	var plain string
	var err error
	switch {
	case strings.TrimSpace(*secretEnc) != "":
		if plain, err = oldSvc.Decrypt(strings.TrimSpace(*secretEnc), shared.LabelNotificationWebhook); err != nil {
			return false, fmt.Errorf("decrypt %s: %w", ctxName, err)
		}
	case strings.TrimSpace(*legacyPlain) != "":
		plain = strings.TrimSpace(*legacyPlain)
	default:
		return false, nil
	}
	reEnc, err := sealAndVerify(newSvc, plain, shared.LabelNotificationWebhook, ctxName)
	if err != nil {
		return false, err
	}
	*secretEnc, *legacyPlain = reEnc, ""
	return true, nil
}

func rotateSettingJSON(tx *sql.Tx, key string, dst any, apply func() (int, error)) (int, error) {
	var raw string
	err := tx.QueryRow(`SELECT value_json FROM system_settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && strings.TrimSpace(raw) == "") {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", key, err)
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	n, err := apply()
	if err != nil || n == 0 {
		return n, err
	}
	updated, err := json.Marshal(dst)
	if err != nil {
		return 0, fmt.Errorf("marshal %s: %w", key, err)
	}
	if _, err := tx.Exec(`UPDATE system_settings SET value_json = ? WHERE key = ?`, string(updated), key); err != nil {
		return 0, fmt.Errorf("update %s: %w", key, err)
	}
	return n, nil
}

func rotateNotificationWebhooksTx(tx *sql.Tx, oldSvc, newSvc *shared.SecretService) (int, error) {
	var multi notification.StoredNotificationWebhooks
	n1, err := rotateSettingJSON(tx, notification.WebhooksSettingKey, &multi, func() (int, error) {
		count := 0
		for _, it := range []struct {
			name string
			ch   *notification.StoredWebhookChannel
		}{
			{notification.ChannelFeishu, &multi.Feishu}, {notification.ChannelWeCom, &multi.WeCom},
			{notification.ChannelDingTalk, &multi.DingTalk}, {notification.ChannelWebhook, &multi.Webhook},
		} {
			ok, err := rotateOneWebhookSecret(oldSvc, newSvc, &it.ch.SecretEnc, &it.ch.Secret, "notification_webhooks."+it.name)
			if err != nil {
				return 0, err
			}
			if ok {
				count++
			}
		}
		return count, nil
	})
	if err != nil {
		return 0, err
	}
	var feishu notification.StoredFeishuSetting
	n2, err := rotateSettingJSON(tx, notification.FeishuSettingKey, &feishu, func() (int, error) {
		ok, err := rotateOneWebhookSecret(oldSvc, newSvc, &feishu.SecretEnc, &feishu.Secret, notification.FeishuSettingKey)
		if err != nil || !ok {
			return 0, err
		}
		return 1, nil
	})
	return n1 + n2, err
}

func stageMasterKeyFiles(dataDir, newToken string) (string, error) {
	keyPath := filepath.Join(dataDir, "master.key")
	backup, err := os.ReadFile(keyPath)
	if err != nil {
		return "", fmt.Errorf("read current key for backup: %w", err)
	}
	writeSync := func(p string, data []byte) error {
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
		if err != nil {
			return err
		}
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
	if err := writeSync(filepath.Join(dataDir, "master.key.old"), backup); err != nil {
		return "", fmt.Errorf("write backup: %w", err)
	}
	tmp := keyPath + ".new"
	return tmp, writeSync(tmp, []byte(newToken))
}
