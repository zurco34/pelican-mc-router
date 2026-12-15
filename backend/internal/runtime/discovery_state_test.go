package runtime

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/mcrouter"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestDiscoverySurvivesPartialFailureAndRestartThenConfirmsDeletion(t *testing.T) {
	var failure atomic.Int32
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode := failure.Load()
		switch {
		case mode == 1 && r.URL.Path == "/nodes/1/allocations":
			http.Error(w, "synthetic error", 503)
			return
		case mode == 2:
			http.Error(w, "synthetic outage", 503)
			return
		case mode == 3 && r.URL.Path == "/servers":
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		case mode == 4 && r.URL.Path == "/servers":
			_, _ = w.Write([]byte(`{"data":[],"meta":{"pagination":{"current_page":1,"total_pages":1,"total":0}}}`))
			return
		}
		managedTestPanel(w, r)
	}))
	defer panel.Close()
	dbPath := filepath.Join(t.TempDir(), "persisted.db")
	routes := serverTestRoutes{"foreign.example.test": "192.0.2.90:25565"}
	open := func() (*RefreshTask, func()) {
		t.Helper()
		db, err := sqlite.Open(sqlite.Config{Path: dbPath})
		if err != nil {
			t.Fatal(err)
		}
		policies := routepolicy.NewStore(db)
		controller, err := mcrouter.NewController(routes, mcrouter.WithOwnership(mcrouter.NewOwnership(db, "http://proxy.example.test")))
		if err != nil {
			t.Fatal(err)
		}
		sync, err := router.NewSynchronizer(controller)
		if err != nil {
			t.Fatal(err)
		}
		store := &fakeSettingsStore{setupComplete: true, settings: settings.Settings{PelicanURL: panel.URL, RouterDomain: "example.test", PelicanAPIKey: "fixture-key"}}
		refresh := NewRefreshTask(store, time.Second, "", New(), sync, NewReconciliationTracker(), nil).WithPolicySource(policies).
			WithDiscovery(discovery.NewStore(db), NewSnapshotStore(db, "deployment"))
		return refresh, func() { db.Close() }
	}
	refresh, closeDB := open()
	if err := refresh.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	initial := refresh.DiscoveryReport()
	if initial.State != "complete" || initial.LastCompleteAt.IsZero() {
		t.Fatal("missing complete discovery evidence")
	}
	failure.Store(1)
	closeDB()
	refresh, closeDB = open()
	// Partial startup must seed its candidate before synchronization, even
	// if the routing backend also lost its derived configuration.
	delete(routes, "automatic.example.test")
	if err := refresh.Refresh(t.Context()); err == nil {
		t.Fatal("partial discovery should degrade readiness")
	}
	if report := refresh.DiscoveryReport(); report.State != "partial" || !report.LastCompleteAt.Equal(initial.LastCompleteAt) {
		t.Fatal("partial discovery erased last complete timestamp")
	}
	if routes["automatic.example.test"] != "192.0.2.3:25565" {
		t.Fatal("node failure during restart lost the saved route")
	}
	closeDB()
	failure.Store(2)
	refresh, closeDB = open()
	defer closeDB()
	if err := refresh.Refresh(t.Context()); err == nil {
		t.Fatal("upstream outage unexpectedly succeeded")
	}
	// Emulate a restarted backend whose derived configuration was lost.
	delete(routes, "automatic.example.test")
	if err := refresh.RestoreInventory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if routes["automatic.example.test"] != "192.0.2.3:25565" {
		t.Fatal("persisted routes were not restored")
	}
	servers, _, err := refresh.manager.Discovery().(*Inventory).Snapshot()
	if err != nil || len(servers) != 1 || !servers[0].Stale {
		t.Fatal("restored facts should be stale")
	}
	if report := refresh.DiscoveryReport(); report.State != "failed" || report.Reason != "restored_snapshot" {
		t.Fatal("restoration misrepresented freshness")
	}
	failure.Store(3)
	if err := refresh.Refresh(t.Context()); err == nil {
		t.Fatal("unconfirmed list should be partial")
	}
	if routes["automatic.example.test"] == "" {
		t.Fatal("missing pagination metadata implied deletion")
	}
	failure.Store(4)
	if err := refresh.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, exists := routes["automatic.example.test"]; exists {
		t.Fatal("complete listing did not remove confirmed deletion")
	}
	if routes["foreign.example.test"] != "192.0.2.90:25565" {
		t.Fatal("foreign route changed")
	}
	cfg, err := refresh.DiscoverySettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.EggIDs = []int{1}
	if _, err := refresh.ConfigureDiscovery(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := refresh.RestoreInventory(t.Context()); err == nil {
		t.Fatal("snapshot from prior rule revision was restored")
	}

}

func TestSnapshotRevisionAndDeploymentBoundaries(t *testing.T) {
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "snapshot.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	snapshot := NewSnapshotStore(db, "one-deployment")
	saved := SavedInventory{Fingerprint: "original", Report: discovery.Report{State: "complete"}}
	if err := snapshot.Save(t.Context(), "settings-scope", saved); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSnapshotStore(db, "different-deployment").Load(t.Context(), "settings-scope"); err == nil {
		t.Fatal("snapshot crossed backend or network policy boundary")
	}
	if _, err := snapshot.Load(t.Context(), "other-panel"); err == nil {
		t.Fatal("snapshot crossed panel settings boundary")
	}
	cfg := discovery.NewStore(db)
	original, err := cfg.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	original.EggIDs = []int{18}
	updated, err := cfg.Save(t.Context(), original)
	if err != nil || updated.Revision != original.Revision+1 {
		t.Fatal("rules not revisioned")
	}
	if _, err := cfg.Save(t.Context(), original); !errors.Is(err, discovery.ErrConfigurationConflict) {
		t.Fatal("stale configuration write accepted")
	}
}
