package telemetry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"phishguard/internal/crypto"
	"phishguard/internal/guard"
	"phishguard/internal/payload/model"
	"phishguard/internal/payload/proto"
	eventssvc "phishguard/internal/service/events"
	"phishguard/internal/store/sqlite"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

type testEnv struct {
	t           *testing.T
	ctx         context.Context
	st          *sqlite.Store
	kr          *crypto.BeaconKeyring
	svc         *Service
	port        int
	listener    model.Listener
	evidenceDir string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "telemetry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	kr, err := crypto.EnsureBeaconKeyring(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	port := freeTCPPort(t)
	listener, err := st.CreateListener(ctx, model.Listener{Name: "test", BindAddr: "127.0.0.1", CallbackHost: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatal(err)
	}
	evidenceDir := t.TempDir()
	svc := New(st, evidenceDir)
	svc.SetKeyring(kr)
	if err := svc.StartListener(ctx, listener.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	return &testEnv{t: t, ctx: ctx, st: st, kr: kr, svc: svc, port: port, listener: listener, evidenceDir: evidenceDir}
}

func (e *testEnv) issue(payloadID, codec string) {
	e.t.Helper()
	behavior := model.BehaviorProfile{SchemaVersion: 4, CustomSource: "int main() { return 0; }\n"}
	tp := model.TransportProfile{
		SchemaVersion: 4, Transport: "https_post", Method: "POST", Path: "/api/v1/telemetry", Codec: codec,
		Response: model.ResponsePolicy{MaxRetries: 1, BaseBackoffMs: 10, MaxBackoffMs: 100},
	}
	model.NormalizeTransportProfile(&tp)
	keyID, _ := e.kr.ActiveKey()
	bJSON, _ := json.Marshal(behavior)
	tJSON, _ := json.Marshal(tp)
	if err := e.st.IssuePayload(e.ctx, model.IssuedPayload{
		PayloadID: payloadID, BuildID: "build-" + payloadID[:6], RecipeID: "recipe-1", Source: "manual",
		KeyID: keyID, OutputKind: "exe", ArtifactFilename: "agent.exe",
		BehaviorSnapshotJSON: string(bJSON), TransportSnapshotJSON: string(tJSON),
		PackagingSnapshotJSON: "{}", RecipeSnapshotJSON: "{}", Status: model.PayloadActive,
	}, nil); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) post(payloadID, codec string, session [8]byte, seq uint64, msgType byte, body []byte) int {
	e.t.Helper()
	code, _ := e.postDetailed(payloadID, codec, session, seq, msgType, body)
	return code
}

func (e *testEnv) postDetailed(payloadID, codec string, session [8]byte, seq uint64, msgType byte, body []byte) (int, http.Header) {
	e.t.Helper()
	inner, err := proto.EncodeInnerFrame(&proto.InnerFrame{
		PayloadID: payloadID, Session: session, Seq: seq, MsgType: msgType, Body: body,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	keyID, priv := e.kr.ActiveKey()
	if priv == nil {
		e.t.Fatal("no active key")
	}
	env, err := proto.SealRandom(keyID, priv.PublicKey().Bytes(), inner, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	c, ok := proto.CodecByID(codec)
	if !ok {
		e.t.Fatalf("unknown codec %s", codec)
	}
	ct, reqBody, err := c.Encode(env)
	if err != nil {
		e.t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("https://127.0.0.1:%d/api/v1/telemetry", e.port), bytes.NewReader(reqBody))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", ct)
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("post frame: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, resp.Header.Clone()
}

func eventsBody(hostname, user, machineID, macs string) []byte {
	records := []map[string]any{
		{"module": "id", "type": "system.identity", "fields": map[string]any{
			"hostname": hostname, "username": user, "domain": "ACME", "machine_id": machineID,
		}},
		{"module": "net", "type": "system.network", "fields": map[string]any{
			"mac_addresses": macs, "internal_ips": "10.0.0.5",
		}},
	}
	b, _ := json.Marshal(map[string]any{"records": records})
	return b
}

func TestV4CallbackEndToEndReplayHostResolutionEvidenceAndRevoke(t *testing.T) {
	e := newTestEnv(t)
	payloadID := "0123456789abcdef0123456789abcdef"
	e.issue(payloadID, "raw")
	session := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}

	if code := e.post(payloadID, "raw", session, 1, proto.MsgTypeEvents, eventsBody("host-1", "alice", "machine-guid-1", "AA:BB:CC:DD:EE:01")); code != http.StatusNoContent {
		t.Fatalf("first events frame status = %d", code)
	}
	hosts, total, err := e.st.QueryHosts(e.ctx, HostQuery{Page: 1, PageSize: 20})
	if err != nil || total != 1 {
		t.Fatalf("hosts total=%d err=%v", total, err)
	}
	host := hosts[0]
	if host.Hostname != "host-1" || host.Username != "alice" {
		t.Fatalf("host = %+v", host)
	}
	obs, _ := e.st.ListObservationsByPayload(e.ctx, payloadID)
	if len(obs) != 2 {
		t.Fatalf("observations = %d want 2", len(obs))
	}
	runs, _ := e.st.ListRunsByPayload(e.ctx, payloadID)
	if len(runs) != 1 || runs[0].HostID != host.ID {
		t.Fatalf("runs = %+v", runs)
	}

	// Same machine_id with changed MAC must resolve to the same host.
	if code := e.post(payloadID, "raw", session, 2, proto.MsgTypeEvents, eventsBody("host-1", "alice", "machine-guid-1", "AA:BB:CC:DD:EE:99")); code != http.StatusNoContent {
		t.Fatalf("second events frame status = %d", code)
	}
	_, total, _ = e.st.QueryHosts(e.ctx, HostQuery{Page: 1, PageSize: 20})
	if total != 1 {
		t.Fatalf("host identity churned after MAC change: total=%d", total)
	}

	// Duplicate sequence is idempotent 204 and must not add observations.
	obsAfterTwo, _ := e.st.ListObservationsByPayload(e.ctx, payloadID)
	before := len(obsAfterTwo)
	if code := e.post(payloadID, "raw", session, 1, proto.MsgTypeEvents, eventsBody("host-1", "alice", "machine-guid-1", "AA:BB:CC:DD:EE:01")); code != http.StatusNoContent {
		t.Fatalf("duplicate status = %d want 204", code)
	}
	obs2, _ := e.st.ListObservationsByPayload(e.ctx, payloadID)
	if len(obs2) != before {
		t.Fatalf("duplicate added observations: %d -> %d", before, len(obs2))
	}

	// Artifact frame stores evidence in CAS and links to the run host.
	artBody, _ := proto.EncodeArtifactBody("screenshots", "shot_test.jpg", []byte{0xFF, 0xD8, 0xFF, 0xD9})
	if code := e.post(payloadID, "raw", session, 3, proto.MsgTypeArtifact, artBody); code != http.StatusNoContent {
		t.Fatalf("artifact status = %d", code)
	}
	ev, err := e.st.ListEvidenceByPayload(e.ctx, payloadID)
	if err != nil || len(ev) != 1 {
		t.Fatalf("evidence = %d err=%v", len(ev), err)
	}
	if ev[0].Name != "shot_test.jpg" || ev[0].HostID != host.ID || ev[0].SizeBytes != 4 {
		t.Fatalf("evidence row = %+v", ev[0])
	}
	if _, err := os.Stat(filepath.Join(e.evidenceDir, filepath.FromSlash(ev[0].StorageName))); err != nil {
		t.Fatalf("evidence blob file missing: %v", err)
	}
	quota, err := e.st.EvidenceQuota(e.ctx)
	if err != nil || quota.Files != 1 || quota.Bytes != 4 {
		t.Fatalf("quota = %+v err=%v", quota, err)
	}

	// Cross-codec request is rejected before ingest.
	e.issue("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "json_b64")
	if code := e.post("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "raw", [8]byte{9}, 1, proto.MsgTypeEvents, eventsBody("h", "u", "m", "AA")); code != http.StatusBadRequest {
		t.Fatalf("codec mismatch status = %d want 400", code)
	}
	if code := e.post("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "json_b64", [8]byte{9}, 1, proto.MsgTypeEvents, eventsBody("h", "u", "m", "AA")); code != http.StatusNoContent {
		t.Fatalf("json_b64 status = %d want 204", code)
	}

	// Revocation causes 410 and stops ingest.
	if err := e.st.RevokeIssuedPayload(e.ctx, payloadID); err != nil {
		t.Fatal(err)
	}
	if code := e.post(payloadID, "raw", [8]byte{7, 7, 7, 7, 7, 7, 7, 7}, 1, proto.MsgTypeEvents, eventsBody("host-1", "alice", "machine-guid-1", "AA")); code != http.StatusGone {
		t.Fatalf("revoked status = %d want 410", code)
	}
	obs3, _ := e.st.ListObservationsByPayload(e.ctx, payloadID)
	if len(obs3) != before {
		t.Fatalf("revoked payload still accepted frames")
	}
}

func TestHostResolverCompositeAndMachineConflict(t *testing.T) {
	e := newTestEnv(t)
	payloadID := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	e.issue(payloadID, "raw")
	// First host binds composite + machine identities.
	if code := e.post(payloadID, "raw", [8]byte{1}, 1, proto.MsgTypeEvents, eventsBody("clone-a", "alice", "shared-machine-guid", "AA:BB:CC:DD:EE:01")); code != http.StatusNoContent {
		t.Fatalf("first status = %d", code)
	}
	// Second host has the same cloned machine GUID but a different composite fingerprint.
	if code := e.post(payloadID, "raw", [8]byte{2}, 1, proto.MsgTypeEvents, eventsBody("clone-b", "bob", "shared-machine-guid", "AA:BB:CC:DD:EE:02")); code != http.StatusNoContent {
		t.Fatalf("second status = %d", code)
	}
	hosts, total, err := e.st.QueryHosts(e.ctx, HostQuery{Page: 1, PageSize: 20})
	if err != nil || total != 2 || len(hosts) != 2 {
		t.Fatalf("cloned machine ids must not merge distinct composites: total=%d len=%d err=%v", total, len(hosts), err)
	}
	if hosts[0].ID == hosts[1].ID {
		t.Fatalf("expected two distinct host records for cloned machine guid, got %q", hosts[0].ID)
	}
	var conflictTables int
	if err := e.st.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='host_merge_conflicts'`).Scan(&conflictTables); err != nil || conflictTables != 0 {
		t.Fatalf("expected unused host_merge_conflicts table removed by migration v6, got %d err=%v", conflictTables, err)
	}
}

func TestSeqWindowAtomicityConcurrentRetryOutOfOrderAndReplayDrop(t *testing.T) {
	e := newTestEnv(t)

	// 1) Transaction rollback must also roll back the sequence window claim.
	rollbackPID := "cccccccccccccccccccccccccccccccc"
	e.issue(rollbackPID, "raw")
	rollbackSession := [8]byte{9, 9, 9, 9, 9, 9, 9, 9}
	injected := errors.New("injected failure after sequence claim")
	err := e.st.RunInTx(e.ctx, func(txCtx context.Context) error {
		_, fresh, ok, claimErr := e.st.ClaimSeqWindow(txCtx, rollbackPID, rollbackSession, 7)
		if claimErr != nil {
			return claimErr
		}
		if !ok || !fresh {
			t.Fatalf("first claim inside tx: ok=%v fresh=%v", ok, fresh)
		}
		return injected
	})
	if !errors.Is(err, injected) {
		t.Fatalf("transaction error = %v, want injected failure", err)
	}
	_, fresh, ok, err := e.st.ClaimSeqWindow(e.ctx, rollbackPID, rollbackSession, 7)
	if err != nil || !ok || !fresh {
		t.Fatalf("sequence window was not rolled back: ok=%v fresh=%v err=%v", ok, fresh, err)
	}

	// 2) Concurrent retries of the same sequence: exactly one frame is ingested,
	// all callers receive idempotent 204, and no duplicate observations appear.
	concurrentPID := "dddddddddddddddddddddddddddddddd"
	e.issue(concurrentPID, "raw")
	concurrentSession := [8]byte{5, 5, 5, 5, 5, 5, 5, 5}
	const workers = 8
	statuses := make(chan int, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- e.post(concurrentPID, "raw", concurrentSession, 1, proto.MsgTypeEvents,
				eventsBody("concurrent-host", "alice", "machine-guid-concurrent", "AA:BB:CC:DD:EE:10"))
		}()
	}
	wg.Wait()
	close(statuses)
	for code := range statuses {
		if code != http.StatusNoContent {
			t.Fatalf("concurrent retry status = %d, want 204", code)
		}
	}
	concurrentObs, err := e.st.ListObservationsByPayload(e.ctx, concurrentPID)
	if err != nil || len(concurrentObs) != 2 {
		t.Fatalf("concurrent retries duplicated observations: count=%d err=%v", len(concurrentObs), err)
	}
	concurrentRuns, err := e.st.ListRunsByPayload(e.ctx, concurrentPID)
	if err != nil || len(concurrentRuns) != 1 {
		t.Fatalf("concurrent retries duplicated runs: count=%d err=%v", len(concurrentRuns), err)
	}

	// 3) Out-of-order accepted inside window, duplicate idempotent, out-of-window
	// rejected with 400 and recorded as drop event without ingesting data.
	windowPID := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	e.issue(windowPID, "raw")
	session := [8]byte{3, 3, 3, 3, 3, 3, 3, 3}
	post := func(seq uint64, hostname string, want int) {
		t.Helper()
		code := e.post(windowPID, "raw", session, seq, proto.MsgTypeEvents,
			eventsBody(hostname, "bob", "machine-guid-window", "AA:BB:CC:DD:EE:20"))
		if code != want {
			t.Fatalf("seq %d status = %d, want %d", seq, code, want)
		}
	}
	post(5, "window-host", http.StatusNoContent)
	post(3, "window-host", http.StatusNoContent)
	post(3, "window-host", http.StatusNoContent) // duplicate in window
	post(5, "window-host", http.StatusNoContent) // duplicate in window
	post(100, "window-host", http.StatusNoContent)
	post(1, "window-host", http.StatusBadRequest) // 99 frames behind max_seq=100
	post(99, "window-host", http.StatusNoContent)
	post(1, "window-host", http.StatusBadRequest)
	windowObs, err := e.st.ListObservationsByPayload(e.ctx, windowPID)
	if err != nil || len(windowObs) != 8 {
		t.Fatalf("out-of-order/duplicate observations = %d, want 8 (4 accepted frames × 2 records): %v", len(windowObs), err)
	}
	var drops int
	if err := e.st.DB().QueryRow(`SELECT COUNT(*) FROM drop_events WHERE kind = 'scanner_suspected' AND detail LIKE 'telemetry_replay:%'`).Scan(&drops); err != nil || drops < 1 {
		t.Fatalf("telemetry replay drop events = %d err=%v, want >= 1", drops, err)
	}
}

func TestInvalidPayloadReturns400AndRollsBackSequence(t *testing.T) {
	e := newTestEnv(t)
	payloadID := "abababababababababababababababab"
	e.issue(payloadID, "raw")
	session := [8]byte{4, 4, 4, 4, 4, 4, 4, 4}

	if code := e.post(payloadID, "raw", session, 1, proto.MsgTypeEvents, []byte("{not-json")); code != http.StatusBadRequest {
		t.Fatalf("malformed events status = %d, want 400", code)
	}
	// The rejected frame must have rolled back its sequence claim, so seq 1 can
	// be retried successfully with a valid body.
	if code := e.post(payloadID, "raw", session, 1, proto.MsgTypeEvents, eventsBody("valid-host", "alice", "machine-valid", "AA:BB:CC:DD:EE:31")); code != http.StatusNoContent {
		t.Fatalf("retry valid seq 1 status = %d, want 204", code)
	}
	badArt, _ := proto.EncodeArtifactBody("screenshots", "malware.exe", []byte{1, 2, 3})
	if code := e.post(payloadID, "raw", session, 2, proto.MsgTypeArtifact, badArt); code != http.StatusBadRequest {
		t.Fatalf("invalid artifact extension status = %d, want 400", code)
	}
	if code := e.post(payloadID, "raw", session, 2, proto.MsgTypeEvents, eventsBody("valid-host", "alice", "machine-valid", "AA:BB:CC:DD:EE:31")); code != http.StatusNoContent {
		t.Fatalf("seq 2 after artifact rollback status = %d, want 204", code)
	}
	obs, err := e.st.ListObservationsByPayload(e.ctx, payloadID)
	if err != nil || len(obs) != 4 {
		t.Fatalf("observations after two valid frames = %d err=%v, want 4", len(obs), err)
	}
	oversized, _ := proto.EncodeArtifactBody("screenshots", "big.jpg", bytes.Repeat([]byte{7}, maxEvidenceBytes+1))
	if _, err := e.svc.prepareArtifact(oversized); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("oversized artifact error = %v, want ErrInvalidPayload", err)
	}
}

func TestHostDeleteRemovesEvidenceBlobAndOrphanSweep(t *testing.T) {
	e := newTestEnv(t)
	payloadID := "acacacacacacacacacacacacacacacac"
	e.issue(payloadID, "raw")
	session := [8]byte{6, 6, 6, 6, 6, 6, 6, 6}
	if code := e.post(payloadID, "raw", session, 1, proto.MsgTypeEvents, eventsBody("delete-host", "alice", "machine-delete", "AA:BB:CC:DD:EE:41")); code != http.StatusNoContent {
		t.Fatalf("events status = %d", code)
	}
	art, _ := proto.EncodeArtifactBody("screenshots", "shot.jpg", []byte{0xFF, 0xD8, 0xFF, 0xD9})
	if code := e.post(payloadID, "raw", session, 2, proto.MsgTypeArtifact, art); code != http.StatusNoContent {
		t.Fatalf("artifact status = %d", code)
	}
	evs, err := e.st.ListEvidenceByPayload(e.ctx, payloadID)
	if err != nil || len(evs) != 1 {
		t.Fatalf("evidence = %+v err=%v", evs, err)
	}
	blobPath := filepath.Join(e.evidenceDir, filepath.FromSlash(evs[0].StorageName))
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("blob file missing: %v", err)
	}
	hosts, _, err := e.st.QueryHosts(e.ctx, HostQuery{Page: 1, PageSize: 20})
	if err != nil || len(hosts) == 0 {
		t.Fatalf("host missing: %v %v", hosts, err)
	}
	if err := e.svc.DeleteHost(e.ctx, hosts[0].ID); err != nil {
		t.Fatalf("delete host: %v", err)
	}
	if _, ok, err := e.st.GetEvidence(e.ctx, evs[0].ID); err != nil || ok {
		t.Fatalf("evidence link survived host delete: ok=%v err=%v", ok, err)
	}
	if _, err := os.Stat(blobPath); !os.IsNotExist(err) {
		t.Fatalf("host delete left evidence blob on disk: %v", err)
	}

	// Orphan CAS files older than the 1h grace period are swept by GC.
	orphanRel := "blobs/ff/ee/" + strings.Repeat("f", 64)
	orphanPath := filepath.Join(e.evidenceDir, filepath.FromSlash(orphanRel))
	if err := os.MkdirAll(filepath.Dir(orphanPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanPath, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(orphanPath, old, old); err != nil {
		t.Fatal(err)
	}
	e.svc.RunEvidenceGC(e.ctx)
	if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
		t.Fatalf("orphan disk file was not swept by GC: %v", err)
	}
}

func TestC2RateLimitReturns429WithRetryAfter(t *testing.T) {
	e := newTestEnv(t)
	cfg := guard.DefaultConfig()
	cfg.C2.Payload = guard.Rule{Enabled: true, Max: 10, WindowSec: 60, BlockSec: 60}
	cfg.C2.IP = guard.Rule{Enabled: true, Max: 1000, WindowSec: 60, BlockSec: 60}
	g := guard.New()
	if err := g.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	e.svc.SetGuard(g)
	payloadID := "adadadadadadadadadadadadadadadad"
	e.issue(payloadID, "raw")
	session := [8]byte{8, 8, 8, 8, 8, 8, 8, 8}
	body := eventsBody("rl-host", "alice", "machine-rl", "AA:BB:CC:DD:EE:51")
	for i := 0; i < 10; i++ {
		if code := e.post(payloadID, "raw", session, 1, proto.MsgTypeEvents, body); code != http.StatusNoContent {
			t.Fatalf("request %d status = %d, want 204", i+1, code)
		}
	}
	code, hdr := e.postDetailed(payloadID, "raw", session, 1, proto.MsgTypeEvents, body)
	if code != http.StatusTooManyRequests {
		t.Fatalf("rate limited status = %d, want 429", code)
	}
	if hdr.Get("Retry-After") != "60" {
		t.Fatalf("Retry-After = %q, want 60", hdr.Get("Retry-After"))
	}
}

func TestEvidenceBlobWriteRefreshesMtimeAndBlocksConcurrentUnlink(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "cas-race.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	evDir := t.TempDir()
	svc := New(st, evDir)

	data := []byte("shared-png-bytes")
	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])
	rel := blobRelPath(shaHex)
	full := filepath.Join(evDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Backdate file to simulate an older orphan outside the 1h sweep window.
	oldTime := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(full, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	// Reusing the CAS file must refresh mtime so sweepOrphanEvidenceFiles leaves it intact.
	if _, err := svc.writeBlobFile(rel, data); err != nil {
		t.Fatalf("writeBlobFile reuse: %v", err)
	}
	info, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(info.ModTime()) > time.Minute {
		t.Fatalf("expected writeBlobFile to refresh mtime, got %v", info.ModTime())
	}
	svc.sweepOrphanEvidenceFiles(ctx)
	if _, err := os.Stat(full); err != nil {
		t.Fatalf("sweep deleted recently refreshed blob: %v", err)
	}

	// Once referenced in DB, a stale removeUnreferencedBlobs call must NOT delete the file.
	host, err := st.CreateHost(ctx, model.Host{Fingerprint: "fp-cas", Hostname: "WS-CAS"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEvidenceBlobAndLink(ctx,
		model.EvidenceBlob{SHA256: shaHex, SizeBytes: int64(len(data)), MimeType: "image/png", RelPath: rel},
		model.EvidenceLink{ID: "ev-race-1", PayloadID: "p-race", HostID: host.ID, Category: "screenshots", Name: "shot.png", BlobSHA256: shaHex},
	); err != nil {
		t.Fatal(err)
	}
	svc.removeUnreferencedBlobs(ctx, []string{rel})
	if _, err := os.Stat(full); err != nil {
		t.Fatalf("referenced blob was wrongly unlinked by stale deleter: %v", err)
	}

	// Deleting the host drops ref_count to 0 and cleanly removes the disk file.
	if err := svc.DeleteHost(ctx, host.ID); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	if _, err := os.Stat(full); !os.IsNotExist(err) {
		t.Fatalf("unreferenced blob survived DeleteHost: %v", err)
	}
}

func TestArtifactCategoryNormalizationJsonExtAndSSE(t *testing.T) {
	e := newTestEnv(t)
	broker := eventssvc.New()
	defer broker.Close()
	var mu sync.Mutex
	var published []string
	broker.AddPublishHook(func(ev eventssvc.Event) {
		mu.Lock()
		published = append(published, ev.Type)
		mu.Unlock()
	})
	e.svc.SetBroker(broker)
	payloadID := "fedcba9876543210fedcba9876543210"
	e.issue(payloadID, "raw")
	session := [8]byte{9, 9, 9, 9}

	if code := e.post(payloadID, "raw", session, 1, proto.MsgTypeEvents, eventsBody("WS-ART", "alice", "machine-guid-art", "AA:BB:CC:DD:EE:99")); code != http.StatusNoContent {
		t.Fatalf("events status = %d", code)
	}
	mu.Lock()
	published = nil
	mu.Unlock()

	// Singular "screenshot" must normalize to "screenshots" and publish SSE.
	shotBody, _ := proto.EncodeArtifactBody("screenshot", "full.jpg", []byte{0xFF, 0xD8, 0xFF, 0xD9})
	if code := e.post(payloadID, "raw", session, 2, proto.MsgTypeArtifact, shotBody); code != http.StatusNoContent {
		t.Fatalf("screenshot status = %d", code)
	}

	// Structured .json evidence must be accepted with application/json content type.
	jsonBody, _ := proto.EncodeArtifactBody("evidence", "summary.json", []byte(`{"ok":true}`))
	if code := e.post(payloadID, "raw", session, 3, proto.MsgTypeArtifact, jsonBody); code != http.StatusNoContent {
		t.Fatalf("json evidence status = %d", code)
	}

	// Disallowed executable extension must remain rejected with 400.
	badBody, _ := proto.EncodeArtifactBody("evidence", "sample.exe", []byte("MZ"))
	if code := e.post(payloadID, "raw", session, 4, proto.MsgTypeArtifact, badBody); code != http.StatusBadRequest {
		t.Fatalf("disallowed ext status = %d, want 400", code)
	}

	evs, err := e.st.ListEvidenceByPayload(e.ctx, payloadID)
	if err != nil || len(evs) != 2 {
		t.Fatalf("evidence = %+v err=%v", evs, err)
	}
	byName := map[string]model.Evidence{}
	for _, ev := range evs {
		byName[ev.Name] = ev
	}
	if byName["full.jpg"].Category != "screenshots" {
		t.Fatalf("full.jpg category = %q, want screenshots", byName["full.jpg"].Category)
	}
	if byName["summary.json"].ContentType != "application/json; charset=utf-8" {
		t.Fatalf("summary.json content_type = %q", byName["summary.json"].ContentType)
	}
	mu.Lock()
	gotPub := append([]string(nil), published...)
	mu.Unlock()
	if len(gotPub) != 2 {
		t.Fatalf("expected 2 SSE publishes for artifacts, got %v", gotPub)
	}
}
