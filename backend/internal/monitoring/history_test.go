package monitoring

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestHistoryAggregatesObservationsAndGaps(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "history.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := NewHistoryStore(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	players, latency := 4, int64(25)
	batch := []Result{
		{ID: "fixture", fingerprint: "unchanged", State: "online", CheckedAt: base, Players: &players, LatencyMS: &latency},
		{ID: "fixture", fingerprint: "unchanged", State: "offline", CheckedAt: base.Add(time.Minute), RouteState: "mismatch"},
		{ID: "fixture", fingerprint: "unchanged", State: "offline", CheckedAt: base.Add(2 * time.Minute)},
		{ID: "fixture", fingerprint: "unchanged", State: "unknown", CheckedAt: base.Add(3 * time.Minute), Reason: "cycle_timeout"},
		{ID: "fixture", fingerprint: "unchanged", State: "online", CheckedAt: base.Add(10 * time.Minute)},
		{ID: "fixture", fingerprint: "unchanged", State: "online", CheckedAt: base.Add(11 * time.Minute)},
		{ID: "retired", fingerprint: "unchanged", State: "offline", CheckedAt: base.Add(-48 * time.Hour)},
	}
	now := base.Add(11 * time.Minute)
	if err := store.record(ctx, batch, time.Minute, now); err != nil {
		t.Fatal(err)
	}
	if err := store.record(ctx, batch[:6], time.Minute, now); err != nil {
		t.Fatal(err)
	}
	report, err := store.History(ctx, "fixture", "1h", "unchanged", time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	found, gap := false, false
	for _, p := range report.Points {
		if p.From.Equal(base) {
			found = true
			if p.Online != 1 || p.Offline != 2 || p.Unknown != 0 || p.OutageSeconds != 60 || p.RoutingFailures != 1 ||
				p.Players == nil || *p.Players != 4 || p.Availability == nil || *p.Availability < 33 || *p.Availability > 34 {
				t.Fatalf("wrong aggregate: %+v", p)
			}
		}
		if p.From.Equal(base.Add(5*time.Minute)) && p.Availability == nil {
			gap = true
		}
	}
	if !found || !gap || report.UptimeSeconds == nil || *report.UptimeSeconds != 60 || report.LastFailure == nil || report.LastSuccess == nil {
		t.Fatal("uptime, gap or last observations incorrect")
	}
	stale, err := store.History(ctx, "fixture", "24h", "unchanged", time.Minute, now.Add(5*time.Minute))
	if err != nil || stale.UptimeSeconds != nil {
		t.Fatal("stale check claimed uptime", err)
	}
	changed, err := store.History(ctx, "fixture", "7d", "changed", time.Minute, now)
	if err != nil || changed.LastSuccess != nil {
		t.Fatal("changed address retained live timestamps", err)
	}
	if err := store.RecordOperational(ctx, now, true, true); err != nil {
		t.Fatal(err)
	}
	global, err := store.History(ctx, "", "30d", "", time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	p := global.Points[len(global.Points)-1]
	if p.RoutingFailures != 1 || p.DiscoveryFailures != 1 || p.Online != 0 {
		t.Fatal("incorrect global incident count")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM monitoring_buckets WHERE server_id='retired'").Scan(&count); err != nil || count != 0 {
		t.Fatal("retention did not prune", err)
	}
	if _, err := store.History(ctx, "", "90d", "", time.Minute, now); !errors.Is(err, ErrHistoryRange) {
		t.Fatal("unbounded range accepted", err)
	}
}
