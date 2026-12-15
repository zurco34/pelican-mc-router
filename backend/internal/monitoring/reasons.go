package monitoring

func ReasonText(reason string) string {
	switch reason {
	case "java_status":
		return "Minecraft Java status responded"
	case "connect_failed":
		return "TCP connection failed. Check service, port and firewall"
	case "connect_timeout":
		return "TCP connection timed out. Check network and firewall"
	case "status_failed":
		return "TCP reachable; Java status unavailable or invalid. Check status support and service type"
	case "policy_denied":
		return "Probe blocked. Check monitoring and manual destination policies"
	case "disabled":
		return "Not probed because routing is disabled, excluded or suspended"
	case "invalid_destination":
		return "Destination is invalid"
	case "cycle_timeout":
		return "Scan budget exhausted; not checked"
	case "inventory_unavailable":
		return "Current inventory unavailable; prior result cannot be verified"
	default:
		return "Waiting for a current check"
	}
}
