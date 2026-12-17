package runtime

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

var ErrInventoryUnavailable = errors.New("inventory snapshot unavailable")

// Inventory caches the last successful discovery result for read-only runtime
// consumers. Refresh is the only operation that performs upstream I/O.
type Inventory struct {
	mu          sync.RWMutex
	source      DiscoveryService
	servers     []models.MinecraftServer
	ready       bool
	refreshedAt time.Time
	report      discovery.Report
}

func NewInventory(source DiscoveryService) *Inventory { return &Inventory{source: source} }

func (i *Inventory) Refresh(ctx context.Context) error {
	if source, ok := i.source.(interface {
		Scan(context.Context, []models.MinecraftServer) discovery.Report
	}); ok {
		i.mu.RLock()
		previous := cloneInventoryServers(i.servers)
		lastComplete := i.report.LastCompleteAt
		previousPanels := append([]discovery.PanelReport{}, i.report.Panels...)
		i.mu.RUnlock()
		report := source.Scan(ctx, previous)
		if report.LastCompleteAt.IsZero() {
			report.LastCompleteAt = lastComplete
		}
		for j := range report.Panels {
			for _, prior := range previousPanels {
				if prior.ID == report.Panels[j].ID && report.Panels[j].LastSuccessAt.IsZero() {
					report.Panels[j].LastSuccessAt = prior.LastSuccessAt
				}
			}
		}
		i.mu.Lock()
		i.report = report
		if report.State != "failed" {
			i.servers = cloneInventoryServers(report.Servers)
			i.ready = true
			i.refreshedAt = report.AttemptedAt
		}
		i.mu.Unlock()
		if report.State == "failed" {
			return report.Err()
		}
		return nil
	}
	servers, err := i.source.Discover(ctx)
	if err != nil {
		return err
	}
	i.mu.Lock()
	i.servers = cloneInventoryServers(servers)
	i.ready = true
	i.refreshedAt = time.Now().UTC()
	i.mu.Unlock()
	return nil
}

func (i *Inventory) Discover(context.Context) ([]models.MinecraftServer, error) {
	servers, _, err := i.Snapshot()
	return servers, err
}

// Snapshot returns the facts and discovery time under one lock, without I/O.
func (i *Inventory) Snapshot() ([]models.MinecraftServer, time.Time, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if !i.ready {
		return nil, time.Time{}, ErrInventoryUnavailable
	}
	return cloneInventoryServers(i.servers), i.refreshedAt, nil
}

func (i *Inventory) seed(servers []models.MinecraftServer, at time.Time, report discovery.Report) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.servers = cloneInventoryServers(servers)
	i.refreshedAt = at
	i.report = report
	i.ready = true
}

func (i *Inventory) Report() discovery.Report {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return cloneReport(i.report)
}

func (i *Inventory) TargetResolved(id string) bool {
	report := i.Report()
	for _, entry := range report.Entries {
		if entry.UUID == id {
			return entry.State == "detected" && !entry.Stale && entry.Reason != "linked_server_absent"
		}
	}
	return false
}

// Status is the only pointer-valued fact. Detach it on publication and reads so
// source reuse or a caller cannot mutate the cached state through a snapshot.
func cloneInventoryServers(servers []models.MinecraftServer) []models.MinecraftServer {
	if servers == nil {
		return nil
	}
	result := append([]models.MinecraftServer{}, servers...)
	for i := range result {
		if result[i].Status != nil {
			value := *result[i].Status
			result[i].Status = &value
		}
	}
	return result
}
