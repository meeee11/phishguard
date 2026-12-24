package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	domainagent "fishtool/internal/domain/agent"
	"fishtool/internal/store/sqlite"
)

func TestGetHostIsolatesObservationsAndRunsByHost(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "beacon_handler.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	h := New(st, nil, nil, t.TempDir())

	pid := "11111111111111111111111111111111"
	hostA, _, err := st.UpsertHost(ctx, domainagent.Host{Fingerprint: "host-a|AA:AA", Hostname: "host-a"}, domainagent.HostPayloadLink{PayloadID: pid})
	if err != nil {
		t.Fatal(err)
	}
	hostB, _, err := st.UpsertHost(ctx, domainagent.Host{Fingerprint: "host-b|BB:BB", Hostname: "host-b"}, domainagent.HostPayloadLink{PayloadID: pid})
	if err != nil {
		t.Fatal(err)
	}
	runA, err := st.GetOrCreateRun(ctx, domainagent.PayloadRun{PayloadID: pid, HostID: hostA.ID, SessionID: "aaaaaaaaaaaaaaaa", SourceIP: "10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	runB, err := st.GetOrCreateRun(ctx, domainagent.PayloadRun{PayloadID: pid, HostID: hostB.ID, SessionID: "bbbbbbbbbbbbbbbb", SourceIP: "10.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertObservation(ctx, domainagent.Observation{RunID: runA.ID, PayloadID: pid, HostID: hostA.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"host-a"}`}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertObservation(ctx, domainagent.Observation{RunID: runB.ID, PayloadID: pid, HostID: hostB.ID, Instance: "id", ModuleType: "system.identity", DataJSON: `{"hostname":"host-b"}`}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/beacon/hosts/"+hostA.ID, nil)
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

	l, err := st.CreateListener(ctx, domainagent.Listener{Name: "l1", BindAddr: "0.0.0.0", CallbackHost: "c2.example.test", Port: 9443})
	if err != nil {
		t.Fatal(err)
	}
	// Clearing callback_host with empty string must persist.
	req := httptest.NewRequest(http.MethodPut, "/api/beacon/listeners/"+l.ID, bytes.NewBufferString(`{"callback_host":""}`))
	req.SetPathValue("id", l.ID)
	rec := httptest.NewRecorder()
	h.UpdateListener(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateListener status = %d body = %s", rec.Code, rec.Body.String())
	}
	var updated domainagent.Listener
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.CallbackHost != "" {
		t.Fatalf("expected cleared callback_host, got %q", updated.CallbackHost)
	}

	// StartListener with nil listenerSvc must return 503 cleanly instead of panicking.
	startReq := httptest.NewRequest(http.MethodPost, "/api/beacon/listeners/"+l.ID+"/start", nil)
	startReq.SetPathValue("id", l.ID)
	startRec := httptest.NewRecorder()
	h.StartListener(startRec, startReq)
	if startRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("StartListener nil svc status = %d want 503", startRec.Code)
	}
}
