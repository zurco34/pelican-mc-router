package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/management"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/internal/secretfile"
	"github.com/zurco34/pelican-mc-router/internal/settings"
)

type ConfigurationManager struct {
	refresh   *RefreshTask
	settings  *settings.Store
	policies  *routepolicy.Store
	discovery *discovery.Store
	store     *management.Store
	changed   func()
}

func NewConfigurationManager(r *RefreshTask, s *settings.Store, p *routepolicy.Store, d *discovery.Store, store *management.Store, transport pelican.TransportFactory, changed func()) *ConfigurationManager {
	r.panelTransport = transport
	return &ConfigurationManager{r, s, p, d, store, changed}
}

type ConfigurationResult struct {
	Status           string         `json:"status"`
	PreviewToken     string         `json:"preview_token"`
	Routes           []router.Route `json:"routes"`
	RouteCount       int            `json:"route_count"`
	RoutesOmitted    int            `json:"routes_omitted"`
	RecoverySnapshot bool           `json:"recovery_snapshot"`
}

func (m *ConfigurationManager) Snapshot(ctx context.Context) (management.Snapshot, error) {
	if err := m.refresh.acquire(ctx); err != nil {
		return management.Snapshot{}, err
	}
	defer m.refresh.release()
	snapshot, _, _, err := m.snapshotLocked(ctx)
	return snapshot, err
}
func (m *ConfigurationManager) snapshotLocked(ctx context.Context) (management.Snapshot, settings.Settings, int64, error) {
	options, revision, state, at, err := m.store.Load(ctx)
	if err != nil {
		return management.Snapshot{}, settings.Settings{}, 0, err
	}
	complete, err := m.settings.IsSetupComplete()
	if err != nil {
		return management.Snapshot{}, settings.Settings{}, 0, err
	}
	var active settings.Settings
	if complete {
		active, err = m.settings.Load()
		if err != nil {
			return management.Snapshot{}, active, 0, err
		}
	}
	rules, err := m.discovery.Load(ctx)
	if err != nil {
		return management.Snapshot{}, active, 0, err
	}
	policies, err := m.policies.List(ctx)
	if err != nil {
		return management.Snapshot{}, active, 0, err
	}
	document := management.Document{SchemaVersion: 1, RouterDomain: active.RouterDomain, Options: options, Discovery: rules.Configuration, Servers: []management.Server{}}
	if pelican.ValidEndpoint(active.PelicanURL) {
		document.PanelURL = active.PelicanURL
	}
	for _, policy := range policies {
		document.Servers = append(document.Servers, management.Server{ID: policy.ServerUUID, PrimaryHostname: policy.PrimaryHostname, Aliases: policy.Aliases, Excluded: policy.Excluded, Configuration: policy.Configuration})
	}
	raw, _ := json.Marshal([]any{document, revision, rules.Revision, policies, complete, active.PelicanURL, active.PelicanSecretName, active.PelicanCiphertext})
	key := fmt.Sprintf("%x", sha256.Sum256(raw))
	report := m.refresh.DiscoveryReport()
	lastDiscovery := report.LastCompleteAt
	for _, panel := range report.Panels {
		if panel.ID == discovery.PrimaryPanel {
			lastDiscovery = panel.LastSuccessAt
		}
	}
	return management.Snapshot{Revision: key, Configuration: document, CredentialConfigured: active.PelicanSecretName != "" || active.PelicanAPIKey != "" || active.PelicanCiphertext != "", BrowserCredentials: m.refresh.credentials != nil, LastDiscoverySuccess: lastDiscovery, Status: state, StatusAt: at}, active, revision, nil
}
func (m *ConfigurationManager) History(ctx context.Context) ([]management.Event, error) {
	return m.store.History(ctx)
}
func (m *ConfigurationManager) Options(ctx context.Context) (management.Options, error) {
	o, _, _, _, err := m.store.Load(ctx)
	return o, err
}
func (m *ConfigurationManager) prepareSettings(ctx context.Context, change management.Change, active settings.Settings) (settings.Settings, http.RoundTripper, error) {
	doc := change.Configuration
	if !pelican.ValidEndpoint(doc.PanelURL) {
		return settings.Settings{}, nil, management.ErrInvalid
	}
	if m.refresh.panelTransport == nil {
		return settings.Settings{}, nil, management.ErrPanelPolicy
	}
	transport, err := m.refresh.panelTransport(ctx, doc.PanelURL)
	if err != nil {
		return settings.Settings{}, nil, management.ErrPanelPolicy
	}
	candidate := active
	candidate.PelicanURL = doc.PanelURL
	candidate.RouterDomain = strings.ToLower(strings.Trim(doc.RouterDomain, " ."))
	if candidate.RouterDomain == "" || router.ValidatePolicyNames(candidate.RouterDomain, nil) != nil {
		return candidate, nil, management.ErrInvalid
	}
	if change.PelicanAPIKey != "" {
		if change.PelicanSecretName != "" || len(change.PelicanAPIKey) > 4096 ||
			strings.TrimSpace(change.PelicanAPIKey) != change.PelicanAPIKey ||
			strings.IndexFunc(change.PelicanAPIKey, unicode.IsControl) >= 0 {
			return candidate, nil, management.ErrInvalid
		}
		raw := []byte(change.PelicanAPIKey)
		defer clear(raw)
		candidate.PelicanCiphertext, err = m.refresh.credentials.Seal("pelican:"+candidate.PelicanURL, raw)
		if err != nil {
			return candidate, nil, err
		}
		candidate.PelicanSecretName = ""
		candidate.PelicanAPIKey = ""
	} else if change.PelicanSecretName != "" {
		if !secretfile.ValidName(change.PelicanSecretName) {
			return candidate, nil, management.ErrInvalid
		}
		candidate.PelicanSecretName = change.PelicanSecretName
		candidate.PelicanCiphertext = ""
		candidate.PelicanAPIKey = ""
	} else if candidate.PelicanCiphertext != "" && candidate.PelicanURL != active.PelicanURL {
		return candidate, nil, credentials.ErrUnavailable
	}
	if candidate.PelicanSecretName == "" && candidate.PelicanAPIKey == "" && candidate.PelicanCiphertext == "" {
		return candidate, nil, credentials.ErrUnavailable
	}
	return candidate, transport, nil
}
func (m *ConfigurationManager) Change(ctx context.Context, change management.Change, preview, bootstrap bool) (result ConfigurationResult, returned error) {
	r := m.refresh
	if err := r.acquire(ctx); err != nil {
		return result, err
	}
	defer r.release()
	snapshot, active, revision, err := m.snapshotLocked(ctx)
	if err != nil {
		return result, err
	}
	complete, err := m.settings.IsSetupComplete()
	if err != nil {
		return result, err
	}
	if bootstrap == complete {
		return result, errors.New("configuration access state changed")
	}
	if change.Revision != snapshot.Revision {
		return result, management.ErrConflict
	}
	if err := management.ValidateDocument(change.Configuration); err != nil {
		return result, err
	}
	raw, _ := json.Marshal(change.Configuration)
	if len(raw) > 3<<20 {
		return result, management.ErrInvalid
	}
	candidate, transport, err := m.prepareSettings(ctx, change, active)
	if err != nil {
		return result, err
	}
	policies := make(fixedPolicies, 0, len(change.Configuration.Servers))
	seen := map[string]bool{}
	for _, server := range change.Configuration.Servers {
		if server.ID == "" || server.ID == "." || server.ID == ".." || strings.IndexFunc(server.ID, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
		}) >= 0 || seen[server.ID] {
			return result, management.ErrInvalid
		}
		seen[server.ID] = true
		mode := "override"
		cfg := routepolicy.ServerConfiguration{}
		if server.Configuration != nil {
			cfg = *server.Configuration
			if cfg.Manual {
				mode = "manual"
			}
		}
		if err := validateServerChange(ServerChange{ID: server.ID, Mode: mode, Configuration: cfg, PrimaryHostname: server.PrimaryHostname, Aliases: server.Aliases}); err != nil {
			return result, management.ErrInvalid
		}
		if server.Excluded && (server.PrimaryHostname != "" || len(server.Aliases) > 0) {
			return result, management.ErrInvalid
		}
		if cfg.BackendHost != "" && !discovery.ValidDestinationHost(cfg.BackendHost) {
			return result, management.ErrInvalid
		}
		if cfg.BackendHost != "" && !cfg.Disabled {
			if r.destinations == nil {
				return result, router.ErrDestinationDenied
			}
			if _, err := r.destinations.Resolve(ctx, cfg.BackendHost); err != nil {
				return result, router.ErrDestinationDenied
			}
		}
		policies = append(policies, server.Policy())
	}
	sort.Slice(policies, func(i, j int) bool { return policies[i].ServerUUID < policies[j].ServerUUID })
	discovered, routing, err := r.buildRuntimeCandidate(candidate, policies, &change.Configuration.Discovery, transport)
	if err != nil {
		return result, errors.New("candidate runtime unavailable")
	}
	inventory := discovered.(*Inventory)
	if err := inventory.Refresh(ctx); err != nil {
		return result, errors.New("candidate discovery failed")
	}
	if inventory.Report().State != "complete" {
		return result, errors.New("candidate discovery incomplete; resolve discovery before applying")
	}
	routes, err := routing.Routes(ctx)
	if err != nil {
		return result, errors.New("candidate route plan conflicts")
	}
	if validator, ok := r.synchronizer.(interface {
		ValidateTransition(context.Context, []router.Route, []router.Route) error
	}); ok {
		if err := validator.ValidateTransition(ctx, r.publishedRoutes, routes); err != nil {
			return result, errors.New("candidate route ownership conflicts")
		}
	}
	withoutToken := change
	withoutToken.PreviewToken = ""
	if withoutToken.PelicanAPIKey != "" {
		withoutToken.PelicanAPIKey = r.credentials.PreviewBinding(withoutToken.PelicanAPIKey)
	}
	tokenData, _ := json.Marshal([]any{withoutToken, routes})
	token := fmt.Sprintf("%x", sha256.Sum256(tokenData))
	result = ConfigurationResult{Status: "preview", PreviewToken: token, Routes: append([]router.Route{}, routes...), RouteCount: len(routes)}
	if len(result.Routes) > 1000 {
		result.RoutesOmitted = len(result.Routes) - 1000
		result.Routes = result.Routes[:1000]
	}
	if preview {
		return result, nil
	}
	if change.PreviewToken == "" || change.PreviewToken != token {
		return ConfigurationResult{}, management.ErrPreview
	}
	live, err := router.New(inventory, candidate.RouterDomain, router.WithPolicySource(r.policySource))
	if err != nil {
		return ConfigurationResult{}, management.ErrInvalid
	}
	if r.synchronizer == nil {
		return ConfigurationResult{}, errors.New("routing backend unavailable")
	}
	if r.tracker.Snapshot().RecoveryRequired {
		return ConfigurationResult{}, ErrRecoveryRequired
	}
	if err := m.store.Mark(ctx, "pending"); err != nil {
		return ConfigurationResult{}, err
	}
	defer func() {
		if returned != nil {
			bounded, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := m.store.Mark(bounded, "failed"); err != nil {
				returned = errors.Join(returned, fmt.Errorf("record failed configuration: %w", err))
			}
		}
	}()
	generation := ""
	if bootstrap {
		generation, err = m.settings.StageSetup(candidate)
		if err != nil {
			return ConfigurationResult{}, err
		}
	}
	if err := r.startRouteWrite(ctx, false); err != nil {
		return ConfigurationResult{}, err
	}
	r.tracker.Start()
	r.observe()
	changes, err := synchronizeRoutes(ctx, r.synchronizer, fixedRoutes(routes))
	if err != nil {
		err = r.compensateRoutes(err, r.publishedRoutes)
		r.tracker.CompleteRouteSynchronizationFailure(changes)
		r.observe()
		r.record(ctx)
		return ConfigurationResult{}, fmt.Errorf("backend synchronization failed; previous settings retained: %w", err)
	}
	if err := m.store.Commit(ctx, change.Configuration.Options, revision, func(tx *sql.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if bootstrap {
			if err := m.settings.PromoteSetupTx(ctx, tx, generation); err != nil {
				return err
			}
		} else {
			if err := m.settings.WriteTx(ctx, tx, candidate); err != nil {
				return err
			}
		}
		if err := m.policies.ReplaceTx(ctx, tx, policies); err != nil {
			return err
		}
		if err := m.discovery.ReplaceTx(ctx, tx, change.Configuration.Discovery); err != nil {
			return err
		}
		if r.snapshots != nil {
			return r.commitSnapshot(ctx, tx, candidate.PelicanURL+"\x00"+candidate.RouterDomain, inventory, routes)
		}
		return nil
	}); err != nil {
		err = r.compensateRoutes(err, r.publishedRoutes)
		r.tracker.CompleteRuntimeBuildFailure()
		r.observe()
		r.record(ctx)
		return ConfigurationResult{}, fmt.Errorf("configuration persistence failed; previous settings retained: %w", err)
	}
	r.publishedRoutes = routes
	r.manager.Set(inventory, live)
	r.setReport(inventory.Report())
	result.Status = "applied"
	result.RecoverySnapshot = true
	r.tracker.setRecoveryRequired(false)
	if result.RecoverySnapshot {
		r.tracker.CompleteSuccess(changes)
	} else {
		r.tracker.CompleteInventoryPersistenceFailure(changes)
	}
	r.observe()
	r.record(ctx)
	if m.changed != nil {
		m.changed()
	}
	return result, nil
}
func (m *ConfigurationManager) TestPanel(ctx context.Context, change management.Change) error {
	if err := m.refresh.acquire(ctx); err != nil {
		return err
	}
	defer m.refresh.release()
	snapshot, active, _, err := m.snapshotLocked(ctx)
	if err != nil {
		return err
	}
	if change.Revision != snapshot.Revision {
		return management.ErrConflict
	}
	if strings.TrimSpace(change.Configuration.RouterDomain) == "" {
		change.Configuration.RouterDomain = "connection-test.invalid"
	}
	candidate, transport, err := m.prepareSettings(ctx, change, active)
	if err != nil {
		return err
	}
	key, err := m.refresh.panelCredential(candidate)
	if err != nil {
		return err
	}
	client, err := pelican.NewClient(pelican.Config{BaseURL: candidate.PelicanURL, APIKey: key, Timeout: m.refresh.timeout, Transport: transport})
	if err != nil {
		return errors.New("panel connection unavailable")
	}
	return checkPanelPermissions(ctx, client)
}

func checkPanelPermissions(ctx context.Context, client *pelican.Client) error {
	if _, err := client.ListNodes(ctx); err != nil {
		return panelCheckError(err)
	}
	if _, err := client.ListEggs(ctx); err != nil {
		return panelCheckError(err)
	}
	servers, complete, err := client.ListServerSnapshot(ctx, false)
	if err != nil {
		return panelCheckError(err)
	}
	if !complete {
		return management.ErrPanelPermissions
	}
	nodes := map[int]bool{}
	for _, server := range servers {
		id := server.Attributes.Node
		if nodes[id] {
			continue
		}
		if len(nodes) >= 128 {
			return management.ErrPanelPermissions
		}
		nodes[id] = true
		if _, err := client.ListNodeAllocations(ctx, id); err != nil {
			return panelCheckError(err)
		}
	}
	return nil
}

func panelCheckError(err error) error {
	if errors.Is(err, pelican.ErrUnauthorized) {
		return management.ErrPanelAuthentication
	}
	return management.ErrPanelPermissions
}
