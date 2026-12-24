package artifactbuild

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"fishtool/internal/crypto"
	"fishtool/internal/doctime"
	"fishtool/internal/domain/agent"
	"fishtool/internal/peutil"
	"fishtool/internal/secret"
)

const RuntimeVersion = "agent-runtime-v2.0"

const (
	SlotPayloadIDLen      = 64
	SlotTargetLabelLen    = 256
	slotPrefix            = "__FTSLOT1_"
	baseCacheMaxEntries   = 32
	baseCacheMaxBytes     = 48 << 20
	baseCacheEntryMaxData = 24 << 20
)

type Store interface {
	GetBuildRecipe(ctx context.Context, id string) (agent.BuildRecipe, error)
	GetAgentProfile(ctx context.Context, id string) (agent.AgentProfile, error)
	GetAgentProfileRevision(ctx context.Context, id string, revision int) (agent.AgentProfile, error)
	GetDeliveryProfile(ctx context.Context, id string) (agent.DeliveryProfile, error)
	GetDeliveryProfileRevision(ctx context.Context, id string, revision int) (agent.DeliveryProfile, error)
	GetListener(ctx context.Context, id string) (agent.Listener, error)
	SaveBuildRecord(ctx context.Context, b agent.BuildRecord) (agent.BuildRecord, error)
	IssuePayload(ctx context.Context, p agent.IssuedPayload, b *agent.BuildRecord) error
	GetBuildRecord(ctx context.Context, id string) (agent.BuildRecord, error)
	ListBuildRecords(ctx context.Context, recipeID, result, buildKind string, page, pageSize int) ([]agent.BuildRecord, int, error)
	GetIssuedPayload(ctx context.Context, payloadID string) (agent.IssuedPayload, error)
	RevokeIssuedPayload(ctx context.Context, payloadID string) error
	ListIssuedPayloads(ctx context.Context, campaignID string, page, pageSize int) ([]agent.IssuedPayload, int, error)
}

type Service struct {
	catalog  *Catalog
	compiler *Compiler
	store    Store
	pe       *peutil.Service
	keyring  *crypto.BeaconKeyring
	attach   AttachmentResolver

	cacheMu  sync.Mutex
	cache    map[string]*baseEntry
	cacheOrd []string
	cacheB   int64
	inflight map[string]*baseInflight
}

type baseEntry struct {
	key      string
	data     []byte
	slots    map[string]slotLocation
	baseID   string
	fallback bool
}

type slotLocation struct {
	spec    slotSpec
	marker  []byte
	offsets []int
}

type slotSpec struct {
	name string
	size int
}

type baseInflight struct {
	done  chan struct{}
	entry *baseEntry
	err   error
}

func New(st Store, kr *crypto.BeaconKeyring, compiler *Compiler, attach AttachmentResolver) *Service {
	if compiler == nil {
		compiler = NewCompiler()
	}
	return &Service{
		catalog:  NewCatalog(),
		compiler: compiler,
		store:    st,
		pe:       &peutil.Service{},
		keyring:  kr,
		attach:   attach,
		cache:    map[string]*baseEntry{},
		inflight: map[string]*baseInflight{},
	}
}

func (s *Service) Catalog() *Catalog                           { return s.catalog }
func (s *Service) Compiler() *Compiler                         { return s.compiler }
func (s *Service) SetKeyring(kr *crypto.BeaconKeyring)         { s.keyring = kr }
func (s *Service) SetAttachmentResolver(fn AttachmentResolver) { s.attach = fn }

// BuildRequest describes one target build. RecipeID is required; listener and
// callback overrides are optional (recipe values take precedence unless
// explicitly overridden by caller).
type BuildRequest struct {
	RecipeID     string
	ListenerID   string
	CallbackHost string
	CallbackPort int
	CampaignID   string
	TargetID     string
	TargetLabel  string
	Source       string // manual | campaign | distribution
	OutputName   string
	ExpiresInSec int // 0 = no expiry
}

type BuildResult struct {
	BuildID      string
	PayloadID    string
	RecipeID     string
	OutputKind   string
	Filename     string
	Data         []byte
	SHA256       string
	ManifestJSON string
	Password     string
	Delivery     *Deliverable
	BuildKind    string
	DurationMs   int64
	ServerHost   string
	ServerPort   int
	KeyID        string
}

type ResolvedBuild struct {
	Recipe          agent.BuildRecipe
	AgentRecord     agent.AgentProfile
	AgentProfile    agent.AgentProfileConfig
	DeliveryRecord  agent.DeliveryProfile
	DeliveryProfile agent.DeliveryProfileConfig
	Listener        *agent.Listener
	ServerHost      string
	ServerPort      int
	KeyID           string
	PubN            string
	PubE            string
	Arch            agent.Arch
	OutputName      string
	SnapshotJSON    string
}

