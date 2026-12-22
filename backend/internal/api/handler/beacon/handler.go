package beacon

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	"fishtool/internal/doctime"
	storeBeacon "fishtool/internal/domain/beacon"
	"fishtool/internal/logutil"
	beaconservice "fishtool/internal/service/beacon"
	eventssvc "fishtool/internal/service/events"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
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
	dirMu       sync.RWMutex
	evidenceDir string
	broker      *eventssvc.Broker
}

func New(st store.Store, listenerSvc ListenerService, a shared.AuditFn, evidenceDir string) *Handler {
	return &Handler{store: st, listenerSvc: listenerSvc, audit: a, evidenceDir: evidenceDir}
}

func (h *Handler) SetEvidenceDir(dir string) {
	if h != nil {
		h.dirMu.Lock()
		h.evidenceDir = dir
		h.dirMu.Unlock()
	}
}
func (h *Handler) getEvidenceDir() string {
	h.dirMu.RLock()
	defer h.dirMu.RUnlock()
	return h.evidenceDir
}
func (h *Handler) SetBroker(b *eventssvc.Broker) {
	if h != nil {
		h.broker = b
	}
}

func checkListenerWriteErr(err error, port int, phrase string) {
	if errors.Is(err, store.ErrPortInUse) {
		crud.Fail(apperr.NewConflictKey(msg.M("beacon.port_in_use", msg.Params{"port": port, "detail": err.Error()})))
	}
	crud.CheckInt(err, phrase)
}

func (h *Handler) ListListeners(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	listeners, total, err := h.store.ListListeners(r.Context(), r.URL.Query().Get("q"), page, pageSize)
	crud.WriteListResponse(w, r, dto.ListenerResponsesFromStore(listeners), total, page, pageSize, err, "list beacon listeners")
}

func (h *Handler) CreateListener(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		l := crud.MustDecodeValid[dto.CreateListenerRequest](r).Listener()
		created, err := h.store.CreateListener(r.Context(), l)
		checkListenerWriteErr(err, l.Port, "create beacon listener")
		crud.Audit(h.audit, r, "create", "beacon_listener", created.ID, "{}")
		response.WriteJSON(w, http.StatusCreated, dto.ListenerResponseFromStore(created))
	})
}

func (h *Handler) GetListener(w http.ResponseWriter, r *http.Request) {
	if l, ok := crud.GetByID(w, r, r.PathValue("id"), h.store.GetListener, "beacon.listener_not_found", "beacon.listener_query_failed"); ok {
		response.WriteJSON(w, http.StatusOK, dto.ListenerResponseFromStore(l))
	}
}

func (h *Handler) UpdateListener(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		cur, err := h.store.GetListener(r.Context(), id)
		cur = crud.Lookup("beacon.listener_not_found", "beacon.listener_query_failed", cur, err)
		beforeBind, beforePort := cur.BindAddr, cur.Port
		crud.MustDecodeValid[dto.UpdateListenerRequest](r).ApplyTo(&cur)
		if h.listenerSvc != nil && h.listenerSvc.IsRunning(id) && (cur.BindAddr != beforeBind || cur.Port != beforePort) {
			crud.Fail(apperr.NewConflict("cannot change bind_addr or port while listener is running; stop it first"))
		}
		updated, err := h.store.UpdateListener(r.Context(), cur)
		checkListenerWriteErr(err, cur.Port, "update beacon listener")
		crud.Audit(h.audit, r, "update", "beacon_listener", id, "{}")
		response.WriteJSON(w, http.StatusOK, dto.ListenerResponseFromStore(updated))
	})
}

