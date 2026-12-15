package config

type RouterConfig struct {
	ManualCIDRs       string `mapstructure:"manual_cidrs"`
	ManualDNSSuffixes string `mapstructure:"manual_dns_suffixes"`
	Backend           string `mapstructure:"backend"`
	Domain            string `mapstructure:"domain"`
}
