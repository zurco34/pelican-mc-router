package observability

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
)

type MonitoringMetrics struct {
	states    *prometheus.GaugeVec
	checks    *prometheus.CounterVec
	completed prometheus.Gauge
}

func NewMonitoringMetrics(reg prometheus.Registerer) (*MonitoringMetrics, error) {
	m := &MonitoringMetrics{states: prometheus.NewGaugeVec(prometheus.GaugeOpts{Namespace: metricNamespace, Subsystem: "monitoring", Name: "servers", Help: "Cached server states observed from the control plane."}, []string{"state"}), checks: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: metricNamespace, Subsystem: "monitoring", Name: "scans_total", Help: "Monitoring batches by bounded outcome."}, []string{"result"}), completed: prometheus.NewGauge(prometheus.GaugeOpts{Namespace: metricNamespace, Subsystem: "monitoring", Name: "last_completed_timestamp_seconds", Help: "Latest completed scheduled monitoring scan; use to detect stale state counts."})}
	for _, collector := range []prometheus.Collector{m.states, m.checks, m.completed} {
		if err := reg.Register(collector); err != nil {
			return nil, err
		}
	}
	for _, state := range []string{"online", "offline", "unknown"} {
		m.states.WithLabelValues(state).Set(0)
	}
	return m, nil
}
func (m *MonitoringMetrics) ObserveMonitoring(report monitoring.Report) {
	counts := map[string]int{}
	for _, r := range report.Results {
		counts[r.State]++
	}
	for _, state := range []string{"online", "offline", "unknown"} {
		m.states.WithLabelValues(state).Set(float64(counts[state]))
	}
	outcome := "partial"
	if report.State == "complete" {
		outcome = "complete"
	}
	m.checks.WithLabelValues(outcome).Inc()
	if !report.LastCompletedAt.IsZero() {
		m.completed.Set(float64(report.LastCompletedAt.Unix()))
	}
}
