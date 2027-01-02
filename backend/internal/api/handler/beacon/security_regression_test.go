package beacon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"phishguard/internal/payload/model"
	"phishguard/internal/store/sqlite"
)

type stubListenerService struct {
	running   map[string]bool
	stopCalls int
}

func (s *stubListenerService) StartListener(_ context.Context, id string) error {
	s.running[id] = true
	return nil
}

func (s *stubListenerService) StopListener(_ context.Context, id string) error {
	s.stopCalls++
	s.running[id] = false
	return nil
}

func (s *stubListenerService) IsRunning(id string) bool {
	return s.running[id]
}

func TestDeleteListenerInUseDoesNotStopRunningListener(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)

	lis, err := st.CreateListener(ctx, model.Listener{Name: "live-lis", BindAddr: "127.0.0.1", Port: 9443, Status: model.ListenerRunning})
	if err != nil {
		t.Fatal(err)
	}
	beh, err := st.CreateProfile(ctx, model.KindBehavior, model.ProfileRecord{
		Name: "b1", ConfigJSON: `{"schema_version":1,"custom_source":"int main(){return 0;}"}`,
	}, "init", "admin")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := st.CreateProfile(ctx, model.KindPackaging, model.ProfileRecord{
		Name: "p1", ConfigJSON: `{"schema_version":1,"delivery":{"schema_version":1,"entry":"exe","nodes":[{"id":"exe","type":"executable","filename":"a.exe"}]}}`,
	}, "init", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRecipe(ctx, model.BuildRecipe{
		Name: "r1", Arch: model.ArchX64, OutputName: "a.exe",
		Refs: model.RecipeRefs{
			Behavior:  model.ResourceRef{ID: beh.ID, Revision: beh.Revision, Pin: "pinned"},
			Packaging: model.ResourceRef{ID: pkg.ID, Revision: pkg.Revision, Pin: "pinned"},
		},
		Endpoint: model.EndpointBinding{ListenerID: lis.ID},
	}, "init", "admin"); err != nil {
		t.Fatal(err)
	}

	stub := &stubListenerService{running: map[string]bool{lis.ID: true}}
	h := New(st, nil, nil, "")
	h.listenerSvc = stub

	req := httptest.NewRequest(http.MethodDelete, "/api/beacon/listeners/"+lis.ID, nil)
	req.SetPathValue("id", lis.ID)
	rec := httptest.NewRecorder()
	h.DeleteListener(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE in-use listener status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	if stub.stopCalls != 0 || !stub.running[lis.ID] {
		t.Fatalf("expected live in-use listener NOT to be stopped on 409; stopCalls=%d running=%v", stub.stopCalls, stub.running[lis.ID])
	}
}
