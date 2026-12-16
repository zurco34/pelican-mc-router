package infrared

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

func TestControllerReconcileWritesProxyConfiguration(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()

	controller, err := NewController(Config{
		Directory: directory,
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	route := router.Route{
		ServerID: "server-123",
		Hostname: "atm10.mc.example.com",
		Backend: router.Backend{
			Host: "10.0.0.25",
			Port: 25565,
		},
	}

	err = controller.Reconcile(
		context.Background(),
		[]router.Route{route},
	)
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	path := filepath.Join(directory, "pelican-mc-router-server-123.yml")

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read proxy configuration: %v", err)
	}

	want, err := Render(route)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	if string(got) != string(want) {
		t.Fatalf(
			"proxy configuration =\n%s\nwant:\n%s",
			string(got),
			string(want),
		)
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read proxy directory: %v", err)
	}

	if len(entries) != 1 {
		t.Fatalf(
			"proxy directory contains %d entries, want 1",
			len(entries),
		)
	}

	if entries[0].Name() != "pelican-mc-router-server-123.yml" {
		t.Fatalf(
			"proxy filename = %q, want %q",
			entries[0].Name(),
			"pelican-mc-router-server-123.yml",
		)
	}
}

func TestNewControllerRejectsEmptyDirectory(t *testing.T) {
	t.Parallel()

	_, err := NewController(Config{
		Directory: "   ",
	})
	if !errors.Is(err, errEmptyDirectory) {
		t.Fatalf(
			"NewController() error = %v, want %v",
			err,
			errEmptyDirectory,
		)
	}
}

func TestControllerReconcileRejectsInvalidServerID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		serverID string
		wantErr  error
	}{
		{
			name:     "empty",
			serverID: "",
			wantErr:  errEmptyServerID,
		},
		{
			name:     "current directory",
			serverID: ".",
			wantErr:  errInvalidServerID,
		},
		{
			name:     "parent directory",
			serverID: "..",
			wantErr:  errInvalidServerID,
		},
		{
			name:     "forward slash",
			serverID: "../outside",
			wantErr:  errInvalidServerID,
		},
		{
			name:     "backslash",
			serverID: `..\outside`,
			wantErr:  errInvalidServerID,
		},
		{
			name:     "null byte",
			serverID: "server\x00outside",
			wantErr:  errInvalidServerID,
		},
	}

	for _, test := range tests {
		test := test

		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			controller, err := NewController(Config{
				Directory: t.TempDir(),
			})
			if err != nil {
				t.Fatalf("NewController() error = %v", err)
			}

			route := router.Route{
				ServerID: test.serverID,
				Hostname: "server.mc.example.com",
				Backend: router.Backend{
					Host: "10.0.0.25",
					Port: 25565,
				},
			}

			err = controller.Reconcile(
				context.Background(),
				[]router.Route{route},
			)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf(
					"Reconcile() error = %v, want %v",
					err,
					test.wantErr,
				)
			}
		})
	}
}

