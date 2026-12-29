package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"phishguard/internal/payload/model"
	"phishguard/internal/store/sqlite"
	"phishguard/internal/telemetry"
)

func TestGetHostIsolatesObservationsAndRunsByHost(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon_handler.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	svc := telemetry.New(st, t.TempDir())
	h := New(st, svc, nil, t.TempDir())

	pid := "11111111111111111111111111111111"
	hostA, err := st.CreateHost(ctx, model.Host{Fingerprint: "host-a|AA:AA", Hostname: "host-a"})
	if err != nil {
		t.Fatal(err)
	}
	hostB, err := st.CreateHost(ctx, model.Host{Fingerprint: "host-b|BB:BB", Hostname: "host-b"})
	if err != nil {
		t.Fatal(err)
	}
	runA, err := st.GetOrCreateRun(ctx, model.PayloadRun{PayloadID: pid, HostID: hostA.ID, SessionID: "aaaaaaaaaaaaaaaa", SourceIP: "10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	runB, err := st.GetOrCreateRun(ctx, model.PayloadRun{PayloadID: pid, HostID: hostB.ID, SessionID: "bbbbbbbbbbbbbbbb", SourceIP: "10.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertObservation(ctx, model.Observation{RunID: runA.ID, PayloadID: pid, HostID: hostA.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"host-a"}`}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertObservation(ctx, model.Observation{RunID: runB.ID, PayloadID: pid, HostID: hostB.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"host-b"}`}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/telemetry/hosts/"+hostA.ID, nil)
	req.SetPathValue("id", hostA.ID)
	rec := httptest.NewRecorder()
	h.GetHost(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GetHost status = %d body = %s", rec.Code, rec.Body.String())
	}
	var detail hostDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Observations) != 1 || detail.Observations[0].HostID != hostA.ID {
		t.Fatalf("expected only hostA observations, got %+v", detail.Observations)
	}
	if len(detail.Runs) != 1 || detail.Runs[0].HostID != hostA.ID {
		t.Fatalf("expected only hostA runs, got %+v", detail.Runs)
	}
}

func TestUpdateListenerClearsCallbackHostAndNilServiceGuard(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon_listener.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	h := New(st, nil, nil, t.TempDir())

	l, err := st.CreateListener(ctx, model.Listener{Name: "l1", BindAddr: "0.0.0.0", CallbackHost: "c2.example.test", Port: 9443})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/beacon/listeners/"+l.ID, bytes.NewBufferString(`{"callback_host":"","codec_mode":"json_b64"}`))
	req.SetPathValue("id", l.ID)
	rec := httptest.NewRecorder()
	h.UpdateListener(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateListener status = %d body = %s", rec.Code, rec.Body.String())
	}
	var updated model.Listener
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.CallbackHost != "" || updated.CodecMode != "json_b64" {
		t.Fatalf("unexpected listener after update: %+v", updated)
	}
	badReq := httptest.NewRequest(http.MethodPut, "/api/beacon/listeners/"+l.ID, bytes.NewBufferString(`{"codec_mode":"bogus"}`))
	badReq.SetPathValue("id", l.ID)
	badRec := httptest.NewRecorder()
	h.UpdateListener(badRec, badReq)
	if badRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid codec_mode status = %d", badRec.Code)
	}

	startReq := httptest.NewRequest(http.MethodPost, "/api/beacon/listeners/"+l.ID+"/start", nil)
	startReq.SetPathValue("id", l.ID)
	startRec := httptest.NewRecorder()
	h.StartListener(startRec, startReq)
	if startRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("StartListener nil svc status = %d want 503", startRec.Code)
	}
}

