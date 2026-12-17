// Package management defines non-secret, revisioned browser configuration.
package management

import (
	"errors"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
)

var ErrConflict = errors.New("configuration changed; reload and preview again")
var ErrInvalid = errors.New("invalid configuration")
var ErrPreview = errors.New("configuration preview changed; preview again")
var ErrPanelAuthentication = errors.New("Pelican authentication or required permissions failed")
var ErrPanelPermissions = errors.New("required Pelican Application API resources unavailable")
var ErrPanelPolicy = errors.New("panel network policy is required for browser configuration")

type Options struct {
	DiscoveryIntervalSeconds float64    `json:"discovery_interval_seconds"`
	Monitoring               Monitoring `json:"monitoring"`
}
type Monitoring struct {
	IntervalSeconds  int      `json:"interval_seconds"`
	TimeoutMS        int      `json:"timeout_ms"`
	Concurrency      int      `json:"concurrency"`
	ExpectedProxyIPs []string `json:"expected_proxy_ips"`
	PublicPort       int      `json:"public_port"`
}

func (m Monitoring) Config() monitoring.Config {
	return monitoring.Config{Interval: time.Duration(m.IntervalSeconds) * time.Second, Timeout: time.Duration(m.TimeoutMS) * time.Millisecond, Concurrency: m.Concurrency, ExpectedProxyIPs: append([]string{}, m.ExpectedProxyIPs...), PublicPort: m.PublicPort}
}
func ValidateOptions(o Options) error {
	m := o.Monitoring
	if math.IsNaN(o.DiscoveryIntervalSeconds) || math.IsInf(o.DiscoveryIntervalSeconds, 0) || time.Duration(o.DiscoveryIntervalSeconds*float64(time.Second)) <= 0 || o.DiscoveryIntervalSeconds <= 0 || o.DiscoveryIntervalSeconds > 86400 || m.IntervalSeconds < 10 || m.IntervalSeconds > 86400 || m.TimeoutMS < 100 || m.TimeoutMS > 10000 || m.Concurrency < 1 || m.Concurrency > 16 || m.PublicPort < 1 || m.PublicPort > 65535 || len(m.ExpectedProxyIPs) > 32 {
		return ErrInvalid
	}
	for _, raw := range m.ExpectedProxyIPs {
		ip, err := netip.ParseAddr(raw)
		if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() {
			return ErrInvalid
		}
	}
	return nil
}

type Server struct {
	ID              string                           `json:"id"`
	PrimaryHostname string                           `json:"primary_hostname"`
	Aliases         []string                         `json:"aliases"`
	Excluded        bool                             `json:"excluded"`
	Configuration   *routepolicy.ServerConfiguration `json:"configuration"`
}

func (s Server) Policy() routepolicy.Policy {
	return routepolicy.Policy{ServerUUID: s.ID, PrimaryHostname: s.PrimaryHostname, Aliases: s.Aliases, Excluded: s.Excluded, Configuration: s.Configuration}
}

type Document struct {
	SchemaVersion int                     `json:"schema_version"`
	PanelURL      string                  `json:"panel_url"`
	RouterDomain  string                  `json:"router_domain"`
	Options       Options                 `json:"options"`
	Discovery     discovery.Configuration `json:"discovery"`
	Servers       []Server                `json:"servers"`
}
type Snapshot struct {
	Revision             string    `json:"revision"`
	Configuration        Document  `json:"configuration"`
	BrowserCredentials   bool      `json:"browser_credentials"`
	LastDiscoverySuccess time.Time `json:"last_discovery_success"`
	CredentialConfigured bool      `json:"credential_configured"`
	Status               string    `json:"status"`
	StatusAt             time.Time `json:"status_at"`
}
type Change struct {
	PelicanAPIKey     string   `json:"pelican_api_key,omitempty"`
	Revision          string   `json:"revision"`
	Configuration     Document `json:"configuration"`
	PelicanSecretName string   `json:"pelican_secret_name,omitempty"`
	PreviewToken      string   `json:"preview_token,omitempty"`
}

func ValidateDocument(d Document) error {
	if d.Servers == nil || d.Discovery.EggIDs == nil || d.Discovery.NodeFallbacks == nil || d.Options.Monitoring.ExpectedProxyIPs == nil || d.SchemaVersion != 1 || len(d.Servers) > 512 || len(d.PanelURL) > 2048 || strings.TrimSpace(d.RouterDomain) == "" || len(d.RouterDomain) > 253 {
		return ErrInvalid
	}
	if err := ValidateOptions(d.Options); err != nil {
		return err
	}
	if err := discovery.ValidateConfiguration(d.Discovery); err != nil {
		return ErrInvalid
	}
	return nil
}

type Event struct {
	OccurredAt time.Time `json:"occurred_at"`
	Revision   int64     `json:"revision"`
	State      string    `json:"state"`
}