func TestControllerReconcileReplacesExistingConfiguration(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()

	controller, err := NewController(Config{
		Directory: directory,
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	path := filepath.Join(directory, "pelican-mc-router-server-123.yml")

	if err := os.WriteFile(path, []byte("old configuration\n"), 0o644); err != nil {
		t.Fatalf("write existing proxy configuration: %v", err)
	}

	route := router.Route{
		ServerID: "server-123",
		Hostname: "updated.mc.example.com",
		Backend: router.Backend{
			Host: "10.0.0.50",
			Port: 25570,
		},
	}

	err = controller.Reconcile(
		context.Background(),
		[]router.Route{route},
	)
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read replaced proxy configuration: %v", err)
	}

	want, err := Render(route)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	if string(got) != string(want) {
		t.Fatalf(
			"replaced proxy configuration =\n%s\nwant:\n%s",
			string(got),
			string(want),
		)
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read proxy directory: %v", err)
	}

	if len(entries) != 1 {
		t.Fatalf(
			"proxy directory contains %d entries, want 1",
			len(entries),
		)
	}

	if entries[0].Name() != "pelican-mc-router-server-123.yml" {
		t.Fatalf(
			"proxy directory entry = %q, want %q",
			entries[0].Name(),
			"pelican-mc-router-server-123.yml",
		)
	}
}

func TestControllerReconcileRemovesStaleProxyConfigurations(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()

	stalePath := filepath.Join(directory, "pelican-mc-router-stale-server.yml")
	if err := os.WriteFile(
		stalePath,
		[]byte("stale configuration\n"),
		0o644,
	); err != nil {
		t.Fatalf("write stale proxy configuration: %v", err)
	}

	unmanagedPath := filepath.Join(directory, "README.txt")
	if err := os.WriteFile(
		unmanagedPath,
		[]byte("# keep this file\n"),
		0o644,
	); err != nil {
		t.Fatalf("write unmanaged file: %v", err)
	}

	controller, err := NewController(Config{
		Directory: directory,
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	route := router.Route{
		ServerID: "active-server",
		Hostname: "active.mc.example.com",
		Backend: router.Backend{
			Host: "10.0.0.25",
			Port: 25565,
		},
	}

	err = controller.Reconcile(
		context.Background(),
		[]router.Route{route},
	)
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if _, err := os.Stat(stalePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(
			"stale proxy configuration still exists; Stat() error = %v",
			err,
		)
	}

	activePath := filepath.Join(directory, "pelican-mc-router-active-server.yml")
	if _, err := os.Stat(activePath); err != nil {
		t.Fatalf("active proxy configuration missing: %v", err)
	}

	if _, err := os.Stat(unmanagedPath); err != nil {
		t.Fatalf("unmanaged file was removed: %v", err)
	}
}

func TestControllerReconcileValidatesAllRoutesBeforeWriting(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	path := filepath.Join(directory, "pelican-mc-router-server-123.yml")

	original := []byte("original configuration\n")

	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatalf("write original proxy configuration: %v", err)
	}

	controller, err := NewController(Config{
		Directory: directory,
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	routes := []router.Route{
		{
			ServerID: "server-123",
			Hostname: "updated.mc.example.com",
			Backend: router.Backend{
				Host: "10.0.0.50",
				Port: 25570,
			},
		},
		{
			ServerID: "",
			Hostname: "invalid.mc.example.com",
			Backend: router.Backend{
				Host: "10.0.0.60",
				Port: 25580,
			},
		},
	}

	err = controller.Reconcile(
		context.Background(),
		routes,
	)
	if !errors.Is(err, errEmptyServerID) {
		t.Fatalf(
			"Reconcile() error = %v, want %v",
			err,
			errEmptyServerID,
		)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read original proxy configuration: %v", err)
	}

	if string(got) != string(original) {
		t.Fatalf(
			"proxy configuration changed after validation failure:\n%s",
			string(got),
		)
	}
}

func TestControllerReconcileRejectsDuplicateServerIDs(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	path := filepath.Join(directory, "pelican-mc-router-server-123.yml")

	original := []byte("original configuration\n")

	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatalf("write original proxy configuration: %v", err)
	}

	controller, err := NewController(Config{
		Directory: directory,
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	routes := []router.Route{
		{
			ServerID: "server-123",
			Hostname: "first.mc.example.com",
			Backend: router.Backend{
				Host: "10.0.0.25",
				Port: 25565,
			},
		},
		{
			ServerID: " server-123 ",
			Hostname: "second.mc.example.com",
			Backend: router.Backend{
				Host: "10.0.0.50",
				Port: 25570,
			},
		},
	}

	err = controller.Reconcile(
		context.Background(),
		routes,
	)
	if !errors.Is(err, errDuplicateServerID) {
		t.Fatalf(
			"Reconcile() error = %v, want %v",
			err,
			errDuplicateServerID,
		)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read original proxy configuration: %v", err)
	}

	if string(got) != string(original) {
		t.Fatalf(
			"proxy configuration changed after duplicate ID:\n%s",
			string(got),
		)
	}
}

func TestControllerReconcileSerializesCalls(t *testing.T) {
	t.Parallel()

	controller, err := NewController(Config{
		Directory: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	controller.mu.Lock()
	locked := true

	t.Cleanup(func() {
		if locked {
			controller.mu.Unlock()
		}
	})

	started := make(chan struct{})
	finished := make(chan error, 1)

	go func() {
		close(started)

		finished <- controller.Reconcile(
			context.Background(),
			nil,
		)
	}()

	<-started

	select {
	case err := <-finished:
		t.Fatalf(
			"Reconcile() completed while controller lock was held; error = %v",
			err,
		)
	case <-time.After(50 * time.Millisecond):
	}

	controller.mu.Unlock()
	locked = false

	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("Reconcile() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Reconcile() did not complete after controller lock was released")
	}
}

func TestControllerReconcileCanceledContextDoesNotModifyConfigurations(
	t *testing.T,
) {
	t.Parallel()

	directory := t.TempDir()
	existingPath := filepath.Join(directory, "pelican-mc-router-existing-server.yml")
	newPath := filepath.Join(directory, "pelican-mc-router-new-server.yml")

	original := []byte("original configuration\n")

	if err := os.WriteFile(existingPath, original, 0o644); err != nil {
		t.Fatalf("write existing proxy configuration: %v", err)
	}

	controller, err := NewController(Config{
		Directory: directory,
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	routes := []router.Route{
		{
			ServerID: "new-server",
			Hostname: "new.mc.example.com",
			Backend: router.Backend{
				Host: "10.0.0.25",
				Port: 25565,
			},
		},
	}

	err = controller.Reconcile(ctx, routes)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf(
			"Reconcile() error = %v, want %v",
			err,
			context.Canceled,
		)
	}

	got, err := os.ReadFile(existingPath)
	if err != nil {
		t.Fatalf("read existing proxy configuration: %v", err)
	}

	if string(got) != string(original) {
		t.Fatalf(
			"existing proxy configuration changed after cancellation:\n%s",
			string(got),
		)
	}

	if _, err := os.Stat(newPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(
			"new proxy configuration exists after cancellation; Stat() error = %v",
			err,
		)
	}
}

func TestControllerReconcilePreservesUnmanagedYAMLConfiguration(
	t *testing.T,
) {
	t.Parallel()

	directory := t.TempDir()
	unmanagedPath := filepath.Join(directory, "manual-proxy.yml")
	unmanaged := []byte("domains: [foreign.example.test]\naddresses: [192.0.2.45:25565]\n")

	if err := os.WriteFile(unmanagedPath, unmanaged, 0o644); err != nil {
		t.Fatalf("write unmanaged proxy configuration: %v", err)
	}

	controller, err := NewController(Config{
		Directory: directory,
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	route := router.Route{
		ServerID: "active-server",
		Hostname: "active.mc.example.com",
		Backend: router.Backend{
			Host: "10.0.0.25",
			Port: 25565,
		},
	}

	err = controller.Reconcile(
		context.Background(),
		[]router.Route{route},
	)
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	got, err := os.ReadFile(unmanagedPath)
	if err != nil {
		t.Fatalf("read unmanaged proxy configuration: %v", err)
	}

	if string(got) != string(unmanaged) {
		t.Fatalf(
			"unmanaged proxy configuration changed:\n%s",
			string(got),
		)
	}
}

func TestControllerReconcileChangesReportsActualFilesystemChanges(
	t *testing.T,
) {
	t.Parallel()

	controller, err := NewController(Config{
		Directory: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}

	route := router.Route{
		ServerID: "server-123",
		Hostname: "survival.mc.example.com",
		Backend: router.Backend{
			Host: "10.0.0.25",
			Port: 25565,
		},
	}

	changed, err := controller.ReconcileChanges(
		context.Background(),
		[]router.Route{route},
	)
	if err != nil {
		t.Fatalf("first ReconcileChanges() error = %v", err)
	}

	if !changed {
		t.Fatal("first ReconcileChanges() changed = false, want true")
	}

	changed, err = controller.ReconcileChanges(
		context.Background(),
		[]router.Route{route},
	)
	if err != nil {
		t.Fatalf("second ReconcileChanges() error = %v", err)
	}

	if changed {
		t.Fatal("second ReconcileChanges() changed = true, want false")
	}

	route.Backend.Port = 25570

	changed, err = controller.ReconcileChanges(
		context.Background(),
		[]router.Route{route},
	)
	if err != nil {
		t.Fatalf("updated ReconcileChanges() error = %v", err)
	}

	if !changed {
		t.Fatal("updated ReconcileChanges() changed = false, want true")
	}
}

func TestManagedAliasesAndForeignWildcardPreflight(t *testing.T) {
	dir := t.TempDir()
	controller, err := NewController(Config{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	route := router.Route{ServerID: "manual-id", Hostname: "play.example.test", Backend: router.Backend{Host: "192.0.2.4", Port: 25565}}
	alias := route
	alias.Hostname = "alias.example.test"
	if err := controller.Reconcile(t.Context(), []router.Route{route, alias}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pelican-mc-router-manual-id.yml")
	before, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(before), "alias.example.test") {
		t.Fatal("alias missing from grouped proxy file")
	}
	foreign := filepath.Join(dir, "unrelated.yml")
	if err := os.WriteFile(foreign, []byte("domains: ['*.other.test']\naddresses: [192.0.2.17:25565]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	alias.Hostname = "duplicate.other.test"
	if err := controller.Reconcile(t.Context(), []router.Route{route, alias}); !errors.Is(err, router.ErrUnownedRoute) {
		t.Fatal("wildcard ownership collision was accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("configuration changed after rejected alias")
	}
}

func TestForeignQuestionWildcardRejectsWholeCandidate(t *testing.T) {
	dir := t.TempDir()
	foreign := []byte("domains: ['play?.example.test']\naddresses: ['192.0.2.99:25565']\n")
	path := filepath.Join(dir, "foreign.yml")
	if err := os.WriteFile(path, foreign, 0644); err != nil {
		t.Fatal(err)
	}
	controller, err := NewController(Config{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	routes := []router.Route{
		{ServerID: "first", Hostname: "safe.example.test", Backend: router.Backend{Host: "192.0.2.2", Port: 25565}},
		{ServerID: "collision", Hostname: "play1.example.test", Backend: router.Backend{Host: "192.0.2.3", Port: 25565}},
	}
	if err := controller.ValidateTransition(t.Context(), nil, routes); !errors.Is(err, router.ErrUnownedRoute) {
		t.Fatal("preview accepted foreign wildcard")
	}
	if err := controller.Reconcile(t.Context(), routes); !errors.Is(err, router.ErrUnownedRoute) {
		t.Fatal("reconcile accepted foreign wildcard")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("rejected plan changed directory")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(foreign) {
		t.Fatal("foreign config changed")
	}
}

func TestInfraredWildcardSemantics(t *testing.T) {
	for _, tc := range []struct {
		pattern, value string
		match          bool
	}{
		{"*.example.test", "a.b.example.test", true}, {"play?.example.test", "play1.example.test", true},
		{"play?.example.test", "play12.example.test", false}, {"?*.example.test", "a.example.test", true},
		{"a*b*c", "axbyc", true}, {"a*b*c", "axc", false}, {"a[1]*", "a[1]test", true},
		{"a?c", "a.c", true}, {"a**b", "ab", true},
	} {
		if got := wildcardMatches(tc.pattern, tc.value); got != tc.match {
			t.Errorf("%q/%q=%v", tc.pattern, tc.value, got)
		}
	}
}

func TestForeignNestedAndExtensionlessConfigurations(t *testing.T) {
	for _, name := range []string{"foreign", "nested/foreign.conf", "nested/pelican-mc-router-other.yml"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("domains: ['play.example.test']\naddresses: ['192.0.2.99:25565']\n"), 0644); err != nil {
				t.Fatal(err)
			}
			controller, err := NewController(Config{Directory: dir})
			if err != nil {
				t.Fatal(err)
			}
			route := router.Route{ServerID: "managed", Hostname: "play.example.test", Backend: router.Backend{Host: "192.0.2.1", Port: 25565}}
			if err := controller.Reconcile(t.Context(), []router.Route{route}); !errors.Is(err, router.ErrUnownedRoute) {
				t.Fatal("foreign recursive ownership collision accepted", err)
			}
		})
	}
}
