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
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations(version TEXT PRIMARY KEY, checksum TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".sql") || f.Name() >= "0019" {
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
