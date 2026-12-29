package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tc-hib/winres/version"

	"fishtool/internal/crypto"
	"fishtool/internal/doctime"
	"fishtool/internal/payload/model"
	"fishtool/internal/payload/proto"
	"fishtool/internal/peutil"
	"fishtool/internal/secret"
)

// Store is the narrow persistence surface needed by the build orchestrator.
type Store interface {
	GetProfile(ctx context.Context, kind, id string) (model.ProfileRecord, error)
	GetProfileRevision(ctx context.Context, kind, id string, revision int) (model.ProfileRecord, error)
	ListRuntimeHeaders(ctx context.Context) ([]model.RuntimeHeader, error)
	GetRecipe(ctx context.Context, id string) (model.BuildRecipe, error)
	GetRecipeRevision(ctx context.Context, id string, revision int) (model.BuildRecipe, error)
	GetListener(ctx context.Context, id string) (model.Listener, error)
	SaveBuildRecord(ctx context.Context, b model.BuildRecord) (model.BuildRecord, error)
	IssuePayload(ctx context.Context, p model.IssuedPayload, b *model.BuildRecord) error
}

type Service struct {
	compiler *Compiler
	store    Store
	keyring  *crypto.BeaconKeyring
	attach   AttachmentResolver
	pe       *peutil.Service
	cacheDir string

	cacheMu     sync.Mutex
	diskCacheMu sync.Mutex
	cache       map[string][]byte
	cacheOrd    []string
	cacheB      int64
	inflight    map[string]*cacheInflight
}

type cacheInflight struct {
	done chan struct{}
	data []byte
	err  error
}

const (
	cacheMaxEntries   = 32
	cacheMaxBytes     = 48 << 20
	cacheEntryMaxData = 24 << 20
	diskCacheMaxFiles = 128
	diskCacheMaxBytes = 512 << 20
)

func New(st Store, kr *crypto.BeaconKeyring, compiler *Compiler, attach AttachmentResolver) *Service {
	if compiler == nil {
		compiler = NewCompiler()
	}
	return &Service{
		compiler: compiler,
		store:    st,
		keyring:  kr,
		attach:   attach,
		pe:       &peutil.Service{},
		cache:    map[string][]byte{},
		inflight: map[string]*cacheInflight{},
	}
}

func (s *Service) Compiler() *Compiler                         { return s.compiler }
func (s *Service) SetKeyring(kr *crypto.BeaconKeyring)         { s.keyring = kr }
func (s *Service) SetAttachmentResolver(fn AttachmentResolver) { s.attach = fn }
func (s *Service) SetCacheDir(dir string)                      { s.cacheDir = strings.TrimSpace(dir) }

// PeekCache probes whether an L1/L0 cache entry exists without building.
// It returns the highest warm tier ("L1", "L0" or "none").
func (s *Service) PeekCache(rb *ResolvedBuild) string {
	if rb == nil {
		return "none"
	}
	l0Key := s.l0CacheKey(rb)
	if !s.hasCache(l0Key) {
		return "none"
	}
	if l1Key, err := s.l1CacheKey(l0Key, rb); err == nil && s.hasCache(l1Key) {
		return "L1"
	}
	return "L0"
}

func (s *Service) hasCache(key string) bool {
	s.cacheMu.Lock()
	_, ok := s.cache[key]
	s.cacheMu.Unlock()
	if ok {
		return true
	}
	if _, ok := s.readDiskCache(key); ok {
		return true
	}
	return false
}

func (s *Service) InvalidateBaseCache() {
	s.cacheMu.Lock()
	s.cache = map[string][]byte{}
	s.cacheOrd = nil
	s.cacheB = 0
	s.cacheMu.Unlock()
}

type BuildRequest struct {
	RecipeID     string
	ListenerID   string
	CallbackHost string
	CallbackPort int
	CampaignID   string
	TargetID     string
	TargetLabel  string
	Source       string
	OutputName   string
	ExpiresInSec int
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
	HitTier      string
}

