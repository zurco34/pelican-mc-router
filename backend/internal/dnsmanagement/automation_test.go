package dnsmanagement

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestMinecraftAutomationUsesPublicIngressAndPreservesExternalRecords(t *testing.T) {
	routes := []PublicRoute{
		{Hostname: "alpha.example.test", ServerID: "panel-a:alpha"},
		{Hostname: "alias.example.test", ServerID: "panel-a:alpha"},
		{Hostname: "beta.example.test", ServerID: "panel-b:beta"},
		{Hostname: "manual.example.test", ServerID: "manual:standalone"},
		{Hostname: "other.example.net", ServerID: "panel-b:beta"},
	}
	service := (&Service{}).WithAutomation(func(context.Context) ([]PublicRoute, error) { return routes, nil }, nil)
	doc := Document{Provider: Cloudflare, Enabled: true, ZoneID: strings.Repeat("a", 32), ZoneName: "example.test", Records: []Record{},
		Automation: &Automation{Mode: "cname", TTL: 300, Port: 25577, Target: "external.ddns.test", ExcludedServers: []string{"panel-b:beta"}}}
	expanded, servers, err := service.expanded(t.Context(), doc)
	if err != nil || len(expanded.Records) != 6 || len(servers) != 6 {
		t.Fatal("unexpected generated DNS plan", err)
	}
	for _, r := range expanded.Records {
		if r.Content != "external.ddns.test" && (r.Data == nil || r.Data.Target != "external.ddns.test" || r.Data.Port != 25577) {
			t.Fatalf("generated DNS did not use explicit public ingress for %s", r.Name)
		}
		if strings.Contains(r.Name, "beta.") || strings.Contains(r.Name, "other.") || servers[key(r)] == "" {
			t.Fatal("scope or server filtering failed")
		}
	}
	foreign := []Record{
		{ID: strings.Repeat("b", 32), Name: "*.example.test", Type: "A", Content: "192.0.2.90", TTL: 300},
		{ID: strings.Repeat("c", 32), Name: "alpha.example.test", Type: "CNAME", Content: "external.ddns.test", TTL: 300},
		{ID: strings.Repeat("d", 32), Name: "example.test", Type: "MX", Content: "mail.example.test", TTL: 300},
	}
	ops := plan(expanded, foreign, nil, "fixture-ownership")
	for _, op := range ops {
		if op.Record.Name == "alpha.example.test" && op.Action != "conflict" {
			t.Fatal("matching existing DDNS record was adopted")
		}
		if op.Action == "delete" || op.Action == "update" {
			t.Fatal("foreign record mutation planned")
		}
	}
	doc.Automation.Mode = "wildcard"
	doc.Automation.Port = 25565
	wildcard, _, err := service.expanded(t.Context(), doc)
	if err != nil || len(wildcard.Records) != 0 {
		t.Fatal("wildcard mode attempted address writes", err)
	}
}

func TestDynamicIPAutomationRequiresPublicFileAndCompleteInventory(t *testing.T) {
	fail := false
	addresses := []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}
	routes := func(context.Context) ([]PublicRoute, error) {
		if fail {
			return nil, errors.New("panel fixture failure")
		}
		return []PublicRoute{{Hostname: "play.example.test", ServerID: "panel-a:id"}}, nil
	}
	dynamic := func(context.Context) ([]netip.Addr, error) { return addresses, nil }
	service := (&Service{}).WithAutomation(routes, dynamic)
	doc := Document{Provider: Cloudflare, Enabled: true, ZoneID: strings.Repeat("a", 32), ZoneName: "example.test", Records: []Record{},
		Automation: &Automation{Mode: "dynamic", TTL: 600, Port: 25565}}
	expanded, _, err := service.expanded(t.Context(), doc)
	if err != nil || len(expanded.Records) != 2 {
		t.Fatal("public dynamic addresses not used", err)
	}
	fail = true
	if _, _, err := service.expanded(t.Context(), doc); !errors.Is(err, ErrDiscovery) {
		t.Fatal("partial inventory may have removed DNS records", err)
	}
	fail = false
	for _, value := range []string{"100.64.5.4", "192.168.1.9", "fe80::1%eth0", "::ffff:192.0.2.1"} {
		addresses = []netip.Addr{netip.MustParseAddr(value)}
		if _, _, err := service.expanded(t.Context(), doc); !errors.Is(err, ErrInvalid) {
			t.Fatal("nonglobal address accepted")
		}
	}
	addresses = nil
	if _, _, err := service.expanded(t.Context(), doc); !errors.Is(err, ErrUnavailable) {
		t.Fatal("empty file must preserve owned records", err)
	}
}
