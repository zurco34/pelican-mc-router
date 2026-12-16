package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/notifications"
)

type notificationManager interface {
	Snapshot(context.Context) (notifications.Snapshot, error)
	Configure(context.Context, string, notifications.Change) (notifications.Channel, error)
	TestDelivery(context.Context, string) error
}

func (s *Server) WithNotifications(manager notificationManager) *Server {
	s.notifications = manager
	return s
}

func (s *Server) readNotifications(w http.ResponseWriter, r *http.Request) {
	if s.notifications == nil {
		writeJSONError(w, 503, "notifications unavailable")
		return
	}
	result, err := s.notifications.Snapshot(r.Context())
	if err != nil {
		writeJSONError(w, 503, "notifications unavailable")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) changeNotification(test bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(dashboardCSRFHeader) != "1" {
			writeJSONError(w, 403, "notification access denied")
			return
		}
		action := actioncontrol.ActionNotificationWrite
		if test {
			action = actioncontrol.ActionNotificationTest
		}
		if !s.allowAction(w, r, action) {
			return
		}
		if s.notifications == nil {
			writeJSONError(w, 503, "notifications unavailable")
			return
		}
		id := chi.URLParam(r, "channel")
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if test {
			if r.ContentLength != 0 {
				writeJSONError(w, 400, "test uses the saved destination")
				return
			}
			if err := s.notifications.TestDelivery(ctx, id); err != nil {
				notificationError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var change notifications.Change
		if !decodeJSON(w, r, &change) {
			return
		}
		if change.Endpoint != "" && !allowCredentialOrigin(w, r) {
			return
		}
		saved, err := s.notifications.Configure(ctx, id, change)
		if err != nil {
			notificationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, saved)
	}
}

func notificationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, notifications.ErrInvalid):
		writeJSONError(w, 400, "invalid notification settings")
	case errors.Is(err, notifications.ErrConflict):
		writeJSONError(w, 409, "notification settings changed. Reload and retry.")
	case errors.Is(err, notifications.ErrUnavailable):
		writeJSONError(w, 503, "Notification destination is unavailable. Check the encryption keyring, network policy and provider access.")
	default:
		writeJSONError(w, 503, "notification action unavailable")
	}
}
