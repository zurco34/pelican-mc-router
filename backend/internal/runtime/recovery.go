package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

var ErrRecoveryRequired = errors.New("route recovery required; reconcile before applying another change")

type recoveryExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func clearRecovery(ctx context.Context, db recoveryExecutor) error {
	_, err := db.ExecContext(ctx, "DELETE FROM route_recovery WHERE singleton=1")
	return err
}

// A marker precedes backend writes. A crash between the remote write and
// SQLite commit leaves an unambiguous signal to replay durable configuration.
func (r *RefreshTask) startRouteWrite(ctx context.Context, reconcile bool) error {
	if !reconcile && r.tracker.Snapshot().RecoveryRequired {
		return ErrRecoveryRequired
	}
	if r.snapshots == nil {
		return nil
	}
	_, err := r.snapshots.db.ExecContext(ctx, "INSERT OR IGNORE INTO route_recovery(singleton) VALUES(1)")
	if err != nil {
		return fmt.Errorf("record pending route operation: %w", err)
	}
	r.tracker.setRecoveryRequired(true)
	return nil
}

func (r *RefreshTask) finishRouteWrite(ctx context.Context) error {
	if r.snapshots != nil {
		if err := clearRecovery(ctx, r.snapshots.db); err != nil {
			return fmt.Errorf("clear route recovery marker: %w", err)
		}
	}
	r.tracker.setRecoveryRequired(false)
	return nil
}

func (r *RefreshTask) compensateRoutes(primary error, before []router.Route) error {
	ctx, cancel := context.WithTimeout(context.Background(), activationCompensationTimeout)
	defer cancel()
	// Ownership conflicts are a preflight result and do not mutate the backend.
	if !errors.Is(primary, router.ErrUnownedRoute) {
		if _, err := synchronizeRoutes(ctx, r.synchronizer, fixedRoutes(before)); err != nil {
			r.tracker.setRecoveryRequired(true)
			return errors.Join(primary, ErrRecoveryRequired, fmt.Errorf("restore last published routes: %w", err))
		}
	}
	if err := r.finishRouteWrite(ctx); err != nil {
		return errors.Join(primary, ErrRecoveryRequired, err)
	}
	return primary
}

func (r *RefreshTask) RecoverPending(ctx context.Context) error {
	if r.snapshots == nil {
		return nil
	}
	var pending bool
	err := r.snapshots.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM route_recovery)").Scan(&pending)
	r.tracker.setRecoveryRequired(err != nil || pending)
	return err
}

func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}
