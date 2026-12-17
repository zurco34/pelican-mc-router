package app

import (
	"context"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/dnsmanagement"
	"github.com/zurco34/pelican-mc-router/internal/runtime"
)

func dnsRouteSource(refresh *runtime.RefreshTask) dnsmanagement.RoutesSource {
	return func(ctx context.Context) ([]dnsmanagement.PublicRoute, error) {
		snapshot, err := refresh.MonitoringSnapshot(ctx)
		if err != nil || !snapshot.Authoritative {
			return nil, dnsmanagement.ErrUnavailable
		}
		output := make([]dnsmanagement.PublicRoute, 0, len(snapshot.Routes))
		for _, route := range snapshot.Routes {
			output = append(output, dnsmanagement.PublicRoute{Hostname: route.Hostname, ServerID: route.ServerID})
		}
		return output, nil
	}
}

func dnsAddressFile(path string) dnsmanagement.DynamicAddressSource {
	if path == "" {
		return nil
	}
	return func(ctx context.Context) ([]netip.Addr, error) {
		if !filepath.IsAbs(path) || ctx.Err() != nil {
			return nil, dnsmanagement.ErrUnavailable
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 256 {
			return nil, dnsmanagement.ErrUnavailable
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, dnsmanagement.ErrUnavailable
		}
		defer file.Close()
		info, err = file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return nil, dnsmanagement.ErrUnavailable
		}
		data, err := io.ReadAll(io.LimitReader(file, 257))
		if err != nil || len(data) > 256 {
			return nil, dnsmanagement.ErrUnavailable
		}
		addrs := []netip.Addr{}
		for _, field := range strings.Fields(string(data)) {
			address, err := netip.ParseAddr(field)
			if err != nil || len(addrs) >= 2 {
				return nil, dnsmanagement.ErrUnavailable
			}
			addrs = append(addrs, address)
		}
		return addrs, nil
	}
}
