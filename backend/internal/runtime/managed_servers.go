package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

var ErrServerManagementUnavailable = errors.New("server management is unavailable until setup and reconciliation complete")

type ServerPolicyStore interface {
	router.PolicySource
	Create(context.Context, routepolicy.Policy) (routepolicy.Policy, error)
	UpdateServer(context.Context, routepolicy.Policy, int64) (routepolicy.Policy, error)
	DeleteServer(context.Context, string, int64) error
}

type ManagedServers struct {
	refresh *RefreshTask
	store   ServerPolicyStore
}

func NewManagedServers(refresh *RefreshTask, store ServerPolicyStore, destinations discovery.DestinationResolver) *ManagedServers {
	refresh.destinations = destinations
	return &ManagedServers{refresh: refresh, store: store}
}

type ServerChange struct {
	ID              string
	RequestID       string
	Mode            string
	Revision        int64
	Configuration   routepolicy.ServerConfiguration
	PrimaryHostname string
	Aliases         []string
}

type ServerChangeResult struct {
	ID       string
	Revision int64
	Routes   []router.Route
	Status   string
	Degraded bool
}

type fixedPolicies []routepolicy.Policy

func (p fixedPolicies) List(context.Context) ([]routepolicy.Policy, error) { return p, nil }

type fixedRoutes []router.Route

func (r fixedRoutes) Routes(context.Context) ([]router.Route, error) { return r, nil }

// SerializePolicyChange also covers the original hostname policy API so a
// validated server candidate cannot race a legacy policy mutation.
func (r *RefreshTask) SerializePolicyChange(ctx context.Context, change func() error) error {
	if err := r.acquire(ctx); err != nil {
		return err
	}
	defer r.release()
	if r.tracker.Snapshot().RecoveryRequired {
		return ErrRecoveryRequired
	}
	return change()
}

func (s *ManagedServers) List(ctx context.Context) ([]routepolicy.Policy, error) {
	return s.store.List(ctx)
}

