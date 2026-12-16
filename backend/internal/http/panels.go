package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
)

type panelManager interface {
	Panels(context.Context) ([]panels.View, error)
	ChangePanel(context.Context, panels.Change, bool, bool) (panels.View, error)
}

func (s *Server) WithPanels(manager panelManager) *Server { s.panels = manager; return s }

func (s *Server) readPanels(w http.ResponseWriter, r *http.Request) {
	if s.panels == nil {
		writeJSONError(w, 503, "Pelican Panels unavailable")
		return
	}
	data, err := s.panels.Panels(r.Context())
	if err != nil {
		writeJSONError(w, 503, "Pelican Panels unavailable")
		return
	}
	writeJSON(w, 200, data)
}

func (s *Server) changePanel(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(dashboardCSRFHeader) != "1" {
			writeJSONError(w, 403, "Pelican panel access denied")
			return
		}
		limit := actioncontrol.ActionPanelWrite
		if action == "test" {
			limit = actioncontrol.ActionPanelTest
		}
		if !s.allowAction(w, r, limit) {
			return
		}
		if s.panels == nil {
			writeJSONError(w, 503, "Pelican Panels unavailable")
			return
		}
		var payload panels.Change
		if action == "remove" {
			var input struct {
				Revision int64 `json:"revision"`
			}
			if !decodeJSON(w, r, &input) {
				return
			}
			payload.ID, payload.Revision = chi.URLParam(r, "id"), input.Revision
		} else if !decodeJSON(w, r, &payload) {
			return
		}
		if payload.APIKey != "" && !allowCredentialOrigin(w, r) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		defer cancel()
		result, err := s.panels.ChangePanel(ctx, payload, action == "test", action == "remove")
		switch {
		case err == nil && action == "remove":
			w.WriteHeader(http.StatusNoContent)
		case err == nil:
			writeJSON(w, 200, result)
		case errors.Is(err, management.ErrPanelAuthentication), errors.Is(err, management.ErrPanelPermissions):
			writeJSONError(w, 400, "Check the panel URL, Application API key and permissions for nodes, eggs, servers and allocations.")
		case errors.Is(err, management.ErrPanelPolicy), errors.Is(err, credentials.ErrUnavailable):
			writeJSONError(w, 400, "Check the deployment panel network policy and the mounted encryption key.")
		case errors.Is(err, management.ErrInvalid):
			writeJSONError(w, 400, "Check the panel name, unique URL, base domain and discovery rules.")
		case errors.Is(err, panels.ErrNotFound):
			writeJSONError(w, 404, "Panel not found.")
		case errors.Is(err, panels.ErrInUse):
			writeJSONError(w, 409, "Unlink manual registrations from this panel before removing it.")
		case errors.Is(err, router.ErrInvalidRoutePlan), errors.Is(err, router.ErrUnownedRoute):
			writeJSONError(w, 409, "The proposed routes conflict. Check for duplicate names and existing backend ownership.")
		case errors.Is(err, panels.ErrConflict):
			writeJSONError(w, 409, "Reload panel settings. Use a unique URL and disable a panel before removing it.")
		case errors.Is(err, discovery.ErrServerUnresolved):
			writeJSONError(w, 409, "Panel discovery is incomplete. Check connectivity, allocations and deployment destination policy.")
		case errors.Is(err, runtime.ErrRecoveryRequired):
			writeJSONError(w, 503, "Recover routing from Overview before applying another change.")
		default:
			writeJSONError(w, 503, "Pelican panel operation unavailable. Review panel and routing health.")
		}
	}
}
