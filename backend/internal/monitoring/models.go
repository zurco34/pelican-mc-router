package monitoring

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

const MaxTargets = 2048

var ErrBusy = errors.New("diagnostics busy or rate limited")
var ErrNotFound = errors.New("server unavailable")

type Config struct {
	Interval, Timeout time.Duration
	Concurrency       int
	ExpectedProxyIPs  []string
	PublicPort        int
}
type Target struct {
	ID, Name, Host             string
	AuthorizationHost          string
	Port                       int
	Domains                    []string
	Enabled, Stale, Restricted bool
}
type Source interface {
	Targets(context.Context) ([]Target, error)
}
type SourceFunc func(context.Context) ([]Target, error)

func (f SourceFunc) Targets(ctx context.Context) ([]Target, error) { return f(ctx) }

type Policy interface {
	Resolve(context.Context, string) (string, error)
}
type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
	LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error)
}
type Dialer interface {
	DialContext(context.Context, string, string) (net.Conn, error)
}
type Observer interface{ ObserveMonitoring(Report) }

type DNSResult struct {
	Domain       string `json:"domain"`
	AddressState string `json:"address_state"`
	SRVState     string `json:"srv_state"`
}
type Result struct {
	ID          string      `json:"server_id"`
	Name        string      `json:"name"`
	State       string      `json:"state"`
	Reason      string      `json:"reason"`
	TCP         string      `json:"tcp"`
	Minecraft   string      `json:"minecraft"`
	RouteState  string      `json:"route_state"`
	CheckedAt   time.Time   `json:"checked_at"`
	Stale       bool        `json:"stale"`
	LatencyMS   *int64      `json:"latency_ms"`
	Version     string      `json:"version"`
	Players     *int        `json:"players"`
	MaxPlayers  *int        `json:"max_players"`
	DNS         []DNSResult `json:"dns"`
	fingerprint string
}
type RouteDifference struct {
	Domain   string `json:"domain"`
	Desired  string `json:"desired"`
	Observed string `json:"observed"`
	State    string `json:"state"`
}
type Report struct {
	configurationKey      string
	RouteDifferences      []RouteDifference `json:"route_differences"`
	DifferencesOmitted    int               `json:"differences_omitted"`
	Network               string            `json:"network"`
	ProxyNetworkVerified  bool              `json:"proxy_network_verified"`
	IntervalSeconds       int               `json:"interval_seconds"`
	TimeoutMS             int64             `json:"timeout_ms"`
	Concurrency           int               `json:"concurrency"`
	ExpectedDNSConfigured bool              `json:"expected_dns_configured"`
	LastCompletedAt       time.Time         `json:"last_completed_at"`
	State                 string            `json:"state"`
	BackendState          string            `json:"backend_state"`
	ObservationSource     string            `json:"observation_source"`
	ExtraManaged          int               `json:"extra_managed"`
	Omitted               int               `json:"omitted"`
	Results               []Result          `json:"results"`
}
