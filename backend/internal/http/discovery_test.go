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
	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
)

type fakeDiscoveryManager struct {
	writes int
}

func (m *fakeDiscoveryManager) DiscoveryReport() discovery.Report {
	return discovery.Report{State: "partial", Reason: "listing_unconfirmed", AttemptedAt: time.Now().UTC(), Entries: []discovery.Entry{
		{UUID: "id", Name: "<script>unsafe()</script>", State: "unresolved", Reason: "node_unavailable", Stale: true},
	}, Eggs: []discovery.Egg{}}
}
func (m *fakeDiscoveryManager) DiscoverySettings(context.Context) (discovery.Settings, error) {
	return discovery.Settings{Revision: 1, Configuration: discovery.Configuration{EggIDs: []int{}, NodeFallbacks: map[int]string{}}}, nil
}
func (m *fakeDiscoveryManager) ConfigureDiscovery(_ context.Context, cfg discovery.Settings) (discovery.Settings, error) {
	if cfg.Revision != 1 {
		return discovery.Settings{}, discovery.ErrConfigurationConflict
	}
	m.writes++
	cfg.Revision++
	return cfg, nil
}

func TestDiscoveryReadAuthorizationEscapingAndSchema(t *testing.T) {
	document, err := openapi3.NewLoader().LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/dashboard/discovery", "/api/v1/discovery"} {
		for _, tt := range []struct {
			name string
			auth DashboardAuthorizer
			code int
		}{
			{"unconfigured", nil, 503}, {"no token", fakeDashboardAuthorizer{err: dashboardauth.ErrUnauthenticated}, 401},
			{"wrong role", fakeDashboardAuthorizer{err: dashboardauth.ErrForbidden}, 403}, {"viewer", fakeDashboardAuthorizer{}, 200},
		} {
			t.Run(path+"/"+tt.name, func(t *testing.T) {
				setup := &fakeSetupService{completed: true}
				tracker := runtime.NewReconciliationTracker()
				server := NewServer(runtime.New(), setup, tracker, http.NotFoundHandler()).
					WithManagementAuthorization(tt.auth).WithDiscovery(&fakeDiscoveryManager{}).
					WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{}))
				rec := httptest.NewRecorder()
				server.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				if rec.Code != tt.code || rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("status or cache policy %d", rec.Code)
				}
				if tt.code != 200 {
					if strings.Contains(rec.Body.String(), "unsafe") {
						t.Fatal("topology leaked without viewer access")
					}
					return
				}
				if path == "/dashboard/discovery" {
					if strings.Contains(rec.Body.String(), "<script>unsafe()</script>") || !strings.Contains(rec.Body.String(), "Node allocations unavailable") {
						t.Fatal("unsafe or unexplained discovery state")
					}
				} else {
					var body any
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatal(err)
					}
					if err := document.Components.Schemas["Discovery"].Value.VisitJSON(body); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func TestDiscoverySettingsCSRFRevisionAndValidation(t *testing.T) {
	for _, tt := range []struct {
		name, body, csrf string
		auth             DashboardAuthorizer
		code             int
	}{
		{"viewer", `{"revision":1,"egg_ids":[2],"node_fallbacks":{}}`, "1", fakeDashboardAuthorizer{operatorErr: dashboardauth.ErrForbidden}, 403},
		{"csrf", `{"revision":1,"egg_ids":[2],"node_fallbacks":{}}`, "", fakeDashboardAuthorizer{}, 403},
		{"bad egg", `{"revision":1,"egg_ids":[-1],"node_fallbacks":{}}`, "1", fakeDashboardAuthorizer{}, 400},
		{"duplicate egg", `{"revision":1,"egg_ids":[2,2],"node_fallbacks":{}}`, "1", fakeDashboardAuthorizer{}, 400},
		{"URL fallback", `{"revision":1,"egg_ids":[2],"node_fallbacks":{"1":"https://invalid.example"}}`, "1", fakeDashboardAuthorizer{}, 400},
		{"stale revision", `{"revision":3,"egg_ids":[2],"node_fallbacks":{}}`, "1", fakeDashboardAuthorizer{}, 409},
		{"operator", `{"revision":1,"egg_ids":[2],"node_fallbacks":{"1":"192.0.2.8"}}`, "1", fakeDashboardAuthorizer{}, 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			manager := &fakeDiscoveryManager{}
			server := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).WithManagementAuthorization(tt.auth).WithDiscovery(manager)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/api/v1/discovery/settings", strings.NewReader(tt.body))
			req.Header.Set(dashboardCSRFHeader, tt.csrf)
			server.Router().ServeHTTP(rec, req)
			if rec.Code != tt.code || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected status %d", rec.Code)
			}
			if (manager.writes == 1) != (tt.code == 200) {
				t.Fatal("invalid or unauthorized write reached storage")
			}
		})
	}
}
