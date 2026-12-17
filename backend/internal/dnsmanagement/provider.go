package dnsmanagement

import (
	"context"
	"net/url"
	"regexp"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/router"
)

type Provider interface {
	Zones(context.Context) ([]Zone, error)
	Records(context.Context, Zone) ([]Record, error)
	Create(context.Context, Zone, Record) (Record, error)
	Update(context.Context, Zone, Record, Record) error
	Delete(context.Context, Zone, Record) error
}

type ProviderFactory func(context.Context, Credential) (Provider, error)

type Credential struct {
	Token    string `json:"api_token,omitempty"`
	Secret   string `json:"api_secret,omitempty"`
	User     string `json:"api_account,omitempty"`
	ClientIP string `json:"api_client_ip,omitempty"`
	Session  string `json:"api_session_token,omitempty"`
}

type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Record struct {
	version   string
	protected bool
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Content   string `json:"content,omitempty"`
	TTL       int    `json:"ttl"`
	Proxied   *bool  `json:"proxied,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Data      *SRV   `json:"data,omitempty"`
}

type SRV struct {
	Priority uint16 `json:"priority"`
	Weight   uint16 `json:"weight"`
	Port     uint16 `json:"port"`
	Target   string `json:"target"`
}

const (
	Cloudflare   = "cloudflare"
	Domeneshop   = "domeneshop"
	Porkbun      = "porkbun"
	GoDaddy      = "godaddy"
	Namecheap    = "namecheap"
	DigitalOcean = "digitalocean"
	Hetzner      = "hetzner"
	OVHcloud     = "ovhcloud"
	DeSEC        = "desec"
	Route53      = "route53"
	GoogleDNS    = "google-cloud-dns"
	AzureDNS     = "azure-dns"
)

var safePathID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,253}$`)

type TTLPolicy struct {
	Minimum   int `json:"minimum"`
	Maximum   int `json:"maximum"`
	Step      int `json:"step"`
	Default   int `json:"default"`
	Automatic int `json:"automatic,omitempty"`
}

func ttlPolicy(provider string) TTLPolicy {
	policy := TTLPolicy{Minimum: 60, Maximum: 86400, Step: 1, Default: 300}
	switch provider {
	case Cloudflare:
		policy.Automatic = 1
	case Domeneshop:
		policy.Maximum, policy.Step = 604800, 60
	case GoDaddy, Porkbun:
		policy.Minimum, policy.Default = 600, 600
	case DigitalOcean:
		policy.Minimum = 30
	}
	return policy
}

func (p TTLPolicy) valid(ttl int) bool {
	return p.Automatic != 0 && ttl == p.Automatic ||
		ttl >= p.Minimum && ttl <= p.Maximum && (ttl-p.Minimum)%p.Step == 0
}

// Capabilities describes the operations offered by a provider adapter.
type Capabilities struct {
	TTL      TTLPolicy `json:"ttl"`
	APIHosts []string  `json:"api_hosts"`
	Provider string    `json:"provider"`
	Name     string    `json:"name"`
	Secret   bool      `json:"secret_required"`
	Account  bool      `json:"account_required"`
	ClientIP bool      `json:"client_ip_required"`
	Writable bool      `json:"writable"`
	Types    []string  `json:"record_types"`
}

