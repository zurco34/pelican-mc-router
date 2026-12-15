package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBrowserMutationBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, origin, site, csrf string
		allowed                  bool
	}{
		{name: "legacy bearer", allowed: true},
		{name: "same origin without header", origin: "https://management.example.test"},
		{name: "same origin", origin: "https://management.example.test", site: "same-origin", csrf: "1", allowed: true},
		{name: "fetch without header", site: "same-origin"},
		{name: "cross origin form", origin: "https://attacker.example.test", site: "cross-site"},
		{name: "sibling domain", origin: "https://sibling.example.test", site: "same-site", csrf: "1"},
		{name: "forged fetch header", origin: "https://attacker.example.test", csrf: "1"},
		{name: "opaque origin", origin: "null", csrf: "1"},
		{name: "origin with credentials", origin: "https://user@management.example.test", csrf: "1"},
		{name: "origin with path", origin: "https://management.example.test/", csrf: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://management.example.test/api/v1/settings", nil)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Sec-Fetch-Site", tc.site)
			req.Header.Set(dashboardCSRFHeader, tc.csrf)
			recorder := httptest.NewRecorder()
			if got := allowBrowserMutation(recorder, req); got != tc.allowed {
				t.Fatalf("allowed=%v want %v", got, tc.allowed)
			}
			if !tc.allowed && recorder.Code != http.StatusForbidden {
				t.Fatal("expected forbidden")
			}
		})
	}
}

// Exercise every actual management mutation registration. A request rejected
// before the handler has no side effects even if its JSON body is valid.
func TestEveryManagementMutationRejectsCrossOrigin(t *testing.T) {
	server := NewServer(nil, nil, nil, http.NotFoundHandler()).WithManagementAuthorization(fakeDashboardAuthorizer{})
	for _, route := range []struct{ method, path string }{
		{"PUT", "/api/v1/settings"}, {"POST", "/api/v1/route-policies"}, {"PUT", "/api/v1/route-policies/id"}, {"DELETE", "/api/v1/route-policies/id"},
		{"PUT", "/api/v1/configuration"}, {"POST", "/api/v1/configuration/preview"}, {"POST", "/api/v1/configuration/test-panel"}, {"POST", "/api/v1/configuration/test-backend"},
		{"POST", "/api/v1/servers/id/diagnostics"}, {"PUT", "/api/v1/discovery/settings"}, {"POST", "/api/v1/dashboard/reconcile"},
		{"POST", "/api/v1/server-configurations"}, {"PUT", "/api/v1/server-configurations/id"}, {"POST", "/api/v1/server-configurations/preview"}, {"POST", "/api/v1/server-configurations/id/preview"},
	} {
		t.Run(route.method+route.path, func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, nil)
			req.Header.Set("Origin", "https://attacker.example.test")
			recorder := httptest.NewRecorder()
			server.Router().ServeHTTP(recorder, req)
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("status %d", recorder.Code)
			}
			if recorder.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing no-store")
			}
		})
	}
}

func TestBootstrapMutationsRejectCrossOrigin(t *testing.T) {
	server := newTestServer(nil, nil, &fakeSetupService{})
	for _, path := range []string{"/api/v1/setup", "/api/v1/browser-setup", "/api/v1/browser-setup/preview", "/api/v1/browser-setup/test-panel", "/api/v1/browser-setup/test-backend"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Header.Set("Origin", "https://attacker.example.test")
			recorder := httptest.NewRecorder()
			server.Router().ServeHTTP(recorder, req)
			if recorder.Code != http.StatusForbidden || recorder.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("bootstrap mutation status %d", recorder.Code)
			}
		})
	}
}
