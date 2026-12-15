package management

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestOperationalOptionsPersistenceFailureAndInterruptedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "options.db")
	db, err := sqlite.Open(sqlite.Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defaults := Options{DiscoveryIntervalSeconds: 0.5, Monitoring: Monitoring{IntervalSeconds: 60, TimeoutMS: 1000, Concurrency: 2, ExpectedProxyIPs: []string{}, PublicPort: 25565}}
	store := NewStore(db, defaults)
	loaded, revision, _, _, err := store.Load(t.Context())
	if err != nil || loaded.DiscoveryIntervalSeconds != 0.5 {
		t.Fatal("deployment default not preserved")
	}
	if err := store.Mark(t.Context(), "pending"); err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(t.Context(), defaults, revision, func(*sql.Tx) error { return errors.New("synthetic failure") }); err == nil {
		t.Fatal("failed callback committed")
	}
	_, after, state, _, _ := store.Load(t.Context())
	if after != revision || state != "pending" {
		t.Fatal("transaction did not roll back")
	}
	db.Close()
	db, err = sqlite.Open(sqlite.Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewStore(db, defaults)
	if err := store.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, _, state, _, _ = store.Load(t.Context())
	if state != "failed" {
		t.Fatal("interrupted pending attempt not surfaced")
	}
	events, err := store.History(t.Context())
	if err != nil || len(events) != 2 || events[0].State != "failed" {
		t.Fatal("history not durable")
	}
	next := defaults
	next.DiscoveryIntervalSeconds = 12
	if err := store.Commit(t.Context(), next, revision, func(*sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(t.Context(), next, revision, func(*sql.Tx) error { return nil }); !errors.Is(err, ErrConflict) {
		t.Fatal("stale option revision accepted")
	}
}
