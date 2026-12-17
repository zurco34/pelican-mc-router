package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/retry"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/settings"
)

const activationCompensationTimeout = 5 * time.Second

var errPrimaryPanelInitialization = errors.New("initialize primary Pelican connection")

type SettingsStore interface {
	IsSetupComplete() (bool, error)
	Load() (settings.Settings, error)
}

type SecretResolver interface {
	Resolve(string) ([]byte, error)
}

type SecretResolverFunc func(string) ([]byte, error)

func (f SecretResolverFunc) Resolve(name string) ([]byte, error) { return f(name) }

type RouteSynchronizer interface {
	Sync(context.Context, router.RouteSource) error
}

type DiagnosticsRouteSynchronizer interface {
	SyncWithResult(context.Context, router.RouteSource) (router.ReconciliationResult, error)
}

type ReconciliationObserver interface {
	ObserveReconciliation(ReconciliationStatus)
}

// ReconciliationEventRecorder persists an allowlisted reconciliation outcome.
// Implementations must not retain errors, route identities, or other topology.
type ReconciliationEventRecorder interface {
	RecordReconciliation(context.Context, ReconciliationOutcome, router.ReconciliationResult) error
}

type RefreshTask struct {
	alerts interface {
		ObserveControlPlane(context.Context, string, string, bool, bool) error
	}
	monitoringEvents interface {
		RecordOperational(context.Context, time.Time, bool, bool) error
	}
	credentials    *credentials.Vault
	panelTransport pelican.TransportFactory
	refreshLock    chan struct{}

	store               SettingsStore
	timeout             time.Duration
	retry               retry.Config
	wildcardBackendHost string
	manager             *Manager
	synchronizer        RouteSynchronizer
	tracker             *ReconciliationTracker
	observer            ReconciliationObserver
	recorder            ReconciliationEventRecorder
	secretResolver      SecretResolver
	policySource        router.PolicySource
	destinations        discovery.DestinationResolver
	publishedRoutes     []router.Route
	discoveryStore      DiscoveryStore
	panels              *panels.Store
	snapshots           *SnapshotStore
	discoveryState      discoveryState
}

func (r *RefreshTask) WithPolicySource(source router.PolicySource) *RefreshTask {
	r.policySource = source
	return r
}

func (r *RefreshTask) WithSecretResolver(resolver SecretResolver) *RefreshTask {
	r.secretResolver = resolver
	return r
}

func (r *RefreshTask) WithReconciliationEventRecorder(recorder ReconciliationEventRecorder) *RefreshTask {
	r.recorder = recorder
	return r
}

