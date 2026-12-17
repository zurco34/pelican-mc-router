package monitoring

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

type policyFunc func(context.Context, string) (string, error)

func (f policyFunc) Resolve(ctx context.Context, host string) (string, error) { return f(ctx, host) }

type dialFunc func(context.Context, string, string) (net.Conn, error)

func (f dialFunc) DialContext(ctx context.Context, n, a string) (net.Conn, error) {
	return f(ctx, n, a)
}

type observeFunc func(context.Context) (router.ObservedRoutes, error)

func (f observeFunc) ObserveRoutes(ctx context.Context) (router.ObservedRoutes, error) { return f(ctx) }

type testDNS struct {
	ips     []netip.Addr
	records []*net.SRV
	failure bool
}

func (d testDNS) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	if d.failure {
		return nil, errors.New("private upstream diagnostic")
	}
	return d.ips, nil
}
func (d testDNS) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	if d.failure {
		return "", nil, &net.DNSError{IsNotFound: true}
	}
	return "", d.records, nil
}
func fixture(t *testing.T, targets *[]Target) *Service {
	t.Helper()
	s, err := New(Config{Interval: 10 * time.Second, Timeout: 100 * time.Millisecond, Concurrency: 2, PublicPort: 25565}, SourceFunc(func(context.Context) ([]Target, error) { return append([]Target{}, (*targets)...), nil }), policyFunc(func(context.Context, string) (string, error) { return "192.0.2.3", nil }), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.resolver = testDNS{ips: []netip.Addr{netip.MustParseAddr("192.0.2.90")}}
	return s
}
func target() Target {
	return Target{ID: "synthetic-id", Name: "Synthetic", Host: "backend.example.test", Port: 25565, Domains: []string{"mc.example.test"}, Enabled: true}
}
func responseDial(payload string) Dialer {
	return dialFunc(func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			_ = server.SetDeadline(time.Now().Add(time.Second))
			r := bufio.NewReader(server)
			n, err := readVarInt(r)
			if err != nil {
				return
			}
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return
			}
			n, err = readVarInt(r)
			if err != nil {
				return
			}
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return
			}
			var b bytes.Buffer
			b.WriteByte(0)
			writeVarInt(&b, uint32(len(payload)))
			b.WriteString(payload)
			_, _ = server.Write(packet(b.Bytes()))
		}()
		return client, nil
	})
}

const goodStatus = `{"version":{"name":"Paper 1.21"},"players":{"online":4,"max":20},"description":"not retained","sample":["private-name"]}`

