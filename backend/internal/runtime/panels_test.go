package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
)

func TestPanelsPreserveIdentityAndIsolateOutages(t *testing.T) {
	for _, backend := range []string{"mc-router", "infrared"} {
		t.Run(backend, func(t *testing.T) {
			f := newConfigurationFixture(t, backend, false)
			var mode atomic.Int32
			secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer synthetic-panel-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if mode.Load() == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if r.URL.Path == "/nodes" {
					fmt.Fprint(w, `{"data":[]}`)
					return
				}
				if r.URL.Path == "/nodes/1/allocations" {
					ip := "192.0.2.30"
					if mode.Load() == 2 {
						ip = "203.0.113.2"
					}
					fmt.Fprintf(w, `{"data":[{"attributes":{"id":1,"ip":%q,"port":25565}}]}`, ip)
					return
				}
				managedTestPanel(w, r)
			}))
			defer secondary.Close()
			store := panels.NewStore(f.db)
			vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
			if err != nil {
				t.Fatal(err)
			}
			f.refresh.WithPanels(store).WithCredentialVault(vault)
			f.refresh.panelTransport = func(_ context.Context, endpoint string) (http.RoundTripper, error) {
				if endpoint != f.panel.URL && endpoint != secondary.URL {
					return nil, management.ErrPanelPolicy
				}
				return http.DefaultTransport, nil
			}
			change := panels.Change{APIKey: "synthetic-panel-key", Connection: panels.Connection{
				Name: "Secondary", URL: secondary.URL, BaseDomain: "secondary.example.test", Enabled: true,
			}}
			if result, err := f.refresh.ChangePanel(t.Context(), change, true, false); err != nil || result.Status != "connection_verified" {
				t.Fatal("panel permission check failed", err)
			}
			if list, _ := store.List(t.Context()); len(list) != 0 {
				t.Fatal("test persisted a configuration")
			}
			mode.Store(2)
			if _, err := f.refresh.ChangePanel(t.Context(), change, false, false); !errors.Is(err, discovery.ErrServerUnresolved) {
				t.Fatal("accepted allocation outside destination policy", err)
			}
			mode.Store(0)
			collision := change
			collision.BaseDomain = "example.test"
			if _, err := f.refresh.ChangePanel(t.Context(), collision, false, false); !errors.Is(err, router.ErrInvalidRoutePlan) {
				t.Fatal("accepted overlapping hostname", err)
			}
			saved, err := f.refresh.ChangePanel(t.Context(), change, false, false)
			if err != nil {
				t.Fatal(err)
			}
			secondaryID := discovery.ScopedServerID(saved.ID, "auto-uuid")
			if got := f.refresh.publishedRoutes; len(got) != 2 || got[0].ServerID != "auto-uuid" || got[1].ServerID != secondaryID {
				t.Fatal("primary identity changed or UUIDs collided", got)
			}
			configurations, err := store.List(t.Context())
			if err != nil || len(configurations) != 1 || configurations[0].Ciphertext == "" ||
				strings.Contains(configurations[0].Ciphertext, change.APIKey) {
				t.Fatal("credentials are missing or plaintext")
			}
			output, err := json.Marshal(configurations)
			if err != nil || strings.Contains(string(output), configurations[0].Ciphertext) {
				t.Fatal("ciphertext appeared in connection view")
			}
			badRotation := panels.Change{Connection: saved.Connection, APIKey: "synthetic-wrong-key"}
			if _, err := f.refresh.ChangePanel(t.Context(), badRotation, false, false); !errors.Is(err, management.ErrPanelAuthentication) {
				t.Fatal("bad credential rotation accepted", err)
			}
			mode.Store(1)
			last := f.refresh.publishedRoutes
			if err := f.refresh.Refresh(t.Context()); err == nil || !reflect.DeepEqual(last, f.refresh.publishedRoutes) {
				t.Fatal("secondary outage lost routes", err)
			}
			report := f.refresh.DiscoveryReport()
			if report.State != "partial" || len(report.Panels) != 2 || report.Panels[1].State != "failed" || report.Panels[1].LastSuccessAt.IsZero() {
				t.Fatal("missing per-panel outage evidence", report.Panels)
			}
			reopened := NewRefreshTask(f.settings, time.Second, "", New(), f.refresh.synchronizer, NewReconciliationTracker(), nil).
				WithPolicySource(f.policies).WithDiscovery(discovery.NewStore(f.db), f.refresh.snapshots).
				WithPanels(store).WithCredentialVault(vault)
			reopened.panelTransport = f.refresh.panelTransport
			reopened.destinations = f.refresh.destinations
			if err := reopened.Refresh(t.Context()); err == nil || !reflect.DeepEqual(last, reopened.publishedRoutes) {
				t.Fatal("restart during outage lost routes", err)
			}
			mode.Store(0)
			manual := recoveryCandidate()
			manager := NewManagedServers(reopened, f.policies, f.refresh.destinations)
			f.mode.Store(1)
			independent, err := manager.Change(t.Context(), manual, false)
			if err != nil || !independent.Degraded || !sameUnrelatedRoutes(independent.ID, reopened.publishedRoutes, last) {
				t.Fatal("primary outage blocked independent registration or changed unrelated routes", err)
			}
			f.mode.Store(0)
			if _, err := manager.Change(t.Context(), ServerChange{Mode: "delete", ID: independent.ID, Revision: independent.Revision}, false); err != nil {
				t.Fatal(err)
			}
			manual.Configuration.LinkedUUID = secondaryID
			if _, err := manager.Change(t.Context(), manual, false); err != nil {
				t.Fatal("could not link scoped secondary UUID", err)
			}
			saved.Enabled = false
			disabled, err := reopened.ChangePanel(t.Context(), panels.Change{Connection: saved.Connection}, false, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(reopened.publishedRoutes) != 1 || reopened.publishedRoutes[0].ServerID != "auto-uuid" {
				t.Fatal("disabling secondary changed unrelated routes", reopened.publishedRoutes)
			}
			if _, err := reopened.ChangePanel(t.Context(), panels.Change{Connection: disabled.Connection}, false, true); !errors.Is(err, panels.ErrInUse) {
				t.Fatal("allowed removing a panel linked to a manual policy", err)
			}
			storedPolicies, err := f.policies.List(t.Context())
			if err != nil || len(storedPolicies) != 1 || storedPolicies[0].Configuration.LinkedUUID != secondaryID {
				t.Fatal("dependent policy lost")
			}
		})
	}
}

