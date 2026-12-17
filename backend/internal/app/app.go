package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/zurco34/pelican-mc-router/internal/actioncontrol"
	"github.com/zurco34/pelican-mc-router/internal/actionhistory"
	"github.com/zurco34/pelican-mc-router/internal/bootstrap"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/dashboard"
	"github.com/zurco34/pelican-mc-router/internal/dashboardauth"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/dnsmanagement"
	api "github.com/zurco34/pelican-mc-router/internal/http"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/notifications"
	"github.com/zurco34/pelican-mc-router/internal/observability"
	"github.com/zurco34/pelican-mc-router/internal/operationalhistory"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/publicstatus"
	"github.com/zurco34/pelican-mc-router/internal/retry"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
	"github.com/zurco34/pelican-mc-router/internal/scheduler"
	"github.com/zurco34/pelican-mc-router/internal/secretfile"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/internal/setup"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
	"github.com/zurco34/pelican-mc-router/pkg/buildinfo"
	"github.com/zurco34/pelican-mc-router/pkg/config"
)

func Run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	if err := cfg.ValidateInfrastructure(); err != nil {
		return fmt.Errorf("validate configuration: %w", err)
	}

	db, err := sqlite.Open(sqlite.Config{
		Path: cfg.Database.Path,
	})
	if err != nil {
		return fmt.Errorf("open SQLite database: %w", err)
	}
	defer db.Close()

	settingsStore := settings.NewStore(db)
	routePolicyStore := routepolicy.NewStore(db)
	historyStore := operationalhistory.NewStore(db)
	actionHistoryStore := actionhistory.NewStore(db)
	secretReader, err := secretfile.New(cfg.Secrets.Directory)
	if err != nil {
		return fmt.Errorf("create secret reader: %w", err)
	}

	var vault *credentials.Vault
	if dir := cfg.Secrets.EncryptionKeyDirectory; dir != "" {
		keyInfo, keyErr := os.Stat(dir)
		secretInfo, secretErr := os.Stat(cfg.Secrets.Directory)
		if keyErr != nil || secretErr != nil || os.SameFile(keyInfo, secretInfo) {
			return errors.New("credential key directory must be separate from mounted API secrets")
		}
		keyReader, err := secretfile.New(dir)
		if err != nil {
			return fmt.Errorf("open credential key directory: %w", err)
		}
		raw, err := keyReader.Read("keyring")
		if err != nil {
			return fmt.Errorf("read credential keyring: %w", err)
		}
		vault, err = credentials.New(raw)
		clear(raw)
		if err != nil {
			return err
		}
	}

	var panelTransport pelican.TransportFactory
	if cfg.Management.PanelCIDRs != "" {
		panelPolicy, err := router.NewDestinationPolicy(cfg.Management.PanelCIDRs, cfg.Management.PanelDNSSuffixes)
		if err != nil {
			return fmt.Errorf("configure panel policy: %w", err)
		}
		panelTransport = pelican.PinnedTransport(panelPolicy)
	}

	validator := setup.NewPelicanValidator(
		setup.PelicanClientFactoryFunc(
			func(cfg pelican.Config) (setup.PelicanNodeLister, error) {
				if panelTransport != nil {
					bounded, cancel := context.WithTimeout(ctx, cfg.Timeout)
					defer cancel()
					transport, err := panelTransport(bounded, cfg.BaseURL)
					if err != nil {
						return nil, err
					}
					cfg.Transport = transport
				}
				return pelican.NewClient(cfg)
			},
		),
		cfg.Pelican.Timeout,
		toRetryConfig(cfg.Retry),
	)

	runtimeManager := runtime.New()
	reconciliationTracker := runtime.NewReconciliationTracker()
	metricsRegistry, reconciliationMetrics, err := observability.NewRegistry()
	if err != nil {
		return fmt.Errorf("create metrics registry: %w", err)
	}

	routeController, err := newRouteController(*cfg, db)
	if err != nil {
		return fmt.Errorf(
			"create route controller: %w",
			err,
		)
	}

	routeSynchronizer, err := router.NewSynchronizer(
		routeController,
	)
	if err != nil {
		return fmt.Errorf(
			"create route synchronizer: %w",
			err,
		)
	}

	refresher := runtime.NewRefreshTask(
		settingsStore,
		cfg.Pelican.Timeout,
		cfg.Discovery.WildcardBackendHost,
		runtimeManager,
		routeSynchronizer,
		reconciliationTracker,
		reconciliationMetrics,
		toRetryConfig(cfg.Retry),
	).WithSecretResolver(runtime.SecretResolverFunc(secretReader.Read)).WithCredentialVault(vault)
	refresher.WithReconciliationEventRecorder(operationalhistory.NewReconciliationRecorder(historyStore))
	refresher.WithPolicySource(routePolicyStore)
	refresher.WithPanels(panels.NewStore(db))
	refresher.WithDiscovery(discovery.NewStore(db), runtime.NewSnapshotStore(db,
		cfg.Router.Backend+"|"+cfg.MCRouter.APIURL+"|"+cfg.Infrared.ProxiesPath+"|"+cfg.Router.ManualCIDRs+"|"+cfg.Router.ManualDNSSuffixes+"|"+cfg.Discovery.WildcardBackendHost))
	destinations, err := router.NewDestinationPolicy(cfg.Router.ManualCIDRs, cfg.Router.ManualDNSSuffixes)
	if err != nil {
		return fmt.Errorf("configure manual destination policy: %w", err)
	}
	managedServers := runtime.NewManagedServers(refresher, routePolicyStore, destinations)

	monitoringMetrics, err := observability.NewMonitoringMetrics(metricsRegistry)
	if err != nil {
		return fmt.Errorf("create monitoring metrics: %w", err)
	}
	monitor, err := newMonitoring(cfg.Monitoring, refresher, routeController, destinations, monitoringMetrics)
	if err != nil {
		return fmt.Errorf("configure monitoring: %w", err)
	}
	optionsStore := management.NewStore(db, defaultManagementOptions(*cfg))
	if err := optionsStore.Recover(ctx); err != nil {
		return fmt.Errorf("recover operational settings: %w", err)
	}
	updates := make(chan struct{}, 1)
	monitoringHistory, err := monitoring.NewHistoryStore(db, cfg.Monitoring.RetentionDays)
	if err != nil {
		return err
	}
	monitor.WithHistory(monitoringHistory)
	refresher.WithMonitoringEvents(monitoringHistory)

	var notificationTransport pelican.TransportFactory
	if cfg.Notifications.CIDRs != "" {
		policy, err := router.NewDestinationPolicy(cfg.Notifications.CIDRs, cfg.Notifications.DNSSuffixes)
		if err != nil {
			return fmt.Errorf("configure notification network policy: %w", err)
		}
		notificationTransport = pelican.PinnedTransport(policy)
	}
	alerts := notifications.New(db, vault, notificationTransport)
	monitor.WithNotificationObserver(alerts)
	refresher.WithNotificationObserver(alerts)

	configurationManager := runtime.NewConfigurationManager(refresher, settingsStore, routePolicyStore, discovery.NewStore(db), optionsStore, panelTransport, func() {
		select {
		case updates <- struct{}{}:
		default:
		}
		monitor.Wake()
	})
	monitor.WithConfigurationSource(func(ctx context.Context) (monitoring.Config, error) {
		options, err := storedMonitoringOptions(ctx, optionsStore)
		return options.Monitoring.Config(), err
	})
	setupService := setup.NewService(
		settingsStore,
		validator,
		refresher,
		runtime.SecretResolverFunc(secretReader.Read),
	)

	if err := refresher.RecoverPending(ctx); err != nil {
		return fmt.Errorf("read route recovery state: %w", err)
	}
	if err := refresher.Refresh(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return nil
		}

		// A failed upstream refresh leaves the private management interface
		// available for diagnosis. Readiness remains degraded.
		if runtimeManager.Discovery() == nil {
			if restoreErr := refresher.RestoreInventory(ctx); restoreErr != nil {
				log.Warn().Msg("startup inventory unavailable or restoration incomplete")
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}

	runtimeScheduler := scheduler.NewTicker()

	apiServer := api.NewServer(
		runtimeManager,
		setupService,
		reconciliationTracker,
		observability.NewHandler(metricsRegistry),
		buildinfo.Current(),
	).WithConfiguration(configurationManager, routeController.(router.RouteObserver), api.DeploymentInfo{Backend: cfg.Router.Backend, BrowserCredentials: vault != nil, OIDCConfigured: cfg.DashboardAuth.Enabled, ManualCIDRs: cfg.Router.ManualCIDRs, ManualDNSSuffixes: cfg.Router.ManualDNSSuffixes, MonitoringCIDRs: cfg.Monitoring.CIDRs, MonitoringDNSSuffixes: cfg.Monitoring.DNSSuffixes, PanelCIDRs: cfg.Management.PanelCIDRs, PanelDNSSuffixes: cfg.Management.PanelDNSSuffixes}).WithMonitoring(monitor).WithRoutePolicies(routePolicyStore).WithManagedServers(managedServers, refresher).WithDiscovery(refresher).WithDashboard(dashboard.NewService(
		setupService,
		reconciliationTracker,
		buildinfo.Current(),
	)).WithOperationalHistory(historyStore).WithActionHistory(actionHistoryStore).WithActionHistoryReader(actionHistoryStore).WithActionLimiter(actioncontrol.New(time.Second))
	setupComplete, err := settingsStore.IsSetupComplete()
	if err != nil {
		return fmt.Errorf("determine setup status: %w", err)
	}
	if !setupComplete {
		authorizer, err := bootstrap.New(secretReader, cfg.Secrets.BootstrapTokenName)
		if err != nil {
			return fmt.Errorf("create bootstrap authorizer: %w", err)
		}
		apiServer.WithBootstrapAuthorization(authorizer)
	}
	apiServer.WithNotifications(alerts)
	var dnsTransport pelican.TransportFactory
	if cfg.DNSAutomation.CIDRs != "" {
		policy, err := router.NewDestinationPolicy(cfg.DNSAutomation.CIDRs, cfg.DNSAutomation.DNSSuffixes)
		if err != nil {
			return fmt.Errorf("configure DNS provider network policy: %w", err)
		}
		dnsTransport = pelican.PinnedTransport(policy)
	}
	dnsService := dnsmanagement.New(db, vault, dnsmanagement.Factories(dnsTransport)).
		WithAutomation(dnsRouteSource(refresher), dnsAddressFile(cfg.DNSAutomation.PublicIPFile))
	apiServer.WithDNS(dnsService)
	publicPage := publicstatus.New(db, publicStatusSource(refresher, monitor))
	apiServer.WithPublicStatus(publicPage)
	apiServer.WithPanels(refresher)

	if cfg.DashboardAuth.Enabled {
		authorizer, err := dashboardauth.New(ctx, cfg.DashboardAuth)
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil
			}
			return fmt.Errorf("create dashboard authorizer: %w", err)
		}
		apiServer.WithDashboardAuthorization(authorizer)
		apiServer.WithManagementAuthorization(authorizer)
		apiServer.WithDashboardActions(refresher)
	} else {
		apiServer.WithManagementAuthorization(nil)
	}
	httpRouter := apiServer.Router()

	address := serverAddress(cfg.Server)

	log.Info().
		Str("address", address).
		Str("version", buildinfo.Version).
		Str("revision", buildinfo.Revision).
		Msg("starting HTTP server")

	server := newHTTPServer(address, httpRouter, cfg.Server)

	return runLifecycle(ctx, server, func(runtimeCtx context.Context) error {
		workerCtx, cancel := context.WithCancel(runtimeCtx)
		defer cancel()
		results := make(chan error, 5)
		go func() { results <- monitor.Serve(workerCtx) }()
		go func() { results <- alerts.Serve(workerCtx) }()
		go func() { results <- dnsService.Serve(workerCtx) }()
		go func() { results <- publicPage.Serve(workerCtx) }()
		go func() {
			results <- runtimeScheduler.RunDynamic(workerCtx, func(ctx context.Context) (time.Duration, error) {
				options, err := storedMonitoringOptions(ctx, optionsStore)
				if err != nil {
					return cfg.Discovery.Interval, nil
				}
				return time.Duration(options.DiscoveryIntervalSeconds * float64(time.Second)), nil
			}, updates, refresher)
		}()
		first := <-results
		cancel()
		return errors.Join(first, <-results, <-results, <-results, <-results)
	})
}

func toRetryConfig(cfg config.RetryConfig) retry.Config {
	return retry.Config{
		Attempts:       cfg.Attempts,
		InitialBackoff: cfg.InitialBackoff,
		MaxBackoff:     cfg.MaxBackoff,
	}
}

func newHTTPServer(
	address string,
	handler http.Handler,
	cfg config.ServerConfig,
) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}
}

func serverAddress(cfg config.ServerConfig) string {
	return net.JoinHostPort(
		cfg.Host,
		strconv.Itoa(cfg.Port),
	)
}
