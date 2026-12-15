package mcrouter

import (
	"context"
	"errors"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

func (c *Controller) ObserveRoutes(ctx context.Context) (router.ObservedRoutes, error) {
	if !c.mu.TryLock() {
		return router.ObservedRoutes{}, errors.New("route observation busy")
	}
	defer c.mu.Unlock()
	routes, err := c.client.ListRoutes(ctx)
	if err != nil {
		return router.ObservedRoutes{}, err
	}
	managed := map[string]bool{}
	if c.ownership != nil {
		records, err := c.ownership.list(ctx)
		if err != nil {
			return router.ObservedRoutes{}, err
		}
		for host, record := range records {
			if record.matches(routes[host]) {
				managed[host] = true
			}
		}
	}
	return router.ObservedRoutes{Routes: routes, Managed: managed, Source: "mc_router_api"}, nil
}
