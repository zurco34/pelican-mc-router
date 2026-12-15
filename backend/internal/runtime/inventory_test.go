package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/zurco34/pelican-mc-router/pkg/models"
)

type inventorySource struct {
	servers []models.MinecraftServer
	err     error
	calls   int
}

func (s *inventorySource) Discover(context.Context) ([]models.MinecraftServer, error) {
	s.calls++
	return s.servers, s.err
}

func TestInventoryServesOnlyLastSuccessfulSnapshot(t *testing.T) {
	t.Parallel()
	source := &inventorySource{servers: []models.MinecraftServer{{UUID: "server"}}}
	inventory := NewInventory(source)
	if _, err := inventory.Discover(context.Background()); !errors.Is(err, ErrInventoryUnavailable) {
		t.Fatalf("Discover() error = %v", err)
	}
	if err := inventory.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	servers, err := inventory.Discover(context.Background())
	if err != nil || len(servers) != 1 || source.calls != 1 {
		t.Fatalf("snapshot = %#v, error = %v, calls = %d", servers, err, source.calls)
	}
	servers[0].UUID = "mutated"
	again, err := inventory.Discover(context.Background())
	if err != nil || again[0].UUID != "server" {
		t.Fatalf("snapshot was mutable: %#v, error = %v", again, err)
	}
}

func TestInventorySnapshotKeepsLastSuccessfulTimeAndFacts(t *testing.T) {
	source := &inventorySource{servers: []models.MinecraftServer{{Name: "First"}}}
	inventory := NewInventory(source)
	if _, timestamp, err := inventory.Snapshot(); !errors.Is(err, ErrInventoryUnavailable) || !timestamp.IsZero() {
		t.Fatal("cold inventory must have no timestamp")
	}
	if err := inventory.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, at, err := inventory.Snapshot()
	if err != nil || at.IsZero() || len(rows) != 1 {
		t.Fatal("missing initial snapshot")
	}
	rows[0].Name = "mutated"
	source.servers[0].Name = "Second"
	source.err = errors.New("discovery unavailable")
	if err := inventory.Refresh(t.Context()); err == nil {
		t.Fatal("failed refresh unexpectedly succeeded")
	}
	again, previous, err := inventory.Snapshot()
	if err != nil || len(again) != 1 || again[0].Name != "First" || !previous.Equal(at) || source.calls != 2 {
		t.Fatal("failed refresh or reader mutated the last successful snapshot")
	}
	source.err, source.servers = nil, nil
	if err := inventory.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	empty, next, err := inventory.Snapshot()
	if err != nil || len(empty) != 0 || next.Before(at) {
		t.Fatal("valid empty snapshot must be distinguishable from unavailable discovery")
	}
}

func TestInventoryStatusIsDetachedDuringConcurrentReads(t *testing.T) {
	status := "fixture"
	source := &inventorySource{servers: []models.MinecraftServer{{UUID: "server", Status: &status}}}
	inventory := NewInventory(source)
	if err := inventory.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	status = "source-mutated"
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 100 {
				rows, _, err := inventory.Snapshot()
				if err != nil {
					t.Error(err)
					return
				}
				if *rows[0].Status != "fixture" {
					t.Error("cached pointer escaped")
				}
				*rows[0].Status = "reader-mutated"
			}
		})
	}
	wg.Wait()
}

func BenchmarkInventorySnapshot(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			servers := make([]models.MinecraftServer, count)
			for i := range servers {
				servers[i] = models.MinecraftServer{UUID: fmt.Sprintf("server-%d", i), Name: "Synthetic Minecraft", BackendIP: "192.0.2.1", BackendPort: 25565}
			}
			inventory := NewInventory(&inventorySource{servers: servers})
			if err := inventory.Refresh(b.Context()); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					rows, _, err := inventory.Snapshot()
					if err != nil || len(rows) != count {
						b.Fatal("invalid snapshot")
					}
				}
			})
		})
	}
}
