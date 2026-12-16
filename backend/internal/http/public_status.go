package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/publicstatus"
)

type statusPublisher interface {
	Page(time.Time) (publicstatus.Page, bool)
	Settings(context.Context) (publicstatus.Settings, error)
	Save(context.Context, publicstatus.Settings) (publicstatus.Settings, error)
}

func (s *Server) WithPublicStatus(status statusPublisher) *Server { s.publicStatus = status; return s }

func (s *Server) servePublicStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.publicStatus == nil {
		http.NotFound(w, r)
		return
	}
	page, enabled := s.publicStatus.Page(time.Now())
	if !enabled {
		http.NotFound(w, r)
		return
	}
	var rendered bytes.Buffer
	if err := dashboardTemplate.ExecuteTemplate(&rendered, "public-status", page); err != nil {
		http.Error(w, "Status temporarily unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; style-src "+
		contentHash(asset("dashboard.css"))+"; script-src "+contentHash(asset("theme-init.js"))+" "+contentHash(asset("theme.js")))
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = rendered.WriteTo(w)
}

func (s *Server) writePublicStatus(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(dashboardCSRFHeader) != "1" {
		writeJSONError(w, 403, "public status access denied")
		return
	}
	if !s.allowAction(w, r, actioncontrol.ActionPublicStatus) {
		return
	}
	if s.publicStatus == nil {
		writeJSONError(w, 503, "public status configuration unavailable")
		return
	}
	var input publicstatus.Settings
	if !decodeJSON(w, r, &input) {
		return
	}
	result, err := s.publicStatus.Save(r.Context(), input)
	switch {
	case errors.Is(err, publicstatus.ErrConflict):
		writeJSONError(w, 409, "Settings changed. Reload and retry.")
	case errors.Is(err, publicstatus.ErrInvalid):
		writeJSONError(w, 400, "Choose active routed hostnames and valid public display names.")
	case err != nil:
		writeJSONError(w, 503, "Public status configuration unavailable.")
	default:
		writeJSON(w, 200, result)
	}
}

func (s *Server) readPublicStatus(w http.ResponseWriter, r *http.Request) {
	if s.publicStatus == nil {
		writeJSONError(w, 503, "public status configuration unavailable")
		return
	}
	result, err := s.publicStatus.Settings(r.Context())
	if err != nil {
		writeJSONError(w, 503, "public status configuration unavailable")
		return
	}
	writeJSON(w, 200, result)
}
