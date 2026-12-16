//go:build browser

package api

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/infrared"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

type browserProbePolicy struct{}

func (browserProbePolicy) Resolve(context.Context, string) (string, error) { return "127.0.0.1", nil }

type browserProbeDNS struct{}

func (browserProbeDNS) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("192.0.2.90")}, nil
}
func (browserProbeDNS) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	return "", nil, &net.DNSError{IsNotFound: true}
}
func TestDiagnosticsBrowser(t *testing.T) {
	listen := func(valid bool) int {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				go func() {
					defer conn.Close()
					_ = conn.SetDeadline(time.Now().Add(time.Second))
					if !valid {
						_, _ = conn.Write([]byte{0})
						return
					}
					reader := bufio.NewReader(conn)
					for i := 0; i < 2; i++ {
						n, err := binary.ReadUvarint(reader)
						if err != nil {
							return
						}
						if _, err := io.CopyN(io.Discard, reader, int64(n)); err != nil {
							return
						}
					}
					body := []byte(`{"version":{"name":"Paper 1.21"},"players":{"online":4,"max":20}}`)
					_, _ = conn.Write(append([]byte{byte(len(body) + 2), 0, byte(len(body))}, body...))
				}()
			}
		}()
		return listener.Addr().(*net.TCPAddr).Port
	}
	online, unknown := listen(true), listen(false)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	offline := closed.Addr().(*net.TCPAddr).Port
	targets := []monitoring.Target{{ID: "java-online", Name: "Survival", Host: "backend.example.test", Port: online, Domains: []string{"survival.example.test"}, Enabled: true}, {ID: "java-offline", Name: "Creative", Host: "backend.example.test", Port: offline, Domains: []string{"creative.example.test"}, Enabled: true}, {ID: "java-unknown", Name: "Lobby", Host: "backend.example.test", Port: unknown, Domains: []string{"lobby.example.test"}, Enabled: true}}
	controller, err := infrared.NewController(infrared.Config{Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	routes := []router.Route{}
	for _, target := range targets {
		routes = append(routes, router.Route{ServerID: target.ID, Hostname: target.Domains[0], Backend: router.Backend{Host: target.Host, Port: target.Port}})
	}
	if err := controller.Reconcile(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	service, err := monitoring.New(monitoring.Config{Interval: 60 * time.Second, Timeout: time.Second, Concurrency: 2, ExpectedProxyIPs: []string{"192.0.2.90"}, PublicPort: 25565}, monitoring.SourceFunc(func(context.Context) ([]monitoring.Target, error) {
		return append([]monitoring.Target{}, targets...), nil
	}), browserProbePolicy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.WithResolver(browserProbeDNS{}).WithRoutes(controller)
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "history.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	history, err := monitoring.NewHistoryStore(db, 30)
	if err != nil {
		t.Fatal(err)
	}
	service.WithHistory(history)
	servers := []models.MinecraftServer{}
	for _, target := range targets {
		servers = append(servers, models.MinecraftServer{UUID: target.ID, Identifier: target.ID, Name: target.Name, BackendIP: target.Host, BackendPort: target.Port})
	}

	// Inject a read-only-observable configuration mismatch before monitoring.
	routes[2].Backend.Host = "192.0.2.44"
	if err := controller.Reconcile(t.Context(), routes); err != nil {
		t.Fatal(err)
	}
	before, err := controller.ObserveRoutes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	setup := &fakeSetupService{completed: true}
	tracker := runtime.NewReconciliationTracker()
	tracker.Start()
	tracker.CompleteSuccess(router.ReconciliationResult{Desired: len(routes)})
	serve := func(operator bool) *httptest.Server {
		auth := fakeDashboardAuthorizer{}
		if !operator {
			auth.operatorErr = dashboardauth.ErrForbidden
		}
		return httptest.NewServer(NewServer(cachedManager(t, servers, nil), setup, tracker, http.NotFoundHandler()).WithMonitoring(service).WithManagementAuthorization(auth).WithDashboardAuthorization(auth).WithDashboard(dashboard.NewService(setup, tracker, buildinfo.Info{Version: "2.0.0-fixture", Revision: "browser-fixture"})).Router())
	}
	operator, viewer := serve(true), serve(false)
	closed.Close()
	if err := service.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	defer operator.Close()
	defer viewer.Close()
	cmd := exec.CommandContext(t.Context(), "python3", filepath.Join("..", "..", "..", "tests", "browser", "diagnostics.py"), operator.URL, viewer.URL, strconv.Itoa(online))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	after, err := controller.ObserveRoutes(t.Context())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("diagnostic activity altered routes, including offline server")
	}
}
