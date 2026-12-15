package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/bootstrap"
	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
)

type fakeConfigurationManager struct {
	reads, changes, tests int
	err                   error
}

func (m *fakeConfigurationManager) Snapshot(context.Context) (management.Snapshot, error) {
	m.reads++
	return management.Snapshot{Revision: strings.Repeat("a", 64), CredentialConfigured: true, Status: "applied", StatusAt: time.Now().UTC(), Configuration: management.Document{SchemaVersion: 1, PanelURL: "https://private-panel.example.test/api/application", RouterDomain: "example.test", Options: management.Options{DiscoveryIntervalSeconds: 30, Monitoring: management.Monitoring{IntervalSeconds: 60, TimeoutMS: 1000, Concurrency: 2, ExpectedProxyIPs: []string{}, PublicPort: 25565}}, Discovery: discovery.Configuration{EggIDs: []int{}, NodeFallbacks: map[int]string{}}, Servers: []management.Server{{ID: "private-server", Aliases: []string{}, Configuration: nil}}}}, nil
}
func (m *fakeConfigurationManager) Change(_ context.Context, _ management.Change, preview, _ bool) (runtime.ConfigurationResult, error) {
	m.changes++
	state := "applied"
	if preview {
		state = "preview"
	}
	return runtime.ConfigurationResult{Status: state, PreviewToken: strings.Repeat("b", 64), Routes: []router.Route{}, RecoverySnapshot: !preview}, m.err
}
func (m *fakeConfigurationManager) TestPanel(context.Context, management.Change) error {
	m.tests++
	return m.err
}
func (m *fakeConfigurationManager) History(context.Context) ([]management.Event, error) {
	return []management.Event{{OccurredAt: time.Now().UTC(), Revision: 2, State: "applied"}}, nil
}

type configurationObserver struct{ reads int }

