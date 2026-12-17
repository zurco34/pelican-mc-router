//go:build browser

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/actionhistory"
	"github.com/zurco34/pelican-mc-router/internal/bootstrap"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/dnsmanagement"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/notifications"
	"github.com/zurco34/pelican-mc-router/internal/operationalhistory"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/publicstatus"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/infrared"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/internal/setup"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
)

func TestManagementBrowser(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/nodes":
			w.Write([]byte(`{"data":[]}`))
		case "/servers":
			w.Write([]byte(`{"data":[{"attributes":{"uuid":"auto-uuid","name":"Automatic","node":1,"egg":1,"allocation":1}}],"meta":{"pagination":{"current_page":1,"total_pages":1,"total":1}}}`))
		case "/eggs":
			w.Write([]byte(`{"data":[{"attributes":{"id":1,"tags":["minecraft"]}}]}`))
		case "/nodes/1/allocations":
			w.Write([]byte(`{"data":[{"attributes":{"id":1,"ip":"192.0.2.3","port":25565}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer panel.Close()
	secondary := httptest.NewServer(panel.Config.Handler)
	defer secondary.Close()
	path := filepath.Join(t.TempDir(), "management.db")
	db, err := sqlite.Open(sqlite.Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := settings.NewStore(db)
	policies := routepolicy.NewStore(db)
	rules := discovery.NewStore(db)
	options := management.NewStore(db, management.Options{DiscoveryIntervalSeconds: 30, Monitoring: management.Monitoring{IntervalSeconds: 60, TimeoutMS: 1000, Concurrency: 2, ExpectedProxyIPs: []string{}, PublicPort: 25565}})
	controller, err := infrared.NewController(infrared.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	syncer, err := router.NewSynchronizer(controller)
	if err != nil {
		t.Fatal(err)
	}
	tracker := runtime.NewReconciliationTracker()
	manager := runtime.New()
	history := operationalhistory.NewStore(db)
	actions := actionhistory.NewStore(db)
	refresh := runtime.NewRefreshTask(store, time.Second, "", manager, syncer, tracker, nil).WithPolicySource(policies).WithDiscovery(rules, runtime.NewSnapshotStore(db, "management-browser")).WithSecretResolver(runtime.SecretResolverFunc(func(name string) ([]byte, error) {
		if name != "mounted-pelican-fixture" {
			return nil, errors.New("unknown fixture reference")
		}
		return []byte("fixture-pelican-value"), nil
	})).WithReconciliationEventRecorder(operationalhistory.NewReconciliationRecorder(history))
	refresh.WithPanels(panels.NewStore(db))
	destinations, err := router.NewDestinationPolicy("192.0.2.0/24", "")
	if err != nil {
		t.Fatal(err)
	}
	servers := runtime.NewManagedServers(refresh, policies, destinations)
	factory := pelican.TransportFactory(func(_ context.Context, url string) (http.RoundTripper, error) {
		if url != panel.URL && url != secondary.URL {
			return nil, management.ErrPanelPolicy
		}
		return http.DefaultTransport.(*http.Transport).Clone(), nil
	})
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	refresh.WithCredentialVault(vault)
	configuration := runtime.NewConfigurationManager(refresh, store, policies, rules, options, factory, nil)
	webhook := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/fixture-hook" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhook.Close()
	alerts := notifications.New(db, vault, func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		if endpoint != webhook.URL+"/fixture-hook" {
			return nil, notifications.ErrUnavailable
		}
		return webhook.Client().Transport, nil
	})

	fakeDNS := &browserDNSProvider{zone: dnsmanagement.Zone{ID: strings.Repeat("a", 32), Name: "example.test"}, id: strings.Repeat("b", 32)}
	registrar := &browserDNSProvider{zone: dnsmanagement.Zone{ID: "registrar.test", Name: "registrar.test"}, id: "fixture-record-id"}
	dome := &browserDNSProvider{zone: dnsmanagement.Zone{ID: "3102", Name: "dome.test"}, id: "5402"}
	dns := dnsmanagement.New(db, vault, map[string]dnsmanagement.ProviderFactory{
		dnsmanagement.Cloudflare: func(_ context.Context, c dnsmanagement.Credential) (dnsmanagement.Provider, error) {
			if c.Token != "synthetic-cloudflare-token" {
				return nil, dnsmanagement.ErrUnavailable
			}
			return fakeDNS, nil
		},
		dnsmanagement.GoDaddy: func(_ context.Context, c dnsmanagement.Credential) (dnsmanagement.Provider, error) {
			if c.Token != "synthetic-registrar-token" {
				return nil, dnsmanagement.ErrUnavailable
			}
			return registrar, nil
		},
		dnsmanagement.Domeneshop: func(_ context.Context, c dnsmanagement.Credential) (dnsmanagement.Provider, error) {
			if c.Token != "synthetic-domeneshop-token" || (c.Secret != "synthetic-domeneshop-secret" && c.Secret != "synthetic-rotated-secret") {
				return nil, dnsmanagement.ErrUnavailable
			}
			return dome, nil
		},
	})

	publisher := publicstatus.New(db, func(_ context.Context, entries []publicstatus.Entry) ([]publicstatus.Observation, error) {
		routes, err := manager.Routing().Routes(t.Context())
		if err != nil {
			return nil, err
		}
		domains := map[string][]string{}
		for _, route := range routes {
			domains[route.ServerID] = append(domains[route.ServerID], route.Hostname)
		}
		count, maximum, uptime := 4, 20, int64(110)
		return []publicstatus.Observation{{ID: "auto-uuid", Domains: domains["auto-uuid"], State: "online", CheckedAt: time.Now(), Players: &count, MaxPlayers: &maximum, Version: "Fixture Java", UptimeSeconds: &uptime}}, nil
	})

	setupService := setup.NewService(store, nil, nil)
	serve := func(role string) *httptest.Server {
		auth := fakeDashboardAuthorizer{}
		if role == "viewer" {
			auth.operatorErr = dashboardauth.ErrForbidden
		}
		server := NewServer(manager, setupService, tracker, http.NotFoundHandler()).WithConfiguration(configuration, controller, DeploymentInfo{Backend: "infrared", BrowserCredentials: true, ManualCIDRs: "192.0.2.0/24", PanelCIDRs: "Loopback fixture only"}).WithManagementAuthorization(auth).WithDashboardAuthorization(auth).WithDashboardActions(refresh).WithDashboard(dashboard.NewService(setupService, tracker, buildinfo.Info{Version: "2.2.0-fixture", Revision: "browser-fixture"})).WithDiscovery(refresh).WithManagedServers(servers, refresh).WithNotifications(alerts).WithDNS(dns).WithPublicStatus(publisher).WithPanels(refresh).WithOperationalHistory(history).WithActionHistory(actions).WithActionHistoryReader(actions)
		if role == "bootstrap" {
			bootstrapAuth, err := bootstrap.New(browserBootstrapReader{}, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			server.WithBootstrapAuthorization(bootstrapAuth)
		}
		return httptest.NewServer(server.Router())
	}
	bootstrapServer, operator, viewer := serve("bootstrap"), serve("operator"), serve("viewer")
	tlsProxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream := r.Clone(r.Context())
		upstream.TLS = nil
		operator.Config.Handler.ServeHTTP(w, upstream)
	}))
	defer tlsProxy.Close()
	defer bootstrapServer.Close()
	defer operator.Close()
	defer viewer.Close()
	command := exec.CommandContext(t.Context(), "python3", filepath.Join("..", "..", "..", "tests", "browser", "management.py"), bootstrapServer.URL, operator.URL, viewer.URL, panel.URL, webhook.URL+"/fixture-hook", secondary.URL, tlsProxy.URL)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
	// Reopen durable state with different defaults after all browser writes.
	recovered, err := sqlite.Open(sqlite.Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	active, err := settings.NewStore(recovered).Load()
	if err != nil || active.RouterDomain != "restored.example.test" || active.PelicanSecretName != "" || active.PelicanAPIKey != "" || active.PelicanCiphertext == "" {
		t.Fatal("runtime configuration did not survive reopening")
	}
	restoredOptions, _, state, _, err := management.NewStore(recovered, management.Options{}).Load(t.Context())
	if err != nil || state != "applied" || restoredOptions.DiscoveryIntervalSeconds != 14 || restoredOptions.Monitoring.TimeoutMS != 700 || restoredOptions.Monitoring.Concurrency != 3 {
		t.Fatal("operational settings did not persist")
	}
	registered, err := routepolicy.NewStore(recovered).List(t.Context())
	if err != nil || len(registered) != 1 || registered[0].Configuration == nil || !registered[0].Configuration.Manual {
		t.Fatal("manual registration lost through import")
	}
	raw, _ := json.Marshal(registered)
	if len(raw) == 0 {
		t.Fatal("missing restored policy")
	}
}

type browserDNSProvider struct {
	zone    dnsmanagement.Zone
	id      string
	mu      sync.Mutex
	records []dnsmanagement.Record
}

func (d *browserDNSProvider) Zones(context.Context) ([]dnsmanagement.Zone, error) {
	return []dnsmanagement.Zone{d.zone}, nil
}
func (d *browserDNSProvider) Records(context.Context, dnsmanagement.Zone) ([]dnsmanagement.Record, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]dnsmanagement.Record{}, d.records...), nil
}
func (d *browserDNSProvider) Create(_ context.Context, _ dnsmanagement.Zone, r dnsmanagement.Record) (dnsmanagement.Record, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r.ID = d.id
	d.records = append(d.records, r)
	return r, nil
}
func (*browserDNSProvider) Update(context.Context, dnsmanagement.Zone, dnsmanagement.Record, dnsmanagement.Record) error {
	return errors.New("unexpected fixture update")
}
func (*browserDNSProvider) Delete(context.Context, dnsmanagement.Zone, dnsmanagement.Record) error {
	return errors.New("unexpected fixture delete")
}
