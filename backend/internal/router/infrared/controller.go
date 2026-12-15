package infrared

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"

	"go.yaml.in/yaml/v3"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

const managedProxyPrefix = "pelican-mc-router-"

var (
	errEmptyDirectory = errors.New(
		"infrared: proxy directory must not be empty",
	)
	errEmptyServerID = errors.New(
		"infrared: route server ID must not be empty",
	)
	errInvalidServerID = errors.New(
		"infrared: route server ID must be a filename-safe value",
	)
	errDuplicateServerID = errors.New(
		"infrared: duplicate route server ID",
	)
)

type Config struct {
	Directory string
}

type Controller struct {
	mu        sync.Mutex
	directory string
}
type renderedProxyConfiguration struct {
	filename string
	data     []byte
}

func NewController(config Config) (*Controller, error) {
	directory := strings.TrimSpace(config.Directory)
	if directory == "" {
		return nil, errEmptyDirectory
	}

	return &Controller{
		directory: filepath.Clean(directory),
	}, nil
}

func (c *Controller) Reconcile(
	ctx context.Context,
	routes []router.Route,
) error {
	_, err := c.ReconcileChanges(ctx, routes)

	return err
}

func (c *Controller) ReconcileChanges(
	ctx context.Context,
	routes []router.Route,
) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf(
			"infrared: reconcile routes: %w",
			err,
		)
	}

	desiredFiles := make(map[string]struct{}, len(routes))
	groups := make(map[string][]router.Route)
	domains := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		filename, err := proxyFilename(route.ServerID)
		if err != nil {
			return false, fmt.Errorf("infrared: build proxy filename: %w", err)
		}
		name := normalizeDomain(route.Hostname)
		if _, exists := domains[name]; exists {
			return false, router.ErrInvalidRoutePlan
		}
		domains[name] = struct{}{}
		groups[filename] = append(groups[filename], route)
		desiredFiles[filename] = struct{}{}
	}
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)
	configurations := make([]renderedProxyConfiguration, 0, len(groups))
	for _, name := range names {
		data, err := renderRoutes(groups[name])
		if err != nil {
			return false, fmt.Errorf("infrared: render proxy: %w", err)
		}
		configurations = append(configurations, renderedProxyConfiguration{filename: name, data: data})
	}
	if err := os.MkdirAll(c.directory, 0o755); err != nil {
		return false, fmt.Errorf(
			"infrared: create proxy directory %q: %w",
			c.directory,
			err,
		)
	}

	if err := inspectProxyDirectory(ctx, c.directory, desiredFiles, domains); err != nil {
		return false, err
	}

	changed := false

	for _, configuration := range configurations {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf(
				"infrared: reconcile routes: %w",
				err,
			)
		}

		path := filepath.Join(
			c.directory,
			configuration.filename,
		)

		needsUpdate, err := proxyConfigurationNeedsUpdate(
			path,
			configuration.data,
			0o644,
		)
		if err != nil {
			return false, fmt.Errorf(
				"infrared: inspect proxy configuration %q: %w",
				path,
				err,
			)
		}

		if !needsUpdate {
			continue
		}

		if err := writeFileAtomic(
			path,
			configuration.data,
			0o644,
		); err != nil {
			return false, fmt.Errorf(
				"infrared: write proxy configuration %q: %w",
				path,
				err,
			)
		}

		changed = true
	}

	staleRemoved, err := removeStaleProxyConfigurations(
		ctx,
		c.directory,
		desiredFiles,
	)
	if err != nil {
		return false, err
	}

	return changed || staleRemoved, nil
}

