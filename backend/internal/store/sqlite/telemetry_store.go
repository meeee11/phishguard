package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
)

// ---- Sequence window ----

func (s *Store) ClaimSeqWindow(ctx context.Context, payloadID string, session [8]byte, seq uint64) (model.SeqWindow, bool, bool, error) {
	var out model.SeqWindow
	var fresh, valid bool
	if payloadID == "" || seq == 0 {
		return out, false, false, nil
	}
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		cur := model.SeqWindow{}
		var maxSeq, bitmap int64
		err := exec.QueryRowContext(txCtx, `SELECT max_seq, bitmap FROM payload_seq_windows WHERE payload_id=? AND session_id=?`, payloadID, session[:]).Scan(&maxSeq, &bitmap)
		rowExists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if rowExists {
			cur = model.SeqWindow{MaxSeq: uint64(maxSeq), Bitmap: uint64(bitmap)}
		}
		next, isFresh, ok := cur.Accept(seq)
		if !ok {
			return nil
		}
		valid = true
		if !isFresh {
			out = cur
			return nil
		}
		now := doctime.Now()
		if rowExists {
			if err := execOp(txCtx, exec, "update seq window", `UPDATE payload_seq_windows SET max_seq=?, bitmap=?, updated_at=? WHERE payload_id=? AND session_id=?`,
				int64(next.MaxSeq), int64(next.Bitmap), now, payloadID, session[:]); err != nil {
				return err
			}
		} else {
			if err := execOp(txCtx, exec, "insert seq window", `INSERT INTO payload_seq_windows (payload_id, session_id, max_seq, bitmap, updated_at) VALUES (?, ?, ?, ?, ?)`,
				payloadID, session[:], int64(next.MaxSeq), int64(next.Bitmap), now); err != nil {
				return err
			}
		}
		out = next
		fresh = true
		return nil
	})
	return out, fresh, valid, err
}

// ---- Runs / observations ----

