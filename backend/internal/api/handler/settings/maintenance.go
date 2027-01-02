package settings

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/logutil"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/msg"
	"time"
)

func (h *Handler) serveMaintenance(w http.ResponseWriter, r *http.Request, ready bool, fn func()) {
	crud.Serve(w, r, func() {
		if !ready {
			crud.Fail(apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		fn()
	})
}

func (h *Handler) HandleRetentionRun(w http.ResponseWriter, r *http.Request) {
	h.serveMaintenance(w, r, h.runRetention != nil, func() {
		res := h.runRetention(r.Context())
		h.auditJSON(r, "retention_executed", "system_setting", "retention_policy", res)
		response.WriteJSON(w, http.StatusOK, res)
	})
}

func (h *Handler) HandleDBBackup(w http.ResponseWriter, r *http.Request) {
	h.serveMaintenance(w, r, h.store != nil, func() {
		release, ok := shared.BeginExport(w, r)
		if !ok {
			return
		}
		defer release()
		stageBase := ""
		if h.dataDir != "" {
			stageBase = filepath.Join(h.dataDir, "backups")
			crud.CheckInt(os.MkdirAll(stageBase, 0o700), "prepare backup directory")
		}
		tmpDir := crud.Must(os.MkdirTemp(stageBase, "phishguard-backup-*"))
		defer os.RemoveAll(tmpDir)
		tmpPath := filepath.Join(tmpDir, "snapshot.db")
		crud.CheckInt(h.store.BackupTo(r.Context(), tmpPath), "backup database")
		f := crud.Must(os.Open(tmpPath))
		defer f.Close()
		stat := crud.Must(f.Stat())
		filename := fmt.Sprintf("phishguard-backup-%s.db", util.Now().Format("20060102-150405"))
		response.WriteDownloadHeaders(w, "application/octet-stream", filename, stat.Size())
		w.WriteHeader(http.StatusOK)
		written, copyErr := io.Copy(w, f)
		if copyErr != nil {
			logutil.Errorf("stream db backup %s failed after %d/%d bytes: %v", filename, written, stat.Size(), copyErr)
		}
		crud.Audit(h.audit, r, "db_backup_downloaded", "database", "sqlite", fmt.Sprintf(`{"filename":%q,"bytes":%d,"bytes_sent":%d,"complete":%v}`, filename, stat.Size(), written, copyErr == nil && written == stat.Size()))
	})
}

func (h *Handler) HandleDBVacuum(w http.ResponseWriter, r *http.Request) {
	h.serveMaintenance(w, r, h.store != nil, func() {
		bAlloc, bFree, err := h.store.DBPageStats(r.Context())
		crud.CheckInt(err, "read db stats before vacuum")
		crud.CheckInt(h.store.Vacuum(r.Context()), "vacuum database")
		aAlloc, aFree, err := h.store.DBPageStats(r.Context())
		crud.CheckInt(err, "read db stats after vacuum")
		res := dto.DBVacuumResponse{
			AllocatedBytesBefore: bAlloc, AllocatedBytesAfter: aAlloc,
			FreeBytesBefore: bFree, FreeBytesAfter: aFree, ReclaimedBytes: max(int64(0), bAlloc-aAlloc),
		}
		h.auditJSON(r, "db_vacuumed", "database", "sqlite", res)
		response.WriteJSON(w, http.StatusOK, res)
	})
}
