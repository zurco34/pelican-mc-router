package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	routing "github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

type inventoryPolicies []routepolicy.Policy

func (p inventoryPolicies) List(context.Context) ([]routepolicy.Policy, error) { return p, nil }

func cachedManager(t *testing.T, servers []models.MinecraftServer, policies routing.PolicySource) *runtime.Manager {
	t.Helper()
	manager := runtime.New()
	source := &fakeDiscoveryService{servers: servers}
	cache := runtime.NewInventory(source)
	if err := cache.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	source.err = errors.New("unexpected rediscovery")
	service, err := routing.New(cache, "example.test", routing.WithPolicySource(policies))
	if err != nil {
		t.Fatal(err)
	}
	manager.Set(cache, service)
	return manager
}

func TestInventoryPagesAndAuthorization(t *testing.T) {
	manager := cachedManager(t, []models.MinecraftServer{
		{UUID: "a", Identifier: "entry", Name: "<script>alert(1)</script>", BackendIP: "192.0.2.1", BackendPort: 25565},
	}, inventoryPolicies{{ServerUUID: "a", PrimaryHostname: "a.example.test"}})
	tracker := runtime.NewReconciliationTracker()
	tracker.CompleteSuccess()
	setup := &fakeSetupService{completed: true}
	server := NewServer(manager, setup, tracker, http.NotFoundHandler()).WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{}))
	paths := []string{"/dashboard/servers", "/dashboard/servers/a", "/dashboard/routes", "/api/v1/inventory"}
	for _, path := range paths {
		for _, tc := range []struct {
			name   string
			auth   DashboardAuthorizer
			status int
		}{
			{"missing", nil, 503}, {"unauthenticated", fakeDashboardAuthorizer{err: dashboardauth.ErrUnauthenticated}, 401}, {"denied", fakeDashboardAuthorizer{err: dashboardauth.ErrForbidden}, 403}, {"viewer", fakeDashboardAuthorizer{}, 200},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				server.WithManagementAuthorization(tc.auth).Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				if rec.Code != tc.status {
					t.Fatalf("status %d, expected %d", rec.Code, tc.status)
				}
				if rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("private response cacheable")
				}
				if tc.status != 200 {
					if strings.Contains(rec.Body.String(), "a.example.test") {
						t.Fatal("topology exposed on denial")
					}
					return
				}
				if rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), "a.example.test") || !strings.Contains(rec.Body.String(), "25565") {
					t.Fatal("missing inventory or private caching boundary")
				}
				if strings.Contains(rec.Body.String(), "<script>alert(1)</script>") {
					t.Fatal("unescaped server name")
				}
			})
		}
	}
	rec := httptest.NewRecorder()
	server.WithManagementAuthorization(fakeDashboardAuthorizer{}).Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dashboard/servers/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatal("unknown server must return 404")
	}
}

func TestInventoryKeepsServerFactsWhenRoutePlanFails(t *testing.T) {
	manager := cachedManager(t, []models.MinecraftServer{{UUID: "a", Name: "Example", BackendIP: "192.0.2.1", BackendPort: 25565}}, &fakeRoutePolicyStore{err: errors.New("private planner error")})
	tracker := runtime.NewReconciliationTracker()
	setup := &fakeSetupService{completed: true}
	server := NewServer(manager, setup, tracker, http.NotFoundHandler()).WithManagementAuthorization(fakeDashboardAuthorizer{})
	rec := httptest.NewRecorder()
	server.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/inventory", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, expected 200", rec.Code)
	}
	var view dashboard.InventoryView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Available || view.PlanAvailable || len(view.Servers) != 1 || len(view.Routes) != 0 || view.Servers[0].RoutingState != "unknown" {
		t.Fatal("server facts should remain visible without a valid route plan")
	}
	if strings.Contains(rec.Body.String(), "private planner error") {
		t.Fatal("raw planner error leaked")
	}
}

