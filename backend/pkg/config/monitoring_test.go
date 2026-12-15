package config

import (
	"testing"
	"time"
)

func TestMonitoringEnvironmentConfiguration(t *testing.T) {
	for key, value := range map[string]string{"INTERVAL": "45s", "TIMEOUT": "500ms", "CONCURRENCY": "2", "CIDRS": "192.0.2.0/24", "DNS_SUFFIXES": "games.example.test", "EXPECTED_PROXY_IPS": "192.0.2.90", "PUBLIC_PORT": "25566"} {
		t.Setenv("PELICAN_MC_ROUTER_MONITORING_"+key, value)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Monitoring
	if m.Interval != 45*time.Second || m.Timeout != 500*time.Millisecond || m.Concurrency != 2 || m.CIDRs != "192.0.2.0/24" || m.DNSSuffixes != "games.example.test" || m.ExpectedProxyIPs != "192.0.2.90" || m.PublicPort != 25566 {
		t.Fatal("monitoring environment was not applied")
	}
}
