package campaign

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"fishtool/internal/api/response"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
)

func (h *Handler) WarRoom(w http.ResponseWriter, r *http.Request) {
	cid := r.PathValue("id")
	data, err := h.warRoomCache.GetOrCompute(cid+"\x00"+string(i18n.Lang(r.Context())), cid, func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		defer cancel()
		resp, err := h.svc.BuildWarRoom(ctx, cid)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(resp)
		if err != nil {
			return nil, apperr.NewInternal("encode war room failed", err)
		}
		return encoded, nil
	})
	if !fail(w, r, err) {
		response.WriteRawJSON(w, http.StatusOK, data)
	}
}
