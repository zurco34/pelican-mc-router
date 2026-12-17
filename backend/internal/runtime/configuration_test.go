package runtime

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/infrared"
	"github.com/zurco34/pelican-mc-router/internal/router/mcrouter"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

type configurationFixture struct {
	manager  *ConfigurationManager
	refresh  *RefreshTask
	db       *sql.DB
	panel    *httptest.Server
	options  *management.Store
	settings *settings.Store
	policies *routepolicy.Store
	observer router.RouteObserver
	mode     atomic.Int32
	reads    atomic.Int32
}

func newConfigurationFixture(t *testing.T, engine string, bootstrap bool) *configurationFixture {
	t.Helper()
	f := &configurationFixture{}
	f.panel = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.reads.Add(1)
		if r.Header.Get("Authorization") == "Bearer synthetic-denied-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.mode.Load() == 1 {
			http.Error(w, "synthetic upstream unavailable", 503)
			return
		}
		if r.URL.Path == "/nodes" {
			w.Write([]byte(`{"data":[]}`))
			return
		}
		if f.mode.Load() == 2 && r.URL.Path == "/servers" {
			w.Write([]byte(`{"data":[]}`))
			return
		}
		managedTestPanel(w, r)
	}))
	t.Cleanup(f.panel.Close)
	var err error
	f.db, err = sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "configuration.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Close() })
	f.settings = settings.NewStore(f.db)
	if !bootstrap {
		if err := f.settings.SaveSetup(settings.Settings{PelicanURL: f.panel.URL, PelicanAPIKey: "fixture-legacy-key", RouterDomain: "example.test"}); err != nil {
			t.Fatal(err)
		}
	}
	f.policies = routepolicy.NewStore(f.db)
	var controller router.RouteController
	if engine == "mc-router" {
		controller, err = mcrouter.NewController(serverTestRoutes{"foreign.example.test": "192.0.2.99:25565"}, mcrouter.WithOwnership(mcrouter.NewOwnership(f.db, "http://proxy.example.test")))
	} else {
		controller, err = infrared.NewController(infrared.Config{Directory: t.TempDir()})
	}
	if err != nil {
		t.Fatal(err)
	}
	f.observer = controller.(router.RouteObserver)
	syncer, err := router.NewSynchronizer(controller)
	if err != nil {
		t.Fatal(err)
	}
	f.refresh = NewRefreshTask(f.settings, time.Second, "", New(), syncer, NewReconciliationTracker(), nil).WithPolicySource(f.policies).WithDiscovery(discovery.NewStore(f.db), NewSnapshotStore(f.db, "configuration-fixture")).WithSecretResolver(SecretResolverFunc(func(name string) ([]byte, error) {
		if name != "mounted-fixture-key" {
			return nil, errors.New("unknown fixture reference")
		}
		return []byte("fixture-mounted-key"), nil
	}))
	policy, err := router.NewDestinationPolicy("192.0.2.0/24", "")
	if err != nil {
		t.Fatal(err)
	}
	NewManagedServers(f.refresh, f.policies, policy)
	f.options = management.NewStore(f.db, management.Options{DiscoveryIntervalSeconds: 30, Monitoring: management.Monitoring{IntervalSeconds: 60, TimeoutMS: 1000, Concurrency: 2, ExpectedProxyIPs: []string{}, PublicPort: 25565}})
	factory := pelican.TransportFactory(func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		if endpoint != f.panel.URL {
			return nil, management.ErrPanelPolicy
		}
		return http.DefaultTransport.(*http.Transport).Clone(), nil
	})
	f.manager = NewConfigurationManager(f.refresh, f.settings, f.policies, discovery.NewStore(f.db), f.options, factory, nil)
	if err := f.refresh.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *configurationFixture) change(t *testing.T) management.Change {
	t.Helper()
	snapshot, err := f.manager.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return management.Change{Revision: snapshot.Revision, Configuration: snapshot.Configuration}
}
func TestConfigurationPreviewImportAndRollbackOnBothBackends(t *testing.T) {
	for _, engine := range []string{"mc-router", "infrared"} {
		t.Run(engine, func(t *testing.T) {
			f := newConfigurationFixture(t, engine, false)
			change := f.change(t)
			change.Configuration.RouterDomain = "new.example.test"
			change.Configuration.Options.DiscoveryIntervalSeconds = 12
			change.Configuration.Servers = append(change.Configuration.Servers, management.Server{ID: "manual-import", PrimaryHostname: "manual.example.test", Aliases: []string{"alias.example.test"}, Configuration: &routepolicy.ServerConfiguration{Manual: true, Name: "Imported", BackendHost: "192.0.2.10", BackendPort: 25566}})
			before, err := f.observer.ObserveRoutes(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			preview, err := f.manager.Change(t.Context(), change, true, false)
			if err != nil || preview.RouteCount != 3 {
				t.Fatalf("preview: %v", err)
			}
			after, _ := f.observer.ObserveRoutes(t.Context())
			if !reflect.DeepEqual(before, after) {
				t.Fatal("preview mutated backend")
			}
			if s, _ := f.settings.Load(); s.RouterDomain != "example.test" {
				t.Fatal("preview changed settings")
			}
			change.PreviewToken = preview.PreviewToken
			applied, err := f.manager.Change(t.Context(), change, false, false)
			if err != nil || applied.Status != "applied" || !applied.RecoverySnapshot {
				t.Fatalf("apply: %v", err)
			}
			snapshot, err := f.manager.Snapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Configuration.RouterDomain != "new.example.test" || snapshot.Configuration.Options.DiscoveryIntervalSeconds != 12 || len(snapshot.Configuration.Servers) != 1 || snapshot.Status != "applied" {
				t.Fatal("complete document not committed")
			}
			raw, _ := json.Marshal(snapshot)
			for _, secret := range []string{"fixture-legacy-key", "mounted-fixture-key", "fixture-mounted-key"} {
				if strings.Contains(string(raw), secret) {
					t.Fatal("secret exposed")
				}
			}
			if _, err := f.manager.Change(t.Context(), change, false, false); !errors.Is(err, management.ErrConflict) {
				t.Fatal("stale revision accepted")
			}
			if err := f.refresh.Refresh(t.Context()); err != nil {
				t.Fatal(err)
			}
			routes, err := f.refresh.manager.Routing().Routes(t.Context())
			if err != nil || len(routes) != 3 {
				t.Fatal("imported registration lost after refresh")
			}
			observed, _ := f.observer.ObserveRoutes(t.Context())
			if engine == "mc-router" && observed.Routes["foreign.example.test"] != "192.0.2.99:25565" {
				t.Fatal("foreign route changed")
			}
			// A transaction failure after synchronization must restore the last plan.
			candidate := f.change(t)
			candidate.Configuration.RouterDomain = "failed.example.test"
			next, err := f.manager.Change(t.Context(), candidate, true, false)
			if err != nil {
				t.Fatal(err)
			}
			candidate.PreviewToken = next.PreviewToken
			if _, err := f.db.Exec(`CREATE TRIGGER refuse_management_commit BEFORE UPDATE ON management_configuration WHEN NEW.state='applied' BEGIN SELECT RAISE(ABORT,'synthetic failure'); END;`); err != nil {
				t.Fatal(err)
			}
			before, _ = f.observer.ObserveRoutes(t.Context())
			if _, err := f.manager.Change(t.Context(), candidate, false, false); err == nil {
				t.Fatal("failed transaction reported success")
			}
			after, _ = f.observer.ObserveRoutes(t.Context())
			if !reflect.DeepEqual(before, after) {
				t.Fatal("failed commit did not compensate routes")
			}
			snapshot, _ = f.manager.Snapshot(t.Context())
			if snapshot.Configuration.RouterDomain != "new.example.test" || snapshot.Status != "failed" {
				t.Fatal("failed settings published")
			}
			history, err := f.manager.History(t.Context())
			if err != nil || len(history) < 4 || history[0].State != "failed" {
				t.Fatal("configuration history missing")
			}
		})
	}
}
func TestConfigurationRequiresFreshPreviewAndCompleteDiscovery(t *testing.T) {
	f := newConfigurationFixture(t, "mc-router", false)
	change := f.change(t)
	change.Configuration.RouterDomain = "next.example.test"
	if _, err := f.manager.Change(t.Context(), change, false, false); !errors.Is(err, management.ErrPreview) {
		t.Fatal("unpreviewed apply accepted")
	}
	preview, err := f.manager.Change(t.Context(), change, true, false)
	if err != nil {
		t.Fatal(err)
	}
	change.PreviewToken = preview.PreviewToken
	change.Configuration.RouterDomain = "different.example.test"
	if _, err := f.manager.Change(t.Context(), change, false, false); !errors.Is(err, management.ErrPreview) {
		t.Fatal("edited preview accepted")
	}
	f.mode.Store(2)
	if _, err := f.manager.Change(t.Context(), change, true, false); err == nil {
		t.Fatal("incomplete discovery accepted")
	}
	f.mode.Store(1)
	if _, err := f.manager.Change(t.Context(), change, true, false); err == nil {
		t.Fatal("panel outage accepted")
	}
	active, _ := f.settings.Load()
	if active.RouterDomain != "example.test" {
		t.Fatal("failure changed active configuration")
	}
}
func TestBrowserSetupUsesPendingSecretReferenceAndLocksAfterActivation(t *testing.T) {
	f := newConfigurationFixture(t, "infrared", true)
	change := f.change(t)
	change.Configuration.PanelURL = f.panel.URL
	change.Configuration.RouterDomain = "example.test"
	change.PelicanSecretName = "mounted-fixture-key"
	preview, err := f.manager.Change(t.Context(), change, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if complete, _ := f.settings.IsSetupComplete(); complete {
		t.Fatal("preview activated setup")
	}
	change.PreviewToken = preview.PreviewToken
	if _, err := f.manager.Change(t.Context(), change, false, true); err != nil {
		t.Fatal(err)
	}
	active, err := f.settings.Load()
	if err != nil || active.PelicanSecretName != "mounted-fixture-key" || active.PelicanAPIKey != "" {
		t.Fatal("mounted credential architecture lost")
	}
	if complete, _ := f.settings.IsSetupComplete(); !complete {
		t.Fatal("setup not active")
	}
	if _, err := f.manager.Change(t.Context(), change, false, true); err == nil {
		t.Fatal("bootstrap replay accepted")
	}
	var pending int
	if err := f.db.QueryRow("SELECT count(*) FROM pending_setup").Scan(&pending); err != nil || pending != 0 {
		t.Fatal("pending setup not promoted atomically")
	}
}
func TestConfigurationChangesSerializeAndInvalidDestinationsFail(t *testing.T) {
	f := newConfigurationFixture(t, "mc-router", false)
	change := f.change(t)
	change.Configuration.Options.DiscoveryIntervalSeconds = 20
	preview, err := f.manager.Change(t.Context(), change, true, false)
	if err != nil {
		t.Fatal(err)
	}
	change.PreviewToken = preview.PreviewToken
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { _, err := f.manager.Change(t.Context(), change, false, false); results <- err })
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, management.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("concurrent settings changes were not serialized")
	}
	bad := f.change(t)
	bad.Configuration.Servers = append(bad.Configuration.Servers, management.Server{ID: "manual-denied", PrimaryHostname: "denied.example.test", Aliases: []string{}, Configuration: &routepolicy.ServerConfiguration{Manual: true, Name: "Denied", BackendHost: "169.254.169.254", BackendPort: 80}})
	if _, err := f.manager.Change(t.Context(), bad, true, false); !errors.Is(err, router.ErrDestinationDenied) {
		t.Fatal("manual destination policy bypassed")
	}
	bad = f.change(t)
	bad.Configuration.PanelURL = "https://unauthorized.example.test/api/application"
	if _, err := f.manager.Change(t.Context(), bad, true, false); !errors.Is(err, management.ErrPanelPolicy) {
		t.Fatal("panel policy bypassed")
	}
}

