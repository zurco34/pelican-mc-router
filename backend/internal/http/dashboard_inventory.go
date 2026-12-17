package api

import (
	"context"
	"net/http"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

// Require a cache and a snapshot-aware planner. Never fall back to calling
// discovery or planning against a newer generation during a page load.
type inventoryCache interface {
	Snapshot() ([]models.MinecraftServer, time.Time, error)
}
type inventoryPlanner interface {
	PlanFor(context.Context, []models.MinecraftServer) (router.DesiredPlan, error)
}

func (s *Server) inventoryView(ctx context.Context) dashboard.InventoryView {
	discovery, routing := s.runtime.Services()
	cache, ok := discovery.(inventoryCache)
	if !ok {
		return dashboard.InventoryView{}
	}
	servers, at, err := cache.Snapshot()
	if err != nil {
		return dashboard.InventoryView{}
	}
	planner, ok := routing.(inventoryPlanner)
	if !ok {
		return dashboard.BuildInventory(servers, at, router.DesiredPlan{}, false)
	}
	plan, err := planner.PlanFor(ctx, servers)
	view := dashboard.BuildInventory(servers, at, plan, err == nil)
	if s.discoveryManager != nil && s.discoveryManager.DiscoveryReport().State == "failed" {
		for i := range view.Servers {
			view.Servers[i].Stale = true
		}
	}
	return view
}

func (s *Server) listInventory(w http.ResponseWriter, r *http.Request) {
	view := s.inventoryView(r.Context())
	if !view.Available {
		writeJSONError(w, http.StatusServiceUnavailable, "inventory unavailable")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) dashboardPage(page string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.dashboard == nil {
			http.NotFound(w, r)
			return
		}
		ctx := r.Context()
		if s.dashboardAuth != nil {
			if err := s.dashboardAuth.Authorize(ctx, r); err != nil {
				dashboardAuthorizationError(w, err)
				return
			}
		}
		snapshot, err := s.dashboard.Snapshot(ctx)
		if err != nil {
			renderDashboard(w, http.StatusServiceUnavailable, dashboardPageModel{Page: page, StatusUnavailable: true})
			return
		}
		model := dashboardPageModel{Snapshot: snapshot, Page: page, Inventory: s.inventoryView(ctx)}
		model.Deployment = s.deployment
		model.GoVersion = goruntime.Version()
		model.CanConfigure = s.configuration != nil && s.managementAuth.AuthorizeOperator(ctx, r) == nil && (s.dashboardAuth == nil || s.dashboardAuth.AuthorizeOperator(ctx, r) == nil)
		status := http.StatusOK
		if page == "servers" || page == "details" {
			s.dnsInventory(ctx, &model.Inventory)
		}
		if page == "servers" || page == "details" || page == "discovery" {
			model.ManageServers = s.managedServers != nil && s.managementAuth.AuthorizeOperator(ctx, r) == nil &&
				(s.dashboardAuth == nil || s.dashboardAuth.AuthorizeOperator(ctx, r) == nil)
		}
		switch page {
		case "panels":
			if s.panels != nil {
				model.Panels, err = s.panels.Panels(ctx)
			}
			if s.panels == nil || err != nil {
				model.StatusUnavailable = true
				status = http.StatusServiceUnavailable
			}
		case "public-status":
			if s.publicStatus != nil {
				model.PublicStatus, err = s.publicStatus.Settings(ctx)
			}
			if s.publicStatus == nil || err != nil {
				model.StatusUnavailable = true
				status = 503
			} else {
				byID := make(map[string][]string)
				for _, route := range model.Inventory.Routes {
					byID[route.ServerUUID] = append(byID[route.ServerUUID], route.Hostname)
				}
				model.PublicChoices = []publicChoice{}
				for _, server := range model.Inventory.Servers {
					if domains := byID[server.UUID]; len(domains) > 0 {
						model.PublicChoices = append(model.PublicChoices, publicChoice{ID: server.UUID, Name: server.Name, Domains: domains})
					}
				}
			}
		case "dns":
			if s.dnsManagement != nil {
				model.DNS, err = s.dnsManagement.Snapshot(ctx)
			}
			if s.dnsManagement == nil || err != nil {
				model.StatusUnavailable = true
				status = 503
			}
		case "notifications":
			if s.notifications != nil {
				model.Notifications, err = s.notifications.Snapshot(ctx)
			}
			if s.notifications == nil || err != nil {
				model.StatusUnavailable = true
				status = 503
			}
		case "settings", "pelican":
			if s.configuration == nil {
				model.StatusUnavailable = true
				status = 503
			} else {
				model.Configuration, err = s.configuration.Snapshot(ctx)
				if err != nil {
					model.StatusUnavailable = true
					status = 503
				}
			}
		case "activity":
			if s.operationalHistory != nil {
				model.Events, err = s.operationalHistory.List(ctx, 100)
				model.HistoryUnavailable = err != nil
			}
			if s.actionHistoryReader != nil {
				model.ActionEvents, err = s.actionHistoryReader.List(ctx, 100)
				model.HistoryUnavailable = model.HistoryUnavailable || err != nil
			}
			if s.configuration != nil {
				model.ConfigurationEvents, err = s.configuration.History(ctx)
				model.HistoryUnavailable = model.HistoryUnavailable || err != nil
			}
		case "diagnostics":
			model.MonitorUnavailable = s.monitor == nil
			if s.monitor != nil {
				model.Monitoring = s.monitor.Snapshot(ctx)
			}
			model.CanDiagnose = s.monitor != nil && s.managementAuth.AuthorizeOperator(ctx, r) == nil && (s.dashboardAuth == nil || s.dashboardAuth.AuthorizeOperator(ctx, r) == nil)
		case "discovery":
			if s.discoveryManager != nil {
				model.Discovery = s.discoveryManager.DiscoveryReport()
				model.DiscoverySettings, err = s.discoveryManager.DiscoverySettings(ctx)
				if err != nil {
					model.StatusUnavailable = true
					status = 503
				}
			}
		case "overview":
			model.ManualReconciliationEnabled = s.dashboardRefresh != nil && s.dashboardAuth != nil &&
				s.dashboardAuth.AuthorizeOperator(ctx, r) == nil && s.managementAuth.AuthorizeOperator(ctx, r) == nil
			if s.operationalHistory != nil {
				model.Events, err = s.operationalHistory.List(ctx, 10)
				model.HistoryUnavailable = err != nil
			}
		case "details":
			if model.Inventory.Available {
				id := chi.URLParam(r, "serverUUID")
				for i := range model.Inventory.Servers {
					if model.Inventory.Servers[i].UUID == id {
						model.Selected = &model.Inventory.Servers[i]
						break
					}
				}
				if model.Selected == nil {
					status = http.StatusNotFound
				}
			}
		}
		renderDashboard(w, status, model)
	}
}

func (s *Server) dnsInventory(ctx context.Context, inventory *dashboard.InventoryView) {
	if s.dnsManagement == nil {
		return
	}
	scopes, err := s.dnsManagement.Scopes(ctx)
	if err != nil {
		return
	}
	for i := range inventory.Servers {
		server := &inventory.Servers[i]
		for _, scope := range scopes {
			a := scope.Automation
			if a == nil || !scope.Enabled || slices.Contains(a.ExcludedServers, server.UUID) ||
				len(a.OnlyServers) > 0 && !slices.Contains(a.OnlyServers, server.UUID) {
				continue
			}
			for _, host := range append([]string{server.Domain}, server.Aliases...) {
				if host == scope.ZoneName || strings.HasSuffix(host, "."+scope.ZoneName) {
					server.DNSStatus = strings.ReplaceAll(scope.State, "_", " ")
					break
				}
			}
		}
	}
}
