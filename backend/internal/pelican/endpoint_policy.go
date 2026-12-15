package pelican

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type DestinationResolver interface {
	Resolve(context.Context, string) (string, error)
}
type TransportFactory func(context.Context, string) (http.RoundTripper, error)

func ValidEndpoint(raw string) bool {
	u, err := url.ParseRequestURI(raw)
	if err != nil {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == "" && !strings.ContainsAny(raw, "\r\n\\#?")
}

// PinnedTransport uses deployment policy, verifies every DNS answer through the
// resolver, bypasses environment proxies and refuses redirects in NewClient.
func PinnedTransport(policy DestinationResolver) TransportFactory {
	return func(ctx context.Context, endpoint string) (http.RoundTripper, error) {
		if !ValidEndpoint(endpoint) || policy == nil {
			return nil, errors.New("panel endpoint denied")
		}
		u, _ := url.Parse(endpoint)
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			port = "443"
			if u.Scheme == "http" {
				port = "80"
			}
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("panel port denied")
		}
		pinned, err := policy.Resolve(ctx, host)
		if err != nil {
			return nil, errors.New("panel destination denied")
		}
		ip, parseErr := netip.ParseAddr(pinned)
		if parseErr != nil || ip.Zone() != "" {
			return nil, errors.New("panel destination must be pinned")
		}
		pinned = ip.String()
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		transport.IdleConnTimeout = 5 * time.Second
		transport.MaxConnsPerHost = 4
		transport.MaxIdleConns = 4
		transport.MaxIdleConnsPerHost = 2
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			actualHost, actualPort, parseErr := net.SplitHostPort(address)
			if parseErr != nil || !strings.EqualFold(actualHost, host) || actualPort != port {
				return nil, errors.New("panel authority changed")
			}
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(pinned, port))
		}
		return transport, nil
	}
}
