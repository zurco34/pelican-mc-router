package router

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

var ErrDestinationDenied = errors.New("destination is outside the allowed network or DNS policy")

type DestinationPolicy struct {
	networks    []netip.Prefix
	dnsSuffixes []string
	resolver    interface {
		LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
	}
}

func NewDestinationPolicy(networks, dnsSuffixes string) (*DestinationPolicy, error) {
	p := &DestinationPolicy{resolver: net.DefaultResolver}
	for _, raw := range strings.FieldsFunc(networks, listSeparator) {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() {
			return nil, errors.New("invalid manual destination CIDR")
		}
		p.networks = append(p.networks, prefix.Masked())
	}
	for _, raw := range strings.FieldsFunc(dnsSuffixes, listSeparator) {
		name := normalizeHostname(raw)
		if !strings.Contains(name, ".") || !isValidHostname(name) {
			return nil, errors.New("invalid manual destination DNS suffix")
		}
		p.dnsSuffixes = append(p.dnsSuffixes, name)
	}
	return p, nil
}

func listSeparator(r rune) bool { return r == ',' }

func (p *DestinationPolicy) Resolve(ctx context.Context, host string) (string, error) {
	if p == nil || len(p.networks) == 0 {
		return "", ErrDestinationDenied
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if p.allows(ip) {
			return ip.Unmap().String(), nil
		}
		return "", ErrDestinationDenied
	}
	host = normalizeHostname(host)
	if !isValidHostname(host) || !p.allowsName(host) {
		return "", ErrDestinationDenied
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resolved, err := p.resolver.LookupNetIP(bounded, "ip", host+".")
	if err != nil || len(resolved) == 0 {
		return "", ErrDestinationDenied
	}
	for _, ip := range resolved {
		if !p.allows(ip) {
			return "", ErrDestinationDenied
		}
	}
	sort.Slice(resolved, func(i, j int) bool { return resolved[i].Unmap().Compare(resolved[j].Unmap()) < 0 })
	return resolved[0].Unmap().String(), nil
}

func (p *DestinationPolicy) allowsName(host string) bool {
	for _, suffix := range p.dnsSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (p *DestinationPolicy) allows(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	// Disallow cloud metadata service addresses even in private allowlists.
	if netip.MustParsePrefix("fd00:ec2::/64").Contains(ip) || netip.MustParsePrefix("100.100.100.200/32").Contains(ip) || netip.MustParsePrefix("0.0.0.0/8").Contains(ip) {
		return false
	}
	for _, network := range p.networks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}
