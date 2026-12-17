package config

import "time"

// MonitoringConfig is deployment-managed to keep outbound authorization out of
// browser control. Zero values preserve older programmatic Config fixtures.
type MonitoringConfig struct {
	RetentionDays    int           `mapstructure:"retention_days"`
	Interval         time.Duration `mapstructure:"interval"`
	Timeout          time.Duration `mapstructure:"timeout"`
	Concurrency      int           `mapstructure:"concurrency"`
	CIDRs            string        `mapstructure:"cidrs"`
	DNSSuffixes      string        `mapstructure:"dns_suffixes"`
	ExpectedProxyIPs string        `mapstructure:"expected_proxy_ips"`
	PublicPort       int           `mapstructure:"public_port"`
}
