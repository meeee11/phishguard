package notification

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/service/events"
	notificationservice "fishtool/internal/service/notification"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type Handler struct {
	store  store.Store
	broker *events.Broker
}

func New(st store.Store, broker *events.Broker) *Handler { return &Handler{store: st, broker: broker} }

func (h *Handler) HandleList(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	var types []string
	for _, part := range strings.Split(q.Get("types"), ",") {
		if part = strings.TrimSpace(part); part != "" {
			types = append(types, part)
		}
	}
	items, total, err := h.store.ListNotifications(r.Context(), page, pageSize, q.Get("unread") == "1", types)
	crud.WriteListResponse(w, r, items, total, page, pageSize, err, "notification.query_failed")
}

func (h *Handler) HandleStats(w http.ResponseWriter, r *http.Request) {
	if stats, err := h.store.CountNotificationStats(r.Context()); err != nil {
		crud.Internal(w, r, "stats failed", err)
	} else {
		response.WriteJSON(w, http.StatusOK, stats)
	}
}

func (h *Handler) HandleSimulate(w http.ResponseWriter, r *http.Request) {
	n, err := h.store.CreateNotification(r.Context(), store.Notification{
		Level: "info", Type: "test", Title: i18n.T(r.Context(), "notification.simulate_title"),
		Body: i18n.RenderCtx(r.Context(), msg.M("notification.simulate_body", map[string]any{"time": time.Now().Format("15:04:05")})),
	})
	if err != nil {
		crud.Internal(w, r, "simulate failed", err)
		return
	}
	if h.broker != nil {
		h.broker.Publish(events.Event{Topic: notificationservice.TopicNotifications, Type: "notification.new"})
	}
	response.WriteJSON(w, http.StatusCreated, n)
}

func (h *Handler) HandleUnreadCount(w http.ResponseWriter, r *http.Request) {
	if count, err := h.store.CountUnreadNotifications(r.Context()); err != nil {
		crud.Internal(w, r, "unread count failed", err)
	} else {
		response.WriteJSON(w, http.StatusOK, dto.UnreadCountResponse{Count: count})
	}
}

func (h *Handler) mutateOne(w http.ResponseWriter, r *http.Request, fn func(context.Context, string) error, errMsg string) {
	if err := fn(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			response.WriteAppError(w, r, apperr.NewNotFoundKey(msg.M("notification.not_found", nil)).WithCause(err))
		} else {
			crud.Internal(w, r, errMsg, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) MarkRead(w http.ResponseWriter, r *http.Request) {
	h.mutateOne(w, r, h.store.MarkNotificationRead, "mark read failed")
}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	h.mutateOne(w, r, h.store.DeleteNotification, "delete failed")
}

func (h *Handler) HandleReadAll(w http.ResponseWriter, r *http.Request) {
	if err := h.store.MarkAllNotificationsRead(r.Context()); err != nil {
		crud.Internal(w, r, "read all failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) HandleClearRead(w http.ResponseWriter, r *http.Request) {
	if deleted, err := h.store.DeleteReadNotifications(r.Context()); err != nil {
		crud.Internal(w, r, "clear read failed", err)
	} else {
		response.WriteJSON(w, http.StatusOK, dto.DeletedCountResponse{Deleted: deleted})
	}
}

func (h *Handler) BatchAction(w http.ResponseWriter, r *http.Request) {
	req, ok := crud.DecodeJSON[dto.BatchActionRequest](w, r)
	if !ok {
		return
	}
	action, op := strings.ToLower(strings.TrimSpace(req.Action)), h.store.DeleteNotification
	if action == "read" {
		op = h.store.MarkNotificationRead
	} else if action != "delete" {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("batch.invalid_action", nil)))
		return
	}
	ids := shared.NormalizeBatchIDs(req.IDs, shared.MaxBatchSize)
	if len(ids) == 0 {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("batch.ids_required", nil)))
		return
	}
	notFoundRule := crud.ErrRule{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "notification.not_found"}
	res := dto.BatchResultResponse{Succeeded: []string{}, Failed: []dto.BatchItemError{}}
	for _, id := range ids {
		if err := op(r.Context(), id); err != nil {
			res.Failed = append(res.Failed, dto.BatchItemError{ID: id, Error: crud.BatchItemErrorMessage(r.Context(), err, notFoundRule)})
		} else {
			res.Succeeded = append(res.Succeeded, id)
		}
	}
	response.WriteJSON(w, http.StatusOK, res)
}
