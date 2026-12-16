package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/actionhistory"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
)

type serverManager interface {
	List(context.Context) ([]routepolicy.Policy, error)
	Change(context.Context, runtime.ServerChange, bool) (runtime.ServerChangeResult, error)
}

type policySerializer interface {
	SerializePolicyChange(context.Context, func() error) error
}

func (s *Server) WithManagedServers(servers serverManager, serializer policySerializer) *Server {
	s.managedServers = servers
	s.policySerializer = serializer
	return s
}

func (s *Server) changeLegacyPolicy(ctx context.Context, change func() error) error {
	if s.policySerializer == nil {
		return change()
	}
	return s.policySerializer.SerializePolicyChange(ctx, change)
}

type managedConfiguration struct {
	ID              string                           `json:"id"`
	Revision        int64                            `json:"revision"`
	PrimaryHostname string                           `json:"primary_hostname"`
	Aliases         []string                         `json:"aliases"`
	Excluded        bool                             `json:"excluded"`
	Configuration   *routepolicy.ServerConfiguration `json:"configuration"`
}

func configurationFor(policy routepolicy.Policy) managedConfiguration {
	return managedConfiguration{
		ID: policy.ServerUUID, Revision: policy.Revision, PrimaryHostname: policy.PrimaryHostname,
		Aliases: append([]string{}, policy.Aliases...), Excluded: policy.Excluded, Configuration: policy.Configuration,
	}
}

func (s *Server) listServerConfigurations(w http.ResponseWriter, r *http.Request) {
	if s.managedServers == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "server management unavailable")
		return
	}
	policies, err := s.managedServers.List(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "server management unavailable")
		return
	}
	items := make([]managedConfiguration, 0, len(policies))
	for _, policy := range policies {
		items = append(items, configurationFor(policy))
	}
	writeJSON(w, http.StatusOK, struct {
		Configurations []managedConfiguration `json:"configurations"`
	}{items})
}

type serverChangeRequest struct {
	LinkedUUID      string   `json:"linked_uuid"`
	Mode            string   `json:"mode"`
	Revision        *int64   `json:"revision"`
	PrimaryHostname string   `json:"primary_hostname"`
	Aliases         []string `json:"aliases"`
	Name            string   `json:"name"`
	BackendHost     string   `json:"backend_host"`
	BackendPort     int      `json:"backend_port"`
	AllocationID    int      `json:"allocation_id"`
	ForceMinecraft  bool     `json:"force_minecraft"`
	Disabled        bool     `json:"disabled"`
}

type serverChangeResponse struct {
	Status   string          `json:"status"`
	Degraded bool            `json:"degraded"`
	ID       string          `json:"id"`
	Revision int64           `json:"revision"`
	Routes   []routeResponse `json:"routes"`
}

func (s *Server) changeServer(preview bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(dashboardCSRFHeader) != "1" {
			s.recordAction(r.Context(), actionhistory.ActionRoutePolicy, actionhistory.OutcomeDenied)
			writeJSONError(w, http.StatusForbidden, "server management access denied")
			return
		}
		action := actioncontrol.ActionServerChange
		if preview {
			action = actioncontrol.ActionServerPreview
		}
		if !s.allowAction(w, r, action) {
			return
		}
		if s.managedServers == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "server management unavailable")
			return
		}
		var request serverChangeRequest
		if !decodeJSON(w, r, &request) {
			return
		}
		if request.Revision == nil {
			writeJSONError(w, http.StatusBadRequest, "expected configuration revision is required")
			return
		}
		id := chi.URLParam(r, "serverUUID")
		if id == "" && request.Mode != "manual" {
			writeJSONError(w, http.StatusBadRequest, "only manual registration can create an identity")
			return
		}
		result, err := s.managedServers.Change(r.Context(), runtime.ServerChange{
			ID: id, RequestID: r.Header.Get("Idempotency-Key"), Mode: request.Mode, Revision: *request.Revision, PrimaryHostname: request.PrimaryHostname, Aliases: request.Aliases,
			Configuration: routepolicy.ServerConfiguration{LinkedUUID: request.LinkedUUID, Name: request.Name, BackendHost: request.BackendHost, BackendPort: request.BackendPort,
				AllocationID: request.AllocationID, ForceMinecraft: request.ForceMinecraft, Disabled: request.Disabled},
		}, preview)
		if !preview {
			outcome := actionhistory.OutcomeSuccess
			if err != nil {
				outcome = outcomeForError(err)
			}
			s.recordAction(r.Context(), actionhistory.ActionRoutePolicy, outcome)
		}
		if err != nil {
			writeServerChangeError(w, err)
			return
		}
		status := http.StatusOK
		if id == "" && !preview {
			status = http.StatusCreated
		}
		writeJSON(w, status, serverChangeResponse{ID: result.ID, Revision: result.Revision, Routes: routesResponseFor(result.Routes), Status: result.Status, Degraded: result.Degraded})
	}
}

func writeServerChangeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, runtime.ErrRecoveryRequired):
		writeJSONError(w, http.StatusConflict, "Route recovery required. Restore backend connectivity and reconcile from Overview.")
	case errors.Is(err, discovery.ErrServerUnresolved):
		writeJSONError(w, http.StatusConflict, "Server remains unresolved. Check its classification, destination, link and duplicate registrations on the Discovery page.")
	case errors.Is(err, routepolicy.ErrInvalid), errors.Is(err, discovery.ErrAllocationNotAssigned):
		writeJSONError(w, http.StatusBadRequest, "invalid server settings or allocation assignment")
	case errors.Is(err, router.ErrDestinationDenied):
		writeJSONError(w, http.StatusBadRequest, "destination is outside the configured network or DNS policy")
	case errors.Is(err, routepolicy.ErrConflict):
		writeJSONError(w, http.StatusConflict, "server configuration changed. Reload and try again.")
	case errors.Is(err, router.ErrUnownedRoute):
		writeJSONError(w, http.StatusConflict, "a hostname is already in use by a route outside this application")
	case errors.Is(err, router.ErrInvalidRoutePlan):
		writeJSONError(w, http.StatusConflict, "route plan contains invalid or conflicting hostnames or destinations")
	case errors.Is(err, routepolicy.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "Pelican server not found. Confirm its UUID and Minecraft classification.")
	default:
		writeJSONError(w, http.StatusServiceUnavailable, "could not apply or preview server configuration")
	}
}