func proxyFilename(serverID string) (string, error) {
	serverID = strings.TrimSpace(serverID)

	if serverID == "" {
		return "", errEmptyServerID
	}

	if serverID == "." ||
		serverID == ".." ||
		strings.ContainsAny(serverID, `/\`) ||
		strings.ContainsRune(serverID, '\x00') {
		return "", errInvalidServerID
	}

	return managedProxyPrefix + serverID + ".yml", nil
}

func proxyConfigurationNeedsUpdate(
	path string,
	data []byte,
	permissions os.FileMode,
) (bool, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return true, nil
	case err != nil:
		return false, fmt.Errorf(
			"inspect existing file: %w",
			err,
		)
	}

	if !info.Mode().IsRegular() {
		return false, router.ErrUnownedRoute
	}

	existing, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf(
			"read existing file: %w",
			err,
		)
	}

	if !bytes.Equal(existing, data) {
		return true, nil
	}

	return info.Mode().Perm() != permissions.Perm(), nil
}

func removeStaleProxyConfigurations(
	ctx context.Context,
	directory string,
	desiredFiles map[string]struct{},
) (bool, error) {
	entries, err := os.ReadDir(directory)

	if err != nil {
		return false, fmt.Errorf(
			"infrared: read proxy directory %q: %w",
			directory,
			err,
		)
	}

	changed := false

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("infrared: reconcile routes: %w", err)
		}

		if entry.IsDir() {
			continue
		}

		name := entry.Name()

		if !managedProxyFile(name) || !entry.Type().IsRegular() {
			continue
		}

		if _, exists := desiredFiles[name]; exists {
			continue
		}

		path := filepath.Join(directory, name)

		if err := os.Remove(path); err != nil {
			return false, fmt.Errorf(
				"infrared: remove stale proxy configuration %q: %w",
				path,
				err,
			)
		}

		changed = true

	}

	return changed, nil
}

func writeFileAtomic(
	path string,
	data []byte,
	permissions os.FileMode,
) error {
	directory := filepath.Dir(path)

	file, err := os.CreateTemp(
		directory,
		"."+filepath.Base(path)+".tmp-*",
	)
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}

	temporaryPath := file.Name()

	defer func() {
		_ = file.Close()
		_ = os.Remove(temporaryPath)
	}()

	if err := file.Chmod(permissions); err != nil {
		return fmt.Errorf("set temporary file permissions: %w", err)
	}

	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write temporary file: %w", err)
	}

	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync temporary file: %w", err)
	}

	if err := file.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}

	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace destination file: %w", err)
	}

	return nil
}

func managedProxyFile(name string) bool {
	return strings.HasPrefix(name, managedProxyPrefix) && filepath.Ext(name) == ".yml"
}

func normalizeDomain(value string) string {
	return strings.Trim(strings.ToLower(strings.TrimSpace(value)), ".")
}

func inspectProxyDirectory(ctx context.Context, directory string, desired map[string]struct{}, domains map[string]struct{}) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return fmt.Errorf("infrared: inspect proxy directory: %w", err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if managedProxyFile(name) && entry.Type().IsRegular() {
			continue
		}
		if _, exists := desired[name]; exists {
			return router.ErrUnownedRoute
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".yml", ".yaml", ".json":
		default:
			continue
		}
		if entry.IsDir() {
			continue
		}
		if !entry.Type().IsRegular() {
			return router.ErrUnownedRoute
		}
		if len(domains) == 0 {
			continue
		}
		if err := inspectForeignProxy(filepath.Join(directory, name), domains); err != nil {
			return err
		}
	}
	return nil
}

func inspectForeignProxy(path string, domains map[string]struct{}) error {
	file, err := os.Open(path)
	if err != nil {
		return errors.New("infrared: foreign proxy configuration unreadable")
	}
	defer file.Close()
	const maxProxySize = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, maxProxySize+1))
	if err != nil || len(data) > maxProxySize {
		return errors.New("infrared: foreign proxy configuration unreadable")
	}
	var proxy proxyConfig
	if err := yaml.Unmarshal(data, &proxy); err != nil {
		return errors.New("infrared: foreign proxy configuration invalid")
	}
	for _, domain := range proxy.Domains {
		pattern := normalizeDomain(domain)
		for host := range domains {
			if host == pattern || wildcardMatches(pattern, host) {
				return router.ErrUnownedRoute
			}
		}
	}
	return nil
}

// Infrared '*' matches any sequence, including across label boundaries.
func wildcardMatches(pattern, value string) bool {
	if !strings.Contains(pattern, "*") {
		return false
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = strings.TrimPrefix(value, parts[0])
	end := parts[len(parts)-1]
	if !strings.HasSuffix(value, end) {
		return false
	}
	value = strings.TrimSuffix(value, end)
	for _, part := range parts[1 : len(parts)-1] {
		_, after, ok := strings.Cut(value, part)
		if !ok {
			return false
		}
		value = after
	}
	return true
}

func (c *Controller) ValidateTransition(ctx context.Context, _ []router.Route, after []router.Route) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	names := make(map[string]struct{}, len(after))
	domains := make(map[string]struct{}, len(after))
	for _, route := range after {
		name, err := proxyFilename(route.ServerID)
		if err != nil {
			return err
		}
		names[name] = struct{}{}
		domains[normalizeDomain(route.Hostname)] = struct{}{}
	}
	if _, err := os.Stat(c.directory); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return inspectProxyDirectory(ctx, c.directory, names, domains)
}
