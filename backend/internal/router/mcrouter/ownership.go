package mcrouter

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

type ownershipRecord struct {
	previous string
	target   string
}

type Ownership struct {
	db    *sql.DB
	scope string
}

// NewOwnership partitions the journal by deployed backend endpoint. Persist
// only its hash so the ownership table does not disclose the control API URL.
func NewOwnership(db *sql.DB, endpoint string) *Ownership {
	return &Ownership{db: db, scope: fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimRight(strings.TrimSpace(endpoint), "/"))))}
}

func WithOwnership(ownership *Ownership) Option {
	return func(c *Controller) { c.ownership = ownership }
}

func (o *Ownership) list(ctx context.Context) (map[string]ownershipRecord, error) {
	rows, err := o.db.QueryContext(ctx, `SELECT hostname, previous_target, target FROM mcrouter_owned_routes WHERE backend_scope=?`, o.scope)
	if err != nil {
		return nil, fmt.Errorf("read route ownership: %w", err)
	}
	defer rows.Close()
	var host string
	var state ownershipRecord
	records := make(map[string]ownershipRecord)
	for rows.Next() {
		if err := rows.Scan(&host, &state.previous, &state.target); err != nil {
			return nil, fmt.Errorf("decode route ownership: %w", err)
		}
		records[host] = state
	}
	return records, rows.Err()
}

func (o *Ownership) stage(ctx context.Context, hostname, previous, target string) error {
	_, err := o.db.ExecContext(ctx, `INSERT INTO mcrouter_owned_routes (backend_scope, hostname, previous_target, target)
		VALUES (?,?,?,?) ON CONFLICT(backend_scope,hostname) DO UPDATE SET previous_target=excluded.previous_target,target=excluded.target`, o.scope, hostname, previous, target)
	if err != nil {
		return fmt.Errorf("persist route ownership intent: %w", err)
	}
	return nil
}

func (o *Ownership) forget(ctx context.Context, hostname string) error {
	_, err := o.db.ExecContext(ctx, `DELETE FROM mcrouter_owned_routes WHERE backend_scope=? AND hostname=?`, o.scope, hostname)
	if err != nil {
		return fmt.Errorf("release route ownership: %w", err)
	}
	return nil
}

func (r ownershipRecord) matches(target string) bool {
	return target != "" && (target == r.target || target == r.previous)
}

func (c *Controller) reconcileOwned(ctx context.Context, desired map[string]string, hostnames []string, observed map[string]string, result router.ReconciliationResult) (router.ReconciliationResult, error) {
	records, err := c.ownership.list(ctx)
	if err != nil {
		return result, err
	}
	current := make(map[string]string, len(observed))
	for host, target := range observed {
		normalized := strings.Trim(strings.ToLower(strings.TrimSpace(host)), ".")
		if _, exists := current[normalized]; exists || normalized != host {
			return result, errors.New("mcrouter: cannot establish normalized route ownership")
		}
		current[host] = target
	}
	// Detect collisions across the complete plan before changing any entry.
	for _, host := range hostnames {
		if target, exists := current[host]; exists && target != desired[host] && !records[host].matches(target) {
			return result, router.ErrUnownedRoute
		}
	}
	for _, host := range hostnames {
		next := desired[host]
		before, exists := current[host]
		if exists && before == next {
			// An identical legacy route may continue serving, but ownership
			// cannot be inferred from equality alone.
			if records[host].matches(before) {
				if err := c.ownership.stage(ctx, host, "", next); err != nil {
					return result, err
				}
			}
			continue
		}
		if err := c.ownership.stage(ctx, host, before, next); err != nil {
			return result, err
		}
		if err := c.client.CreateRoute(ctx, host, next); err != nil {
			return result, backendWriteError(ctx, "mcrouter: write owned route failed")
		}
		if exists {
			result.Updated++
		} else {
			result.Created++
		}
		result.Changed = true
		if err := c.ownership.stage(ctx, host, "", next); err != nil {
			return result, err
		}
	}

	stale := make([]string, 0, len(records))
	for host := range records {
		if _, keep := desired[host]; !keep {
			stale = append(stale, host)
		}
	}
	sort.Strings(stale)
	for _, host := range stale {
		if records[host].matches(current[host]) {
			if err := c.client.DeleteRoute(ctx, host); err != nil {
				return result, backendWriteError(ctx, "mcrouter: delete owned route failed")
			}
			result.Deleted++
			result.Changed = true
		}
		if err := c.ownership.forget(ctx, host); err != nil {
			return result, err
		}
	}
	return result, nil
}

// ValidateTransition rejects a requested removal of a hostname still served
// by a foreign entry. Background reconciliation leaves those entries alone.
func (c *Controller) ValidateTransition(ctx context.Context, before, after []router.Route) error {
	if c.ownership == nil {
		return router.ErrUnownedRoute
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	current, err := c.client.ListRoutes(ctx)
	if err != nil {
		return err
	}
	records, err := c.ownership.list(ctx)
	if err != nil {
		return err
	}
	prior := make(map[string]string, len(before))
	for _, route := range before {
		prior[route.Hostname] = net.JoinHostPort(route.Backend.Host, strconv.Itoa(route.Backend.Port))
	}
	desired := make(map[string]string, len(after))
	for _, route := range after {
		host := strings.ToLower(route.Hostname)
		target := net.JoinHostPort(route.Backend.Host, strconv.Itoa(route.Backend.Port))
		desired[host] = target
		if observed, exists := current[host]; exists && !records[host].matches(observed) && (observed != target || prior[host] != target) {
			return router.ErrUnownedRoute
		}
	}
	for _, route := range before {
		if _, keep := desired[route.Hostname]; keep {
			continue
		}
		if observed, exists := current[route.Hostname]; exists && !records[route.Hostname].matches(observed) {
			return router.ErrUnownedRoute
		}
	}
	return nil
}

func backendWriteError(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New(message)
}