type ResolvedBuild struct {
	Recipe              model.BuildRecipe
	BehaviorRecord      model.ProfileRecord
	Behavior            model.BehaviorProfile
	TransportRecord     model.ProfileRecord
	Transport           model.TransportProfile
	PackagingRecord     model.ProfileRecord
	Packaging           model.PackagingProfile
	Listener            *model.Listener
	ServerHost          string
	ServerPort          int
	KeyID               string
	ServerPubB64        string
	Arch                model.Arch
	OutputName          string
	SnapshotJSON        string
	CustomHeaders       []model.RuntimeHeader
	customHeadersDigest string
	behaviorHash        string
	transportHash       string
	packagingHash       string
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (s *Service) resolveProfileRef(ctx context.Context, kind string, ref model.ResourceRef) (model.ProfileRecord, error) {
	if ref.Pin == "pinned" {
		rec, err := s.store.GetProfileRevision(ctx, kind, ref.ID, ref.Revision)
		if err != nil {
			return rec, fmt.Errorf("load %s profile %s revision %d: %w", kind, ref.ID, ref.Revision, err)
		}
		return rec, nil
	}
	rec, err := s.store.GetProfile(ctx, kind, ref.ID)
	if err != nil {
		return rec, fmt.Errorf("load %s profile %s: %w", kind, ref.ID, err)
	}
	return rec, nil
}

func (s *Service) resolveRecipe(ctx context.Context, id string) (model.BuildRecipe, error) {
	recipe, err := s.store.GetRecipe(ctx, id)
	if err != nil {
		return recipe, fmt.Errorf("load recipe: %w", err)
	}
	model.NormalizeRecipe(&recipe)
	if err := model.ValidateRecipe(&recipe); err != nil {
		return recipe, fmt.Errorf("recipe invalid: %w", err)
	}
	return recipe, nil
}

func (s *Service) ResolveBuild(ctx context.Context, req BuildRequest) (*ResolvedBuild, error) {
	if strings.TrimSpace(req.RecipeID) == "" {
		return nil, fmt.Errorf("recipe_id is required")
	}
	if s.store == nil {
		return nil, fmt.Errorf("build store not configured")
	}
	recipe, err := s.resolveRecipe(ctx, req.RecipeID)
	if err != nil {
		return nil, err
	}
	behaviorRec, err := s.resolveProfileRef(ctx, model.KindBehavior, recipe.Refs.Behavior)
	if err != nil {
		return nil, err
	}
	var behavior model.BehaviorProfile
	if err := json.Unmarshal([]byte(behaviorRec.ConfigJSON), &behavior); err != nil {
		return nil, fmt.Errorf("decode behavior profile: %w", err)
	}
	model.NormalizeBehaviorProfile(&behavior)
	if err := model.ValidateBehaviorProfile(&behavior); err != nil {
		return nil, fmt.Errorf("behavior profile invalid: %w", err)
	}

	packagingRec, err := s.resolveProfileRef(ctx, model.KindPackaging, recipe.Refs.Packaging)
	if err != nil {
		return nil, err
	}
	var packaging model.PackagingProfile
	if err := json.Unmarshal([]byte(packagingRec.ConfigJSON), &packaging); err != nil {
		return nil, fmt.Errorf("decode packaging profile: %w", err)
	}
	model.NormalizePackagingProfile(&packaging)
	if err := model.ValidatePackagingProfile(&packaging); err != nil {
		return nil, fmt.Errorf("packaging profile invalid: %w", err)
	}

	transportRef := recipe.Refs.Transport
	if transportRef == nil || strings.TrimSpace(transportRef.ID) == "" {
		transportRef = &model.ResourceRef{ID: model.BuiltinTransportDefaultID(), Revision: 1, Pin: "pinned"}
	}
	transportRec, err := s.resolveProfileRef(ctx, model.KindTransport, *transportRef)
	if err != nil {
		return nil, err
	}
	var transport model.TransportProfile
	if err := json.Unmarshal([]byte(transportRec.ConfigJSON), &transport); err != nil {
		return nil, fmt.Errorf("decode transport profile: %w", err)
	}
	model.NormalizeTransportProfile(&transport)
	if err := model.ValidateTransportProfile(&transport); err != nil {
		return nil, fmt.Errorf("transport profile invalid: %w", err)
	}

	listenerID := firstNonEmpty(req.ListenerID, recipe.Endpoint.ListenerID)
	var listener *model.Listener
	if listenerID != "" {
		l, lerr := s.store.GetListener(ctx, listenerID)
		if lerr != nil {
			return nil, fmt.Errorf("load listener: %w", lerr)
		}
		listener = &l
	}
	host := firstNonEmpty(req.CallbackHost, recipe.Endpoint.CallbackHost)
	if host == "" && listener != nil {
		host = firstNonEmpty(listener.CallbackHost, listener.EffectiveCallbackHost())
	}
	port := req.CallbackPort
	if port <= 0 {
		port = recipe.Endpoint.CallbackPort
	}
	if port <= 0 && listener != nil {
		port = listener.Port
	}
	if strings.TrimSpace(host) == "" {
		return nil, fmt.Errorf("callback host is empty (set listener, recipe endpoint, or request override)")
	}
	if err := model.ValidateCallbackHost(host); err != nil {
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
	pubRaw := priv.PublicKey().Bytes()
	outputName := firstNonEmpty(req.OutputName, recipe.OutputName)
	if outputName == "" {
		outputName = "agent.exe"
	}
	if strings.ContainsAny(outputName, `/\:`) {
		return nil, fmt.Errorf("output_name contains path characters")
	}
	behaviorJSON, _ := json.Marshal(behavior)
	transportJSON, _ := json.Marshal(transport)
	packagingJSON, _ := json.Marshal(packaging)
	customHeaders, err := s.store.ListRuntimeHeaders(ctx)
	if err != nil {
		return nil, fmt.Errorf("load custom runtime headers: %w", err)
	}
	customHeadersDigest := CustomHeadersDigest(customHeaders)
	rb := &ResolvedBuild{
		Recipe: recipe, BehaviorRecord: behaviorRec, Behavior: behavior,
		TransportRecord: transportRec, Transport: transport,
		PackagingRecord: packagingRec, Packaging: packaging, Listener: listener,
		ServerHost: host, ServerPort: port, KeyID: keyID,
		ServerPubB64: proto.EncodePublicKeyB64(pubRaw),
		Arch:         recipe.Arch, OutputName: outputName,
		CustomHeaders:       customHeaders,
		customHeadersDigest: customHeadersDigest,
		behaviorHash:        model.ContentSHA256(behaviorJSON),
		transportHash:       model.ContentSHA256(transportJSON),
		packagingHash:       model.ContentSHA256(packagingJSON),
	}
	snap := map[string]any{
		"runtime_version":    RuntimeVersion,
		"recipe_id":          recipe.ID,
		"recipe_revision":    recipe.Revision,
		"arch":               recipe.Arch,
		"callback_host":      host,
		"callback_port":      port,
		"key_id":             keyID,
		"output_name":        outputName,
		"behavior":           map[string]any{"id": behaviorRec.ID, "revision": behaviorRec.Revision, "content_sha256": rb.behaviorHash},
		"transport":          map[string]any{"id": transportRec.ID, "revision": transportRec.Revision, "content_sha256": rb.transportHash},
		"packaging":          map[string]any{"id": packagingRec.ID, "revision": packagingRec.Revision, "content_sha256": rb.packagingHash},
		"behavior_snapshot":  model.BehaviorSnapshotForAudit(behavior),
		"transport_snapshot": json.RawMessage(transportJSON),
		"packaging_snapshot": json.RawMessage(packagingJSON),
	}
	if len(behavior.Files) > 0 {
		snap["workspace"] = map[string]any{
			"code_sha256":      model.WorkspaceBuildInputDigest(behavior.Files),
			"resources_sha256": model.WorkspaceResourceDigest(behavior.Files),
			"file_count":       len(behavior.Files),
		}
	}
	if len(customHeaders) > 0 {
		names := make([]string, 0, len(customHeaders))
		for _, hdr := range customHeaders {
			names = append(names, hdr.Name)
		}
		snap["custom_headers"] = map[string]any{
			"names":  names,
			"sha256": customHeadersDigest,
		}
	}
	b, _ := json.Marshal(snap)
	rb.SnapshotJSON = string(b)
	return rb, nil
}

func (s *Service) buildConfigPayload(rb *ResolvedBuild, payloadID, targetLabel string, expiresAt int64) ConfigPayload {
	return ConfigPayload{
		PayloadID:   payloadID,
		TargetLabel: targetLabel,
		ExpiresAt:   expiresAt,
		Endpoint: EndpointConfig{
			Host: rb.ServerHost, Port: rb.ServerPort, KeyID: rb.KeyID, ServerPubB64: rb.ServerPubB64,
		},
		Transport: TransportConfig{
			Method: rb.Transport.Method, Path: rb.Transport.Path, Headers: rb.Transport.Headers,
			UserAgent: rb.Transport.UserAgent, Codec: rb.Transport.Codec, Response: rb.Transport.Response,
		},
	}
}

// CheckResolved validates everything that does not require running the compiler.
func (s *Service) CheckResolved(ctx context.Context, rb *ResolvedBuild) error {
	if _, err := s.compiler.resolve(rb.Arch); err != nil {
		return err
	}
	if len(rb.Behavior.CustomSource) > 8<<20 {
		return fmt.Errorf("template source exceeds 8 MiB")
	}
	if err := model.ValidateBehaviorProfile(&rb.Behavior); err != nil {
		return fmt.Errorf("behavior invalid: %w", err)
	}
	if err := validateWorkspaceAgainstCustomHeaders(rb.Behavior.Files, rb.CustomHeaders); err != nil {
		return err
	}
	for _, f := range rb.Behavior.Files {
		if model.IsWorkspaceRCScript(f.Path) && model.IsWorkspaceStagedPath(f.Path) {
			if _, err := s.compiler.resolveWindres(rb.Arch); err != nil {
				return err
			}
			break
		}
	}
	if rb.Listener != nil {
		lock := strings.TrimSpace(rb.Listener.CodecMode)
		if lock != "" && lock != "auto" && lock != rb.Transport.Codec {
			return fmt.Errorf("listener %q requires codec %q, but transport uses %q", rb.Listener.Name, lock, rb.Transport.Codec)
		}
	}
	for _, pair := range []struct{ name, id string }{
		{"icon", rb.Packaging.Metadata.IconAttachmentID},
		{"resources", rb.Packaging.Metadata.ResourcesAttachmentID},
		{"signature", rb.Packaging.Metadata.SignatureAttachmentID},
	} {
		if pair.id == "" {
			continue
		}
		if s.attach == nil {
			return fmt.Errorf("packaging %s attachment configured but attachment resolver unavailable", pair.name)
		}
		if _, _, err := s.attach(pair.id); err != nil {
			return fmt.Errorf("packaging %s attachment %s: %w", pair.name, pair.id, err)
		}
	}
	for _, n := range rb.Packaging.Delivery.Nodes {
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

func (s *Service) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	start := time.Now()
	rb, err := s.ResolveBuild(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := s.CheckResolved(ctx, rb); err != nil {
		return nil, err
	}
	if req.ExpiresInSec < 0 || req.ExpiresInSec > 10*365*24*3600 {
		return nil, fmt.Errorf("expires_in_sec must be in [0,315360000]")
	}
	var expiresAt doctime.Instant
	var expiresUnix int64
	if req.ExpiresInSec > 0 {
		t := time.Now().Add(time.Duration(req.ExpiresInSec) * time.Second)
		expiresAt = doctime.New(t)
		expiresUnix = t.Unix()
	}
	payloadID, err := secret.Token(128)
	if err != nil {
		return nil, err
	}
	targetLabel := strings.TrimSpace(req.TargetLabel)
	if targetLabel == "" {
		targetLabel = "test"
	}
	if strings.ContainsRune(targetLabel, 0) || len(targetLabel) > 512 {
		return nil, fmt.Errorf("target_label exceeds 512-byte limit")
	}
	buildID, _ := secret.Token(128)
	stageTimings := map[string]int64{}
	hitTier := "none"

	finalize := func(exe []byte, kind string) (*BuildResult, error) {
		t0 := time.Now()
		del, derr := buildDeliverable(deliveryInput{
			Profile: rb.Packaging.Delivery, Exe: exe, Resolver: s.attach,
			PayloadID: payloadID, TargetLabel: targetLabel, OutputName: rb.OutputName, Now: time.Now(),
		})
		if derr != nil {
			return nil, derr
		}
		stageTimings["delivery_ms"] = time.Since(t0).Milliseconds()
		sha := sha256HexBytes(del.Data)
		manifestJSON := del.ManifestJSON()
		if del.Password != "" {
			manifestJSON = maybeAddPasswordMeta(manifestJSON, true)
		}
		behaviorSnap := string(model.BehaviorSnapshotForAudit(rb.Behavior))
		transportSnap, _ := json.Marshal(rb.Transport)
		packagingSnap := rb.PackagingRecord.ConfigJSON
		if packagingSnap == "" {
			b, _ := json.Marshal(rb.Packaging)
			packagingSnap = string(b)
		}
		buildRec := model.BuildRecord{
			ID: buildID, RecipeID: rb.Recipe.ID, RecipeRevision: rb.Recipe.Revision,
			Arch: string(rb.Arch), BuildKind: kind, CampaignID: req.CampaignID, TargetID: req.TargetID,
			TargetLabel: targetLabel, PayloadID: payloadID, Result: "success",
			DurationMs: time.Since(start).Milliseconds(), HitTier: hitTier,
			SnapshotJSON: rb.SnapshotJSON, OutputKind: del.Kind,
			ArtifactFilename: del.Filename, ArtifactSHA256: sha, ManifestJSON: manifestJSON,
		}
		refsJSON, _ := json.Marshal(rb.Recipe.Refs)
		endpointJSON, _ := json.Marshal(rb.Recipe.Endpoint)
		buildRec.RefsJSON = string(refsJSON)
		buildRec.EndpointJSON = string(endpointJSON)
		if b, merr := json.Marshal(stageTimings); merr == nil {
			buildRec.StageTimingsJSON = string(b)
		}
		issued := model.IssuedPayload{
			PayloadID: payloadID, BuildID: buildID, RecipeID: rb.Recipe.ID,
			CampaignID: req.CampaignID, TargetID: req.TargetID, TargetLabel: targetLabel,
			Source: firstNonEmpty(req.Source, "manual"), KeyID: rb.KeyID,
			OutputKind: del.Kind, ArtifactFilename: del.Filename, ArtifactSHA256: sha,
			ManifestJSON:         manifestJSON,
			BehaviorSnapshotJSON: behaviorSnap, TransportSnapshotJSON: string(transportSnap),
			PackagingSnapshotJSON: packagingSnap, RecipeSnapshotJSON: rb.SnapshotJSON,
			ArtifactPassword: del.Password, Status: model.PayloadActive, ExpiresAt: expiresAt,
		}
		if s.store != nil {
			if err := s.store.IssuePayload(ctx, issued, &buildRec); err != nil {
				return nil, fmt.Errorf("issue payload: %w", err)
			}
		}
		return &BuildResult{
			BuildID: buildID, PayloadID: payloadID, RecipeID: rb.Recipe.ID,
			OutputKind: del.Kind, Filename: del.Filename, Data: del.Data, SHA256: sha,
			ManifestJSON: manifestJSON, Password: del.Password, Delivery: del,
			BuildKind: kind, DurationMs: time.Since(start).Milliseconds(),
			ServerHost: rb.ServerHost, ServerPort: rb.ServerPort, KeyID: rb.KeyID, HitTier: hitTier,
		}, nil
	}

	payload := s.buildConfigPayload(rb, payloadID, targetLabel, expiresUnix)
	cfgBlock, err := EncodeConfigBlock(payload)
	if err != nil {
		return nil, err
	}
	padded := make([]byte, ConfigCapacity)
	copy(padded, cfgBlock)

	// L0 RuntimeBase, content-addressed by custom_source sha256 and toolchain
	// fingerprint so repeat builds of the same source hit L0/L1.
	t0 := time.Now()
	l0Key := s.l0CacheKey(rb)
	base, l0Hit, compileMs, err := s.getOrBuildCached(ctx, l0Key, func(buildCtx context.Context) ([]byte, error) {
		return s.buildRuntimeBase(buildCtx, rb)
	})
	if err != nil {
		stageTimings["l0_ms"] = time.Since(t0).Milliseconds()
		s.recordFailure(ctx, buildID, rb, req, targetLabel, err, time.Since(start).Milliseconds(), stageTimings, hitTier)
		return nil, err
	}
	stageTimings["l0_ms"] = time.Since(t0).Milliseconds()
	stageTimings["compile_ms"] = compileMs
	if l0Hit {
		hitTier = "L0"
	}

	// L1 PackagedBase
	t1 := time.Now()
	l1Key, err := s.l1CacheKey(l0Key, rb)
	if err != nil {
		stageTimings["l1_ms"] = time.Since(t1).Milliseconds()
		s.recordFailure(ctx, buildID, rb, req, targetLabel, err, time.Since(start).Milliseconds(), stageTimings, hitTier)
		return nil, err
	}
	packaged, l1Hit, l1BuildMs, err := s.getOrBuildCached(ctx, l1Key, func(buildCtx context.Context) ([]byte, error) {
		return s.applyPackaging(base, rb)
	})
	if err != nil {
		s.recordFailure(ctx, buildID, rb, req, targetLabel, err, time.Since(start).Milliseconds(), stageTimings, hitTier)
		return nil, err
	}
	stageTimings["l1_ms"] = time.Since(t1).Milliseconds()
	stageTimings["l1_package_ms"] = l1BuildMs
	if l1Hit {
		hitTier = "L1"
	}

	// Re-verify the snapshot key is still present in the keyring after
	// potentially long L0/L1 compilation; if rotated & deleted in the meantime,
	// switch to the current active key before encoding L2 config.
	if s.keyring != nil && s.keyring.GetPrivate(rb.KeyID) == nil {
		keyID, priv := s.keyring.ActiveKey()
		if keyID == "" || priv == nil {
			err := fmt.Errorf("no active beacon key available for L2 finalization")
			s.recordFailure(ctx, buildID, rb, req, targetLabel, err, time.Since(start).Milliseconds(), stageTimings, hitTier)
			return nil, err
		}
		rb.KeyID = keyID
		rb.ServerPubB64 = proto.EncodePublicKeyB64(priv.PublicKey().Bytes())
		if rb.SnapshotJSON != "" {
			var snap map[string]any
			if jerr := json.Unmarshal([]byte(rb.SnapshotJSON), &snap); jerr == nil && snap != nil {
				snap["key_id"] = keyID
				if updated, merr := json.Marshal(snap); merr == nil {
					rb.SnapshotJSON = string(updated)
				}
			}
		}
		payload = s.buildConfigPayload(rb, payloadID, targetLabel, expiresUnix)
		cfgBlock, err = EncodeConfigBlock(payload)
		if err != nil {
			s.recordFailure(ctx, buildID, rb, req, targetLabel, err, time.Since(start).Milliseconds(), stageTimings, hitTier)
			return nil, err
		}
		padded = make([]byte, ConfigCapacity)
		copy(padded, cfgBlock)
	}

	// L2 per-target injection
	t2 := time.Now()
	exe, err := s.injectAndSign(bytes.Clone(packaged), padded, rb)
	if err != nil {
		s.recordFailure(ctx, buildID, rb, req, targetLabel, err, time.Since(start).Milliseconds(), stageTimings, hitTier)
		return nil, err
	}
	stageTimings["l2_ms"] = time.Since(t2).Milliseconds()
	buildKind := model.BuildKindTarget
	if !l0Hit {
		buildKind = model.BuildKindFull
	}
	res, err := finalize(exe, buildKind)
	if err != nil {
		s.recordFailure(ctx, buildID, rb, req, targetLabel, err, time.Since(start).Milliseconds(), stageTimings, hitTier)
		return nil, err
	}
	return res, nil
}

func (s *Service) buildRuntimeBase(ctx context.Context, rb *ResolvedBuild) ([]byte, error) {
	src := rb.Behavior.CustomSource
	var prelude strings.Builder
	if !strings.Contains(src, "agent_runtime.h") {
		prelude.WriteString("#include \"agent_runtime.h\"\n")
	}
	if !strings.Contains(src, model.WorkspaceGeneratedHeaderName) {
		prelude.WriteString("#include \"" + model.WorkspaceGeneratedHeaderName + "\"\n")
	}
	src = prelude.String() + src
	exe, err := s.compiler.CompileWorkspace(ctx, rb.Arch, src, rb.CustomHeaders, rb.Behavior.Files, rb.Behavior.Compile)
	if err != nil {
		return nil, err
	}
	if _, size, ok := peutil.FindResourceData(exe, "AGENTCFG"); !ok || size != ConfigCapacity {
		placeholder := make([]byte, ConfigCapacity)
		copy(placeholder, []byte("AGCF"))
		placeholder[5] = 4
		exe, err = peutil.AddRCDATAResource(exe, "AGENTCFG", placeholder)
		if err != nil {
			return nil, fmt.Errorf("inject AGENTCFG resource: %w", err)
		}
	}
	if _, size, ok := peutil.FindResourceData(exe, "AGENTCFG"); !ok || size != ConfigCapacity {
		return nil, fmt.Errorf("AGENTCFG resource verification failed")
	}
	return exe, nil
}

func (s *Service) l0CacheKey(rb *ResolvedBuild) string {
	h := sha256.New()
	parts := []string{
		"runtime", RuntimeVersion,
		"assets", AssetsDigest(),
		"arch", string(rb.Arch),
		"toolchain", s.compiler.Fingerprint(rb.Arch),
		"flags", strings.Join(compilerFlags(), " "),
		"feature", "cpp",
	}
	srcSum := sha256.Sum256([]byte(rb.Behavior.CustomSource))
	parts = append(parts, "src", hex.EncodeToString(srcSum[:]))
	parts = append(parts, "compile_opts", CompileOptionsDigest(rb.Behavior.Compile))
	if rb.customHeadersDigest != "" {
		parts = append(parts, "custom_headers", rb.customHeadersDigest)
	}
	if wsDigest := WorkspaceCodeDigest(rb.Behavior.Files); wsDigest != "" {
		parts = append(parts, "ws_code", wsDigest)
	}
	for _, f := range rb.Behavior.Files {
		if model.IsWorkspaceRCScript(f.Path) && model.IsWorkspaceStagedPath(f.Path) {
			parts = append(parts, "windres", s.compiler.windresFingerprint(rb.Arch))
			break
		}
	}
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return "l0-" + hex.EncodeToString(h.Sum(nil))
}

// l1MetadataHash covers ONLY PE-affecting packaging metadata: icon/resource
// asset content hashes, strip_manifest and version_info. Signatures, delivery
// tree, ZIP/password, behavior, transport, endpoint and key id are excluded.
func (s *Service) l1MetadataHash(rb *ResolvedBuild) (string, error) {
	meta := rb.Packaging.Metadata
	h := sha256.New()
	write := func(s string) { h.Write([]byte(s)); h.Write([]byte{0}) }
	write(fmt.Sprintf("strip=%v", meta.StripManifest))
	write("ws_res=" + model.WorkspaceResourceDigest(rb.Behavior.Files))
	if meta.VersionInfo != nil {
		b, _ := json.Marshal(meta.VersionInfo)
		write("version=" + string(b))
	} else {
		write("version=")
	}
	for _, pair := range []struct{ name, id string }{
		{"icon", meta.IconAttachmentID},
		{"resources", meta.ResourcesAttachmentID},
	} {
		if pair.id == "" {
			write(pair.name + "=")
			continue
		}
		if s.attach == nil {
			return "", fmt.Errorf("packaging %s attachment configured but resolver missing", pair.name)
		}
		data, _, err := s.attach(pair.id)
		if err != nil {
			return "", fmt.Errorf("resolve %s attachment: %w", pair.name, err)
		}
		sum := sha256.Sum256(data)
		write(pair.name + "=" + hex.EncodeToString(sum[:]))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Service) l1CacheKey(l0Key string, rb *ResolvedBuild) (string, error) {
	metaHash, err := s.l1MetadataHash(rb)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(l0Key + "|" + metaHash))
	return "l1-" + hex.EncodeToString(sum[:]), nil
}

func (s *Service) applyPackaging(base []byte, rb *ResolvedBuild) ([]byte, error) {
	meta := rb.Packaging.Metadata
	out := bytes.Clone(base)
	if meta.ResourcesAttachmentID != "" {
		if s.attach == nil {
			return nil, fmt.Errorf("resources attachment configured but resolver missing")
		}
		src, _, err := s.attach(meta.ResourcesAttachmentID)
		if err != nil {
			return nil, fmt.Errorf("resolve resources attachment: %w", err)
		}
		out, err = s.pe.CopyAllResourcesBytes(src, out)
		if err != nil {
			return nil, fmt.Errorf("copy resources: %w", err)
		}
	}
	if meta.IconAttachmentID != "" {
		if s.attach == nil {
			return nil, fmt.Errorf("icon attachment configured but resolver missing")
		}
		icon, _, err := s.attach(meta.IconAttachmentID)
		if err != nil {
			return nil, fmt.Errorf("resolve icon attachment: %w", err)
		}
		out, err = s.pe.ReplaceIconBytes(out, icon)
		if err != nil {
			return nil, fmt.Errorf("replace icon: %w", err)
		}
	}
	if meta.StripManifest {
		var err error
		out, err = s.pe.StripManifestBytes(out)
		if err != nil {
			return nil, fmt.Errorf("strip manifest: %w", err)
		}
	}
	if meta.VersionInfo != nil {
		vi, err := buildVersionInfo(meta.VersionInfo)
		if err != nil {
			return nil, err
		}
		out, err = s.pe.SetVersionInfoBytes(out, vi)
		if err != nil {
			return nil, fmt.Errorf("apply version info: %w", err)
		}
	}
	// Preserve the AGENTCFG slot after resource merging.
	if _, size, ok := peutil.FindResourceData(out, "AGENTCFG"); !ok || size != ConfigCapacity {
		placeholder := make([]byte, ConfigCapacity)
		copy(placeholder, []byte("AGCF"))
		placeholder[5] = 4
		var err error
		out, err = peutil.AddRCDATAResource(out, "AGENTCFG", placeholder)
		if err != nil {
			return nil, fmt.Errorf("restore AGENTCFG resource: %w", err)
		}
	}
	resBytes := make(map[string][]byte)
	for _, f := range rb.Behavior.Files {
		if !model.IsWorkspaceResourcePath(f.Path) {
			continue
		}
		data, err := model.DecodeWorkspaceFile(f)
		if err != nil {
			return nil, err
		}
		resBytes[model.WorkspaceResourceName(f.Path)] = data
	}
	if len(resBytes) > 0 {
		merged, err := peutil.AddRCDATAResources(out, resBytes)
		if err != nil {
			return nil, fmt.Errorf("embed workspace resources: %w", err)
		}
		out = merged
		if _, size, ok := peutil.FindResourceData(out, "AGENTCFG"); !ok || size != ConfigCapacity {
			return nil, fmt.Errorf("AGENTCFG resource lost after embedding workspace resources")
		}
	}
	return out, nil
}

func parseVersionQuad(s string) [4]uint16 {
	var out [4]uint16
	parts := strings.Split(strings.TrimSpace(s), ".")
	for i := 0; i < len(parts) && i < 4; i++ {
		var n uint32
		for _, r := range parts[i] {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + uint32(r-'0')
			if n > 65535 {
				n = 65535
				break
			}
		}
		out[i] = uint16(n)
	}
	return out
}

func buildVersionInfo(cfg *model.VersionInfoConfig) (version.Info, error) {
	vi := version.Info{FileVersion: parseVersionQuad(cfg.FileVersion), ProductVersion: parseVersionQuad(cfg.ProductVersion)}
	set := func(key, val string) {
		if strings.TrimSpace(val) != "" {
			_ = vi.Set(version.LangDefault, key, val)
		}
	}
	set(version.FileDescription, cfg.FileDescription)
	set(version.ProductName, cfg.ProductName)
	set(version.CompanyName, cfg.CompanyName)
	set(version.FileVersion, cfg.FileVersion)
	set(version.ProductVersion, cfg.ProductVersion)
	set(version.OriginalFilename, cfg.OriginalFilename)
	return vi, nil
}

func (s *Service) injectAndSign(exe []byte, cfgBlockPadded []byte, rb *ResolvedBuild) ([]byte, error) {
	out, err := peutil.PatchRCDATAResource(exe, "AGENTCFG", cfgBlockPadded)
	if err != nil {
		return nil, fmt.Errorf("inject AGENTCFG: %w", err)
	}
	if id := rb.Packaging.Metadata.SignatureAttachmentID; id != "" {
		if s.attach == nil {
			return nil, fmt.Errorf("signature attachment configured but resolver missing")
		}
		cert, _, err := s.attach(id)
		if err != nil {
			return nil, fmt.Errorf("resolve signature attachment: %w", err)
		}
		out, err = s.pe.AddSignatureBytes(out, cert)
		if err != nil {
			return nil, fmt.Errorf("attach signature blob: %w", err)
		}
	} else {
		out = peutil.RefreshChecksum(out)
	}
	return out, nil
}

// getOrBuildCached checks memory, disk CAS, then builds under singleflight.
// Returns (data, hit, compileMs, err). compileMs is non-zero only on build.
func (s *Service) getOrBuildCached(ctx context.Context, key string, buildFn func(context.Context) ([]byte, error)) ([]byte, bool, int64, error) {
	s.cacheMu.Lock()
	if data, ok := s.cache[key]; ok {
		s.touchLocked(key)
		s.cacheMu.Unlock()
		return bytes.Clone(data), true, 0, nil
	}
	if call, ok := s.inflight[key]; ok {
		s.cacheMu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, false, 0, call.err
			}
			return bytes.Clone(call.data), true, 0, nil
		case <-ctx.Done():
			return nil, false, 0, ctx.Err()
		}
	}
	call := &cacheInflight{done: make(chan struct{})}
	s.inflight[key] = call
	s.cacheMu.Unlock()

	completed := false
	defer func() {
		if !completed {
			s.cacheMu.Lock()
			delete(s.inflight, key)
			call.err = fmt.Errorf("cache build aborted")
			close(call.done)
			s.cacheMu.Unlock()
		}
	}()

	if data, ok := s.readDiskCache(key); ok {
		s.cacheMu.Lock()
		delete(s.inflight, key)
		call.data = data
		close(call.done)
		completed = true
		s.putLocked(key, data)
		s.cacheMu.Unlock()
		return bytes.Clone(data), true, 0, nil
	}

	buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Minute)
	defer cancel()
	t0 := time.Now()
	data, err := buildFn(buildCtx)
	elapsed := time.Since(t0).Milliseconds()
	s.cacheMu.Lock()
	delete(s.inflight, key)
	call.data, call.err = data, err
	close(call.done)
	completed = true
	if err == nil && data != nil {
		s.putLocked(key, data)
	}
	s.cacheMu.Unlock()
	if err != nil {
		return nil, false, elapsed, err
	}
	s.writeDiskCache(key, data)
	return bytes.Clone(data), false, elapsed, nil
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

func (s *Service) putLocked(key string, data []byte) {
	if len(data) > cacheEntryMaxData {
		return
	}
	if old, ok := s.cache[key]; ok {
		s.cacheB -= int64(len(old))
	} else {
		s.cacheOrd = append([]string{key}, s.cacheOrd...)
	}
	s.cache[key] = bytes.Clone(data)
	s.cacheB += int64(len(data))
	for len(s.cacheOrd) > cacheMaxEntries || (s.cacheB > cacheMaxBytes && len(s.cacheOrd) > 1) {
		victim := s.cacheOrd[len(s.cacheOrd)-1]
		s.cacheOrd = s.cacheOrd[:len(s.cacheOrd)-1]
		if old, ok := s.cache[victim]; ok {
			s.cacheB -= int64(len(old))
			delete(s.cache, victim)
		}
	}
}

func (s *Service) cachePath(key string) string {
	if s.cacheDir == "" {
		return ""
	}
	return filepath.Join(s.cacheDir, key+".bin")
}

func (s *Service) readDiskCache(key string) ([]byte, bool) {
	path := s.cachePath(key)
	if path == "" {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

func (s *Service) writeDiskCache(key string, data []byte) {
	path := s.cachePath(key)
	if path == "" || len(data) > cacheEntryMaxData {
		return
	}
	if err := os.MkdirAll(s.cacheDir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(s.cacheDir, ".cache-*")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	s.pruneDiskCache()
}

func (s *Service) pruneDiskCache() {
	if s.cacheDir == "" {
		return
	}
	s.diskCacheMu.Lock()
	defer s.diskCacheMu.Unlock()
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	var items []item
	var total int64
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".bin") {
			continue
		}
		info, ierr := ent.Info()
		if ierr != nil {
			continue
		}
		items = append(items, item{
			path: filepath.Join(s.cacheDir, ent.Name()),
			size: info.Size(),
			mod:  info.ModTime(),
		})
		total += info.Size()
	}
	remaining := len(items)
	if remaining <= diskCacheMaxFiles && total <= diskCacheMaxBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, it := range items {
		if remaining <= diskCacheMaxFiles && total <= diskCacheMaxBytes {
			break
		}
		if rerr := os.Remove(it.path); rerr == nil || errors.Is(rerr, os.ErrNotExist) {
			total -= it.size
			remaining--
		}
	}
}

func (s *Service) recordFailure(ctx context.Context, buildID string, rb *ResolvedBuild, req BuildRequest, targetLabel string, buildErr error, durMs int64, timings map[string]int64, hitTier string) {
	if s.store == nil || rb == nil {
		return
	}
	rec := model.BuildRecord{
		ID: buildID, RecipeID: rb.Recipe.ID, RecipeRevision: rb.Recipe.Revision,
		Arch: string(rb.Arch), CampaignID: req.CampaignID, TargetID: req.TargetID,
		TargetLabel: targetLabel, Result: "failure", ErrorMessage: buildErr.Error(),
		DurationMs: durMs, HitTier: hitTier, SnapshotJSON: rb.SnapshotJSON,
		StageTimingsJSON: "{}", ManifestJSON: "{}",
	}
	if timings != nil {
		if b, err := json.Marshal(timings); err == nil {
			rec.StageTimingsJSON = string(b)
		}
	}
	refsJSON, _ := json.Marshal(rb.Recipe.Refs)
	endpointJSON, _ := json.Marshal(rb.Recipe.Endpoint)
	rec.RefsJSON = string(refsJSON)
	rec.EndpointJSON = string(endpointJSON)
	_, _ = s.store.SaveBuildRecord(ctx, rec)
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

// ValidateRecipeForSave validates recipe references and packaging/listener
// structure before persisting.
func (s *Service) ValidateRecipeForSave(ctx context.Context, recipe model.BuildRecipe) error {
	model.NormalizeRecipe(&recipe)
	if err := model.ValidateRecipe(&recipe); err != nil {
		return err
	}
	if s.store == nil {
		return fmt.Errorf("build store not configured")
	}
	// Validate referenced profiles exist at their pinned/latest revisions.
	if _, err := s.resolveProfileRef(ctx, model.KindBehavior, recipe.Refs.Behavior); err != nil {
		return err
	}
	if _, err := s.resolveProfileRef(ctx, model.KindPackaging, recipe.Refs.Packaging); err != nil {
		return err
	}
	if recipe.Refs.Transport != nil {
		if _, err := s.resolveProfileRef(ctx, model.KindTransport, *recipe.Refs.Transport); err != nil {
			return err
		}
	}
	if recipe.Endpoint.ListenerID != "" {
		if _, err := s.store.GetListener(ctx, recipe.Endpoint.ListenerID); err != nil {
			return fmt.Errorf("listener: %w", err)
		}
	}
	return nil
}