func (o *configurationObserver) ObserveRoutes(context.Context) (router.ObservedRoutes, error) {
	o.reads++
	return router.ObservedRoutes{Source: "mc_router_api"}, nil
}
func configurationServer(auth DashboardAuthorizer, m *fakeConfigurationManager, setup *fakeSetupService) *Server {
	tracker := runtime.NewReconciliationTracker()
	return NewServer(runtime.New(), setup, tracker, http.NotFoundHandler()).WithManagementAuthorization(auth).WithConfiguration(m, &configurationObserver{}, DeploymentInfo{Backend: "mc-router", PanelCIDRs: "192.0.2.0/24"}).WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{Version: "v1.6.0-dev"}))
}
func TestManagementPagesAuthorizationAndActualResponseSchemas(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/dashboard/settings", "/dashboard/activity", "/dashboard/about", "/api/v1/configuration", "/api/v1/configuration/export", "/api/v1/configuration/history"} {
		for _, tt := range []struct {
			name string
			auth DashboardAuthorizer
			code int
		}{{"no auth", nil, 503}, {"anonymous", fakeDashboardAuthorizer{err: dashboardauth.ErrUnauthenticated}, 401}, {"wrong role", fakeDashboardAuthorizer{err: dashboardauth.ErrForbidden}, 403}, {"viewer", fakeDashboardAuthorizer{operatorErr: dashboardauth.ErrForbidden}, 200}} {
			t.Run(path+tt.name, func(t *testing.T) {
				m := &fakeConfigurationManager{}
				server := configurationServer(tt.auth, m, &fakeSetupService{completed: true})
				rec := httptest.NewRecorder()
				server.Router().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
				if rec.Code != tt.code || rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("response %d", rec.Code)
				}
				if tt.code != 200 {
					if m.reads != 0 || strings.Contains(rec.Body.String(), "private-panel") {
						t.Fatal("private configuration read before authorization")
					}
					return
				}
				if strings.HasPrefix(path, "/dashboard/") {
					if strings.Contains(rec.Body.String(), `id="configuration-form"`) {
						t.Fatal("viewer received mutation controls")
					}
					return
				}
				var decoded any
				if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
					t.Fatal(err)
				}
				schema := doc.Paths.Find(path).Get.Responses.Value("200").Value.Content.Get("application/json").Schema.Value
				if err := schema.VisitJSON(decoded); err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(path, "export") {
					if strings.Contains(rec.Body.String(), "pelican_secret_name") || strings.Contains(rec.Body.String(), "api_key") || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
						t.Fatal("export credential boundary failed")
					}
				}
			})
		}
	}
}
func TestConfigurationMutationsRequireOperatorCSRFAndRejectUnknownFields(t *testing.T) {
	for _, path := range []string{"/api/v1/configuration", "/api/v1/configuration/preview", "/api/v1/configuration/test-panel"} {
		for _, tt := range []struct {
			name string
			auth DashboardAuthorizer
			csrf bool
			body string
			code int
		}{{"viewer", fakeDashboardAuthorizer{operatorErr: dashboardauth.ErrForbidden}, true, `{}`, 403}, {"csrf", fakeDashboardAuthorizer{}, false, `{}`, 403}, {"unknown credential", fakeDashboardAuthorizer{}, true, `{"api_key":"unaccepted"}`, 400}, {"network expansion", fakeDashboardAuthorizer{}, true, `{"configuration":{"options":{"cidrs":"0.0.0.0/0"}}}`, 400}, {"operator", fakeDashboardAuthorizer{}, true, `{}`, 200}} {
			t.Run(path+tt.name, func(t *testing.T) {
				m := &fakeConfigurationManager{}
				server := configurationServer(tt.auth, m, &fakeSetupService{completed: true})
				method := "POST"
				if path == "/api/v1/configuration" {
					method = "PUT"
				}
				req := httptest.NewRequest(method, path, strings.NewReader(tt.body))
				if tt.csrf {
					req.Header.Set(dashboardCSRFHeader, "1")
				}
				rec := httptest.NewRecorder()
				server.Router().ServeHTTP(rec, req)
				if rec.Code != tt.code {
					t.Fatalf("response=%d", rec.Code)
				}
				if tt.code != 200 && m.changes+m.tests != 0 {
					t.Fatal("rejected request reached mutation service")
				}
			})
		}
	}
	m := &fakeConfigurationManager{}
	server := configurationServer(fakeDashboardAuthorizer{}, m, &fakeSetupService{completed: true}).WithActionLimiter(actioncontrol.New(time.Second))
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("POST", "/api/v1/configuration/preview", strings.NewReader(`{}`))
		req.Header.Set(dashboardCSRFHeader, "1")
		rec := httptest.NewRecorder()
		server.Router().ServeHTTP(rec, req)
		expected := 200
		if i == 1 {
			expected = 429
		}
		if rec.Code != expected {
			t.Fatal("preview rate limit missing")
		}
	}
}

type browserBootstrapReader struct{}

func (browserBootstrapReader) Read(string) ([]byte, error) {
	return []byte("fixture-bootstrap-value"), nil
}
func TestPublicSetupFormHasNoAuthorityAndAllBootstrapRoutesLock(t *testing.T) {
	m := &fakeConfigurationManager{}
	setup := &fakeSetupService{}
	server := configurationServer(nil, m, setup)
	auth, err := bootstrap.New(browserBootstrapReader{}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	server.WithBootstrapAuthorization(auth)
	handler := server.Router()
	form := httptest.NewRecorder()
	handler.ServeHTTP(form, httptest.NewRequest("GET", "/setup", nil))
	if form.Code != 200 || m.reads != 0 || form.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("public setup form failed")
	}
	for _, sensitive := range []string{"private-panel", "private-server", "fixture-bootstrap-value", "192.0.2.0/24"} {
		if strings.Contains(form.Body.String(), sensitive) {
			t.Fatal("public bootstrap form exposed configuration")
		}
	}
	paths := []string{"/api/v1/browser-setup", "/api/v1/browser-setup/preview", "/api/v1/browser-setup/test-panel", "/api/v1/browser-setup/test-backend"}
	for _, path := range paths {
		method := "POST"
		if path == "/api/v1/browser-setup" {
			method = "GET"
		}
		req := httptest.NewRequest(method, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Fatal("bootstrap operation lacked mounted-token authorization")
		}
		setup.completed = true
		req = httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer fixture-bootstrap-value")
		req.Header.Set(dashboardCSRFHeader, "1")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 404 {
			t.Fatal("setup route remained active")
		}
		setup.completed = false
	}
	setup.completed = true
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/setup", nil))
	if rec.Code != 404 {
		t.Fatal("setup form did not lock")
	}
}