func TestProbeStatesAndDestinationAuthorization(t *testing.T) {
	for _, tt := range []struct {
		name, state, reason                                   string
		deny, restricted, disabled, connectFailure, badStatus bool
	}{
		{name: "online", state: "online", reason: "java_status"},
		{name: "offline", state: "offline", reason: "connect_failed", connectFailure: true},
		{name: "status unknown", state: "unknown", reason: "status_failed", badStatus: true},
		{name: "blocked", state: "unknown", reason: "policy_denied", deny: true},
		{name: "manual cannot bypass policy", state: "unknown", reason: "policy_denied", restricted: true},
		{name: "disabled", state: "unknown", reason: "disabled", disabled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			targets := []Target{target()}
			targets[0].Restricted = tt.restricted
			targets[0].Enabled = !tt.disabled
			s := fixture(t, &targets)
			var calls int
			wire := responseDial(goodStatus)
			if tt.badStatus {
				wire = responseDial(`{"players":{}}`)
			}
			s.dialer = dialFunc(func(ctx context.Context, n, a string) (net.Conn, error) {
				calls++
				if a != "192.0.2.3:25565" {
					t.Error("dialed unpinned address")
				}
				if tt.connectFailure {
					return nil, errors.New("credential-like synthetic detail")
				}
				return wire.DialContext(ctx, n, a)
			})
			if tt.deny {
				s.policy = policyFunc(func(context.Context, string) (string, error) { return "", errors.New("denied detail") })
			}
			if err := s.Run(t.Context(), ""); err != nil {
				t.Fatal(err)
			}
			r := s.Snapshot(t.Context()).Results[0]
			if r.State != tt.state || r.Reason != tt.reason {
				t.Fatalf("state=%s reason=%s", r.State, r.Reason)
			}
			if (tt.deny || tt.disabled || tt.restricted) && calls != 0 {
				t.Fatal("unauthorized connection")
			}
			if tt.state == "online" && (r.Players == nil || *r.Players != 4 || r.MaxPlayers == nil || *r.MaxPlayers != 20 || r.Version != "Paper 1.21" || r.LatencyMS == nil) {
				t.Fatal("status facts missing")
			}
			data, _ := json.Marshal(r)
			if strings.Contains(string(data), "credential-like") || strings.Contains(string(data), "private-name") {
				t.Fatal("raw data retained")
			}
		})
	}
}
func TestDNSAndRouteEvidenceSeparateFromReachability(t *testing.T) {
	for _, tt := range []struct {
		name, address, srv, route string
		expected                  bool
		records                   []*net.SRV
		failure                   bool
	}{
		{name: "resolution only", address: "resolved_unverified", srv: "resolved_unverified", route: "matched", records: []*net.SRV{{Target: "proxy.example.test.", Port: 25565}}},
		{name: "verified", address: "verified", srv: "verified", route: "matched", expected: true, records: []*net.SRV{{Target: "proxy.example.test.", Port: 25565}}},
		{name: "wrong srv port", address: "verified", srv: "port_mismatch", route: "mismatch", expected: true, records: []*net.SRV{{Target: "proxy.example.test.", Port: 25566}}},
		{name: "missing dns", address: "unresolved", srv: "absent", route: "missing", failure: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			targets := []Target{target()}
			s := fixture(t, &targets)
			s.dialer = responseDial(goodStatus)
			s.resolver = testDNS{ips: []netip.Addr{netip.MustParseAddr("192.0.2.90")}, records: tt.records, failure: tt.failure}
			if tt.expected {
				s.cfg.ExpectedProxyIPs = []string{"192.0.2.90"}
			}
			routes := map[string]string{}
			if tt.route == "matched" {
				routes[targets[0].Domains[0]] = "backend.example.test:25565"
			}
			if tt.route == "mismatch" {
				routes[targets[0].Domains[0]] = "192.0.2.8:25565"
			}
			s.WithRoutes(observeFunc(func(context.Context) (router.ObservedRoutes, error) {
				return router.ObservedRoutes{Routes: routes, Source: "mc_router_api"}, nil
			}))
			if err := s.Run(t.Context(), ""); err != nil {
				t.Fatal(err)
			}
			r := s.Snapshot(t.Context()).Results[0]
			if r.State != "online" || r.RouteState != tt.route || r.DNS[0].AddressState != tt.address || r.DNS[0].SRVState != tt.srv {
				t.Fatalf("unexpected independent observations %+v", r)
			}
		})
	}
}
func TestConcurrencyBudgetsCooldownAndCancellation(t *testing.T) {
	targets := []Target{}
	for i := 0; i < 8; i++ {
		v := target()
		v.ID = fmt.Sprint(i)
		targets = append(targets, v)
	}
	s := fixture(t, &targets)
	var active, peak atomic.Int32
	started := make(chan struct{}, 1)
	s.dialer = dialFunc(func(ctx context.Context, _, _ string) (net.Conn, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	finished := make(chan error, 1)
	go func() { finished <- s.Run(t.Context(), "") }()
	<-started
	if err := s.Run(t.Context(), "0"); !errors.Is(err, ErrBusy) {
		t.Fatal("overlapping scan accepted")
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if peak.Load() > 2 || peak.Load() == 0 || active.Load() != 0 {
		t.Fatal("worker bound or cleanup failed")
	}
	s.dialer = responseDial(goodStatus)
	if err := s.Run(t.Context(), "0"); err != nil {
		t.Fatal(err)
	}
	if err := s.Run(t.Context(), "0"); !errors.Is(err, ErrBusy) {
		t.Fatal("manual cooldown bypassed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Serve(ctx); err != nil {
		t.Fatal(err)
	}
}
func TestCachedResultsAreDetachedAndInvalidated(t *testing.T) {
	targets := []Target{target()}
	s := fixture(t, &targets)
	s.dialer = responseDial(goodStatus)
	if err := s.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	r := s.Snapshot(t.Context())
	*r.Results[0].Players = 999
	r.Results[0].DNS[0].Domain = "mutated"
	if fresh := s.Snapshot(t.Context()); *fresh.Results[0].Players != 4 || fresh.Results[0].DNS[0].Domain == "mutated" {
		t.Fatal("mutable cached report escaped")
	}
	targets[0].Port++
	if s.Snapshot(t.Context()).Results[0].State != "unknown" {
		t.Fatal("changed destination retained online state")
	}
	targets[0].Port--
	s.mu.Lock()
	s.report.Results[0].CheckedAt = time.Now().Add(-time.Hour)
	s.mu.Unlock()
	if s.Snapshot(t.Context()).Results[0].State != "unknown" {
		t.Fatal("expired status retained")
	}
	targets = nil
	if len(s.Snapshot(t.Context()).Results) != 0 {
		t.Fatal("removed target retained")
	}
}
func TestExportAndTargetLimit(t *testing.T) {
	targets := []Target{}
	for i := 0; i < MaxTargets+1; i++ {
		v := target()
		v.ID = fmt.Sprint(i)
		v.Enabled = false
		targets = append(targets, v)
	}
	s := fixture(t, &targets)
	if err := s.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	r := s.Snapshot(t.Context())
	if len(r.Results) != MaxTargets || r.Omitted != 1 {
		t.Fatal("target budget not visible")
	}
	data, _ := json.Marshal(Export(r))
	for _, sensitive := range []string{"Synthetic", "backend.example", "mc.example", "server_id", "synthetic-id"} {
		if strings.Contains(string(data), sensitive) {
			t.Fatal("export disclosed topology")
		}
	}
}
func TestConcurrentSnapshotDuringRun(t *testing.T) {
	targets := []Target{target()}
	s := fixture(t, &targets)
	s.dialer = responseDial(goodStatus)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_ = s.Snapshot(t.Context())
			}
		}()
	}
	_ = s.Run(t.Context(), "")
	wg.Wait()
}
func TestRealPolicyDeniesDangerousDestinations(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "169.254.169.254", "100.100.100.200", "fd00:ec2::254", "0.0.0.0", "::1", "example.test"} {
		t.Run(host, func(t *testing.T) {
			targets := []Target{target()}
			targets[0].Host = host
			s := fixture(t, &targets)
			p, err := router.NewDestinationPolicy("10.0.0.0/8,192.0.2.0/24,fd00::/8", "")
			if err != nil {
				t.Fatal(err)
			}
			s.policy = p
			s.dialer = dialFunc(func(context.Context, string, string) (net.Conn, error) {
				t.Error("denied target dialed")
				return nil, errors.New("denied")
			})
			_ = s.Run(t.Context(), "")
			if s.Snapshot(t.Context()).Results[0].Reason != "policy_denied" {
				t.Fatal("unsafe destination not blocked")
			}
		})
	}
}