func capability(name string) (Capabilities, bool) {
	switch name {
	case Cloudflare:
		return Capabilities{Provider: name, Name: "Cloudflare", Writable: true, Types: dnsRecordTypes()}, true
	case Domeneshop:
		return Capabilities{Provider: name, Name: "Domeneshop", Secret: true, Writable: true, Types: dnsRecordTypes()}, true
	case Porkbun:
		return Capabilities{Provider: name, Name: "Porkbun", Secret: true, Writable: true, Types: dnsRecordTypes()}, true
	case GoDaddy:
		return Capabilities{Provider: name, Name: "GoDaddy", Writable: true, Types: dnsRecordTypes()}, true
	case Namecheap:
		return Capabilities{Provider: name, Name: "Namecheap", Account: true, ClientIP: true, Types: dnsRecordTypes()}, true
	case DigitalOcean:
		return Capabilities{Provider: name, Name: "DigitalOcean", Writable: true, Types: dnsRecordTypes()}, true
	case Hetzner:
		return Capabilities{Provider: name, Name: "Hetzner", Types: dnsRecordTypes()}, true
	case OVHcloud:
		return Capabilities{Provider: name, Name: "OVHcloud", Secret: true, Account: true, Types: dnsRecordTypes()}, true
	case DeSEC:
		return Capabilities{Provider: name, Name: "deSEC", Types: dnsRecordTypes()}, true
	case Route53:
		return Capabilities{Provider: name, Name: "Amazon Route 53", Secret: true, Writable: true, Types: dnsRecordTypes()}, true
	case GoogleDNS:
		return Capabilities{Provider: name, Name: "Google Cloud DNS", Writable: true, Types: dnsRecordTypes()}, true
	case AzureDNS:
		return Capabilities{Provider: name, Name: "Microsoft Azure DNS", Secret: true, Account: true, Writable: true, Types: dnsRecordTypes()}, true
	default:
		return Capabilities{}, false
	}
}

func dnsRecordTypes() []string { return []string{"A", "AAAA", "CNAME", "SRV"} }

func (s *Service) Capabilities() []Capabilities {
	output := make([]Capabilities, 0, len(providerNames))
	for _, name := range providerNames {
		entry, _ := capability(name)
		entry.TTL = ttlPolicy(name)
		for _, endpoint := range providerEndpoints(name) {
			u, _ := url.Parse(endpoint)
			entry.APIHosts = append(entry.APIHosts, u.Hostname())
		}
		output = append(output, entry)
	}
	return output
}

func providerEndpoints(name string) []string {
	switch name {
	case Cloudflare:
		return []string{cloudflareEndpoint}
	case Domeneshop:
		return []string{domeneshopEndpoint}
	case Porkbun:
		return []string{porkbunEndpoint}
	case GoDaddy:
		return []string{goDaddyEndpoint}
	case Namecheap:
		return []string{namecheapEndpoint}
	case DigitalOcean:
		return []string{digitalOceanEndpoint}
	case Hetzner:
		return []string{hetznerEndpoint}
	case OVHcloud:
		return []string{ovhEndpoint}
	case DeSEC:
		return []string{deSECEndpoint}
	case Route53:
		return []string{route53Endpoint}
	case GoogleDNS:
		return []string{googleDNSEndpoint, googleOAuthEndpoint}
	case AzureDNS:
		return []string{azureEndpoint, azureTokenEndpoint}
	}
	return nil
}

var providerNames = [...]string{Cloudflare, Domeneshop, Porkbun, GoDaddy, Namecheap, DigitalOcean, Hetzner, OVHcloud, DeSEC, Route53, GoogleDNS, AzureDNS}

func Factories(policy pelican.TransportFactory) map[string]ProviderFactory {
	if policy == nil {
		return nil
	}
	return map[string]ProviderFactory{
		Cloudflare:   CloudflareFactory(policy),
		Domeneshop:   DomeneshopFactory(policy),
		Porkbun:      PorkbunFactory(policy),
		GoDaddy:      GoDaddyFactory(policy),
		Namecheap:    NamecheapFactory(policy),
		DigitalOcean: DigitalOceanFactory(policy),
		Hetzner:      HetznerFactory(policy),
		OVHcloud:     OVHcloudFactory(policy),
		DeSEC:        DeSECFactory(policy),
		Route53:      Route53Factory(policy),
		GoogleDNS:    GoogleDNSFactory(policy),
		AzureDNS:     AzureDNSFactory(policy),
	}
}

func recordID(provider, id string) bool {
	switch provider {
	case Cloudflare:
		return providerID(id)
	case Domeneshop, Porkbun, DigitalOcean, Namecheap:
		return domeneshopID(id)
	default:
		return safePathID.MatchString(id)
	}
}

func checkNamedZone(zone Zone) error {
	if zone.ID != zone.Name || zone.Name == "" || router.ValidatePolicyNames(zone.Name, nil) != nil {
		return ErrInvalid
	}
	return nil
}