// Change previews or applies an entire candidate. It never writes a preview.
func (s *ManagedServers) Change(ctx context.Context, change ServerChange, preview bool) (ServerChangeResult, error) {
	r := s.refresh
	if err := r.acquire(ctx); err != nil {
		return ServerChangeResult{}, err
	}
	defer r.release()

	if r.manager.Routing() == nil || r.synchronizer == nil {
		return ServerChangeResult{}, ErrServerManagementUnavailable
	}
	if r.tracker.Snapshot().RecoveryRequired {
		return ServerChangeResult{}, ErrRecoveryRequired
	}
	if err := validateServerChange(change); err != nil {
		return ServerChangeResult{}, err
	}

	policies, err := s.store.List(ctx)
	if err != nil {
		return ServerChangeResult{}, fmt.Errorf("read active server policies: %w", err)
	}
	id := change.ID
	if change.Mode == "manual" && id == "" {
		var identity uuid.UUID
		var err error
		if change.RequestID == "" {
			identity, err = uuid.NewRandom()
		} else {
			identity, err = uuid.Parse(change.RequestID)
		}
		if err != nil {
			return ServerChangeResult{}, routepolicy.ErrInvalid
		}
		id = "manual-" + identity.String()
	}
	at := slices.IndexFunc(policies, func(p routepolicy.Policy) bool { return p.ServerUUID == id })
	if at < 0 && change.Revision != 0 || at >= 0 && policies[at].Revision != change.Revision {
		return ServerChangeResult{}, routepolicy.ErrConflict
	}
	wasManual := at >= 0 && policies[at].Configuration != nil && policies[at].Configuration.Manual
	if (change.Mode == "delete" && !wasManual) ||
		(change.ID != "" && (change.Mode == "manual") != wasManual && change.Mode != "delete") ||
		(change.Mode == "automatic" && at < 0) {
		return ServerChangeResult{}, routepolicy.ErrInvalid
	}

	policy := routepolicy.Policy{ServerUUID: id, PrimaryHostname: change.PrimaryHostname, Aliases: change.Aliases}
	candidate := slices.Clone(policies)
	switch change.Mode {
	case "delete":
		candidate = slices.Delete(candidate, at, at+1)
	case "automatic":
		policy.PrimaryHostname = ""
		policy.Aliases = nil
		candidate[at] = policy
	default:
		config := change.Configuration
		config.Manual = change.Mode == "manual"
		policy.Configuration = &config
		if at < 0 {
			candidate = append(candidate, policy)
		} else {
			candidate[at] = policy
		}
	}

	active, err := r.store.Load()
	if err != nil {
		return ServerChangeResult{}, fmt.Errorf("load active settings: %w", err)
	}
	before := r.publishedRoutes
	independentChange := change.Mode == "manual" && change.Configuration.LinkedUUID == "" &&
		(at < 0 || wasManual && policies[at].Configuration.LinkedUUID == "")
	cached, planning, err := r.buildRuntimeWithPolicy(active, fixedPolicies(candidate))
	panelUnavailable := errors.Is(err, errPrimaryPanelInitialization)
	if err != nil && (!panelUnavailable || !independentChange) {
		return ServerChangeResult{}, err
	}
	var inventory *Inventory
	var report discovery.Report
	if !panelUnavailable {
		inventory = cached.(*Inventory)
		if saved, err := r.loadSavedInventory(ctx); err == nil {
			inventory.seed(saved.Servers, saved.RefreshedAt, saved.Report)
		}
		err = inventory.Refresh(ctx)
		report = inventory.Report()
	}
	primaryFailed := slices.ContainsFunc(report.Panels, func(panel discovery.PanelReport) bool {
		return panel.ID == discovery.PrimaryPanel && panel.State == "failed"
	})
	if err != nil || primaryFailed && independentChange {
		if report.Reason == "duplicate_manual_link" {
			return ServerChangeResult{}, discovery.ErrServerUnresolved
		}
		if ctx.Err() != nil {
			return ServerChangeResult{}, ctx.Err()
		}
		if !independentChange {
			return ServerChangeResult{}, err
		}
		// Only explicit independent destinations can be validated without Pelican.
		inventory, planning, err = r.manualOutagePlan(ctx, active.RouterDomain, candidate, policy)
		if err != nil {
			return ServerChangeResult{}, err
		}
	}
	facts, _, err := inventory.Snapshot()
	if err != nil {
		return ServerChangeResult{}, err
	}
	if (change.Mode == "override" || change.Mode == "manual") && !inventory.TargetResolved(id) {
		for _, entry := range inventory.Report().Entries {
			if entry.UUID != id {
				continue
			}
			if entry.Reason == "destination_unresolved" && change.Configuration.BackendHost != "" {
				return ServerChangeResult{}, router.ErrDestinationDenied
			}
			if entry.Reason == "allocation_unassigned" {
				return ServerChangeResult{}, discovery.ErrAllocationNotAssigned
			}
		}
		return ServerChangeResult{}, discovery.ErrServerUnresolved
	}
	if change.Mode == "override" && !slices.ContainsFunc(facts, func(server models.MinecraftServer) bool { return server.UUID == id }) {
		return ServerChangeResult{}, routepolicy.ErrNotFound
	}
	desired, err := planning.Routes(ctx)
	if err != nil {
		return ServerChangeResult{}, err
	}
	if change.Mode == "manual" && !change.Configuration.Disabled {
		if index := slices.IndexFunc(facts, func(fact models.MinecraftServer) bool { return fact.UUID == id }); index >= 0 {
			target := facts[index]
			if slices.ContainsFunc(desired, func(route router.Route) bool {
				return route.ServerID != id && discovery.SameDestination(target.BackendIP, target.BackendPort, route.Backend.Host, route.Backend.Port)
			}) {
				return ServerChangeResult{}, discovery.ErrServerUnresolved
			}
		}
	}
	if sync, ok := r.synchronizer.(*router.Synchronizer); ok {
		if err := sync.ValidateTransition(ctx, before, desired); err != nil {
			return ServerChangeResult{}, err
		}
	}
	degraded := inventory.Report().State != "complete"
	if degraded && !sameUnrelatedRoutes(id, before, desired) {
		return ServerChangeResult{}, discovery.ErrServerUnresolved
	}
	result := ServerChangeResult{ID: id, Revision: change.Revision, Routes: desired, Status: "preview", Degraded: degraded}
	if preview {
		return result, nil
	}
	live, err := router.New(inventory, active.RouterDomain, router.WithPolicySource(r.policySource))
	if err != nil {
		return ServerChangeResult{}, err
	}

	if err := r.startRouteWrite(ctx, false); err != nil {
		return ServerChangeResult{}, err
	}
	r.tracker.Start()
	r.observe()
	stats, err := synchronizeRoutes(ctx, r.synchronizer, fixedRoutes(desired))
	if err == nil {
		err = ctx.Err()
	}
	atomicStore, atomicSave := s.store.(interface {
		ChangeServer(context.Context, routepolicy.Policy, int64, bool, func(*sql.Tx) error) (int64, error)
	})
	atomicSave = atomicSave && r.snapshots != nil
	if err == nil {
		if atomicSave {
			result.Revision, err = atomicStore.ChangeServer(ctx, policy, change.Revision, change.Mode == "delete", func(tx *sql.Tx) error {
				return r.commitSnapshot(ctx, tx, active.PelicanURL+"\x00"+active.RouterDomain, inventory, desired)
			})
		} else {
			var saved routepolicy.Policy
			switch {
			case change.Mode == "delete":
				err = s.store.DeleteServer(ctx, id, change.Revision)
			case at < 0:
				saved, err = s.store.Create(ctx, policy)
			default:
				saved, err = s.store.UpdateServer(ctx, policy, change.Revision)
			}
			result.Revision = saved.Revision
		}
	}
	if err != nil {
		err = r.compensateRoutes(err, before)
		r.tracker.CompleteRouteSynchronizationFailure(stats)
		r.observe()
		r.record(ctx)
		return ServerChangeResult{}, err
	}

	r.setReport(inventory.Report())
	r.publishedRoutes = desired
	r.manager.Set(inventory, live)
	result.Status = "applied"
	var snapshotErr error
	if atomicSave {
		r.tracker.setRecoveryRequired(false)
	} else {
		cleanup, cancel := cleanupContext()
		defer cancel()
		snapshotErr = r.saveInventory(cleanup, inventory, desired)
		if snapshotErr == nil {
			snapshotErr = r.finishRouteWrite(cleanup)
		}
	}
	if snapshotErr != nil {
		result.Status = "applied_with_recovery_warning"
		r.tracker.CompleteInventoryPersistenceFailure(stats)
	} else if degraded {
		r.tracker.CompleteDiscoveryIncomplete(stats)
	} else {
		r.tracker.CompleteSuccess(stats)
	}
	r.observe()
	r.record(ctx)
	return result, nil
}

