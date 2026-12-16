//go:build browser

package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/operationalhistory"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/infrared"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

// Serve the production router on ephemeral loopback ports with synthetic
// inventory. No identity provider, real credentials or proxy are involved.
func TestDashboardBrowser(t *testing.T) {
	servers := []models.MinecraftServer{
		{Name: "Birch Valley", UUID: "864dbf45-39a1-4add-85d6-fd27f9cfdfe4", Identifier: "864dbf45", BackendIP: "192.0.2.15", BackendPort: 25568, NodeID: 2, EggID: 14, AllocationID: 38},
		{Name: "Creative", UUID: "779aa1e8-6442-40aa-aaac-772621319e59", Identifier: "779aa1e8", BackendIP: "build.example.test", BackendPort: 25566, NodeID: 3, EggID: 14, AllocationID: 42},
		{Name: "Ember Isles", UUID: "a42c8bce-d69b-4cef-b1f0-852ff1563622", Identifier: "a42c8bce", BackendIP: "192.0.2.31", BackendPort: 25571, NodeID: 4, EggID: 11, AllocationID: 62, Suspended: true},
		{Name: "Lobby", UUID: "50bb7685-595f-45ba-8a92-7f98a6c7233b", Identifier: "50bb7685", BackendIP: "192.0.2.10", BackendPort: 25565, NodeID: 1, EggID: 14, AllocationID: 7},
		{Name: "Skyblock", UUID: "842b5056-85b9-4548-a748-345f16a23595", Identifier: "842b5056", BackendIP: "2001:db8::24", BackendPort: 25570, NodeID: 4, EggID: 14, AllocationID: 58},
		{Name: "Survival", UUID: "454538f3-04b1-4271-a9ad-ecf7912ce142", Identifier: "454538f3", BackendIP: "192.0.2.15", BackendPort: 25567, NodeID: 2, EggID: 11, AllocationID: 37},
	}
	manager := cachedManager(t, servers, inventoryPolicies{
		{ServerUUID: servers[0].UUID, Aliases: []string{"birch.example.test"}},
		{ServerUUID: servers[1].UUID, Excluded: true},
		{ServerUUID: servers[3].UUID, PrimaryHostname: "play.example.test"},
		{ServerUUID: servers[5].UUID, Aliases: []string{"smp.example.test"}},
	})
	now := time.Now().UTC()
	events := []operationalhistory.Event{
		{OccurredAt: now, Kind: "reconciliation", Outcome: "success", Desired: 6},
		{OccurredAt: now.Add(-5 * time.Minute), Kind: "reconciliation", Outcome: "success", Desired: 6, Created: 1, Changed: true},
		{OccurredAt: now.Add(-10 * time.Minute), Kind: "reconciliation", Outcome: "success", Desired: 5},
		{OccurredAt: now.Add(-15 * time.Minute), Kind: "reconciliation", Outcome: "success", Desired: 5, Updated: 1, Changed: true},
	}
	serve := func(m *runtime.Manager, operator bool) string {
		auth := fakeDashboardAuthorizer{}
		if !operator {
			auth.operatorErr = dashboardauth.ErrForbidden
		}
		setup := &fakeSetupService{completed: true}
		tracker := runtime.NewReconciliationTracker()
		if m.Discovery() != nil {
			tracker.Start()
			tracker.CompleteSuccess(router.ReconciliationResult{Desired: 6})
		}
		server := NewServer(m, setup, tracker, http.NotFoundHandler()).
			WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{Version: "2.0.0-fixture", Revision: "local"})).
			WithManagementAuthorization(auth).WithDashboardAuthorization(auth).
			WithDashboardActions(&fakeDashboardRefresher{}).
			WithOperationalHistory(&fakeOperationalHistoryStore{events: events})
		listener := httptest.NewServer(server.Router())
		t.Cleanup(listener.Close)
		return listener.URL
	}
	script := filepath.Join("..", "..", "..", "tests", "browser", "dashboard.py")
	cmd := exec.CommandContext(t.Context(), "python3", script, serve(manager, true), serve(cachedManager(t, nil, nil), false), serve(runtime.New(), false))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("browser checks: %v", err)
	}
}

type browserRuntimeSettings struct{ url string }

func (s browserRuntimeSettings) IsSetupComplete() (bool, error) { return true, nil }
func (s browserRuntimeSettings) Load() (settings.Settings, error) {
	return settings.Settings{PelicanURL: s.url, PelicanAPIKey: "fixture-key", RouterDomain: "example.test"}, nil
}

func TestManagedServersBrowser(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/servers":
			_, _ = w.Write([]byte(`{"data":[{"attributes":{"id":1,"uuid":"auto-uuid","name":"Automatic","node":1,"egg":1,"allocation":1}},{"attributes":{"id":2,"uuid":"custom-uuid","name":"Custom Minecraft","node":2,"egg":2,"allocation":2}}],"meta":{"pagination":{"total":2,"current_page":1,"total_pages":1}}}`))
		case "/eggs":
			_, _ = w.Write([]byte(`{"data":[{"attributes":{"id":1,"tags":["minecraft"]}},{"attributes":{"id":2,"name":"Paper","tags":[]}}]}`))
		case "/nodes/2/allocations":
			_, _ = w.Write([]byte(`{"data":[{"attributes":{"id":2,"ip":"0.0.0.0","port":25568}}]}`))
		case "/nodes/1/allocations":
			_, _ = w.Write([]byte(`{"data":[{"attributes":{"id":1,"ip":"192.0.2.3","port":25565}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "browser.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	policies := routepolicy.NewStore(db)
	controller, err := infrared.NewController(infrared.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	sync, err := router.NewSynchronizer(controller)
	if err != nil {
		t.Fatal(err)
	}
	manager := runtime.New()
	tracker := runtime.NewReconciliationTracker()
	refresh := runtime.NewRefreshTask(browserRuntimeSettings{panel.URL}, time.Second, "", manager, sync, tracker, nil).WithPolicySource(policies).
		WithDiscovery(discovery.NewStore(db), runtime.NewSnapshotStore(db, "browser-deployment"))
	destinations, err := router.NewDestinationPolicy("192.0.2.0/24", "")
	if err != nil {
		t.Fatal(err)
	}
	servers := runtime.NewManagedServers(refresh, policies, destinations)
	if err := refresh.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup := &fakeSetupService{completed: true}
	serve := func(operator bool) *httptest.Server {
		auth := fakeDashboardAuthorizer{}
		if !operator {
			auth.operatorErr = dashboardauth.ErrForbidden
		}
		return httptest.NewServer(NewServer(manager, setup, tracker, http.NotFoundHandler()).
			WithManagementAuthorization(auth).WithDashboardAuthorization(auth).
			WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{Version: "2.0.0-fixture"})).
			WithManagedServers(servers, refresh).WithDiscovery(refresh).WithDashboardActions(refresh).Router())
	}
	operator, viewer := serve(true), serve(false)
	defer operator.Close()
	defer viewer.Close()
	cmd := exec.CommandContext(t.Context(), "python3", filepath.Join("..", "..", "..", "tests", "browser", "managed_servers.py"), operator.URL, viewer.URL)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	discoveryTest := exec.CommandContext(t.Context(), "python3", filepath.Join("..", "..", "..", "tests", "browser", "discovery.py"), operator.URL, viewer.URL)
	discoveryTest.Stdout, discoveryTest.Stderr = os.Stdout, os.Stderr
	if err := discoveryTest.Run(); err != nil {
		t.Fatal(err)
	}
}
