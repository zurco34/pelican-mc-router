package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/infrared"
	"github.com/zurco34/pelican-mc-router/internal/router/mcrouter"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestManagedServerLifecycleOnBothAdapters(t *testing.T) {
	for _, engine := range []string{"mc-router", "infrared"} {
		t.Run(engine, func(t *testing.T) {
			ctx := t.Context()
			data := t.TempDir()
			dbPath := filepath.Join(data, "test.db")
			proxyDir := filepath.Join(data, "proxies")
			mcRoutes := serverTestRoutes{"foreign.example.test": "192.0.2.50:25565"}
			pelican := httptest.NewServer(http.HandlerFunc(managedTestPanel))
			defer pelican.Close()
			setup := &fakeSettingsStore{setupComplete: true, settings: settings.Settings{PelicanURL: pelican.URL, PelicanAPIKey: "fixture-key", RouterDomain: "example.test"}}
			open := func() (*ManagedServers, *RefreshTask, func()) {
				db, err := sqlite.Open(sqlite.Config{Path: dbPath})
				if err != nil {
					t.Fatal(err)
				}
				var controller router.RouteController
				switch engine {
				case "mc-router":
					controller, err = mcrouter.NewController(mcRoutes, mcrouter.WithOwnership(mcrouter.NewOwnership(db, "http://router.example.test")))
				case "infrared":
					controller, err = infrared.NewController(infrared.Config{Directory: proxyDir})
				}
				if err != nil {
					t.Fatal(err)
				}
				sync, err := router.NewSynchronizer(controller)
				if err != nil {
					t.Fatal(err)
				}
				policies := routepolicy.NewStore(db)
				refresh := NewRefreshTask(setup, time.Second, "", New(), sync, NewReconciliationTracker(), nil).WithPolicySource(policies)
				destinations, err := router.NewDestinationPolicy("192.0.2.0/24", "")
				if err != nil {
					t.Fatal(err)
				}
				service := NewManagedServers(refresh, policies, destinations)
				if err := refresh.Refresh(ctx); err != nil {
					t.Fatal(err)
				}
				return service, refresh, func() { db.Close() }
			}
			s, _, closeDB := open()
			foreign := []byte("domains: [foreign.example.test]\naddresses: [192.0.2.50:25565]\n")
			if engine == "infrared" {
				if err := os.WriteFile(filepath.Join(proxyDir, "other.yml"), foreign, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			manual := ServerChange{Mode: "manual", PrimaryHostname: "manual.example.test", Aliases: []string{"alias.example.test"},
				Configuration: routepolicy.ServerConfiguration{Name: "Manual", BackendHost: "192.0.2.10", BackendPort: 25567}}
			preview, err := s.Change(ctx, manual, true)
			if err != nil || len(preview.Routes) != 3 {
				t.Fatalf("manual preview failed: %v", err)
			}
			if policies, err := s.List(ctx); err != nil || len(policies) != 0 {
				t.Fatal("preview wrote configuration")
			}
			collision := manual
			collision.PrimaryHostname = "foreign.example.test"
			if _, err := s.Change(ctx, collision, false); !errors.Is(err, router.ErrUnownedRoute) {
				t.Fatalf("foreign collision accepted: %v", err)
			}
			collision.PrimaryHostname = "automatic.example.test"
			if _, err := s.Change(ctx, collision, false); !errors.Is(err, router.ErrInvalidRoutePlan) {
				t.Fatalf("planned collision accepted: %v", err)
			}
			created, err := s.Change(ctx, manual, false)
			if err != nil || created.Revision != 1 {
				t.Fatalf("manual registration failed: %v", err)
			}
			manual.ID, manual.Revision = created.ID, created.Revision

			override := ServerChange{ID: "auto-uuid", Mode: "override", PrimaryHostname: "play.example.test",
				Configuration: routepolicy.ServerConfiguration{BackendHost: "192.0.2.7", BackendPort: 25566, AllocationID: 2}}
			overridden, err := s.Change(ctx, override, false)
			if err != nil || overridden.Revision != 1 {
				t.Fatalf("override failed: %v", err)
			}
			if _, err := s.Change(ctx, ServerChange{ID: "auto-uuid", Mode: "override", Revision: overridden.Revision, Configuration: routepolicy.ServerConfiguration{AllocationID: 3}}, false); err == nil {
				t.Fatal("unassigned allocation accepted")
			}
			force := ServerChange{ID: "ignored-uuid", Mode: "override", Configuration: routepolicy.ServerConfiguration{ForceMinecraft: true}}
			if _, err := s.Change(ctx, force, false); err != nil {
				t.Fatalf("force classification failed: %v", err)
			}

			closeDB()
			s, refresh, closeDB := open()
			defer closeDB()
			check := func(host, ip string, port int) {
				t.Helper()
				routes, err := refresh.manager.Routing().Routes(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, route := range routes {
					if route.Hostname == host && route.Backend.Host == ip && route.Backend.Port == port {
						return
					}
				}
				t.Fatal("expected effective route missing")
			}
			check("play.example.test", "192.0.2.7", 25566)
			check("alias.example.test", "192.0.2.10", 25567)
			check("ignored.example.test", "192.0.2.4", 25565)
			// Alternate allocation works without a host override.
			override.Configuration.BackendHost = ""
			override.Revision = overridden.Revision
			next, err := s.Change(ctx, override, false)
			if err != nil {
				t.Fatal(err)
			}
			check("play.example.test", "192.0.2.8", 25566)
			var wg sync.WaitGroup
			results := make(chan error, 3)
			for range 2 {
				wg.Go(func() {
					_, err := s.Change(ctx, ServerChange{Mode: "automatic", ID: "auto-uuid", Revision: next.Revision}, false)
					results <- err
				})
			}
			wg.Go(func() { results <- refresh.Refresh(ctx) })
			wg.Wait()
			close(results)
			conflicts := 0
			for err := range results {
				if errors.Is(err, routepolicy.ErrConflict) {
					conflicts++
				} else if err != nil {
					t.Fatal(err)
				}
			}
			if conflicts != 1 {
				t.Fatal("expected one stale edit conflict")
			}
			check("automatic.example.test", "192.0.2.3", 25565)
			manual.Configuration.Disabled = true
			disabled, err := s.Change(ctx, manual, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Change(ctx, ServerChange{Mode: "delete", ID: manual.ID, Revision: disabled.Revision}, false); err != nil {
				t.Fatal(err)
			}
			routes, err := refresh.manager.Routing().Routes(ctx)
			if err != nil || len(routes) != 2 {
				t.Fatal("manual routes remained after deletion")
			}
			switch engine {
			case "mc-router":
				if mcRoutes["foreign.example.test"] != "192.0.2.50:25565" || len(mcRoutes) != 3 {
					t.Fatal("foreign route lost or stale manual alias remained")
				}
			case "infrared":
				data, err := os.ReadFile(filepath.Join(proxyDir, "other.yml"))
				if err != nil || !reflect.DeepEqual(data, foreign) {
					t.Fatal("foreign configuration altered")
				}
				if _, err := os.Stat(filepath.Join(proxyDir, "pelican-mc-router-"+manual.ID+".yml")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("stale manual proxy file")
				}
			}
		})
	}
}

type serverTestRoutes map[string]string

func (r serverTestRoutes) ListRoutes(context.Context) (map[string]string, error) { return r, nil }
func (r serverTestRoutes) CreateRoute(_ context.Context, hostname, target string) error {
	r[hostname] = target
	return nil
}
func (r serverTestRoutes) DeleteRoute(_ context.Context, hostname string) error {
	delete(r, hostname)
	return nil
}

func managedTestPanel(w http.ResponseWriter, r *http.Request) {
	var data string
	switch r.URL.Path {
	case "/servers":
		data = `[{"attributes":{"id":1,"uuid":"auto-uuid","name":"Automatic","node":1,"egg":1,"allocation":1},
			"relationships":{"allocations":{"data":[{"attributes":{"id":1}},{"attributes":{"id":2}}]}}},
			{"attributes":{"id":2,"uuid":"ignored-uuid","name":"Ignored","node":1,"egg":2,"allocation":3}}]`
	case "/eggs":
		data = `[{"attributes":{"id":1,"tags":["minecraft"]}},{"attributes":{"id":2,"tags":[]}}]`
	case "/nodes/1/allocations":
		data = `[{"attributes":{"id":1,"ip":"192.0.2.3","port":25565}},{"attributes":{"id":2,"ip":"192.0.2.8","port":25568}},{"attributes":{"id":3,"ip":"192.0.2.4","port":25565}}]`
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	var rows []json.RawMessage
	_ = json.Unmarshal([]byte(data), &rows)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": json.RawMessage(data),
		"meta": map[string]any{"pagination": map[string]any{"total": len(rows), "current_page": 1, "total_pages": 1}}})
}

type failingServerStore struct {
	*routepolicy.Store
	fail bool
}

func (s *failingServerStore) Create(ctx context.Context, p routepolicy.Policy) (routepolicy.Policy, error) {
	if s.fail {
		return routepolicy.Policy{}, errors.New("synthetic commit failure")
	}
	return s.Store.Create(ctx, p)
}

func TestServerChangeCompensatesCommitFailure(t *testing.T) {
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "state.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	policies := &failingServerStore{Store: routepolicy.NewStore(db)}
	panel := httptest.NewServer(http.HandlerFunc(managedTestPanel))
	defer panel.Close()
	routes := serverTestRoutes{}
	controller, err := mcrouter.NewController(routes, mcrouter.WithOwnership(mcrouter.NewOwnership(db, "http://proxy.example.test")))
	if err != nil {
		t.Fatal(err)
	}
	sync, err := router.NewSynchronizer(controller)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeSettingsStore{setupComplete: true, settings: settings.Settings{PelicanURL: panel.URL, RouterDomain: "example.test", PelicanAPIKey: "fixture-key"}}
	refresh := NewRefreshTask(store, time.Second, "", New(), sync, NewReconciliationTracker(), nil).WithPolicySource(policies)
	destinations, err := router.NewDestinationPolicy("192.0.2.0/24", "")
	if err != nil {
		t.Fatal(err)
	}
	service := NewManagedServers(refresh, policies, destinations)
	if err := refresh.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	previous, _ := refresh.manager.Routing().Routes(t.Context())
	policies.fail = true
	_, err = service.Change(t.Context(), ServerChange{Mode: "manual", PrimaryHostname: "candidate.example.test", Configuration: routepolicy.ServerConfiguration{Name: "New", BackendHost: "192.0.2.3", BackendPort: 25565}}, false)
	if err == nil {
		t.Fatal("commit failure accepted")
	}
	if len(routes) != 1 || routes["automatic.example.test"] != "192.0.2.3:25565" {
		t.Fatal("candidate routes survived failed commit")
	}
	after, _ := refresh.manager.Routing().Routes(t.Context())
	if !reflect.DeepEqual(previous, after) {
		t.Fatal("failed candidate was published")
	}
	if rows, _ := policies.List(t.Context()); len(rows) != 0 {
		t.Fatal("failed configuration persisted")
	}
}
