package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/actionhistory"
	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/dnsmanagement"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/notifications"
	"github.com/zurco34/pelican-mc-router/internal/operationalhistory"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/publicstatus"
)

type publicChoice struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

type dashboardPageModel struct {
	Panels                          []panels.View
	PublicStatus                    publicstatus.Settings
	PublicChoices                   []publicChoice
	DNS                             dnsmanagement.Snapshot
	Notifications                   notifications.Snapshot
	Configuration                   management.Snapshot
	ConfigurationEvents             []management.Event
	ActionEvents                    []actionhistory.Event
	Deployment                      DeploymentInfo
	CanConfigure                    bool
	GoVersion                       string
	Monitoring                      monitoring.Report
	MonitorUnavailable, CanDiagnose bool
	Discovery                       discovery.Report
	DiscoverySettings               discovery.Settings
	Page                            string
	ManageServers                   bool
	HistoryUnavailable              bool
	StatusUnavailable               bool
	Inventory                       dashboard.InventoryView
	Selected                        *dashboard.ServerView
	dashboard.Snapshot
	ManualReconciliationEnabled bool
	Events                      []operationalhistory.Event
}

const dashboardCSRFHeader = "X-Pelican-MC-Router-CSRF"

type manualReconcileResponse struct {
	Reconciliation reconciliationStatusResponse `json:"reconciliation"`
}

func (s *Server) reconcileDashboard(w http.ResponseWriter, r *http.Request) {
	if s.dashboardRefresh == nil || s.dashboardAuth == nil {
		writeJSONError(w, http.StatusNotFound, "manual reconciliation not found")
		return
	}
	if !s.allowAction(w, r, actioncontrol.ActionReconcile) {
		return
	}
	if r.Header.Get(dashboardCSRFHeader) != "1" {
		writeJSONError(w, http.StatusForbidden, "dashboard access denied")
		return
	}
	if err := s.dashboardAuth.AuthorizeOperator(r.Context(), r); err != nil {
		dashboardAuthorizationError(w, err)
		return
	}
	slog.Info("dashboard manual reconciliation requested")
	if err := s.dashboardRefresh.Refresh(r.Context()); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			s.recordAction(r.Context(), actionhistory.ActionManualReconciliation, actionhistory.OutcomeCanceled)
			slog.Info("dashboard manual reconciliation canceled")
			writeJSONError(w, http.StatusRequestTimeout, "reconciliation canceled")
			return
		}
		slog.Warn("dashboard manual reconciliation failed")
		s.recordAction(r.Context(), actionhistory.ActionManualReconciliation, actionhistory.OutcomeFailure)
		writeJSONError(w, http.StatusServiceUnavailable, "reconciliation unavailable")
		return
	}
	slog.Info("dashboard manual reconciliation completed")
	s.recordAction(r.Context(), actionhistory.ActionManualReconciliation, actionhistory.OutcomeSuccess)
	writeJSON(w, http.StatusOK, manualReconcileResponse{
		Reconciliation: reconciliationResponse(s.reconciliationStatus.Snapshot()),
	})
}

func dashboardAuthorizationError(w http.ResponseWriter, err error) {
	status := http.StatusUnauthorized
	message := "dashboard authentication required"
	if errors.Is(err, dashboardauth.ErrForbidden) {
		status = http.StatusForbidden
		message = "dashboard access denied"
	}
	writeJSONError(w, status, message)
}
