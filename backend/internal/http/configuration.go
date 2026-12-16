package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/actionhistory"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/router"
	appRuntime "github.com/zurco34/pelican-mc-router/internal/runtime"
)

type configurationManager interface {
	Snapshot(context.Context) (management.Snapshot, error)
	Change(context.Context, management.Change, bool, bool) (appRuntime.ConfigurationResult, error)
	TestPanel(context.Context, management.Change) error
	History(context.Context) ([]management.Event, error)
}
type DeploymentInfo struct {
	BrowserCredentials    bool
	OIDCConfigured        bool
	Backend               string `json:"backend"`
	ManualCIDRs           string `json:"manual_cidrs"`
	ManualDNSSuffixes     string `json:"manual_dns_suffixes"`
	MonitoringCIDRs       string `json:"monitoring_cidrs"`
	MonitoringDNSSuffixes string `json:"monitoring_dns_suffixes"`
	PanelCIDRs            string `json:"panel_cidrs"`
	PanelDNSSuffixes      string `json:"panel_dns_suffixes"`
}

func (s *Server) WithConfiguration(manager configurationManager, backend router.RouteObserver, deployment DeploymentInfo) *Server {
	s.configuration = manager
	s.backendObserver = backend
	s.deployment = deployment
	return s
}
func (s *Server) readConfiguration(w http.ResponseWriter, r *http.Request) {
	if s.configuration == nil {
		writeJSONError(w, 503, "configuration unavailable")
		return
	}
	snapshot, err := s.configuration.Snapshot(r.Context())
	if err != nil {
		writeJSONError(w, 503, "configuration unavailable")
		return
	}
	writeJSON(w, 200, snapshot)
}
func (s *Server) exportConfiguration(w http.ResponseWriter, r *http.Request) {
	if s.configuration == nil {
		writeJSONError(w, 503, "configuration unavailable")
		return
	}
	snapshot, err := s.configuration.Snapshot(r.Context())
	if err != nil {
		writeJSONError(w, 503, "configuration unavailable")
		return
	}
	raw, err := json.MarshalIndent(snapshot.Configuration, "", "  ")
	if err != nil || len(raw) > 3<<20 {
		writeJSONError(w, 503, "configuration exceeds export limit")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="pelican-mc-router-configuration.json"`)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(raw)
}
func (s *Server) configurationHistory(w http.ResponseWriter, r *http.Request) {
	if s.configuration == nil {
		writeJSONError(w, 503, "configuration history unavailable")
		return
	}
	events, err := s.configuration.History(r.Context())
	if err != nil {
		writeJSONError(w, 503, "configuration history unavailable")
		return
	}
	writeJSON(w, 200, struct {
		Events []management.Event `json:"events"`
	}{events})
}
func (s *Server) configurationMutation(w http.ResponseWriter, r *http.Request, preview bool) bool {
	if r.Header.Get(dashboardCSRFHeader) != "1" {
		writeJSONError(w, 403, "configuration access denied")
		return false
	}
	action := actioncontrol.ActionSettings
	if preview {
		action = actioncontrol.ActionConfigurationPreview
	}
	if !s.allowAction(w, r, action) {
		return false
	}
	return true
}
func decodeConfiguration(w http.ResponseWriter, r *http.Request) (management.Change, bool) {
	var change management.Change
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&change); err != nil {
		writeJSONError(w, 400, "invalid configuration document")
		return change, false
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSONError(w, 400, "invalid configuration document")
		return change, false
	}
	if change.PelicanAPIKey != "" && !allowCredentialOrigin(w, r) {
		return change, false
	}
	return change, true
}
func (s *Server) changeConfiguration(preview, bootstrap bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.configurationMutation(w, r, preview) {
			return
		}
		if s.configuration == nil {
			writeJSONError(w, 503, "configuration unavailable")
			return
		}
		change, ok := decodeConfiguration(w, r)
		if !ok {
			return
		}
		bounded, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		result, err := s.configuration.Change(bounded, change, preview, bootstrap)
		if err != nil {
			if !preview {
				s.recordAction(r.Context(), actionhistory.ActionSettings, actionhistory.OutcomeFailure)
			}
			configurationError(w, err)
			return
		}
		if !preview {
			s.recordAction(r.Context(), actionhistory.ActionSettings, actionhistory.OutcomeSuccess)
		}
		writeJSON(w, 200, result)
	}
}
func configurationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appRuntime.ErrRecoveryRequired):
		writeJSONError(w, http.StatusConflict, "Route recovery required. Restore backend connectivity and reconcile from Overview.")
	case errors.Is(err, management.ErrConflict), errors.Is(err, management.ErrPreview):
		writeJSONError(w, 409, "Configuration or route preview changed. Reload and preview again.")
	case errors.Is(err, management.ErrInvalid):
		writeJSONError(w, 400, "Invalid configuration. Check domains, intervals and server fields.")
	case errors.Is(err, credentials.ErrUnavailable):
		writeJSONError(w, 409, "Pelican credential unavailable. Check the mounted encryption key or enter a replacement credential for this endpoint.")
	case errors.Is(err, management.ErrPanelAuthentication):
		writeJSONError(w, 403, "Pelican rejected the key or required permissions. Check the Application API key and access to servers, eggs, nodes and allocations.")
	case errors.Is(err, management.ErrPanelPermissions):
		writeJSONError(w, 503, "Pelican resources unavailable. Check connectivity, Application API permissions and server pagination.")
	case errors.Is(err, management.ErrPanelPolicy):
		writeJSONError(w, 403, "Pelican endpoint denied. Configure the deployment panel network policy.")
	case errors.Is(err, router.ErrDestinationDenied):
		writeJSONError(w, 403, "Destination denied by the deployment network policy.")
	default:
		writeJSONError(w, 503, "Configuration could not be confirmed. Check panel credentials, discovery completeness, route conflicts and backend connectivity. Reload to inspect the applied state.")
	}
}
func (s *Server) testPanel(w http.ResponseWriter, r *http.Request) {
	if !s.configurationMutation(w, r, true) {
		return
	}
	if s.configuration == nil {
		writeJSONError(w, 503, "connection test unavailable")
		return
	}
	change, ok := decodeConfiguration(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.configuration.TestPanel(ctx, change); err != nil {
		configurationError(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "connected"})
}
func (s *Server) testBackend(w http.ResponseWriter, r *http.Request) {
	if !s.configurationMutation(w, r, true) {
		return
	}
	if r.ContentLength != 0 {
		writeJSONError(w, 400, "backend test accepts no destination")
		return
	}
	if s.backendObserver == nil {
		writeJSONError(w, 503, "backend observation unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	observed, err := s.backendObserver.ObserveRoutes(ctx)
	if err != nil {
		writeJSONError(w, 503, "backend configuration unavailable or reconciliation busy")
		return
	}
	writeJSON(w, 200, struct {
		Status string `json:"status"`
		Source string `json:"source"`
	}{"configuration_readable", observed.Source})
}
func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	complete, err := s.setup.IsSetupComplete(r.Context())
	if err != nil {
		writeJSONError(w, 503, "setup status unavailable")
		return
	}
	if complete {
		http.NotFound(w, r)
		return
	}
	model := dashboardPageModel{Page: "setup", GoVersion: runtime.Version(), Deployment: s.deployment}
	model.Build = s.build
	renderDashboard(w, 200, model)
}
