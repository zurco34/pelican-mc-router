package runtime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
)

func recoveryCandidate() ServerChange {
	return ServerChange{
		Mode: "manual", RequestID: "c33ab573-a98e-467f-b26c-284b74bf0ba9", PrimaryHostname: "manual.example.test",
		Aliases: []string{"alias.example.test"}, Configuration: routepolicy.ServerConfiguration{Name: "Independent", BackendHost: "192.0.2.21", BackendPort: 25566},
	}
}

func TestManualPolicyAndSnapshotCommitOrRecoverTogether(t *testing.T) {
	f := newConfigurationFixture(t, "mc-router", false)
	manager := NewManagedServers(f.refresh, f.policies, f.refresh.destinations)
	before := f.refresh.publishedRoutes
	if _, err := f.db.Exec(`CREATE TRIGGER fail_snapshot BEFORE INSERT ON discovery_snapshot BEGIN SELECT RAISE(ABORT,'synthetic snapshot failure'); END`); err != nil {
		t.Fatal(err)
	}
	if result, err := manager.Change(t.Context(), recoveryCandidate(), false); err == nil || result.Status != "" {
		t.Fatal("failed transaction reported success", err)
	}
	policies, err := f.policies.List(t.Context())
	if err != nil || len(policies) != 0 {
		t.Fatal("policy survived failed snapshot transaction", err)
	}
	observed, err := f.observer.ObserveRoutes(t.Context())
	if err != nil || len(observed.Routes) != 2 || observed.Routes["automatic.example.test"] != "192.0.2.3:25565" || observed.Routes["foreign.example.test"] != "192.0.2.99:25565" {
		t.Fatal("backend restoration failed", err)
	}
	if f.refresh.tracker.Snapshot().RecoveryRequired || !reflect.DeepEqual(f.refresh.publishedRoutes, before) {
		t.Fatal("successful compensation did not restore the prior state")
	}
	if _, err := f.db.Exec(`DROP TRIGGER fail_snapshot`); err != nil {
		t.Fatal(err)
	}
	result, err := manager.Change(t.Context(), recoveryCandidate(), false)
	if err != nil || result.Status != "applied" || result.Revision != 1 {
		t.Fatal("retry failed", err)
	}
	if _, err := manager.Change(t.Context(), recoveryCandidate(), false); !errors.Is(err, routepolicy.ErrConflict) {
		t.Fatal("duplicate registration was accepted", err)
	}
	saved, err := f.refresh.loadSavedInventory(t.Context())
	if err != nil || len(saved.Routes) != 3 {
		t.Fatal("committed snapshot missing", err)
	}
}

func TestIndependentManualEditDuringOutage(t *testing.T) {
	for _, engine := range []string{"mc-router", "infrared"} {
		t.Run(engine, func(t *testing.T) {
			f := newConfigurationFixture(t, engine, false)
			manager := NewManagedServers(f.refresh, f.policies, f.refresh.destinations)
			f.mode.Store(1)
			change := recoveryCandidate()
			preview, err := manager.Change(t.Context(), change, true)
			if err != nil || !preview.Degraded || preview.Status != "preview" || len(preview.Routes) != 3 {
				t.Fatal("degraded preview unavailable", err)
			}
			applied, err := manager.Change(t.Context(), change, false)
			if err != nil || !applied.Degraded || applied.Status != "applied" {
				t.Fatal("independent registration failed", err)
			}
			change.ID, change.Revision, change.RequestID = applied.ID, applied.Revision, ""
			change.Configuration.BackendPort++
			if _, err := manager.Change(t.Context(), change, false); err != nil {
				t.Fatal("independent update failed", err)
			}
			saved, err := f.refresh.loadSavedInventory(t.Context())
			if err != nil || !sameUnrelatedRoutes(applied.ID, applied.Routes, saved.Routes) {
				t.Fatal("unrelated routes lost", err)
			}
			change.Revision++
			change.Configuration.LinkedUUID = "auto-uuid"
			if _, err := manager.Change(t.Context(), change, false); err == nil {
				t.Fatal("linked change accepted during outage")
			}
			change.Configuration.LinkedUUID = ""
			change.PrimaryHostname = "automatic.example.test"
			if _, err := manager.Change(t.Context(), change, false); !errors.Is(err, router.ErrInvalidRoutePlan) {
				t.Fatal("cached domain collision accepted", err)
			}
			change.PrimaryHostname = "foreign.example.test"
			if engine == "mc-router" {
				if _, err := manager.Change(t.Context(), change, false); !errors.Is(err, router.ErrUnownedRoute) {
					t.Fatal("foreign domain collision accepted", err)
				}
			}
		})
	}
}

