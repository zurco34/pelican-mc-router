package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/panels"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

type DiscoveryStore interface {
	Load(context.Context) (discovery.Settings, error)
	Save(context.Context, discovery.Settings) (discovery.Settings, error)
}

type SavedInventory struct {
	Servers     []models.MinecraftServer `json:"servers"`
	Routes      []router.Route           `json:"routes"`
	Report      discovery.Report         `json:"report"`
	RefreshedAt time.Time                `json:"refreshed_at"`
	Fingerprint string                   `json:"fingerprint"`
}

type SnapshotStore struct {
	db         *sql.DB
	deployment string
}

func NewSnapshotStore(db *sql.DB, deployment string) *SnapshotStore {
	return &SnapshotStore{db: db, deployment: deployment}
}

func (s *SnapshotStore) Save(ctx context.Context, scope string, state SavedInventory) error {
	return s.save(ctx, s.db, scope, state)
}

func (s *SnapshotStore) save(ctx context.Context, writer recoveryExecutor, scope string, state SavedInventory) error {
	data, err := json.Marshal(state)
	if err != nil {
		return errors.New("encode saved inventory")
	}
	_, err = writer.ExecContext(ctx, `INSERT INTO discovery_snapshot(singleton,scope,snapshot) VALUES(1,?,?)
		ON CONFLICT(singleton) DO UPDATE SET scope=excluded.scope,snapshot=excluded.snapshot`, s.scope(scope), string(data))
	if err != nil {
		return fmt.Errorf("save discovered inventory: %w", err)
	}
	return nil
}
func (s *SnapshotStore) Load(ctx context.Context, scope string) (SavedInventory, error) {
	var saved SavedInventory
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT snapshot FROM discovery_snapshot WHERE singleton=1 AND scope=?", s.scope(scope)).Scan(&data)
	if err != nil {
		return saved, err
	}
	if err := json.Unmarshal([]byte(data), &saved); err != nil {
		return saved, errors.New("decode saved inventory")
	}
	return saved, nil
}
func (s *SnapshotStore) scope(scope string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s.deployment+"\x00"+scope)))
}

type discoveryState struct {
	mu     sync.RWMutex
	report discovery.Report
}

func (r *RefreshTask) WithDiscovery(store DiscoveryStore, snapshots *SnapshotStore) *RefreshTask {
	r.discoveryStore = store
	r.snapshots = snapshots
	return r
}

func (r *RefreshTask) DiscoveryReport() discovery.Report {
	r.discoveryState.mu.RLock()
	defer r.discoveryState.mu.RUnlock()
	return cloneReport(r.discoveryState.report)
}
func cloneReport(report discovery.Report) discovery.Report {
	report.Entries = append([]discovery.Entry{}, report.Entries...)
	report.Eggs = append([]discovery.Egg{}, report.Eggs...)
	report.Panels = append([]discovery.PanelReport{}, report.Panels...)
	report.Servers = nil
	return report
}
func (r *RefreshTask) setReport(report discovery.Report) {
	r.discoveryState.mu.Lock()
	defer r.discoveryState.mu.Unlock()
	if report.State == "failed" {
		seen := map[string]bool{}
		for _, entry := range report.Entries {
			seen[entry.UUID] = true
		}
		for _, entry := range r.discoveryState.report.Entries {
			if !seen[entry.UUID] {
				entry.Stale = true
				entry.State = "unresolved"
				entry.Reason = report.Reason
				report.Entries = append(report.Entries, entry)
			}
		}
		if len(report.Eggs) == 0 {
			report.Eggs = r.discoveryState.report.Eggs
		}
	}
	if report.LastCompleteAt.IsZero() {
		report.LastCompleteAt = r.discoveryState.report.LastCompleteAt
	}
	r.discoveryState.report = cloneReport(report)
}

func (r *RefreshTask) DiscoverySettings(ctx context.Context) (discovery.Settings, error) {
	if r.discoveryStore == nil {
		return discovery.Settings{}, errors.New("discovery settings unavailable")
	}
	return r.discoveryStore.Load(ctx)
}
func (r *RefreshTask) ConfigureDiscovery(ctx context.Context, cfg discovery.Settings) (discovery.Settings, error) {
	if err := r.acquire(ctx); err != nil {
		return discovery.Settings{}, err
	}
	defer r.release()
	if r.discoveryStore == nil {
		return discovery.Settings{}, errors.New("discovery settings unavailable")
	}
	if r.tracker.Snapshot().RecoveryRequired {
		return discovery.Settings{}, ErrRecoveryRequired
	}
	return r.discoveryStore.Save(ctx, cfg)
}