func TestManualHostnamePolicyIsRecheckedBeforePinnedIP(t *testing.T) {
	targets := []Target{target()}
	targets[0].Restricted = true
	targets[0].AuthorizationHost = "manual.example.test"
	s := fixture(t, &targets)
	var dialed bool
	s.manual = policyFunc(func(_ context.Context, host string) (string, error) {
		if host == "manual.example.test" {
			return "", router.ErrDestinationDenied
		}
		return host, nil
	})
	s.dialer = dialFunc(func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("unexpected")
	})
	_ = s.Run(t.Context(), "")
	if dialed || s.Snapshot(t.Context()).Results[0].Reason != "policy_denied" {
		t.Fatal("original hostname authorization was bypassed")
	}
}
func TestUnknownIDNeverDialsAndBackendFailureDoesNotInventRouteMatch(t *testing.T) {
	targets := []Target{target()}
	s := fixture(t, &targets)
	var calls int
	s.dialer = dialFunc(func(ctx context.Context, n, a string) (net.Conn, error) {
		calls++
		return responseDial(goodStatus).DialContext(ctx, n, a)
	})
	if err := s.Run(t.Context(), "unregistered"); !errors.Is(err, ErrNotFound) || calls != 0 {
		t.Fatal("unregistered target was probed")
	}
	s.WithRoutes(observeFunc(func(context.Context) (router.ObservedRoutes, error) {
		return router.ObservedRoutes{}, errors.New("private control endpoint")
	}))
	if err := s.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	report := s.Snapshot(t.Context())
	if report.BackendState != "unavailable" || report.Results[0].RouteState != "unknown" || report.Results[0].State != "online" {
		t.Fatal("backend configuration and service reachability were conflated")
	}
}
func TestExtraManagedRoutesAndDNSMismatch(t *testing.T) {
	targets := []Target{target()}
	s := fixture(t, &targets)
	s.cfg.ExpectedProxyIPs = []string{"192.0.2.91"}
	s.dialer = responseDial(goodStatus)
	s.WithRoutes(observeFunc(func(context.Context) (router.ObservedRoutes, error) {
		return router.ObservedRoutes{Routes: map[string]string{"mc.example.test": "backend.example.test:25565", "extra.example.test": "192.0.2.2:25565", "foreign.example.test": "192.0.2.8:25565"}, Managed: map[string]bool{"extra.example.test": true}, Source: "mc_router_api"}, nil
	}))
	_ = s.Run(t.Context(), "")
	report := s.Snapshot(t.Context())
	if report.ExtraManaged != 1 || report.BackendState != "drift" || report.Results[0].DNS[0].AddressState != "address_mismatch" {
		t.Fatal("missing independent drift evidence")
	}
}
func TestConfigValidation(t *testing.T) {
	targets := []Target{}
	base := Config{Interval: time.Minute, Timeout: time.Second, Concurrency: 4, PublicPort: 25565}
	for _, change := range []func(*Config){func(c *Config) { c.Interval = time.Millisecond }, func(c *Config) { c.Timeout = 0 }, func(c *Config) { c.Concurrency = 17 }, func(c *Config) { c.ExpectedProxyIPs = []string{"https://example.test"} }, func(c *Config) { c.PublicPort = 0 }} {
		cfg := base
		change(&cfg)
		if _, err := New(cfg, SourceFunc(func(context.Context) ([]Target, error) { return targets, nil }), policyFunc(func(context.Context, string) (string, error) { return "", nil }), nil); err == nil {
			t.Fatal("invalid deployment configuration accepted")
		}
	}
}
func TestCancellationUnblocksStatusIO(t *testing.T) {
	targets := []Target{target()}
	s := fixture(t, &targets)
	started := make(chan struct{})
	closed := make(chan struct{})
	s.dialer = dialFunc(func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() { defer close(closed); defer server.Close(); close(started); _, _ = io.Copy(io.Discard, server) }()
		return client, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, "") }()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("status I/O blocked shutdown")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("probe connection leaked")
	}
}
func TestRouteDifferencesAreDetailedBoundedAndSanitized(t *testing.T) {
	targets := []Target{target()}
	s := fixture(t, &targets)
	s.dialer = responseDial(goodStatus)
	s.WithRoutes(observeFunc(func(context.Context) (router.ObservedRoutes, error) {
		return router.ObservedRoutes{Routes: map[string]string{"mc.example.test": "https://userinfo:private@internal.invalid", "extra.example.test": "192.0.2.5:25565"}, Managed: map[string]bool{"extra.example.test": true}, Source: "mc_router_api"}, nil
	}))
	_ = s.Run(t.Context(), "")
	report := s.Snapshot(t.Context())
	if len(report.RouteDifferences) != 2 || report.RouteDifferences[1].Observed != "invalid destination" {
		t.Fatal("unsafe or missing route comparison")
	}
	data, _ := json.Marshal(report)
	if strings.Contains(string(data), "private@") || strings.Contains(string(data), "userinfo") {
		t.Fatal("untrusted route string disclosed")
	}
	names := map[string]bool{}
	routes := map[string]string{}
	for i := 0; i < maxDifferences+1; i++ {
		name := fmt.Sprint(i) + ".example.test"
		names[name] = true
		routes[name] = "192.0.2.5:25565"
	}
	differences, omitted := routeDifferences(nil, router.ObservedRoutes{Routes: routes, Managed: names}, true)
	if len(differences) != maxDifferences || omitted != 1 {
		t.Fatal("difference budget not enforced")
	}
}
func TestOperationalConfigChangeInvalidatesOldResults(t *testing.T) {
	targets := []Target{target()}
	s := fixture(t, &targets)
	s.dialer = responseDial(goodStatus)
	cfg := s.cfg
	s.WithConfigurationSource(func(context.Context) (Config, error) { return cfg, nil })
	if err := s.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot(t.Context()).Results[0].State != "online" {
		t.Fatal("missing initial status")
	}
	cfg.ExpectedProxyIPs = []string{"192.0.2.91"}
	if s.Snapshot(t.Context()).Results[0].State != "unknown" {
		t.Fatal("old DNS expectation retained status")
	}
	if err := s.Run(t.Context(), target().ID); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot(t.Context()).Results[0].State != "online" {
		t.Fatal("interactive result lost after operational change")
	}
}

