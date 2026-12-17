package monitoring

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func BenchmarkHistoryThirtyDays(b *testing.B) {
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(b.TempDir(), "history.db")})
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	store, err := NewHistoryStore(db, 30)
	if err != nil {
		b.Fatal(err)
	}
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	const storedBuckets = 250000
	const bucketsPerServer = 8640
	_, err = db.ExecContext(b.Context(), `WITH RECURSIVE seq(n) AS (
	    VALUES(0) UNION ALL SELECT n+1 FROM seq WHERE n+1 < ?
	)
	INSERT INTO monitoring_buckets (server_id,bucket,online,players_sum,players_samples,latency_sum,latency_samples)
	SELECT 'fixture-' || (n/?), ?-(n%?)*300,1,6,1,24,1 FROM seq`,
		storedBuckets, bucketsPerServer, now.Unix(), bucketsPerServer)
	if err != nil {
		b.Fatal(err)
	}
	var pages, pageSize int64
	if err := db.QueryRowContext(b.Context(), "PRAGMA page_count").Scan(&pages); err != nil {
		b.Fatal(err)
	}
	if err := db.QueryRowContext(b.Context(), "PRAGMA page_size").Scan(&pageSize); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		report, err := store.History(b.Context(), "fixture-0", "30d", "", time.Minute, now)
		if err != nil || len(report.Points) != 121 || report.Points[120].Online != 1 {
			b.Fatal("unexpected history window", err)
		}
	}
	b.ReportMetric(float64(pages*pageSize), "sqlite-bytes")
	b.ReportMetric(storedBuckets, "stored-buckets")
}
