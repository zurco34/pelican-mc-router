package dnsmanagement

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

type Resolution struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	State string `json:"state"`
}

type dnsResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
	LookupCNAME(context.Context, string) (string, error)
	LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error)
}

// CheckResolution observes the controller's recursive resolver. It never
// opens connections to returned addresses or changes provider state.
func (s *Service) CheckResolution(ctx context.Context, scope string) ([]Resolution, error) {
	if !validScope(scope) {
		return nil, ErrInvalid
	}
	current, err := s.load(ctx, scope)
	if err != nil {
		return nil, err
	}
	if current.ZoneID == "" {
		return nil, ErrInvalid
	}
	doc, _, err := s.expanded(ctx, current.Document)
	if err != nil {
		return nil, err
	}
	return resolveRecords(ctx, net.DefaultResolver, doc.Records), nil
}

func resolveRecords(ctx context.Context, resolver dnsResolver, records []Record) []Resolution {
	results := make([]Resolution, len(records))
	for i, r := range records {
		results[i] = Resolution{Name: r.Name, Type: r.Type, State: "unchecked"}
	}
	indices := make(chan int, len(records))
	for i := range records {
		indices <- i
	}
	close(indices)
	var workers sync.WaitGroup
	for range min(4, len(records)) {
		workers.Go(func() {
			for i := range indices {
				if ctx.Err() != nil {
					return
				}
				query, cancel := context.WithTimeout(ctx, 2*time.Second)
				results[i].State = resolveRecord(query, resolver, records[i])
				cancel()
			}
		})
	}
	workers.Wait()
	return results
}

func resolveRecord(ctx context.Context, resolver dnsResolver, record Record) string {
	// Force an absolute name so the configured resolver cannot append a
	// local search suffix to any managed hostname.
	name := record.Name + "."
	var err error
	match := false
	switch record.Type {
	case "A", "AAAA":
		family := "ip4"
		if record.Type == "AAAA" {
			family = "ip6"
		}
		var answers []netip.Addr
		answers, err = resolver.LookupNetIP(ctx, family, name)
		expected, _ := netip.ParseAddr(record.Content)
		for _, address := range answers {
			if address == expected {
				match = true
				break
			}
		}
	case "CNAME":
		var answer string
		answer, err = resolver.LookupCNAME(ctx, name)
		match = normalized(answer) == record.Content
	case "SRV":
		if record.Data == nil {
			return "unchecked"
		}
		var answers []*net.SRV
		_, answers, err = resolver.LookupSRV(ctx, "", "", name)
		for _, answer := range answers {
			if answer != nil && normalized(answer.Target) == record.Data.Target &&
				answer.Port == record.Data.Port && answer.Priority == record.Data.Priority && answer.Weight == record.Data.Weight {
				match = true
				break
			}
		}
	default:
		return "unchecked"
	}
	if err != nil {
		var dnsError *net.DNSError
		if errors.As(err, &dnsError) && dnsError.IsNotFound {
			return "missing"
		}
		return "unavailable"
	}
	if match {
		return "observed"
	}
	return "different"
}
