package monitoring

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

func (s *Service) dns(ctx context.Context, domains []string) []DNSResult {
	results := []DNSResult{}
	for i, domain := range domains {
		if i >= 64 {
			break
		}
		r := DNSResult{Domain: domain, AddressState: "unknown", SRVState: "unknown"}
		if ctx.Err() != nil {
			if r.SRVState == "absent" && s.cfg.PublicPort != 25565 {
				r.SRVState = "missing_for_custom_port"
			}
			results = append(results, r)
			continue
		}
		ips, err := s.resolver.LookupNetIP(ctx, "ip", domain+".")
		if err != nil || len(ips) == 0 {
			r.AddressState = "unresolved"
		} else {
			r.AddressState = s.addressState(ips)
		}
		_, records, err := s.resolver.LookupSRV(ctx, "minecraft", "tcp", domain+".")
		if err != nil {
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
				r.SRVState = "absent"
			} else {
				r.SRVState = "lookup_failed"
			}
		} else if len(records) == 0 {
			r.SRVState = "absent"
		} else if len(records) > 16 {
			r.SRVState = "too_many_records"
		} else {
			r.SRVState = "verified"
			for _, record := range records {
				if record.Target == "." {
					r.SRVState = "unavailable"
					break
				}
				if int(record.Port) != s.cfg.PublicPort {
					r.SRVState = "port_mismatch"
					break
				}
				answers, err := s.resolver.LookupNetIP(ctx, "ip", record.Target)
				if err != nil || len(answers) == 0 {
					r.SRVState = "target_unresolved"
					break
				}
				state := s.addressState(answers)
				if state != "verified" {
					r.SRVState = state
					break
				}
			}
		}
		if r.SRVState == "absent" && s.cfg.PublicPort != 25565 {
			r.SRVState = "missing_for_custom_port"
		}
		results = append(results, r)
	}
	return results
}
func (s *Service) addressState(ips []netip.Addr) string {
	if len(s.cfg.ExpectedProxyIPs) == 0 {
		return "resolved_unverified"
	}
	for _, ip := range ips {
		matched := false
		for _, raw := range s.cfg.ExpectedProxyIPs {
			expected, _ := netip.ParseAddr(raw)
			matched = matched || ip.Unmap() == expected.Unmap()
		}
		if !matched {
			return "address_mismatch"
		}
	}
	return "verified"
}
