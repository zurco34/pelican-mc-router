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
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
)

type testMonitor struct {
	calls int
	err   error
}

func (m *testMonitor) Run(context.Context, string) error { m.calls++; return m.err }
func (m *testMonitor) Snapshot(context.Context) monitoring.Report {
	players, maxPlayers, latency := 4, 20, int64(8)
	return monitoring.Report{RouteDifferences: []monitoring.RouteDifference{}, Network: "control_plane", IntervalSeconds: 60, TimeoutMS: 3000, Concurrency: 4, State: "complete", BackendState: "matched", ObservationSource: "mc_router_api", LastCompletedAt: time.Now().UTC(), Results: []monitoring.Result{{ID: "private-id", Name: "<script>private topology</script>", State: "online", Reason: "java_status", TCP: "reachable", Minecraft: "responded", RouteState: "matched", CheckedAt: time.Now().UTC(), Version: "Paper", Players: &players, MaxPlayers: &maxPlayers, LatencyMS: &latency, DNS: []monitoring.DNSResult{{Domain: "secret.example.test", AddressState: "resolved_unverified", SRVState: "absent"}}}}}
}
func diagnosticServer(auth DashboardAuthorizer, m *testMonitor) *Server {
	setup := &fakeSetupService{completed: true}
	tracker := runtime.NewReconciliationTracker()
	return NewServer(runtime.New(), setup, tracker, http.NotFoundHandler()).WithManagementAuthorization(auth).WithMonitoring(m).WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{}))
}
func TestDiagnosticAuthorizationEscapingAndSchema(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join("..", "..", "..", "docs", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/dashboard/diagnostics", "/api/v1/diagnostics", "/api/v1/diagnostics/export"} {
		for _, tt := range []struct {
			name string
			auth DashboardAuthorizer
			code int
		}{{"unconfigured", nil, 503}, {"anonymous", fakeDashboardAuthorizer{err: dashboardauth.ErrUnauthenticated}, 401}, {"wrong role", fakeDashboardAuthorizer{err: dashboardauth.ErrForbidden}, 403}, {"viewer", fakeDashboardAuthorizer{operatorErr: dashboardauth.ErrForbidden}, 200}} {
			t.Run(path+tt.name, func(t *testing.T) {
				m := &testMonitor{}
				server := diagnosticServer(tt.auth, m)
				rec := httptest.NewRecorder()
				server.Router().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
				if rec.Code != tt.code || rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("response %d", rec.Code)
				}
				if m.calls != 0 {
					t.Fatal("read triggered probe")
				}
				if rec.Code != 200 {
					if strings.Contains(rec.Body.String(), "private") {
						t.Fatal("private topology leaked")
					}
					return
				}
				if path == "/dashboard/diagnostics" {
					if strings.Contains(rec.Body.String(), "<script>private") || strings.Contains(rec.Body.String(), "Test connection") || !strings.Contains(rec.Body.String(), "4 / 20 players") {
						t.Fatal("unsafe rendering or viewer controls")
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
					if strings.Contains(rec.Body.String(), "private-id") || strings.Contains(rec.Body.String(), "secret.example") || strings.Contains(rec.Body.String(), "Paper") || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
						t.Fatal("unsanitized export")
					}
				}
			})
		}
	}
}
func TestDiagnosticOperatorCSRFAndErrors(t *testing.T) {
	for _, tt := range []struct {
		name        string
		auth        DashboardAuthorizer
		csrf        bool
		err         error
		code, calls int
	}{{"viewer", fakeDashboardAuthorizer{operatorErr: dashboardauth.ErrForbidden}, true, nil, 403, 0}, {"no csrf", fakeDashboardAuthorizer{}, false, nil, 403, 0}, {"operator", fakeDashboardAuthorizer{}, true, nil, 200, 1}, {"busy", fakeDashboardAuthorizer{}, true, monitoring.ErrBusy, 429, 1}, {"missing", fakeDashboardAuthorizer{}, true, monitoring.ErrNotFound, 404, 1}} {
		t.Run(tt.name, func(t *testing.T) {
			m := &testMonitor{err: tt.err}
			server := diagnosticServer(tt.auth, m)
			req := httptest.NewRequest("POST", "/api/v1/servers/private-id/diagnostics", nil)
			if tt.csrf {
				req.Header.Set(dashboardCSRFHeader, "1")
			}
			rec := httptest.NewRecorder()
			server.Router().ServeHTTP(rec, req)
			if rec.Code != tt.code || m.calls != tt.calls {
				t.Fatalf("status=%d calls=%d", rec.Code, m.calls)
			}
			if tt.code == 429 && rec.Header().Get("Retry-After") == "" {
				t.Fatal("missing retry guidance")
			}
		})
	}
}
func TestDiagnosticRejectsCallerSuppliedDestination(t *testing.T) {
	m := &testMonitor{}
	server := diagnosticServer(fakeDashboardAuthorizer{}, m)
	req := httptest.NewRequest("POST", "/api/v1/servers/private-id/diagnostics", strings.NewReader(`{"host":"169.254.169.254","port":80}`))
	req.Header.Set(dashboardCSRFHeader, "1")
	rec := httptest.NewRecorder()
	server.Router().ServeHTTP(rec, req)
	if rec.Code != 400 || m.calls != 0 {
		t.Fatal("caller-supplied probe destination accepted")
	}
}
