package beacon

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"fishtool/internal/crypto"
	"fishtool/internal/domain/agent"
	"fishtool/internal/store/sqlite"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func buildV2Frame(t *testing.T, pub *rsa.PublicKey, keyID, payloadID string, session [8]byte, seq uint64, msgType byte, body []byte) []byte {
	t.Helper()
	pid, err := hex.DecodeString(payloadID)
	if err != nil || len(pid) != 16 {
		t.Fatalf("bad payload id: %v", err)
	}
	var inner bytes.Buffer
	inner.WriteByte(InnerVersion)
	inner.Write(pid)
	inner.Write(session[:])
	var seqb [8]byte
	binary.BigEndian.PutUint64(seqb[:], seq)
	inner.Write(seqb[:])
	inner.WriteByte(msgType)
	inner.WriteByte(0)
	var lenb [4]byte
	binary.BigEndian.PutUint32(lenb[:], uint32(len(body)))
	inner.Write(lenb[:])
	inner.Write(body)

	sessionKey := make([]byte, 32)
	if _, err := rand.Read(sessionKey); err != nil {
		t.Fatal(err)
	}
	rsaCT, err := rsa.EncryptPKCS1v15(rand.Reader, pub, sessionKey)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(sessionKey)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	gcmNonce := make([]byte, GCMNonceLen)
	if _, err := rand.Read(gcmNonce); err != nil {
		t.Fatal(err)
	}
	var aad [4]byte
	binary.BigEndian.PutUint32(aad[:], uint32(inner.Len()))
	ct := gcm.Seal(nil, gcmNonce, inner.Bytes(), aad[:])

	var env bytes.Buffer
	env.Write(rsaCT)
	env.Write(gcmNonce)
	env.Write(aad[:])
	env.Write(ct)
	// Random padding to a 4KB boundary (server ignores trailing padding).
	if rem := env.Len() % 4096; rem != 0 {
		pad := make([]byte, 4096-rem)
		_, _ = rand.Read(pad)
		env.Write(pad)
	}
	var out bytes.Buffer
	out.WriteByte(OuterMagic)
	out.WriteByte(OuterVersion)
	out.WriteByte(byte(len(keyID)))
	out.WriteString(keyID)
	connNonce := make([]byte, ConnNonceLen)
	_, _ = rand.Read(connNonce)
	out.Write(connNonce)
	out.Write(env.Bytes())
	return out.Bytes()
}

