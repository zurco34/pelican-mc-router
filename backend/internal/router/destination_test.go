package router

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

type destinationResolver struct {
	answers []netip.Addr
	queries []string
}

func (r *destinationResolver) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	r.queries = append(r.queries, network+" "+host)
	return r.answers, nil
}

func TestDestinationPolicyPinsOnlyAllowedAddresses(t *testing.T) {
	for _, tt := range []struct {
		name, host, want string
		answers          []string
	}{
		{name: "IPv4", host: "192.0.2.9", want: "192.0.2.9"},
		{name: "mapped IPv4", host: "::ffff:192.0.2.9", want: "192.0.2.9"},
		{name: "IPv6 scoped denied", host: "2001:db8::1%eth0"},
		{name: "private out of range", host: "10.1.2.3"},
		{name: "loopback", host: "127.0.0.1"},
		{name: "metadata", host: "169.254.169.254"},
		{name: "DNS answers pin stable IP", host: "node.lan.example", want: "192.0.2.3", answers: []string{"192.0.2.6", "192.0.2.3"}},
		{name: "mixed DNS answers denied", host: "node.lan.example", answers: []string{"192.0.2.3", "127.0.0.1"}},
		{name: "suffix boundary", host: "notlan.example", answers: []string{"192.0.2.3"}},
		{name: "URL rejected", host: "https://node.lan.example"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policy, err := NewDestinationPolicy("192.0.2.0/24,2001:db8::/64,127.0.0.0/8,169.254.0.0/16", "lan.example")
			if err != nil {
				t.Fatal(err)
			}
			resolver := &destinationResolver{}
			for _, answer := range tt.answers {
				resolver.answers = append(resolver.answers, netip.MustParseAddr(answer))
			}
			policy.resolver = resolver
			got, err := policy.Resolve(t.Context(), tt.host)
			if got != tt.want || (tt.want == "" && !errors.Is(err, ErrDestinationDenied)) || (tt.want != "" && err != nil) {
				t.Fatal("incorrect destination decision")
			}
			for _, query := range resolver.queries {
				if query != "ip node.lan.example." {
					t.Fatal("unexpected resolver query")
				}
			}
		})
	}
}
