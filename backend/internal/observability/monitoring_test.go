package observability

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
)

func TestMonitoringMetricLabelsAreBounded(t *testing.T) {
	reg := prometheus.NewRegistry()
	m, err := NewMonitoringMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	m.ObserveMonitoring(monitoring.Report{State: "arbitrary-private-diagnostic", Results: []monitoring.Result{{ID: "private-id", Name: "private-name", State: "online", Reason: "private-reason"}}})
	metrics, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, family := range metrics {
		for _, sample := range family.Metric {
			for _, label := range sample.Label {
				if strings.Contains(label.GetValue(), "private") || label.GetName() != "state" && label.GetName() != "result" {
					t.Fatal("unbounded metric label")
				}
			}
			if family.GetName() == "pelican_mc_router_monitoring_servers" && sample.Gauge.GetValue() == 1 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("missing online count")
	}
}
