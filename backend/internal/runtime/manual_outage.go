package runtime

import (
	"context"
	"slices"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

func (r *RefreshTask) manualOutagePlan(ctx context.Context, domain string, policies fixedPolicies, target routepolicy.Policy) (*Inventory, RoutingService, error) {
	saved, err := r.loadSavedInventory(ctx)
	if err != nil || saved.Report.LastCompleteAt.IsZero() {
		return nil, nil, ErrInventoryUnavailable
	}
	cfg := target.Configuration
	if r.destinations == nil {
		return nil, nil, router.ErrDestinationDenied
	}
	host, err := r.destinations.Resolve(ctx, cfg.BackendHost)
	if err != nil || !discovery.ValidDestinationHost(host) {
		return nil, nil, router.ErrDestinationDenied
	}
	for _, previous := range saved.Routes {
		if previous.ServerID != target.ServerUUID && !cfg.Disabled &&
			discovery.SameDestination(host, cfg.BackendPort, previous.Backend.Host, previous.Backend.Port) {
			return nil, nil, discovery.ErrServerUnresolved
		}
	}
	servers := slices.DeleteFunc(saved.Servers, func(s models.MinecraftServer) bool { return s.UUID == target.ServerUUID })
	for i := range servers {
		servers[i].Stale = true
	}
	entries := slices.DeleteFunc(saved.Report.Entries, func(e discovery.Entry) bool { return e.UUID == target.ServerUUID })
	for i := range entries {
		entries[i].Stale = true
	}
	now := time.Now().UTC()
	servers = append(servers, models.MinecraftServer{UUID: target.ServerUUID, Name: cfg.Name, BackendIP: host, BackendPort: cfg.BackendPort, ConfigurationMode: "manual", DiscoveryAt: now})
	entries = append(entries, discovery.Entry{UUID: target.ServerUUID, Name: cfg.Name, State: "detected", Reason: "manual_registration", LastSeenAt: now})
	report := saved.Report
	report.State = "partial"
	report.Reason = "server_list_unavailable"
	report.AttemptedAt = now
	report.Authoritative = false
	report.Entries = entries
	inventory := NewInventory(nil)
	inventory.seed(servers, saved.RefreshedAt, report)
	planner, err := router.New(inventory, domain, router.WithPolicySource(policies))
	return inventory, planner, err
}

func sameUnrelatedRoutes(id string, before, after []router.Route) bool {
	routes := make(map[string]router.Route, len(before))
	for _, route := range before {
		if route.ServerID != id {
			routes[route.Hostname] = route
		}
	}
	for _, route := range after {
		if route.ServerID == id {
			continue
		}
		previous, ok := routes[route.Hostname]
		if !ok || previous != route {
			return false
		}
		delete(routes, route.Hostname)
	}
	return len(routes) == 0
}
