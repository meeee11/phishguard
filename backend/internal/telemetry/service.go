package telemetry

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	"fishtool/internal/crypto"
	"fishtool/internal/doctime"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/dropevent"
	"fishtool/internal/guard"
	"fishtool/internal/logutil"
	"fishtool/internal/payload/model"
	"fishtool/internal/payload/proto"
	eventssvc "fishtool/internal/service/events"
	"fishtool/internal/store"
)

const (
	maxBeaconConnections   = 64
	maxLargeFrameSlots     = 8
	maxConnsPerIP          = 32
	largeFrameThreshold    = 1 << 20
	maxEvidenceBytes       = 16 << 20
	maxRawRequestBytes     = 12 << 20
	maxEncodedRequestBytes = 16 << 20
	evidenceMaxFiles       = 100
	evidenceKeepFiles      = 80
	evidenceCampaignMax    = 1000
	evidenceCampaignKeep   = 900
	evidenceTTL            = 90 * 24 * time.Hour
	evidenceGlobalMax      = 2 << 30
)

var (
	ErrDuplicateFrame = errors.New("duplicate frame")
	ErrSeqRejected    = errors.New("sequence rejected")
)

type managedListener struct {
	listener net.Listener
	config   model.Listener
	cancel   context.CancelFunc
	server   *http.Server
}

type Service struct {
	store       Store
	mu          sync.RWMutex
	closed      bool
	opMu        sync.Mutex
	opLocks     map[string]*sync.Mutex
	listeners   map[string]*managedListener
	evidenceDir string
	connSlots   chan struct{}
	largeSlots  chan struct{}
	guard       atomic.Pointer[guard.Guard]
	keyring     atomic.Pointer[crypto.BeaconKeyring]
	tlsCert     atomic.Pointer[tls.Certificate]
	broker      *eventssvc.Broker
	drops       *dropevent.Recorder
}

func New(st Store, evidenceDir string) *Service {
	return &Service{
		store:       st,
		listeners:   map[string]*managedListener{},
		opLocks:     map[string]*sync.Mutex{},
		evidenceDir: evidenceDir,
		connSlots:   make(chan struct{}, maxBeaconConnections),
		largeSlots:  make(chan struct{}, maxLargeFrameSlots),
		drops:       dropevent.New(st),
	}
}

func (s *Service) SetGuard(g *guard.Guard)                { s.guard.Store(g) }
func (s *Service) SetKeyring(kr *crypto.BeaconKeyring)    { s.keyring.Store(kr) }
func (s *Service) SetTLSCertificate(cert tls.Certificate) { s.tlsCert.Store(&cert) }
func (s *Service) SetBroker(b *eventssvc.Broker)          { s.broker = b }
func (s *Service) Drops() *dropevent.Recorder             { return s.drops }
func (s *Service) Store() Store                           { return s.store }

func (s *Service) publish(typ, campaignID string) {
	if s.broker != nil {
		s.broker.Publish(eventssvc.Event{Topic: eventssvc.TopicBeacon, Type: typ, CampaignID: campaignID})
	}
}