func NewRefreshTask(
	store SettingsStore,
	timeout time.Duration,
	wildcardBackendHost string,
	manager *Manager,
	synchronizer RouteSynchronizer,
	tracker *ReconciliationTracker,
	observer ReconciliationObserver,
	retryConfigs ...retry.Config,
) *RefreshTask {
	var retryConfig retry.Config
	if len(retryConfigs) > 0 {
		retryConfig = retryConfigs[0]
	}

	return &RefreshTask{
		refreshLock:         make(chan struct{}, 1),
		store:               store,
		timeout:             timeout,
		retry:               retryConfig,
		wildcardBackendHost: wildcardBackendHost,
		manager:             manager,
		synchronizer:        synchronizer,
		tracker:             tracker,
		observer:            observer,
	}
}
func (r *RefreshTask) Refresh(ctx context.Context) error {
	if err := r.acquire(ctx); err != nil {
		return err
	}
	defer r.release()
	r.tracker.Start()
	r.observe()

	discoveryService, routingService, err := r.buildRuntimeServices()
	if err != nil {
		r.tracker.CompleteRuntimeBuildFailure()
		r.observe()
		r.record(ctx)
		return fmt.Errorf("build runtime services: %w", err)
	}
	if routingService == nil {
		if r.tracker.Snapshot().RecoveryRequired && r.synchronizer != nil {
			stats, err := synchronizeRoutes(ctx, r.synchronizer, emptyRouteSource{})
			if err == nil {
				err = r.finishRouteWrite(ctx)
			}
			if err != nil {
				r.tracker.CompleteRouteSynchronizationFailure(stats)
				r.observe()
				r.record(ctx)
				return errors.Join(ErrRecoveryRequired, err)
			}
		}
		r.publishedRoutes = nil
		r.manager.Set(nil, nil)
		r.tracker.CompleteNotConfigured()
		r.observe()
		r.record(ctx)
		return nil
	}
	var hasRecoverySnapshot bool
	// A partial first scan needs the same last-known-good facts as a later
	// scan. Seed without backend writes so confirmed fresh facts still decide
	// the first synchronization, including suspension and deletion.
	if inventory, ok := discoveryService.(*Inventory); ok && r.manager.Discovery() == nil {
		if saved, err := r.loadSavedInventory(ctx); err == nil {
			hasRecoverySnapshot = true
			inventory.seed(saved.Servers, saved.RefreshedAt, saved.Report)
		}
	}
	source, desired, err := r.prepareRoutes(ctx, discoveryService, routingService)
	if inventory, ok := discoveryService.(*Inventory); ok && inventory.Report().State != "" {
		report := inventory.Report()
		r.setReport(report)
		if report.State != "complete" && !hasRecoverySnapshot && r.manager.Routing() == nil {
			if r.tracker.Snapshot().RecoveryRequired {
				err = errors.Join(err, ErrRecoveryRequired)
			} else if len(report.Panels) > 1 {
				err = errors.Join(err, ErrInventoryUnavailable)
			}
		}
	}
	if err != nil {
		r.tracker.completeFailure("discovery unavailable", router.ReconciliationResult{})
		r.observe()
		r.record(ctx)
		return fmt.Errorf("prepare route inventory: %w", err)
	}

	result := router.ReconciliationResult{}
	if r.synchronizer != nil {
		if err := r.startRouteWrite(ctx, true); err != nil {
			r.tracker.CompleteInventoryPersistenceFailure(result)
			r.observe()
			r.record(ctx)
			return err
		}
		result, err = synchronizeRoutes(ctx, r.synchronizer, source)
		if err != nil {
			if _, production := r.synchronizer.(*router.Synchronizer); production && r.manager.Routing() != nil {
				err = r.compensateRoutes(err, r.publishedRoutes)
			}
			r.tracker.CompleteRouteSynchronizationFailure(result)
			r.observe()
			r.record(ctx)
			return fmt.Errorf("synchronize routes: %w", err)
		}
	}

	r.publishedRoutes = desired
	r.manager.Set(
		discoveryService,
		routingService,
	)
	if inventory, ok := discoveryService.(*Inventory); ok {
		if err := r.saveInventory(ctx, inventory, desired); err != nil {
			r.tracker.CompleteInventoryPersistenceFailure(result)
			r.observe()
			r.record(ctx)
			return fmt.Errorf("persist inventory: %w", err)
		}
		if err := r.finishRouteWrite(ctx); err != nil {
			r.tracker.CompleteInventoryPersistenceFailure(result)
			r.observe()
			r.record(ctx)
			return err
		}
		if report := inventory.Report(); report.State == "partial" {
			r.tracker.CompleteDiscoveryIncomplete(result)
			r.observe()
			r.record(ctx)
			return report.Err()
		}
	}
	r.tracker.CompleteSuccess(result)
	r.observe()
	r.record(ctx)
	log.Info().
		Int("desired_routes", result.Desired).
		Int("created_routes", result.Created).
		Int("updated_routes", result.Updated).
		Int("deleted_routes", result.Deleted).
		Bool("routes_changed", result.Changed).
		Msg("reconciliation completed")

	return nil
}

// Activate serializes candidate reconciliation, durable promotion, and runtime
// publication. The persistence callback must not perform network I/O.
func (r *RefreshTask) Activate(ctx context.Context, value settings.Settings, persist func() error) error {
	if err := r.acquire(ctx); err != nil {
		return err
	}
	defer r.release()
	return r.activateAndTrackLocked(ctx, value, persist)
}

// ActivateSetup keeps staging, reconciliation, promotion, and publication
// under one activation owner so a second setup request cannot replace a
// singleton pending candidate before the first request promotes it.
func (r *RefreshTask) ActivateSetup(ctx context.Context, value settings.Settings, stage func() (string, error), promote func(string) error) error {
	if err := r.acquire(ctx); err != nil {
		return err
	}
	defer r.release()
	generation, err := stage()
	if err != nil {
		return fmt.Errorf("stage candidate setup: %w", err)
	}
	return r.activateAndTrackLocked(ctx, value, func() error { return promote(generation) })
}

func (r *RefreshTask) activateAndTrackLocked(ctx context.Context, value settings.Settings, persist func() error) error {
	r.tracker.Start()
	r.observe()
	result, err := r.activateLocked(ctx, value, persist)
	if err != nil {
		r.tracker.CompleteRuntimeBuildFailure()
		r.observe()
		r.record(ctx)
		return err
	}
	r.tracker.CompleteSuccess(result)
	r.observe()
	r.record(ctx)
	return nil
}

