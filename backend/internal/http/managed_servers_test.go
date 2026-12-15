package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
)

type recordingServerManager struct {
	calls   int
	change  runtime.ServerChange
	preview bool
}

func (s *recordingServerManager) List(context.Context) ([]routepolicy.Policy, error) {
	return []routepolicy.Policy{}, nil
}
func (s *recordingServerManager) Change(_ context.Context, c runtime.ServerChange, preview bool) (runtime.ServerChangeResult, error) {
	s.calls++
	s.change = c
	s.preview = preview
	return runtime.ServerChangeResult{ID: "manual-fixture", Revision: 1}, nil
}

func TestServerManagementAuthorizationCSRFAndInput(t *testing.T) {
	for _, tc := range []struct {
		name, body, csrf string
		auth             DashboardAuthorizer
		code             int
	}{
		{"missing auth", `{"mode":"manual","revision":0}`, "1", nil, 503},
		{"viewer", `{"mode":"manual","revision":0}`, "1", fakeDashboardAuthorizer{operatorErr: dashboardauth.ErrForbidden}, 403},
		{"no CSRF", `{"mode":"manual","revision":0}`, "", fakeDashboardAuthorizer{}, 403},
		{"missing revision", `{"mode":"manual"}`, "1", fakeDashboardAuthorizer{}, 400},
		{"unknown field", `{"mode":"manual","revision":0,"secret":"unused"}`, "1", fakeDashboardAuthorizer{}, 400},
		{"operator", `{"mode":"manual","revision":0,"name":"Test","backend_host":"192.0.2.5","backend_port":25565,"primary_hostname":"test.example.test"}`, "1", fakeDashboardAuthorizer{}, 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := &recordingServerManager{}
			server := NewServer(runtime.New(), &fakeSetupService{}, runtime.NewReconciliationTracker(), http.NotFoundHandler()).WithManagementAuthorization(tc.auth).WithManagedServers(manager, nil)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/server-configurations", strings.NewReader(tc.body))
			req.Header.Set(dashboardCSRFHeader, tc.csrf)
			server.Router().ServeHTTP(rec, req)
			if rec.Code != tc.code || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected status %d", rec.Code)
			}
			if (manager.calls == 1) != (tc.code == 201) {
				t.Fatal("unauthorized or malformed request reached manager")
			}
		})
	}
	for _, err := range []error{errors.New("secret upstream URL"), context.DeadlineExceeded} {
		rec := httptest.NewRecorder()
		writeServerChangeError(rec, err)
		if strings.Contains(rec.Body.String(), "secret") || rec.Code != 503 {
			t.Fatal("raw error leaked")
		}
	}
}
