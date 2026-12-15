package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/actionhistory"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
)

type discoveryManager interface {
	DiscoveryReport() discovery.Report
	DiscoverySettings(context.Context) (discovery.Settings, error)
	ConfigureDiscovery(context.Context, discovery.Settings) (discovery.Settings, error)
}

func (s *Server) WithDiscovery(manager discoveryManager) *Server {
	s.discoveryManager = manager
	return s
}

func (s *Server) readDiscovery(w http.ResponseWriter, r *http.Request) {
	if s.discoveryManager == nil {
		writeJSONError(w, 503, "discovery unavailable")
		return
	}
	cfg, err := s.discoveryManager.DiscoverySettings(r.Context())
	if err != nil {
		writeJSONError(w, 503, "discovery settings unavailable")
		return
	}
	writeJSON(w, 200, struct {
		Report   discovery.Report   `json:"report"`
		Settings discovery.Settings `json:"settings"`
	}{s.discoveryManager.DiscoveryReport(), cfg})
}

func (s *Server) configureDiscovery(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(dashboardCSRFHeader) != "1" {
		s.recordAction(r.Context(), actionhistory.ActionRoutePolicy, actionhistory.OutcomeDenied)
		writeJSONError(w, 403, "discovery access denied")
		return
	}
	if !s.allowAction(w, r, actioncontrol.ActionServerChange) {
		return
	}
	if s.discoveryManager == nil {
		writeJSONError(w, 503, "discovery unavailable")
		return
	}
	var cfg discovery.Settings
	if !decodeJSON(w, r, &cfg) {
		return
	}
	if err := discovery.ValidateConfiguration(cfg.Configuration); err != nil {
		writeJSONError(w, 400, "invalid discovery rules")
		return
	}
	saved, err := s.discoveryManager.ConfigureDiscovery(r.Context(), cfg)
	if err != nil {
		s.recordAction(r.Context(), actionhistory.ActionRoutePolicy, actionhistory.OutcomeFailure)
		if errors.Is(err, discovery.ErrConfigurationConflict) {
			writeJSONError(w, 409, "discovery rules changed. Reload and retry.")
			return
		}
		writeJSONError(w, 503, "could not save discovery rules")
		return
	}
	s.recordAction(r.Context(), actionhistory.ActionRoutePolicy, actionhistory.OutcomeSuccess)
	writeJSON(w, 200, saved)
}