func TestInventoryPlanDispositions(t *testing.T) {
	servers := []models.MinecraftServer{
		{UUID: "a", Name: "First", Identifier: "alpha", NodeID: 9, EggID: 5, AllocationID: 14, BackendIP: "2001:db8::1", BackendPort: 25565},
		{UUID: "b", Name: "Second", BackendIP: "build.example.test", BackendPort: 25566},
		{UUID: "c", Name: "Third", Suspended: true},
	}
	for _, tc := range []struct {
		name     string
		policies routing.PolicySource
		plan     bool
		state    string
	}{
		{"valid", inventoryPolicies{{ServerUUID: "a", PrimaryHostname: "play.example.test", Aliases: []string{"one.example.test", "two.example.test"}}, {ServerUUID: "b", Excluded: true}, {ServerUUID: "c", Excluded: true}}, true, "planned"},
		{"collision", inventoryPolicies{{ServerUUID: "a", Aliases: []string{"second.example.test"}}}, false, "unknown"},
		{"policy lookup failed", &fakeRoutePolicyStore{err: errors.New("internal error")}, false, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := cachedManager(t, servers, tc.policies)
			server := NewServer(manager, &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler())
			view := server.inventoryView(t.Context())
			if !view.Available || view.RefreshedAt.IsZero() || len(view.Servers) != 3 || view.PlanAvailable != tc.plan {
				t.Fatal("unexpected inventory or plan availability")
			}
			row := view.Servers[0]
			if row.RoutingState != tc.state || row.Identifier != "alpha" || row.NodeID != 9 || row.EggID != 5 || row.AllocationID != 14 || row.BackendIP != "2001:db8::1" || row.BackendPort != 25565 {
				t.Fatal("lost server facts")
			}
			if view.Servers[2].RoutingState != "suspended" {
				t.Fatal("suspension must remain visible")
			}
			if !tc.plan {
				if len(view.Routes) != 0 || row.Domain != "" || len(row.Aliases) != 0 {
					t.Fatal("partially validated plan exposed")
				}
				if tc.name == "policy lookup failed" && row.Excluded != nil {
					t.Fatal("unknown policy represented as known")
				}
				return
			}
			if row.Domain != "play.example.test" || len(row.Aliases) != 2 || len(view.Routes) != 3 || view.Routes[0].Hostname != "one.example.test" || view.Routes[0].ServerName != "First" {
				t.Fatal("incorrect primary, alias or route association")
			}
			if view.Servers[1].RoutingState != "excluded" || !view.Servers[2].IsExcluded() {
				t.Fatal("lost policy exclusion")
			}
		})
	}
}

func TestDashboardPrivateFailureStates(t *testing.T) {
	setup := &fakeSetupService{completed: true}
	tracker := runtime.NewReconciliationTracker()
	tracker.CompleteSuccess()
	tracker.CompleteRuntimeBuildFailure()
	manager := cachedManager(t, []models.MinecraftServer{{Name: "Example", UUID: "abc", BackendIP: "192.0.2.5", BackendPort: 25565}}, &fakeRoutePolicyStore{err: errors.New("private failure")})
	server := NewServer(manager, setup, tracker, http.NotFoundHandler()).
		WithManagementAuthorization(fakeDashboardAuthorizer{}).
		WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{})).
		WithOperationalHistory(&fakeOperationalHistoryStore{err: errors.New("private failure")})
	for _, tc := range []struct {
		path, want string
		code       int
	}{
		{"/dashboard", "Activity history is temporarily unavailable", 200},
		{"/dashboard/servers", "Cached inventory may be stale", 200},
		{"/dashboard/servers/abc", "Route plan unavailable", 200},
		{"/dashboard/routes", "Route plan unavailable", 200},
		{"/dashboard/servers/absent", "Server not found", 404},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			server.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			body := rec.Body.String()
			if rec.Code != tc.code || !strings.Contains(body, tc.want) || strings.Contains(body, "private failure") || strings.Contains(body, "No routes are desired") {
				t.Fatal("misleading or unsafe failure state")
			}
			csp := rec.Header().Get("Content-Security-Policy")
			if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
				!strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe-inline") || strings.Count(csp, "sha256-") != 3 {
				t.Fatal("missing dashboard protections")
			}
		})
	}
}

func TestInventoryRequiresCache(t *testing.T) {
	manager := runtime.New()
	manager.Set(&uncachedDiscovery{}, &fakeRoutingService{})
	server := NewServer(manager, &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).WithManagementAuthorization(fakeDashboardAuthorizer{})
	rec := httptest.NewRecorder()
	server.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/inventory", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatal("inventory must require cached facts")
	}
}

type uncachedDiscovery struct{}

func (*uncachedDiscovery) Discover(context.Context) ([]models.MinecraftServer, error) {
	panic("dashboard triggered discovery")
}