func (s *Service) ResolveBuild(ctx context.Context, req BuildRequest) (*ResolvedBuild, error) {
	if strings.TrimSpace(req.RecipeID) == "" {
		return nil, fmt.Errorf("recipe_id is required")
	}
	if s.store == nil {
		return nil, fmt.Errorf("build store not configured")
	}
	recipe, err := s.store.GetBuildRecipe(ctx, req.RecipeID)
	if err != nil {
		return nil, fmt.Errorf("load recipe: %w", err)
	}
	apRec, err := s.store.GetAgentProfile(ctx, recipe.AgentProfileID)
	if err != nil {
		return nil, fmt.Errorf("load agent profile: %w", err)
	}
	if recipe.AgentProfileRevision > 0 {
		revRec, rerr := s.store.GetAgentProfileRevision(ctx, recipe.AgentProfileID, recipe.AgentProfileRevision)
		if rerr != nil {
			return nil, fmt.Errorf("load agent profile revision %d: %w", recipe.AgentProfileRevision, rerr)
		}
		apRec = revRec
	}
	apCfg, err := apRec.DecodeConfig()
	if err != nil {
		return nil, err
	}
	if err := ValidateAgentProfile(apCfg); err != nil {
		return nil, fmt.Errorf("agent profile invalid: %w", err)
	}
	if recipe.Arch != "" && apCfg.Arch != "" && string(apCfg.Arch) != recipe.Arch {
		return nil, fmt.Errorf("recipe arch %q differs from agent profile arch %q", recipe.Arch, apCfg.Arch)
	}
	arch := apCfg.Arch
	if arch == "" {
		arch = agent.Arch(recipe.Arch)
	}
	if arch == "" {
		arch = agent.ArchX64
	}
	if !arch.Valid() {
		return nil, fmt.Errorf("invalid arch %q", arch)
	}
	apCfg.Arch = arch
	dpRec, err := s.store.GetDeliveryProfile(ctx, recipe.DeliveryProfileID)
	if err != nil {
		return nil, fmt.Errorf("load delivery profile: %w", err)
	}
	if recipe.DeliveryProfileRevision > 0 {
		revRec, rerr := s.store.GetDeliveryProfileRevision(ctx, recipe.DeliveryProfileID, recipe.DeliveryProfileRevision)
		if rerr != nil {
			return nil, fmt.Errorf("load delivery profile revision %d: %w", recipe.DeliveryProfileRevision, rerr)
		}
		dpRec = revRec
	}
	dpCfg, err := dpRec.DecodeConfig()
	if err != nil {
		return nil, err
	}
	if err := ValidateDeliveryProfile(dpCfg); err != nil {
		return nil, fmt.Errorf("delivery profile invalid: %w", err)
	}
	listenerID := firstNonEmpty(req.ListenerID, recipe.ListenerID)
	var listener *agent.Listener
	if listenerID != "" {
		l, err := s.store.GetListener(ctx, listenerID)
		if err != nil {
			return nil, fmt.Errorf("load listener: %w", err)
		}
		listener = &l
	}
	host := firstNonEmpty(req.CallbackHost, recipe.CallbackHost)
	if host == "" && listener != nil {
		host = listener.CallbackHost
		if host == "" {
			host = listener.EffectiveCallbackHost()
		}
	}
	port := req.CallbackPort
	if port <= 0 {
		port = recipe.CallbackPort
	}
	if port <= 0 && listener != nil {
		port = listener.Port
	}
	if strings.TrimSpace(host) == "" {
		return nil, fmt.Errorf("callback host is empty (set listener, recipe callback_host, or request override)")
	}
	if err := validateCallbackHost(host); err != nil {
		return nil, err
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("callback port %d is out of range", port)
	}
	if s.keyring == nil {
		return nil, fmt.Errorf("beacon keyring not configured")
	}
	keyID, priv := s.keyring.ActiveKey()
	if keyID == "" || priv == nil {
		return nil, fmt.Errorf("no active beacon key")
	}
	pubN, pubE, ok := s.keyring.PublicKeyHex(keyID)
	if !ok {
		return nil, fmt.Errorf("active beacon key material unavailable")
	}
	outputName := firstNonEmpty(req.OutputName, recipe.OutputName)
	if outputName == "" {
		outputName = "agent.exe"
	}
	if strings.ContainsAny(outputName, `/\:`) {
		return nil, fmt.Errorf("output_name contains path characters")
	}
	rb := &ResolvedBuild{
		Recipe: recipe, AgentRecord: apRec, AgentProfile: apCfg,
		DeliveryRecord: dpRec, DeliveryProfile: dpCfg, Listener: listener,
		ServerHost: host, ServerPort: port, KeyID: keyID, PubN: pubN, PubE: pubE,
		Arch: arch, OutputName: outputName,
	}
	snap := map[string]any{
		"runtime_version":           RuntimeVersion,
		"recipe_id":                 recipe.ID,
		"recipe_revision":           recipe.Revision,
		"agent_profile_id":          apRec.ID,
		"agent_profile_revision":    apRec.Revision,
		"delivery_profile_id":       dpRec.ID,
		"delivery_profile_revision": dpRec.Revision,
		"arch":                      arch,
		"callback_host":             host,
		"callback_port":             port,
		"key_id":                    keyID,
		"output_name":               outputName,
		"agent_profile":             json.RawMessage(apRec.ConfigJSON),
		"delivery_profile":          json.RawMessage(dpRec.ConfigJSON),
	}
	b, _ := json.Marshal(snap)
	rb.SnapshotJSON = string(b)
	return rb, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

var customEntrypointRE = regexp.MustCompile(`\b(?:w?WinMain|main)\s*\(`)

// ValidateAgentProfile validates the declarative profile at save time.
func ValidateAgentProfile(cfg agent.AgentProfileConfig) error {
	c := NewCatalog()
	if cfg.SchemaVersion != 0 && cfg.SchemaVersion != 1 {
		return fmt.Errorf("unsupported schema_version %d", cfg.SchemaVersion)
	}
	if cfg.Arch != "" && !cfg.Arch.Valid() {
		return fmt.Errorf("invalid arch %q", cfg.Arch)
	}
	mode := cfg.SourceMode
	if mode == "" {
		mode = "declarative"
	}
	if mode != "declarative" && mode != "custom" {
		return fmt.Errorf("invalid source_mode %q", mode)
	}
	if mode == "custom" {
		if strings.TrimSpace(cfg.CustomSource) == "" {
			return fmt.Errorf("custom source_mode requires custom_source")
		}
		if err := ValidateSafeIncludes(cfg.CustomSource); err != nil {
			return err
		}
		if !customEntrypointRE.MatchString(cfg.CustomSource) {
			return fmt.Errorf("custom_source must define main() or WinMain()")
		}
		// Validate wire settings when present so server-side decoding & headers stay safe.
		if cfg.Wire.BodyFormat != "" || len(bytes.TrimSpace(cfg.Wire.Layout)) > 0 ||
			cfg.Wire.UserAgent != "" || cfg.Wire.ContentType != "" || cfg.Wire.Path != "" || len(cfg.Wire.Headers) > 0 {
			w := cfg.Wire
			if w.BodyFormat == "" {
				w.BodyFormat = "json"
			}
			if len(bytes.TrimSpace(w.Layout)) == 0 {
				w.Layout = json.RawMessage(`{"records":"$records"}`)
			}
			if err := agent.ValidateWireLayout(w, nil, func(_, _ string) (agent.FieldSpec, bool) {
				return agent.FieldSpec{}, false
			}); err != nil {
				return err
			}
		}
		return nil
	}
	if cfg.Runtime.SandboxSleepSec < 0 || cfg.Runtime.SandboxSleepSec > 3600 {
		return fmt.Errorf("runtime.sandbox_sleep_sec must be in [0,3600]")
	}
	if cfg.Runtime.ExecutionTimeoutSec < 0 || cfg.Runtime.ExecutionTimeoutSec > 86400 {
		return fmt.Errorf("runtime.execution_timeout_sec must be in [0,86400]")
	}
	if len(cfg.Modules) == 0 {
		return fmt.Errorf("at least one collector module is required")
	}
	fieldLookup := map[string]map[string]agent.FieldSpec{}
	seenInst := map[string]bool{}
	for _, inst := range cfg.Modules {
		if strings.TrimSpace(inst.ID) == "" {
			return fmt.Errorf("module instance id is required")
		}
		if !cppIdentRE.MatchString(inst.ID) {
			return fmt.Errorf("module instance id %q must be a C++ identifier containing only letters, digits, and underscore", inst.ID)
		}
		if seenInst[inst.ID] {
			return fmt.Errorf("duplicate module instance id %q", inst.ID)
		}
		seenInst[inst.ID] = true
		if _, ok := c.Module(inst.Type); !ok {
			return fmt.Errorf("module instance %s uses unknown module type %q", inst.ID, inst.Type)
		}
		fields, err := c.ResolveFields(inst)
		if err != nil {
			return fmt.Errorf("module instance %s: %w", inst.ID, err)
		}
		if len(fields) == 0 {
			return fmt.Errorf("module instance %s has no selected fields", inst.ID)
		}
		keys := make([]string, len(fields))
		m := map[string]agent.FieldSpec{}
		for i, f := range fields {
			keys[i] = f.Key
			m[f.Key] = f
		}
		fieldLookup[inst.ID] = m
		if _, err := c.RenderModule(inst, keys); err != nil {
			return fmt.Errorf("module instance %s: %w", inst.ID, err)
		}
	}
	if len(cfg.Actions) == 0 {
		return fmt.Errorf("at least one action is required")
	}
	for i, act := range cfg.Actions {
		def, ok := c.Action(act.Type)
		if !ok {
			return fmt.Errorf("action[%d] unknown type %q", i, act.Type)
		}
		if err := def.Validate(act.Params, &cfg); err != nil {
			return fmt.Errorf("action[%d] %s: %w", i, act.Type, err)
		}
		if strings.TrimSpace(act.When) != "" {
			if _, err := conditionCpp(act.When); err != nil {
				return fmt.Errorf("action[%d] when: %w", i, err)
			}
		}
		if act.OnError != "" && act.OnError != "abort" && act.OnError != "continue" {
			return fmt.Errorf("action[%d] on_error must be abort or continue", i)
		}
	}
	wire := cfg.Wire
	if err := agent.ValidateWireLayout(wire, cfg.Modules, func(instance, field string) (agent.FieldSpec, bool) {
		m, ok := fieldLookup[instance]
		if !ok {
			return agent.FieldSpec{}, false
		}
		f, ok := m[field]
		return f, ok
	}); err != nil {
		return err
	}
	if wire.BodyFormat == "form" || wire.BodyFormat == "multipart" {
		var root any
		if err := json.Unmarshal(wire.Layout, &root); err != nil {
			return fmt.Errorf("parse wire layout: %w", err)
		}
		if _, ok := root.(map[string]any); !ok {
			return fmt.Errorf("wire body_format %s requires an object layout", wire.BodyFormat)
		}
	}
	return nil
}

// CheckResolved validates attachments and toolchain for a resolved build
// without compiling; used by precheck/status endpoints.
func (s *Service) CheckResolved(ctx context.Context, rb *ResolvedBuild) error {
	return s.checkResolved(ctx, rb, true)
}

func (s *Service) checkResolved(ctx context.Context, rb *ResolvedBuild, compileCustom bool) error {
	if _, err := s.compiler.resolve(rb.Arch); err != nil {
		return err
	}
	// Validate code generation / layout now instead of waiting for Build.
	src, err := s.catalog.GenerateCpp(CodegenInput{
		Profile: rb.AgentProfile, ServerHost: rb.ServerHost, ServerPort: rb.ServerPort,
		KeyID: rb.KeyID, PubN: rb.PubN, PubE: rb.PubE,
		PayloadID: slotMarker(payloadSlotSpec), TargetLabel: slotMarker(targetSlotSpec),
		ClientVersion: RuntimeVersion,
	})
	if err != nil {
		return fmt.Errorf("generate agent source: %w", err)
	}
	if rb.AgentProfile.SourceMode == "custom" && compileCustom {
		if _, err := s.compiler.Compile(ctx, rb.Arch, src); err != nil {
			return fmt.Errorf("custom source compile check: %w", err)
		}
	}
	// Verify executable appearance attachments.
	for _, pair := range []struct{ name, id string }{
		{"icon", rb.AgentProfile.Executable.IconAttachmentID},
		{"resources", rb.AgentProfile.Executable.ResourcesAttachmentID},
		{"signature", rb.AgentProfile.Executable.SignatureAttachmentID},
	} {
		if pair.id != "" {
			if s.attach == nil {
				return fmt.Errorf("executable %s attachment configured but attachment resolver unavailable", pair.name)
			}
			if _, _, err := s.attach(pair.id); err != nil {
				return fmt.Errorf("executable %s attachment %s: %w", pair.name, pair.id, err)
			}
		}
	}
	// Verify delivery document assets.
	for _, n := range rb.DeliveryProfile.Nodes {
		if n.Type == "document" {
			if s.attach == nil {
				return fmt.Errorf("document node %s requires attachment resolver", n.ID)
			}
			if _, _, err := s.attach(n.AssetID); err != nil {
				return fmt.Errorf("document node %s attachment %s: %w", n.ID, n.AssetID, err)
			}
		}
	}
	return nil
}

// Build resolves and builds one target deliverable, issuing a payload only
// after the final artifact is produced.
func (s *Service) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	start := time.Now()
	rb, err := s.ResolveBuild(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := s.checkResolved(ctx, rb, false); err != nil {
		return nil, err
	}
	if req.ExpiresInSec < 0 || req.ExpiresInSec > 10*365*24*3600 {
		return nil, fmt.Errorf("expires_in_sec must be in [0,315360000]")
	}
	var expiresAt doctime.Instant
	if req.ExpiresInSec > 0 {
		expiresAt = doctime.New(time.Now().Add(time.Duration(req.ExpiresInSec) * time.Second))
	}
	payloadID, err := secret.Token(128)
	if err != nil {
		return nil, err
	}
	targetLabel := strings.TrimSpace(req.TargetLabel)
	if targetLabel == "" {
		targetLabel = "test"
	}
	if strings.ContainsRune(targetLabel, 0) || len(targetLabel) >= SlotTargetLabelLen {
		return nil, fmt.Errorf("target_label exceeds %d-byte slot limit", SlotTargetLabelLen-1)
	}
	stageTimings := map[string]int64{}
	buildID, _ := secret.Token(128)

	finalize := func(exe []byte, buildKind string) (*BuildResult, error) {
		t0 := time.Now()
		del, err := buildDeliverable(deliveryInput{
			Profile: rb.DeliveryProfile, Exe: exe, Resolver: s.attach,
			PayloadID: payloadID, TargetLabel: targetLabel, OutputName: rb.OutputName, Now: time.Now(),
		})
		if err != nil {
			return nil, err
		}
		stageTimings["delivery_ms"] = time.Since(t0).Milliseconds()
		sha := sha256HexBytes(del.Data)
		manifestJSON := del.ManifestJSON()
		if del.Password != "" {
			manifestJSON = maybeAddPasswordMeta(manifestJSON, len(del.Password) > 0)
		}
		agentSnapshot, _ := json.Marshal(rb.AgentProfile)
		deliverySnapshot, _ := json.Marshal(rb.DeliveryProfile)
		buildRec := agent.BuildRecord{
			ID: buildID, RecipeID: rb.Recipe.ID, RecipeRevision: rb.Recipe.Revision,
			AgentProfileID: rb.AgentRecord.ID, AgentProfileRevision: rb.AgentRecord.Revision,
			DeliveryProfileID: rb.DeliveryRecord.ID, DeliveryProfileRevision: rb.DeliveryRecord.Revision,
			Arch: string(rb.Arch), BuildKind: buildKind,
			CampaignID: req.CampaignID, TargetID: req.TargetID, TargetLabel: targetLabel,
			PayloadID: payloadID, Result: "success", DurationMs: time.Since(start).Milliseconds(),
			SnapshotJSON: rb.SnapshotJSON, OutputKind: del.Kind,
			ArtifactFilename: del.Filename, ArtifactSHA256: sha, ManifestJSON: manifestJSON,
		}
		if b, err := json.Marshal(stageTimings); err == nil {
			buildRec.StageTimingsJSON = string(b)
		}
		issued := agent.IssuedPayload{
			PayloadID: payloadID, BuildID: buildID, RecipeID: rb.Recipe.ID,
			CampaignID: req.CampaignID, TargetID: req.TargetID, TargetLabel: targetLabel,
			Source: firstNonEmpty(req.Source, "manual"), KeyID: rb.KeyID,
			OutputKind: del.Kind, ArtifactFilename: del.Filename, ArtifactSHA256: sha,
			ManifestJSON: manifestJSON, AgentSnapshotJSON: string(agentSnapshot), DeliverySnapshotJSON: string(deliverySnapshot),
			ArtifactPassword: del.Password, Status: agent.PayloadActive, ExpiresAt: expiresAt,
		}
		if s.store != nil {
			if err := s.store.IssuePayload(ctx, issued, &buildRec); err != nil {
				return nil, fmt.Errorf("issue payload: %w", err)
			}
		}
		_ = buildID
		return &BuildResult{
			BuildID: buildID, PayloadID: payloadID, RecipeID: rb.Recipe.ID,
			OutputKind: del.Kind, Filename: del.Filename, Data: del.Data, SHA256: sha,
			ManifestJSON: manifestJSON, Password: del.Password, Delivery: del,
			BuildKind: buildKind, DurationMs: time.Since(start).Milliseconds(),
			ServerHost: rb.ServerHost, ServerPort: rb.ServerPort, KeyID: rb.KeyID,
		}, nil
	}

	// Custom source escape hatch: compile per target with real identity values.
	if rb.AgentProfile.SourceMode == "custom" {
		t0 := time.Now()
		src, err := s.catalog.GenerateCpp(CodegenInput{
			Profile: rb.AgentProfile, ServerHost: rb.ServerHost, ServerPort: rb.ServerPort,
			KeyID: rb.KeyID, PubN: rb.PubN, PubE: rb.PubE,
			PayloadID: payloadID, TargetLabel: targetLabel, ClientVersion: RuntimeVersion,
		})
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		exe, err := s.compiler.Compile(ctx, rb.Arch, src)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		exe, err = s.applyAppearance(exe, rb)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		exe, err = s.applySignature(exe, rb)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		stageTimings["compile_ms"] = time.Since(t0).Milliseconds()
		res, err := finalize(exe, agent.BuildKindFull)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		return res, nil
	}

	// Declarative path: compile/cache a base with identity markers, then patch.
	key, err := s.baseKey(rb)
	if err != nil {
		return nil, err
	}
	entry, err := s.getOrBuildBase(ctx, key, rb)
	if err != nil {
		s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindBase, err, time.Since(start).Milliseconds())
		return nil, err
	}
	if entry == nil || entry.data == nil {
		// fallback to full build
		t0 := time.Now()
		src, err := s.catalog.GenerateCpp(CodegenInput{
			Profile: rb.AgentProfile, ServerHost: rb.ServerHost, ServerPort: rb.ServerPort,
			KeyID: rb.KeyID, PubN: rb.PubN, PubE: rb.PubE,
			PayloadID: payloadID, TargetLabel: targetLabel, ClientVersion: RuntimeVersion,
		})
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		exe, err := s.compiler.Compile(ctx, rb.Arch, src)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		exe, err = s.applyAppearance(exe, rb)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		exe, err = s.applySignature(exe, rb)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		stageTimings["compile_ms"] = time.Since(t0).Milliseconds()
		res, err := finalize(exe, agent.BuildKindFull)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindFull, err, time.Since(start).Milliseconds())
			return nil, err
		}
		return res, nil
	}

	t0 := time.Now()
	exe := bytes.Clone(entry.data)
	if err := patchSlot(exe, entry.slots["PAYLOAD_ID"], payloadID); err != nil {
		s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindTarget, err, time.Since(start).Milliseconds())
		return nil, err
	}
	if err := patchSlot(exe, entry.slots["TARGET_LABEL"], targetLabel); err != nil {
		s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindTarget, err, time.Since(start).Milliseconds())
		return nil, err
	}
	if rb.AgentProfile.Executable.SignatureAttachmentID != "" {
		exe, err = s.applySignature(exe, rb)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindTarget, err, time.Since(start).Milliseconds())
			return nil, err
		}
	} else {
		exe = peutil.RefreshChecksum(exe)
	}
	stageTimings["patch_ms"] = time.Since(t0).Milliseconds()
	res, err := finalize(exe, agent.BuildKindTarget)
	if err != nil {
		s.recordFailure(ctx, buildID, rb, req, targetLabel, agent.BuildKindTarget, err, time.Since(start).Milliseconds())
		return nil, err
	}
	return res, nil
}

