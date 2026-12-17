package runtime

import (
	"context"
	"database/sql"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/settings"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

func (r *RefreshTask) WithPanels(store *panels.Store) *RefreshTask {
	r.panels = store
	return r
}

func (r *RefreshTask) panelDiscovery(primary settings.Settings, rules discovery.Configuration, transport http.RoundTripper, policies discovery.PolicySource, extra []panels.Connection) discovery.Panels {
	connections := []discovery.Panel{{
		ID: discovery.PrimaryPanel, Name: "Primary panel",
		Scan: func(ctx context.Context, policies discovery.PolicySource, previous []models.MinecraftServer) discovery.Report {
			client, err := r.primaryClient(ctx, primary, transport)
			if err != nil {
				return discovery.UnavailablePanel(previous)
			}
			return r.discoveryClient(client, rules, policies, nil).Scan(ctx, previous)
		},
	}}
	for _, panel := range extra {
		if !panel.Enabled {
			continue
		}
		connections = append(connections, discovery.Panel{ID: panel.ID, Name: panel.Name, Domain: panel.BaseDomain,
			Scan: func(ctx context.Context, policies discovery.PolicySource, previous []models.MinecraftServer) discovery.Report {
				client, err := r.additionalClient(ctx, panel)
				if err != nil {
					return discovery.UnavailablePanel(previous)
				}
				source := discovery.New(client, discovery.WithWildcardBackendHost(r.wildcardBackendHost),
					discovery.WithConfiguration(panel.Discovery), discovery.WithServerConfiguration(policies, r.destinations),
					discovery.WithAuthorizedDestinations(), discovery.WithServerIdentity(func(upstream string) string {
						return discovery.ScopedServerID(panel.ID, upstream)
					}))
				return source.Scan(ctx, previous)
			}})
	}
	return discovery.Panels{Connections: connections, Policies: policies}
}

func (r *RefreshTask) additionalClient(ctx context.Context, panel panels.Connection) (*pelican.Client, error) {
	if r.panelTransport == nil {
		return nil, management.ErrPanelPolicy
	}
	transport, err := r.panelTransport(ctx, panel.URL)
	if err != nil {
		return nil, management.ErrPanelPolicy
	}
	raw, err := r.credentials.Open(panelCredentialScope(panel), panel.Ciphertext)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return pelican.NewClient(pelican.Config{BaseURL: panel.URL, APIKey: string(raw), Timeout: r.timeout, Retry: r.retry, Transport: transport})
}

func panelCredentialScope(panel panels.Connection) string {
	return "panel:" + panel.ID + ":" + panel.URL
}

func (r *RefreshTask) Panels(ctx context.Context) ([]panels.View, error) {
	if r.panels == nil {
		return nil, ErrInventoryUnavailable
	}
	stored, err := r.panels.List(ctx)
	if err != nil {
		return nil, err
	}
	configured, err := r.store.IsSetupComplete()
	if err != nil {
		return nil, err
	}
	if !configured {
		return []panels.View{}, nil
	}
	primary, err := r.store.Load()
	if err != nil {
		return nil, err
	}
	rules := discovery.Configuration{EggIDs: []int{}, NodeFallbacks: map[int]string{}}
	if r.discoveryStore != nil {
		current, err := r.discoveryStore.Load(ctx)
		if err != nil {
			return nil, err
		}
		rules = current.Configuration
	}
	value := panels.Connection{ID: discovery.PrimaryPanel, Name: "Primary panel", URL: primary.PelicanURL, BaseDomain: primary.RouterDomain, Enabled: true, Discovery: rules}
	result := []panels.View{{Connection: value, CredentialsConfigured: primary.PelicanAPIKey != "" || primary.PelicanSecretName != "" || primary.PelicanCiphertext != ""}}
	for _, panel := range stored {
		result = append(result, panels.View{Connection: panel, CredentialsConfigured: panel.Ciphertext != ""})
	}
	report := r.DiscoveryReport()
	for i := range result {
		view := &result[i]
		view.Ciphertext = ""
		view.Status = "pending"
		if !view.Enabled {
			view.Status = "disabled"
			continue
		}
		if len(report.Panels) == 0 && view.ID == discovery.PrimaryPanel && report.State != "" {
			view.Status, view.Reason = report.State, report.Reason
			view.LastAttemptAt, view.LastCompleteDiscovery = report.AttemptedAt, report.LastCompleteAt
		}
		for _, status := range report.Panels {
			if status.ID == view.ID {
				view.Status, view.Reason = status.State, status.Reason
				view.LastAttemptAt, view.LastCompleteDiscovery = status.AttemptedAt, status.LastSuccessAt
			}
		}
	}
	return result, nil
}

func (r *RefreshTask) ChangePanel(ctx context.Context, change panels.Change, test, remove bool) (panels.View, error) {
	if err := r.acquire(ctx); err != nil {
		return panels.View{}, err
	}
	defer r.release()
	if r.panels == nil || r.snapshots == nil || r.synchronizer == nil || r.manager.Routing() == nil {
		return panels.View{}, ErrServerManagementUnavailable
	}
	if !test && r.tracker.Snapshot().RecoveryRequired {
		return panels.View{}, ErrRecoveryRequired
	}
	active, err := r.store.Load()
	if err != nil {
		return panels.View{}, err
	}
	existing, err := r.panels.List(ctx)
	if err != nil {
		return panels.View{}, err
	}
	panel := change.Connection
	index := slices.IndexFunc(existing, func(value panels.Connection) bool { return value.ID == panel.ID })
	if index < 0 && (panel.ID != "" || remove) {
		return panels.View{}, panels.ErrNotFound
	}
	if index < 0 && (panel.Revision != 0 || len(existing) >= panels.MaxAdditional) || index >= 0 && existing[index].Revision != panel.Revision {
		return panels.View{}, panels.ErrConflict
	}
	if remove {
		panel = existing[index]
		if panel.Enabled {
			return panels.View{}, panels.ErrConflict
		}
		if err := r.checkPanelReferences(ctx, panel.ID); err != nil {
			return panels.View{}, err
		}
		existing = slices.Delete(existing, index, index+1)
	} else {
		if err := preparePanel(&panel, active.PelicanURL, existing); err != nil {
			return panels.View{}, err
		}
		var before panels.Connection
		if index >= 0 {
			before = existing[index]
		}
		panel.Ciphertext = before.Ciphertext
		if before.URL != panel.URL && change.APIKey == "" {
			return panels.View{}, management.ErrPanelAuthentication
		}
		if change.APIKey != "" {
			if len(change.APIKey) > 1024 || strings.IndexFunc(change.APIKey, func(r rune) bool {
				return unicode.IsSpace(r) || unicode.IsControl(r)
			}) >= 0 {
				return panels.View{}, management.ErrInvalid
			}
			ciphertext, err := r.credentials.Seal(panelCredentialScope(panel), []byte(change.APIKey))
			if err != nil {
				return panels.View{}, err
			}
			panel.Ciphertext = ciphertext
		}
		if test || change.APIKey != "" || panel.Enabled && !before.Enabled {
			client, err := r.additionalClient(ctx, panel)
			if err != nil {
				return panels.View{}, err
			}
			if err := checkPanelPermissions(ctx, client); err != nil {
				return panels.View{}, err
			}
		}
		if test {
			panel.Ciphertext = ""
			return panels.View{Connection: panel, Status: "connection_verified", CredentialsConfigured: true}, nil
		}
		if index < 0 {
			existing = append(existing, panel)
		} else {
			existing[index] = panel
		}
	}

	cached, live, err := r.buildRuntimeWithPanels(active, r.policySource, nil, nil, existing)
	if err != nil {
		return panels.View{}, err
	}
	inventory := cached.(*Inventory)
	if err := inventory.Refresh(ctx); err != nil {
		return panels.View{}, err
	}
	report := inventory.Report()
	for _, candidate := range report.Panels {
		if candidate.ID == panel.ID && panel.Enabled && candidate.State != "complete" {
			return panels.View{}, discovery.ErrServerUnresolved
		}
	}
	desired, err := live.Routes(ctx)
	if err != nil {
		return panels.View{}, err
	}
	before := r.publishedRoutes
	if sync, ok := r.synchronizer.(*router.Synchronizer); ok {
		if err := sync.ValidateTransition(ctx, before, desired); err != nil {
			return panels.View{}, err
		}
	}
	if err := r.startRouteWrite(ctx, false); err != nil {
		return panels.View{}, err
	}
	r.tracker.Start()
	r.observe()
	stats, err := synchronizeRoutes(ctx, r.synchronizer, fixedRoutes(desired))
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		panel, err = r.panels.Change(ctx, panel, remove, func(tx *sql.Tx) error {
			return r.commitSnapshot(ctx, tx, active.PelicanURL+"\x00"+active.RouterDomain, inventory, desired)
		})
	}
	if err != nil {
		err = r.compensateRoutes(err, before)
		r.tracker.CompleteRouteSynchronizationFailure(stats)
		r.observe()
		r.record(ctx)
		return panels.View{}, err
	}
	r.tracker.setRecoveryRequired(false)
	r.publishedRoutes = desired
	r.manager.Set(inventory, live)
	r.setReport(report)
	if report.State == "partial" {
		r.tracker.CompleteDiscoveryIncomplete(stats)
	} else {
		r.tracker.CompleteSuccess(stats)
	}
	r.observe()
	r.record(ctx)
	panel.Ciphertext = ""
	state := "disabled"
	if panel.Enabled {
		state = "complete"
	}
	return panels.View{Connection: panel, Status: state, CredentialsConfigured: !remove}, nil
}