func (h *Handler) DeleteListener(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		if h.listenerSvc.IsRunning(id) {
			_ = h.listenerSvc.StopListener(r.Context(), id)
		}
		victims, _, listErr := h.store.ListVictims(r.Context(), id, "", "", 0, 0)
		crud.CheckInt(h.store.DeleteListener(r.Context(), id), "delete beacon listener")
		if listErr == nil {
			dir := h.getEvidenceDir()
			for _, v := range victims {
				removePayloadEvidence(dir, v.PayloadID)
			}
		}
		crud.Audit(h.audit, r, "delete", "beacon_listener", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) StartListener(w http.ResponseWriter, r *http.Request) {
	h.toggleListener(w, r, "start", h.listenerSvc.StartListener)
}
func (h *Handler) StopListener(w http.ResponseWriter, r *http.Request) {
	h.toggleListener(w, r, "stop", h.listenerSvc.StopListener)
}

func (h *Handler) toggleListener(w http.ResponseWriter, r *http.Request, action string, fn func(context.Context, string) error) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		l, err := h.store.GetListener(r.Context(), id)
		crud.Lookup("beacon.listener_not_found", "beacon.listener_query_failed", l, err)
		crud.CheckInt(fn(r.Context(), id), action+" beacon listener")
		crud.Audit(h.audit, r, action, "beacon_listener", id, "{}")
		l, err = h.store.GetListener(r.Context(), id)
		crud.CheckInt(err, "get updated listener")
		response.WriteJSON(w, http.StatusOK, dto.ListenerResponseFromStore(l))
	})
}

func (h *Handler) HandleListenerHostCounts(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		counts, err := h.store.ListenerHostCounts(r.Context())
		crud.CheckInt(err, "listener host counts failed")
		if counts == nil {
			counts = map[string]int{}
		}
		response.WriteJSON(w, http.StatusOK, counts)
	})
}

func (h *Handler) HandleRevokePayload(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		payloadID := strings.TrimSpace(r.PathValue("payloadId"))
		crud.ReqVal(beaconservice.ValidPayloadID(payloadID), "beacon.payload_invalid")
		_, err := h.store.GetBuildAuditByPayloadID(r.Context(), payloadID)
		crud.ReqNF(err == nil, "beacon.payload_invalid")
		crud.CheckInt(h.store.RevokeBuildAudit(r.Context(), payloadID), "revoke payload failed")
		crud.Audit(h.audit, r, "beacon_payload_revoked", "beacon_payload", payloadID, "{}")
		if h.broker != nil {
			h.broker.Publish(eventssvc.Event{Topic: eventssvc.TopicBeacon, Type: eventssvc.TypeBeaconPayload})
		}
		response.WriteJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
	})
}

func normalizeVictimActivity(raw string) string {
	switch raw {
	case "active", "offline", "history":
		return raw
	default:
		return ""
	}
}

func (h *Handler) ListVictims(w http.ResponseWriter, r *http.Request) {
	page, pageSize, q := 0, 0, r.URL.Query()
	page, pageSize = shared.PageParams(r)
	victims, total, err := h.store.ListVictims(shared.SortContext(r), q.Get("listener_id"), q.Get("search"), normalizeVictimActivity(q.Get("activity")), page, pageSize)
	crud.WriteListResponse(w, r, dto.VictimResponsesFromStore(victims), total, page, pageSize, err, "list beacon victims")
}

func (h *Handler) HandleVictimActivitySummary(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		q := r.URL.Query()
		counts, err := h.store.CountVictimActivity(r.Context(), q.Get("listener_id"), q.Get("search"))
		crud.CheckInt(err, "count beacon victim activity")
		response.WriteJSON(w, http.StatusOK, counts)
	})
}

func (h *Handler) GetVictim(w http.ResponseWriter, r *http.Request) {
	if v, ok := crud.GetByID(w, r, r.PathValue("id"), h.store.GetVictim, "beacon.victim_not_found", "beacon.victim_query_failed"); ok {
		response.WriteJSON(w, http.StatusOK, dto.VictimResponseFromStore(v))
	}
}

func (h *Handler) removeOrphans(payloadIDs []string) {
	dir := h.getEvidenceDir()
	for _, pid := range payloadIDs {
		removePayloadEvidence(dir, pid)
	}
}

func (h *Handler) DeleteVictim(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		orphans, err := h.store.DeleteVictim(r.Context(), id)
		crud.CheckInt(err, "delete beacon victim")
		h.removeOrphans(orphans)
		crud.Audit(h.audit, r, "delete", "beacon_victim", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) DeleteVictimsBatch(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		body := crud.MustDecode[struct {
			IDs []string `json:"ids"`
		}](r)
		ids := shared.NormalizeBatchIDs(body.IDs, 1001)
		crud.ReqVal(len(ids) > 0, "beacon.ids_required")
		if len(ids) > 1000 {
			crud.Fail(apperr.NewValidationKey(msg.M(contract.BulkDeleteLimit, msg.Params{"max": 1000})))
		}
		orphans, deleted, err := h.store.DeleteVictimsByIDs(r.Context(), ids)
		crud.CheckInt(err, "delete beacon victims")
		h.removeOrphans(orphans)
		crud.Audit(h.audit, r, "delete_batch", "beacon_victim", "", fmt.Sprintf(`{"requested":%d,"deleted":%d}`, len(ids), deleted))
		response.WriteJSON(w, http.StatusOK, map[string]int{"deleted": deleted})
	})
}