func TestPanelCommitFailureRestoresRoutes(t *testing.T) {
	f := newConfigurationFixture(t, "mc-router", false)
	store := panels.NewStore(f.db)
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	f.refresh.WithPanels(store).WithCredentialVault(vault)
	f.refresh.panelTransport = func(context.Context, string) (http.RoundTripper, error) {
		return http.DefaultTransport, nil
	}
	if _, err := f.policies.Create(t.Context(), routepolicy.Policy{ServerUUID: "auto-uuid", PrimaryHostname: "existing.example.test"}); err != nil {
		t.Fatal(err)
	}
	if err := f.refresh.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/nodes" {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		managedTestPanel(w, r)
	}))
	defer secondary.Close()
	before, _ := f.observer.ObserveRoutes(t.Context())
	if _, err := f.db.Exec(`CREATE TRIGGER fail_panel BEFORE INSERT ON pelican_panels BEGIN SELECT RAISE(ABORT,'synthetic panel failure'); END`); err != nil {
		t.Fatal(err)
	}
	change := panels.Change{APIKey: "synthetic-panel-key", Connection: panels.Connection{
		Name: "Secondary", URL: secondary.URL, BaseDomain: "secondary.example.test", Enabled: true,
	}}
	if _, err := f.refresh.ChangePanel(t.Context(), change, false, false); err == nil {
		t.Fatal("failed panel transaction reported success")
	}
	after, _ := f.observer.ObserveRoutes(t.Context())
	if !reflect.DeepEqual(before, after) || f.refresh.tracker.Snapshot().RecoveryRequired {
		t.Fatal("prior owned and foreign routes were not restored")
	}
	if saved, err := store.List(t.Context()); err != nil || len(saved) != 0 {
		t.Fatal("incomplete transaction persisted")
	}
}
