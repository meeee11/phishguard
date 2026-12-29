package drop

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/msg"
)

type Handler struct {
	store store.Store
	audit shared.AuditFn
}

func New(st store.Store) *Handler            { return &Handler{store: st} }
func (h *Handler) SetAudit(a shared.AuditFn) { h.audit = a }

var kinds = []string{
	store.DropEmailBlocked, store.DropDuplicateSubmit, store.DropScanner, store.DropInvalidToken,
	store.DropWrongPageType, store.DropTriggerRejected, store.DropStalePage,
}

func parseFilter(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	q := r.URL.Query()
	cid, kind := strings.TrimSpace(q.Get("campaign_id")), strings.TrimSpace(q.Get("kind"))
	if kind != "" && !slices.Contains(kinds, kind) {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M(contract.DropUnknownKind, msg.Params{"kind": kind})))
		return "", "", false
	}
	return cid, kind, true
}

func (h *Handler) ListDropEvents(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	cid, kind, ok := parseFilter(w, r)
	if !ok {
		return
	}
	rows, total, err := h.store.ListDropEvents(r.Context(), cid, kind, page, pageSize)
	if err != nil {
		crud.Internal(w, r, "query failed", err)
		return
	}
	if rows == nil {
		rows = []store.DropEvent{}
	}
	counts, err := h.store.CountDropEventsByKind(r.Context(), cid)
	if err != nil {
		crud.Internal(w, r, "query failed", err)
		return
	}
	all := make(map[string]int, len(kinds))
	for _, k := range kinds {
		all[k] = counts[k]
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": rows, "total": total, "page": page, "page_size": pageSize, "counts": all})
}

func (h *Handler) ExportDropEvents(w http.ResponseWriter, r *http.Request) {
	cid, kind, ok := parseFilter(w, r)
	if !ok {
		return
	}
	crud.ExportPagedCSV(w, r, h.store, fmt.Sprintf("drop_events_%s.csv", util.Now().Format("20060102_150405")),
		[]string{"created_at", "kind", "stored", "channel", "campaign_name", "email", "detail"},
		"",
		func(snapCtx context.Context, page int) ([]store.DropEvent, int, error) {
			return h.store.ListDropEvents(snapCtx, cid, kind, page, shared.ExportPageSize)
		},
		func(_ context.Context, batch []store.DropEvent, write func(...string)) int {
			for _, row := range batch {
				write(response.CSVTime(row.CreatedAt), row.Kind, strconv.FormatBool(row.Stored), row.Channel, row.CampaignName, row.Email, row.Detail)
			}
			return len(batch)
		},
		func(exported int) {
			crud.Audit(h.audit, r, "drop_events_exported", "drop_event", cid, fmt.Sprintf(`{"count":%d,"kind":%q}`, exported, kind))
		})
}