func TestMergeHostsMovesTelemetry(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon_merge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	svc := telemetry.New(st, t.TempDir())
	h := New(st, svc, nil, t.TempDir())

	target, err := st.CreateHost(ctx, model.Host{Fingerprint: "composite:a", Hostname: "target", Username: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	source, err := st.CreateHost(ctx, model.Host{Fingerprint: "composite:b", Hostname: "source", MACAddresses: "AA:BB:CC:DD:EE:FF"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.GetOrCreateRun(ctx, model.PayloadRun{PayloadID: "11111111111111111111111111111111", HostID: source.ID, SessionID: "aaaaaaaaaaaaaaaa"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertObservation(ctx, model.Observation{RunID: run.ID, PayloadID: run.PayloadID, HostID: source.ID, Instance: "id", ModuleType: "system.identity"}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/telemetry/hosts/"+target.ID+"/merge", bytes.NewBufferString(`{"source_host_id":"`+source.ID+`"}`))
	req.SetPathValue("id", target.ID)
	rec := httptest.NewRecorder()
	h.MergeHosts(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge status = %d body = %s", rec.Code, rec.Body.String())
	}
	if _, err := st.GetHost(ctx, source.ID); err == nil {
		t.Fatal("source host should be removed after merge")
	}
	obs, err := st.ListObservationsByHost(ctx, target.ID, 10)
	if err != nil || len(obs) != 1 {
		t.Fatalf("observations not moved: %+v err=%v", obs, err)
	}
	merged, err := st.GetHost(ctx, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if merged.MACAddresses != "AA:BB:CC:DD:EE:FF" || merged.Hostname != "target" {
		t.Fatalf("merged host fields = %+v", merged)
	}
}

func TestListRunsEnrichedFiltersAndGetRunDetail(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon_runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	svc := telemetry.New(st, t.TempDir())
	h := New(st, svc, nil, t.TempDir())

	host, err := st.CreateHost(ctx, model.Host{Fingerprint: "composite:r", Hostname: "WS-RUN-01", Username: "bob", Domain: "CORP"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID: "aaaa1111aaaa1111aaaa1111aaaa1111", BuildID: "b1", RecipeID: "rec1",
		TargetLabel: "bob@corp.test", ArtifactFilename: "AuditRun.exe", Status: model.PayloadActive,
		BehaviorSnapshotJSON: "{}", TransportSnapshotJSON: "{}", PackagingSnapshotJSON: "{}", RecipeSnapshotJSON: "{}",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID: "bbbb2222bbbb2222bbbb2222bbbb2222", BuildID: "b2", RecipeID: "rec1",
		TargetLabel: "other@corp.test", ArtifactFilename: "Other.exe", Status: model.PayloadActive,
		BehaviorSnapshotJSON: "{}", TransportSnapshotJSON: "{}", PackagingSnapshotJSON: "{}", RecipeSnapshotJSON: "{}",
	}, nil); err != nil {
		t.Fatal(err)
	}
	r1, err := st.GetOrCreateRun(ctx, model.PayloadRun{PayloadID: "aaaa1111aaaa1111aaaa1111aaaa1111", ListenerID: "lis-a", HostID: host.ID, SessionID: "1111222233334444", SourceIP: "10.0.0.11"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := st.GetOrCreateRun(ctx, model.PayloadRun{PayloadID: "bbbb2222bbbb2222bbbb2222bbbb2222", ListenerID: "lis-b", HostID: host.ID, SessionID: "5555666677778888", SourceIP: "10.0.0.22"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertObservation(ctx, model.Observation{RunID: r1.ID, PayloadID: r1.PayloadID, HostID: host.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"WS-RUN-01"}`}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertObservation(ctx, model.Observation{RunID: r2.ID, PayloadID: r2.PayloadID, HostID: host.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"WS-RUN-01"}`}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEvidenceBlobAndLink(ctx,
		model.EvidenceBlob{SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SizeBytes: 12, MimeType: "image/jpeg", RelPath: "blobs/aa/aa/a"},
		model.EvidenceLink{ID: "ev-r1", PayloadID: r1.PayloadID, RunID: r1.ID, HostID: host.ID, Category: "screenshots", Name: "r1.jpg", BlobSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertHostLink(ctx, model.HostPayloadLink{HostID: host.ID, PayloadID: r1.PayloadID, TargetLabel: "bob@corp.test", CheckinCount: 1}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertHostLink(ctx, model.HostPayloadLink{HostID: host.ID, PayloadID: r2.PayloadID, TargetLabel: "other@corp.test", CheckinCount: 1}); err != nil {
		t.Fatal(err)
	}

	// ListHosts attaches deduplicated target_labels for each host.
	hReq := httptest.NewRequest(http.MethodGet, "/api/telemetry/hosts?page=1&page_size=20", nil)
	hRec := httptest.NewRecorder()
	h.ListHosts(hRec, hReq)
	if hRec.Code != http.StatusOK {
		t.Fatalf("ListHosts status = %d body = %s", hRec.Code, hRec.Body.String())
	}
	var hostListResp struct {
		Data []model.Host `json:"data"`
	}
	if err := json.Unmarshal(hRec.Body.Bytes(), &hostListResp); err != nil {
		t.Fatal(err)
	}
	if len(hostListResp.Data) != 1 || len(hostListResp.Data[0].TargetLabels) != 2 {
		t.Fatalf("expected 2 target_labels on host, got %+v", hostListResp.Data)
	}

	// Filter by listener_id + search on target_label.
	req := httptest.NewRequest(http.MethodGet, "/api/telemetry/runs?listener_id=lis-a&q=bob@corp", nil)
	rec := httptest.NewRecorder()
	h.ListRuns(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ListRuns status = %d body = %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Data  []model.PayloadRun `json:"data"`
		Total int                `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 1 || len(listResp.Data) != 1 {
		t.Fatalf("expected 1 run, got total=%d len=%d", listResp.Total, len(listResp.Data))
	}
	got := listResp.Data[0]
	if got.ID != r1.ID || got.Hostname != "WS-RUN-01" || got.TargetLabel != "bob@corp.test" || got.ArtifactFilename != "AuditRun.exe" || got.ObservationCount != 1 || got.EvidenceCount != 1 {
		t.Fatalf("enriched run mismatch: %+v", got)
	}

	// GetRun isolates observations & evidence to that run only.
	dReq := httptest.NewRequest(http.MethodGet, "/api/telemetry/runs/"+r1.ID, nil)
	dReq.SetPathValue("id", r1.ID)
	dRec := httptest.NewRecorder()
	h.GetRun(dRec, dReq)
	if dRec.Code != http.StatusOK {
		t.Fatalf("GetRun status = %d body = %s", dRec.Code, dRec.Body.String())
	}
	var detail struct {
		Run          model.PayloadRun    `json:"run"`
		Host         *model.Host         `json:"host"`
		Observations []model.Observation `json:"observations"`
		Evidence     []model.Evidence    `json:"evidence"`
	}
	if err := json.Unmarshal(dRec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Run.ID != r1.ID || detail.Host == nil || detail.Host.ID != host.ID || len(detail.Observations) != 1 || len(detail.Evidence) != 1 {
		t.Fatalf("run detail mismatch: %+v", detail)
	}

	// Unknown run returns 404.
	nfReq := httptest.NewRequest(http.MethodGet, "/api/telemetry/runs/nonexistent", nil)
	nfReq.SetPathValue("id", "nonexistent")
	nfRec := httptest.NewRecorder()
	h.GetRun(nfRec, nfReq)
	if nfRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", nfRec.Code)
	}
}