func TestScheduledScansRotatePastTimedOutFrontOfInventory(t *testing.T) {
	targets := make([]Target, MaxTargets+2)
	for i := range targets {
		targets[i] = target()
		targets[i].ID = fmt.Sprintf("%05d", i)
		targets[i].Port = 10000 + i
	}
	service := fixture(t, &targets)
	service.cfg.Concurrency = 1
	service.cursor = targets[MaxTargets-2].ID
	visited := map[string]bool{}
	for range 5 {
		ctx, cancel := context.WithCancel(t.Context())
		service.dialer = dialFunc(func(_ context.Context, _, address string) (net.Conn, error) {
			visited[address] = true
			cancel()
			return nil, context.Canceled
		})
		if err := service.Run(ctx, ""); !errors.Is(err, context.Canceled) {
			t.Fatal("scan should cancel after first started target", err)
		}
		cancel()
	}
	for _, index := range []int{MaxTargets - 1, MaxTargets, MaxTargets + 1, 0, 1} {
		want := net.JoinHostPort("192.0.2.3", fmt.Sprint(targets[index].Port))
		if !visited[want] {
			t.Fatalf("target %d was starved across cancellations", index)
		}
	}
}

func TestCanceledScanKeepsOnlyCompatibleFreshObservations(t *testing.T) {
	targets := []Target{target(), target(), target()}
	targets[0].ID, targets[1].ID, targets[2].ID = "fresh", "expired", "changed"
	service := fixture(t, &targets)
	service.cfg.Concurrency = 1
	service.dialer = responseDial(goodStatus)
	if err := service.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	before := service.Snapshot(t.Context())
	for i := range service.report.Results {
		if service.report.Results[i].ID == "expired" {
			service.report.Results[i].CheckedAt = time.Now().Add(-3 * service.cfg.Interval)
		}
	}
	targets[2].Port++
	ctx, cancel := context.WithCancel(t.Context())
	service.dialer = dialFunc(func(context.Context, string, string) (net.Conn, error) {
		cancel()
		return nil, context.Canceled
	})
	if err := service.Run(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatal("expected incomplete scan", err)
	}
	after := service.Snapshot(t.Context())
	if after.State != "partial" {
		t.Fatal("incomplete scan reported a complete refresh")
	}
	for i, result := range after.Results {
		switch result.ID {
		case "fresh":
			if result.State != "online" || !result.CheckedAt.Equal(before.Results[i].CheckedAt) {
				t.Fatal("incomplete scan replaced a valid observation", result)
			}
		case "expired":
			if result.State != "unknown" || !result.Stale {
				t.Fatal("expired sample was not marked stale", result)
			}
		case "changed":
			if result.State != "unknown" || !result.CheckedAt.IsZero() {
				t.Fatal("old destination sample was reused", result)
			}
		}
	}
}

