package scheduler

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"
)

// RunDynamic resets its timer after a committed operational settings change.
// It retains the same single-worker and recoverable-error behavior as Run.
func (t *Ticker) RunDynamic(ctx context.Context, interval func(context.Context) (time.Duration, error), updates <-chan struct{}, task Task) error {
	if task == nil {
		return ErrTaskRequired
	}
	for {
		delay, err := interval(ctx)
		if err != nil {
			return err
		}
		if delay <= 0 {
			return ErrInvalidInterval
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case _, open := <-updates:
			timer.Stop()
			if !open {
				updates = nil
			}
			continue
		case <-timer.C:
			if err := task.Run(ctx); err != nil && ctx.Err() == nil {
				log.Warn().Msg("scheduled reconciliation failed")
			}
		}
	}
}
