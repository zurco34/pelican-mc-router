package infrared

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/zurco34/pelican-mc-router/internal/router"
	"go.yaml.in/yaml/v3"
)

func (c *Controller) ObserveRoutes(ctx context.Context) (router.ObservedRoutes, error) {
	if !c.mu.TryLock() {
		return router.ObservedRoutes{}, errors.New("route observation busy")
	}
	defer c.mu.Unlock()
	result := router.ObservedRoutes{Routes: map[string]string{}, Managed: map[string]bool{}, Source: "infrared_files"}
	root, err := os.OpenRoot(c.directory)
	if err != nil {
		return result, err
	}
	defer root.Close()
	directory, err := root.Open(".")
	if err != nil {
		return result, err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(10001)
	if err != nil && !errors.Is(err, io.EOF) {
		return result, err
	}
	if len(entries) > 10000 {
		return result, errors.New("too many proxy files")
	}
	bytesRead := 0
	for _, entry := range entries {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if !managedProxyFile(entry.Name()) {
			continue
		}
		if !entry.Type().IsRegular() {
			return result, errors.New("unsafe proxy file")
		}
		f, err := root.Open(entry.Name())
		if err != nil {
			return result, err
		}
		data, err := io.ReadAll(io.LimitReader(f, 1<<20))
		_ = f.Close()
		if err != nil || len(data) >= 1<<20 {
			return result, errors.New("unreadable proxy file")
		}
		bytesRead += len(data)
		if bytesRead > 16<<20 {
			return result, errors.New("proxy observation budget exceeded")
		}
		var cfg proxyConfig
		if err := yaml.Unmarshal(data, &cfg); err != nil || len(cfg.Addresses) != 1 {
			return result, errors.New("unsupported proxy configuration")
		}
		for _, host := range cfg.Domains {
			if _, duplicate := result.Routes[host]; duplicate {
				return result, errors.New("duplicate proxy domain")
			}
			if len(result.Routes) >= 32768 {
				return result, errors.New("route observation budget exceeded")
			}
			result.Routes[host] = cfg.Addresses[0]
			result.Managed[host] = true
		}
	}
	return result, nil
}
func (c *ReloadingController) ObserveRoutes(ctx context.Context) (router.ObservedRoutes, error) {
	if !c.mu.TryLock() {
		return router.ObservedRoutes{}, errors.New("route observation busy")
	}
	defer c.mu.Unlock()
	observer, ok := c.controller.(router.RouteObserver)
	if !ok {
		return router.ObservedRoutes{}, errors.New("route observation unavailable")
	}
	return observer.ObserveRoutes(ctx)
}