func (s *Service) lockListener(id string) func() {
	s.opMu.Lock()
	mu, ok := s.opLocks[id]
	if !ok {
		mu = &sync.Mutex{}
		s.opLocks[id] = mu
	}
	s.opMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (s *Service) StartListener(ctx context.Context, id string) error {
	unlock := s.lockListener(id)
	defer unlock()
	s.mu.RLock()
	closed := s.closed
	_, running := s.listeners[id]
	s.mu.RUnlock()
	if closed {
		return errors.New("telemetry service is closed")
	}
	if running {
		return nil
	}
	cfg, err := s.store.GetListener(ctx, id)
	if err != nil {
		return fmt.Errorf("get listener: %w", err)
	}
	addr := net.JoinHostPort(cfg.BindAddr, fmt.Sprintf("%d", cfg.Port))
	rawLn, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	cert := s.tlsCert.Load()
	if cert == nil {
		eph, err := crypto.NewEphemeralBeaconTLSCert()
		if err != nil {
			_ = rawLn.Close()
			return fmt.Errorf("generate TLS cert: %w", err)
		}
		cert = &eph
	}
	ln := tls.NewListener(newPerIPListener(rawLn, maxConnsPerIP), &tls.Config{
		Certificates: []tls.Certificate{*cert},
		MinVersion:   tls.VersionTLS12,
	})
	listenCtx, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           s.beaconHTTPHandler(cfg),
		MaxHeaderBytes:    8 << 10,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       120 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       75 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return listenCtx },
	}
	ml := &managedListener{listener: rawLn, config: cfg, cancel: cancel, server: srv}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = rawLn.Close()
		cancel()
		return errors.New("telemetry service is closed")
	}
	if _, ok := s.listeners[id]; ok {
		s.mu.Unlock()
		_ = rawLn.Close()
		cancel()
		return nil
	}
	s.listeners[id] = ml
	s.mu.Unlock()
	if err := s.store.SetListenerStatus(ctx, id, model.ListenerRunning); err != nil {
		_ = rawLn.Close()
		cancel()
		s.mu.Lock()
		if s.listeners[id] == ml {
			delete(s.listeners, id)
		}
		s.mu.Unlock()
		return fmt.Errorf("set listener status: %w", err)
	}
	s.publish(eventssvc.TypeBeaconListener, "")
	go s.serveListener(id, ml, ln)
	return nil
}

func (s *Service) serveListener(id string, ml *managedListener, ln net.Listener) {
	err := ml.server.Serve(ln)
	s.mu.Lock()
	if s.listeners[id] != ml {
		s.mu.Unlock()
		return
	}
	delete(s.listeners, id)
	s.mu.Unlock()
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return
	}
	logutil.Errorf("telemetry listener %s stopped serving: %v", id, err)
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.store.SetListenerStatus(writeCtx, id, model.ListenerStopped)
	s.publish(eventssvc.TypeBeaconListener, "")
}

func (s *Service) StopListener(ctx context.Context, id string) error {
	unlock := s.lockListener(id)
	defer unlock()
	s.mu.Lock()
	ml, ok := s.listeners[id]
	if ok {
		delete(s.listeners, id)
	}
	s.mu.Unlock()
	if ok {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := ml.server.Shutdown(shutdownCtx); err != nil {
			_ = ml.server.Close()
		}
		ml.cancel()
	}
	err := s.store.SetListenerStatus(ctx, id, model.ListenerStopped)
	if err == nil {
		s.publish(eventssvc.TypeBeaconListener, "")
	}
	return err
}

func (s *Service) IsRunning(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.listeners[id]
	return ok
}

func (s *Service) RunningCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.listeners)
}

func (s *Service) RestoreRunningListeners(ctx context.Context) error {
	listeners, err := s.store.ListRunningListeners(ctx)
	if err != nil {
		return fmt.Errorf("list running listeners: %w", err)
	}
	for _, l := range listeners {
		if err := s.StartListener(ctx, l.ID); err != nil {
			_ = s.store.SetListenerStatus(ctx, l.ID, model.ListenerStopped)
			logutil.Errorf("telemetry: restore listener %s (%s:%d) failed, marked stopped: %v", l.ID, l.BindAddr, l.Port, err)
			continue
		}
		logutil.Infof("telemetry: restored listener %s (%s:%d)", l.ID, l.BindAddr, l.Port)
	}
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	listeners := s.listeners
	s.listeners = map[string]*managedListener{}
	s.mu.Unlock()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, ml := range listeners {
		wg.Add(1)
		go func(m *managedListener) {
			defer wg.Done()
			if err := m.server.Shutdown(shutdownCtx); err != nil {
				_ = m.server.Close()
			}
			m.cancel()
		}(ml)
	}
	wg.Wait()
}