func validateServerChange(change ServerChange) error {
	if (change.RequestID != "" && (change.ID != "" || len(change.RequestID) != 36)) || change.Revision < 0 || len(change.ID) > 128 || len(change.PrimaryHostname) > 253 || len(change.Aliases) > 32 {
		return routepolicy.ErrInvalid
	}
	for _, alias := range change.Aliases {
		if strings.TrimSpace(alias) == "" || len(alias) > 253 {
			return routepolicy.ErrInvalid
		}
	}
	cfg := change.Configuration
	if cfg.LinkedUUID != "" && (cfg.LinkedUUID == change.ID || change.Mode != "manual" || len(cfg.LinkedUUID) > 128 ||
		strings.TrimSpace(cfg.LinkedUUID) != cfg.LinkedUUID) {
		return routepolicy.ErrInvalid
	}
	if cfg.AllocationID < 0 || cfg.BackendPort < 0 || cfg.BackendPort > 65535 || len(cfg.BackendHost) > 253 ||
		strings.IndexFunc(cfg.BackendHost, unicode.IsSpace) >= 0 {
		return routepolicy.ErrInvalid
	}
	if change.Mode == "automatic" || change.Mode == "delete" {
		if cfg != (routepolicy.ServerConfiguration{}) || change.PrimaryHostname != "" || len(change.Aliases) != 0 {
			return routepolicy.ErrInvalid
		}
	}
	if err := router.ValidatePolicyNames(change.PrimaryHostname, change.Aliases); err != nil {
		return err
	}
	switch change.Mode {
	case "manual":
		if cfg.Name == "" || len(cfg.Name) > 120 || strings.IndexFunc(cfg.Name, unicode.IsControl) >= 0 ||
			cfg.BackendHost == "" || cfg.BackendPort == 0 || cfg.AllocationID != 0 || cfg.ForceMinecraft || change.PrimaryHostname == "" {
			return routepolicy.ErrInvalid
		}
	case "override", "automatic", "delete":
		if change.ID == "" || cfg.Name != "" {
			return routepolicy.ErrInvalid
		}
	default:
		return routepolicy.ErrInvalid
	}
	return nil
}