func (h *Handler) DeleteAllVictims(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		payloadIDs, err := h.store.DeleteAllVictims(r.Context())
		crud.CheckInt(err, "delete all beacon victims")
		h.removeOrphans(payloadIDs)
		crud.Audit(h.audit, r, "delete_all", "beacon_victim", "", "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) HandleVictimsByTag(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		tag := strings.TrimSpace(r.URL.Query().Get("tag"))
		crud.ReqVal(tag != "", "beacon.tag_required")
		page, pageSize := shared.PageParams(r)
		victims, total, err := h.store.ListVictimsByTag(r.Context(), tag, page, pageSize)
		crud.WriteListResponse(w, r, dto.VictimResponsesFromStore(victims), total, page, pageSize, err, "list victims by tag")
	})
}

func (h *Handler) HandleVictimTagGroups(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		q, page, pageSize := r.URL.Query(), 0, 0
		page, pageSize = shared.PageParams(r)
		groups, total, err := h.store.ListVictimTagGroups(r.Context(), q.Get("search"), normalizeVictimActivity(q.Get("activity")), page, pageSize)
		crud.CheckInt(err, "list victim tag groups failed")
		if groups == nil {
			groups = []storeBeacon.VictimTagGroup{}
		}
		response.WriteJSON(w, http.StatusOK, map[string]any{"data": groups, "total": total, "page": page, "page_size": pageSize})
	})
}

func (h *Handler) VictimScreenshots(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		v, err := h.store.GetVictim(r.Context(), r.PathValue("id"))
		v = crud.Lookup("beacon.victim_not_found", "get victim failed", v, err)
		type shot struct {
			Filename   string `json:"filename"`
			CapturedAt string `json:"captured_at"`
			SizeBytes  int64  `json:"size_bytes"`
		}
		shots := make([]shot, 0, 4)
		if dir := h.getEvidenceDir(); v.PayloadID != "" && dir != "" {
			if _, err := attachmentfile.SafeStorageName(v.PayloadID); err == nil {
				if entries, err := os.ReadDir(filepath.Join(dir, "截图", v.PayloadID)); err == nil {
					for _, e := range entries {
						if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
							if info, err := e.Info(); err == nil {
								shots = append(shots, shot{Filename: e.Name(), CapturedAt: info.ModTime().UTC().Format(time.RFC3339), SizeBytes: info.Size()})
							}
						}
					}
				}
			}
		}
		sort.Slice(shots, func(i, j int) bool { return shots[i].CapturedAt > shots[j].CapturedAt })
		response.WriteJSON(w, http.StatusOK, map[string]any{"payload_id": v.PayloadID, "data": shots, "total": len(shots)})
	})
}

var evidenceContentTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	".gif": "image/gif", ".bmp": "image/bmp", ".webp": "image/webp",
}

func (h *Handler) HandleScreenshot(w http.ResponseWriter, r *http.Request) {
	_, tail, ok := strings.Cut(r.URL.Path, "/screenshots/")
	payloadID, filename, hasFile := strings.Cut(tail, "/")
	if !ok || !hasFile || payloadID == "" || filename == "" || !beaconservice.ValidPayloadID(payloadID) {
		http.NotFound(w, r)
		return
	}
	path, err := attachmentfile.StoragePath(filepath.Join(h.getEvidenceDir(), "截图", payloadID), filename)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=3600, immutable")
	cond304 := false
	if ims := r.Header.Get("If-Modified-Since"); ims != "" {
		if t, perr := http.ParseTime(ims); perr == nil && !info.ModTime().Truncate(1e9).After(t) {
			cond304 = true
		}
	}
	if !cond304 {
		crud.Audit(h.audit, r, "view_screenshot", "beacon_screenshot", filename, "")
	}
	if ctype, ok := evidenceContentTypes[strings.ToLower(filepath.Ext(path))]; ok {
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Disposition", "inline")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
	}
	http.ServeFile(w, r, path)
}

