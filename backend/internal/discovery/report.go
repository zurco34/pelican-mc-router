package discovery

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

type Entry struct {
	UUID         string    `json:"uuid"`
	PanelID      string    `json:"panel_id,omitempty"`
	Name         string    `json:"name"`
	Identifier   string    `json:"identifier"`
	NodeID       int       `json:"node_id"`
	EggID        int       `json:"egg_id"`
	AllocationID int       `json:"allocation_id"`
	State        string    `json:"state"`
	Reason       string    `json:"reason"`
	Suspended    bool      `json:"suspended"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	Stale        bool      `json:"stale"`
	LinkedUUID   string    `json:"linked_uuid"`
}

type Egg struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Tagged     bool   `json:"tagged"`
	Configured bool   `json:"configured"`
	Suggestion string `json:"suggestion"`
}

type Report struct {
	cause          error
	State          string                   `json:"state"`
	Reason         string                   `json:"reason"`
	AttemptedAt    time.Time                `json:"attempted_at"`
	LastCompleteAt time.Time                `json:"last_complete_at"`
	Authoritative  bool                     `json:"authoritative"`
	Entries        []Entry                  `json:"entries"`
	Eggs           []Egg                    `json:"eggs"`
	Servers        []models.MinecraftServer `json:"-"`
	Panels         []PanelReport            `json:"panels,omitempty"`
}

// Scan isolates server-local errors and carries prior facts when absence or
// a destination change cannot be confirmed. No raw upstream error is retained.
func (s *Service) Scan(ctx context.Context, previous []models.MinecraftServer) Report {
	now := time.Now().UTC()
	report := Report{State: "complete", AttemptedAt: now, Entries: []Entry{}, Eggs: []Egg{}, Servers: []models.MinecraftServer{}}
	policies := map[string]routepolicy.Policy{}
	if s.policies != nil {
		stored, err := s.policies.List(ctx)
		if err != nil {
			return failedReport(report, previous, "policy_unavailable", err)
		}
		for _, policy := range stored {
			policies[policy.ServerUUID] = policy
		}
	}
	needsAssignments := false
	for _, policy := range policies {
		needsAssignments = needsAssignments || policy.Configuration != nil && policy.Configuration.AllocationID > 0
	}
	var servers []pelican.ServerResource
	var err error
	authoritative := true
	if client, ok := s.client.(interface {
		ListServerSnapshot(context.Context, bool) ([]pelican.ServerResource, bool, error)
	}); ok {
		servers, authoritative, err = client.ListServerSnapshot(ctx, needsAssignments)
	} else {
		servers, err = s.listServers(ctx, needsAssignments)
	}
	if err != nil {
		return failedReport(report, previous, "server_list_unavailable", err)
	}
	report.Authoritative = authoritative
	if !authoritative {
		report.State = "partial"
		report.Reason = "listing_unconfirmed"
	}
	byID := map[string]pelican.ServerResource{}
	for i, server := range servers {
		id := server.Attributes.UUID
		if id == "" {
			return failedReport(report, previous, "invalid_server_identity")
		}
		if s.serverIdentity != nil {
			id = s.serverIdentity(id)
			server.Attributes.UUID = id
			servers[i] = server
		}
		if _, duplicate := byID[id]; duplicate {
			return failedReport(report, previous, "duplicate_server_identity")
		}
		byID[id] = server
	}
	eggs, err := s.client.ListEggs(ctx)
	eggsUnavailable := err != nil
	if eggsUnavailable {
		report.State, report.Reason = "partial", "eggs_unavailable"
		report.cause = err
	}
	eggsByID := map[int]pelican.EggResource{}
	for _, egg := range eggs {
		eggsByID[egg.Attributes.ID] = egg
		report.Eggs = append(report.Eggs, Egg{ID: egg.Attributes.ID, Name: egg.Attributes.Name,
			Tagged: isMinecraftEgg(egg), Configured: slices.Contains(s.configuration.EggIDs, egg.Attributes.ID),
			Suggestion: eggSuggestion(egg.Attributes.Name)})
	}
	sort.Slice(report.Eggs, func(i, j int) bool { return report.Eggs[i].ID < report.Eggs[j].ID })
	prior := map[string]models.MinecraftServer{}
	for _, server := range previous {
		prior[server.UUID] = server
	}
	links := map[string]string{}
	for id, policy := range policies {
		cfg := policy.Configuration
		if cfg != nil && cfg.Manual && cfg.LinkedUUID != "" {
			if owner, exists := links[cfg.LinkedUUID]; exists && owner != id {
				return failedReport(report, previous, "duplicate_manual_link")
			}
			links[cfg.LinkedUUID] = id
		}
	}
	allocations := map[int]map[int]pelican.AllocationAttributes{}
	nodeErrors := map[int]bool{}
	lookup := func(node int) map[int]pelican.AllocationAttributes {
		if rows, done := allocations[node]; done {
			return rows
		}
		rows, err := s.client.ListNodeAllocations(ctx, node)
		allocations[node] = map[int]pelican.AllocationAttributes{}
		if err != nil {
			nodeErrors[node] = true
			return allocations[node]
		}
		for _, row := range rows {
			allocations[node][row.Attributes.ID] = row.Attributes
		}
		return allocations[node]
	}
	for _, server := range servers {
		id := server.Attributes.UUID
		cfg := policies[id].Configuration
		entry := Entry{UUID: id, Name: server.Attributes.Name, Identifier: server.Attributes.Identifier,
			NodeID: server.Attributes.Node, EggID: server.Attributes.Egg, AllocationID: server.Attributes.Allocation,
			Suspended: server.Attributes.Suspended, LastSeenAt: now}
		if linked, exists := links[id]; exists {
			entry.State, entry.Reason, entry.LinkedUUID = "ignored", "linked_manual", linked
			report.Entries = append(report.Entries, entry)
			continue
		}
		if cfg != nil && cfg.Manual {
			entry.State, entry.Reason = "unresolved", "identity_collision"
			report.retain(entry, prior[id])
			continue
		}
		egg, known := eggsByID[server.Attributes.Egg]
		reason := "egg_not_minecraft"
		if !known {
			reason = "egg_unknown"
		}
		detected := known && isMinecraftEgg(egg)
		if detected {
			reason = "minecraft_tag"
		}
		if slices.Contains(s.configuration.EggIDs, server.Attributes.Egg) {
			detected = true
			reason = "configured_egg"
		}
		if cfg != nil && cfg.ForceMinecraft {
			detected = true
			reason = "classification_override"
		}
		// A missing egg or changed classification is never proof of deletion
		// for a previously routed server.
		if !detected {
			entry.State, entry.Reason = "ignored", reason
			if eggsUnavailable && !entry.Suspended {
				entry.State, entry.Reason = "unresolved", "eggs_unavailable"
				report.retain(entry, prior[id])
				continue
			}
			if old, exists := prior[id]; exists && !entry.Suspended {
				entry.State, entry.Reason = "unresolved", "classification_changed"
				report.retain(entry, old)
			} else if entry.Suspended {
				if old, exists := prior[id]; exists {
					old.Suspended = true
					old.Stale = false
					old.DiscoveryAt = now
					report.Servers = append(report.Servers, old)
				}
				report.Entries = append(report.Entries, entry)
			} else {
				report.Entries = append(report.Entries, entry)
			}
			continue
		}
		if cfg != nil && cfg.AllocationID > 0 {
			entry.AllocationID = cfg.AllocationID
		}
		facts := mapMinecraftServer(server)
		facts.AllocationID = entry.AllocationID
		facts.DiscoveryAt = now
		if cfg != nil {
			facts.ConfigurationMode = "override"
		}
		entry.State, entry.Reason = "detected", reason
		if entry.Suspended {
			// Suspension is authoritative independently of allocation availability.
			if old, exists := prior[id]; exists {
				facts.BackendIP = old.BackendIP
				facts.BackendPort = old.BackendPort
			}
			report.Servers = append(report.Servers, facts)
			report.Entries = append(report.Entries, entry)
			continue
		}
		if cfg != nil && cfg.AllocationID > 0 && !serverHasAllocation(server, cfg.AllocationID) {
			entry.State, entry.Reason = "unresolved", "allocation_unassigned"
			report.retain(entry, prior[id])
			continue
		}
		var allocation pelican.AllocationAttributes
		if cfg == nil || cfg.BackendHost == "" || cfg.BackendPort == 0 || cfg.AllocationID > 0 {
			rows := lookup(server.Attributes.Node)
			var found bool
			allocation, found = rows[entry.AllocationID]
			if !found {
				entry.State, entry.Reason = "unresolved", "allocation_missing"
				if nodeErrors[entry.NodeID] {
					entry.Reason = "node_unavailable"
				}
				report.retain(entry, prior[id])
				continue
			}
		}
		if ip, err := netip.ParseAddr(allocation.IP); err == nil && ip.IsUnspecified() {
			if fallback := s.configuration.NodeFallbacks[entry.NodeID]; fallback != "" {
				if s.destinations == nil {
					entry.State, entry.Reason = "unresolved", "destination_unresolved"
					report.retain(entry, prior[id])
					continue
				}
				pinned, err := s.destinations.Resolve(ctx, fallback)
				if err != nil {
					entry.State, entry.Reason = "unresolved", "destination_unresolved"
					report.retain(entry, prior[id])
					continue
				}
				allocation.IP = pinned
			}
		}
		host, port, err := s.destination(ctx, allocation, cfg)
		if err != nil || !validDestinationHost(host) || port <= 0 || port > 65535 {
			entry.State, entry.Reason = "unresolved", "destination_unresolved"
			report.retain(entry, prior[id])
			continue
		}
		facts.BackendIP, facts.BackendPort = host, port
		report.Servers = append(report.Servers, facts)
		report.Entries = append(report.Entries, entry)
	}
	// Absence is actionable only after a fully verified list. Manual entries
	// are governed by persisted policy and are never inferred to be deleted.
	for id, old := range prior {
		if old.ConfigurationMode == "manual" {
			continue
		}
		if _, present := byID[id]; !present && !authoritative {
			report.retain(Entry{UUID: id, Name: old.Name, NodeID: old.NodeID, EggID: old.EggID, State: "unresolved", Reason: "absence_unconfirmed"}, old)
		}
	}
	manualIDs := []string{}
	for id, policy := range policies {
		if policy.Configuration != nil && policy.Configuration.Manual {
			manualIDs = append(manualIDs, id)
		}
	}
	sort.Strings(manualIDs)
	for _, id := range manualIDs {
		cfg := policies[id].Configuration
		entry := Entry{UUID: id, Name: cfg.Name, State: "detected", Reason: "manual_registration", LastSeenAt: now, LinkedUUID: cfg.LinkedUUID}
		suspended := false
		if cfg.LinkedUUID != "" {
			entry.Reason = "linked_registration"
			linked, found := byID[cfg.LinkedUUID]
			if !found {
				if !authoritative {
					entry.State, entry.Reason = "unresolved", "link_unconfirmed"
					report.retain(entry, prior[id])
					continue
				}
				// A confirmed deleted linked server keeps its registration but
				// loses routing until explicitly unlinked or linked again.
				suspended = true
				entry.Reason = "linked_server_absent"
			} else {
				suspended = linked.Attributes.Suspended
			}
			entry.Suspended = suspended
		}
		if suspended {
			facts := prior[id]
			facts.UUID = id
			facts.Name = cfg.Name
			facts.ConfigurationMode = "manual"
			facts.Suspended = true
			facts.Stale = false
			facts.DiscoveryAt = now
			report.Servers = append(report.Servers, facts)
			report.Entries = append(report.Entries, entry)
			continue
		}
		host, port, err := s.destination(ctx, pelican.AllocationAttributes{}, cfg)
		if err != nil || !validDestinationHost(host) || port <= 0 || port > 65535 {
			entry.State, entry.Reason = "unresolved", "destination_unresolved"
			report.retain(entry, prior[id])
			continue
		}
		duplicate := false
		for _, other := range report.Servers {
			otherPolicy := policies[other.UUID]
			if otherPolicy.Excluded || otherPolicy.Configuration != nil && otherPolicy.Configuration.Disabled {
				continue
			}
			if other.UUID != id && !other.Suspended && !cfg.Disabled &&
				SameDestination(host, port, other.BackendIP, other.BackendPort) {
				duplicate = true
				break
			}
		}
		if duplicate {
			entry.State, entry.Reason = "unresolved", "duplicate_destination"
			report.retain(entry, prior[id])
			continue
		}
		report.Servers = append(report.Servers, models.MinecraftServer{UUID: id, Name: cfg.Name, BackendIP: host, BackendPort: port,
			Suspended: suspended, ConfigurationMode: "manual", DiscoveryAt: now})
		report.Entries = append(report.Entries, entry)
	}
	if err := ctx.Err(); err != nil {
		return failedReport(report, previous, "discovery_canceled")
	}
	if report.State == "complete" {
		report.LastCompleteAt = now
	}
	sort.Slice(report.Entries, func(i, j int) bool { return report.Entries[i].UUID < report.Entries[j].UUID })
	sort.Slice(report.Servers, func(i, j int) bool { return report.Servers[i].UUID < report.Servers[j].UUID })
	return report
}

func (r *Report) retain(entry Entry, old models.MinecraftServer) {
	r.State = "partial"
	entry.Stale = true
	if old.UUID != "" {
		old.Stale = true
		entry.LastSeenAt = old.DiscoveryAt
		r.Servers = append(r.Servers, old)
	}
	r.Entries = append(r.Entries, entry)
}

func failedReport(report Report, previous []models.MinecraftServer, reason string, causes ...error) Report {
	report.State, report.Reason = "failed", reason
	if len(causes) > 0 {
		report.cause = causes[0]
	}
	report.Authoritative = false
	report.Servers = append([]models.MinecraftServer{}, previous...)
	report.Entries = []Entry{}
	for i := range report.Servers {
		server := &report.Servers[i]
		server.Stale = true
		report.Entries = append(report.Entries, Entry{UUID: server.UUID, Name: server.Name, Identifier: server.Identifier,
			NodeID: server.NodeID, EggID: server.EggID, AllocationID: server.AllocationID,
			State: "unresolved", Reason: reason, LastSeenAt: server.DiscoveryAt, Stale: true})
	}
	return report
}

func eggSuggestion(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "minecraft", "paper", "papermc", "purpur", "spigot", "fabric", "forge", "neoforge", "vanilla minecraft", "minecraft java":
		return "minecraft_java"
	default:
		return ""
	}
}

func (r Report) Err() error {
	if r.State == "complete" {
		return nil
	}
	return errors.New("discovery inventory is " + r.State)
}

// ReasonText translates allowlisted decisions into operator-facing guidance.
func ReasonText(reason string) string {
	switch reason {
	case "minecraft_tag":
		return "Minecraft egg tag"
	case "configured_egg":
		return "Explicit Minecraft egg ID"
	case "classification_override":
		return "Per-server Minecraft override"
	case "egg_not_minecraft":
		return "Egg lacks a Minecraft tag or configured rule"
	case "egg_unknown":
		return "Egg metadata unavailable for this ID"
	case "classification_changed":
		return "Classification changed. Previous routes retained pending review"
	case "allocation_missing":
		return "Selected allocation missing. Correct the allocation or override the destination"
	case "allocation_unassigned":
		return "Selected allocation is not assigned to this server"
	case "node_unavailable":
		return "Node allocations unavailable. Previous destination retained"
	case "destination_unresolved":
		return "Destination unresolved. Check wildcard fallback, port and destination policy"
	case "duplicate_destination":
		return "Destination also belongs to another registration. Link the manual server or disable a duplicate"
	case "linked_manual":
		return "Routing is managed by the linked manual registration"
	case "linked_registration":
		return "Manual registration linked to Pelican"
	case "manual_registration":
		return "Independent manual registration"
	case "linked_server_absent":
		return "Linked Pelican server is confirmed absent. Routing is suspended"
	case "link_unconfirmed":
		return "Linked server absence is unconfirmed. Previous routes retained"
	case "absence_unconfirmed":
		return "Incomplete listing cannot confirm deletion"
	case "listing_unconfirmed":
		return "Panel omitted pagination metadata"
	case "server_list_unavailable":
		return "Pelican server listing failed"
	case "panel_discovery_incomplete":
		return "At least one Pelican panel has incomplete discovery"
	case "eggs_unavailable":
		return "Pelican egg listing failed"
	case "policy_unavailable":
		return "Stored policies unavailable"
	case "duplicate_server_identity":
		return "Panel returned duplicate server identities"
	case "invalid_server_identity":
		return "Panel returned an empty server identity"
	case "duplicate_manual_link":
		return "More than one manual registration links to the same Pelican UUID"
	case "identity_collision":
		return "Manual and Pelican identities conflict"
	case "restored_snapshot":
		return "Showing a persisted inventory after startup discovery failed"
	case "discovery_canceled":
		return "Discovery was interrupted"
	default:
		return ""
	}
}
