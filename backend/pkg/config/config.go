package config

type OutboundPolicyConfig struct {
	CIDRs       string `mapstructure:"cidrs"`
	DNSSuffixes string `mapstructure:"dns_suffixes"`
}

type DNSAutomationConfig struct {
	OutboundPolicyConfig `mapstructure:",squash"`
	PublicIPFile         string `mapstructure:"public_ip_file"`
}

type Config struct {
	DNSAutomation DNSAutomationConfig  `mapstructure:"dns_automation"`
	Notifications OutboundPolicyConfig `mapstructure:"notifications"`
	Management    ManagementConfig     `mapstructure:"management"`
	Monitoring    MonitoringConfig     `mapstructure:"monitoring"`
	Server        ServerConfig         `mapstructure:"server"`
	Database      DatabaseConfig       `mapstructure:"database"`
	Pelican       PelicanConfig        `mapstructure:"pelican"`
	Discovery     DiscoveryConfig      `mapstructure:"discovery"`
	Router        RouterConfig         `mapstructure:"router"`
	MCRouter      MCRouterConfig       `mapstructure:"mcrouter"`
	Infrared      InfraredConfig       `mapstructure:"infrared"`
	Retry         RetryConfig          `mapstructure:"retry"`
	Secrets       SecretsConfig        `mapstructure:"secrets"`
	DashboardAuth DashboardAuthConfig  `mapstructure:"dashboard_auth"`
	Logging       LoggingConfig        `mapstructure:"logging"`
}
