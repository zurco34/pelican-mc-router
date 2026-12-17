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
	Test(context.Context, dnsmanagement.TestRequest) ([]dnsmanagement.Zone, error)
	ReconcileScope(context.Context, string) error
	ScopeSnapshot(context.Context, string) (dnsmanagement.Snapshot, error)
	Scopes(context.Context) ([]dnsmanagement.Snapshot, error)
	Accounts(context.Context) ([]dnsmanagement.Account, error)
	Capabilities() []dnsmanagement.Capabilities
	Activity(context.Context) ([]dnsmanagement.Activity, error)
	Records(context.Context, string) ([]dnsmanagement.RecordView, error)
	SaveAccount(context.Context, dnsmanagement.AccountChange) (dnsmanagement.Account, error)
	RemoveAccount(context.Context, string, int64) error
	RemoveScope(context.Context, string, int64) error
	ClearOperation(context.Context, string, string, string, int64) error
	CheckResolution(context.Context, string) ([]dnsmanagement.Resolution, error)
}

func (s *Server) WithDNS(manager dnsManager) *Server { s.dnsManagement = manager; return s }

func (s *Server) readDNS(w http.ResponseWriter, r *http.Request) {
	if s.dnsManagement == nil {
		writeJSONError(w, 503, "DNS management unavailable")
		return
	}
	result, err := s.dnsManagement.ScopeSnapshot(r.Context(), r.URL.Query().Get("scope"))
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
		if action == "save" || action == "reconcile" || action == "account" || action == "remove-account" || action == "remove-scope" || action == "clear-operation" {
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
			var input dnsmanagement.TestRequest
			if !decodeJSON(w, r, &input) {
				return
			}
			if input.Credential != (dnsmanagement.Credential{}) && !allowCredentialOrigin(w, r) {
				return
			}
			result, err := s.dnsManagement.Test(ctx, input)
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
			if input.Credential != (dnsmanagement.Credential{}) && !allowCredentialOrigin(w, r) {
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
		case "account":
			var input dnsmanagement.AccountChange
			if !decodeJSON(w, r, &input) {
				return
			}
			if input.Credential != (dnsmanagement.Credential{}) && !allowCredentialOrigin(w, r) {
				return
			}
			result, err := s.dnsManagement.SaveAccount(ctx, input)
			if err != nil {
				dnsError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, result)
		case "remove-account", "remove-scope":
			var input struct {
				ID       string `json:"id"`
				Revision int64  `json:"revision"`
			}
			if !decodeJSON(w, r, &input) {
				return
			}
			remove := s.dnsManagement.RemoveAccount
			if action == "remove-scope" {
				remove = s.dnsManagement.RemoveScope
			}
			if err := remove(ctx, input.ID, input.Revision); err != nil {
				dnsError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "clear-operation":
			var input struct {
				Scope    string `json:"scope"`
				Name     string `json:"name"`
				Type     string `json:"type"`
				Revision int64  `json:"revision"`
			}
			if !decodeJSON(w, r, &input) {
				return
			}
			if err := s.dnsManagement.ClearOperation(ctx, input.Scope, input.Name, input.Type, input.Revision); err != nil {
				dnsError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "resolve":
			if r.ContentLength != 0 {
				writeJSONError(w, 400, "DNS resolution uses saved settings")
				return
			}
			check, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			results, err := s.dnsManagement.CheckResolution(check, r.URL.Query().Get("scope"))
			if err != nil {
				dnsError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, struct {
				Results []dnsmanagement.Resolution `json:"results"`
			}{results})
		case "reconcile":
			if r.ContentLength != 0 {
				writeJSONError(w, 400, "reconciliation uses saved DNS settings")
				return
			}
			if err := s.dnsManagement.ReconcileScope(ctx, r.URL.Query().Get("scope")); err != nil {
				if errors.Is(err, dnsmanagement.ErrVerification) {
					writeJSON(w, http.StatusAccepted, struct {
						State string `json:"state"`
					}{"verification_pending"})
					return
				}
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
	case errors.Is(err, dnsmanagement.ErrDiscovery):
		writeJSONError(w, 503, "Minecraft discovery is incomplete. DNS automation is paused until a complete inventory is available.")
	case errors.Is(err, dnsmanagement.ErrConflict):
		writeJSONError(w, 409, "DNS state or settings changed, or a record belongs to another owner. Refresh the preview.")
	default:
		writeJSONError(w, 503, "DNS provider unavailable. Check provider permissions, encryption, network policy and rate limits.")
	}
}

func (s *Server) readDNSManagement(w http.ResponseWriter, r *http.Request) {
	if s.dnsManagement == nil {
		writeJSONError(w, 503, "DNS management unavailable")
		return
	}
	ctx := r.Context()
	accounts, err := s.dnsManagement.Accounts(ctx)
	if err != nil {
		dnsError(w, err)
		return
	}
	scopes, err := s.dnsManagement.Scopes(ctx)
	if err != nil {
		dnsError(w, err)
		return
	}
	activity, err := s.dnsManagement.Activity(ctx)
	if err != nil {
		dnsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Providers []dnsmanagement.Capabilities `json:"providers"`
		Accounts  []dnsmanagement.Account      `json:"accounts"`
		Scopes    []dnsmanagement.Snapshot     `json:"scopes"`
		Activity  []dnsmanagement.Activity     `json:"activity"`
	}{s.dnsManagement.Capabilities(), accounts, scopes, activity})
}

func (s *Server) readDNSRecords(w http.ResponseWriter, r *http.Request) {
	if s.dnsManagement == nil {
		writeJSONError(w, 503, "DNS management unavailable")
		return
	}
	if !s.allowAction(w, r, actioncontrol.ActionDNSPreview) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	records, err := s.dnsManagement.Records(ctx, r.URL.Query().Get("scope"))
	if err != nil {
		dnsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Records []dnsmanagement.RecordView `json:"records"`
	}{records})
}
