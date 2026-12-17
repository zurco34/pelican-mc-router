package runtime

import (
	"context"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

// MonitoringInput contains cached facts and the authorization names that must
// be rechecked before probing a persisted manually selected destination.
type MonitoringInput struct {
	Authoritative      bool
	Servers            []models.MinecraftServer
	Routes             []router.Route
	AuthorizationHosts map[string]string
}

// MonitoringSnapshot reads topology and policy under the mutation lock. It
// never refreshes Pelican or changes backend routes.
func (r *RefreshTask) MonitoringSnapshot(ctx context.Context) (MonitoringInput, error) {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if err := r.acquire(ctx); err != nil {
		return MonitoringInput{}, err
	}
	defer r.release()
	inventory, ok := r.manager.Discovery().(*Inventory)
	if !ok {
		return MonitoringInput{}, ErrInventoryUnavailable
	}
	servers, _, err := inventory.Snapshot()
	if err != nil {
		return MonitoringInput{}, err
	}
	routing := r.manager.Routing()
	if routing == nil {
		return MonitoringInput{}, ErrInventoryUnavailable
	}
	routes, err := routing.Routes(ctx)
	if err != nil {
		return MonitoringInput{}, err
	}
	hosts := map[string]string{}
	byID := map[string]models.MinecraftServer{}
	for _, server := range servers {
		byID[server.UUID] = server
	}
	if r.policySource != nil {
		policies, err := r.policySource.List(ctx)
		if err != nil {
			return MonitoringInput{}, err
		}
		for _, policy := range policies {
			cfg := policy.Configuration
			if cfg != nil && (cfg.Manual || cfg.BackendHost != "" || cfg.BackendPort != 0 || cfg.AllocationID != 0 || cfg.ForceMinecraft) {
				host := cfg.BackendHost
				if host == "" {
					host = byID[policy.ServerUUID].BackendIP
				}
				hosts[policy.ServerUUID] = host
			}
		}
	}
	if r.discoveryStore != nil {
		cfg, err := r.discoveryStore.Load(ctx)
		if err != nil {
			return MonitoringInput{}, err
		}
		for _, server := range servers {
			if host := cfg.NodeFallbacks[server.NodeID]; host != "" && hosts[server.UUID] == "" {
				hosts[server.UUID] = host
			}
		}
	}
	report := r.DiscoveryReport()
	if report.State == "failed" {
		for i := range servers {
			servers[i].Stale = true
		}
	}
	return MonitoringInput{Authoritative: report.State == "complete" && report.Authoritative, Servers: servers, Routes: routes, AuthorizationHosts: hosts}, nil
}