func (r *RefreshTask) fingerprint(ctx context.Context) (string, error) {
	var policies any
	if r.policySource != nil {
		value, err := r.policySource.List(ctx)
		if err != nil {
			return "", err
		}
		policies = value
	}
	var cfg any
	if r.discoveryStore != nil {
		value, err := r.discoveryStore.Load(ctx)
		if err != nil {
			return "", err
		}
		cfg = value
	}
	if r.panels != nil {
		extra, err := r.panels.List(ctx)
		if err != nil {
			return "", err
		}
		cfg = panelFingerprint(cfg, extra)
	}
	return inventoryFingerprint(policies, cfg)
}

func panelFingerprint(rules any, extra []panels.Connection) any {
	if len(extra) == 0 {
		return rules
	}
	// Revisions watermark credentials and discovery changes without including
	// credentials in the snapshot or its serialized inputs.
	return []any{rules, extra}
}

func inventoryFingerprint(policies, cfg any) (string, error) {
	data, err := json.Marshal([]any{policies, cfg})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (r *RefreshTask) saveInventory(ctx context.Context, inventory *Inventory, routes []router.Route) error {
	if r.snapshots == nil {
		return nil
	}
	active, err := r.store.Load()
	if err != nil {
		return err
	}
	fingerprint, err := r.fingerprint(ctx)
	if err != nil {
		return err
	}
	servers, at, err := inventory.Snapshot()
	if err != nil {
		return err
	}
	return r.snapshots.Save(ctx, active.PelicanURL+"\x00"+active.RouterDomain, SavedInventory{
		Servers: servers, RefreshedAt: at, Routes: routes, Report: inventory.Report(), Fingerprint: fingerprint,
	})
}

// loadSavedInventory validates the deployment scope and configuration revision
// for both initial scan seeding and outage restoration.
func (r *RefreshTask) loadSavedInventory(ctx context.Context) (SavedInventory, error) {
	if r.snapshots == nil {
		return SavedInventory{}, ErrInventoryUnavailable
	}
	active, err := r.store.Load()
	if err != nil {
		return SavedInventory{}, err
	}
	saved, err := r.snapshots.Load(ctx, active.PelicanURL+"\x00"+active.RouterDomain)
	if err != nil {
		return SavedInventory{}, err
	}
	fingerprint, err := r.fingerprint(ctx)
	if err != nil {
		return SavedInventory{}, err
	}
	if fingerprint != saved.Fingerprint {
		return SavedInventory{}, errors.New("saved inventory belongs to a different configuration revision")
	}
	return saved, nil
}

// RestoreInventory is called after a failed startup refresh. Only a snapshot
// from the same deployment, settings and policy revision may be reapplied.
func (r *RefreshTask) RestoreInventory(ctx context.Context) error {
	if err := r.acquire(ctx); err != nil {
		return err
	}
	defer r.release()
	saved, err := r.loadSavedInventory(ctx)
	if err != nil {
		return err
	}
	active, err := r.store.Load()
	if err != nil {
		return err
	}
	for i := range saved.Servers {
		saved.Servers[i].Stale = true
	}
	for i := range saved.Report.Entries {
		saved.Report.Entries[i].Stale = true
	}
	saved.Report.State = "failed"
	saved.Report.Reason = "restored_snapshot"
	saved.Report.AttemptedAt = time.Now().UTC()
	inventory := NewInventory(nil)
	inventory.seed(saved.Servers, saved.RefreshedAt, saved.Report)
	live, err := router.New(inventory, active.RouterDomain, router.WithPolicySource(r.policySource))
	if err != nil {
		return err
	}
	r.publishedRoutes = saved.Routes
	r.manager.Set(inventory, live)
	r.setReport(saved.Report)
	// Backend failure leaves the management surface and stale snapshot visible.
	if r.synchronizer != nil {
		if err := r.startRouteWrite(ctx, true); err != nil {
			return err
		}
		if _, err := synchronizeRoutes(ctx, r.synchronizer, fixedRoutes(saved.Routes)); err != nil {
			return errors.Join(ErrRecoveryRequired, err)
		}
		return r.finishRouteWrite(ctx)
	}
	return nil
}

func (r *RefreshTask) commitSnapshot(ctx context.Context, tx *sql.Tx, scope string, inventory *Inventory, routes []router.Route) error {
	policies, err := routepolicy.ListTx(ctx, tx)
	if err != nil {
		return err
	}
	var rules any
	if r.discoveryStore != nil {
		settings, err := discovery.LoadTx(ctx, tx)
		if err != nil {
			return err
		}
		rules = settings
	}
	if r.panels != nil {
		extra, err := panels.List(ctx, tx)
		if err != nil {
			return err
		}
		rules = panelFingerprint(rules, extra)
	}
	key, err := inventoryFingerprint(policies, rules)
	if err != nil {
		return err
	}
	facts, at, err := inventory.Snapshot()
	if err != nil {
		return err
	}
	if err := r.snapshots.save(ctx, tx, scope, SavedInventory{Servers: facts, Routes: routes, RefreshedAt: at, Report: inventory.Report(), Fingerprint: key}); err != nil {
		return err
	}
	return clearRecovery(ctx, tx)
}
