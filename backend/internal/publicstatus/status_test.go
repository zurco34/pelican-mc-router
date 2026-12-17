package publicstatus

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestPublicProjectionAndImmediateDisable(t *testing.T) {
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "public.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	count := 12
	uptime := int64(180)
	source := Source(func(context.Context, []Entry) ([]Observation, error) {
		return []Observation{
			{ID: "internal-uuid", Domains: []string{"play.example.test"}, State: "online", CheckedAt: time.Now(), Players: &count, Version: "Fixture", UptimeSeconds: &uptime},
			{ID: "private-uuid", Domains: []string{"private.example.test"}, State: "offline", CheckedAt: time.Now()},
		}, nil
	})
	service := New(db, source)
	if _, ok := service.Page(time.Now()); ok {
		t.Fatal("public status enabled by default")
	}
	input := Settings{Configuration: Configuration{Enabled: true, Title: "Community", Servers: []Entry{{ID: "internal-uuid", Name: "Lobby", Address: "192.0.2.35"}}}}
	if _, err := service.Save(t.Context(), input); !errors.Is(err, ErrInvalid) {
		t.Fatal("IP address could be published")
	}
	input.Servers[0].Address = "private.example.test"
	if _, err := service.Save(t.Context(), input); !errors.Is(err, ErrInvalid) {
		t.Fatal("another server's route could be published")
	}
	input.Servers[0].Address = "play.example.test"
	saved, err := service.Save(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	page, ok := service.Page(time.Now())
	if !ok || len(page.Servers) != 1 || page.Servers[0].State != "online" || page.Servers[0].Players != nil || page.Servers[0].Version != "" || page.Servers[0].UptimeSeconds == nil {
		t.Fatal("public fields leaked or missing")
	}
	stale, _ := service.Page(time.Now().Add(time.Minute))
	if stale.Servers[0].State != "unknown" || stale.Servers[0].UptimeSeconds != nil {
		t.Fatal("stale claims remained public")
	}
	reopened := New(db, source)
	if err := reopened.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	page, ok = reopened.Page(time.Now())
	if !ok || len(page.Servers) != 1 || strings.Contains(page.Servers[0].Name, "uuid") {
		t.Fatal("publication did not survive restart")
	}
	saved.Enabled = false
	if _, err := service.Save(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.Page(time.Now()); ok {
		t.Fatal("disabled page still served")
	}
}

func TestPublicVersionProjection(t *testing.T) {
	now := time.Now()
	config := Configuration{ShowVersion: true, Servers: []Entry{{ID: "fixture", Address: "play.example.test", Name: "Lobby"}}}
	for _, test := range []struct{ sent, want string }{
		{"Paper 1.21.11 (private.example.test 192.0.2.9:25565)", "1.21.11"},
		{"Minecraft 26.1", "26.1"},
		{"24w14a", "24w14a"},
		{"Minecraft 1.21-rc2", "1.21-rc2"},
		{"internal address 192.0.2.9", ""},
		{"secret-user@private.example.test:25565", ""},
	} {
		row := Observation{ID: "fixture", Domains: []string{"play.example.test"}, State: "online", CheckedAt: now, Version: test.sent}
		page := project(config, []Observation{row}, now)
		if len(page.Servers) != 1 || page.Servers[0].Version != test.want {
			t.Errorf("public Minecraft version for %q = %+v, want %q", test.sent, page.Servers, test.want)
		}
	}
}
