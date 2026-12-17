package dashboard

import (
	"sort"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/router"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

// InventoryView joins discovered server facts with the desired route plan.
// It never claims that a planned route is applied or that a server is online.
type InventoryView struct {
	Available     bool          `json:"available"`
	PlanAvailable bool          `json:"plan_available"`
	RefreshedAt   time.Time     `json:"refreshed_at"`
	Servers       []ServerView  `json:"servers"`
	Routes        []RouteView   `json:"routes"`
	PanelChoices  []PanelChoice `json:"-"`
}

type PanelChoice struct{ ID, Name string }

type ServerView struct {
	DNSStatus    string    `json:"-"`
	PanelID      string    `json:"panel_id,omitempty"`
	PanelName    string    `json:"panel_name,omitempty"`
	Stale        bool      `json:"stale"`
	DiscoveryAt  time.Time `json:"discovery_at"`
	Mode         string    `json:"configuration_mode"`
	UUID         string    `json:"uuid"`
	Identifier   string    `json:"identifier"`
	Name         string    `json:"name"`
	NodeID       int       `json:"node_id"`
	EggID        int       `json:"egg_id"`
	AllocationID int       `json:"allocation_id"`
	BackendIP    string    `json:"backend_ip"`
	BackendPort  int       `json:"backend_port"`
	Suspended    bool      `json:"suspended"`
	Excluded     *bool     `json:"excluded"`
	Domain       string    `json:"domain"`
	Aliases      []string  `json:"aliases"`
	RoutingState string    `json:"routing_state"`
}

func (s ServerView) IsExcluded() bool {
	return s.Excluded != nil && *s.Excluded
}

type RouteView struct {
	ServerUUID  string `json:"server_uuid"`
	ServerName  string `json:"server_name"`
	Hostname    string `json:"hostname"`
	BackendHost string `json:"backend_host"`
	BackendPort int    `json:"backend_port"`
}

// BuildInventory is a pure read-model transformation. Planner order identifies
// the primary hostname followed by its aliases. Input slices are not mutated.
func BuildInventory(servers []models.MinecraftServer, refreshedAt time.Time, plan router.DesiredPlan, planAvailable bool) InventoryView {
	view := InventoryView{
		Available: true, PlanAvailable: planAvailable, RefreshedAt: refreshedAt,
		Servers: make([]ServerView, 0, len(servers)),
		Routes:  make([]RouteView, 0, len(plan.Routes)),
	}
	byServer := make(map[string][]router.Route)
	panelNames := make(map[string]string)
	if planAvailable {
		for _, route := range plan.Routes {
			byServer[route.ServerID] = append(byServer[route.ServerID], route)
		}
	}
	for _, server := range servers {
		row := ServerView{
			PanelID: server.PanelID, PanelName: server.PanelName,
			Mode:  server.ConfigurationMode,
			Stale: server.Stale, DiscoveryAt: server.DiscoveryAt,
			UUID: server.UUID, Identifier: server.Identifier, Name: server.Name,
			NodeID: server.NodeID, EggID: server.EggID, AllocationID: server.AllocationID,
			BackendIP: server.BackendIP, BackendPort: server.BackendPort,
			Suspended: server.Suspended, Aliases: []string{}, RoutingState: "unknown",
		}
		if row.Mode == "" {
			row.Mode = "automatic"
		}
		if row.PanelID == "" {
			if row.Mode == "manual" {
				row.PanelID, row.PanelName = "independent", "Independent"
			} else {
				row.PanelID, row.PanelName = "primary", "Primary panel"
			}
		}
		panelNames[row.PanelID] = row.PanelName
		excluded := plan.Excluded[server.UUID]
		if plan.Excluded != nil {
			row.Excluded = &excluded
		}
		planned := byServer[server.UUID]
		switch {
		case server.Suspended:
			row.RoutingState = "suspended"
		case excluded:
			row.RoutingState = "excluded"
		case len(planned) > 0:
			row.RoutingState = "planned"
			row.Domain = planned[0].Hostname
			for _, alias := range planned[1:] {
				row.Aliases = append(row.Aliases, alias.Hostname)
			}
			for _, route := range planned {
				view.Routes = append(view.Routes, RouteView{
					ServerUUID: server.UUID, ServerName: server.Name, Hostname: route.Hostname,
					BackendHost: route.Backend.Host, BackendPort: route.Backend.Port,
				})
			}
		}
		view.Servers = append(view.Servers, row)
	}
	sort.Slice(view.Servers, func(i, j int) bool {
		if view.Servers[i].Name == view.Servers[j].Name {
			return view.Servers[i].UUID < view.Servers[j].UUID
		}
		return view.Servers[i].Name < view.Servers[j].Name
	})
	sort.Slice(view.Routes, func(i, j int) bool { return view.Routes[i].Hostname < view.Routes[j].Hostname })
	for id, name := range panelNames {
		view.PanelChoices = append(view.PanelChoices, PanelChoice{ID: id, Name: name})
	}
	sort.Slice(view.PanelChoices, func(i, j int) bool {
		if cmp := strings.Compare(view.PanelChoices[i].Name, view.PanelChoices[j].Name); cmp != 0 {
			return cmp < 0
		}
		return view.PanelChoices[i].ID < view.PanelChoices[j].ID
	})
	return view
}
