package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/infrared"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
	"github.com/zurco34/pelican-mc-router/pkg/config"
)

func TestMonitoringUsesCachedInventoryAndPreservesRoutesForBlockedProbes(t *testing.T) {
	var reads atomic.Int32
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		switch r.URL.Path {
		case "/servers":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"attributes": map[string]any{"uuid": "synthetic", "name": "Survival", "node": 1, "egg": 1, "allocation": 1}}}, "meta": map[string]any{"pagination": map[string]int{"current_page": 1, "total_pages": 1, "total": 1}}})
		case "/eggs":
			w.Write([]byte(`{"data":[{"attributes":{"id":1,"tags":["minecraft"]}}]}`))
		case "/nodes/1/allocations":
			w.Write([]byte(`{"data":[{"attributes":{"id":1,"ip":"192.0.2.3","port":25565}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "monitor.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := settings.NewStore(db)
	if err := store.SaveSetup(settings.Settings{PelicanURL: panel.URL, PelicanAPIKey: "fixture-key", RouterDomain: "example.test"}); err != nil {
		t.Fatal(err)
	}
	controller, err := infrared.NewController(infrared.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	syncer, err := router.NewSynchronizer(controller)
	if err != nil {
		t.Fatal(err)
	}
	refresh := runtime.NewRefreshTask(store, time.Second, "", runtime.New(), syncer, runtime.NewReconciliationTracker(), nil).WithPolicySource(routepolicy.NewStore(db)).WithDiscovery(discovery.NewStore(db), runtime.NewSnapshotStore(db, "fixture"))
	if err := refresh.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	count := reads.Load()
	manual, err := router.NewDestinationPolicy("", "")
	if err != nil {
		t.Fatal(err)
	}
	monitor, err := newMonitoring(config.MonitoringConfig{Interval: time.Minute, Timeout: 100 * time.Millisecond, Concurrency: 1, PublicPort: 25565}, refresh, controller, manual, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := monitor.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	report := monitor.Snapshot(t.Context())
	if reads.Load() != count || len(report.Results) != 1 || report.Results[0].Reason != "policy_denied" || report.Results[0].RouteState != "matched" {
		t.Fatal("monitoring crossed discovery or routing boundaries")
	}
	// A direct monitoring consumer can render unknown without initiating a probe.
	_ = monitoring.Export(report)
	input, err := refresh.MonitoringSnapshot(context.Background())
	if err != nil || len(input.Routes) != 1 {
		t.Fatal("monitoring removed desired route")
	}
}
