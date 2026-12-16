package router

import (
	"fmt"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/routepolicy"
	"github.com/zurco34/pelican-mc-router/pkg/models"
)

func BenchmarkPlanInventory(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			servers := make([]models.MinecraftServer, count)
			policies := make(map[string]routepolicy.Policy, count)
			for i := range servers {
				id := fmt.Sprintf("server-%d", i)
				servers[i] = models.MinecraftServer{UUID: id, Identifier: id, Name: id, BackendIP: "192.0.2.1", BackendPort: 25565}
				policies[id] = routepolicy.Policy{ServerUUID: id, Aliases: []string{fmt.Sprintf("alias-%d.example.test", i)}}
			}
			planner, err := NewPlanner("mc.example.test")
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				routes, err := planner.Plan(servers, policies)
				if err != nil || len(routes) != 2*count {
					b.Fatal("invalid load fixture plan", err)
				}
			}
		})
	}
}
