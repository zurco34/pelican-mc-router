package app

import (
	"context"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/pkg/config"
)

func defaultManagementOptions(cfg config.Config) management.Options {
	ips := []string{}
	for _, raw := range strings.Split(cfg.Monitoring.ExpectedProxyIPs, ",") {
		if value := strings.TrimSpace(raw); value != "" {
			ips = append(ips, value)
		}
	}
	return management.Options{DiscoveryIntervalSeconds: cfg.Discovery.Interval.Seconds(), Monitoring: management.Monitoring{IntervalSeconds: int(cfg.Monitoring.Interval.Seconds()), TimeoutMS: int(cfg.Monitoring.Timeout.Milliseconds()), Concurrency: cfg.Monitoring.Concurrency, ExpectedProxyIPs: ips, PublicPort: cfg.Monitoring.PublicPort}}
}
func storedMonitoringOptions(ctx context.Context, store *management.Store) (management.Options, error) {
	options, _, _, _, err := store.Load(ctx)
	return options, err
}
