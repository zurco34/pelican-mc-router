package discovery

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

type PelicanClient interface {
	ListServers(context.Context) ([]pelican.ServerResource, error)
	ListEggs(context.Context) ([]pelican.EggResource, error)
	ListNodeAllocations(
		context.Context,
		int,
	) ([]pelican.AllocationResource, error)
}

type Option func(*Service)

func WithWildcardBackendHost(host string) Option {
	return func(service *Service) {
		service.wildcardBackendHost = strings.TrimSpace(host)
	}
}

type PolicySource interface {
	List(context.Context) ([]routepolicy.Policy, error)
}

type DestinationResolver interface {
	Resolve(context.Context, string) (string, error)
}

func WithServerConfiguration(policies PolicySource, destinations DestinationResolver) Option {
	return func(s *Service) {
		s.policies = policies
		s.destinations = destinations
	}
}

var ErrAllocationNotAssigned = errors.New("selected allocation is not assigned to the Pelican server")

type Service struct {
	policies            PolicySource
	destinations        DestinationResolver
	client              PelicanClient
	wildcardBackendHost string
}

func New(client PelicanClient, options ...Option) *Service {
	service := &Service{
		client: client,
	}

	for _, option := range options {
		if option != nil {
			option(service)
		}
	}

	return service
}

func (s *Service) Discover(
	ctx context.Context,
) ([]models.MinecraftServer, error) {
	policies := map[string]routepolicy.Policy{}
	needsAssignments := false
	if s.policies != nil {
		saved, err := s.policies.List(ctx)
		if err != nil {
			return nil, fmt.Errorf("load server policies: %w", err)
		}
		for _, p := range saved {
			policies[p.ServerUUID] = p
			needsAssignments = needsAssignments || p.Configuration != nil && p.Configuration.AllocationID > 0
		}
	}
	servers, err := s.listServers(ctx, needsAssignments)
	if err != nil {
		return nil, fmt.Errorf("list Pelican servers: %w", err)
	}

	eggs, err := s.client.ListEggs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Pelican eggs: %w", err)
	}

	eggsByID := make(map[int]pelican.EggResource, len(eggs))

	for _, egg := range eggs {
		eggsByID[egg.Attributes.ID] = egg
	}

	allocationLookup := make(map[int]map[int]pelican.AllocationAttributes)

	for _, server := range servers {
		nodeID := server.Attributes.Node

		if _, ok := allocationLookup[nodeID]; ok {
			continue
		}

		allocations, err := s.client.ListNodeAllocations(ctx, nodeID)
		if err != nil {
			return nil, fmt.Errorf(
				"list allocations for node %d: %w",
				nodeID,
				err,
			)
		}

		nodeAllocations := make(map[int]pelican.AllocationAttributes, len(allocations))
		for _, allocation := range allocations {
			nodeAllocations[allocation.Attributes.ID] = allocation.Attributes
		}
		allocationLookup[nodeID] = nodeAllocations
	}

	discovered := make([]models.MinecraftServer, 0)

	for _, server := range servers {
		policy := policies[server.Attributes.UUID]
		cfg := policy.Configuration
		if cfg != nil && cfg.Manual {
			return nil, errors.New("manual identity conflicts with a Pelican identity")
		}
		egg, found := eggsByID[server.Attributes.Egg]
		if (!found || !isMinecraftEgg(egg)) && (cfg == nil || !cfg.ForceMinecraft) {
			continue
		}

		minecraftServer := mapMinecraftServer(server)
		if cfg != nil {
			minecraftServer.ConfigurationMode = "override"
			if cfg.AllocationID > 0 {
				if !serverHasAllocation(server, cfg.AllocationID) {
					return nil, ErrAllocationNotAssigned
				}
				minecraftServer.AllocationID = cfg.AllocationID
			}
		}
		allocation, found := allocationLookup[minecraftServer.NodeID][minecraftServer.AllocationID]
		requiresAllocation := cfg == nil || cfg.BackendHost == "" || cfg.BackendPort == 0 || cfg.AllocationID > 0
		if !found && requiresAllocation {
			return nil, errors.New("selected server allocation is missing")
		}
		host, port, err := s.destination(ctx, allocation, cfg)
		if err != nil {
			return nil, fmt.Errorf("resolve server destination: %w", err)
		}
		minecraftServer.BackendIP = host
		minecraftServer.BackendPort = port
		discovered = append(discovered, minecraftServer)
	}

	ids := make([]string, 0)
	for id, policy := range policies {
		if policy.Configuration != nil && policy.Configuration.Manual {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		cfg := policies[id].Configuration
		host, port, err := s.destination(ctx, pelican.AllocationAttributes{}, cfg)
		if err != nil {
			return nil, fmt.Errorf("resolve manual destination: %w", err)
		}
		discovered = append(discovered, models.MinecraftServer{UUID: id, Name: cfg.Name, BackendIP: host, BackendPort: port, ConfigurationMode: "manual"})
	}

	return discovered, nil
}

func (s *Service) resolveBackendHost(
	allocationIP string,
) (string, error) {
	host := strings.TrimSpace(allocationIP)
	if host == "" {
		return "", fmt.Errorf("allocation IP is empty")
	}

	address, err := netip.ParseAddr(host)
	if err != nil || !address.IsUnspecified() {
		return host, nil
	}

	fallback := strings.TrimSpace(s.wildcardBackendHost)
	if fallback == "" {
		return "", errors.New("allocation IP is unspecified and no wildcard backend host is configured")
	}

	fallbackAddress, err := netip.ParseAddr(fallback)
	if err == nil && fallbackAddress.IsUnspecified() {
		return "", errors.New("configured wildcard backend host is unspecified")
	}

	return fallback, nil
}

func (s *Service) listServers(ctx context.Context, needsAssignments bool) ([]pelican.ServerResource, error) {
	if !needsAssignments {
		return s.client.ListServers(ctx)
	}
	client, ok := s.client.(interface {
		ListServersWithAllocations(context.Context) ([]pelican.ServerResource, error)
	})
	if !ok {
		return nil, ErrAllocationNotAssigned
	}
	return client.ListServersWithAllocations(ctx)
}

func serverHasAllocation(server pelican.ServerResource, id int) bool {
	if server.Attributes.Allocation == id {
		return true
	}
	for _, allocation := range server.Relationships.Allocations.Data {
		if allocation.Attributes.ID == id {
			return true
		}
	}
	return false
}

func (s *Service) destination(ctx context.Context, allocation pelican.AllocationAttributes, cfg *routepolicy.ServerConfiguration) (string, int, error) {
	host, port := "", allocation.Port
	if cfg != nil {
		host = cfg.BackendHost
		if cfg.BackendPort != 0 {
			port = cfg.BackendPort
		}
	}
	if host == "" {
		var err error
		host, err = s.resolveBackendHost(allocation.IP)
		if err != nil {
			return "", 0, err
		}
	}
	if cfg != nil && !cfg.Disabled && (cfg.Manual || cfg.BackendHost != "" || cfg.BackendPort != 0 || cfg.AllocationID != 0 || cfg.ForceMinecraft) {
		if s.destinations == nil {
			return "", 0, errors.New("manual destination policy is unavailable")
		}
		var err error
		host, err = s.destinations.Resolve(ctx, host)
		if err != nil {
			return "", 0, err
		}
	}
	return host, port, nil
}
