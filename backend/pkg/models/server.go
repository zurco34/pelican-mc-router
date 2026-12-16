package models

import "time"

type MinecraftServer struct {
	ConfigurationMode string    `json:"configuration_mode,omitempty"`
	DiscoveryAt       time.Time `json:"discovery_at,omitempty"`
	Stale             bool      `json:"stale,omitempty"`
	PanelID           string    `json:"panel_id,omitempty"`
	PanelName         string    `json:"panel_name,omitempty"`
	BaseDomain        string    `json:"base_domain,omitempty"`
	ID                int       `json:"id"`
	UUID              string    `json:"uuid"`
	Identifier        string    `json:"identifier"`
	Name              string    `json:"name"`
	NodeID            int       `json:"node_id"`
	EggID             int       `json:"egg_id"`
	AllocationID      int       `json:"allocation_id"`

	BackendIP   string `json:"backend_ip"`
	BackendPort int    `json:"backend_port"`

	Suspended bool    `json:"suspended"`
	Status    *string `json:"status"`
}
