package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/dnsmanagement"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
)

type credentialPanelFixture struct{ panelManager }
type credentialDNSFixture struct{ dnsManager }
type credentialWebhookFixture struct{ notificationManager }

func TestInsecureBrowserOriginCannotSubmitCredentials(t *testing.T) {
	s := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).
		WithManagementAuthorization(fakeDashboardAuthorizer{}).
		WithBootstrapAuthorization(&fakeBootstrapAuthorizer{}).
		WithConfiguration(&fakeConfigurationManager{}, nil, DeploymentInfo{}).
		WithPanels(credentialPanelFixture{}).WithDNS(credentialDNSFixture{}).
		WithNotifications(credentialWebhookFixture{})
	handler := s.Router()
	for _, action := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/browser-setup", ""},
		{http.MethodPost, "/api/v1/browser-setup/preview", "{}"},
		{http.MethodPut, "/api/v1/configuration", `{"pelican_api_key":"fixture"}`},
		{http.MethodPost, "/api/v1/configuration/preview", `{"pelican_api_key":"fixture"}`},
		{http.MethodPost, "/api/v1/configuration/test-panel", `{"pelican_api_key":"fixture"}`},
		{http.MethodPut, "/api/v1/panels", `{"api_key":"fixture"}`},
		{http.MethodPost, "/api/v1/panels/test", `{"api_key":"fixture"}`},
		{http.MethodPut, "/api/v1/dns", `{"api_token":"fixture"}`},
		{http.MethodPost, "/api/v1/dns/preview", `{"api_token":"fixture"}`},
		{http.MethodPost, "/api/v1/dns/test", `{"api_token":"fixture"}`},
		{http.MethodPost, "/api/v1/dns/test", `{"provider":"domeneshop","api_secret":"fixture"}`},
		{http.MethodPut, "/api/v1/dns/accounts", `{"provider":"domeneshop","api_secret":"fixture"}`},
		{http.MethodPut, "/api/v1/notifications/http", `{"endpoint":"fixture"}`},
	} {
		t.Run(action.path, func(t *testing.T) {
			r := httptest.NewRequest(action.method, "http://router.example.test"+action.path, strings.NewReader(action.body))
			r.Header.Set("Origin", "http://router.example.test")
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set(dashboardCSRFHeader, "1")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, r)
			if response.Code != 403 || !strings.Contains(response.Body.String(), "credential entry requires HTTPS or loopback") {
				t.Fatalf("credential request returned %d", response.Code)
			}
		})
	}
}

func TestCredentialOriginSupportsTLSProxyAndLoopback(t *testing.T) {
	for _, test := range []struct {
		host, origin string
		want         bool
	}{
		{"router.example.test", "https://router.example.test", true},
		{"router.example.test", "", true},
		{"router.example.test", "http://router.example.test", false},
		{"router.example.test", "https://different.example.test", false},
		{"127.0.0.2:8080", "http://127.0.0.2:8080", true},
		{"[::1]:8080", "http://[::1]:8080", true},
		{"dev.localhost", "http://dev.localhost", true},
		{"localhost.example.test", "http://localhost.example.test", false},
		{"router.example.test", "null", false},
	} {
		request := httptest.NewRequest(http.MethodPost, "/", nil)
		request.Host = test.host
		request.Header.Set("Origin", test.origin)
		if got := allowCredentialOrigin(httptest.NewRecorder(), request); got != test.want {
			t.Errorf("authority %q with origin %q got %t, want %t", test.host, test.origin, got, test.want)
		}
	}
}

func TestExpandedManagementReadBoundaries(t *testing.T) {
	s := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).
		WithManagementAuthorization(fakeDashboardAuthorizer{err: dashboardauth.ErrUnauthenticated})
	for _, path := range []string{
		"/dashboard/panels", "/dashboard/public-status", "/dashboard/monitoring",
		"/dashboard/notifications", "/dashboard/dns", "/api/v1/panels", "/api/v1/public-status",
		"/api/v1/monitoring/history", "/api/v1/notifications", "/api/v1/dns", "/api/v1/dns/management", "/api/v1/dns/records",
	} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			s.Router().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
			if response.Code != 401 || response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("private route %s returned %d with %q", path, response.Code, response.Header().Get("Cache-Control"))
			}
		})
	}
	public := httptest.NewRecorder()
	s.Router().ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/status", nil))
	if public.Code != 404 || public.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("disabled public route became visible or cacheable")
	}
}

func TestExpandedManagementMutationBoundaries(t *testing.T) {
	mutations := []struct{ method, path string }{
		{http.MethodPut, "/api/v1/panels"},
		{http.MethodPost, "/api/v1/panels/test"},
		{http.MethodDelete, "/api/v1/panels/0123456789abcdef0123456789abcdef"},
		{http.MethodPut, "/api/v1/public-status"},
		{http.MethodPut, "/api/v1/notifications/http"},
		{http.MethodPost, "/api/v1/notifications/http/test"},
		{http.MethodPut, "/api/v1/dns"},
		{http.MethodPost, "/api/v1/dns/preview"},
		{http.MethodPost, "/api/v1/dns/test"},
		{http.MethodPost, "/api/v1/dns/reconcile"},
		{http.MethodPost, "/api/v1/dns/recovery/clear"},
		{http.MethodPost, "/api/v1/dns/resolve"},
		{http.MethodPut, "/api/v1/dns/accounts"},
		{http.MethodDelete, "/api/v1/dns/accounts"},
		{http.MethodDelete, "/api/v1/dns/scopes"},
	}
	for _, test := range []struct {
		name   string
		auth   fakeDashboardAuthorizer
		origin string
		csrf   bool
	}{
		{name: "viewer", auth: fakeDashboardAuthorizer{operatorErr: dashboardauth.ErrForbidden}, csrf: true},
		{name: "cross-origin operator", origin: "https://other.example.test", csrf: true},
		{name: "missing CSRF"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).
				WithManagementAuthorization(test.auth)
			handler := s.Router()
			for _, action := range mutations {
				r := httptest.NewRequest(action.method, action.path, nil)
				if test.origin != "" {
					r.Header.Set("Origin", test.origin)
				}
				if test.csrf {
					r.Header.Set(dashboardCSRFHeader, "1")
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, r)
				if response.Code != 403 || response.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("%s %s returned %d with %q", action.method, action.path, response.Code, response.Header().Get("Cache-Control"))
				}
			}
		})
	}
}

func TestDNSPreviewWithoutKeyringReturnsControlledError(t *testing.T) {
	s := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).
		WithManagementAuthorization(fakeDashboardAuthorizer{}).WithDNS(dnsmanagement.New(nil, nil, nil))
	for _, test := range []struct {
		body   string
		status int
	}{
		{`{"api_token":"fixture-key","records":[]}`, http.StatusBadRequest},
		{`{"api_token":"fixture-key","records":[],"zone_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","zone_name":"example.test"}`, http.StatusServiceUnavailable},
	} {
		req := httptest.NewRequest(http.MethodPost, "https://router.example.test/api/v1/dns/preview", strings.NewReader(test.body))
		req.Header.Set("Origin", "https://router.example.test")
		req.Header.Set(dashboardCSRFHeader, "1")
		result := httptest.NewRecorder()
		s.Router().ServeHTTP(result, req)
		if result.Code != test.status || strings.Contains(result.Body.String(), "fixture-key") {
			t.Fatalf("expected secure status %d, got %d", test.status, result.Code)
		}
	}
}
