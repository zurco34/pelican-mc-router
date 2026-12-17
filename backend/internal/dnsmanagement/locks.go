package dnsmanagement

import (
	"context"
	"slices"
	"sync"
	"time"
)

type accountGate struct {
	token chan struct{}
	users int
}

type rateState struct {
	until time.Time
	wait  time.Duration
}

func (s *Service) lockAccounts(ctx context.Context, accounts ...string) (func(), error) {
	for i := range accounts {
		accounts[i] = scopeID(accounts[i])
	}
	slices.Sort(accounts)
	accounts = slices.Compact(accounts)
	release := make([]func(), 0, len(accounts))
	unlock := func() {
		for i := len(release) - 1; i >= 0; i-- {
			release[i]()
		}
	}
	for _, account := range accounts {
		free, err := s.lockAccount(ctx, account)
		if err != nil {
			unlock()
			return nil, err
		}
		release = append(release, free)
	}
	return unlock, nil
}

func (s *Service) lockAccount(ctx context.Context, account string) (func(), error) {
	s.mu.Lock()
	gate := s.accounts[account]
	if gate == nil {
		gate = &accountGate{token: make(chan struct{}, 1)}
		s.accounts[account] = gate
	}
	gate.users++
	s.mu.Unlock()
	release := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		gate.users--
		if gate.users == 0 {
			delete(s.accounts, account)
		}
	}
	select {
	case gate.token <- struct{}{}:
		return func() {
			<-gate.token
			release()
		}, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

func (s *Service) lockScope(ctx context.Context, scope string) (stored, func(), error) {
	initial, err := s.load(ctx, scope)
	if err != nil {
		return stored{}, nil, err
	}
	unlock, err := s.lockAccounts(ctx, initial.Account)
	if err != nil {
		return stored{}, nil, err
	}
	current, err := s.load(ctx, scope)
	if err == nil && initial.Account != current.Account {
		err = ErrConflict
	}
	if err != nil {
		unlock()
		return stored{}, nil, err
	}
	return current, unlock, nil
}

// Run independent account batches across ticks. A slow account cannot hold
// back the next scheduled pass for an account whose previous batch finished.
func scheduleDNS(ctx context.Context, ticks <-chan time.Time, list func(context.Context) []Snapshot, reconcile func(context.Context, string)) {
	ctx, cancel := context.WithCancel(ctx)
	slots := make(chan struct{}, 4)
	finished := make(chan string, 16)
	active := make(map[string]bool)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case account := <-finished:
			delete(active, account)
		case _, ok := <-ticks:
			if !ok {
				return
			}
			byAccount := make(map[string][]string)
			for _, scope := range list(ctx) {
				if scope.Enabled && scope.State != "account_disabled" && !active[scope.Account] {
					byAccount[scope.Account] = append(byAccount[scope.Account], scope.Scope)
				}
			}
			for account, scopes := range byAccount {
				if len(active) >= 16 {
					break
				}
				active[account] = true
				workers.Go(func() {
					for _, scope := range scopes {
						select {
						case slots <- struct{}{}:
						case <-ctx.Done():
							return
						}
						bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
						reconcile(bounded, scope)
						cancel()
						<-slots
					}
					select {
					case finished <- account:
					case <-ctx.Done():
					}
				})
			}
		}
	}
}
