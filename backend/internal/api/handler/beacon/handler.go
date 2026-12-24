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
	"path/filepath"
	"strings"

	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	domainagent "fishtool/internal/domain/agent"
	beaconservice "fishtool/internal/service/beacon"
	eventssvc "fishtool/internal/service/events"
	"fishtool/internal/store"
)

type ListenerService interface {
	StartListener(ctx context.Context, id string) error
	StopListener(ctx context.Context, id string) error
	IsRunning(id string) bool
}

type Handler struct {
	store       store.Store
	listenerSvc ListenerService
	audit       shared.AuditFn
	evidenceDir string
	broker      *eventssvc.Broker
}

func New(st store.Store, svc ListenerService, audit shared.AuditFn, evidenceDir string) *Handler {
	return &Handler{store: st, listenerSvc: svc, audit: audit, evidenceDir: evidenceDir}
}

func (h *Handler) SetBroker(b *eventssvc.Broker) { h.broker = b }

func writeErr(w http.ResponseWriter, r *http.Request, status int, msg string) {
	response.WriteJSON(w, status, map[string]any{"error": msg})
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
		if strings.ContainsAny(*req.CallbackHost, "/\\ \t\r\n") {
			return fmt.Errorf("invalid callback_host")
		}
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
	created, err := h.store.CreateListener(r.Context(), domainagent.Listener{
		Name: req.Name, BindAddr: bind, CallbackHost: callbackHost, Port: req.Port,
		Status: domainagent.ListenerStopped,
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
	cb := cur.CallbackHost
	if err := validateListenerReq(&listenerRequest{Name: cur.Name, BindAddr: cur.BindAddr, CallbackHost: &cb, Port: cur.Port}, false); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	updated, err := h.store.UpdateListener(r.Context(), cur)
	if err != nil {
		writeErr(w, r, http.StatusConflict, err.Error())
		return
	}
	if h.audit != nil {
		h.audit(r, "update", "beacon_listener", id, "{}")
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteListener(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteListener(r.Context(), id); err != nil {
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
	if h.listenerSvc != nil && h.listenerSvc.IsRunning(id) {
		_ = h.listenerSvc.StopListener(r.Context(), id)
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

// ---- hosts / observations / evidence ----

func (h *Handler) ListHosts(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	search := q.Get("q")
	if search == "" {
		search = q.Get("search")
	}
	items, total, err := h.store.ListHosts(r.Context(), q.Get("listener_id"), search, q.Get("activity"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

type hostDetailResponse struct {
	Host         domainagent.Host              `json:"host"`
	Links        []domainagent.HostPayloadLink `json:"links"`
	Observations []domainagent.Observation     `json:"observations"`
	Evidence     []domainagent.Evidence        `json:"evidence"`
	Runs         []domainagent.PayloadRun      `json:"runs"`
}

func (h *Handler) GetHost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	host, err := h.store.GetHost(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "host not found")
		return
	}
	links, _ := h.store.ListHostPayloadLinks(r.Context(), id)
	evidence, _ := h.store.ListEvidenceByHost(r.Context(), id)
	observations, _ := h.store.ListObservationsByHost(r.Context(), id, 200)
	runs, _ := h.store.ListRunsByHost(r.Context(), id, 100)
	response.WriteJSON(w, http.StatusOK, hostDetailResponse{
		Host: host, Links: links, Observations: observations, Evidence: evidence, Runs: runs,
	})
}

func (h *Handler) DeleteHost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.store.GetHost(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "host not found")
		return
	}
	evidence, _ := h.store.ListEvidenceByHost(r.Context(), id)
	if err := h.store.DeleteHost(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	for _, ev := range evidence {
		if h.evidenceDir != "" {
			_ = os.Remove(filepath.Join(h.evidenceDir, ev.Category, ev.PayloadID, ev.StorageName))
		}
	}
	if h.audit != nil {
		h.audit(r, "delete", "beacon_host", id, "{}")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) HostEvidence(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.store.GetHost(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "host not found")
		return
	}
	items, err := h.store.ListEvidenceByHost(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": len(items)})
}

func (h *Handler) EvidenceByPayload(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("payloadId")
	items, err := h.store.ListEvidenceByPayload(r.Context(), pid)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	obs, _ := h.store.ListObservationsByPayload(r.Context(), pid)
	runs, _ := h.store.ListRunsByPayload(r.Context(), pid)
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"payload_id": pid, "evidence": items, "observations": obs, "runs": runs,
	})
}

func (h *Handler) DownloadEvidence(w http.ResponseWriter, r *http.Request) {
	eid := r.PathValue("id")
	ev, err := h.store.GetEvidence(r.Context(), eid)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "evidence not found")
		return
	}
	if h.evidenceDir == "" {
		writeErr(w, r, http.StatusNotFound, "evidence directory unavailable")
		return
	}
	path := filepath.Join(h.evidenceDir, ev.Category, ev.PayloadID, ev.StorageName)
	cleanRoot := filepath.Clean(h.evidenceDir) + string(os.PathSeparator)
	if !strings.HasPrefix(filepath.Clean(path), cleanRoot) {
		writeErr(w, r, http.StatusBadRequest, "invalid evidence path")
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
	if strings.HasPrefix(ct, "image/") {
		disp = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": ev.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, ev.Name, info.ModTime(), f)
}

func (h *Handler) RevokePayload(w http.ResponseWriter, r *http.Request) {
	payloadID := strings.TrimSpace(r.PathValue("payloadId"))
	if !beaconservice.ValidPayloadID(payloadID) {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid payload_id")
		return
	}
	if _, err := h.store.GetIssuedPayload(r.Context(), payloadID); err != nil {
		writeErr(w, r, http.StatusNotFound, "payload not found")
		return
	}
	if err := h.store.RevokeIssuedPayload(r.Context(), payloadID); err != nil {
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
