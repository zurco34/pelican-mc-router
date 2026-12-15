package mcrouter

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

type memoryRoutes struct {
	routes         map[string]string
	ambiguousWrite bool
}

func (r *memoryRoutes) ListRoutes(context.Context) (map[string]string, error) { return r.routes, nil }
func (r *memoryRoutes) CreateRoute(_ context.Context, hostname, target string) error {
	r.routes[hostname] = target
	if r.ambiguousWrite {
		r.ambiguousWrite = false
		return errors.New("lost response")
	}
	return nil
}
func (r *memoryRoutes) DeleteRoute(_ context.Context, hostname string) error {
	delete(r.routes, hostname)
	return nil
}

func TestOwnershipAcrossRestartAndUncertainWrites(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	client := &memoryRoutes{routes: map[string]string{
		"foreign.example.test": "192.0.2.99:25565",
		"legacy.example.test":  "192.0.2.30:25565",
	}}
	open := func() (*Controller, func()) {
		db, err := sqlite.Open(sqlite.Config{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		c, err := NewController(client, WithOwnership(NewOwnership(db, "http://proxy.example.test")))
		if err != nil {
			t.Fatal(err)
		}
		return c, func() { db.Close() }
	}
	controller, closeDB := open()
	route := func(host, ip string) router.Route {
		return router.Route{ServerID: "id", Hostname: host, Backend: router.Backend{Host: ip, Port: 25565}}
	}
	owned := route("alias.other.test", "192.0.2.4")
	legacy := route("legacy.example.test", "192.0.2.30")
	foreign := route("foreign.example.test", "192.0.2.20")
	if err := controller.Reconcile(ctx, []router.Route{owned, foreign}); !errors.Is(err, router.ErrUnownedRoute) || len(client.routes) != 2 {
		t.Fatal("foreign collision should reject the entire candidate")
	}
	client.ambiguousWrite = true
	if err := controller.Reconcile(ctx, []router.Route{owned, legacy}); err == nil {
		t.Fatal("expected uncertain write")
	}
	closeDB()
	controller, closeDB = open()
	defer closeDB()
	owned.Backend.Host = "192.0.2.5"
	if err := controller.Reconcile(ctx, []router.Route{owned, legacy}); err != nil {
		t.Fatal(err)
	}
	if client.routes[owned.Hostname] != "192.0.2.5:25565" {
		t.Fatal("owned route could not update after restart")
	}
	if err := controller.ValidateTransition(ctx, []router.Route{owned, legacy}, []router.Route{owned}); !errors.Is(err, router.ErrUnownedRoute) {
		t.Fatal("legacy route cannot be removed without ownership")
	}
	if err := controller.Reconcile(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(client.routes) != 2 || client.routes[foreign.Hostname] != "192.0.2.99:25565" || client.routes[legacy.Hostname] != "192.0.2.30:25565" {
		t.Fatal("foreign or legacy route was altered")
	}
}
