package monitoring

import (
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

const maxDifferences = 4096

func routeDifferences(targets []Target, observation router.ObservedRoutes, includeExtras bool) ([]RouteDifference, int) {
	result := []RouteDifference{}
	omitted := 0
	desired := map[string]bool{}
	add := func(value RouteDifference) {
		if len(result) < maxDifferences {
			result = append(result, value)
		} else {
			omitted++
		}
	}
	for _, t := range targets {
		for _, domain := range t.Domains {
			desired[domain] = true
			actual, found := observation.Routes[domain]
			state := "mismatch"
			if !found {
				state = "missing"
			} else if routeState(Target{Host: t.Host, Port: t.Port, Domains: []string{domain}}, observation, true) == "matched" {
				continue
			}
			display := "absent"
			if found {
				display = safeDestination(actual)
			}
			add(RouteDifference{Domain: domain, Desired: safeDestination(net.JoinHostPort(t.Host, strconv.Itoa(t.Port))), Observed: display, State: state})
		}
	}
	if includeExtras {
		names := []string{}
		for domain := range observation.Managed {
			if !desired[domain] {
				names = append(names, domain)
			}
		}
		sort.Strings(names)
		for _, domain := range names {
			add(RouteDifference{Domain: safeText(domain, 253), Desired: "absent", Observed: safeDestination(observation.Routes[domain]), State: "extra_managed"})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Domain < result[j].Domain })
	return result, omitted
}

// Control APIs can contain malformed strings. Display only a bounded host:port
// representation, never arbitrary URL/userinfo or control characters.
func safeDestination(value string) string {
	host, rawPort, err := net.SplitHostPort(value)
	port, parseErr := strconv.Atoi(rawPort)
	if err != nil || parseErr != nil || port < 1 || port > 65535 || len(host) == 0 || len(host) > 253 {
		return "invalid destination"
	}
	if net.ParseIP(host) == nil {
		for _, r := range host {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-') {
				return "invalid destination"
			}
		}
	}
	return net.JoinHostPort(strings.ToLower(host), strconv.Itoa(port))
}