func TestIndependentManualEditWhenPrimaryInitializationFails(t *testing.T) {
	for _, name := range []string{"DNS resolution", "mounted credential"} {
		t.Run(name, func(t *testing.T) {
			f := newConfigurationFixture(t, "mc-router", false)
			if name == "DNS resolution" {
				f.refresh.panelTransport = func(context.Context, string) (http.RoundTripper, error) {
					return nil, &net.DNSError{IsTimeout: true}
				}
			} else {
				active, err := f.settings.Load()
				if err != nil {
					t.Fatal(err)
				}
				active.PelicanAPIKey, active.PelicanSecretName = "", "missing-fixture"
				if err := f.settings.Save(active); err != nil {
					t.Fatal(err)
				}
			}
			manager := NewManagedServers(f.refresh, f.policies, f.refresh.destinations)
			change := recoveryCandidate()
			change.PrimaryHostname = "foreign.example.test"
			if _, err := manager.Change(t.Context(), change, true); !errors.Is(err, router.ErrUnownedRoute) {
				t.Fatal("accepted a foreign route", err)
			}
			change.PrimaryHostname = "automatic.example.test"
			if _, err := manager.Change(t.Context(), change, true); !errors.Is(err, router.ErrInvalidRoutePlan) {
				t.Fatal("accepted a cached hostname collision", err)
			}
			change = recoveryCandidate()
			change.Configuration.BackendHost = "203.0.113.4"
			if _, err := manager.Change(t.Context(), change, false); !errors.Is(err, router.ErrDestinationDenied) {
				t.Fatal("accepted an unauthorized destination", err)
			}
			change = recoveryCandidate()
			change.Configuration.LinkedUUID = "auto-uuid"
			if _, err := manager.Change(t.Context(), change, false); !errors.Is(err, errPrimaryPanelInitialization) {
				t.Fatal("accepted a linked change without the panel", err)
			}
			change = recoveryCandidate()
			preview, err := manager.Change(t.Context(), change, true)
			if err != nil || !preview.Degraded || preview.Status != "preview" {
				t.Fatal("outage preview failed", err)
			}
			applied, err := manager.Change(t.Context(), change, false)
			if err != nil || !applied.Degraded || applied.Status != "applied" || applied.ID != preview.ID {
				t.Fatal("outage registration failed", err)
			}
			change.ID, change.Revision, change.RequestID = applied.ID, applied.Revision, ""
			change.Configuration.BackendPort++
			edited, err := manager.Change(t.Context(), change, false)
			if err != nil || !edited.Degraded || !sameUnrelatedRoutes(edited.ID, applied.Routes, edited.Routes) {
				t.Fatal("outage edit changed unrelated routes", err)
			}
			if _, err := f.db.Exec("UPDATE discovery_snapshot SET scope='incompatible'"); err != nil {
				t.Fatal(err)
			}
			change.Revision = edited.Revision
			if _, err := manager.Change(t.Context(), change, false); !errors.Is(err, ErrInventoryUnavailable) {
				t.Fatal("accepted an incompatible snapshot", err)
			}
		})
	}
}

type interruptedSync struct{ calls int }

func (s *interruptedSync) Sync(context.Context, router.RouteSource) error {
	s.calls++
	return errors.New("synthetic backend interruption")
}

func TestFailedCompensationRequiresRecoveryAcrossRestart(t *testing.T) {
	f := newConfigurationFixture(t, "mc-router", false)
	good := f.refresh.synchronizer
	interrupted := &interruptedSync{}
	f.refresh.synchronizer = interrupted
	manager := NewManagedServers(f.refresh, f.policies, f.refresh.destinations)
	if _, err := manager.Change(t.Context(), recoveryCandidate(), false); !errors.Is(err, ErrRecoveryRequired) || interrupted.calls != 2 {
		t.Fatal("failed compensation was lost", err)
	}
	reopened := NewRefreshTask(f.settings, time.Second, "", New(), good, NewReconciliationTracker(), nil).
		WithPolicySource(f.policies).WithDiscovery(discovery.NewStore(f.db), f.refresh.snapshots)
	if err := reopened.RecoverPending(t.Context()); err != nil || !reopened.tracker.Snapshot().RecoveryRequired {
		t.Fatal("interrupted marker was lost", err)
	}
	reopenedManager := NewManagedServers(reopened, f.policies, f.refresh.destinations)
	if err := reopened.RestoreInventory(t.Context()); err != nil {
		t.Fatal("durable recovery failed", err)
	}
	if reopened.tracker.Snapshot().RecoveryRequired {
		t.Fatal("verified recovery left the pending marker")
	}
	if err := reopened.RecoverPending(t.Context()); err != nil || reopened.tracker.Snapshot().RecoveryRequired {
		t.Fatal("marker not cleared durably", err)
	}
	if result, err := reopenedManager.Change(t.Context(), recoveryCandidate(), false); err != nil || result.Status != "applied" {
		t.Fatal("writes did not resume", err)
	}
}
