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

	"phishguard/internal/api/shared"
	"phishguard/internal/attachmentfile"
	"phishguard/internal/crypto"
	"phishguard/internal/doctime"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/dropevent"
	"phishguard/internal/guard"
	"phishguard/internal/logutil"
	"phishguard/internal/payload/model"
	"phishguard/internal/payload/proto"
	eventssvc "phishguard/internal/service/events"
	"phishguard/internal/store"
	"phishguard/internal/util"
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
	ErrInvalidPayload = errors.New("invalid payload")
)

type managedListener struct {
	listener  net.Listener
	config    model.Listener
	codecMode atomic.Value
	cancel    context.CancelFunc
	server    *http.Server
}

type Service struct {
	store       Store
	mu          sync.RWMutex
	closed      bool
	opLocks     util.KeyedLock
	blobLocks   util.KeyedLock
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
		evidenceDir: evidenceDir,
		connSlots:   make(chan struct{}, maxBeaconConnections),
		largeSlots:  make(chan struct{}, maxLargeFrameSlots),
		drops:       dropevent.New(st),
	}
}

func (s *Service) BlobLocks() *util.KeyedLock { return &s.blobLocks }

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
	return s.opLocks.Lock(id)
}

func (s *Service) SetListenerCodecMode(id, mode string) {
	if s == nil {
		return
	}
	unlock := s.lockListener(id)
	defer unlock()
	mode = strings.TrimSpace(mode)
	if mode == "" {
		mode = "auto"
	}
	s.mu.RLock()
	ml := s.listeners[id]
	s.mu.RUnlock()
	if ml != nil {
		ml.codecMode.Store(mode)
	}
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
	ml := &managedListener{listener: rawLn, config: cfg, cancel: cancel}
	mode := strings.TrimSpace(cfg.CodecMode)
	if mode == "" {
		mode = "auto"
	}
	ml.codecMode.Store(mode)
	srv := &http.Server{
		Handler:           s.beaconHTTPHandler(ml),
		MaxHeaderBytes:    8 << 10,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       120 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       75 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return listenCtx },
	}
	ml.server = srv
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
	defer ln.Close()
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
		_ = ml.listener.Close()
		ml.cancel()
	}
	err := s.store.SetListenerStatus(ctx, id, model.ListenerStopped)
	if err == nil || ok {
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
			_ = m.listener.Close()
			m.cancel()
		}(ml)
	}
	wg.Wait()
}

func (s *Service) beaconHTTPHandler(ml *managedListener) http.Handler {
	cfg := ml.config
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := s.guard.Load()
		if g != nil {
			allowed, retry, banned := g.CheckC2IP(shared.ClientIPKey(r))
			if !allowed {
				if banned {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				writeRetryAfter(w, http.StatusTooManyRequests, retry)
				return
			}
		}
		select {
		case s.connSlots <- struct{}{}:
			defer func() { <-s.connSlots }()
		default:
			writeRetryAfter(w, http.StatusServiceUnavailable, 1*time.Second)
			return
		}
		codecMode, _ := ml.codecMode.Load().(string)
		if codecMode == "" {
			codecMode = cfg.CodecMode
		}
		codec, err := proto.SelectCodec(codecMode, r.Header)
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
				writeRetryAfter(w, http.StatusServiceUnavailable, 2*time.Second)
				return
			}
		}
		kr := s.keyring.Load()
		if kr == nil {
			writeRetryAfter(w, http.StatusServiceUnavailable, 5*time.Second)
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
			if errors.Is(err, store.ErrNotFound) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			logutil.Warnf("telemetry: get issued payload %s: %v", frame.PayloadID, err)
			writeRetryAfter(w, http.StatusServiceUnavailable, 5*time.Second)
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
		if g != nil {
			allowed, retry, _ := g.CheckC2Payload(frame.PayloadID)
			if !allowed {
				writeRetryAfter(w, http.StatusTooManyRequests, retry)
				return
			}
		}
		if s.targetEmailBlocked(r.Context(), issued) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var art *preparedArtifact
		var unlockBlob func()
		var blobCreated bool
		if frame.MsgType == proto.MsgTypeArtifact {
			art, err = s.prepareArtifact(frame.Body)
			if err != nil {
				if errors.Is(err, ErrInvalidPayload) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				logutil.Warnf("telemetry: prepare artifact: %v", err)
				writeRetryAfter(w, http.StatusServiceUnavailable, 5*time.Second)
				return
			}
			// Lock this CAS relPath across disk write + DB commit so concurrent
			// DeleteHost/Prune/GC cannot unlink the blob before our link commits.
			// Lock order is strictly blobLock -> SQLite tx, never the reverse.
			unlockBlob = s.blobLocks.Lock(art.RelPath)
			defer func() {
				if unlockBlob != nil {
					unlockBlob()
					unlockBlob = nil
				}
			}()
			if s.evidenceDir != "" {
				var werr error
				blobCreated, werr = s.writeBlobFile(art.RelPath, art.Data)
				if werr != nil {
					logutil.Warnf("telemetry: write evidence blob: %v", werr)
					writeRetryAfter(w, http.StatusServiceUnavailable, 5*time.Second)
					return
				}
			}
			art.Data = nil
		}
		sourceIP := remoteHost(r.RemoteAddr)
		bgCtx := context.WithoutCancel(r.Context())
		effects, err := s.ingestFrame(bgCtx, cfg, issued, frame, sourceIP, art)
		if err != nil && blobCreated && art != nil && s.evidenceDir != "" {
			checkCtx, checkCancel := context.WithTimeout(bgCtx, 5*time.Second)
			if referenced, cerr := s.store.IsEvidenceBlobReferenced(checkCtx, art.RelPath); cerr == nil && !referenced {
				if p := s.safeEvidencePath(art.RelPath); p != "" {
					_ = os.Remove(p)
				}
			}
			checkCancel()
		}
		if unlockBlob != nil {
			unlockBlob()
			unlockBlob = nil
		}
		if err != nil {
			if errors.Is(err, ErrDuplicateFrame) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if errors.Is(err, ErrInvalidPayload) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if errors.Is(err, ErrSeqRejected) {
				if s.drops != nil {
					s.drops.Record(bgCtx, store.DropEvent{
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
		sideCtx, sideCancel := context.WithTimeout(bgCtx, 10*time.Second)
		s.applySideEffects(sideCtx, issued, effects)
		sideCancel()
		w.WriteHeader(http.StatusNoContent)
	})
}

type ingestEffects struct {
	firstHostBind   bool
	artifactStored  bool
	campaignID      string
	targetID        string
	hostID          string
	hostname        string
	username        string
	osVersion       string
	removedEvidence []string
	removedBlobs    []model.EvidenceBlob
}

func (s *Service) ingestFrame(ctx context.Context, listener model.Listener, issued model.IssuedPayload, frame *proto.InnerFrame, sourceIP string, art *preparedArtifact) (ingestEffects, error) {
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
			SessionID: hex.EncodeToString(frame.Session[:]), SourceIP: sourceIP, ClientVersion: "v1",
		})
		if err != nil {
			return err
		}
		switch frame.MsgType {
		case proto.MsgTypeEvents:
			return s.processEventsTx(txCtx, issued, &run, frame.Body, sourceIP, &effects)
		case proto.MsgTypeArtifact:
			if art == nil {
				return ErrInvalidPayload
			}
			return s.processArtifactTx(txCtx, issued, &run, art, sourceIP, &effects)
		}
		return nil
	})
	if err != nil {
		return effects, err
	}
	return effects, nil
}