func TestInventoryReadFailureDoesNotDiscardObservations(t *testing.T) {
	targets := []Target{target()}
	service := fixture(t, &targets)
	service.dialer = responseDial(goodStatus)
	unavailable := false
	service.source = SourceFunc(func(context.Context) ([]Target, error) {
		if unavailable {
			return nil, errors.New("fixture inventory failure")
		}
		return targets, nil
	})
	if err := service.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	before := service.Snapshot(t.Context()).Results[0]
	unavailable = true
	if err := service.Run(t.Context(), ""); err == nil {
		t.Fatal("missing inventory failure")
	}
	if report := service.Snapshot(t.Context()); report.State != "inventory_unavailable" || report.Results[0].State != "unknown" {
		t.Fatal("unavailable inventory should mask observations")
	}
	unavailable = false
	if result := service.Snapshot(t.Context()).Results[0]; result.State != "online" || !result.CheckedAt.Equal(before.CheckedAt) {
		t.Fatal("transient inventory failure discarded a still-valid observation")
	}
}

func TestPartialScanCachePrefersObservationsOverPlaceholdersAtCapacity(t *testing.T) {
	now := time.Now().UTC()
	targets := make(map[string]Target, MaxTargets+1)
	cached := Report{configurationKey: "fixture-configuration"}
	current := Report{configurationKey: cached.configurationKey, LastCompletedAt: now}
	for i := 0; i <= MaxTargets; i++ {
		value := target()
		value.ID = fmt.Sprintf("%05d", i)
		targets[value.ID] = value
		candidate := unknown(value.ID, value.Name, "cycle_timeout")
		candidate.fingerprint = fingerprint(value)
		if i < MaxTargets {
			prior := candidate
			prior.CheckedAt = now.Add(-time.Duration(i+1) * time.Millisecond)
			prior.Reason, prior.State = "java_status", "online"
			cached.Results = append(cached.Results, prior)
		} else {
			candidate.State, candidate.Reason, candidate.CheckedAt = "online", "java_status", now
		}
		current.Results = append(current.Results, candidate)
	}
	result := mergeObservations(cached, current, targets, router.ObservedRoutes{}, time.Minute)
	if len(result) != MaxTargets || result[0].ID != fmt.Sprintf("%05d", MaxTargets) {
		t.Fatalf("new observation lost or cache cap exceeded, entries %d", len(result))
	}
	for _, sample := range result {
		if sample.State != "online" || sample.CheckedAt.IsZero() {
			t.Fatal("placeholder displaced a valid observation")
		}
	}
}
