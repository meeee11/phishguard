package campaign

import (
	"context"
	"net/http"

	"phishguard/pkg/i18n"
)

func (h *Handler) WarRoom(w http.ResponseWriter, r *http.Request) {
	cid := r.PathValue("id")
	h.warRoomCache.ServeJSON(w, r, cid+"\x00"+string(i18n.Lang(r.Context())), cid, "encode war room failed", func(ctx context.Context) (any, error) {
		return h.svc.BuildWarRoom(ctx, cid)
	})
}
