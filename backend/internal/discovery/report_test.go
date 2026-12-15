package discovery

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

type snapshotClient struct {
	*fakePelicanClient
	complete  bool
	nodeCalls map[int]int
}

func (c *snapshotClient) ListServerSnapshot(ctx context.Context, _ bool) ([]pelican.ServerResource, bool, error) {
	rows, err := c.ListServers(ctx)
	return rows, c.complete, err
}
func (c *snapshotClient) ListNodeAllocations(ctx context.Context, node int) ([]pelican.AllocationResource, error) {
	if c.nodeCalls == nil {
		c.nodeCalls = map[int]int{}
	}
	c.nodeCalls[node]++
	return c.fakePelicanClient.ListNodeAllocations(ctx, node)
}

type reportPolicies []routepolicy.Policy

func (p reportPolicies) List(context.Context) ([]routepolicy.Policy, error) { return p, nil }

type allowedDestination struct{}

func (allowedDestination) Resolve(_ context.Context, host string) (string, error) { return host, nil }

func reportFixture() *snapshotClient {
	return &snapshotClient{complete: true, fakePelicanClient: &fakePelicanClient{
		servers: []pelican.ServerResource{
			{Attributes: pelican.ServerAttributes{UUID: "healthy", Name: "Healthy", Node: 1, Egg: 1, Allocation: 1}},
			{Attributes: pelican.ServerAttributes{UUID: "unresolved", Name: "Other", Node: 2, Egg: 1, Allocation: 2}},
			{Attributes: pelican.ServerAttributes{UUID: "ignored", Name: "Minecraft in name", Node: 3, Egg: 2, Allocation: 3}},
		},
		eggs: []pelican.EggResource{{Attributes: pelican.EggAttributes{ID: 1, Tags: []string{"minecraft"}}}, {Attributes: pelican.EggAttributes{ID: 2, Name: "Paper"}}},
		allocations: map[int][]pelican.AllocationResource{
			1: {{Attributes: pelican.AllocationAttributes{ID: 1, IP: "192.0.2.1", Port: 25565}}},
			2: {{Attributes: pelican.AllocationAttributes{ID: 2, IP: "192.0.2.2", Port: 25566}}},
			3: {{Attributes: pelican.AllocationAttributes{ID: 3, IP: "192.0.2.3", Port: 25567}}},
		},
	}}
}

func TestReportIsolatesNodeFailureAndPreservesOnlyUnconfirmedFacts(t *testing.T) {
	client := reportFixture()
	initial := New(client).Scan(t.Context(), nil)
	if initial.State != "complete" || len(initial.Servers) != 2 {
		t.Fatal("initial complete discovery failed")
	}
	priorTime := initial.Servers[1].DiscoveryAt
	client.allocationErrs = map[int]error{2: errors.New("private upstream error")}
	client.servers[0].Attributes.Name = "Renamed"
	client.allocations[1][0].Attributes.Port = 25570
	report := New(client).Scan(t.Context(), initial.Servers)
	if report.State != "partial" || len(report.Servers) != 2 {
		t.Fatal("partial scan discarded healthy servers")
	}
	for _, server := range report.Servers {
		switch server.UUID {
		case "healthy":
			if server.Name != "Renamed" || server.BackendPort != 25570 || server.Stale {
				t.Fatal("healthy facts not refreshed")
			}
		case "unresolved":
			if !server.Stale || !server.DiscoveryAt.Equal(priorTime) || server.BackendPort != 25566 {
				t.Fatal("unresolved facts not retained")
			}
		}
	}
	if client.nodeCalls[3] != 0 {
		t.Fatal("ignored game triggered allocation requests")
	}
	if report.Eggs[1].Suggestion != "minecraft_java" {
		t.Fatal("expected conservative suggestion")
	}
	for _, entry := range report.Entries {
		if entry.UUID == "ignored" && entry.State != "ignored" {
			t.Fatal("name or suggestion incorrectly classified a game")
		}
	}
	client.servers = client.servers[:1]
	client.complete = false
	incomplete := New(client).Scan(t.Context(), initial.Servers)
	if incomplete.State != "partial" || len(incomplete.Servers) != 2 {
		t.Fatal("incomplete listing implied deletion")
	}
	client.complete = true
	complete := New(client).Scan(t.Context(), initial.Servers)
	if complete.State != "complete" || len(complete.Servers) != 1 {
		t.Fatal("confirmed deletion did not remove absent server")
	}
}

