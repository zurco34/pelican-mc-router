package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type dynamicTestTask struct{ called chan struct{} }

func (t dynamicTestTask) Run(context.Context) error {
	select {
	case t.called <- struct{}{}:
	default:
	}
	return nil
}
func TestDynamicIntervalResetAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var delay atomic.Int64
	delay.Store(int64(time.Hour))
	updates := make(chan struct{}, 1)
	called := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- NewTicker().RunDynamic(ctx, func(context.Context) (time.Duration, error) { return time.Duration(delay.Load()), nil }, updates, dynamicTestTask{called})
	}()
	delay.Store(int64(5 * time.Millisecond))
	updates <- struct{}{}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("new interval did not reset timer")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("dynamic scheduler did not stop")
	}
}
