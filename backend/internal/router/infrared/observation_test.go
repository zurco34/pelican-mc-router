package infrared

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

func TestObserveManagedFilesWithoutWritesOrForeignDisclosure(t *testing.T) {
	dir := t.TempDir()
	c, err := NewController(Config{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	routes := []router.Route{{ServerID: "id", Hostname: "mc.example.test", Backend: router.Backend{Host: "192.0.2.3", Port: 25565}}}
	if err := c.Reconcile(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "foreign.yml"), []byte("domains: [foreign.example.test]\naddresses: ['192.0.2.8:25565']"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, managedProxyPrefix+"id.yml")
	before, _ := os.ReadFile(path)
	got, err := c.ObserveRoutes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "infrared_files" || len(got.Routes) != 1 || got.Routes["mc.example.test"] != "192.0.2.3:25565" {
		t.Fatal("incorrect file observation")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("observation changed file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "foreign.yml"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ObserveRoutes(t.Context()); err == nil {
		t.Fatal("symlink observed as managed file")
	}
}
func TestObservationRejectsBusyController(t *testing.T) {
	c, err := NewController(Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.ObserveRoutes(t.Context()); err == nil {
		t.Fatal("busy controller observation accepted")
	}
}