func TestEncryptedBootstrapAndFailedCredentialRotationKeepWorkingConnection(t *testing.T) {
	f := newConfigurationFixture(t, "mc-router", true)
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	f.refresh.WithCredentialVault(vault)
	change := f.change(t)
	change.Configuration.PanelURL = f.panel.URL
	change.Configuration.RouterDomain = "mc.example.test"
	change.PelicanAPIKey = "synthetic-first-key"
	if err := f.manager.TestPanel(t.Context(), change); err != nil {
		t.Fatal(err)
	}
	preview, err := f.manager.Change(t.Context(), change, true, true)
	if err != nil {
		t.Fatal(err)
	}
	change.PreviewToken = preview.PreviewToken
	if _, err := f.manager.Change(t.Context(), change, false, true); err != nil {
		t.Fatal(err)
	}
	active, err := f.settings.Load()
	if err != nil || active.PelicanAPIKey != "" || active.PelicanSecretName != "" || active.PelicanCiphertext == "" || strings.Contains(active.PelicanCiphertext, change.PelicanAPIKey) {
		t.Fatal("credential was not persisted exclusively as ciphertext", err)
	}
	if err := f.refresh.Refresh(t.Context()); err != nil {
		t.Fatal("encrypted credential not usable from SQLite", err)
	}
	snapshot, err := f.manager.Snapshot(t.Context())
	exported, _ := json.Marshal(snapshot)
	if err != nil || !snapshot.CredentialConfigured || strings.Contains(string(exported), change.PelicanAPIKey) || strings.Contains(string(exported), active.PelicanCiphertext) {
		t.Fatal("credential appeared in the readable configuration", err)
	}
	change = f.change(t)
	change.PelicanAPIKey = "synthetic-denied-key"
	if err := f.manager.TestPanel(t.Context(), change); !errors.Is(err, management.ErrPanelAuthentication) {
		t.Fatal("failed credentials were not identified", err)
	}
	if _, err := f.manager.Change(t.Context(), change, true, false); err == nil {
		t.Fatal("invalid replacement accepted")
	}
	after, err := f.settings.Load()
	if err != nil || after != active {
		t.Fatal("failed replacement changed durable configuration", err)
	}
}
