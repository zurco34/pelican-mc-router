package main

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func recoveryFixture(t *testing.T) (string, *sql.DB) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "source?#.db")
	// Use the same URI escaping as the command for literal special characters.
	if err := os.WriteFile(source, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	// sql.Open interprets a plain path literally unless it begins with file:.
	uri := url.URL{Scheme: "file", Path: source}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; CREATE TABLE example(value TEXT); INSERT INTO example VALUES ('committed-wal-row')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return source, db
}

func TestSnapshotIncludesCommittedWALAndRestoresPrivately(t *testing.T) {
	source, writer := recoveryFixture(t)
	if info, err := os.Stat(source + "-wal"); err != nil || info.Size() == 0 {
		t.Fatal("fixture must have uncheckpointed WAL frames")
	}
	target := filepath.Join(t.TempDir(), "backup", "router.db")
	if err := copyDatabase(source, target); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	// The standalone backup must not depend on source or source sidecars.
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored.db")
	if err := copyDatabase(target, restored); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{target, restored} {
		db, err := openDatabase(path, false)
		if err != nil {
			t.Fatal(err)
		}
		var value string
		if err := db.QueryRow(`SELECT value FROM example`).Scan(&value); err != nil || value != "committed-wal-row" {
			t.Fatal("snapshot lost committed data", err)
		}
		db.Close()
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("snapshot permissions must be 0600")
		}
	}
	if err := compact(restored); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryRefusesInvalidSourcesAndExistingTargets(t *testing.T) {
	source, writer := recoveryFixture(t)
	writer.Close()
	dir := t.TempDir()
	corrupt := filepath.Join(dir, "corrupt.db")
	if err := os.WriteFile(corrupt, []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", filepath.Join(dir, "missing.db"), corrupt, link, dir} {
		if err := integrity(path); err == nil {
			t.Fatalf("accepted invalid integrity source %q", path)
		}
		if err := compact(path); err == nil {
			t.Fatalf("accepted invalid compact source %q", path)
		}
		target := filepath.Join(dir, "unused.db")
		if err := copyDatabase(path, target); err == nil {
			t.Fatal("accepted invalid backup source")
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatal("failed copy left a target")
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.db")); !os.IsNotExist(err) {
		t.Fatal("missing source was created")
	}
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := copyDatabase(source, source); err == nil {
		t.Fatal("overwrote source")
	}
	if err := copyDatabase(source, corrupt); err == nil {
		t.Fatal("overwrote target")
	}
	if err := copyDatabase(source, link); err == nil {
		t.Fatal("followed target symlink")
	}
	after, err := os.ReadFile(source)
	if err != nil || string(after) != string(before) {
		t.Fatal("recovery changed source")
	}
}
