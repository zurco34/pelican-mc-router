package dnsmanagement

import (
	"context"
	"database/sql"
	"encoding/base64"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/storage/migrations"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestV210CloudflareMigrationPreservesOwnership(t *testing.T) {
	ctx := t.Context()
	db := databaseBeforeMigration(t, "0019")
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	fixture := "legacy-fixture-token"
	sealed, err := vault.Seal("cloudflare:dns", []byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	zone, id := strings.Repeat("a", 32), strings.Repeat("b", 32)
	document := `{"enabled":true,"zone_id":"` + zone + `","zone_name":"example.test","records":[{"name":"play.example.test","type":"A","content":"192.0.2.8","ttl":300}]}`
	marker := "pelican-mc-router:fixture"
	if _, err := db.ExecContext(ctx, `INSERT INTO dns_configuration VALUES(1,7,?,?,?,'matched',100)`, document, sealed, marker); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO dns_owned_records VALUES(?,?,'A',?)`, zone, "play.example.test", id); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(db); err != nil {
		t.Fatal(err)
	}
	seen := false
	factory := CloudflareFactory(func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		seen = true
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			t.Fatal("database migration contacted provider")
			return nil, nil
		}), nil
	})
	service := New(db, vault, map[string]ProviderFactory{Cloudflare: factory})
	current, err := service.load(ctx, defaultScope)
	if err != nil || seen || current.Revision != 7 || current.marker != marker || current.ciphertext != sealed ||
		current.State != "matched" || current.CheckedAt == nil || current.CheckedAt.Unix() != 100 || len(current.Records) != 1 || !current.Enabled {
		t.Fatal("legacy scope did not survive migration", err)
	}
	ownership, err := service.ownership(ctx, current.Document)
	if err != nil || ownership[recordKey{"play.example.test", "A"}].id != id {
		t.Fatal("legacy ownership did not survive migration", err)
	}
	provider, err := service.providerFor(ctx, current, Cloudflare, Credential{})
	if err != nil || !seen || provider.(*cloudflare).secret != fixture {
		t.Fatal("legacy ciphertext no longer opens", err)
	}
}

func databaseBeforeMigration(t *testing.T, before string) *sql.DB {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations(version TEXT PRIMARY KEY, checksum TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".sql") || f.Name() >= before {
			continue
		}
		data, err := migrations.Files.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES(?)`, f.Name()); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestMigrationPreservesJournalEvidenceForEarlierCandidates(t *testing.T) {
	db := databaseBeforeMigration(t, "0020")
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, `INSERT INTO dns_accounts (id,provider,label) VALUES('default','domeneshop','Fixture')`); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []struct{ id, state string }{{"default", "verification_pending"}, {"ready", "matched"}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO dns_scopes (id,account,document,ownership_marker,state)
 VALUES(?,'default','{}','fixture-marker',?)`, scope.id, scope.state); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO dns_owned_records (scope,name,kind,provider_id,fingerprint)
 VALUES(?,'fixture.test','A','1001','fixture-fingerprint')`, scope.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := sqlite.Migrate(db); err != nil {
		t.Fatal(err)
	}
	s := New(db, nil, nil)
	ops, err := s.pending(ctx, "default")
	if err != nil || len(ops) != 1 || ops[0].action != "legacy" || !ops[0].acknowledged || ops[0].id != "1001" || ops[0].fingerprint != "fixture-fingerprint" {
		t.Fatal("prior verification evidence was lost", err)
	}
	ops, err = s.pending(ctx, "ready")
	if err != nil || len(ops) != 0 {
		t.Fatal("verified records were unnecessarily marked pending", err)
	}
}
