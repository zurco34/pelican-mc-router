//go:build integration

package runtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/router/infrared"
	"github.com/zurco34/pelican-mc-router/internal/router/mcrouter"
)

// Images are exact upstream releases, pinned to their multi-platform manifests.
const realMCRouter = "docker.io/itzg/mc-router:1.44.0@sha256:0f45534481bf76a161ac65d6810d6212339fb2b9b715d53bbe86203d8a2ee040"
const realInfrared = "docker.io/haveachin/infrared:2.0.0-alpha.r2@sha256:143e091cfd263d239b376983d0f6ad23e2cc4aa9c31349254e208cd6afb95823"

type realProxy struct {
	engine, name, address string
}

func (p *realProxy) command(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, p.engine, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("disposable proxy command failed: %w: %s", err, output)
	}
	return nil
}
func (p *realProxy) ready() error {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", p.address, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("disposable proxy did not become ready")
}
func (p *realProxy) restart() error {
	if err := p.command("restart", p.name); err != nil {
		return err
	}
	return p.ready()
}
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return address
}

type proxyReloader struct {
	proxy *realProxy
	fail  atomic.Bool
}

func (r *proxyReloader) Reload(context.Context) error {
	if err := r.proxy.restart(); err != nil {
		return err
	}
	if r.fail.Swap(false) {
		return errors.New("synthetic lost reload acknowledgement")
	}
	return nil
}

type uncertainClient struct {
	*mcrouter.Client
	fail atomic.Bool
}

func (c *uncertainClient) CreateRoute(ctx context.Context, host, target string) error {
	if err := c.Client.CreateRoute(ctx, host, target); err != nil {
		return err
	}
	if c.fail.Swap(false) {
		return errors.New("synthetic lost mutation acknowledgement")
	}
	return nil
}

