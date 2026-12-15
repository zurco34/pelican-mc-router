package pelican

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

type endpointResolver func(context.Context, string) (string, error)

func (f endpointResolver) Resolve(ctx context.Context, host string) (string, error) {
	return f(ctx, host)
}
func TestEndpointSyntaxAndProductionPolicy(t *testing.T) {
	for _, endpoint := range []string{"https://user:secret@example.test/api", "http://example.test/api?key=private", "http://example.test/api#fragment", "file:///etc/shadow", "http://example.test\\evil"} {
		if ValidEndpoint(endpoint) {
			t.Fatal("unsafe endpoint accepted")
		}
	}
	policy, err := router.NewDestinationPolicy("192.0.2.0/24", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"http://127.0.0.1:8080", "http://169.254.169.254", "http://100.100.100.200"} {
		if _, err := PinnedTransport(policy)(t.Context(), endpoint); err == nil {
			t.Fatal("unsafe panel network accepted")
		}
	}
}
func TestPinnedPanelClientBlocksRedirectAndEnvironmentProxy(t *testing.T) {
	var leaked bool
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer foreign.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, foreign.URL, http.StatusFound) }))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	endpoint := "http://panel.example.test:" + u.Port()
	transport, err := PinnedTransport(endpointResolver(func(context.Context, string) (string, error) { return "127.0.0.1", nil }))(t.Context(), endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.(*http.Transport).CloseIdleConnections()
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:8080")
	if transport.(*http.Transport).Proxy != nil {
		t.Fatal("environment proxy remained enabled")
	}
	client, err := NewClient(Config{BaseURL: endpoint, APIKey: "fixture-key", Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListNodes(t.Context()); err == nil {
		t.Fatal("redirect accepted")
	}
	if leaked {
		t.Fatal("credential redirected")
	}
	_, err = transport.(*http.Transport).DialContext(t.Context(), "tcp", "foreign.example.test:80")
	if err == nil {
		t.Fatal("pinned authority changed")
	}
}
func TestDeniedResolutionPreventsTransport(t *testing.T) {
	if _, err := PinnedTransport(endpointResolver(func(context.Context, string) (string, error) { return "", errors.New("denied") }))(t.Context(), "https://panel.example.test/api"); err == nil {
		t.Fatal("denied resolution accepted")
	}
}