func evidenceFilePath(evidenceDir, payloadID, filename string) (string, bool) {
	if payloadID == "" || filename == "" {
		return "", false
	}
	if _, err := attachmentfile.SafeStorageName(payloadID); err != nil {
		return "", false
	}
	path, err := attachmentfile.StoragePath(filepath.Join(evidenceDir, "截图", payloadID), filename)
	return path, err == nil
}

func removePayloadEvidence(evidenceDir, payloadID string) {
	if evidenceDir == "" || payloadID == "" {
		return
	}
	if _, err := attachmentfile.SafeStorageName(payloadID); err != nil {
		return
	}
	categories, err := os.ReadDir(evidenceDir)
	if err != nil {
		return
	}
	for _, cat := range categories {
		if !cat.IsDir() {
			continue
		}
		payloadDir := filepath.Join(evidenceDir, cat.Name(), payloadID)
		if entries, err := os.ReadDir(payloadDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					_ = os.Remove(filepath.Join(payloadDir, e.Name()))
				}
			}
			_ = os.Remove(payloadDir)
		}
	}
}

type (
	zipManifestRow struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Bytes  int64  `json:"bytes"`
	}
	victimExportEntry struct {
		ID              string          `json:"id"`
		TargetID        string          `json:"target_id"`
		PayloadID       string          `json:"payload_id"`
		Hostname        string          `json:"hostname"`
		Username        string          `json:"username"`
		MACAddress      string          `json:"mac_address"`
		InternalIPs     string          `json:"internal_ips"`
		PublicIP        string          `json:"public_ip"`
		OSVersion       string          `json:"os_version"`
		Uptime          string          `json:"uptime"`
		ScreenshotLocal string          `json:"screenshot_local,omitempty"`
		ScreenshotFile  string          `json:"screenshot_file,omitempty"`
		SocketSourceIP  string          `json:"socket_source_ip"`
		ExtraJSON       string          `json:"extra_data,omitempty"`
		FirstSeenAt     doctime.Instant `json:"first_seen_at"`
		LastSeenAt      doctime.Instant `json:"last_seen_at"`
	}
)

func (h *Handler) HandleExportVictims(w http.ResponseWriter, r *http.Request) {
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	crud.Serve(w, r, func() {
		q := r.URL.Query()
		search := q.Get("search")
		listenerID := cmp.Or(strings.TrimSpace(q.Get("listener_id")), strings.TrimSpace(q.Get("listener")))
		activity := normalizeVictimActivity(q.Get("activity"))
		var victims []store.BeaconVictim
		err := shared.RunInReadSnapshot(r.Context(), h.store, func(snapCtx context.Context) error {
			return shared.ForEachPage(
				func(page int) ([]store.BeaconVictim, int, error) {
					return h.store.ListVictims(snapCtx, listenerID, search, activity, page, shared.ExportPageSize)
				},
				func(batch []store.BeaconVictim) error {
					victims = append(victims, batch...)
					return nil
				})
		})
		crud.CheckInt(err, "list victims for export")
		groups := map[string][]store.BeaconVictim{}
		var order []string
		for _, v := range victims {
			key := cmp.Or(v.TargetID, v.Hostname, "unknown")
			if _, ok := groups[key]; !ok {
				order = append(order, key)
			}
			groups[key] = append(groups[key], v)
		}
		sort.Strings(order)
		h.writeVictimZip(w, r, fmt.Sprintf("victims_%s.zip", util.Now().Format("20060102_150405")), victims, order, groups,
			fmt.Sprintf(`{"count":%d,"search":%q,"listener":%q,"activity":%q,"groups":%d}`, len(victims), search, listenerID, activity, len(groups)))
	})
}

