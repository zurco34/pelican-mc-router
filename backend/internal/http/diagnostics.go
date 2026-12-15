package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
)

type monitorService interface {
	Snapshot(context.Context) monitoring.Report
	Run(context.Context, string) error
}

func (s *Server) WithMonitoring(service monitorService) *Server { s.monitor = service; return s }
func (s *Server) readDiagnostics(w http.ResponseWriter, r *http.Request) {
	if s.monitor == nil {
		writeJSONError(w, 503, "monitoring unavailable")
		return
	}
	writeJSON(w, 200, s.monitor.Snapshot(r.Context()))
}
func (s *Server) exportDiagnostics(w http.ResponseWriter, r *http.Request) {
	if s.monitor == nil {
		writeJSONError(w, 503, "monitoring unavailable")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="pelican-mc-router-diagnostics.json"`)
	writeJSON(w, 200, monitoring.Export(s.monitor.Snapshot(r.Context())))
}
func (s *Server) testServer(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(dashboardCSRFHeader) != "1" {
		writeJSONError(w, 403, "diagnostic access denied")
		return
	}
	if r.ContentLength != 0 {
		writeJSONError(w, 400, "diagnostics accepts no request body")
		return
	}
	if !s.allowAction(w, r, actioncontrol.ActionDiagnose) {
		return
	}
	if s.monitor == nil {
		writeJSONError(w, 503, "monitoring unavailable")
		return
	}
	if err := s.monitor.Run(r.Context(), chi.URLParam(r, "serverUUID")); err != nil {
		switch {
		case errors.Is(err, monitoring.ErrBusy):
			w.Header().Set("Retry-After", "5")
			writeJSONError(w, 429, "diagnostics busy. Wait and retry.")
		case errors.Is(err, monitoring.ErrNotFound):
			writeJSONError(w, 404, "server unavailable")
		default:
			writeJSONError(w, 503, "diagnostics incomplete. Reload cached results.")
		}
		return
	}
	writeJSON(w, 200, s.monitor.Snapshot(r.Context()))
}
