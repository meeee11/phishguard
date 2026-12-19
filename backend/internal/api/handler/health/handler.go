package health

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/response"
	"fishtool/internal/domain/operations"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/logutil"
	campaignservice "fishtool/internal/service/campaign"
	"fishtool/internal/store"
	"fishtool/internal/systemstats"
	"fishtool/internal/version"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type RunningProbe func(id string) (bool, error)
type storageUsage struct{ dataBytes, attachmentBytes, screenshotBytes int64 }

const cacheTTL = 30 * time.Second

type Handler struct {
	store                           store.Store
	schedulerStats                  func() campaignservice.SchedulerStats
	certSummary                     func() ([]domainsite.CertStatus, int, bool)
	startedAt                       time.Time
	mu                              sync.RWMutex
	dataDir, attachmentDir, shotDir string
	siteProbe, listenerProbe        RunningProbe
	siteCountFn, listenerCountFn    func() int
	extraMetricsFn                  func() string
	storageCacheMu, certCacheMu     sync.Mutex
	storageCache                    struct {
		key     string
		usage   storageUsage
		expires time.Time
	}
	certCache struct {
		statuses []domainsite.CertStatus
		minDays  int
		present  bool
		expires  time.Time
	}
}

func New(st store.Store, statsFn func() campaignservice.SchedulerStats, dataDir string) *Handler {
	h := &Handler{store: st, schedulerStats: statsFn, startedAt: time.Now()}
	if strings.TrimSpace(dataDir) != "" {
		h.dataDir, h.attachmentDir, h.shotDir = dataDir, filepath.Join(dataDir, "attachments"), filepath.Join(dataDir, "evidence")
	}
	return h
}
func (h *Handler) locked(fn func()) {
	if h != nil {
		h.mu.Lock()
		fn()
		h.mu.Unlock()
	}
}
func (h *Handler) setDir(dst *string, dir string) {
	if strings.TrimSpace(dir) != "" {
		h.locked(func() { *dst = dir })
	}
}
func (h *Handler) SetCertSummary(fn func() ([]domainsite.CertStatus, int, bool)) {
	if h != nil {
		h.certSummary = fn
	}
}
func (h *Handler) SetRuntimeCounters(s, l func() int) {
	h.locked(func() { h.siteCountFn, h.listenerCountFn = s, l })
}
func (h *Handler) SetExtraMetrics(fn func() string) { h.locked(func() { h.extraMetricsFn = fn }) }
func (h *Handler) SetRuntimeProbes(s, l RunningProbe) {
	h.locked(func() { h.siteProbe, h.listenerProbe = s, l })
}
func (h *Handler) SetAttachmentDir(dir string) { h.setDir(&h.attachmentDir, dir) }
func (h *Handler) SetScreenshotDir(dir string) { h.setDir(&h.shotDir, dir) }
func (h *Handler) SetDataDir(dir string) {
	if strings.TrimSpace(dir) != "" {
		h.locked(func() {
			prev := h.dataDir
			h.dataDir = dir
			for _, p := range []struct {
				dst *string
				sub string
			}{{&h.attachmentDir, "attachments"}, {&h.shotDir, "evidence"}} {
				if *p.dst == "" || *p.dst == filepath.Join(prev, p.sub) {
					*p.dst = filepath.Join(dir, p.sub)
				}
			}
		})
	}
}
func (h *Handler) Healthz(w http.ResponseWriter, _ *http.Request) {
	response.WriteJSON(w, http.StatusOK, dto.StatusResponse{Status: "ok"})
}
func (h *Handler) Detail(w http.ResponseWriter, r *http.Request) {
	status, checks := "ok", map[string]string{"database": "ok"}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.store.Ping(ctx); err != nil {
		logutil.Errorf("healthz: database ping: %v", err)
		status, checks["database"] = "degraded", i18n.T(r.Context(), "health.db_error")
	}
	if h.schedulerStats != nil {
		if s := h.schedulerStats(); s.Running {
			checks["scheduler"] = fmt.Sprintf("ok (jobs:%d sent:%d failed:%d)", s.JobsProcessed, s.EmailsSent, s.EmailsFailed)
		} else {
			status, checks["scheduler"] = "degraded", "stopped"
		}
	}
	if running, total, err := h.runningCount(r.Context(), true); err != nil {
		status, checks["sites"] = "degraded", "unavailable"
	} else {
		checks["sites"] = fmt.Sprintf("ok (%d running, %d total)", running, total)
	}
	if _, minDays, present := h.cachedCertSummary(); present {
		switch {
		case minDays < 0:
			checks["certificates"] = "ok (no issued certificates yet)"
		case minDays <= 0:
			status, checks["certificates"] = "degraded", fmt.Sprintf("expired (%d days overdue)", -minDays)
		case minDays <= 14:
			checks["certificates"] = fmt.Sprintf("expiring soon (min %d days)", minDays)
		default:
			checks["certificates"] = fmt.Sprintf("ok (min %d days)", minDays)
		}
	}
	if counts, err := h.store.CountCampaignsByStatus(r.Context()); err != nil {
		logutil.Errorf("healthz: campaigns count: %v", err)
		status, checks["campaigns"] = "degraded", i18n.T(r.Context(), "health.campaigns_error")
	} else {
		total := 0
		for _, n := range counts {
			total += n
		}
		checks["campaigns"] = fmt.Sprintf("ok (%d total)", total)
	}
	response.WriteJSON(w, map[bool]int{true: http.StatusOK, false: http.StatusServiceUnavailable}[status == "ok"], map[string]any{"status": status, "checks": checks})
}
func fmtUTC(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
func (h *Handler) Operations(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		response.WriteAppError(w, r, apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
		return
	}
	now, bi, status, dbStatus, storageStatus := time.Now(), version.Get(), "ok", "unavailable", "ok"
	var allocBytes int64
	var entities operations.EntityCounts
	sched := map[string]any{"running": false, "jobs_processed": int64(0), "emails_sent": int64(0), "emails_failed": int64(0), "pending_targets": 0, "pending_jobs": 0, "running_jobs": 0, "failed_jobs": 0}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if h.store.Ping(ctx) == nil {
		if stats, err := h.store.GetOperationalStats(ctx); err == nil {
			dbStatus, allocBytes, entities = "ok", stats.DatabaseAllocatedBytes, stats.Entities
			q := stats.Queue
			sched["pending_targets"], sched["pending_jobs"], sched["running_jobs"], sched["failed_jobs"] = q.PendingTargets, q.PendingJobs, q.RunningJobs, q.FailedJobs
			if q.LastFailureAt.Valid() {
				lf := q.LastFailureAt
				sched["last_failure_at"] = &lf
			}
		}
	}
	if dbStatus != "ok" {
		status = "degraded"
	}
	put := func(m map[string]any, k, v string) {
		if v != "" {
			m[k] = v
		}
	}
	if h.schedulerStats != nil {
		s := h.schedulerStats()
		sched["running"], sched["jobs_processed"], sched["emails_sent"], sched["emails_failed"] = s.Running, s.JobsProcessed, s.EmailsSent, s.EmailsFailed
		put(sched, "started_at", fmtUTC(s.StartedAt))
		put(sched, "last_run_at", fmtUTC(s.LastRunAt))
		put(sched, "last_run_error", s.LastRunError)
		if !s.Running || (!s.StartedAt.IsZero() && s.LastRunAt.IsZero() && time.Since(s.StartedAt) > time.Minute) {
			status = "degraded"
		}
	}
	for i, dst := range []*int{&entities.RunningSites, &entities.RunningListeners} {
		if n, _, err := h.runningCount(ctx, i == 0); err == nil {
			*dst = n
		} else {
			*dst, status = 0, "degraded"
		}
	}
	h.mu.RLock()
	dataDir, attachDir, shotDir := h.dataDir, h.attachmentDir, h.shotDir
	h.mu.RUnlock()
	usage, usageErr := h.cachedStorageUsage(ctx, dataDir, attachDir, shotDir)
	disk, diskErr := systemstats.DiskSpaceForPath(dataDir)
	if usageErr != nil || diskErr != nil {
		status, storageStatus = "degraded", "unavailable"
	}
	app := map[string]any{
		"version": bi.Version, "go_version": bi.GoVersion, "os": bi.OS, "architecture": bi.Arch,
		"started_at": fmtUTC(h.startedAt), "uptime_seconds": max(int64(0), int64(now.Sub(h.startedAt)/time.Second)),
	}
	put(app, "commit", bi.ShortCommit)
	put(app, "build_time", bi.BuildTime)
	if bi.Dirty {
		app["dirty"] = true
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"status": status, "refreshed_at": fmtUTC(now), "application": app,
		"database": map[string]any{"status": dbStatus, "allocated_bytes": allocBytes},
		"storage": map[string]any{
			"status": storageStatus, "data_usage_bytes": usage.dataBytes, "attachment_bytes": usage.attachmentBytes,
			"screenshot_bytes": usage.screenshotBytes, "disk_total_bytes": disk.TotalBytes, "disk_free_bytes": disk.FreeBytes, "disk_available_bytes": disk.AvailableBytes,
		},
		"entities": entities, "scheduler": sched,
	})
}
func (h *Handler) cachedCertSummary() ([]domainsite.CertStatus, int, bool) {
	if h.certSummary == nil {
		return nil, 0, false
	}
	h.certCacheMu.Lock()
	defer h.certCacheMu.Unlock()
	if time.Now().Before(h.certCache.expires) {
		return h.certCache.statuses, h.certCache.minDays, h.certCache.present
	}
	st, md, ok := h.certSummary()
	h.certCache.statuses, h.certCache.minDays, h.certCache.present, h.certCache.expires = st, md, ok, time.Now().Add(cacheTTL)
	return st, md, ok
}
func (h *Handler) cachedStorageUsage(ctx context.Context, dataDir, attachDir, shotDir string) (storageUsage, error) {
	key := dataDir + "|" + attachDir + "|" + shotDir
	h.storageCacheMu.Lock()
	if h.storageCache.key == key && time.Now().Before(h.storageCache.expires) {
		u := h.storageCache.usage
		h.storageCacheMu.Unlock()
		return u, nil
	}
	h.storageCacheMu.Unlock()
	usage, err := collectStorageUsage(ctx, dataDir, attachDir, shotDir)
	if err == nil {
		h.storageCacheMu.Lock()
		h.storageCache.key, h.storageCache.usage, h.storageCache.expires = key, usage, time.Now().Add(cacheTTL)
		h.storageCacheMu.Unlock()
	}
	return usage, err
}
func (h *Handler) runningCount(ctx context.Context, sites bool) (int, int, error) {
	h.mu.RLock()
	cf, probe := h.listenerCountFn, h.listenerProbe
	if sites {
		cf, probe = h.siteCountFn, h.siteProbe
	}
	h.mu.RUnlock()
	if cf != nil {
		stats, err := h.store.GetOperationalStats(ctx)
		if err != nil {
			return 0, 0, err
		}
		if sites {
			return cf(), stats.Entities.SiteServices, nil
		}
		return cf(), stats.Entities.BeaconListeners, nil
	}
	if probe == nil {
		return 0, 0, fmt.Errorf("runtime probe is not configured")
	}
	var ids []string
	var total int
	var err error
	if sites {
		var rows []store.SiteService
		rows, total, err = h.store.ListSiteServices(ctx, "", 0, 0)
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
	} else {
		var rows []store.BeaconListener
		rows, total, err = h.store.ListListeners(ctx, "", 0, 0)
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
	}
	if err != nil {
		return 0, 0, err
	}
	running := 0
	for _, id := range ids {
		if active, perr := probe(id); perr != nil {
			return 0, total, perr
		} else if active {
			running++
		}
	}
	return running, total, nil
}
func collectStorageUsage(ctx context.Context, dataDir, attachDir, shotDir string) (storageUsage, error) {
	var usage storageUsage
	roots := [3]string{dataDir, attachDir, shotDir}
	for i, d := range roots {
		abs, err := filepath.Abs(d)
		if err != nil {
			return usage, err
		}
		roots[i] = abs
	}
	within := func(root, cand string) bool {
		rel, err := filepath.Rel(root, cand)
		return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
	}
	walk := func(root string, visit func(string, int64)) error {
		return filepath.WalkDir(root, func(path string, e os.DirEntry, werr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if werr != nil {
				if os.IsNotExist(werr) && path == root {
					return nil
				}
				return werr
			}
			if e.Type().IsRegular() {
				info, err := e.Info()
				if err != nil {
					return err
				}
				visit(path, info.Size())
			}
			return nil
		})
	}
	dataRoot, attachRoot, shotRoot := roots[0], roots[1], roots[2]
	attachIn, shotIn := within(dataRoot, attachRoot), within(dataRoot, shotRoot)
	if err := walk(dataRoot, func(path string, size int64) {
		usage.dataBytes += size
		if attachIn && within(attachRoot, path) {
			usage.attachmentBytes += size
		}
		if shotIn && within(shotRoot, path) {
			usage.screenshotBytes += size
		}
	}); err != nil {
		return usage, err
	}
	same := filepath.Clean(attachRoot) == filepath.Clean(shotRoot) || (runtime.GOOS == "windows" && strings.EqualFold(filepath.Clean(attachRoot), filepath.Clean(shotRoot)))
	if !attachIn && !shotIn && same {
		return usage, walk(attachRoot, func(_ string, size int64) { usage.attachmentBytes += size; usage.screenshotBytes += size })
	}
	for _, sub := range [2]struct {
		skip bool
		root string
		dst  *int64
	}{{attachIn, attachRoot, &usage.attachmentBytes}, {shotIn, shotRoot, &usage.screenshotBytes}} {
		if !sub.skip {
			if err := walk(sub.root, func(_ string, size int64) { *sub.dst += size }); err != nil {
				return usage, err
			}
		}
	}
	return usage, nil
}
func (h *Handler) Metrics(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		response.WriteAppError(w, r, apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
		return
	}
	var b strings.Builder
	type mv struct {
		k, n string
		v    any
	}
	emit := func(ms ...mv) {
		for _, m := range ms {
			fmt.Fprintf(&b, "# TYPE %s %s\n%s %v\n", m.n, m.k, m.n, m.v)
		}
	}
	if counts, err := h.store.CountCampaignsByStatus(r.Context()); err == nil {
		b.WriteString("# TYPE fishtool_campaigns_total gauge\n")
		for _, s := range slices.Sorted(maps.Keys(counts)) {
			fmt.Fprintf(&b, "fishtool_campaigns_total{status=%q} %d\n", s, counts[s])
		}
	}
	if h.schedulerStats != nil {
		s, run := h.schedulerStats(), 0
		if s.Running {
			run = 1
		}
		emit(mv{"gauge", "fishtool_scheduler_running", run}, mv{"counter", "fishtool_scheduler_jobs_processed_total", s.JobsProcessed},
			mv{"counter", "fishtool_scheduler_emails_sent_total", s.EmailsSent}, mv{"counter", "fishtool_scheduler_emails_failed_total", s.EmailsFailed})
	}
	if stats, err := h.store.GetOperationalStats(r.Context()); err == nil {
		runningSites := stats.Entities.RunningSites
		if live, _, err := h.runningCount(r.Context(), true); err == nil {
			runningSites = live
		}
		emit(mv{"gauge", "fishtool_sites_running", runningSites}, mv{"gauge", "fishtool_sites_total", stats.Entities.SiteServices},
			mv{"gauge", "fishtool_smtp_accounts_active", stats.Entities.ActiveSMTP}, mv{"gauge", "fishtool_queue_pending_targets", stats.Queue.PendingTargets},
			mv{"gauge", "fishtool_queue_pending_jobs", stats.Queue.PendingJobs}, mv{"gauge", "fishtool_queue_failed_jobs", stats.Queue.FailedJobs})
	}
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/heap/unused:bytes"}, {Name: "/memory/classes/total:bytes"}, {Name: "/gc/cycles/total:gc-cycles"}}
	metrics.Read(samples)
	var v [4]uint64
	for i, s := range samples {
		if s.Value.Kind() == metrics.KindUint64 {
			v[i] = s.Value.Uint64()
		}
	}
	emit(mv{"gauge", "fishtool_go_heap_inuse_bytes", v[0] + v[1]}, mv{"gauge", "fishtool_go_heap_alloc_bytes", v[0]},
		mv{"gauge", "fishtool_go_sys_bytes", v[2]}, mv{"gauge", "fishtool_go_goroutines", runtime.NumGoroutine()}, mv{"counter", "fishtool_go_gc_cycles_total", v[3]})
	h.mu.RLock()
	extraFn := h.extraMetricsFn
	h.mu.RUnlock()
	if extraFn != nil {
		b.WriteString(extraFn())
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
