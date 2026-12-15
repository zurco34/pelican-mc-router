package mcrouter

import (
	"path/filepath"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestObservationIsReadOnlyAndPreservesOwnershipBoundary(t *testing.T) {
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "observation.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &fakeRouteClient{routes: map[string]string{"foreign.example.test": "192.0.2.8:25565"}}
	controller, err := NewController(client, WithOwnership(NewOwnership(db, "http://proxy.example.test")))
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.Reconcile(t.Context(), []router.Route{{ServerID: "id", Hostname: "mc.example.test", Backend: router.Backend{Host: "192.0.2.3", Port: 25565}}}); err != nil {
		t.Fatal(err)
	}
	for host, destination := range client.created {
		client.routes[host] = destination
	}
	writes := client.createCalls + client.deleteCalls
	observation, err := controller.ObserveRoutes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if observation.Source != "mc_router_api" || observation.Routes["mc.example.test"] != "192.0.2.3:25565" || !observation.Managed["mc.example.test"] || observation.Managed["foreign.example.test"] {
		t.Fatal("incorrect observed ownership")
	}
	if client.createCalls+client.deleteCalls != writes {
		t.Fatal("observation changed backend")
	}
	before := len(client.routes)
	delete(observation.Routes, "mc.example.test")
	if len(client.routes) != before {
		t.Fatal("observation exposed mutable backend state")
	}
}
func TestObservationDoesNotWaitForReconciliationLock(t *testing.T) {
	controller, err := NewController(&fakeRouteClient{})
	if err != nil {
		t.Fatal(err)
	}
	controller.mu.Lock()
	defer controller.mu.Unlock()
	if _, err := controller.ObserveRoutes(t.Context()); err == nil {
		t.Fatal("busy controller observation accepted")
	}
}