func (s *Store) GetOrCreateRun(ctx context.Context, run model.PayloadRun) (model.PayloadRun, error) {
	now := doctime.Now()
	if !run.StartedAt.Valid() {
		run.StartedAt = now
	}
	if !run.ReceivedAt.Valid() {
		run.ReceivedAt = now
	}
	var out model.PayloadRun
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		err := exec.QueryRowContext(txCtx,
			`SELECT id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at FROM payload_runs WHERE payload_id=? AND session_id=?`,
			run.PayloadID, run.SessionID).Scan(&out.ID, &out.PayloadID, &out.ListenerID, &out.HostID, &out.SessionID, &out.SourceIP, &out.ClientVersion, &out.StartedAt, &out.ReceivedAt, &out.CreatedAt)
		if err == nil {
			srcIP := run.SourceIP
			if srcIP == "" {
				srcIP = out.SourceIP
			}
			if _, uerr := exec.ExecContext(txCtx, `UPDATE payload_runs SET received_at=?, source_ip=? WHERE id=?`, now, srcIP, out.ID); uerr == nil {
				out.ReceivedAt = now
				out.SourceIP = srcIP
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := ensureID(&run.ID); err != nil {
			return err
		}
		run.CreatedAt = now
		out = run
		return execOp(txCtx, exec, "insert payload run",
			`INSERT INTO payload_runs (id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			run.ID, run.PayloadID, run.ListenerID, run.HostID, run.SessionID, run.SourceIP, run.ClientVersion, run.StartedAt, run.ReceivedAt, run.CreatedAt)
	})
	return out, err
}

func (s *Store) SetRunHost(ctx context.Context, runID, hostID string) error {
	return wrapErr("set run host", execMustAffect(ctx, s.executor(ctx), `UPDATE payload_runs SET host_id=? WHERE id=?`, hostID, runID))
}

func scanObservation(r rowScanner) (model.Observation, error) {
	var o model.Observation
	err := r.Scan(&o.ID, &o.RunID, &o.PayloadID, &o.HostID, &o.Instance, &o.ModuleType, &o.SchemaVersion, &o.DataJSON, &o.CapturedAt, &o.CreatedAt)
	return o, err
}

func (s *Store) InsertObservation(ctx context.Context, o model.Observation) error {
	if err := ensureID(&o.ID); err != nil {
		return err
	}
	now := doctime.Now()
	if !o.CapturedAt.Valid() {
		o.CapturedAt = now
	}
	o.CreatedAt = now
	return execOp(ctx, s.executor(ctx), "insert observation",
		`INSERT INTO payload_observations (id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.ID, o.RunID, o.PayloadID, o.HostID, o.Instance, o.ModuleType, o.SchemaVersion, o.DataJSON, o.CapturedAt, o.CreatedAt)
}

func (s *Store) ListObservationsByPayload(ctx context.Context, payloadID string) ([]model.Observation, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at FROM payload_observations WHERE payload_id=? ORDER BY created_at DESC, rowid DESC`, []any{payloadID}, scanObservation)
}

func (s *Store) ListObservationsByHost(ctx context.Context, hostID string, limit int) ([]model.Observation, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	return queryAll(ctx, s.reader(ctx), `SELECT id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at FROM payload_observations WHERE host_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?`, []any{hostID, limit}, scanObservation)
}

func (s *Store) ListObservationsByRun(ctx context.Context, runID string) ([]model.Observation, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at FROM payload_observations WHERE run_id=? ORDER BY created_at DESC, rowid DESC`, []any{runID}, scanObservation)
}

func scanRun(r rowScanner) (model.PayloadRun, error) {
	var p model.PayloadRun
	err := r.Scan(&p.ID, &p.PayloadID, &p.ListenerID, &p.HostID, &p.SessionID, &p.SourceIP, &p.ClientVersion, &p.StartedAt, &p.ReceivedAt, &p.CreatedAt)
	return p, err
}

const runEnrichedSelect = `SELECT pr.id, pr.payload_id, pr.listener_id, pr.host_id, pr.session_id, pr.source_ip, pr.client_version, pr.started_at, pr.received_at, pr.created_at,
	COALESCE(h.hostname,''), COALESCE(h.username,''), COALESCE(h.domain,''), COALESCE(h.os_version,''),
	COALESCE(ip.target_label,''), COALESCE(ip.campaign_id,''), COALESCE(ip.artifact_filename,''),
	(SELECT COUNT(*) FROM payload_observations po WHERE po.run_id = pr.id),
	(SELECT COUNT(*) FROM evidence_links el WHERE el.run_id = pr.id)
	FROM payload_runs pr
	LEFT JOIN beacon_hosts h ON h.id = pr.host_id
	LEFT JOIN issued_payloads ip ON ip.payload_id = pr.payload_id`

func scanRunEnriched(r rowScanner) (model.PayloadRun, error) {
	var p model.PayloadRun
	err := r.Scan(
		&p.ID, &p.PayloadID, &p.ListenerID, &p.HostID, &p.SessionID, &p.SourceIP, &p.ClientVersion, &p.StartedAt, &p.ReceivedAt, &p.CreatedAt,
		&p.Hostname, &p.Username, &p.Domain, &p.OSVersion,
		&p.TargetLabel, &p.CampaignID, &p.ArtifactFilename,
		&p.ObservationCount, &p.EvidenceCount,
	)
	return p, err
}

func (s *Store) GetRun(ctx context.Context, id string) (model.PayloadRun, error) {
	return getOne(ctx, s.reader(ctx), runEnrichedSelect+` WHERE pr.id=?`, []any{id}, scanRunEnriched)
}

func (s *Store) ListRunsByPayload(ctx context.Context, payloadID string) ([]model.PayloadRun, error) {
	return queryAll(ctx, s.reader(ctx), runEnrichedSelect+` WHERE pr.payload_id=? ORDER BY pr.received_at DESC, pr.rowid DESC`, []any{payloadID}, scanRunEnriched)
}

func (s *Store) ListRunsByHost(ctx context.Context, hostID string, limit int) ([]model.PayloadRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return queryAll(ctx, s.reader(ctx), runEnrichedSelect+` WHERE pr.host_id=? ORDER BY pr.received_at DESC, pr.rowid DESC LIMIT ?`, []any{hostID, limit}, scanRunEnriched)
}

// ---- Hosts & identities ----

const hostCols = `id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at`

func scanHost(r rowScanner) (model.Host, error) {
	var h model.Host
	err := r.Scan(&h.ID, &h.Fingerprint, &h.Hostname, &h.Username, &h.Domain, &h.OSVersion, &h.MACAddresses, &h.InternalIPs, &h.PublicIP, &h.FirstSeenAt, &h.LastSeenAt, &h.CheckinCount, &h.CreatedAt, &h.UpdatedAt)
	return h, err
}

func preferHostValue(newVal, oldVal string) string {
	nv := strings.TrimSpace(newVal)
	if nv == "" || (nv == "Unknown" && strings.TrimSpace(oldVal) != "") {
		return oldVal
	}
	return newVal
}

func mergeHostFields(existing model.Host, patch model.Host) model.Host {
	out := existing
	out.Hostname = preferHostValue(patch.Hostname, existing.Hostname)
	out.Username = preferHostValue(patch.Username, existing.Username)
	out.Domain = preferHostValue(patch.Domain, existing.Domain)
	out.OSVersion = preferHostValue(patch.OSVersion, existing.OSVersion)
	out.MACAddresses = preferHostValue(patch.MACAddresses, existing.MACAddresses)
	out.InternalIPs = preferHostValue(patch.InternalIPs, existing.InternalIPs)
	out.PublicIP = preferHostValue(patch.PublicIP, existing.PublicIP)
	return out
}

func (s *Store) GetHost(ctx context.Context, id string) (model.Host, error) {
	h, err := getOne(ctx, s.reader(ctx), `SELECT `+hostCols+` FROM beacon_hosts WHERE id = ?`, []any{id}, scanHost)
	if err != nil {
		return h, wrapErr("get host", err)
	}
	return h, nil
}

func (s *Store) GetHostByIdentity(ctx context.Context, kind, valueHash string) (model.Host, bool, error) {
	h, err := getOne(ctx, s.reader(ctx), `SELECT h.id, h.fingerprint, h.hostname, h.username, h.domain, h.os_version, h.mac_addresses, h.internal_ips, h.public_ip, h.first_seen_at, h.last_seen_at, h.checkin_count, h.created_at, h.updated_at FROM beacon_hosts h JOIN host_identities i ON i.host_id = h.id WHERE i.kind = ? AND i.value_hash = ?`,
		[]any{kind, valueHash}, scanHost)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return model.Host{}, false, nil
		}
		return model.Host{}, false, wrapErr("get host by identity", err)
	}
	return h, true, nil
}