func maybeAddPasswordMeta(manifestJSON string, hasPassword bool) string {
	if !hasPassword {
		return manifestJSON
	}
	var m map[string]any
	if json.Unmarshal([]byte(manifestJSON), &m) != nil {
		return manifestJSON
	}
	m["password_required"] = true
	b, _ := json.Marshal(m)
	return string(b)
}

func (s *Service) recordFailure(ctx context.Context, buildID string, rb *ResolvedBuild, req BuildRequest, targetLabel, kind string, buildErr error, durMs int64) {
	if s.store == nil || rb == nil {
		return
	}
	rec := agent.BuildRecord{
		ID: buildID, RecipeID: rb.Recipe.ID, RecipeRevision: rb.Recipe.Revision,
		AgentProfileID: rb.AgentRecord.ID, AgentProfileRevision: rb.AgentRecord.Revision,
		DeliveryProfileID: rb.DeliveryRecord.ID, DeliveryProfileRevision: rb.DeliveryRecord.Revision,
		Arch: string(rb.Arch), BuildKind: kind, CampaignID: req.CampaignID, TargetID: req.TargetID,
		TargetLabel: targetLabel, Result: "failure", ErrorMessage: buildErr.Error(),
		DurationMs: durMs, SnapshotJSON: rb.SnapshotJSON, StageTimingsJSON: "{}", ManifestJSON: "{}",
	}
	_, _ = s.store.SaveBuildRecord(ctx, rec)
}