func (s *Service) beaconHTTPHandler(cfg model.Listener) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := s.guard.Load()
		if g != nil && !g.AllowC2IP(shared.ClientIPKey(r)) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case s.connSlots <- struct{}{}:
			defer func() { <-s.connSlots }()
		default:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		codec, err := proto.SelectCodec(cfg.CodecMode, r.Header)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		bodyLimit := int64(maxRawRequestBytes)
		if codec.ID() != "raw" {
			bodyLimit = maxEncodedRequestBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		envBytes, err := codec.Decode(r.Header, body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		env, err := proto.ParseEnvelope(envBytes)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if env.PlainLen > largeFrameThreshold {
			select {
			case s.largeSlots <- struct{}{}:
				defer func() { <-s.largeSlots }()
			default:
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
		}
		kr := s.keyring.Load()
		if kr == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		priv := kr.GetPrivate(env.KeyID)
		if priv == nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		plain, err := proto.Open(env, priv)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		frame, err := proto.ParseInnerFrame(plain)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		issued, err := s.store.GetIssuedPayload(r.Context(), frame.PayloadID)
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if issued.Status != model.PayloadActive {
			w.WriteHeader(http.StatusGone)
			return
		}
		if issued.ExpiresAt.Valid() && doctime.Now().After(issued.ExpiresAt) {
			w.WriteHeader(http.StatusGone)
			return
		}
		if issued.KeyID != "" && issued.KeyID != env.KeyID {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		// Binding check: the request must use the exact snapshot codec,
		// method and path (pre/suffix trims invalid input early).
		var tp model.TransportProfile
		if err := json.Unmarshal([]byte(issued.TransportSnapshotJSON), &tp); err == nil && tp.Codec != "" {
			if tp.Codec != codec.ID() {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if tp.Method != "" && !strings.EqualFold(r.Method, tp.Method) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if tp.Path != "" && r.URL.Path != tp.Path {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		if g != nil && !g.AllowC2Payload(frame.PayloadID) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if s.targetEmailBlocked(r.Context(), issued) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		sourceIP := remoteHost(r.RemoteAddr)
		effects, err := s.ingestFrame(context.WithoutCancel(r.Context()), cfg, issued, frame, sourceIP)
		if err != nil {
			if errors.Is(err, ErrDuplicateFrame) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if errors.Is(err, ErrSeqRejected) {
				if s.drops != nil {
					s.drops.Record(r.Context(), store.DropEvent{
						Kind: store.DropScanner, CampaignID: issued.CampaignID, TargetID: issued.TargetID,
						Channel: "beacon", Detail: fmt.Sprintf("telemetry_replay: rejected sequence %d outside window", frame.Seq),
					})
				}
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			logutil.Warnf("telemetry: ingest frame: %v", err)
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		s.applySideEffects(r.Context(), issued, effects)
		w.WriteHeader(http.StatusNoContent)
	})
}

type ingestEffects struct {
	firstHostBind   bool
	campaignID      string
	targetID        string
	hostID          string
	hostname        string
	username        string
	osVersion       string
	removedEvidence []string
	removedBlobs    []model.EvidenceBlob
}

func (s *Service) ingestFrame(ctx context.Context, listener model.Listener, issued model.IssuedPayload, frame *proto.InnerFrame, sourceIP string) (ingestEffects, error) {
	var effects ingestEffects
	err := s.store.RunInTx(ctx, func(txCtx context.Context) error {
		_, fresh, ok, err := s.store.ClaimSeqWindow(txCtx, frame.PayloadID, frame.Session, frame.Seq)
		if err != nil {
			return err
		}
		if !ok {
			return ErrSeqRejected
		}
		if !fresh {
			return ErrDuplicateFrame
		}
		run, err := s.store.GetOrCreateRun(txCtx, model.PayloadRun{
			PayloadID: frame.PayloadID, ListenerID: listener.ID,
			SessionID: hex.EncodeToString(frame.Session[:]), SourceIP: sourceIP, ClientVersion: "v4",
		})
		if err != nil {
			return err
		}
		switch frame.MsgType {
		case proto.MsgTypeEvents:
			return s.processEventsTx(txCtx, issued, &run, frame.Body, sourceIP, &effects)
		case proto.MsgTypeArtifact:
			return s.processArtifactTx(txCtx, issued, &run, frame.Body, sourceIP, &effects)
		}
		return nil
	})
	if err != nil {
		return effects, err
	}
	return effects, nil
}

func (s *Service) applySideEffects(ctx context.Context, issued model.IssuedPayload, effects ingestEffects) {
	if effects.firstHostBind {
		s.publish(eventssvc.TypeBeaconCheckin, issued.CampaignID)
		if issued.CampaignID != "" && issued.TargetID != "" {
			meta, _ := json.Marshal(map[string]string{
				"payload_id": issued.PayloadID, "host_id": effects.hostID,
				"hostname": effects.hostname, "username": effects.username, "os_version": effects.osVersion,
			})
			_ = s.store.WriteCampaignEvent(ctx, store.CampaignEvent{
				CampaignID: issued.CampaignID, TargetID: issued.TargetID,
				EventType: string(domaintracking.EventPayloadExecuted), MetadataJSON: string(meta),
			})
		}
	}
	for _, rel := range effects.removedEvidence {
		if p := s.safeEvidencePath(rel); p != "" {
			_ = os.Remove(p)
		}
	}
	for _, blob := range effects.removedBlobs {
		if p := s.safeEvidencePath(blob.RelPath); p != "" {
			_ = os.Remove(p)
		}
	}
}

func (s *Service) processEventsTx(ctx context.Context, issued model.IssuedPayload, run *model.PayloadRun, body []byte, sourceIP string, effects *ingestEffects) error {
	var eb struct {
		Records []struct {
			Module string         `json:"module"`
			Type   string         `json:"type"`
			Fields map[string]any `json:"fields"`
		} `json:"records"`
	}
	if err := json.Unmarshal(body, &eb); err != nil {
		return nil
	}
	if len(eb.Records) == 0 {
		return nil
	}
	instType := map[string]string{}
	var behavior model.BehaviorProfile
	if json.Unmarshal([]byte(issued.BehaviorSnapshotJSON), &behavior) == nil {
		for _, mi := range behavior.Modules {
			instType[mi.ID] = mi.Type
		}
	}
	now := doctime.Now()
	var signals hostSignals
	var observations []model.Observation
	for _, rec := range eb.Records {
		mt := instType[rec.Module]
		if mt == "" {
			mt = rec.Type
		}
		dataJSON, _ := json.Marshal(rec.Fields)
		observations = append(observations, model.Observation{
			RunID: run.ID, PayloadID: issued.PayloadID, Instance: rec.Module, ModuleType: mt,
			SchemaVersion: 4, DataJSON: string(dataJSON), CapturedAt: now,
		})
		projectSignals(mt, rec.Fields, &signals)
	}
	if len(observations) == 0 {
		return nil
	}
	signals.PublicIP = sourceIP
	host, firstLink, err := s.resolveHostTx(ctx, signals, issued)
	if err != nil {
		return fmt.Errorf("resolve host: %w", err)
	}
	firstHostBind := firstLink || run.HostID == ""
	if run.HostID != "" && run.HostID != host.ID {
		if oldHost, gerr := s.store.GetHost(ctx, run.HostID); gerr == nil && strings.HasPrefix(oldHost.Fingerprint, "unknown|") {
			if rerr := s.store.RebindHost(ctx, oldHost.ID, host.ID, issued.PayloadID); rerr == nil {
				firstHostBind = true
			}
		}
	}
	if err := s.store.SetRunHost(ctx, run.ID, host.ID); err != nil {
		return fmt.Errorf("bind run host: %w", err)
	}
	for i := range observations {
		observations[i].HostID = host.ID
		if err := s.store.InsertObservation(ctx, observations[i]); err != nil {
			return fmt.Errorf("insert observation: %w", err)
		}
	}
	effects.firstHostBind = firstHostBind
	effects.campaignID = issued.CampaignID
	effects.targetID = issued.TargetID
	effects.hostID = host.ID
	effects.hostname = host.Hostname
	effects.username = host.Username
	effects.osVersion = host.OSVersion
	return nil
}

func (s *Service) processArtifactTx(ctx context.Context, issued model.IssuedPayload, run *model.PayloadRun, body []byte, sourceIP string, effects *ingestEffects) error {
	art, err := proto.ParseArtifactBody(body)
	if err != nil {
		return nil
	}
	if len(art.Data) > maxEvidenceBytes {
		return nil
	}
	cat := strings.TrimSpace(art.Category)
	switch cat {
	case "screenshots", "截图", "evidence", "letters":
	default:
		cat = "evidence"
	}
	safeName, err := attachmentfile.SafeStorageName(art.Name)
	if err != nil || safeName == "" {
		return nil
	}
	safeName = filepath.Base(strings.ReplaceAll(safeName, "\\", "_"))
	ext := strings.ToLower(filepath.Ext(safeName))
	if !allowedEvidenceExtensions[ext] {
		return nil
	}
	hostID := run.HostID
	if hostID == "" {
		signals := hostSignals{PublicIP: sourceIP}
		host, _, herr := s.resolveHostTx(ctx, signals, issued)
		if herr != nil {
			return herr
		}
		hostID = host.ID
		if err := s.store.SetRunHost(ctx, run.ID, hostID); err != nil {
			return err
		}
	}
	sum := sha256.Sum256(art.Data)
	shaHex := hex.EncodeToString(sum[:])
	relPath := blobRelPath(shaHex)
	if s.evidenceDir != "" {
		if err := s.writeBlobFile(relPath, art.Data); err != nil {
			return fmt.Errorf("write evidence blob: %w", err)
		}
	}
	now := doctime.Now()
	blob := model.EvidenceBlob{
		SHA256: shaHex, SizeBytes: int64(len(art.Data)), MimeType: contentTypeForExt(ext),
		RelPath: relPath, CreatedAt: now,
	}
	linkID, _ := shortToken()
	link := model.EvidenceLink{
		ID: linkID, PayloadID: issued.PayloadID, RunID: run.ID, HostID: hostID,
		CampaignID: issued.CampaignID, Category: cat, Name: safeName,
		BlobSHA256: shaHex, ReceivedAt: now, CreatedAt: now,
	}
	if err := s.store.InsertEvidenceBlobAndLink(ctx, blob, link); err != nil {
		return fmt.Errorf("store evidence: %w", err)
	}
	removedLinks, orphanBlobs, perr := s.store.PruneEvidenceLinks(ctx, issued.PayloadID, cat,
		evidenceMaxFiles, evidenceKeepFiles, issued.CampaignID, evidenceCampaignMax, evidenceCampaignKeep)
	if perr != nil {
		return perr
	}
	effects.removedEvidence = append(effects.removedEvidence, removedLinks...)
	effects.removedBlobs = append(effects.removedBlobs, orphanBlobs...)
	return nil
}

func (s *Service) targetEmailBlocked(ctx context.Context, issued model.IssuedPayload) bool {
	g := s.guard.Load()
	if g == nil || issued.CampaignID == "" || issued.TargetID == "" {
		return false
	}
	blocked, _ := s.drops.EmailBlocked(ctx, g.EmailBlocked, issued.CampaignID, issued.TargetID, "c2", "邮箱在黑名单中，回连未入库")
	return blocked
}

func blobRelPath(shaHex string) string {
	if len(shaHex) < 4 {
		return "blobs/" + shaHex
	}
	return "blobs/" + shaHex[:2] + "/" + shaHex[2:4] + "/" + shaHex
}

func (s *Service) safeEvidencePath(rel string) string {
	if s.evidenceDir == "" || rel == "" {
		return ""
	}
	root := filepath.Clean(s.evidenceDir) + string(os.PathSeparator)
	full := filepath.Join(s.evidenceDir, filepath.FromSlash(rel))
	if !strings.HasPrefix(filepath.Clean(full), root) {
		return ""
	}
	return full
}

func (s *Service) writeBlobFile(relPath string, data []byte) error {
	full := s.safeEvidencePath(relPath)
	if full == "" {
		return fmt.Errorf("invalid evidence path")
	}
	if _, err := os.Stat(full); err == nil {
		return nil // content-addressed blob already exists
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".blob-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, full); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// StartEvidenceGC runs periodic TTL + global quota cleanup.
func (s *Service) StartEvidenceGC(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.RunEvidenceGC(ctx)
			}
		}
	}()
}

func (s *Service) RunEvidenceGC(ctx context.Context) {
	before := doctime.New(time.Now().Add(-evidenceTTL))
	removedLinks, orphanBlobs, err := s.store.GCExpiredEvidence(ctx, before, evidenceGlobalMax)
	if err != nil {
		logutil.Warnf("telemetry: evidence gc: %v", err)
		return
	}
	for _, rel := range removedLinks {
		if p := s.safeEvidencePath(rel); p != "" {
			_ = os.Remove(p)
		}
	}
	for _, b := range orphanBlobs {
		if p := s.safeEvidencePath(b.RelPath); p != "" {
			_ = os.Remove(p)
		}
	}
}

func contentTypeForExt(ext string) string {
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	case ".webp":
		return "image/webp"
	case ".pdf":
		return "application/pdf"
	case ".txt", ".csv", ".log":
		return "text/plain; charset=utf-8"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

var allowedEvidenceExtensions = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".bmp": true, ".webp": true,
	".pdf": true, ".txt": true, ".csv": true, ".log": true,
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".zip": true, ".7z": true, ".gz": true, ".mp4": true,
}

func remoteHost(addr string) string {
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

type perIPListener struct {
	net.Listener
	mu     sync.Mutex
	counts map[string]int
	cap    int
}

func newPerIPListener(ln net.Listener, cap int) *perIPListener {
	return &perIPListener{Listener: ln, counts: map[string]int{}, cap: cap}
}

func (l *perIPListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := remoteHost(conn.RemoteAddr().String())
		l.mu.Lock()
		if l.counts[ip] >= l.cap {
			l.mu.Unlock()
			_ = conn.Close()
			continue
		}
		l.counts[ip]++
		l.mu.Unlock()
		return &countingConn{Conn: conn, listener: l, ip: ip}, nil
	}
}

func (l *perIPListener) release(ip string) {
	l.mu.Lock()
	l.counts[ip]--
	if l.counts[ip] <= 0 {
		delete(l.counts, ip)
	}
	l.mu.Unlock()
}

type countingConn struct {
	net.Conn
	once     sync.Once
	listener *perIPListener
	ip       string
}

func (c *countingConn) Close() error {
	c.once.Do(func() { c.listener.release(c.ip) })
	return c.Conn.Close()
}

func shortToken() (string, error) {
	return randomHexID(16), nil
}

// normalizeMACList keeps the canonical sorted MAC list for identity hashing.
func normalizeMACList(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p == "" || p == "00:00:00:00:00:00" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func projectSignals(moduleType string, data map[string]any, s *hostSignals) {
	str := func(key string) string {
		v, ok := data[key]
		if !ok || v == nil {
			return ""
		}
		if sv, ok := v.(string); ok {
			return sv
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	switch moduleType {
	case "system.identity":
		if v := str("hostname"); v != "" && s.Hostname == "" {
			s.Hostname = v
		}
		if v := str("username"); v != "" && s.Username == "" {
			s.Username = v
		}
		if v := str("domain"); v != "" && s.Domain == "" {
			s.Domain = v
		}
		if v := str("machine_id_hash"); v != "" && s.MachineIDHash == "" {
			s.MachineIDHash = v
		}
		if v := str("machine_id"); v != "" && s.MachineID == "" {
			s.MachineID = v
		}
	case "system.os":
		if v := str("os_version"); v != "" && s.OSVersion == "" {
			s.OSVersion = v
		}
	case "system.network":
		if v := str("mac_addresses"); v != "" && s.MACs == "" {
			s.MACs = v
		}
		if v := str("internal_ips"); v != "" && s.InternalIPs == "" {
			s.InternalIPs = v
		}
	}
}