func (s *Store) CreateHost(ctx context.Context, h model.Host) (model.Host, error) {
	now := doctime.Now()
	var out model.Host
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		existing, err := getOne(txCtx, exec, `SELECT `+hostCols+` FROM beacon_hosts WHERE fingerprint = ?`, []any{h.Fingerprint}, scanHost)
		if err == nil {
			merged := mergeHostFields(existing, h)
			merged.CheckinCount = existing.CheckinCount + 1
			merged.LastSeenAt = now
			merged.UpdatedAt = now
			if err := execOp(txCtx, exec, "update host",
				`UPDATE beacon_hosts SET hostname=?, username=?, domain=?, os_version=?, mac_addresses=?, internal_ips=?, public_ip=?, last_seen_at=?, checkin_count=?, updated_at=? WHERE id=?`,
				merged.Hostname, merged.Username, merged.Domain, merged.OSVersion, merged.MACAddresses, merged.InternalIPs, merged.PublicIP, merged.LastSeenAt, merged.CheckinCount, merged.UpdatedAt, merged.ID); err != nil {
				return err
			}
			out = merged
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := ensureID(&h.ID); err != nil {
			return err
		}
		h.FirstSeenAt, h.LastSeenAt, h.CreatedAt, h.UpdatedAt = now, now, now, now
		if h.CheckinCount <= 0 {
			h.CheckinCount = 1
		}
		if err := execOp(txCtx, exec, "insert host",
			`INSERT INTO beacon_hosts (id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			h.ID, h.Fingerprint, h.Hostname, h.Username, h.Domain, h.OSVersion, h.MACAddresses, h.InternalIPs, h.PublicIP, h.FirstSeenAt, h.LastSeenAt, h.CheckinCount, h.CreatedAt, h.UpdatedAt); err != nil {
			return err
		}
		out = h
		return nil
	})
	return out, err
}

func (s *Store) UpdateHostSeen(ctx context.Context, id string, patch model.Host, now doctime.Instant) (model.Host, error) {
	var out model.Host
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		existing, err := getOne(txCtx, exec, `SELECT `+hostCols+` FROM beacon_hosts WHERE id = ?`, []any{id}, scanHost)
		if err != nil {
			return err
		}
		merged := mergeHostFields(existing, patch)
		merged.CheckinCount = existing.CheckinCount + 1
		merged.LastSeenAt = now
		merged.UpdatedAt = now
		if err := execOp(txCtx, exec, "update host",
			`UPDATE beacon_hosts SET hostname=?, username=?, domain=?, os_version=?, mac_addresses=?, internal_ips=?, public_ip=?, last_seen_at=?, checkin_count=?, updated_at=? WHERE id=?`,
			merged.Hostname, merged.Username, merged.Domain, merged.OSVersion, merged.MACAddresses, merged.InternalIPs, merged.PublicIP, merged.LastSeenAt, merged.CheckinCount, merged.UpdatedAt, merged.ID); err != nil {
			return err
		}
		out = merged
		return nil
	})
	return out, err
}

func (s *Store) BindHostIdentity(ctx context.Context, id model.HostIdentity) error {
	now := doctime.Now()
	first, last := id.FirstSeen, id.LastSeen
	if !first.Valid() {
		first = now
	}
	if !last.Valid() {
		last = now
	}
	return wrapErr("bind host identity", execOp(ctx, s.executor(ctx), "bind host identity",
		`INSERT INTO host_identities (kind, value_hash, host_id, first_seen_at, last_seen_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(kind, value_hash) DO UPDATE SET last_seen_at=excluded.last_seen_at WHERE host_identities.host_id = excluded.host_id`,
		id.Kind, id.ValueHash, id.HostID, first, last))
}

func (s *Store) ListHostIdentityHashes(ctx context.Context, hostID, kind string) ([]string, error) {
	return queryStrings(ctx, s.reader(ctx), `SELECT value_hash FROM host_identities WHERE host_id = ? AND kind = ?`, hostID, kind)
}

func (s *Store) UpsertHostLink(ctx context.Context, link model.HostPayloadLink) (bool, model.HostPayloadLink, error) {
	now := doctime.Now()
	if !link.FirstSeenAt.Valid() {
		link.FirstSeenAt = now
	}
	if !link.LastSeenAt.Valid() {
		link.LastSeenAt = now
	}
	if link.CheckinCount <= 0 {
		link.CheckinCount = 1
	}
	var first bool
	var out model.HostPayloadLink
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var checkins int
		err := exec.QueryRowContext(txCtx, `SELECT checkin_count FROM host_payload_links WHERE host_id=? AND payload_id=?`, link.HostID, link.PayloadID).Scan(&checkins)
		if err == nil {
			if err := execOp(txCtx, exec, "touch host link",
				`UPDATE host_payload_links SET last_seen_at=?, checkin_count=checkin_count+1, campaign_id=COALESCE(NULLIF(?,''), campaign_id), target_id=COALESCE(NULLIF(?,''), target_id), target_label=COALESCE(NULLIF(?,''), target_label) WHERE host_id=? AND payload_id=?`,
				now, link.CampaignID, link.TargetID, link.TargetLabel, link.HostID, link.PayloadID); err != nil {
				return err
			}
			link.CheckinCount = checkins + 1
			link.LastSeenAt = now
			if link.CampaignID == "" {
				_ = exec.QueryRowContext(txCtx, `SELECT campaign_id, target_id, target_label, first_seen_at FROM host_payload_links WHERE host_id=? AND payload_id=?`, link.HostID, link.PayloadID).Scan(&link.CampaignID, &link.TargetID, &link.TargetLabel, &link.FirstSeenAt)
			}
			out = link
			first = false
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := execOp(txCtx, exec, "insert host link",
			`INSERT INTO host_payload_links (host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			link.HostID, link.PayloadID, link.CampaignID, link.TargetID, link.TargetLabel, link.FirstSeenAt, link.LastSeenAt, link.CheckinCount); err != nil {
			return err
		}
		out = link
		first = true
		return nil
	})
	return first, out, err
}

func (s *Store) mergeHostIntoTx(txCtx context.Context, exec sqlExecutor, targetID, sourceID string, requireBoth bool) (model.Host, error) {
	dst, derr := getOne(txCtx, exec, `SELECT `+hostCols+` FROM beacon_hosts WHERE id=?`, []any{targetID}, scanHost)
	if derr != nil && requireBoth {
		return model.Host{}, ErrNotFound
	}
	src, serr := getOne(txCtx, exec, `SELECT `+hostCols+` FROM beacon_hosts WHERE id=?`, []any{sourceID}, scanHost)
	if serr != nil && requireBoth {
		return model.Host{}, ErrNotFound
	}
	if serr != nil && !errors.Is(serr, ErrNotFound) {
		return model.Host{}, serr
	}
	if derr != nil && !errors.Is(derr, ErrNotFound) {
		return model.Host{}, derr
	}
	links, err := queryAll(txCtx, exec, `SELECT host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count FROM host_payload_links WHERE host_id=?`, []any{sourceID}, func(r rowScanner) (model.HostPayloadLink, error) {
		var l model.HostPayloadLink
		err := r.Scan(&l.HostID, &l.PayloadID, &l.CampaignID, &l.TargetID, &l.TargetLabel, &l.FirstSeenAt, &l.LastSeenAt, &l.CheckinCount)
		return l, err
	})
	if err != nil {
		return model.Host{}, err
	}
	for _, l := range links {
		var tCheck int
		terr := exec.QueryRowContext(txCtx, `SELECT checkin_count FROM host_payload_links WHERE host_id=? AND payload_id=?`, targetID, l.PayloadID).Scan(&tCheck)
		if terr == nil {
			if _, err := exec.ExecContext(txCtx, `UPDATE host_payload_links SET checkin_count=checkin_count+?, last_seen_at=MAX(last_seen_at, ?), first_seen_at=MIN(first_seen_at, ?) WHERE host_id=? AND payload_id=?`,
				l.CheckinCount, l.LastSeenAt, l.FirstSeenAt, targetID, l.PayloadID); err != nil {
				return model.Host{}, err
			}
			if _, err := exec.ExecContext(txCtx, `DELETE FROM host_payload_links WHERE host_id=? AND payload_id=?`, sourceID, l.PayloadID); err != nil {
				return model.Host{}, err
			}
		} else if errors.Is(terr, sql.ErrNoRows) {
			if _, err := exec.ExecContext(txCtx, `UPDATE host_payload_links SET host_id=? WHERE host_id=? AND payload_id=?`, targetID, sourceID, l.PayloadID); err != nil {
				return model.Host{}, err
			}
		} else {
			return model.Host{}, terr
		}
	}
	for _, q := range []string{
		`UPDATE payload_runs SET host_id=? WHERE host_id=?`,
		`UPDATE payload_observations SET host_id=? WHERE host_id=?`,
		`UPDATE evidence_links SET host_id=? WHERE host_id=?`,
		`UPDATE host_identities SET host_id=? WHERE host_id=?`,
	} {
		if _, err := exec.ExecContext(txCtx, q, targetID, sourceID); err != nil {
			return model.Host{}, err
		}
	}
	var merged model.Host
	if serr == nil {
		if derr == nil {
			merged = mergeHostFields(src, dst)
			merged.ID = dst.ID
			merged.Fingerprint = dst.Fingerprint
			merged.CreatedAt = dst.CreatedAt
			merged.FirstSeenAt = dst.FirstSeenAt
			merged.LastSeenAt = dst.LastSeenAt
			merged.CheckinCount = dst.CheckinCount + src.CheckinCount
			if src.FirstSeenAt.Valid() && (!dst.FirstSeenAt.Valid() || src.FirstSeenAt.Time.Before(dst.FirstSeenAt.Time)) {
				merged.FirstSeenAt = src.FirstSeenAt
			}
			if src.LastSeenAt.Valid() && (!dst.LastSeenAt.Valid() || src.LastSeenAt.Time.After(dst.LastSeenAt.Time)) {
				merged.LastSeenAt = src.LastSeenAt
			}
			merged.UpdatedAt = doctime.Now()
			if err := execOp(txCtx, exec, "merge host",
				`UPDATE beacon_hosts SET hostname=?, username=?, domain=?, os_version=?, mac_addresses=?, internal_ips=?, public_ip=?, first_seen_at=?, last_seen_at=?, checkin_count=?, updated_at=? WHERE id=?`,
				merged.Hostname, merged.Username, merged.Domain, merged.OSVersion, merged.MACAddresses, merged.InternalIPs, merged.PublicIP, merged.FirstSeenAt, merged.LastSeenAt, merged.CheckinCount, merged.UpdatedAt, targetID); err != nil {
				return model.Host{}, err
			}
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM beacon_hosts WHERE id=?`, sourceID); err != nil {
			return model.Host{}, err
		}
	}
	return merged, nil
}

func (s *Store) RebindHost(ctx context.Context, fromHostID, toHostID, _ string) error {
	if fromHostID == "" || toHostID == "" || fromHostID == toHostID {
		return nil
	}
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.mergeHostIntoTx(txCtx, s.executor(txCtx), toHostID, fromHostID, false)
		return err
	})
}

func (s *Store) MergeHosts(ctx context.Context, targetID, sourceID string) (model.Host, error) {
	if targetID == sourceID {
		return model.Host{}, store.ErrHostMergeSame
	}
	var out model.Host
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		merged, err := s.mergeHostIntoTx(txCtx, s.executor(txCtx), targetID, sourceID, true)
		if err != nil {
			return err
		}
		out = merged
		return nil
	})
	return out, err
}

func (s *Store) DeleteHost(ctx context.Context, id string) ([]string, error) {
	var rels []string
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if _, err := getOne(txCtx, exec, `SELECT id FROM beacon_hosts WHERE id=?`, []any{id}, scanString); err != nil {
			return ErrNotFound
		}
		type refCount struct {
			sha   string
			count int
		}
		refs, err := queryAll(txCtx, exec, `SELECT blob_sha256, COUNT(*) FROM evidence_links WHERE host_id=? GROUP BY blob_sha256`, []any{id}, func(r rowScanner) (refCount, error) {
			var rc refCount
			return rc, r.Scan(&rc.sha, &rc.count)
		})
		if err != nil {
			return err
		}
		for _, rc := range refs {
			if _, err := exec.ExecContext(txCtx, `UPDATE evidence_blobs SET ref_count = MAX(0, ref_count - ?) WHERE sha256 = ?`, rc.count, rc.sha); err != nil {
				return err
			}
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM evidence_links WHERE host_id=?`, id); err != nil {
			return err
		}
		orphans, err := collectZeroRefBlobsTx(txCtx, exec)
		if err != nil {
			return err
		}
		for _, b := range orphans {
			rels = append(rels, b.RelPath)
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM host_payload_links WHERE host_id=?`, id); err != nil {
			return err
		}
		if _, err := exec.ExecContext(txCtx, `UPDATE payload_runs SET host_id='' WHERE host_id=?`, id); err != nil {
			return err
		}
		if _, err := exec.ExecContext(txCtx, `UPDATE payload_observations SET host_id='' WHERE host_id=?`, id); err != nil {
			return err
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM host_identities WHERE host_id=?`, id); err != nil {
			return err
		}
		if _, err := exec.ExecContext(txCtx, `DELETE FROM beacon_hosts WHERE id=?`, id); err != nil {
			return err
		}
		return nil
	})
	return rels, err
}