func TestRealBackendHardening(t *testing.T) {
	engine := os.Getenv("PMR_TEST_ENGINE")
	if engine != "docker" && engine != "podman" {
		t.Fatal("set PMR_TEST_ENGINE=docker or podman; integration checks must not silently skip")
	}
	for _, kind := range []string{"mc-router", "infrared"} {
		t.Run(kind, func(t *testing.T) {
			f := newConfigurationFixture(t, "infrared", false)
			endpoint := javaFixture(t)
			proxy := &realProxy{engine: engine, name: fmt.Sprintf("pmr-hardening-%s-%d", kind, time.Now().UnixNano()), address: freeAddress(t)}
			args := []string{"run", "--detach", "--name", proxy.name, "--network=host", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=8m"}
			t.Cleanup(func() {
				if err := proxy.command("rm", "--force", proxy.name); err != nil {
					t.Error(err)
				}
			})
			var controller router.RouteController
			var observer router.RouteObserver
			var failNext func()
			foreignTarget := endpoint
			if kind == "mc-router" {
				api := freeAddress(t)
				_, port, _ := net.SplitHostPort(proxy.address)
				args = append(args, "--env=API_BINDING="+api, "--env=PORT="+port, "--env=ROUTES_CONFIG=/tmp/routes.json", "--env=MAPPING=foreign.example.test="+foreignTarget, "--env=CONNECTION_RATE_LIMIT=1000", realMCRouter)
				if err := proxy.command(args...); err != nil {
					t.Fatal(err)
				}
				if err := proxy.ready(); err != nil {
					t.Fatal(err)
				}
				client, err := mcrouter.NewClient(mcrouter.ClientConfig{BaseURL: "http://" + api})
				if err != nil {
					t.Fatal(err)
				}
				uncertain := &uncertainClient{Client: client}
				core, err := mcrouter.NewController(uncertain, mcrouter.WithOwnership(mcrouter.NewOwnership(f.db, "http://"+api)))
				if err != nil {
					t.Fatal(err)
				}
				controller = core
				observer = core
				failNext = func() { uncertain.fail.Store(true) }
			} else {
				dir := t.TempDir()
				proxies := filepath.Join(dir, "proxies")
				if err := os.Mkdir(proxies, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte("bind: "+proxy.address+"\nkeepAliveTimeout: 5s\nfilters:\n  rateLimiter:\n    requestLimit: 1000\n    windowLength: 1s\n"), 0644); err != nil {
					t.Fatal(err)
				}
				// Keep unrelated nested, extensionless configuration visible to the real engine.
				if err := os.Mkdir(filepath.Join(proxies, "foreign"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(proxies, "foreign", "route"), []byte("domains: ['foreign.example.test']\naddresses: ['"+foreignTarget+"']\n"), 0644); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--volume="+dir+":/fixture:ro", realInfrared, "--config=/fixture/config.yml", "--proxies-dir=/fixture/proxies", "--log-level=error")
				if err := proxy.command(args...); err != nil {
					t.Fatal(err)
				}
				if err := proxy.ready(); err != nil {
					t.Fatal(err)
				}
				core, err := infrared.NewController(infrared.Config{Directory: proxies})
				if err != nil {
					t.Fatal(err)
				}
				reload := &proxyReloader{proxy: proxy}
				controller, err = infrared.NewReloadingController(core, reload)
				if err != nil {
					t.Fatal(err)
				}
				observer = core
				failNext = func() { reload.fail.Store(true) }
			}
			syncer, err := router.NewSynchronizer(controller)
			if err != nil {
				t.Fatal(err)
			}
			f.refresh.synchronizer = syncer
			f.observer = observer
			if err := f.refresh.Refresh(t.Context()); err != nil {
				t.Fatal(err)
			}
			before, err := observer.ObserveRoutes(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if before.Routes["automatic.example.test"] != "192.0.2.3:25565" {
				t.Fatal("real backend did not receive discovery")
			}
			for _, mode := range []int32{1, 2} {
				f.mode.Store(mode)
				if err := f.refresh.Refresh(t.Context()); err == nil {
					t.Fatal("outage/incomplete listing should degrade")
				}
				after, err := observer.ObserveRoutes(t.Context())
				if err != nil || !reflect.DeepEqual(before.Routes, after.Routes) {
					t.Fatal("upstream failure changed working configuration", err)
				}
			}
			f.mode.Store(0)
			// The first mutation really reaches the engine before its acknowledgement
			// is lost. Candidate compensation must restore the previous configuration.
			candidate := f.change(t)
			candidate.Configuration.RouterDomain = "candidate.example.test"
			preview, err := f.manager.Change(t.Context(), candidate, true, false)
			if err != nil {
				t.Fatal(err)
			}
			candidate.PreviewToken = preview.PreviewToken
			failNext()
			if _, err := f.manager.Change(t.Context(), candidate, false, false); err == nil {
				t.Fatal("uncertain synchronization reported success")
			}
			after, err := observer.ObserveRoutes(t.Context())
			if err != nil || !reflect.DeepEqual(before.Routes, after.Routes) {
				t.Fatal("partial synchronization did not recover", err)
			}
			snapshot, err := f.manager.Snapshot(t.Context())
			if err != nil || snapshot.Configuration.RouterDomain != "example.test" {
				t.Fatal("failed candidate was published", err)
			}
			// Also fail after all backend writes succeed, during the SQLite commit.
			candidate = f.change(t)
			candidate.Configuration.RouterDomain = "commit.example.test"
			preview, err = f.manager.Change(t.Context(), candidate, true, false)
			if err != nil {
				t.Fatal(err)
			}
			candidate.PreviewToken = preview.PreviewToken
			if _, err := f.db.Exec(`CREATE TRIGGER fail_hardening_commit BEFORE UPDATE ON management_configuration WHEN NEW.state='applied' BEGIN SELECT RAISE(ABORT,'fixture'); END;`); err != nil {
				t.Fatal(err)
			}
			if _, err := f.manager.Change(t.Context(), candidate, false, false); err == nil {
				t.Fatal("failed database commit reported success")
			}
			if _, err := f.db.Exec(`DROP TRIGGER fail_hardening_commit`); err != nil {
				t.Fatal(err)
			}
			after, err = observer.ObserveRoutes(t.Context())
			if err != nil || !reflect.DeepEqual(before.Routes, after.Routes) {
				t.Fatal("commit failure did not recover", err)
			}
			candidate = f.change(t)
			candidate.Configuration.Options.DiscoveryIntervalSeconds = 20
			preview, err = f.manager.Change(t.Context(), candidate, true, false)
			if err != nil {
				t.Fatal(err)
			}
			candidate.PreviewToken = preview.PreviewToken
			var wg sync.WaitGroup
			results := make(chan error, 2)
			for range 2 {
				wg.Go(func() { _, err := f.manager.Change(t.Context(), candidate, false, false); results <- err })
			}
			wg.Go(func() {
				if err := f.refresh.Refresh(t.Context()); err != nil {
					t.Error(err)
				}
			})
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
				t.Fatal("configuration CAS was not serialized")
			}
			// Verify actual packet forwarding through each proxy, including aliases and
			// an unrelated route, then reapply after a proxy restart.
			host, portText, _ := net.SplitHostPort(endpoint)
			port, _ := strconv.Atoi(portText)
			routes := []router.Route{{ServerID: "probe", Hostname: "probe.example.test", Backend: router.Backend{Host: host, Port: port}}, {ServerID: "probe", Hostname: "alias.example.test", Backend: router.Backend{Host: host, Port: port}}}
			if err := controller.Reconcile(t.Context(), routes); err != nil {
				t.Fatal(err)
			}
			for _, hostname := range []string{"probe.example.test", "alias.example.test", "foreign.example.test"} {
				assertJavaRoute(t, proxy.address, hostname)
			}
			if err := proxy.restart(); err != nil {
				t.Fatal(err)
			}
			if err := controller.Reconcile(t.Context(), routes); err != nil {
				t.Fatal(err)
			}
			assertJavaRoute(t, proxy.address, "probe.example.test")
			assertJavaRoute(t, proxy.address, "foreign.example.test")
			collision := routes[0]
			collision.ServerID = "foreign-collision"
			collision.Hostname = "foreign.example.test"
			collision.Backend.Host = "192.0.2.60"
			if err := controller.Reconcile(t.Context(), append(routes, collision)); !errors.Is(err, router.ErrUnownedRoute) {
				t.Fatal("foreign collision accepted", err)
			}
			if err := controller.Reconcile(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			assertJavaRoute(t, proxy.address, "foreign.example.test")
		})
	}
}

func writeFixtureVarint(w *bytes.Buffer, n int) {
	for n >= 128 {
		w.WriteByte(byte(n) | 128)
		n >>= 7
	}
	w.WriteByte(byte(n))
}
func fixturePacket(raw []byte) []byte {
	var b bytes.Buffer
	writeFixtureVarint(&b, len(raw))
	b.Write(raw)
	return b.Bytes()
}
func readFixturePacket(conn net.Conn) ([]byte, error) {
	n := 0
	for i := range 5 {
		var b [1]byte
		if _, err := io.ReadFull(conn, b[:]); err != nil {
			return nil, err
		}
		n |= int(b[0]&127) << (7 * i)
		if b[0]&128 == 0 {
			if n > 131072 {
				return nil, errors.New("fixture packet too large")
			}
			raw := make([]byte, n)
			_, err := io.ReadFull(conn, raw)
			return raw, err
		}
	}
	return nil, errors.New("invalid fixture packet")
}
func javaFixture(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	t.Cleanup(func() { listener.Close(); wg.Wait() })
	wg.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(3 * time.Second))
				if _, err := readFixturePacket(conn); err != nil {
					return
				}
				if _, err := readFixturePacket(conn); err != nil {
					return
				}
				raw := []byte(`{"version":{"name":"Fixture","protocol":767},"players":{"max":20,"online":1},"description":{"text":"fixture"}}`)
				var body bytes.Buffer
				body.WriteByte(0)
				writeFixtureVarint(&body, len(raw))
				body.Write(raw)
				conn.Write(fixturePacket(body.Bytes()))
			})
		}
	})
	return listener.Addr().String()
}
func assertJavaRoute(t *testing.T, address, hostname string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	var handshake bytes.Buffer
	handshake.WriteByte(0)
	writeFixtureVarint(&handshake, 767)
	writeFixtureVarint(&handshake, len(hostname))
	handshake.WriteString(hostname)
	binary.Write(&handshake, binary.BigEndian, uint16(25565))
	handshake.WriteByte(1)
	if _, err := conn.Write(append(fixturePacket(handshake.Bytes()), 1, 0)); err != nil {
		t.Fatal(err)
	}
	response, err := readFixturePacket(conn)
	if err != nil || !strings.Contains(string(response), `"name":"Fixture"`) {
		t.Fatal("real proxy did not forward Java status", err)
	}
}
