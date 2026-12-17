package dnsmanagement

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

var ErrDiscovery = errors.New("authoritative DNS automation inventory unavailable")

type PublicRoute struct {
	Hostname string
	ServerID string
}

type RoutesSource func(context.Context) ([]PublicRoute, error)
type DynamicAddressSource func(context.Context) ([]netip.Addr, error)

type Automation struct {
	Mode            string   `json:"mode"`
	IPv4            string   `json:"ipv4,omitempty"`
	IPv6            string   `json:"ipv6,omitempty"`
	Target          string   `json:"target,omitempty"`
	TTL             int      `json:"ttl"`
	Port            uint16   `json:"public_port"`
	OnlyServers     []string `json:"only_servers,omitempty"`
	ExcludedServers []string `json:"excluded_servers,omitempty"`
}

func (s *Service) WithAutomation(source RoutesSource, dynamic DynamicAddressSource) *Service {
	s.routes, s.dynamicAddress = source, dynamic
	return s
}

func validateAutomation(doc *Document) error {
	a := doc.Automation
	if a == nil {
		return nil
	}
	if doc.ZoneName == "" || !validTTL(doc.Provider, a.TTL) || a.Port == 0 ||
		len(a.OnlyServers) > 64 || len(a.ExcludedServers) > 64 || len(a.OnlyServers) > 0 && len(a.ExcludedServers) > 0 {
		return ErrInvalid
	}
	for _, ids := range [][]string{a.OnlyServers, a.ExcludedServers} {
		for _, id := range ids {
			if id == "" || len(id) > 128 || strings.TrimSpace(id) != id {
				return ErrInvalid
			}
		}
		slices.Sort(ids)
	}
	a.Target = normalized(a.Target)
	if a.Target != "" && router.ValidatePolicyNames(a.Target, nil) != nil {
		return ErrInvalid
	}
	switch a.Mode {
	case "static":
		if a.IPv4 == "" && a.IPv6 == "" {
			return ErrInvalid
		}
		if a.IPv4 != "" && !safePublicIP(a.IPv4, true) || a.IPv6 != "" && !safePublicIP(a.IPv6, false) {
			return ErrInvalid
		}
	case "cname":
		if a.Target == "" || a.IPv4 != "" || a.IPv6 != "" {
			return ErrInvalid
		}
	case "wildcard":
		if a.IPv4 != "" || a.IPv6 != "" {
			return ErrInvalid
		}
	case "dynamic":
		if a.IPv4 != "" || a.IPv6 != "" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	if a.Port != 25565 && a.Target == "" && (a.Mode == "cname" || a.Mode == "wildcard") {
		return ErrInvalid
	}
	return nil
}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

func safePublicIP(value string, version4 bool) bool {
	ip, err := netip.ParseAddr(value)
	return err == nil && ip.Is4() == version4 && !ip.Is4In6() && ip.Zone() == "" &&
		ip.IsGlobalUnicast() && !ip.IsPrivate() && !carrierNAT.Contains(ip)
}

func (s *Service) expanded(ctx context.Context, doc Document) (Document, map[recordKey]string, error) {
	servers := map[recordKey]string{}
	a := doc.Automation
	if a == nil || !doc.Enabled {
		return doc, servers, nil
	}
	if s.routes == nil {
		return Document{}, nil, ErrDiscovery
	}
	routes, err := s.routes(ctx)
	if err != nil {
		return Document{}, nil, ErrDiscovery
	}
	ips := []string{a.IPv4, a.IPv6}
	if a.Mode == "dynamic" {
		if s.dynamicAddress == nil {
			return Document{}, nil, ErrUnavailable
		}
		addresses, err := s.dynamicAddress(ctx)
		if err != nil || len(addresses) == 0 || len(addresses) > 2 {
			return Document{}, nil, ErrUnavailable
		}
		ips = []string{"", ""}
		for _, ip := range addresses {
			i := 1
			if ip.Is4() {
				i = 0
			}
			if ips[i] != "" || !safePublicIP(ip.String(), ip.Is4()) {
				return Document{}, nil, ErrInvalid
			}
			ips[i] = ip.String()
		}
	}
	records := append([]Record{}, doc.Records...)
	manual := map[recordKey]bool{}
	for _, row := range records {
		manual[key(row)] = true
	}
	for _, route := range routes {
		if slices.Contains(a.ExcludedServers, route.ServerID) ||
			len(a.OnlyServers) > 0 && !slices.Contains(a.OnlyServers, route.ServerID) {
			continue
		}
		name := normalized(route.Hostname)
		if name != doc.ZoneName && !strings.HasSuffix(name, "."+doc.ZoneName) {
			continue
		}
		generated := []Record{}
		switch a.Mode {
		case "static", "dynamic":
			for i, ip := range ips {
				if ip == "" {
					continue
				}
				kind := "A"
				if i == 1 {
					kind = "AAAA"
				}
				generated = append(generated, Record{Name: name, Type: kind, Content: ip, TTL: a.TTL})
			}
		case "cname":
			generated = append(generated, Record{Name: name, Type: "CNAME", Content: a.Target, TTL: a.TTL})
		}
		if a.Port != 25565 {
			target := a.Target
			if target == "" {
				target = name
			}
			generated = append(generated, Record{Name: "_minecraft._tcp." + name, Type: "SRV", TTL: a.TTL, Data: &SRV{Port: a.Port, Target: target}})
		}
		for _, r := range generated {
			k := key(r)
			if server, exists := servers[k]; exists && server != route.ServerID {
				return Document{}, nil, ErrConflict
			}
			if manual[k] || servers[k] != "" {
				continue
			}
			servers[k] = route.ServerID
			records = append(records, r)
			if len(records) > doc.recordLimit() {
				return Document{}, nil, ErrInvalid
			}
		}
	}
	doc.Records = records
	if err := validDocument(&doc); err != nil {
		return Document{}, nil, err
	}
	return doc, servers, nil
}