// ---- base cache ----

func (s *Service) baseKey(rb *ResolvedBuild) (string, error) {
	h := sha256.New()
	write := func(label, value string) {
		h.Write([]byte(label))
		h.Write([]byte{0})
		h.Write([]byte(value))
		h.Write([]byte{0})
	}
	profileJSON, err := json.Marshal(rb.AgentProfile)
	if err != nil {
		return "", err
	}
	write("runtime", RuntimeVersion)
	write("profile", string(profileJSON))
	write("arch", string(rb.Arch))
	write("host", rb.ServerHost)
	write("port", fmt.Sprintf("%d", rb.ServerPort))
	write("key_id", rb.KeyID)
	write("pub_n", rb.PubN)
	write("pub_e", rb.PubE)
	write("compiler", s.compiler.Identity(rb.Arch))
	write("icon", rb.AgentProfile.Executable.IconAttachmentID)
	write("resources", rb.AgentProfile.Executable.ResourcesAttachmentID)
	write("strip_manifest", fmt.Sprintf("%v", rb.AgentProfile.Executable.StripManifest))
	for _, id := range []string{rb.AgentProfile.Executable.IconAttachmentID, rb.AgentProfile.Executable.ResourcesAttachmentID} {
		if id == "" {
			continue
		}
		if s.attach == nil {
			return "", fmt.Errorf("appearance attachment %s requires attachment resolver", id)
		}
		data, _, err := s.attach(id)
		if err != nil {
			return "", fmt.Errorf("resolve appearance attachment %s: %w", id, err)
		}
		sum := sha256.Sum256(data)
		write("asset:"+id, hex.EncodeToString(sum[:]))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func slotMarker(spec slotSpec) string {
	head := slotPrefix + spec.name + "__"
	if len(head) >= spec.size {
		panic("slot head exceeds slot size")
	}
	return head + strings.Repeat("0", spec.size-len(head))
}

var payloadSlotSpec = slotSpec{name: "PAYLOAD_ID", size: SlotPayloadIDLen}
var targetSlotSpec = slotSpec{name: "TARGET_LABEL", size: SlotTargetLabelLen}

func (s *Service) getOrBuildBase(ctx context.Context, key string, rb *ResolvedBuild) (*baseEntry, error) {
	s.cacheMu.Lock()
	if e, ok := s.cache[key]; ok {
		s.touchLocked(key)
		s.cacheMu.Unlock()
		if e.fallback || e.data == nil {
			return nil, nil
		}
		return e, nil
	}
	if call, ok := s.inflight[key]; ok {
		s.cacheMu.Unlock()
		select {
		case <-call.done:
			if call.entry != nil && (call.entry.fallback || call.entry.data == nil) {
				return nil, nil
			}
			return call.entry, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &baseInflight{done: make(chan struct{})}
	s.inflight[key] = call
	s.cacheMu.Unlock()

	// Detach from a single caller's cancellation so sibling singleflight
	// waiters are not failed if the first caller disconnects.
	buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Minute)
	defer cancel()
	entry, err := s.buildBase(buildCtx, key, rb)
	s.cacheMu.Lock()
	delete(s.inflight, key)
	call.entry, call.err = entry, err
	close(call.done)
	if err == nil && entry != nil {
		if entry.fallback || int64(len(entry.data)) <= baseCacheEntryMaxData {
			s.putLocked(entry)
		}
	}
	s.cacheMu.Unlock()
	if entry != nil && (entry.fallback || entry.data == nil) {
		return nil, err
	}
	return entry, err
}

func (s *Service) touchLocked(key string) {
	for i, k := range s.cacheOrd {
		if k == key {
			if i > 0 {
				s.cacheOrd = append(s.cacheOrd[:i], s.cacheOrd[i+1:]...)
				s.cacheOrd = append([]string{key}, s.cacheOrd...)
			}
			return
		}
	}
}

func (s *Service) putLocked(e *baseEntry) {
	if old, ok := s.cache[e.key]; ok {
		s.cacheB -= int64(len(old.data))
	} else {
		s.cacheOrd = append([]string{e.key}, s.cacheOrd...)
	}
	s.cache[e.key] = e
	s.cacheB += int64(len(e.data))
	for len(s.cacheOrd) > baseCacheMaxEntries || (s.cacheB > baseCacheMaxBytes && len(s.cacheOrd) > 1) {
		victim := s.cacheOrd[len(s.cacheOrd)-1]
		s.cacheOrd = s.cacheOrd[:len(s.cacheOrd)-1]
		if old, ok := s.cache[victim]; ok {
			s.cacheB -= int64(len(old.data))
			delete(s.cache, victim)
		}
	}
}

func (s *Service) buildBase(ctx context.Context, key string, rb *ResolvedBuild) (*baseEntry, error) {
	start := time.Now()
	src, err := s.catalog.GenerateCpp(CodegenInput{
		Profile: rb.AgentProfile, ServerHost: rb.ServerHost, ServerPort: rb.ServerPort,
		KeyID: rb.KeyID, PubN: rb.PubN, PubE: rb.PubE,
		PayloadID: slotMarker(payloadSlotSpec), TargetLabel: slotMarker(targetSlotSpec),
		ClientVersion: RuntimeVersion,
	})
	if err != nil {
		return nil, err
	}
	exe, err := s.compiler.Compile(ctx, rb.Arch, src)
	if err != nil {
		return nil, err
	}
	exe, err = s.applyAppearance(exe, rb)
	if err != nil {
		return nil, err
	}
	entry := &baseEntry{key: key, data: exe, slots: map[string]slotLocation{}}
	for name, spec := range map[string]slotSpec{"PAYLOAD_ID": payloadSlotSpec, "TARGET_LABEL": targetSlotSpec} {
		marker := []byte(slotMarker(spec))
		offsets := peutil.FindSlotOffsets(exe, marker)
		if len(offsets) == 0 {
			// Signal fallback; clear data to avoid keeping a useless binary.
			entry.data = nil
			entry.fallback = true
			return entry, nil
		}
		entry.slots[name] = slotLocation{spec: spec, marker: marker, offsets: offsets}
	}
	baseID, _ := secret.Token(128)
	entry.baseID = baseID
	rec := agent.BuildRecord{
		ID: baseID, RecipeID: rb.Recipe.ID, RecipeRevision: rb.Recipe.Revision,
		AgentProfileID: rb.AgentRecord.ID, AgentProfileRevision: rb.AgentRecord.Revision,
		DeliveryProfileID: rb.DeliveryRecord.ID, DeliveryProfileRevision: rb.DeliveryRecord.Revision,
		Arch: string(rb.Arch), BuildKind: agent.BuildKindBase, Result: "success",
		DurationMs: time.Since(start).Milliseconds(), SnapshotJSON: rb.SnapshotJSON,
		StageTimingsJSON: fmt.Sprintf(`{"compile_ms":%d}`, time.Since(start).Milliseconds()),
		ManifestJSON:     "{}",
	}
	if s.store != nil {
		_, _ = s.store.SaveBuildRecord(ctx, rec)
	}
	return entry, nil
}

func patchSlot(data []byte, loc slotLocation, value string) error {
	if len(loc.offsets) == 0 || len(loc.marker) == 0 {
		return fmt.Errorf("slot marker offsets not available")
	}
	if strings.ContainsRune(value, 0) {
		return fmt.Errorf("identity value contains NUL")
	}
	if len(value) >= len(loc.marker) {
		return fmt.Errorf("identity value (%d bytes) exceeds slot size %d", len(value), len(loc.marker))
	}
	for _, off := range loc.offsets {
		end := off + len(loc.marker)
		if end > len(data) || !bytes.Equal(data[off:end], loc.marker) {
			return fmt.Errorf("slot marker corrupted at offset %d", off)
		}
		copy(data[off:end], value)
		for i := off + len(value); i < end; i++ {
			data[i] = 0
		}
	}
	for _, off := range loc.offsets {
		end := off + len(loc.marker)
		if string(data[off:off+len(value)]) != value {
			return fmt.Errorf("slot verification failed at offset %d", off)
		}
		for i := off + len(value); i < end; i++ {
			if data[i] != 0 {
				return fmt.Errorf("slot padding verification failed at offset %d", off)
			}
		}
	}
	return nil
}

func (s *Service) applyAppearance(exe []byte, rb *ResolvedBuild) ([]byte, error) {
	opts := rb.AgentProfile.Executable
	if opts.IconAttachmentID == "" && opts.ResourcesAttachmentID == "" && !opts.StripManifest {
		return exe, nil
	}
	tmpDir, err := mkTempDir("fishtool-appearance-")
	if err != nil {
		return nil, err
	}
	defer removeTempDir(tmpDir)
	exePath := filepath.Join(tmpDir, "agent.exe")
	if err := writeTempFile(exePath, exe); err != nil {
		return nil, err
	}
	out := exe
	if opts.ResourcesAttachmentID != "" {
		if s.attach == nil {
			return nil, fmt.Errorf("resources attachment configured but resolver missing")
		}
		src, _, err := s.attach(opts.ResourcesAttachmentID)
		if err != nil {
			return nil, fmt.Errorf("resolve resources attachment: %w", err)
		}
		srcPath := filepath.Join(tmpDir, "source.exe")
		if err := writeTempFile(srcPath, src); err != nil {
			return nil, err
		}
		out, err = s.pe.CopyAllResources(srcPath, exePath)
		if err != nil {
			return nil, fmt.Errorf("copy resources: %w", err)
		}
		if err := writeTempFile(exePath, out); err != nil {
			return nil, err
		}
	}
	if opts.IconAttachmentID != "" {
		if s.attach == nil {
			return nil, fmt.Errorf("icon attachment configured but resolver missing")
		}
		icon, _, err := s.attach(opts.IconAttachmentID)
		if err != nil {
			return nil, fmt.Errorf("resolve icon attachment: %w", err)
		}
		iconPath := filepath.Join(tmpDir, "icon.ico")
		if err := writeTempFile(iconPath, icon); err != nil {
			return nil, err
		}
		out, err = s.pe.ReplaceIcon(exePath, iconPath)
		if err != nil {
			return nil, fmt.Errorf("replace icon: %w", err)
		}
		if err := writeTempFile(exePath, out); err != nil {
			return nil, err
		}
	}
	if opts.StripManifest {
		out, err = s.pe.StripManifest(exePath)
		if err != nil {
			return nil, fmt.Errorf("strip manifest: %w", err)
		}
		if err := writeTempFile(exePath, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) applySignature(exe []byte, rb *ResolvedBuild) ([]byte, error) {
	id := rb.AgentProfile.Executable.SignatureAttachmentID
	if id == "" {
		return exe, nil
	}
	if s.attach == nil {
		return nil, fmt.Errorf("signature attachment configured but resolver missing")
	}
	cert, _, err := s.attach(id)
	if err != nil {
		return nil, fmt.Errorf("resolve signature attachment: %w", err)
	}
	tmpDir, err := mkTempDir("fishtool-sign-")
	if err != nil {
		return nil, err
	}
	defer removeTempDir(tmpDir)
	exePath := filepath.Join(tmpDir, "agent.exe")
	if err := writeTempFile(exePath, exe); err != nil {
		return nil, err
	}
	out, err := s.pe.AddSignature(exePath, cert)
	if err != nil {
		return nil, fmt.Errorf("attach signature blob: %w", err)
	}
	return out, nil
}

func (s *Service) InvalidateBaseCache() {
	s.cacheMu.Lock()
	s.cache = map[string]*baseEntry{}
	s.cacheOrd = nil
	s.cacheB = 0
	s.cacheMu.Unlock()
}

// ValidateRecipeForSave validates referenced profiles/listener and delivery
// structure prior to persisting a recipe.
func (s *Service) ValidateRecipeForSave(ctx context.Context, recipe agent.BuildRecipe) error {
	if strings.TrimSpace(recipe.Name) == "" {
		return fmt.Errorf("recipe name is required")
	}
	if recipe.AgentProfileID == "" {
		return fmt.Errorf("agent_profile_id is required")
	}
	ap, err := s.store.GetAgentProfile(ctx, recipe.AgentProfileID)
	if err != nil {
		return fmt.Errorf("agent profile: %w", err)
	}
	apCfg, err := ap.DecodeConfig()
	if err != nil {
		return err
	}
	cfgArch := string(apCfg.Arch)
	if cfgArch == "" {
		cfgArch = ap.Arch
	}
	if recipe.Arch != "" && cfgArch != "" && recipe.Arch != cfgArch {
		return fmt.Errorf("recipe arch %q differs from agent profile arch %q", recipe.Arch, cfgArch)
	}
	if recipe.DeliveryProfileID == "" {
		return fmt.Errorf("delivery_profile_id is required")
	}
	dp, err := s.store.GetDeliveryProfile(ctx, recipe.DeliveryProfileID)
	if err != nil {
		return fmt.Errorf("delivery profile: %w", err)
	}
	if cfg, err := dp.DecodeConfig(); err != nil {
		return err
	} else if err := ValidateDeliveryProfile(cfg); err != nil {
		return err
	}
	if recipe.ListenerID != "" {
		if _, err := s.store.GetListener(ctx, recipe.ListenerID); err != nil {
			return fmt.Errorf("listener: %w", err)
		}
	}
	if recipe.CallbackHost != "" {
		if err := validateCallbackHost(recipe.CallbackHost); err != nil {
			return err
		}
	}
	if recipe.CallbackPort < 0 || recipe.CallbackPort > 65535 {
		return fmt.Errorf("callback_port out of range")
	}
	if recipe.Arch != "" && !agent.Arch(recipe.Arch).Valid() {
		return fmt.Errorf("invalid arch %q", recipe.Arch)
	}
	if strings.ContainsAny(recipe.OutputName, `/\:`) {
		return fmt.Errorf("output_name contains path characters")
	}
	return nil
}
