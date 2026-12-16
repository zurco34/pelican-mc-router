package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
)

func TestExpandedManagementReadBoundaries(t *testing.T) {
	s := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).
		WithManagementAuthorization(fakeDashboardAuthorizer{err: dashboardauth.ErrUnauthenticated})
	for _, path := range []string{
		"/dashboard/panels", "/dashboard/public-status", "/dashboard/monitoring",
		"/dashboard/notifications", "/dashboard/dns", "/api/v1/panels", "/api/v1/public-status",
		"/api/v1/monitoring/history", "/api/v1/notifications", "/api/v1/dns",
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