func collectZeroRefBlobsTx(ctx context.Context, exec sqlExecutor) ([]model.EvidenceBlob, error) {
	blobs, err := queryAll(ctx, exec, `SELECT sha256, size_bytes, mime_type, rel_path, ref_count, created_at FROM evidence_blobs WHERE ref_count <= 0 ORDER BY sha256`, nil, func(r rowScanner) (model.EvidenceBlob, error) {
		var b model.EvidenceBlob
		err := r.Scan(&b.SHA256, &b.SizeBytes, &b.MimeType, &b.RelPath, &b.RefCount, &b.CreatedAt)
		return b, err
	})
	if err != nil {
		return nil, err
	}
	if len(blobs) == 0 {
		return nil, nil
	}
	if _, err := exec.ExecContext(ctx, `DELETE FROM evidence_blobs WHERE ref_count <= 0`); err != nil {
		return nil, err
	}
	return blobs, nil
}
func (s *Store) ListHostPayloadLinks(ctx context.Context, hostID string) ([]model.HostPayloadLink, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT hl.host_id, hl.payload_id, hl.campaign_id, hl.target_id, hl.target_label, COALESCE(ip.status,''), hl.first_seen_at, hl.last_seen_at, hl.checkin_count FROM host_payload_links hl LEFT JOIN issued_payloads ip ON ip.payload_id = hl.payload_id WHERE hl.host_id=? ORDER BY hl.last_seen_at DESC`, []any{hostID}, func(r rowScanner) (model.HostPayloadLink, error) {
		var l model.HostPayloadLink
		err := r.Scan(&l.HostID, &l.PayloadID, &l.CampaignID, &l.TargetID, &l.TargetLabel, &l.PayloadStatus, &l.FirstSeenAt, &l.LastSeenAt, &l.CheckinCount)
		return l, err
	})
}

// ---- Evidence CAS ----

const evidenceSelect = `SELECT l.id, l.payload_id, l.run_id, l.host_id, l.campaign_id, l.category, l.name, b.rel_path, b.mime_type, b.size_bytes, l.blob_sha256, l.pinned, l.received_at, l.created_at FROM evidence_links l JOIN evidence_blobs b ON b.sha256 = l.blob_sha256`

func scanEvidence(r rowScanner) (model.Evidence, error) {
	var e model.Evidence
	var pinned int
	err := r.Scan(&e.ID, &e.PayloadID, &e.RunID, &e.HostID, &e.CampaignID, &e.Category, &e.Name, &e.StorageName, &e.ContentType, &e.SizeBytes, &e.SHA256, &pinned, &e.ReceivedAt, &e.CreatedAt)
	e.Pinned = pinned != 0
	return e, err
}

func (s *Store) InsertEvidenceBlobAndLink(ctx context.Context, blob model.EvidenceBlob, link model.EvidenceLink) error {
	now := doctime.Now()
	if !blob.CreatedAt.Valid() {
		blob.CreatedAt = now
	}
	if !link.ReceivedAt.Valid() {
		link.ReceivedAt = now
	}
	if !link.CreatedAt.Valid() {
		link.CreatedAt = now
	}
	if err := ensureID(&link.ID); err != nil {
		return err
	}
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "upsert evidence blob",
			`INSERT INTO evidence_blobs (sha256, size_bytes, mime_type, rel_path, ref_count, created_at) VALUES (?, ?, ?, ?, 1, ?) ON CONFLICT(sha256) DO UPDATE SET ref_count = ref_count + 1`,
			blob.SHA256, blob.SizeBytes, blob.MimeType, blob.RelPath, blob.CreatedAt); err != nil {
			return err
		}
		return execOp(txCtx, exec, "insert evidence link",
			`INSERT INTO evidence_links (id, payload_id, run_id, host_id, campaign_id, category, name, blob_sha256, pinned, received_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			link.ID, link.PayloadID, link.RunID, link.HostID, link.CampaignID, link.Category, link.Name, link.BlobSHA256, boolInt(link.Pinned), link.ReceivedAt, link.CreatedAt)
	})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) GetEvidence(ctx context.Context, id string) (model.Evidence, bool, error) {
	e, err := getOne(ctx, s.reader(ctx), evidenceSelect+` WHERE l.id = ?`, []any{id}, scanEvidence)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return model.Evidence{}, false, nil
		}
		return model.Evidence{}, false, err
	}
	return e, true, nil
}