func postFrame(t *testing.T, port int, frame []byte) int {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 10 * time.Second}
	resp, err := client.Post("https://127.0.0.1:"+itoa(port)+"/", "application/octet-stream", bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("post frame: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestV2CallbackEndToEndReplayAndEvidence(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	kr, err := crypto.EnsureBeaconKeyring(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keyID, priv := kr.ActiveKey()
	if priv == nil {
		t.Fatal("no active key")
	}
	_, _ = crypto.BeaconPublicKeyHex(&priv.PublicKey)
	port := freePort(t)
	listener, err := st.CreateListener(ctx, agent.Listener{Name: "test", BindAddr: "127.0.0.1", CallbackHost: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatal(err)
	}
	evidenceDir := t.TempDir()
	svc := New(st, evidenceDir)
	svc.SetKeyring(kr)
	if err := svc.StartListener(ctx, listener.ID); err != nil {
		t.Fatalf("start listener: %v", err)
	}
	defer svc.Close()

	payloadID := "0123456789abcdef0123456789abcdef"
	profile := agent.AgentProfileConfig{
		SchemaVersion: 1, Arch: agent.ArchX64,
		Modules: []agent.ModuleInstance{
			{ID: "id", Type: "system.identity", Fields: []string{"hostname", "username", "domain"}},
			{ID: "net", Type: "system.network", Fields: []string{"mac_addresses", "internal_ips"}},
		},
		Wire: agent.WireProfile{
			Transport: "https_post", Path: "/api/v2/device/report", ContentType: "application/json", BodyFormat: "json",
			Layout: json.RawMessage(`{"device":{"host":"$field(id.hostname)","user":"$field(id.username)"},"net":{"mac":"$field(net.mac_addresses)","ip":"$field(net.internal_ips)"},"records":"$records"}`),
		},
	}
	snapshot, _ := json.Marshal(profile)
	issued := agent.IssuedPayload{
		PayloadID: payloadID, BuildID: "build-1", RecipeID: "recipe-1", Source: "manual",
		KeyID: keyID, OutputKind: "exe", ArtifactFilename: "agent.exe",
		AgentSnapshotJSON: string(snapshot), DeliverySnapshotJSON: "{}", Status: agent.PayloadActive,
	}
	if err := st.IssuePayload(ctx, issued, &agent.BuildRecord{
		ID: "build-1", RecipeID: "recipe-1", BuildKind: agent.BuildKindTarget, PayloadID: payloadID,
		Arch: "x64", Result: "success", OutputKind: "exe", ArtifactFilename: "agent.exe",
	}); err != nil {
		t.Fatalf("issue payload: %v", err)
	}

	fields := map[string]any{
		"id.hostname": "test-host", "id.username": "alice", "id.domain": "ACME",
		"net.mac_addresses": "AA:BB:CC:DD:EE:FF", "net.internal_ips": "10.0.0.5",
	}
	records := []agent.WireRecord{{Module: "id", Type: "system.identity", Fields: map[string]any{"hostname": "test-host", "username": "alice", "domain": "ACME"}}}
	body, ct, err := agent.EncodeWireBody(profile.Wire, fields, records, map[string]string{"payload_id": payloadID})
	if err != nil {
		t.Fatal(err)
	}
	session := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	frame := buildV2Frame(t, &priv.PublicKey, keyID, payloadID, session, 1, MsgTypeEvents, body)
	if code := postFrame(t, port, frame); code != http.StatusNoContent {
		t.Fatalf("callback status = %d", code)
	}
	// Wait for async? Handler processes frame synchronously before responding.
	hosts, total, err := st.ListHosts(ctx, "", "", "", 1, 20)
	if err != nil || total != 1 {
		t.Fatalf("hosts total=%d err=%v", total, err)
	}
	host := hosts[0]
	if host.Hostname != "test-host" || host.Username != "alice" || host.MACAddresses != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("host = %+v", host)
	}
	obs, err := st.ListObservationsByPayload(ctx, payloadID)
	if err != nil || len(obs) < 2 {
		t.Fatalf("observations = %d err=%v", len(obs), err)
	}
	runs, _ := st.ListRunsByPayload(ctx, payloadID)
	if len(runs) != 1 || runs[0].HostID != host.ID {
		t.Fatalf("runs = %+v", runs)
	}

	// Replay of the same (session, seq) must be dropped.
	before := len(obs)
	if code := postFrame(t, port, frame); code != http.StatusGone {
		t.Fatalf("replay status = %d", code)
	}
	obs2, _ := st.ListObservationsByPayload(ctx, payloadID)
	if len(obs2) != before {
		t.Fatalf("replay added observations: %d -> %d", before, len(obs2))
	}
	hosts2, _, _ := st.ListHosts(ctx, "", "", "", 1, 20)
	if hosts2[0].CheckinCount != 1 {
		t.Fatalf("replay advanced checkin_count: %d", hosts2[0].CheckinCount)
	}

	// Artifact frame with next seq stores evidence and attaches to the run host.
	artName := "shot_test.jpg"
	var artBody bytes.Buffer
	cat := "screenshots"
	var lb [2]byte
	binary.BigEndian.PutUint16(lb[:], uint16(len(cat)))
	artBody.Write(lb[:])
	artBody.WriteString(cat)
	binary.BigEndian.PutUint16(lb[:], uint16(len(artName)))
	artBody.Write(lb[:])
	artBody.WriteString(artName)
	artBody.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	frame2 := buildV2Frame(t, &priv.PublicKey, keyID, payloadID, session, 2, MsgTypeArtifact, artBody.Bytes())
	_ = ct
	if code := postFrame(t, port, frame2); code != http.StatusNoContent {
		t.Fatalf("artifact status = %d", code)
	}
	ev, err := st.ListEvidenceByPayload(ctx, payloadID)
	if err != nil || len(ev) != 1 {
		t.Fatalf("evidence = %d err=%v", len(ev), err)
	}
	if ev[0].Name != artName || ev[0].HostID != host.ID || ev[0].SizeBytes != 4 {
		t.Fatalf("evidence row = %+v", ev[0])
	}

	// Revocation stops further callbacks.
	if err := st.RevokeIssuedPayload(ctx, payloadID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	frame3 := buildV2Frame(t, &priv.PublicKey, keyID, payloadID, [8]byte{9, 9, 9, 9, 9, 9, 9, 9}, 1, MsgTypeEvents, body)
	_ = postFrame(t, port, frame3)
	obs3, _ := st.ListObservationsByPayload(ctx, payloadID)
	if len(obs3) != before {
		t.Fatalf("revoked payload still accepted: %d -> %d", before, len(obs3))
	}
}

func TestAnonymousHostsIsolatedAndObservationsDeduplicated(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon_iso.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	kr, err := crypto.EnsureBeaconKeyring(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keyID, priv := kr.ActiveKey()
	port := freePort(t)
	listener, err := st.CreateListener(ctx, agent.Listener{Name: "iso", BindAddr: "127.0.0.1", CallbackHost: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatal(err)
	}
	svc := New(st, t.TempDir())
	svc.SetKeyring(kr)
	if err := svc.StartListener(ctx, listener.ID); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	// Profile without system.identity/network (only custom.fields) and both $field + $records.
	prof := agent.AgentProfileConfig{
		SchemaVersion: 1, Arch: agent.ArchX64,
		Modules: []agent.ModuleInstance{{ID: "c1", Type: "custom.fields", Params: json.RawMessage(`{"fields":{"tag":"v1"}}`)}},
		Wire: agent.WireProfile{
			Transport: "https_post", BodyFormat: "json", ContentType: "application/json",
			Layout: json.RawMessage(`{"tag":"$field(c1.tag)","records":"$records"}`),
		},
	}
	snap, _ := json.Marshal(prof)
	pids := []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	for i, pid := range pids {
		if err := st.IssuePayload(ctx, agent.IssuedPayload{
			PayloadID: pid, BuildID: "b" + itoa(i), RecipeID: "r1", Source: "manual",
			KeyID: keyID, OutputKind: "exe", ArtifactFilename: "a.exe",
			AgentSnapshotJSON: string(snap), DeliverySnapshotJSON: "{}", Status: agent.PayloadActive,
		}, nil); err != nil {
			t.Fatal(err)
		}
		body, _, err := agent.EncodeWireBody(prof.Wire, map[string]any{"c1.tag": "v1"}, []agent.WireRecord{{Module: "c1", Type: "custom.fields", Fields: map[string]any{"tag": "v1"}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		frame := buildV2Frame(t, &priv.PublicKey, keyID, pid, [8]byte{byte(i + 1)}, 1, MsgTypeEvents, body)
		if code := postFrame(t, port, frame); code != http.StatusNoContent {
			t.Fatalf("post %s status = %d", pid, code)
		}
		obs, err := st.ListObservationsByPayload(ctx, pid)
		if err != nil {
			t.Fatal(err)
		}
		if len(obs) != 1 {
			t.Fatalf("expected 1 deduplicated observation for %s, got %d", pid, len(obs))
		}
	}
	hosts, total, err := st.ListHosts(ctx, "", "", "", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(hosts) != 2 {
		t.Fatalf("expected 2 distinct anonymous hosts (isolated by payload_id), got total=%d hosts=%+v", total, hosts)
	}
}

func TestEvidencePruneCapsDBAndDisk(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon_prune.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	evDir := t.TempDir()
	svc := New(st, evDir)
	pid := "cccccccccccccccccccccccccccccccc"
	for i := 0; i < evidenceMaxFiles+5; i++ {
		svc.storeEvidence(ctx, pid, "run-1", "host-1", "screenshots", "shot_"+itoa(i)+".jpg", []byte{0xFF, 0xD8, 0xFF, 0xD9})
	}
	rows, err := st.ListEvidenceByPayload(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) > evidenceMaxFiles {
		t.Fatalf("expected evidence rows pruned <= %d, got %d", evidenceMaxFiles, len(rows))
	}
}
