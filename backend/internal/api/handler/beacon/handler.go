package beacon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/logutil"
	"phishguard/internal/payload/model"
	"phishguard/internal/payload/proto"
	eventssvc "phishguard/internal/service/events"
	"phishguard/internal/store"
	"phishguard/internal/telemetry"
)

type ListenerService interface {
	StartListener(ctx context.Context, id string) error
	StopListener(ctx context.Context, id string) error
	IsRunning(id string) bool
}

type Handler struct {
	store       store.Store
	listenerSvc ListenerService
	svc         *telemetry.Service
	audit       shared.AuditFn
	evidenceDir string
	broker      *eventssvc.Broker
}

func New(st store.Store, svc *telemetry.Service, audit shared.AuditFn, evidenceDir string) *Handler {
	var ls ListenerService
	if svc != nil {
		ls = svc
	}
	return &Handler{store: st, listenerSvc: ls, svc: svc, audit: audit, evidenceDir: evidenceDir}
}

func (h *Handler) SetBroker(b *eventssvc.Broker) { h.broker = b }

func writeErr(w http.ResponseWriter, r *http.Request, status int, msg string) {
	response.WriteJSON(w, status, map[string]any{"detail": msg, "error": msg})
}

func (h *Handler) ListListeners(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.store.ListListeners(r.Context(), r.URL.Query().Get("q"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

type listenerRequest struct {
	Name         string  `json:"name"`
	BindAddr     string  `json:"bind_addr"`
	CallbackHost *string `json:"callback_host"`
	Port         int     `json:"port"`
	Status       *string `json:"status"`
	CodecMode    *string `json:"codec_mode"`
}

func validateListenerReq(req *listenerRequest, creating bool) error {
	if creating || req.Name != "" {
		if strings.TrimSpace(req.Name) == "" {
			return fmt.Errorf("name is required")
		}
	}
	if req.BindAddr != "" && net.ParseIP(req.BindAddr) == nil {
		return fmt.Errorf("bind_addr must be an IP address")
	}
	if req.CallbackHost != nil && *req.CallbackHost != "" {
		if err := model.ValidateCallbackHost(*req.CallbackHost); err != nil {
			return err
		}
	}
	if req.CodecMode != nil && !proto.ValidCodecMode(strings.TrimSpace(*req.CodecMode)) {
		return fmt.Errorf("invalid codec_mode (auto, raw, json_b64, form_b64)")
	}
	if creating || req.Port != 0 {
		if req.Port < 1 || req.Port > 65535 {
			return fmt.Errorf("port must be in [1,65535]")
		}
	}
	return nil
}

func (h *Handler) CreateListener(w http.ResponseWriter, r *http.Request) {
	var req listenerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid JSON body")
		return
	}
	if err := validateListenerReq(&req, true); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	bind := req.BindAddr
	if bind == "" {
		bind = "0.0.0.0"
	}
	callbackHost := ""
	if req.CallbackHost != nil {
		callbackHost = strings.TrimSpace(*req.CallbackHost)
	}
	codecLock := "auto"
	if req.CodecMode != nil && strings.TrimSpace(*req.CodecMode) != "" {
		codecLock = strings.TrimSpace(*req.CodecMode)
	}
	created, err := h.store.CreateListener(r.Context(), model.Listener{
		Name: req.Name, BindAddr: bind, CallbackHost: callbackHost, Port: req.Port,
		CodecMode: codecLock, Status: model.ListenerStopped,
	})
	if err != nil {
		writeErr(w, r, http.StatusConflict, err.Error())
		return
	}
	if h.audit != nil {
		h.audit(r, "create", "beacon_listener", created.ID, "{}")
	}
	response.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) GetListener(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	l, err := h.store.GetListener(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "listener not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, l)
}

func (h *Handler) UpdateListener(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, err := h.store.GetListener(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "listener not found")
		return
	}
	var req listenerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid JSON body")
		return
	}
	if h.listenerSvc != nil && h.listenerSvc.IsRunning(id) {
		if (req.BindAddr != "" && req.BindAddr != cur.BindAddr) || (req.Port != 0 && req.Port != cur.Port) {
			writeErr(w, r, http.StatusConflict, "stop the listener before changing bind_addr or port")
			return
		}
	}
	if req.Name != "" {
		cur.Name = req.Name
	}
	if req.BindAddr != "" {
		cur.BindAddr = req.BindAddr
	}
	if req.CallbackHost != nil {
		cur.CallbackHost = strings.TrimSpace(*req.CallbackHost)
	}
	if req.Port != 0 {
		cur.Port = req.Port
	}
	if req.CodecMode != nil {
		cur.CodecMode = strings.TrimSpace(*req.CodecMode)
		if cur.CodecMode == "" {
			cur.CodecMode = "auto"
		}
	}
	cb := cur.CallbackHost
	if err := validateListenerReq(&listenerRequest{Name: cur.Name, BindAddr: cur.BindAddr, CallbackHost: &cb, Port: cur.Port, CodecMode: &cur.CodecMode}, false); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	updated, err := h.store.UpdateListener(r.Context(), cur)
	if err != nil {
		writeErr(w, r, http.StatusConflict, err.Error())
		return
	}
	if h.svc != nil && req.CodecMode != nil {
		h.svc.SetListenerCodecMode(id, updated.CodecMode)
	}
	if h.audit != nil {
		h.audit(r, "update", "beacon_listener", id, "{}")
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteListener(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.store.GetListener(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "listener not found")
		return
	}
	// Pre-check recipe references BEFORE stopping a live listener so an in-use
	// listener never drops active callbacks on a rejected 409 DELETE.
	if recipes, _, err := h.store.ListRecipes(r.Context(), "", 0, 0); err == nil {
		for _, rec := range recipes {
			if rec.Endpoint.ListenerID == id {
				writeErr(w, r, http.StatusConflict, store.ErrListenerInUse.Error())
				return
			}
		}
	}
	wasRunning := h.listenerSvc != nil && h.listenerSvc.IsRunning(id)
	if wasRunning {
		if err := h.listenerSvc.StopListener(r.Context(), id); err != nil {
			writeErr(w, r, http.StatusConflict, err.Error())
			return
		}
	}
	if err := h.store.DeleteListener(r.Context(), id); err != nil {
		if wasRunning {
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
			if rerr := h.listenerSvc.StartListener(rbCtx, id); rerr != nil {
				logutil.Errorf("beacon: rollback restart listener %s failed after delete error (%v): %v", id, err, rerr)
			}
			rbCancel()
		}
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "listener not found")
			return
		}
		if errors.Is(err, store.ErrListenerInUse) {
			writeErr(w, r, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.audit != nil {
		h.audit(r, "delete", "beacon_listener", id, "{}")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) StartListener(w http.ResponseWriter, r *http.Request) {
	if h.listenerSvc == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "listener service unavailable")
		return
	}
	h.toggle(w, r, "start", h.listenerSvc.StartListener)
}
func (h *Handler) StopListener(w http.ResponseWriter, r *http.Request) {
	if h.listenerSvc == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "listener service unavailable")
		return
	}
	h.toggle(w, r, "stop", h.listenerSvc.StopListener)
}