func (s *Store) ListEvidenceByPayload(ctx context.Context, payloadID string) ([]model.Evidence, error) {
	return queryAll(ctx, s.reader(ctx), evidenceSelect+` WHERE l.payload_id=? ORDER BY l.received_at DESC, l.rowid DESC`, []any{payloadID}, scanEvidence)
}

func (s *Store) ListEvidenceByHost(ctx context.Context, hostID string) ([]model.Evidence, error) {
	return queryAll(ctx, s.reader(ctx), evidenceSelect+` WHERE l.host_id=? ORDER BY l.received_at DESC, l.rowid DESC`, []any{hostID}, scanEvidence)
}

func (s *Store) ListEvidenceByRun(ctx context.Context, runID string) ([]model.Evidence, error) {
	return queryAll(ctx, s.reader(ctx), evidenceSelect+` WHERE l.run_id=? ORDER BY l.received_at DESC, l.rowid DESC`, []any{runID}, scanEvidence)
}

const (
	maxEvidenceGlobalBytes    = int64(2 << 30)
	maxPinnedPerCampaignFiles = 50
	maxPinnedPerCampaignBytes = int64(512 << 20)
	maxPinnedGlobalFiles      = 500
	maxPinnedGlobalBytes      = int64(4 << 30)
)

func (s *Store) SetEvidencePinned(ctx context.Context, id string, pinned bool) error {
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var campaignID, payloadID string
		var sizeBytes int64
		var currentlyPinned int
		err := exec.QueryRowContext(txCtx,
			`SELECT l.campaign_id, l.payload_id, b.size_bytes, l.pinned FROM evidence_links l JOIN evidence_blobs b ON b.sha256=l.blob_sha256 WHERE l.id=?`,
			id).Scan(&campaignID, &payloadID, &sizeBytes, &currentlyPinned)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if (currentlyPinned != 0) == pinned {
			return nil
		}
		if pinned {
			var gFiles int
			var gBytes int64
			if err := exec.QueryRowContext(txCtx, `SELECT COUNT(*), COALESCE(SUM(b.size_bytes),0) FROM evidence_links l JOIN evidence_blobs b ON b.sha256=l.blob_sha256 WHERE l.pinned=1`).Scan(&gFiles, &gBytes); err != nil {
				return err
			}
			if gFiles+1 > maxPinnedGlobalFiles || gBytes+sizeBytes > maxPinnedGlobalBytes {
				return store.ErrEvidencePinnedLimit
			}
			if campaignID != "" {
				var cFiles int
				var cBytes int64
				if err := exec.QueryRowContext(txCtx, `SELECT COUNT(*), COALESCE(SUM(b.size_bytes),0) FROM evidence_links l JOIN evidence_blobs b ON b.sha256=l.blob_sha256 WHERE l.pinned=1 AND l.campaign_id=?`, campaignID).Scan(&cFiles, &cBytes); err != nil {
					return err
				}
				if cFiles+1 > maxPinnedPerCampaignFiles || cBytes+sizeBytes > maxPinnedPerCampaignBytes {
					return store.ErrEvidencePinnedLimit
				}
			} else if payloadID != "" {
				var pFiles int
				var pBytes int64
				if err := exec.QueryRowContext(txCtx, `SELECT COUNT(*), COALESCE(SUM(b.size_bytes),0) FROM evidence_links l JOIN evidence_blobs b ON b.sha256=l.blob_sha256 WHERE l.pinned=1 AND l.campaign_id='' AND l.payload_id=?`, payloadID).Scan(&pFiles, &pBytes); err != nil {
					return err
				}
				if pFiles+1 > maxPinnedPerCampaignFiles || pBytes+sizeBytes > maxPinnedPerCampaignBytes {
					return store.ErrEvidencePinnedLimit
				}
			}
		}
		return execMustAffect(txCtx, exec, `UPDATE evidence_links SET pinned=? WHERE id=?`, boolInt(pinned), id)
	})
}

