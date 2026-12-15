package config

// Panel policy authorizes browser-selected Pelican endpoints. Network authority
// remains deployment-managed and cannot be expanded by imported documents.
type ManagementConfig struct {
	PanelCIDRs       string `mapstructure:"panel_cidrs"`
	PanelDNSSuffixes string `mapstructure:"panel_dns_suffixes"`
}