func (h *Handler) toggle(w http.ResponseWriter, r *http.Request, action string, fn func(context.Context, string) error) {
	id := r.PathValue("id")
	if _, err := h.store.GetListener(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "listener not found")
		return
	}
	if err := fn(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusConflict, err.Error())
		return
	}
	l, _ := h.store.GetListener(r.Context(), id)
	if h.audit != nil {
		h.audit(r, action, "beacon_listener", id, "{}")
	}
	response.WriteJSON(w, http.StatusOK, l)
}

// ---- telemetry queries ----

func (h *Handler) requireSvc(w http.ResponseWriter, r *http.Request) bool {
	if h.svc == nil {
		writeErr(w, r, http.StatusInternalServerError, "telemetry service unavailable")
		return false
	}
	return true
}

func (h *Handler) ListHosts(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	search := q.Get("q")
	if search == "" {
		search = q.Get("search")
	}
	campaignID := q.Get("campaign_id")
	if campaignID == "" {
		campaignID = q.Get("campaign")
	}
	items, total, err := h.svc.QueryHosts(r.Context(), telemetry.HostQuery{
		Page: page, PageSize: pageSize, CampaignID: campaignID,
		ListenerID: q.Get("listener_id"), Search: search, Activity: q.Get("activity"), Sort: q.Get("sort"),
	})
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) ListRuns(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	search := firstNonEmpty(q.Get("q"), q.Get("search"))
	campaignID := firstNonEmpty(q.Get("campaign_id"), q.Get("campaign"))
	items, total, err := h.svc.QueryRuns(r.Context(), telemetry.RunQuery{
		Page: page, PageSize: pageSize, CampaignID: campaignID,
		ListenerID: q.Get("listener_id"), PayloadID: q.Get("payload_id"),
		HostID: q.Get("host_id"), Search: search,
	})
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

type runDetailResponse struct {
	Run          model.PayloadRun    `json:"run"`
	Host         *model.Host         `json:"host,omitempty"`
	Observations []model.Observation `json:"observations"`
	Evidence     []model.Evidence    `json:"evidence"`
}

func (h *Handler) GetRun(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	id := r.PathValue("id")
	run, err := h.svc.GetRun(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "run not found")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	var hostPtr *model.Host
	if run.HostID != "" {
		if host, herr := h.svc.GetHost(r.Context(), run.HostID); herr == nil {
			hostPtr = &host
		}
	}
	obs, _ := h.svc.ListRunObservations(r.Context(), id)
	evs, _ := h.svc.ListRunEvidence(r.Context(), id)
	if obs == nil {
		obs = []model.Observation{}
	}
	if evs == nil {
		evs = []model.Evidence{}
	}
	response.WriteJSON(w, http.StatusOK, runDetailResponse{
		Run: run, Host: hostPtr, Observations: obs, Evidence: evs,
	})
}

func (h *Handler) ListObservations(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	items, total, err := h.svc.QueryObservations(r.Context(), telemetry.ObservationQuery{
		Page: page, PageSize: pageSize, CampaignID: q.Get("campaign_id"),
		PayloadID: q.Get("payload_id"), HostID: q.Get("host_id"),
		RunID: q.Get("run_id"), ModuleType: q.Get("module_type"),
	})
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) ListEvidence(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	var pinned *bool
	if raw := strings.TrimSpace(q.Get("pinned")); raw != "" {
		v := raw == "1" || strings.EqualFold(raw, "true")
		pinned = &v
	}
	items, total, err := h.svc.QueryEvidence(r.Context(), telemetry.EvidenceQuery{
		Page: page, PageSize: pageSize, CampaignID: q.Get("campaign_id"),
		PayloadID: q.Get("payload_id"), HostID: q.Get("host_id"),
		RunID: q.Get("run_id"), Category: q.Get("category"), Pinned: pinned,
	})
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

type hostDetailResponse struct {
	Host         model.Host              `json:"host"`
	Links        []model.HostPayloadLink `json:"links"`
	Observations []model.Observation     `json:"observations"`
	Evidence     []model.Evidence        `json:"evidence"`
	Runs         []model.PayloadRun      `json:"runs"`
}

func (h *Handler) GetHost(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	id := r.PathValue("id")
	host, err := h.svc.GetHost(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "host not found")
		return
	}
	links, _ := h.svc.ListHostLinks(r.Context(), id)
	evidence, _ := h.svc.ListHostEvidence(r.Context(), id)
	observations, _ := h.svc.ListHostObservations(r.Context(), id)
	runs, _ := h.svc.ListHostRuns(r.Context(), id)
	response.WriteJSON(w, http.StatusOK, hostDetailResponse{
		Host: host, Links: links, Observations: observations, Evidence: evidence, Runs: runs,
	})
}

func (h *Handler) DeleteHost(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	id := r.PathValue("id")
	if _, err := h.svc.GetHost(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "host not found")
		return
	}
	if err := h.svc.DeleteHost(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.audit != nil {
		h.audit(r, "delete", "beacon_host", id, "{}")
	}
	w.WriteHeader(http.StatusNoContent)
}

type mergeHostRequest struct {
	SourceHostID string `json:"source_host_id"`
	OtherHostID  string `json:"other_host_id"`
	HostID       string `json:"host_id"`
}

func (h *Handler) MergeHosts(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	targetID := r.PathValue("id")
	var req mergeHostRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid JSON body")
		return
	}
	sourceID := firstNonEmpty(req.SourceHostID, req.OtherHostID, req.HostID)
	if sourceID == "" {
		writeErr(w, r, http.StatusUnprocessableEntity, "source_host_id is required")
		return
	}
	host, err := h.svc.MergeHosts(r.Context(), targetID, sourceID)
	if err != nil {
		if errors.Is(err, store.ErrHostMergeSame) {
			writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "host not found")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.audit != nil {
		h.audit(r, "merge", "beacon_host", targetID, fmt.Sprintf(`{"source_host_id":%q}`, sourceID))
	}
	response.WriteJSON(w, http.StatusOK, host)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (h *Handler) HostEvidence(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	id := r.PathValue("id")
	if _, err := h.svc.GetHost(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "host not found")
		return
	}
	items, err := h.svc.ListHostEvidence(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": len(items)})
}

func (h *Handler) EvidenceByPayload(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	pid := r.PathValue("payloadId")
	items, err := h.svc.ListPayloadEvidence(r.Context(), pid)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	obs, _ := h.svc.ListPayloadObservations(r.Context(), pid)
	runs, _ := h.svc.ListPayloadRuns(r.Context(), pid)
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"payload_id": pid, "evidence": items, "observations": obs, "runs": runs,
	})
}