func (s *Store) EvidenceQuota(ctx context.Context) (model.EvidenceQuota, error) {
	q := model.EvidenceQuota{
		MaxBytes:                  maxEvidenceGlobalBytes,
		MaxPinnedGlobalFiles:      maxPinnedGlobalFiles,
		MaxPinnedGlobalBytes:      maxPinnedGlobalBytes,
		MaxPinnedPerCampaignFiles: maxPinnedPerCampaignFiles,
		MaxPinnedPerCampaignBytes: maxPinnedPerCampaignBytes,
	}
	err := s.RunInReadTx(ctx, func(rctx context.Context) error {
		rd := s.reader(rctx)
		if err := rd.QueryRowContext(rctx, `SELECT COUNT(*), COALESCE(SUM(pinned),0) FROM evidence_links`).Scan(&q.Files, &q.PinnedFiles); err != nil {
			return err
		}
		if err := rd.QueryRowContext(rctx, `SELECT COALESCE(SUM(b.size_bytes),0) FROM evidence_links l JOIN evidence_blobs b ON b.sha256=l.blob_sha256 WHERE l.pinned=1`).Scan(&q.PinnedBytes); err != nil {
			return err
		}
		return rd.QueryRowContext(rctx, `SELECT COALESCE(SUM(size_bytes),0) FROM evidence_blobs WHERE ref_count > 0`).Scan(&q.Bytes)
	})
	return q, err
}

const _ = time.Second

func (s *Store) PruneEvidenceLinks(ctx context.Context, payloadID, category string, maxFiles, keep int, campaignID string, campaignMax, campaignKeep int) ([]string, []model.EvidenceBlob, error) {
	var removedLinks []string
	var orphans []model.EvidenceBlob
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		rem, orph, err := pruneEvidenceGroup(txCtx, exec, `payload_id=? AND category=?`, []any{payloadID, category}, maxFiles, keep)
		if err != nil {
			return err
		}
		removedLinks = append(removedLinks, rem...)
		orphans = append(orphans, orph...)
		if strings.TrimSpace(campaignID) != "" && campaignMax > 0 && campaignKeep >= 0 && campaignKeep <= campaignMax {
			rem, orph, err = pruneEvidenceGroup(txCtx, exec, `campaign_id=?`, []any{campaignID}, campaignMax, campaignKeep)
			if err != nil {
				return err
			}
			removedLinks = append(removedLinks, rem...)
			orphans = append(orphans, orph...)
		}
		return nil
	})
	return removedLinks, orphans, err
}

func pruneEvidenceGroup(ctx context.Context, exec sqlExecutor, where string, args []any, maxFiles, keep int) ([]string, []model.EvidenceBlob, error) {
	if maxFiles <= 0 || keep < 0 || keep > maxFiles {
		return nil, nil, nil
	}
	type linkRow struct {
		id     string
		sha    string
		pinned int
	}
	rows, err := queryAll(ctx, exec, `SELECT id, blob_sha256, pinned FROM evidence_links WHERE `+where+` ORDER BY pinned DESC, received_at DESC, rowid DESC`, args, func(r rowScanner) (linkRow, error) {
		var l linkRow
		return l, r.Scan(&l.id, &l.sha, &l.pinned)
	})
	if err != nil {
		return nil, nil, err
	}
	if len(rows) <= maxFiles {
		return nil, nil, nil
	}
	var dropIDs []string
	touched := map[string]int{}
	for i := keep; i < len(rows); i++ {
		if rows[i].pinned != 0 {
			continue
		}
		dropIDs = append(dropIDs, rows[i].id)
		touched[rows[i].sha]++
	}
	if len(dropIDs) == 0 {
		return nil, nil, nil
	}
	if err := chunkStrings(dropIDs, 400, func(chunk []string) error {
		return execOp(ctx, exec, "prune evidence links", `DELETE FROM evidence_links WHERE id IN (`+placeholders(len(chunk))+`)`, toAnySlice(chunk)...)
	}); err != nil {
		return nil, nil, err
	}
	for sha, count := range touched {
		if err := execOp(ctx, exec, "decrement evidence blob", `UPDATE evidence_blobs SET ref_count = MAX(0, ref_count - ?) WHERE sha256=?`, count, sha); err != nil {
			return nil, nil, err
		}
	}
	orphans, err := collectZeroRefBlobsTx(ctx, exec)
	if err != nil {
		return nil, nil, err
	}
	var removed []string
	for _, b := range orphans {
		removed = append(removed, b.RelPath)
	}
	return removed, orphans, nil
}

