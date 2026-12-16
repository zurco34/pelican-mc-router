package monitoring

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/zurco34/pelican-mc-router/internal/router"
)

type Service struct {
	alerts interface {
		ObserveChecks(context.Context, []Result) error
	}
	history    *HistoryStore
	provider   func(context.Context) (Config, error)
	wake       chan struct{}
	cfg        Config
	source     Source
	policy     Policy
	resolver   Resolver
	dialer     Dialer
	observer   Observer
	manual     Policy
	routes     router.RouteObserver
	gate       chan struct{}
	mu         sync.RWMutex
	report     Report
	nextManual time.Time
	cursor     string // last scheduled target begun, owned by gate
}

func New(cfg Config, source Source, policy Policy, observer Observer) (*Service, error) {
	if cfg.Interval < 10*time.Second || cfg.Interval > 24*time.Hour || cfg.Timeout < 100*time.Millisecond || cfg.Timeout > 10*time.Second || cfg.Concurrency < 1 || cfg.Concurrency > 16 || cfg.PublicPort < 1 || cfg.PublicPort > 65535 || source == nil || policy == nil {
		return nil, errors.New("invalid monitoring configuration")
	}
	if len(cfg.ExpectedProxyIPs) > 32 {
		return nil, errors.New("too many expected proxy addresses")
	}
	for _, raw := range cfg.ExpectedProxyIPs {
		ip, err := netip.ParseAddr(raw)
		if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() {
			return nil, errors.New("invalid expected proxy address")
		}
	}
	cfg.ExpectedProxyIPs = append([]string{}, cfg.ExpectedProxyIPs...)
	s := &Service{cfg: cfg, source: source, policy: policy, resolver: net.DefaultResolver, dialer: &net.Dialer{}, observer: observer, gate: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
	s.report = s.emptyReport()
	return s, nil
}
func (s *Service) emptyReport() Report { return s.emptyReportFor(s.cfg) }
func (s *Service) emptyReportFor(cfg Config) Report {
	return Report{configurationKey: configurationKey(cfg), Network: "control_plane", IntervalSeconds: int(cfg.Interval / time.Second), TimeoutMS: cfg.Timeout.Milliseconds(), Concurrency: cfg.Concurrency, ExpectedDNSConfigured: len(cfg.ExpectedProxyIPs) > 0, State: "pending", BackendState: "unavailable", ObservationSource: "unavailable", Results: []Result{}, RouteDifferences: []RouteDifference{}}
}
func fingerprint(t Target) string {
	data, _ := json.Marshal(t)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// WithResolver replaces DNS resolution before the service starts (for isolated deployments and tests).
func (s *Service) WithResolver(resolver Resolver) *Service {
	if resolver != nil {
		s.resolver = resolver
	}
	return s
}
func (s *Service) WithRoutes(reader router.RouteObserver) *Service { s.routes = reader; return s }
func (s *Service) WithManualPolicy(policy Policy) *Service         { s.manual = policy; return s }

// Snapshot returns a detached cached report. It invalidates results against
// current cached inventory without performing network requests.
func (s *Service) Snapshot(ctx context.Context) Report {
	s.mu.RLock()
	previousConfiguration := s.report.configurationKey
	raw, _ := json.Marshal(s.report)
	fingerprints := map[string]string{}
	for _, r := range s.report.Results {
		fingerprints[r.ID] = r.fingerprint
	}
	s.mu.RUnlock()
	var report Report
	_ = json.Unmarshal(raw, &report)
	cfg, configErr := s.currentConfiguration(ctx)
	if configErr != nil {
		report.State = "inventory_unavailable"
		report.BackendState = "stale"
		for i, r := range report.Results {
			report.Results[i] = unknown(r.ID, r.Name, "inventory_unavailable")
		}
		return report
	}
	report.IntervalSeconds = int(cfg.Interval / time.Second)
	report.TimeoutMS = cfg.Timeout.Milliseconds()
	report.Concurrency = cfg.Concurrency
	report.ExpectedDNSConfigured = len(cfg.ExpectedProxyIPs) > 0
	targets, err := s.source.Targets(ctx)
	if err != nil {
		report.State = "inventory_unavailable"
		report.BackendState = "stale"
		for i := range report.Results {
			report.Results[i] = unknown(report.Results[i].ID, report.Results[i].Name, "inventory_unavailable")
		}
		return report
	}
	targets = append([]Target{}, targets...)
	sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
	previous := map[string]Result{}
	for _, r := range report.Results {
		r.fingerprint = fingerprints[r.ID]
		previous[r.ID] = r
	}
	if len(targets) != len(previous) {
		report.BackendState = "stale"
	}
	report.Results = []Result{}
	report.Omitted = 0
	if len(targets) > MaxTargets {
		report.Omitted = len(targets) - MaxTargets
		// Keep the latest sampled window visible even when it falls outside
		// the first MaxTargets identities in the inventory.
		sampled := make([]Target, 0, MaxTargets)
		for _, t := range targets {
			if _, ok := previous[t.ID]; ok {
				sampled = append(sampled, t)
			}
			if len(sampled) == MaxTargets {
				break
			}
		}
		for _, t := range targets {
			if len(sampled) == MaxTargets {
				break
			}
			if _, ok := previous[t.ID]; !ok {
				sampled = append(sampled, t)
			}
		}
		targets = sampled
		sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
	}
	for _, t := range targets {
		r, ok := previous[t.ID]
		expired := ok && !r.CheckedAt.IsZero() && time.Since(r.CheckedAt) > 2*cfg.Interval
		if !ok || previousConfiguration != configurationKey(cfg) || r.fingerprint != fingerprint(t) || expired {
			report.BackendState = "stale"
			r = unknown(t.ID, t.Name, "pending")
			r.Stale = t.Stale || expired
		} else {
			r.DNS = append([]DNSResult{}, r.DNS...)
		}
		report.Results = append(report.Results, r)
	}
	return report
}
func unknown(id, name, reason string) Result {
	return Result{ID: id, Name: name, State: "unknown", Reason: reason, TCP: "unknown", Minecraft: "unknown", RouteState: "unknown", DNS: []DNSResult{}}
}

// Run serializes scheduled and interactive work. Manual traffic is globally
// throttled even when the HTTP limiter is not installed by a test consumer.
func (s *Service) Run(ctx context.Context, id string) error {
	select {
	case s.gate <- struct{}{}:
	default:
		return ErrBusy
	}
	defer func() { <-s.gate }()
	if id != "" {
		s.mu.Lock()
		if time.Now().Before(s.nextManual) {
			s.mu.Unlock()
			return ErrBusy
		}
		s.nextManual = time.Now().Add(5 * time.Second)
		s.mu.Unlock()
	}
	cfg, err := s.currentConfiguration(ctx)
	if err != nil {
		return err
	}
	budget := cfg.Interval
	if budget > 30*time.Second {
		budget = 30 * time.Second
	}
	if id != "" && budget > 12*time.Second {
		budget = 12 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	targets, err := s.source.Targets(ctx)
	if err != nil {
		s.mu.Lock()
		s.report.State = "inventory_unavailable"
		s.report.BackendState = "stale"
		s.mu.Unlock()
		if s.observer != nil {
			s.observer.ObserveMonitoring(s.Snapshot(ctx))
		}
		return errors.New("diagnostic inventory unavailable")
	}
	targets = append([]Target{}, targets...)
	sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
	inventory := targets
	if id != "" {
		index := sort.Search(len(targets), func(i int) bool { return targets[i].ID >= id })
		if index == len(targets) || targets[index].ID != id {
			return ErrNotFound
		}
		targets = targets[index : index+1]
	} else if len(targets) > 0 {
		start := sort.Search(len(targets), func(i int) bool { return targets[i].ID > s.cursor })
		targets = append(slices.Clone(targets[start:]), targets[:start]...)
	}
	report := s.emptyReportFor(cfg)
	report.State = "complete"
	report.BackendState = "unavailable"
	report.ObservationSource = "unavailable"
	if len(targets) > MaxTargets {
		report.Omitted = len(targets) - MaxTargets
		targets = targets[:MaxTargets]
	}
	observed := router.ObservedRoutes{}
	if s.routes != nil {
		observationTimeout := cfg.Timeout
		if observationTimeout > 2*time.Second {
			observationTimeout = 2 * time.Second
		}
		bounded, done := context.WithTimeout(ctx, observationTimeout)
		observed, err = s.routes.ObserveRoutes(bounded)
		done()
		if err == nil {
			report.BackendState = "matched"
			report.ObservationSource = observed.Source
		}
	}
	desired := map[string]bool{}
	for _, t := range targets {
		for _, domain := range t.Domains {
			desired[domain] = true
		}
	}
	// Extra entries are meaningful only for a full scan. Foreign entries never
	// contribute, and observations cannot mutate either backend.
	if report.Omitted > 0 && report.BackendState != "unavailable" {
		report.BackendState = "partial"
	}
	if id == "" && report.Omitted == 0 && report.BackendState != "unavailable" {
		for domain := range observed.Managed {
			if !desired[domain] {
				report.ExtraManaged++
			}
		}
		if report.ExtraManaged > 0 {
			report.BackendState = "drift"
		}
	}
	if report.BackendState != "unavailable" {
		report.RouteDifferences, report.DifferencesOmitted = routeDifferences(targets, observed, id == "" && report.Omitted == 0)
	}
	report.Results = make([]Result, len(targets))
	begun := make([]bool, len(targets))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for w := 0; w < cfg.Concurrency; w++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				t := targets[i]
				begun[i] = ctx.Err() == nil
				r := s.check(ctx, t, cfg)
				r.RouteState = routeState(t, observed, report.BackendState != "unavailable")
				report.Results[i] = r
			}
		}()
	}
dispatch:
	for i := range targets {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	workers.Wait()
	for i, t := range targets {
		if begun[i] && id == "" {
			s.cursor = t.ID
		}
		if report.Results[i].ID == "" {
			result := unknown(t.ID, t.Name, "cycle_timeout")
			result.fingerprint = fingerprint(t)
			result.Stale = t.Stale
			result.RouteState = routeState(t, observed, report.BackendState != "unavailable")
			report.Results[i] = result
		}
	}
	for _, r := range report.Results {
		if r.RouteState == "missing" || r.RouteState == "mismatch" {
			report.BackendState = "drift"
		}
	}
	report.LastCompletedAt = time.Now().UTC()
	if s.alerts != nil {
		alertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		if err := s.alerts.ObserveChecks(alertCtx, report.Results); err != nil {
			log.Warn().Msg("record notification signals failed")
		}
		cancel()
	}
	if s.history != nil {
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		if err := s.history.record(persist, report.Results, cfg.Interval, report.LastCompletedAt); err != nil {
			log.Warn().Msg("save monitoring history failed")
		}
		cancel()
	}
	if ctx.Err() != nil || report.Omitted > 0 {
		report.State = "partial"
	}
	s.mu.Lock()
	if id != "" || report.State == "partial" {
		byID := make(map[string]Target, len(inventory))
		for _, target := range inventory {
			byID[target.ID] = target
		}
		report.Results = mergeObservations(s.report, report, byID, observed, cfg.Interval)
	}
	if id != "" {
		cached := s.report
		if cached.configurationKey != report.configurationKey {
			cached = s.emptyReportFor(cfg)
		}
		cached.Results = report.Results
		cached.State = "partial"
		cached.BackendState = "partial"
		cached.ObservationSource = report.ObservationSource
		report = cached
	}
	s.report = report
	s.mu.Unlock()
	if s.observer != nil {
		read, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		s.observer.ObserveMonitoring(s.Snapshot(read))
		cancel()
	}
	return ctx.Err()
}

// A timeout placeholder never displaces a fresh observation for the same
// target. Completed checks get first claim on the bounded cache.
func mergeObservations(previous, current Report, inventory map[string]Target, observed router.ObservedRoutes, interval time.Duration) []Result {
	results := make([]Result, 0, min(MaxTargets, len(inventory)))
	seen := make(map[string]bool, cap(results))
	expired := make(map[string]bool)
	for _, result := range current.Results {
		if result.Reason != "cycle_timeout" {
			results = append(results, result)
			seen[result.ID] = true
		}
	}
	if previous.configurationKey == current.configurationKey {
		latest := slices.Clone(previous.Results)
		sort.SliceStable(latest, func(i, j int) bool { return latest[i].CheckedAt.After(latest[j].CheckedAt) })
		for _, result := range latest {
			target, present := inventory[result.ID]
			if len(results) == MaxTargets {
				break
			}
			if seen[result.ID] || !present || result.fingerprint != fingerprint(target) {
				continue
			}
			if result.CheckedAt.IsZero() {
				expired[result.ID] = result.Stale
				continue
			}
			if current.LastCompletedAt.Sub(result.CheckedAt) > 2*interval {
				expired[result.ID] = true
				continue
			}
			result.RouteState = routeState(target, observed, current.BackendState != "unavailable")
			results = append(results, result)
			seen[result.ID] = true
		}
	}
	for _, result := range current.Results {
		if len(results) == MaxTargets {
			break
		}
		if !seen[result.ID] {
			result.Stale = result.Stale || inventory[result.ID].Stale || expired[result.ID]
			results = append(results, result)
		}
	}
	return results
}
func (s *Service) Serve(ctx context.Context) error {
	for {
		_ = s.Run(ctx, "")
		cfg, err := s.currentConfiguration(ctx)
		if err != nil {
			cfg = s.cfg
		}
		timer := time.NewTimer(cfg.Interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		case <-s.wake:
			timer.Stop()
		}
	}
}
func routeState(t Target, observed router.ObservedRoutes, available bool) string {
	if len(t.Domains) == 0 {
		return "not_configured"
	}
	if !available {
		return "unknown"
	}
	for _, name := range t.Domains {
		actual, ok := observed.Routes[name]
		if !ok {
			return "missing"
		}
		host, port, err := net.SplitHostPort(actual)
		if err != nil || !sameHost(host, t.Host) || port != strconv.Itoa(t.Port) {
			return "mismatch"
		}
	}
	return "matched"
}
func sameHost(a, b string) bool {
	left, le := netip.ParseAddr(a)
	right, re := netip.ParseAddr(b)
	if le == nil && re == nil {
		return left.Unmap() == right.Unmap()
	}
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}

func configurationKey(cfg Config) string {
	raw, _ := json.Marshal(cfg)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func (s *Service) WithConfigurationSource(provider func(context.Context) (Config, error)) *Service {
	s.provider = provider
	return s
}
func (s *Service) currentConfiguration(ctx context.Context) (Config, error) {
	if s.provider != nil {
		return s.provider(ctx)
	}
	return s.cfg, nil
}
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) WithNotificationObserver(observer interface {
	ObserveChecks(context.Context, []Result) error
}) *Service {
	s.alerts = observer
	return s
}
