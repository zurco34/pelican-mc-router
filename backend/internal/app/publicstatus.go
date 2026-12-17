package app

import (
	"context"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/publicstatus"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
)

func publicStatusSource(refresh *runtime.RefreshTask, monitor *monitoring.Service) publicstatus.Source {
	return func(ctx context.Context, selected []publicstatus.Entry) ([]publicstatus.Observation, error) {
		if len(selected) == 0 {
			return []publicstatus.Observation{}, nil
		}
		inventory, err := refresh.MonitoringSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		ids := make(map[string]bool, len(selected))
		for _, entry := range selected {
			ids[entry.ID] = true
		}
		domains := map[string][]string{}
		for _, route := range inventory.Routes {
			if ids[route.ServerID] {
				domains[route.ServerID] = append(domains[route.ServerID], strings.ToLower(route.Hostname))
			}
		}
		observed := map[string]monitoring.Result{}
		for _, result := range monitor.Snapshot(ctx).Results {
			if ids[result.ID] {
				observed[result.ID] = result
			}
		}
		output := make([]publicstatus.Observation, 0, len(selected))
		for _, entry := range selected {
			r := observed[entry.ID]
			observation := publicstatus.Observation{ID: entry.ID, Domains: domains[entry.ID], State: r.State, CheckedAt: r.CheckedAt, Stale: r.Stale, Players: r.Players, MaxPlayers: r.MaxPlayers, Version: r.Version}
			if r.State == "online" && !r.Stale {
				if history, err := monitor.History(ctx, entry.ID, "1h"); err == nil {
					observation.UptimeSeconds = history.UptimeSeconds
				}
			}
			output = append(output, observation)
		}
		return output, nil
	}
}