func (s *Service) applySideEffects(ctx context.Context, issued model.IssuedPayload, effects ingestEffects) {
	if effects.firstHostBind || effects.artifactStored {
		s.publish(eventssvc.TypeBeaconCheckin, issued.CampaignID)
	}
	if effects.firstHostBind {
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
	rels := make([]string, 0, len(effects.removedEvidence)+len(effects.removedBlobs))
	rels = append(rels, effects.removedEvidence...)
	for _, blob := range effects.removedBlobs {
		rels = append(rels, blob.RelPath)
	}
	s.removeUnreferencedBlobs(ctx, rels)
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
		return ErrInvalidPayload
	}
	if len(eb.Records) == 0 {
		return nil
	}
	now := doctime.Now()
	var signals hostSignals
	var observations []model.Observation
	for _, rec := range eb.Records {
		mt := rec.Type
		if mt == "" {
			mt = rec.Module
		}
		dataJSON, _ := json.Marshal(rec.Fields)
		observations = append(observations, model.Observation{
			RunID: run.ID, PayloadID: issued.PayloadID, Instance: rec.Module, ModuleType: mt,
			SchemaVersion: model.SchemaVersion, DataJSON: string(dataJSON), CapturedAt: now,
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

type preparedArtifact struct {
	Category  string
	Name      string
	MimeType  string
	SHA256    string
	RelPath   string
	SizeBytes int64
	Data      []byte
}

func (s *Service) prepareArtifact(body []byte) (*preparedArtifact, error) {
	art, err := proto.ParseArtifactBody(body)
	if err != nil {
		return nil, ErrInvalidPayload
	}
	if len(art.Data) > maxEvidenceBytes {
		return nil, ErrInvalidPayload
	}
	cat := strings.TrimSpace(art.Category)
	switch strings.ToLower(cat) {
	case "screenshot", "screenshots":
		cat = "screenshots"
	case "截图", "evidence", "letters":
	default:
		cat = "evidence"
	}
	safeName, err := attachmentfile.SafeStorageName(art.Name)
	if err != nil || safeName == "" {
		return nil, ErrInvalidPayload
	}
	safeName = filepath.Base(strings.ReplaceAll(safeName, "\\", "_"))
	ext := strings.ToLower(filepath.Ext(safeName))
	if !allowedEvidenceExtensions[ext] {
		return nil, ErrInvalidPayload
	}
	sum := sha256.Sum256(art.Data)
	shaHex := hex.EncodeToString(sum[:])
	relPath := blobRelPath(shaHex)
	return &preparedArtifact{
		Category: cat, Name: safeName, MimeType: contentTypeForExt(ext),
		SHA256: shaHex, RelPath: relPath, SizeBytes: int64(len(art.Data)), Data: art.Data,
	}, nil
}

func (s *Service) processArtifactTx(ctx context.Context, issued model.IssuedPayload, run *model.PayloadRun, art *preparedArtifact, sourceIP string, effects *ingestEffects) error {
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
	now := doctime.Now()
	blob := model.EvidenceBlob{
		SHA256: art.SHA256, SizeBytes: art.SizeBytes, MimeType: art.MimeType,
		RelPath: art.RelPath, CreatedAt: now,
	}
	linkID, _ := shortToken()
	link := model.EvidenceLink{
		ID: linkID, PayloadID: issued.PayloadID, RunID: run.ID, HostID: hostID,
		CampaignID: issued.CampaignID, Category: art.Category, Name: art.Name,
		BlobSHA256: art.SHA256, ReceivedAt: now, CreatedAt: now,
	}
	if err := s.store.InsertEvidenceBlobAndLink(ctx, blob, link); err != nil {
		return fmt.Errorf("store evidence: %w", err)
	}
	removedLinks, orphanBlobs, perr := s.store.PruneEvidenceLinks(ctx, issued.PayloadID, art.Category,
		evidenceMaxFiles, evidenceKeepFiles, issued.CampaignID, evidenceCampaignMax, evidenceCampaignKeep)
	if perr != nil {
		return perr
	}
	effects.artifactStored = true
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

func (s *Service) writeBlobFile(relPath string, data []byte) (bool, error) {
	full := s.safeEvidencePath(relPath)
	if full == "" {
		return false, fmt.Errorf("invalid evidence path")
	}
	if _, err := os.Stat(full); err == nil {
		// Refresh mtime so orphan file sweep respects the grace window even
		// when reusing a previously orphaned on-disk CAS file.
		now := time.Now()
		_ = os.Chtimes(full, now, now)
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".blob-*")
	if err != nil {
		return false, err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return false, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return false, err
	}
	if err := os.Rename(tmpPath, full); err != nil {
		_ = os.Remove(tmpPath)
		return false, err
	}
	return true, nil
}

// removeUnreferencedBlobs deletes CAS files only after verifying under the
// per-blob lock that no active evidence_blobs row references the path.
func (s *Service) removeUnreferencedBlobs(ctx context.Context, relPaths []string) {
	if s.evidenceDir == "" || len(relPaths) == 0 {
		return
	}
	seen := make(map[string]bool, len(relPaths))
	for _, raw := range relPaths {
		rel := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "/")
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		p := s.safeEvidencePath(rel)
		if p == "" {
			continue
		}
		unlock := s.blobLocks.Lock(rel)
		referenced, err := s.store.IsEvidenceBlobReferenced(ctx, rel)
		if err == nil && !referenced {
			_ = os.Remove(p)
		}
		unlock()
	}
}

func writeRetryAfter(w http.ResponseWriter, status int, retry time.Duration) {
	secs := int(retry.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", fmt.Sprintf("%d", secs))
	w.WriteHeader(status)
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
	rels := make([]string, 0, len(removedLinks)+len(orphanBlobs))
	rels = append(rels, removedLinks...)
	for _, b := range orphanBlobs {
		rels = append(rels, b.RelPath)
	}
	s.removeUnreferencedBlobs(ctx, rels)
	s.sweepOrphanEvidenceFiles(ctx)
}

// sweepOrphanEvidenceFiles removes CAS files under evidenceDir/blobs that are
// not referenced by any evidence_blobs row and are older than a 1-hour grace
// period (covers crashed transactions and deleted campaigns/hosts).
func (s *Service) sweepOrphanEvidenceFiles(ctx context.Context) {
	if s.evidenceDir == "" {
		return
	}
	refs, err := s.store.ReferencedEvidenceRelPaths(ctx)
	if err != nil {
		logutil.Warnf("telemetry: list referenced evidence blobs: %v", err)
		return
	}
	referenced := make(map[string]bool, len(refs))
	for _, rel := range refs {
		referenced[strings.TrimPrefix(filepath.ToSlash(rel), "/")] = true
	}
	root := filepath.Join(s.evidenceDir, "blobs")
	cutoff := time.Now().Add(-time.Hour)
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d == nil || d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(s.evidenceDir, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if referenced[rel] {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.ModTime().After(cutoff) {
			return nil
		}
		unlock := s.blobLocks.Lock(rel)
		defer unlock()
		// Re-verify mtime and DB reference under lock in case a concurrent
		// artifact upload reused this CAS path after our initial snapshot.
		curInfo, serr := os.Stat(path)
		if serr != nil || curInfo.ModTime().After(cutoff) {
			return nil
		}
		if ref, rerr := s.store.IsEvidenceBlobReferenced(ctx, rel); rerr == nil && !ref {
			_ = os.Remove(path)
		}
		return nil
	})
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
	case ".json":
		return "application/json; charset=utf-8"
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
	".pdf": true, ".txt": true, ".csv": true, ".log": true, ".json": true,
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
