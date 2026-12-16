package notifications

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNotificationsCoalesceAndRetryWithEncryptedDestination(t *testing.T) {
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "notify.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	webhook := "https://discord.com/api/webhooks/fixture/opaque-token"
	service := New(db, vault, func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		if endpoint != webhook {
			return nil, errors.New("destination denied")
		}
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != webhook {
				t.Fatal("destination changed")
			}
			var payload struct {
				Content  string `json:"content"`
				Mentions struct {
					Parse []string `json:"parse"`
				} `json:"allowed_mentions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(payload.Content, "server offline (2)") || payload.Mentions.Parse == nil || len(payload.Mentions.Parse) != 0 {
				t.Fatal("unsafe or incorrect Discord payload")
			}
			status := 429
			if calls > 1 {
				status = 204
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": []string{"30"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}), nil
	})
	ctx := t.Context()
	settings := Change{Configuration: Configuration{Enabled: true, Events: []Event{ServerOffline}, DelaySeconds: 5, CooldownSeconds: 60}, Endpoint: webhook}
	if _, err := service.Configure(ctx, "discord", settings); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Configure(ctx, "discord", settings); !errors.Is(err, ErrConflict) {
		t.Fatal("stale revision accepted", err)
	}
	result, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "opaque-token") || strings.Contains(string(raw), "ciphertext") {
		t.Fatal("credential disclosed")
	}
	now := time.Now()
	signals := []signal{{"server:a", "offline", ServerOffline, true}, {"server:b", "offline", ServerOffline, true}}
	if err := service.observe(ctx, signals, now); err != nil {
		t.Fatal(err)
	}
	if err := service.observe(ctx, signals, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := service.process(ctx, now.Add(4*time.Second)); err != nil || calls != 0 {
		t.Fatal("delay bypassed", err)
	}
	if err := service.process(ctx, now.Add(5*time.Second)); err != nil || calls != 1 {
		t.Fatal("first delivery missing", err)
	}
	if err := service.process(ctx, now.Add(34*time.Second)); err != nil || calls != 1 {
		t.Fatal("retry delay bypassed", err)
	}
	if err := service.process(ctx, now.Add(35*time.Second)); err != nil || calls != 2 {
		t.Fatal("retry not delivered", err)
	}
	report, err := service.Snapshot(ctx)
	if err != nil || len(report.History) != 2 || report.History[0].Outcome != "delivered" || report.History[0].Count != 2 {
		t.Fatal("delivery history wrong", err)
	}
	var ciphertext string
	if err := db.QueryRow("SELECT ciphertext FROM notification_channels WHERE channel='discord'").Scan(&ciphertext); err != nil || strings.Contains(ciphertext, "opaque-token") || !strings.HasPrefix(ciphertext, "v1:") {
		t.Fatal("unsealed durable endpoint", err)
	}
	if err := service.observe(ctx, []signal{{"server:c", "offline", ServerOffline, true}}, now.Add(36*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := service.process(ctx, now.Add(41*time.Second)); err != nil || calls != 2 {
		t.Fatal("cooldown bypassed", err)
	}
}

func TestNotificationURLValidationAndRedirectDenial(t *testing.T) {
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	s := New(nil, vault, func(context.Context, string) (http.RoundTripper, error) {
		return roundTripper(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": []string{"https://denied.example.test/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}), nil
	})
	for _, bad := range []string{"http://example.test/", "https://a:b@example.test/", "https://discord.com.example.test/api/webhooks/a/b", "https://discord.com/api/webhooks/a/b?x=y"} {
		if _, err := s.endpointTransport(t.Context(), "discord", bad); !errors.Is(err, ErrUnavailable) {
			t.Fatal("unsafe endpoint accepted", err)
		}
	}
	sealed, err := vault.Seal("notification:http", []byte("https://approved.example.test/notify"))
	if err != nil {
		t.Fatal(err)
	}
	result := s.send(t.Context(), Channel{ID: "http", ciphertext: sealed}, "test", 1)
	if result.outcome != "provider_rejected" || result.retry || calls != 1 {
		t.Fatal("redirect was followed or retried")
	}
}