func TestSuspensionOverridesUnresolvedAllocation(t *testing.T) {
	client := reportFixture()
	prior := New(client).Scan(t.Context(), nil)
	client.servers[1].Attributes.Suspended = true
	client.allocationErrs = map[int]error{2: errors.New("unavailable")}
	report := New(client).Scan(t.Context(), prior.Servers)
	if report.State != "complete" {
		t.Fatal("confirmed suspension should not require allocation")
	}
	for _, server := range report.Servers {
		if server.UUID == "unresolved" && (!server.Suspended || server.Stale) {
			t.Fatal("suspension failed to supersede old active facts")
		}
	}
}

func TestConfiguredEggAndNodeFallback(t *testing.T) {
	client := reportFixture()
	client.allocations[3][0].Attributes.IP = "0.0.0.0"
	report := New(client, WithConfiguration(Configuration{EggIDs: []int{2}, NodeFallbacks: map[int]string{3: "192.0.2.9"}}),
		WithServerConfiguration(nil, allowedDestination{})).Scan(t.Context(), nil)
	if report.State != "complete" || len(report.Servers) != 3 {
		t.Fatal("configured egg was not adopted")
	}
	for _, server := range report.Servers {
		if server.UUID == "ignored" && server.BackendIP != "192.0.2.9" {
			t.Fatal("per-node fallback missing")
		}
	}
}

func TestManualLinkPreventsDuplicateAndHonorsSuspension(t *testing.T) {
	client := reportFixture()
	policies := reportPolicies{{ServerUUID: "manual-one", PrimaryHostname: "manual.example.test", Configuration: &routepolicy.ServerConfiguration{
		Manual: true, Name: "Manual", BackendHost: "192.0.2.1", BackendPort: 25565,
	}}}
	service := New(client, WithServerConfiguration(policies, allowedDestination{}))
	duplicate := service.Scan(t.Context(), nil)
	if duplicate.State != "partial" {
		t.Fatal("duplicate registration accepted")
	}
	policies[0].Configuration.LinkedUUID = "healthy"
	linked := service.Scan(t.Context(), nil)
	if linked.State != "complete" || len(linked.Servers) != 2 {
		t.Fatal("link did not replace automatic routing identity")
	}
	found := false
	for _, server := range linked.Servers {
		if server.UUID == "healthy" {
			t.Fatal("duplicate automatic registration remains")
		}
		if server.UUID == "manual-one" {
			found = true
		}
	}
	if !found {
		t.Fatal("manual identity changed during link")
	}
	client.servers[0].Attributes.Suspended = true
	suspended := service.Scan(t.Context(), linked.Servers)
	for _, server := range suspended.Servers {
		if server.UUID == "manual-one" && !server.Suspended {
			t.Fatal("link bypassed Pelican suspension")
		}
	}
}

func TestFailedScanDoesNotMutatePreviousAndRetainsFreshness(t *testing.T) {
	client := reportFixture()
	prior := []models.MinecraftServer{{UUID: "saved", Name: "Saved", BackendIP: "192.0.2.8", BackendPort: 25565, DiscoveryAt: time.Now().Add(-time.Hour)}}
	client.serversErr = errors.New("upstream secret")
	report := New(client).Scan(t.Context(), prior)
	if report.State != "failed" || len(report.Servers) != 1 || !report.Servers[0].Stale || prior[0].Stale {
		t.Fatal("failed scan did not safely retain prior facts")
	}
	if !report.Servers[0].DiscoveryAt.Equal(prior[0].DiscoveryAt) {
		t.Fatal("failed scan refreshed stale timestamp")
	}
}

func TestEggOutageStillHonorsConfirmedSuspensionAndDeletion(t *testing.T) {
	client := reportFixture()
	initial := New(client).Scan(t.Context(), nil)
	client.eggsErr = errors.New("egg endpoint unavailable")
	client.servers = client.servers[:1]
	client.servers[0].Attributes.Suspended = true
	report := New(client).Scan(t.Context(), initial.Servers)
	if report.State != "partial" || len(report.Servers) != 1 || !report.Servers[0].Suspended {
		t.Fatal("confirmed suspension or deletion was ignored during egg metadata outage")
	}
}

func TestManualDuplicateCanBeResolvedByExcludingAutomaticRegistration(t *testing.T) {
	client := reportFixture()
	policies := reportPolicies{
		{ServerUUID: "healthy", Excluded: true},
		{ServerUUID: "manual-one", PrimaryHostname: "manual.example.test", Configuration: &routepolicy.ServerConfiguration{
			Manual: true, Name: "Manual", BackendHost: "192.0.2.1", BackendPort: 25565,
		}},
	}
	report := New(client, WithServerConfiguration(policies, allowedDestination{})).Scan(t.Context(), nil)
	if report.State != "complete" {
		t.Fatal("excluded automatic registration should not prevent independent manual routing")
	}
}
