package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"fishtool/internal/doctime"
	domainbeacon "fishtool/internal/domain/beacon"
	"fishtool/internal/secret"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

type (
	BeaconListener             = domainbeacon.Listener
	BeaconVictim               = domainbeacon.Victim
	BeaconVictimActivityCounts = domainbeacon.VictimActivityCounts
)

const (
	listenerCols        = `id, name, bind_addr, port, status, created_at, updated_at`
	victimActiveWindow  = 10 * time.Minute
	victimOfflineWindow = 24 * time.Hour
	victimLastSeenExpr  = `bv.last_seen_at`
	victimSelectColumns = `SELECT bv.id, bv.listener_id, bv.payload_id, bv.campaign_id, bv.target_id, bv.hostname, bv.username, bv.mac_address, bv.internal_ips, bv.public_ip, bv.os_version, bv.uptime, bv.screenshot_file, bv.screenshot_local, bv.socket_source_ip, bv.extra_data, bv.first_seen_at, bv.last_seen_at, bv.created_at, bv.updated_at`
	victimFromSQL       = ` FROM beacon_victims bv LEFT JOIN campaign_targets ct ON ct.id = bv.target_id`
)

func scanListener(r rowScanner) (BeaconListener, error) {
	var l BeaconListener
	return l, r.Scan(&l.ID, &l.Name, &l.BindAddr, &l.Port, &l.Status, &l.CreatedAt, &l.UpdatedAt)
}
func scanVictim(r rowScanner) (BeaconVictim, error) {
	var v BeaconVictim
	return v, r.Scan(&v.ID, &v.ListenerID, &v.PayloadID, &v.CampaignID, &v.TargetID, &v.Hostname, &v.Username,
		&v.MACAddress, &v.InternalIPs, &v.PublicIP, &v.OSVersion, &v.Uptime, &v.ScreenshotFile,
		&v.ScreenshotLocal, &v.SocketSourceIP, &v.ExtraJSON, &v.FirstSeenAt, &v.LastSeenAt, &v.CreatedAt, &v.UpdatedAt)
}
func (s *Store) SearchBeaconListeners(ctx context.Context, search string, limit int) ([]BeaconListener, error) {
	return searchLike(ctx, s.reader(ctx), "beacon_listeners", listenerCols, `status = 'running' DESC, created_at DESC, rowid DESC`, search, []string{"name", "bind_addr", "CAST(port AS TEXT)"}, limit, scanListener)
}
func (s *Store) ListListeners(ctx context.Context, search string, page, pageSize int) ([]BeaconListener, int, error) {
	return listLikePage(ctx, s.reader(ctx), "beacon_listeners", listenerCols, `created_at DESC, rowid DESC`, search, []string{"name", "bind_addr", "CAST(port AS TEXT)"}, page, pageSize, scanListener)
}
func (s *Store) GetListener(ctx context.Context, id string) (BeaconListener, error) {
	return getOne(ctx, s.reader(ctx), `SELECT `+listenerCols+` FROM beacon_listeners WHERE id = ?`, []any{id}, scanListener)
}
func (s *Store) ListRunningListeners(ctx context.Context) ([]BeaconListener, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT `+listenerCols+` FROM beacon_listeners WHERE status = 'running' ORDER BY created_at`, nil, scanListener)
}
func (s *Store) SetListenerStatus(ctx context.Context, id, status string) error {
	return wrapErr("set beacon listener status", execMustAffect(ctx, s.executor(ctx), `UPDATE beacon_listeners SET status=?, updated_at=? WHERE id=?`, status, doctime.Now(), id))
}
func (s *Store) CreateListener(ctx context.Context, l BeaconListener) (BeaconListener, error) {
	id, err := secret.Token(128)
	if err != nil {
		return BeaconListener{}, err
	}
	now := doctime.Now()
	l.ID, l.CreatedAt, l.UpdatedAt, l.Status, l.BindAddr = id, now, now, defaultStr(l.Status, "stopped"), defaultStr(l.BindAddr, "0.0.0.0")
	var out BeaconListener
	err = RunInTx(ctx, s.db, func(txCtx context.Context) error {
		if err := s.checkListenerPortFree(txCtx, l.Port, ""); err != nil {
			return err
		}
		var err error
		out, err = execRet(txCtx, s.executor(txCtx), l, "create beacon listener", `INSERT INTO beacon_listeners (`+listenerCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			l.ID, l.Name, l.BindAddr, l.Port, l.Status, l.CreatedAt, l.UpdatedAt)
		return err
	})
	return out, err
}
func (s *Store) UpdateListener(ctx context.Context, l BeaconListener) (BeaconListener, error) {
	l.UpdatedAt = doctime.Now()
	var out BeaconListener
	err := RunInTx(ctx, s.db, func(txCtx context.Context) error {
		if err := s.checkListenerPortFree(txCtx, l.Port, l.ID); err != nil {
			return err
		}
		var err error
		out, err = execMustRet(txCtx, s.executor(txCtx), l, "update beacon listener", `UPDATE beacon_listeners SET name=?, bind_addr=?, port=?, status=?, updated_at=? WHERE id=?`,
			l.Name, l.BindAddr, l.Port, l.Status, l.UpdatedAt, l.ID)
		return err
	})
	return out, err
}
func (s *Store) checkListenerPortFree(ctx context.Context, port int, excludeID string) error {
	if port <= 0 {
		return nil
	}
	type portCheck struct {
		q, op, msg string
		args       []any
	}
	checks := []portCheck{
		{`SELECT COUNT(*) FROM beacon_listeners WHERE port = ? AND id != ?`, "check listener port", "another beacon listener", []any{port, excludeID}},
		{`SELECT COUNT(*) FROM site_services WHERE serving_mode = 'port' AND port = ?`, "check listener port against sites", "a site service", []any{port}},
	}
	vhostHTTP, vhostTLS := 80, 443
	var rawVhost string
	if err := s.executor(ctx).QueryRowContext(ctx, `SELECT value FROM system_settings WHERE key = 'site_vhost_ports'`).Scan(&rawVhost); err == nil {
		var vp struct {
			HTTPPort int `json:"http_port"`
			TLSPort  int `json:"tls_port"`
		}
		if json.Unmarshal([]byte(rawVhost), &vp) == nil {
			if vp.HTTPPort >= 1 && vp.HTTPPort <= 65535 {
				vhostHTTP = vp.HTTPPort
			}
			if vp.TLSPort >= 1 && vp.TLSPort <= 65535 {
				vhostTLS = vp.TLSPort
			}
		}
	}
	if port == vhostHTTP || port == vhostTLS {
		checks = append(checks, portCheck{`SELECT COUNT(*) FROM site_services WHERE serving_mode = 'domain'`, "check listener port against vhost", "reserved for domain-mode sites", nil})
	}
	exec := s.executor(ctx)
	for _, c := range checks {
		if n, err := queryCount(ctx, exec, c.q, c.args...); err != nil {
			return fmt.Errorf("%s: %w", c.op, err)
		} else if n > 0 {
			return fmt.Errorf("%w: %d (%s)", store.ErrPortInUse, port, c.msg)
		}
	}
	return nil
}
func (s *Store) DeleteListener(ctx context.Context, id string) error {
	return RunInTx(ctx, s.db, func(txctx context.Context) error {
		exec := s.executor(txctx)
		if err := execOp(txctx, exec, "delete listener victims", `DELETE FROM beacon_victims WHERE listener_id = ?`, id); err != nil {
			return err
		}
		return execOp(txctx, exec, "delete beacon listener", `DELETE FROM beacon_listeners WHERE id = ?`, id)
	})
}
func victimFilterSQL(listenerID, search string) (string, []any) {
	var w whereBuilder
	w.eq("bv.listener_id", listenerID)
	w.like(search, "bv.hostname", "bv.username", "bv.mac_address", "bv.internal_ips", "bv.public_ip", "bv.os_version", "bv.payload_id", "bv.socket_source_ip", "ct.address", "ct.display_name")
	return w.sql(), w.args
}
func (s *Store) ListVictims(ctx context.Context, listenerID, search, activity string, page, pageSize int) ([]BeaconVictim, int, error) {
	where, args := victimFilterSQL(listenerID, search)
	now := util.Now()
	var aw string
	var aargs []any
	switch activity {
	case "active":
		aw, aargs = victimLastSeenExpr+` >= ?`, []any{doctime.New(now.Add(-victimActiveWindow))}
	case "offline":
		aw, aargs = victimLastSeenExpr+` >= ? AND `+victimLastSeenExpr+` < ?`, []any{doctime.New(now.Add(-victimOfflineWindow)), doctime.New(now.Add(-victimActiveWindow))}
	case "history":
		aw, aargs = victimLastSeenExpr+` < ?`, []any{doctime.New(now.Add(-victimOfflineWindow))}
	}
	if aw != "" {
		if where == "" {
			where = ` WHERE ` + aw
		} else {
			where += ` AND ` + aw
		}
		args = append(args, aargs...)
	}
	fromSQL := ` FROM beacon_victims bv`
	if search != "" {
		fromSQL = victimFromSQL
	}
	orderBy := resolveOrderBy(ctx, map[string]string{
		"last_seen_at": "bv.last_seen_at", "first_seen_at": "bv.first_seen_at", "hostname": "bv.hostname",
		"username": "bv.username", "public_ip": "bv.public_ip", "os_version": "bv.os_version", "created_at": "bv.created_at",
	}, "bv.rowid", "bv.last_seen_at DESC, bv.rowid DESC")
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*)`+fromSQL+where, victimSelectColumns+fromSQL+where+` ORDER BY `+orderBy, args, page, pageSize, scanVictim)
}
func (s *Store) CountVictimActivity(ctx context.Context, listenerID, search string) (BeaconVictimActivityCounts, error) {
	where, args := victimFilterSQL(listenerID, search)
	now, ls, fromSQL := util.Now(), victimLastSeenExpr, ` FROM beacon_victims bv`
	if search != "" {
		fromSQL = victimFromSQL
	}
	activeCut, offCut := doctime.New(now.Add(-victimActiveWindow)), doctime.New(now.Add(-victimOfflineWindow))
	var c BeaconVictimActivityCounts
	var maxSeen int64
	if err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT COALESCE(SUM(CASE WHEN `+ls+` >= ? THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN `+ls+` >= ? AND `+ls+` < ? THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN `+ls+` < ? THEN 1 ELSE 0 END), 0), COALESCE(MAX(`+ls+`), 0)`+fromSQL+where,
		append([]any{activeCut, offCut, activeCut, offCut}, args...)...).Scan(&c.Active, &c.Offline, &c.History, &maxSeen); err != nil {
		return BeaconVictimActivityCounts{}, err
	}
	if inst, ok := doctime.FromMillis(maxSeen); ok {
		c.LastSeenAt = inst
	}
	return c, nil
}
func (s *Store) ListenerHostCounts(ctx context.Context) (map[string]int, error) {
	out, err := queryMap[string, int](ctx, s.reader(ctx), `SELECT listener_id, COUNT(*) FROM beacon_victims GROUP BY listener_id`)
	return out, wrapErr("count victims per listener", err)
}
func (s *Store) GetVictim(ctx context.Context, id string) (BeaconVictim, error) {
	return getOne(ctx, s.reader(ctx), victimSelectColumns+` FROM beacon_victims bv WHERE bv.id = ?`, []any{id}, scanVictim)
}
func (s *Store) CreateVictim(ctx context.Context, v BeaconVictim) (BeaconVictim, error) {
	id, err := secret.Token(128)
	if err != nil {
		return BeaconVictim{}, err
	}
	now := doctime.Now()
	v.ID, v.FirstSeenAt, v.LastSeenAt, v.CreatedAt, v.UpdatedAt = id, now, now, now, now
	return execRet(ctx, s.executor(ctx), v, "create beacon victim",
		`INSERT INTO beacon_victims (id, listener_id, payload_id, campaign_id, target_id, hostname, username, mac_address, internal_ips, public_ip, os_version, uptime, screenshot_file, screenshot_local, socket_source_ip, extra_data, first_seen_at, last_seen_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		v.ID, v.ListenerID, v.PayloadID, v.CampaignID, v.TargetID, v.Hostname, v.Username, v.MACAddress,
		v.InternalIPs, v.PublicIP, v.OSVersion, v.Uptime, v.ScreenshotFile, v.ScreenshotLocal,
		v.SocketSourceIP, v.ExtraJSON, v.FirstSeenAt, v.LastSeenAt, v.CreatedAt, v.UpdatedAt)
}
func (s *Store) DeleteVictim(ctx context.Context, id string) ([]string, error) {
	var orphans []string
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		payloadID, err := queryScalar[string](ctx, exec, `SELECT payload_id FROM beacon_victims WHERE id = ?`, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("delete beacon victim: %w", err)
		}
		if err := execOp(ctx, exec, "delete beacon victim", `DELETE FROM beacon_victims WHERE id = ?`, id); err != nil {
			return err
		}
		if payloadID == "" {
			return nil
		}
		if n, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM beacon_victims WHERE payload_id != '' AND payload_id = ?`, payloadID); err != nil {
			return fmt.Errorf("count remaining victims for payload: %w", err)
		} else if n == 0 {
			orphans = []string{payloadID}
		}
		return nil
	})
	return orphans, err
}
func (s *Store) DeleteVictimsByIDs(ctx context.Context, ids []string) ([]string, int, error) {
	if len(ids) == 0 {
		return nil, 0, nil
	}
	var payloadIDs []string
	deleted := 0
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		stmt, err := exec.PrepareContext(ctx, `SELECT payload_id FROM beacon_victims WHERE id = ?`)
		if err != nil {
			return fmt.Errorf("prepare victim lookup: %w", err)
		}
		defer stmt.Close()
		del, err := exec.PrepareContext(ctx, `DELETE FROM beacon_victims WHERE id = ?`)
		if err != nil {
			return fmt.Errorf("prepare victim delete: %w", err)
		}
		defer del.Close()
		for _, id := range ids {
			var payloadID string
			if err := stmt.QueryRowContext(ctx, id).Scan(&payloadID); errors.Is(err, sql.ErrNoRows) {
				continue
			} else if err != nil {
				return fmt.Errorf("lookup victim %s: %w", id, err)
			}
			if _, err := del.ExecContext(ctx, id); err != nil {
				return fmt.Errorf("delete victim %s: %w", id, err)
			}
			deleted++
			payloadIDs = append(payloadIDs, payloadID)
		}
		if payloadIDs = uniqueNonEmpty(payloadIDs); len(payloadIDs) == 0 {
			return nil
		}
		stillPinned := make(map[string]struct{}, len(payloadIDs))
		if err := chunkStrings(payloadIDs, addTargetsBatchSize, func(chunk []string) error {
			part, err := querySet(ctx, exec, `SELECT DISTINCT payload_id FROM beacon_victims WHERE payload_id != '' AND payload_id IN (`+placeholders(len(chunk))+`)`, toAnySlice(chunk)...)
			if err != nil {
				return err
			}
			for pid := range part {
				stillPinned[pid] = struct{}{}
			}
			return nil
		}); err != nil {
			return fmt.Errorf("check remaining victims for payloads: %w", err)
		}
		orphans := make([]string, 0, len(payloadIDs))
		for _, pid := range payloadIDs {
			if _, pinned := stillPinned[pid]; !pinned {
				orphans = append(orphans, pid)
			}
		}
		payloadIDs = orphans
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return payloadIDs, deleted, nil
}
func (s *Store) DeleteAllVictims(ctx context.Context) ([]string, error) {
	var payloadIDs []string
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		var err error
		if payloadIDs, err = queryStrings(ctx, exec, `SELECT DISTINCT payload_id FROM beacon_victims WHERE payload_id != ''`); err != nil {
			return fmt.Errorf("list victim payloads: %w", err)
		}
		return execOp(ctx, exec, "delete all beacon victims", `DELETE FROM beacon_victims`)
	})
	return payloadIDs, err
}
func (s *Store) ListReferencedScreenshotFiles(ctx context.Context) (map[string]struct{}, error) {
	out, err := querySet(ctx, s.reader(ctx), `SELECT DISTINCT screenshot_file FROM beacon_victims WHERE screenshot_file != ''`)
	return out, wrapErr("list referenced screenshot files", err)
}
