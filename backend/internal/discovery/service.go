package discovery

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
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

var ErrServerUnresolved = errors.New("changed server remains unresolved in discovery")

var ErrAllocationNotAssigned = errors.New("selected allocation is not assigned to the Pelican server")

type Service struct {
	policies              PolicySource
	destinations          DestinationResolver
	client                PelicanClient
	wildcardBackendHost   string
	configuration         Configuration
	serverIdentity        func(string) string
	authorizeDestinations bool
}

func WithConfiguration(cfg Configuration) Option { return func(s *Service) { s.configuration = cfg } }

// WithServerIdentity scopes upstream identities before evaluating server policies.
func WithServerIdentity(identity func(string) string) Option {
	return func(s *Service) { s.serverIdentity = identity }
}

func WithAuthorizedDestinations() Option {
	return func(s *Service) { s.authorizeDestinations = true }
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

func (s *Service) Discover(ctx context.Context) ([]models.MinecraftServer, error) {
	result := s.Scan(ctx, nil)
	if result.State != "complete" {
		for _, entry := range result.Entries {
			if entry.Reason == "allocation_unassigned" {
				return nil, ErrAllocationNotAssigned
			}
			if entry.Reason == "destination_unresolved" {
				return nil, errors.New("resolve server destination: no wildcard backend host is configured or destination is invalid")
			}
		}
		if result.cause != nil {
			return nil, fmt.Errorf("discover server inventory: %w", result.cause)
		}
		return nil, result.Err()
	}
	return result.Servers, nil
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
	if s.authorizeDestinations || cfg != nil && !cfg.Disabled && (cfg.Manual || cfg.BackendHost != "" || cfg.BackendPort != 0 || cfg.AllocationID != 0 || cfg.ForceMinecraft) {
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