func (r *RefreshTask) activateLocked(ctx context.Context, value settings.Settings, persist func() error) (router.ReconciliationResult, error) {
	previous := r.manager.Routing()
	discoveryService, routingService, err := r.buildRuntimeServicesFor(value)
	if err != nil {
		return router.ReconciliationResult{}, fmt.Errorf("build candidate runtime services: %w", err)
	}
	source, desired, err := r.prepareRoutes(ctx, discoveryService, routingService)
	if err != nil {
		return router.ReconciliationResult{}, fmt.Errorf("prepare candidate routes: %w", err)
	}
	if _, production := r.synchronizer.(*router.Synchronizer); production && previous != nil {
		previous = fixedRoutes(r.publishedRoutes)
	}
	if inventory, ok := discoveryService.(*Inventory); ok && inventory.Report().State != "" && inventory.Report().State != "complete" {
		return router.ReconciliationResult{}, errors.New("candidate discovery is incomplete")
	}
	synchronizationAttempted := false
	compensate := func(primary error) error {
		if !synchronizationAttempted || r.synchronizer == nil {
			return primary
		}

		// A candidate synchronization can partially mutate a backend even when it
		// returns an error. Keep the activation owner lock while restoring the
		// previous desired state (or the empty managed set for fresh setup).
		cleanup, cancel := context.WithTimeout(context.Background(), activationCompensationTimeout)
		defer cancel()
		restore := previous
		if restore == nil {
			var restoreErr error
			restore, restoreErr = r.previousRoutingService(cleanup)
			if restoreErr != nil {
				r.tracker.setRecoveryRequired(true)
				return errors.Join(primary, ErrRecoveryRequired, fmt.Errorf("build compensation runtime: %w", restoreErr))
			}
		}
		if restore == nil {
			restore = emptyRouteSource{}
		}

		if _, err := synchronizeRoutes(cleanup, r.synchronizer, restore); err != nil {
			r.tracker.setRecoveryRequired(true)
			return errors.Join(primary, ErrRecoveryRequired, fmt.Errorf("compensate candidate activation: %w", err))
		}
		if err := r.finishRouteWrite(cleanup); err != nil {
			return errors.Join(primary, ErrRecoveryRequired, err)
		}
		return primary
	}
	if r.synchronizer != nil {
		if err := r.startRouteWrite(ctx, false); err != nil {
			return router.ReconciliationResult{}, err
		}
		synchronizationAttempted = true
		result, err := synchronizeRoutes(ctx, r.synchronizer, source)
		if err != nil {
			return result, compensate(fmt.Errorf("synchronize candidate routes: %w", err))
		}
		if err := ctx.Err(); err != nil {
			return result, compensate(err)
		}
		if err := persist(); err != nil {
			return result, compensate(fmt.Errorf("persist candidate activation: %w", err))
		}
		r.publishedRoutes = desired
		r.manager.Set(discoveryService, routingService)
		if inventory, ok := discoveryService.(*Inventory); ok {
			r.setReport(inventory.Report())
			if err := r.saveInventory(ctx, inventory, desired); err != nil {
				return result, fmt.Errorf("persist activated inventory: %w", err)
			}
		}
		if err := r.finishRouteWrite(ctx); err != nil {
			return result, err
		}
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return router.ReconciliationResult{}, compensate(err)
	}
	if err := persist(); err != nil {
		return router.ReconciliationResult{}, compensate(fmt.Errorf("persist candidate activation: %w", err))
	}
	r.manager.Set(discoveryService, routingService)
	return router.ReconciliationResult{}, nil
}

// previousRoutingService reconstructs a durable active runtime only when a
// prior configured state exists. It deliberately does not publish the result.
func (r *RefreshTask) previousRoutingService(ctx context.Context) (RoutingService, error) {
	configured, err := r.store.IsSetupComplete()
	if err != nil {
		return nil, fmt.Errorf("determine previous setup status: %w", err)
	}
	if !configured {
		return nil, nil
	}
	value, err := r.store.Load()
	if err != nil {
		return nil, fmt.Errorf("load previous settings: %w", err)
	}
	discoveryService, routingService, err := r.buildRuntimeServicesFor(value)
	if err != nil {
		return nil, fmt.Errorf("build previous runtime services: %w", err)
	}
	source, _, err := r.prepareRoutes(ctx, discoveryService, routingService)
	if err != nil {
		return nil, fmt.Errorf("prepare compensation routes: %w", err)
	}
	return source, nil
}

type emptyRouteSource struct{}

func (emptyRouteSource) Routes(context.Context) ([]router.Route, error) { return nil, nil }

func (r *RefreshTask) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case r.refreshLock <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *RefreshTask) release() {
	<-r.refreshLock
}