func (h *Handler) HandleExportVictimsByTag(w http.ResponseWriter, r *http.Request) {
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	crud.Serve(w, r, func() {
		tag := strings.TrimSpace(r.URL.Query().Get("tag"))
		crud.ReqVal(tag != "", "beacon.tag_required")
		var victims []store.BeaconVictim
		err := shared.RunInReadSnapshot(r.Context(), h.store, func(snapCtx context.Context) error {
			return shared.ForEachPage(
				func(page int) ([]store.BeaconVictim, int, error) {
					return h.store.ListVictimsByTag(snapCtx, tag, page, shared.ExportPageSize)
				},
				func(batch []store.BeaconVictim) error {
					victims = append(victims, batch...)
					return nil
				})
		})
		crud.CheckInt(err, "list victims by tag for export")
		h.writeVictimZip(w, r, fmt.Sprintf("victims_tag_%s_%s.zip", sanitizeFilename(tag), util.Now().Format("20060102_150405")),
			victims, []string{tag}, map[string][]store.BeaconVictim{tag: victims}, fmt.Sprintf(`{"count":%d,"tag":%q}`, len(victims), tag))
	})
}

func safeScreenshotExt(filename string) string {
	switch ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename))); ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
		return ext
	default:
		return ".jpg"
	}
}

func (h *Handler) writeVictimZip(w http.ResponseWriter, r *http.Request, filename string, victims []store.BeaconVictim, order []string, groups map[string][]store.BeaconVictim, auditMeta string) {
	crud.ReqNF(len(victims) > 0, "beacon.export_no_victims")
	csvBuf, err := buildVictimCSV(victims)
	crud.CheckInt(err, "build victim export CSV")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", response.AttachmentFilename(filename))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	w.WriteHeader(http.StatusOK)
	zw := zip.NewWriter(w)
	counters, dir := map[string]int{}, h.getEvidenceDir()
	var manifest []zipManifestRow
	var writeErr error
	writeEntry := func(name string, data []byte) bool {
		if writeErr != nil {
			return false
		}
		ew, zerr := zw.Create(name)
		if zerr != nil {
			writeErr = zerr
			return false
		}
		n, werr := ew.Write(data)
		if werr != nil {
			writeErr = werr
			return false
		}
		sum := sha256.Sum256(data[:n])
		manifest = append(manifest, zipManifestRow{Path: name, SHA256: hex.EncodeToString(sum[:]), Bytes: int64(n)})
		return true
	}
	writeFileEntry := func(name, srcPath string) bool {
		if writeErr != nil {
			return false
		}
		f, oerr := os.Open(srcPath)
		if oerr != nil {
			return true
		}
		defer f.Close()
		ew, zerr := zw.Create(name)
		if zerr != nil {
			writeErr = zerr
			return false
		}
		hasher := sha256.New()
		n, cerr := io.Copy(io.MultiWriter(ew, hasher), f)
		if cerr != nil {
			writeErr = cerr
			return false
		}
		manifest = append(manifest, zipManifestRow{Path: name, SHA256: hex.EncodeToString(hasher.Sum(nil)), Bytes: n})
		return true
	}
	for _, label := range order {
		if writeErr != nil {
			break
		}
		dirName := sanitizeFilename(label)
		for _, v := range groups[label] {
			if writeErr != nil {
				break
			}
			if cerr := r.Context().Err(); cerr != nil {
				writeErr = cerr
				break
			}
			counters[dirName]++
			seq := counters[dirName]
			jsonData, _ := json.MarshalIndent(victimExportEntry{
				ID: v.ID, TargetID: v.TargetID, PayloadID: v.PayloadID, Hostname: v.Hostname, Username: v.Username,
				MACAddress: v.MACAddress, InternalIPs: v.InternalIPs, PublicIP: v.PublicIP, OSVersion: v.OSVersion,
				Uptime: v.Uptime, ScreenshotLocal: v.ScreenshotLocal, ScreenshotFile: v.ScreenshotFile,
				SocketSourceIP: v.SocketSourceIP, ExtraJSON: v.ExtraJSON, FirstSeenAt: v.FirstSeenAt, LastSeenAt: v.LastSeenAt,
			}, "", "  ")
			if !writeEntry(fmt.Sprintf("%s/%03d_info.json", dirName, seq), jsonData) {
				break
			}
			if v.ScreenshotFile != "" {
				if p, ok := evidenceFilePath(dir, v.PayloadID, v.ScreenshotFile); ok {
					ext := safeScreenshotExt(v.ScreenshotFile)
					if !writeFileEntry(fmt.Sprintf("%s/%03d_screenshot%s", dirName, seq, ext), p) {
						break
					}
				}
			}
		}
	}
	if writeErr == nil {
		writeEntry("_summary.csv", csvBuf)
	}
	if writeErr == nil && len(manifest) > 0 {
		if data, merr := json.MarshalIndent(map[string]any{"format": 1, "entries": manifest}, "", "  "); merr == nil {
			if ew, zerr := zw.Create("_manifest.json"); zerr == nil {
				_, writeErr = ew.Write(data)
			} else {
				writeErr = zerr
			}
		}
	}
	if writeErr != nil {
		logutil.Errorf("write victim zip %s: %v", filename, writeErr)
		return
	}
	if cerr := zw.Close(); cerr != nil {
		logutil.Errorf("close victim zip %s: %v", filename, cerr)
		return
	}
	crud.Audit(h.audit, r, "export", "beacon_victim", "", auditMeta)
}

