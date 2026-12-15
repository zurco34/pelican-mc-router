package app

import (
	"context"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/pkg/config"
)

func newMonitoring(cfg config.MonitoringConfig, refresh *runtime.RefreshTask, controller router.RouteController, manual *router.DestinationPolicy, observer monitoring.Observer) (*monitoring.Service, error) {
	policy, err := router.NewDestinationPolicy(cfg.CIDRs, cfg.DNSSuffixes)
	if err != nil {
		return nil, err
	}
	source := monitoring.SourceFunc(func(ctx context.Context) ([]monitoring.Target, error) {
		input, err := refresh.MonitoringSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		domains := map[string][]string{}
		for _, route := range input.Routes {
			domains[route.ServerID] = append(domains[route.ServerID], route.Hostname)
		}
		targets := make([]monitoring.Target, 0, len(input.Servers))
		for _, server := range input.Servers {
			names := domains[server.UUID]
			targets = append(targets, monitoring.Target{ID: server.UUID, Name: server.Name, Host: server.BackendIP, Port: server.BackendPort, Domains: names, Enabled: !server.Suspended && len(names) > 0, Stale: server.Stale, Restricted: input.AuthorizationHosts[server.UUID] != "", AuthorizationHost: input.AuthorizationHosts[server.UUID]})
		}
		return targets, nil
	})
	expected := []string{}
	for _, raw := range strings.Split(cfg.ExpectedProxyIPs, ",") {
		if value := strings.TrimSpace(raw); value != "" {
			expected = append(expected, value)
		}
	}
	service, err := monitoring.New(monitoring.Config{Interval: cfg.Interval, Timeout: cfg.Timeout, Concurrency: cfg.Concurrency, ExpectedProxyIPs: expected, PublicPort: cfg.PublicPort}, source, policy, observer)
	if err != nil {
		return nil, err
	}
	service.WithManualPolicy(manual)
	if reader, ok := controller.(router.RouteObserver); ok {
		service.WithRoutes(reader)
	}
	return service, nil
}