func synchronizeRoutes(
	ctx context.Context,
	synchronizer RouteSynchronizer,
	source router.RouteSource,
) (router.ReconciliationResult, error) {
	if diagnostics, ok := synchronizer.(DiagnosticsRouteSynchronizer); ok {
		return diagnostics.SyncWithResult(ctx, source)
	}

	err := synchronizer.Sync(ctx, source)
	return router.ReconciliationResult{}, err
}

func (r *RefreshTask) observe() {
	if r.observer != nil {
		r.observer.ObserveReconciliation(r.tracker.Snapshot())
	}
}

func (r *RefreshTask) record(ctx context.Context) {
	status := r.tracker.Snapshot()
	if status.LastOutcome == nil || status.InProgress {
		return
	}
	if r.recorder != nil {
		if err := r.recorder.RecordReconciliation(ctx, *status.LastOutcome, status.RouteChanges); err != nil {
			log.Warn().Msg("record reconciliation history failed")
		}
	}
	if r.monitoringEvents != nil && status.LastError != nil && status.LastCompletedAt != nil {
		discovery := *status.LastError == "discovery incomplete" || *status.LastError == "discovery unavailable"
		routing := *status.LastError == "route synchronization failed"
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := r.monitoringEvents.RecordOperational(bounded, *status.LastCompletedAt, routing, discovery); err != nil {
			log.Warn().Msg("record monitoring incident failed")
		}
	}
	if r.alerts != nil {
		panel, routing := "", ""
		report := r.DiscoveryReport()
		if status.LastStartedAt != nil && !report.AttemptedAt.Before(*status.LastStartedAt) {
			switch {
			case report.State == "complete":
				panel = "online"
			case report.Reason == "server_list_unavailable" || report.Reason == "eggs_unavailable":
				panel = "offline"
			}
			for _, current := range report.Panels {
				if current.State == "failed" || current.Reason == "eggs_unavailable" {
					panel = "offline"
				}
			}
		}
		if *status.LastOutcome == ReconciliationOutcomeSuccess {
			routing = "online"
		}
		if status.LastError != nil && *status.LastError == "route synchronization failed" {
			routing = "offline"
		}
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := r.alerts.ObserveControlPlane(bounded, panel, routing, status.ConsecutiveFailures >= 3, status.RecoveryRequired); err != nil {
			log.Warn().Msg("record control-plane notification failed")
		}
	}

}

func (r *RefreshTask) WithMonitoringEvents(recorder interface {
	RecordOperational(context.Context, time.Time, bool, bool) error
}) *RefreshTask {
	r.monitoringEvents = recorder
	return r
}

func (r *RefreshTask) ReconciliationTracker() *ReconciliationTracker {
	return r.tracker
}

func (r *RefreshTask) Run(ctx context.Context) error {
	return r.Refresh(ctx)
}

func (r *RefreshTask) buildRuntimeServices() (
	DiscoveryService,
	RoutingService,
	error,
) {
	setupComplete, err := r.store.IsSetupComplete()
	if err != nil {
		return nil, nil, fmt.Errorf(
			"determine setup status: %w",
			err,
		)
	}

	if !setupComplete {
		return nil, nil, nil
	}

	runtimeSettings, err := r.store.Load()
	if err != nil {
		return nil, nil, fmt.Errorf(
			"load runtime settings: %w",
			err,
		)
	}
	return r.buildRuntimeServicesFor(runtimeSettings)
}

func (r *RefreshTask) buildRuntimeServicesFor(runtimeSettings settings.Settings) (DiscoveryService, RoutingService, error) {
	return r.buildRuntimeWithPolicy(runtimeSettings, r.policySource)
}

func (r *RefreshTask) buildRuntimeWithPolicy(runtimeSettings settings.Settings, policies router.PolicySource) (DiscoveryService, RoutingService, error) {
	return r.buildRuntimeCandidate(runtimeSettings, policies, nil, nil)
}
func (r *RefreshTask) buildRuntimeCandidate(runtimeSettings settings.Settings, policies router.PolicySource, configuration *discovery.Configuration, transport http.RoundTripper) (DiscoveryService, RoutingService, error) {
	var extra []panels.Connection
	if r.panels != nil {
		var err error
		extra, err = r.panels.List(context.Background())
		if err != nil {
			return nil, nil, fmt.Errorf("load Pelican panels: %w", err)
		}
	}
	return r.buildRuntimeWithPanels(runtimeSettings, policies, configuration, transport, extra)
}