func (h *Handler) HandleExportTagGroups(w http.ResponseWriter, r *http.Request) {
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	crud.Serve(w, r, func() {
		q := r.URL.Query()
		search, activity := q.Get("search"), normalizeVictimActivity(q.Get("activity"))
		groups, _, err := h.store.ListVictimTagGroups(r.Context(), search, activity, 0, 0)
		crud.CheckInt(err, "list victim tag groups for export")
		crud.ReqNF(len(groups) > 0, "beacon.export_no_tag_groups")
		now, ctx := util.Now(), r.Context()
		activeCut, offlineCut := doctime.New(now.Add(-10*time.Minute)), doctime.New(now.Add(-24*time.Hour))
		grade := func(lastSeen doctime.Instant) string {
			if !lastSeen.Before(activeCut) {
				return i18n.T(ctx, "export.status_active")
			}
			if !lastSeen.Before(offlineCut) {
				return i18n.T(ctx, "export.status_offline")
			}
			return i18n.T(ctx, "export.status_history")
		}
		response.ExportCSV(w, fmt.Sprintf("tag_groups_%s.csv", now.Format("20060102_150405")),
			[]string{i18n.T(ctx, "export.col_index"), i18n.T(ctx, "export.col_tag"), i18n.T(ctx, "export.col_runs"), i18n.T(ctx, "export.col_first_seen"), i18n.T(ctx, "export.col_last_seen"), i18n.T(ctx, "export.col_status")},
			func(write func(...string)) error {
				for i, g := range groups {
					write(strconv.Itoa(i+1), g.Tag, strconv.Itoa(g.Runs), response.CSVTime(g.FirstSeen), response.CSVTime(g.LastSeen), grade(g.LastSeen))
				}
				return nil
			})
		crud.Audit(h.audit, r, "export", "beacon_tag_group", "", fmt.Sprintf(`{"count":%d,"search":%q,"activity":%q}`, len(groups), search, activity))
	})
}

func buildVictimCSV(victims []store.BeaconVictim) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(&buf)
	if err := cw.Write([]string{"No.", "Target ID", "Payload ID", "Hostname", "Username", "Public IP", "Socket Source IP", "Internal IPs", "MAC Address", "OS Version", "Uptime", "Screenshot File", "First Seen", "Last Seen"}); err != nil {
		return nil, fmt.Errorf("write CSV header: %w", err)
	}
	sc := response.SanitizeSpreadsheetCell
	for i, v := range victims {
		if err := cw.Write([]string{
			strconv.Itoa(i + 1), sc(v.TargetID), sc(v.PayloadID), sc(v.Hostname), sc(v.Username), sc(v.PublicIP), sc(v.SocketSourceIP),
			sc(v.InternalIPs), sc(v.MACAddress), sc(v.OSVersion), sc(v.Uptime), sc(v.ScreenshotFile), sc(response.CSVTime(v.FirstSeenAt)), sc(response.CSVTime(v.LastSeenAt)),
		}); err != nil {
			return nil, fmt.Errorf("write CSV row %d: %w", i+1, err)
		}
	}
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

func sanitizeFilename(s string) string {
	result := make([]byte, 0, len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			result = append(result, string(r)...)
		} else if r == ' ' || r == '@' {
			result = append(result, '_')
		} else if len(result) == 0 || result[len(result)-1] != '_' {
			result = append(result, '_')
		}
	}
	s2 := strings.Trim(string(result), "_")
	if s2 == "" || s2 == "." || s2 == ".." || strings.HasPrefix(s2, ".") {
		return "_"
	}
	return s2
}