func (h *Handler) DownloadEvidence(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	eid := r.PathValue("id")
	ev, ok, err := h.svc.GetEvidence(r.Context(), eid)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, r, http.StatusNotFound, "evidence not found")
		return
	}
	path := h.svc.EvidenceFilePath(ev)
	if path == "" {
		writeErr(w, r, http.StatusNotFound, "evidence file unavailable")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "evidence file missing")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeErr(w, r, http.StatusNotFound, "evidence file missing")
		return
	}
	ct := ev.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	disp := "attachment"
	switch strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0])) {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		disp = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": ev.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, ev.Name, info.ModTime(), f)
}

type pinEvidenceRequest struct {
	Pinned bool `json:"pinned"`
}

func (h *Handler) PinEvidence(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	id := r.PathValue("id")
	var req pinEvidenceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid JSON body")
		return
	}
	if err := h.svc.SetEvidencePinned(r.Context(), id, req.Pinned); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "evidence not found")
			return
		}
		if errors.Is(err, store.ErrEvidencePinnedLimit) {
			writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.audit != nil {
		h.audit(r, "pin", "beacon_evidence", id, fmt.Sprintf(`{"pinned":%v}`, req.Pinned))
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "pinned": req.Pinned})
}

func (h *Handler) EvidenceQuota(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	q, err := h.svc.EvidenceQuota(r.Context())
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, q)
}

func (h *Handler) RevokePayload(w http.ResponseWriter, r *http.Request) {
	if !h.requireSvc(w, r) {
		return
	}
	payloadID := strings.TrimSpace(r.PathValue("payloadId"))
	if !proto.ValidPayloadID(payloadID) {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid payload_id")
		return
	}
	if _, err := h.svc.GetPayload(r.Context(), payloadID); err != nil {
		writeErr(w, r, http.StatusNotFound, "payload not found")
		return
	}
	if err := h.svc.RevokePayload(r.Context(), payloadID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusConflict, "payload already revoked or expired")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.audit != nil {
		h.audit(r, "beacon_payload_revoked", "issued_payload", payloadID, "{}")
	}
	if h.broker != nil {
		h.broker.Publish(eventssvc.Event{Topic: eventssvc.TopicBeacon, Type: eventssvc.TypeBeaconPayload})
	}
	response.WriteJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}