func (s *Store) GCExpiredEvidence(ctx context.Context, before doctime.Instant, maxBytes int64) ([]string, []model.EvidenceBlob, error) {
	var orphans []model.EvidenceBlob
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		type linkRow struct{ id, sha string }
		scanLink := func(r rowScanner) (linkRow, error) {
			var l linkRow
			return l, r.Scan(&l.id, &l.sha)
		}
		// 1) TTL expiry for unpinned links.
		rows, err := queryAll(txCtx, exec, `SELECT id, blob_sha256 FROM evidence_links WHERE pinned = 0 AND received_at < ? ORDER BY received_at ASC, rowid ASC LIMIT 10000`, []any{before}, scanLink)
		if err != nil {
			return err
		}
		counts := map[string]int{}
		for _, l := range rows {
			if err := execOp(txCtx, exec, "gc evidence link", `DELETE FROM evidence_links WHERE id=?`, l.id); err != nil {
				return err
			}
			counts[l.sha]++
		}
		for sha, count := range counts {
			if err := execOp(txCtx, exec, "gc decrement blob", `UPDATE evidence_blobs SET ref_count = MAX(0, ref_count - ?) WHERE sha256=?`, count, sha); err != nil {
				return err
			}
		}
		// 2) Global bytes quota: evict oldest unpinned links until under budget.
		if maxBytes > 0 {
			var total int64
			if err := exec.QueryRowContext(txCtx, `SELECT COALESCE(SUM(size_bytes),0) FROM evidence_blobs WHERE ref_count > 0`).Scan(&total); err != nil {
				return err
			}
			if total > maxBytes {
				rows, err := queryAll(txCtx, exec, `SELECT id, blob_sha256 FROM evidence_links WHERE pinned = 0 ORDER BY received_at ASC, rowid ASC LIMIT 10000`, nil, scanLink)
				if err != nil {
					return err
				}
				for _, l := range rows {
					if total <= maxBytes {
						break
					}
					var size int64
					if err := exec.QueryRowContext(txCtx, `SELECT size_bytes FROM evidence_blobs WHERE sha256=?`, l.sha).Scan(&size); err != nil {
						continue
					}
					var refs int
					_ = exec.QueryRowContext(txCtx, `SELECT ref_count FROM evidence_blobs WHERE sha256=?`, l.sha).Scan(&refs)
					if err := execOp(txCtx, exec, "gc evidence link", `DELETE FROM evidence_links WHERE id=?`, l.id); err != nil {
						return err
					}
					if err := execOp(txCtx, exec, "gc decrement blob", `UPDATE evidence_blobs SET ref_count = MAX(0, ref_count - 1) WHERE sha256=?`, l.sha); err != nil {
						return err
					}
					if refs <= 1 {
						total -= size
					}
				}
			}
		}
		// 3) Always reclaim every zero-reference blob globally (including rows
		// orphaned by campaign/payload deletions outside this GC pass).
		zero, err := collectZeroRefBlobsTx(txCtx, exec)
		if err != nil {
			return err
		}
		orphans = append(orphans, zero...)
		return nil
	})
	var removed []string
	for _, b := range orphans {
		removed = append(removed, b.RelPath)
	}
	return removed, orphans, err
}

func (s *Store) ReferencedEvidenceRelPaths(ctx context.Context) ([]string, error) {
	return queryStrings(ctx, s.reader(ctx), `SELECT DISTINCT rel_path FROM evidence_blobs WHERE ref_count > 0 ORDER BY rel_path`)
}

