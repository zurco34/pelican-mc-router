package dashboard

import (
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

func TestBuildInventoryJoinsRoutesAndPreservesPrimary(t *testing.T) {
	now := time.Now().UTC()
	servers := []models.MinecraftServer{{UUID: "a", Name: "Zeta", BackendIP: "192.0.2.1", BackendPort: 25565}, {UUID: "b", Name: "Alpha"}, {UUID: "c", Name: "Paused", Suspended: true}}
	routes := []router.Route{{ServerID: "a", Hostname: "z.example.test", Backend: router.Backend{Host: "192.0.2.1", Port: 25565}}, {ServerID: "a", Hostname: "a.example.test"}}
	plan := router.DesiredPlan{Routes: routes, Excluded: map[string]bool{"b": true}}
	view := BuildInventory(servers, now, plan, true)
	if !view.Available || !view.PlanAvailable || !view.RefreshedAt.Equal(now) || len(view.Servers) != 3 || len(view.Routes) != 2 {
		t.Fatal("unexpected inventory dimensions")
	}
	if view.Servers[0].RoutingState != "excluded" || view.Servers[1].RoutingState != "suspended" || view.Servers[2].Domain != "z.example.test" || len(view.Servers[2].Aliases) != 1 || view.Servers[2].Aliases[0] != "a.example.test" {
		t.Fatal("incorrect route classification or primary/alias mapping")
	}
	if servers[0].UUID != "a" || routes[0].Hostname != "z.example.test" {
		t.Fatal("inputs were mutated")
	}
	unknown := BuildInventory(servers, now, plan, false)
	if unknown.PlanAvailable || len(unknown.Routes) != 0 || unknown.Servers[2].RoutingState != "unknown" {
		t.Fatal("failed plans must not expose routes as planned")
	}
}
