package monitoring

// Export intentionally excludes identities, destinations, domains, version
// strings and raw diagnostics. Only bounded aggregate findings are shareable.
func Export(report Report) map[string]any {
	counts := map[string]int{"online": 0, "offline": 0, "unknown": 0}
	routes := map[string]int{}
	dns := map[string]int{}
	for _, r := range report.Results {
		counts[r.State]++
		routes[r.RouteState]++
		for _, d := range r.DNS {
			dns[d.AddressState]++
			dns[d.SRVState]++
		}
	}
	return map[string]any{"network": report.Network, "proxy_network_verified": false, "state": report.State, "last_completed_at": report.LastCompletedAt, "servers": counts, "routes": routes, "dns_findings": dns, "omitted": report.Omitted, "extra_managed": report.ExtraManaged}
}