func (s *Store) IsEvidenceBlobReferenced(ctx context.Context, relPath string) (bool, error) {
	rel := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"), "/")
	if rel == "" {
		return false, nil
	}
	n, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM evidence_blobs WHERE rel_path = ? AND ref_count > 0`, rel)
	return n > 0, err
}

// ---- Paginated queries ----

func (s *Store) QueryHosts(ctx context.Context, q model.HostQuery) ([]model.Host, int, error) {
	var w whereBuilder
	if search := strings.TrimSpace(q.Search); search != "" {
		pat := "%" + escapeLike(search) + "%"
		w.add(`(hostname LIKE ? ESCAPE '\' OR username LIKE ? ESCAPE '\' OR domain LIKE ? ESCAPE '\' OR os_version LIKE ? ESCAPE '\' OR mac_addresses LIKE ? ESCAPE '\' OR internal_ips LIKE ? ESCAPE '\' OR public_ip LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM host_payload_links hl WHERE hl.host_id = beacon_hosts.id AND (hl.target_label LIKE ? ESCAPE '\' OR hl.payload_id LIKE ? ESCAPE '\')))`,
			pat, pat, pat, pat, pat, pat, pat, pat, pat)
	}
	if q.CampaignID != "" {
		w.add(`EXISTS (SELECT 1 FROM host_payload_links hl WHERE hl.host_id = beacon_hosts.id AND hl.campaign_id = ?)`, q.CampaignID)
	}
	if q.ListenerID != "" {
		w.add(`EXISTS (SELECT 1 FROM payload_runs pr WHERE pr.host_id = beacon_hosts.id AND pr.listener_id = ?)`, q.ListenerID)
	}
	now := doctime.Now()
	switch q.Activity {
	case "active":
		w.add(`last_seen_at >= ?`, doctime.New(now.Add(-10*time.Minute)))
	case "offline":
		w.add(`last_seen_at >= ? AND last_seen_at < ?`, doctime.New(now.Add(-24*time.Hour)), doctime.New(now.Add(-10*time.Minute)))
	case "history":
		w.add(`last_seen_at < ?`, doctime.New(now.Add(-24*time.Hour)))
	}
	where := w.sql()
	orderBy := `last_seen_at DESC, rowid DESC`
	switch strings.TrimSpace(q.Sort) {
	case "last_seen_asc":
		orderBy = `last_seen_at ASC, rowid ASC`
	case "first_seen_desc":
		orderBy = `first_seen_at DESC, rowid DESC`
	case "first_seen_asc":
		orderBy = `first_seen_at ASC, rowid ASC`
	case "checkins_desc":
		orderBy = `checkin_count DESC, last_seen_at DESC`
	case "hostname_asc":
		orderBy = `lower(hostname) ASC, last_seen_at DESC`
	}
	hosts, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM beacon_hosts`+where,
		`SELECT `+hostCols+` FROM beacon_hosts`+where+` ORDER BY `+orderBy, w.args, q.Page, q.PageSize, scanHost)
	if err != nil || len(hosts) == 0 {
		return hosts, total, err
	}
	if err := s.attachHostTargetLabels(ctx, hosts); err != nil {
		return nil, 0, err
	}
	return hosts, total, nil
}

func (s *Store) attachHostTargetLabels(ctx context.Context, hosts []model.Host) error {
	ids := make([]string, 0, len(hosts))
	byID := make(map[string]int, len(hosts))
	for i := range hosts {
		ids = append(ids, hosts[i].ID)
		byID[hosts[i].ID] = i
	}
	seen := make(map[string]map[string]bool, len(hosts))
	return chunkStrings(ids, 400, func(chunk []string) error {
		rows, err := s.reader(ctx).QueryContext(ctx,
			`SELECT host_id, target_label FROM host_payload_links WHERE host_id IN (`+placeholders(len(chunk))+`) AND TRIM(target_label) <> '' ORDER BY last_seen_at DESC, rowid DESC`,
			toAnySlice(chunk)...)
		if err != nil {
			return wrapErr("list host target labels", err)
		}
		defer rows.Close()
		for rows.Next() {
			var hid, label string
			if err := rows.Scan(&hid, &label); err != nil {
				return wrapErr("scan host target label", err)
			}
			label = strings.TrimSpace(label)
			if label == "" {
				continue
			}
			idx, ok := byID[hid]
			if !ok {
				continue
			}
			key := strings.ToLower(label)
			if seen[hid] == nil {
				seen[hid] = map[string]bool{}
			}
			if seen[hid][key] {
				continue
			}
			seen[hid][key] = true
			hosts[idx].TargetLabels = append(hosts[idx].TargetLabels, label)
		}
		return rows.Err()
	})
}

func (s *Store) QueryRuns(ctx context.Context, q model.RunQuery) ([]model.PayloadRun, int, error) {
	var w whereBuilder
	w.eq("pr.payload_id", q.PayloadID)
	w.eq("pr.host_id", q.HostID)
	w.eq("pr.listener_id", q.ListenerID)
	if q.CampaignID != "" {
		w.add(`ip.campaign_id = ?`, q.CampaignID)
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		pat := "%" + escapeLike(search) + "%"
		w.add(`(COALESCE(h.hostname,'') LIKE ? ESCAPE '\' OR COALESCE(h.username,'') LIKE ? ESCAPE '\' OR COALESCE(h.domain,'') LIKE ? ESCAPE '\' OR pr.source_ip LIKE ? ESCAPE '\' OR pr.payload_id LIKE ? ESCAPE '\' OR pr.session_id LIKE ? ESCAPE '\' OR COALESCE(ip.target_label,'') LIKE ? ESCAPE '\' OR COALESCE(ip.artifact_filename,'') LIKE ? ESCAPE '\')`,
			pat, pat, pat, pat, pat, pat, pat, pat)
	}
	where := w.sql()
	countSQL := `SELECT COUNT(*) FROM payload_runs pr LEFT JOIN beacon_hosts h ON h.id = pr.host_id LEFT JOIN issued_payloads ip ON ip.payload_id = pr.payload_id` + where
	dataSQL := runEnrichedSelect + where + ` ORDER BY pr.received_at DESC, pr.rowid DESC`
	return listPage(ctx, s.reader(ctx), countSQL, dataSQL, w.args, q.Page, q.PageSize, scanRunEnriched)
}

func (s *Store) QueryObservations(ctx context.Context, q model.ObservationQuery) ([]model.Observation, int, error) {
	var w whereBuilder
	w.eq("po.payload_id", q.PayloadID)
	w.eq("po.host_id", q.HostID)
	w.eq("po.run_id", q.RunID)
	w.eq("po.module_type", q.ModuleType)
	if q.CampaignID != "" {
		w.add(`EXISTS (SELECT 1 FROM issued_payloads ip WHERE ip.payload_id = po.payload_id AND ip.campaign_id = ?)`, q.CampaignID)
	}
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM payload_observations po`+where,
		`SELECT po.id, po.run_id, po.payload_id, po.host_id, po.instance, po.module_type, po.schema_version, po.data_json, po.captured_at, po.created_at FROM payload_observations po`+where+` ORDER BY po.created_at DESC, po.rowid DESC`,
		w.args, q.Page, q.PageSize, scanObservation)
}

func (s *Store) QueryEvidence(ctx context.Context, q model.EvidenceQuery) ([]model.Evidence, int, error) {
	var w whereBuilder
	w.eq("l.campaign_id", q.CampaignID)
	w.eq("l.payload_id", q.PayloadID)
	w.eq("l.host_id", q.HostID)
	w.eq("l.run_id", q.RunID)
	w.eq("l.category", q.Category)
	if q.Pinned != nil {
		if *q.Pinned {
			w.add(`l.pinned = 1`)
		} else {
			w.add(`l.pinned = 0`)
		}
	}
	where := w.sql()
	countSQL := `SELECT COUNT(*) FROM evidence_links l JOIN evidence_blobs b ON b.sha256 = l.blob_sha256` + where
	dataSQL := evidenceSelect + where + ` ORDER BY l.received_at DESC, l.rowid DESC`
	return listPage(ctx, s.reader(ctx), countSQL, dataSQL, w.args, q.Page, q.PageSize, scanEvidence)
}

// Legacy compatibility wrappers retained for existing search/beacon handlers
// during the v4 rollout.
func (s *Store) ListHosts(ctx context.Context, listenerID, search, activity string, page, pageSize int) ([]model.Host, int, error) {
	return s.QueryHosts(ctx, model.HostQuery{Page: page, PageSize: pageSize, ListenerID: listenerID, Search: search, Activity: activity})
}

func (s *Store) SearchHosts(ctx context.Context, search string, limit int) ([]model.Host, error) {
	pat := "%" + escapeLike(search) + "%"
	return queryAll(ctx, s.reader(ctx), `SELECT `+hostCols+` FROM beacon_hosts WHERE hostname LIKE ? ESCAPE '\' OR username LIKE ? ESCAPE '\' OR domain LIKE ? ESCAPE '\' OR mac_addresses LIKE ? ESCAPE '\' ORDER BY last_seen_at DESC LIMIT ?`,
		[]any{pat, pat, pat, pat, defaultLimit(limit, 20)}, scanHost)
}