func (r *RefreshTask) buildRuntimeWithPanels(runtimeSettings settings.Settings, policies router.PolicySource, configuration *discovery.Configuration, transport http.RoundTripper, extra []panels.Connection) (DiscoveryService, RoutingService, error) {
	cfg := discovery.Configuration{}
	if configuration != nil {
		cfg = *configuration
	} else if r.discoveryStore != nil {
		saved, err := r.discoveryStore.Load(context.Background())
		if err != nil {
			return nil, nil, fmt.Errorf("load discovery rules: %w", err)
		}
		cfg = saved.Configuration
	}
	var source DiscoveryService
	if len(extra) == 0 {
		ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
		defer cancel()
		client, err := r.primaryClient(ctx, runtimeSettings, transport)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", errPrimaryPanelInitialization, err)
		}
		source = r.discoveryClient(client, cfg, policies, nil)
	} else {
		for _, panel := range extra {
			if panel.URL == canonicalPanelURL(runtimeSettings.PelicanURL) {
				return nil, nil, panels.ErrConflict
			}
		}
		source = r.panelDiscovery(runtimeSettings, cfg, transport, policies, extra)
	}

	inventory := NewInventory(source)
	if current, ok := r.manager.Discovery().(*Inventory); ok {
		servers, at, err := current.Snapshot()
		if err == nil {
			inventory.seed(servers, at, current.Report())
		}
	}
	routingService, err := router.New(inventory, runtimeSettings.RouterDomain, router.WithPolicySource(policies))
	if err != nil {
		return nil, nil, fmt.Errorf("create routing service: %w", err)
	}
	return inventory, routingService, nil
}

func (r *RefreshTask) primaryClient(ctx context.Context, runtimeSettings settings.Settings, transport http.RoundTripper) (*pelican.Client, error) {
	key, err := r.panelCredential(runtimeSettings)
	if err != nil {
		return nil, err
	}
	if runtimeSettings.PelicanCiphertext != "" && r.panelTransport == nil {
		return nil, management.ErrPanelPolicy
	}

	if transport == nil && r.panelTransport != nil {
		var err error
		transport, err = r.panelTransport(ctx, runtimeSettings.PelicanURL)
		if err != nil {
			return nil, errors.New("panel destination policy denied")
		}
	}
	pelicanClient, err := pelican.NewClient(pelican.Config{
		Transport: transport,
		BaseURL:   runtimeSettings.PelicanURL,
		APIKey:    key,
		Timeout:   r.timeout,
		Retry:     r.retry,
	})
	if err != nil {
		return nil, fmt.Errorf(
			"create Pelican client: %w",
			err,
		)
	}

	return pelicanClient, nil
}

func (r *RefreshTask) discoveryClient(client *pelican.Client, cfg discovery.Configuration, policies discovery.PolicySource, identity func(string) string) *discovery.Service {
	return discovery.New(
		client,
		discovery.WithWildcardBackendHost(r.wildcardBackendHost),
		discovery.WithServerConfiguration(policies, r.destinations),
		discovery.WithConfiguration(cfg),
		discovery.WithServerIdentity(identity),
	)
}

// Prepare the exact snapshot used by production synchronization so
// compensation can restore the last published plan even after policy edits.
func (r *RefreshTask) prepareRoutes(ctx context.Context, discovery DiscoveryService, routing RoutingService) (RoutingService, []router.Route, error) {
	if _, production := r.synchronizer.(*router.Synchronizer); !production {
		return routing, nil, nil
	}
	inventory := discovery.(*Inventory)
	if err := inventory.Refresh(ctx); err != nil {
		return nil, nil, err
	}
	routes, err := routing.Routes(ctx)
	return fixedRoutes(routes), routes, err
}

func (r *RefreshTask) WithCredentialVault(vault *credentials.Vault) *RefreshTask {
	r.credentials = vault
	return r
}

func (r *RefreshTask) panelCredential(value settings.Settings) (string, error) {
	if value.PelicanCiphertext != "" {
		raw, err := r.credentials.Open("pelican:"+value.PelicanURL, value.PelicanCiphertext)
		if err != nil {
			return "", err
		}
		defer clear(raw)
		return string(raw), nil
	}
	if value.PelicanSecretName != "" {
		if r.secretResolver == nil {
			return "", errors.New("mounted credential unavailable")
		}
		raw, err := r.secretResolver.Resolve(value.PelicanSecretName)
		if err != nil {
			return "", errors.New("mounted credential unavailable")
		}
		defer clear(raw)
		return string(raw), nil
	}
	return value.PelicanAPIKey, nil
}

func (r *RefreshTask) WithNotificationObserver(observer interface {
	ObserveControlPlane(context.Context, string, string, bool, bool) error
}) *RefreshTask {
	r.alerts = observer
	return r
}