func preparePanel(panel *panels.Connection, primary string, existing []panels.Connection) error {
	panel.Name = strings.TrimSpace(panel.Name)
	panel.URL = canonicalPanelURL(panel.URL)
	panel.BaseDomain = strings.ToLower(strings.TrimSpace(panel.BaseDomain))
	if panel.Name == "" || len(panel.Name) > 80 || strings.IndexFunc(panel.Name, unicode.IsControl) >= 0 ||
		len(panel.URL) > 2048 || !pelican.ValidEndpoint(panel.URL) || panel.URL == canonicalPanelURL(primary) ||
		!strings.Contains(panel.BaseDomain, ".") || strings.HasSuffix(panel.BaseDomain, ".") ||
		router.ValidatePolicyNames("mc."+panel.BaseDomain, nil) != nil || net.ParseIP(panel.BaseDomain) != nil ||
		discovery.ValidateConfiguration(panel.Discovery) != nil {
		return management.ErrInvalid
	}
	for _, entry := range existing {
		if entry.ID != panel.ID && entry.URL == panel.URL {
			return panels.ErrConflict
		}
	}
	if panel.ID == "" {
		id, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		panel.ID = hex.EncodeToString(id[:])
	}
	panel.Discovery.EggIDs = append([]int{}, panel.Discovery.EggIDs...)
	slices.Sort(panel.Discovery.EggIDs)
	if panel.Discovery.NodeFallbacks == nil {
		panel.Discovery.NodeFallbacks = map[int]string{}
	}
	return nil
}

func canonicalPanelURL(endpoint string) string {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if len(endpoint) > 2048 || !pelican.ValidEndpoint(endpoint) {
		return ""
	}
	value, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	host, port := strings.ToLower(value.Hostname()), value.Port()
	if port == "443" && value.Scheme == "https" || port == "80" && value.Scheme == "http" {
		port = ""
	}
	switch {
	case port != "":
		value.Host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		value.Host = "[" + host + "]"
	default:
		value.Host = host
	}
	return value.String()
}

func (r *RefreshTask) checkPanelReferences(ctx context.Context, id string) error {
	if r.policySource == nil {
		return nil
	}
	policies, err := r.policySource.List(ctx)
	if err != nil {
		return err
	}
	for _, policy := range policies {
		if cfg := policy.Configuration; cfg != nil && cfg.Manual && discovery.ServerPanelID(cfg.LinkedUUID) == id {
			return panels.ErrInUse
		}
	}
	return nil
}
