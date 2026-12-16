package pelican

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestClientRejectsUnsafeEndpointsWithoutEchoingInput(t *testing.T) {
	for _, raw := range []string{"https://user:secret@panel.example.test", "https://panel.example.test?token=secret", "https://panel.example.test/#secret", "https://panel.example.test:65536", "https://panel.example.test:0", "secret-invalid-url"} {
		_, err := NewClient(Config{BaseURL: raw, APIKey: "fixture"})
		if !errors.Is(err, ErrInvalidBaseURL) || strings.Contains(err.Error(), raw) || strings.Contains(err.Error(), "secret") {
			t.Fatal("unsafe endpoint must produce a sanitized configuration error")
		}
	}
}

func TestLegacyClientRefusesSameAuthorityRedirects(t *testing.T) {
	var redirected atomic.Int32
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect-target" {
			redirected.Add(1)
			w.WriteHeader(200)
			return
		}
		http.Redirect(w, r, "/redirect-target", http.StatusTemporaryRedirect)
	}))
	defer panel.Close()
	client, err := NewClient(Config{BaseURL: panel.URL, APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	err = client.do(t.Context(), http.MethodGet, "/servers", nil, &map[string]any{})
	if !errors.Is(err, ErrUnexpected) || redirected.Load() != 0 {
		t.Fatal("redirect was followed or accepted")
	}
}

func TestPanelResponseSizeLimit(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value":"`))
		_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes)))
		_, _ = w.Write([]byte(`"}`))
	}))
	defer panel.Close()
	client, err := NewClient(Config{BaseURL: panel.URL, APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]string
	err = client.do(t.Context(), http.MethodGet, "servers", nil, &response)
	if err == nil || !strings.Contains(err.Error(), "size limit") || len(response) != 0 {
		t.Fatal("oversized panel response was accepted")
	}
}
