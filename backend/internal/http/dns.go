package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/dnsmanagement"
)

type dnsManager interface {
	Snapshot(context.Context) (dnsmanagement.Snapshot, error)
	Change(context.Context, dnsmanagement.Change, bool) (dnsmanagement.Preview, error)
	Test(context.Context, string, string) ([]dnsmanagement.Zone, error)
	Reconcile(context.Context) error
}

func (s *Server) WithDNS(manager dnsManager) *Server { s.dnsManagement = manager; return s }

func (s *Server) readDNS(w http.ResponseWriter, r *http.Request) {
	if s.dnsManagement == nil {
		writeJSONError(w, 503, "DNS management unavailable")
		return
	}
	result, err := s.dnsManagement.Snapshot(r.Context())
	if err != nil {
		writeJSONError(w, 503, "DNS management unavailable")
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) changeDNS(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(dashboardCSRFHeader) != "1" {
			writeJSONError(w, 403, "DNS management access denied")
			return
		}
		limiter := actioncontrol.ActionDNSPreview
		if action == "save" || action == "reconcile" {
			limiter = actioncontrol.ActionDNSWrite
		}
		if !s.allowAction(w, r, limiter) {
			return
		}
		if s.dnsManagement == nil {
			writeJSONError(w, 503, "DNS management unavailable")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		switch action {
		case "test":
			var input struct {
				Token string `json:"api_token"`
				Zone  string `json:"zone_id"`
			}
			if !decodeJSON(w, r, &input) {
				return
			}
			if input.Token != "" && !allowCredentialOrigin(w, r) {
				return
			}
			result, err := s.dnsManagement.Test(ctx, input.Token, input.Zone)
			if err != nil {
				dnsError(w, err)
				return
			}
			writeJSON(w, 200, struct {
				Zones []dnsmanagement.Zone `json:"zones"`
			}{result})
		case "save", "preview":
			var input dnsmanagement.Change
			if !decodeJSON(w, r, &input) {
				return
			}
			if input.Token != "" && !allowCredentialOrigin(w, r) {
				return
			}
			result, err := s.dnsManagement.Change(ctx, input, action == "preview")
			if err != nil {
				dnsError(w, err)
				return
			}
			if action == "save" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			writeJSON(w, 200, result)
		case "reconcile":
			if r.ContentLength != 0 {
				writeJSONError(w, 400, "reconciliation uses saved DNS settings")
				return
			}
			if err := s.dnsManagement.Reconcile(ctx); err != nil {
				dnsError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func dnsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, dnsmanagement.ErrInvalid):
		writeJSONError(w, 400, "Invalid DNS settings. Check zone, names, record values and TTL.")
	case errors.Is(err, dnsmanagement.ErrConflict):
		writeJSONError(w, 409, "DNS state or settings changed, or a record belongs to another owner. Refresh the preview.")
	default:
		writeJSONError(w, 503, "DNS provider unavailable. Check Cloudflare permissions, encryption, network policy and rate limits.")
	}
}
