package artifactbuild_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"fishtool/internal/crypto"
	"fishtool/internal/domain/agent"
	"fishtool/internal/service/artifactbuild"
	beaconsvc "fishtool/internal/service/beacon"
	"fishtool/internal/store/sqlite"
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

func TestGeneratedAgentCallbackEndToEnd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("generated PE callback test only runs on Windows")
	}
	if testing.Short() {
		t.Skip("skipping C++ compile + execution in -short mode")
	}
	ctx := context.Background()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "e2e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := sqlite.New(db)
	kr, err := crypto.EnsureBeaconKeyring(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	port := freeTCPPort(t)
	listener, err := st.CreateListener(ctx, agent.Listener{Name: "e2e", BindAddr: "127.0.0.1", CallbackHost: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatal(err)
	}

	agentCfg := agent.AgentProfileConfig{
		SchemaVersion: 1, Arch: agent.ArchX64,
		Modules: []agent.ModuleInstance{
			{ID: "id", Type: "system.identity", Fields: []string{"hostname", "username"}},
			{ID: "os", Type: "system.os", Fields: []string{"os_version"}},
		},
		Actions: []agent.Action{
			{Type: "collect", Params: json.RawMessage(`{"instances":["id","os"]}`)},
			{Type: "send", Params: json.RawMessage(`{"what":"events"}`)},
			{Type: "exit"},
		},
		Wire: agent.WireProfile{
			Transport: "https_post", Method: "POST", Path: "/api/v2/device/report",
			ContentType: "application/json", BodyFormat: "json",
			Layout: json.RawMessage(`{"hostname":"$field(id.hostname)","username":"$field(id.username)","os":"$field(os.os_version)","records":"$records"}`),
		},
	}
	agentJSON, _ := json.Marshal(agentCfg)
	ap, err := st.CreateAgentProfile(ctx, agent.AgentProfile{Name: "e2e-agent", SchemaVersion: 1, Arch: "x64", ConfigJSON: string(agentJSON)})
	if err != nil {
		t.Fatal(err)
	}
	delCfg := agent.DeliveryProfileConfig{
		SchemaVersion: 1, Entry: "exe",
		Nodes: []agent.DeliveryNode{{ID: "exe", Type: "executable", Filename: "agent.exe"}},
	}
	delJSON, _ := json.Marshal(delCfg)
	dp, err := st.CreateDeliveryProfile(ctx, agent.DeliveryProfile{Name: "e2e-delivery", SchemaVersion: 1, ConfigJSON: string(delJSON)})
	if err != nil {
		t.Fatal(err)
	}
	recipe, err := st.CreateBuildRecipe(ctx, agent.BuildRecipe{
		Name: "e2e-recipe", ListenerID: listener.ID, Arch: "x64",
		AgentProfileID: ap.ID, AgentProfileRevision: ap.Revision,
		DeliveryProfileID: dp.ID, DeliveryProfileRevision: dp.Revision, OutputName: "agent.exe",
	})
	if err != nil {
		t.Fatal(err)
	}
	evidenceDir := t.TempDir()
	bsvc := artifactbuild.New(st, kr, artifactbuild.NewCompiler(), nil)
	bsvc.SetAttachmentResolver(nil)
	res, err := bsvc.Build(ctx, artifactbuild.BuildRequest{RecipeID: recipe.ID, TargetLabel: "e2e@example.test"})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	svc := beaconsvc.New(st, evidenceDir)
	svc.SetKeyring(kr)
	if err := svc.StartListener(ctx, listener.ID); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	exePath := filepath.Join(t.TempDir(), res.Filename)
	if err := os.WriteFile(exePath, res.Data, 0o700); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, exePath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run generated agent: %v (%s)", err, string(out))
	}

	deadline := time.Now().Add(8 * time.Second)
	var hostCount int
	for time.Now().Before(deadline) {
		_, total, err := st.ListHosts(ctx, "", "e2e", "", 1, 20)
		if err == nil && total > 0 {
			hostCount = total
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if hostCount == 0 {
		t.Fatal("generated agent did not deliver a callback")
	}
	obs, err := st.ListObservationsByPayload(ctx, res.PayloadID)
	if err != nil || len(obs) == 0 {
		t.Fatalf("no observations: %v", err)
	}
	hosts, _, _ := st.ListHosts(ctx, "", "", "", 1, 20)
	if len(hosts) == 0 || hosts[0].Hostname == "" || hosts[0].Hostname == "Unknown" {
		t.Fatalf("host canonical fields missing: %+v", hosts)
	}
	foundHost := false
	for _, o := range obs {
		if o.ModuleType == "system.identity" && o.DataJSON != "" {
			foundHost = true
		}
	}
	if !foundHost {
		t.Fatalf("identity observation missing: %+v", obs)
	}
}
