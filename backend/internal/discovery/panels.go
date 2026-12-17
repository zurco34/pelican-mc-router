package discovery

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

const PrimaryPanel = "primary"
const panelScanBudget = 25 * time.Second

// ScopedServerID is stable for the lifetime of the panel registration. Existing
// IDs for the primary panel stay intact. Secondary IDs fit backend file names.
func ScopedServerID(panelID, upstreamUUID string) string {
	return fmt.Sprintf("p_%s_%x", panelID, sha256.Sum256([]byte(upstreamUUID)))
}

func ServerPanelID(id string) string {
	prefix, hash, ok := strings.Cut(strings.TrimPrefix(id, "p_"), "_")
	if strings.HasPrefix(id, "p_") && ok && len(prefix) == 32 && len(hash) == 64 {
		return prefix
	}
	return PrimaryPanel
}

type PanelReport struct {
	ID            string    `json:"id"`
	State         string    `json:"state"`
	Reason        string    `json:"reason,omitempty"`
	AttemptedAt   time.Time `json:"attempted_at"`
	LastSuccessAt time.Time `json:"last_success_at"`
}

type Panel struct {
	ID, Name, Domain string
	Scan             func(context.Context, PolicySource, []models.MinecraftServer) Report
}

type Panels struct {
	Connections []Panel
	Policies    PolicySource
}

type panelPolicies []routepolicy.Policy

func (p panelPolicies) List(context.Context) ([]routepolicy.Policy, error) { return p, nil }

func (p Panels) Discover(ctx context.Context) ([]models.MinecraftServer, error) {
	report := p.Scan(ctx, nil)
	return report.Servers, report.Err()
}

func (p Panels) Scan(ctx context.Context, previous []models.MinecraftServer) Report {
	result := Report{State: "complete", Authoritative: true, AttemptedAt: time.Now().UTC(), Entries: []Entry{}, Eggs: []Egg{}, Servers: []models.MinecraftServer{}}
	policies := map[string]panelPolicies{}
	scope := map[string]string{}
	independent := map[string]bool{}
	if p.Policies != nil {
		stored, err := p.Policies.List(ctx)
		if err != nil {
			return failedReport(result, previous, "policy_unavailable")
		}
		links := map[string]bool{}
		for _, policy := range stored {
			panel := ServerPanelID(policy.ServerUUID)
			if config := policy.Configuration; config != nil && config.Manual && config.LinkedUUID != "" {
				if links[config.LinkedUUID] {
					return failedReport(result, previous, "duplicate_manual_link")
				}
				links[config.LinkedUUID] = true
				panel = ServerPanelID(config.LinkedUUID)
			} else if config != nil && config.Manual {
				independent[policy.ServerUUID] = true
			}
			scope[policy.ServerUUID] = panel
			policies[panel] = append(policies[panel], policy)
		}
	}
	prior := map[string][]models.MinecraftServer{}
	for _, fact := range previous {
		panel := ServerPanelID(fact.UUID)
		if owner, ok := scope[fact.UUID]; ok {
			panel = owner
		}
		prior[panel] = append(prior[panel], fact)
	}
	reports := make([]Report, len(p.Connections))
	var tasks sync.WaitGroup
	for i, panel := range p.Connections {
		tasks.Go(func() {
			scan, cancel := context.WithTimeout(ctx, panelScanBudget)
			defer cancel()
			reports[i] = panel.Scan(scan, policies[panel.ID], prior[panel.ID])
		})
	}
	tasks.Wait()

	successCount := 0
	for i, panel := range p.Connections {
		report := reports[i]
		if report.State != "failed" {
			successCount++
		}
		if report.State != "complete" {
			result.State = "partial"
			result.Reason = "panel_discovery_incomplete"
		}
		result.Authoritative = result.Authoritative && report.Authoritative
		if panel.ID == PrimaryPanel {
			result.Eggs = report.Eggs
		}
		result.Panels = append(result.Panels, PanelReport{ID: panel.ID, State: report.State, Reason: report.Reason,
			AttemptedAt: report.AttemptedAt, LastSuccessAt: report.LastCompleteAt})
		for _, entry := range report.Entries {
			if !independent[entry.UUID] {
				entry.PanelID = panel.ID
			}
			result.Entries = append(result.Entries, entry)
		}
		for _, server := range report.Servers {
			if independent[server.UUID] {
				server.PanelID, server.PanelName, server.BaseDomain = "", "", ""
			} else {
				server.PanelID, server.PanelName, server.BaseDomain = panel.ID, panel.Name, panel.Domain
			}
			result.Servers = append(result.Servers, server)
		}
	}
	if successCount == 0 || ctx.Err() != nil {
		result.State, result.Authoritative = "failed", false
	} else if result.State == "complete" {
		result.LastCompleteAt = result.AttemptedAt
	}
	slices.SortFunc(result.Servers, func(a, b models.MinecraftServer) int { return strings.Compare(a.UUID, b.UUID) })
	slices.SortFunc(result.Entries, func(a, b Entry) int { return strings.Compare(a.UUID, b.UUID) })
	return result
}

func UnavailablePanel(previous []models.MinecraftServer) Report {
	return failedReport(Report{AttemptedAt: time.Now().UTC()}, previous, "server_list_unavailable")
}
