package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"fishtool/internal/payload/model"
	"fishtool/internal/store/sqlite"
	"fishtool/internal/telemetry"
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
