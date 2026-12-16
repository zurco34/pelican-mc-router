// Package notifications delivers bounded operational summaries to authorized webhooks.
package notifications

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/monitoring"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

var ErrInvalid = errors.New("invalid notification configuration")
var ErrConflict = errors.New("notification configuration changed")
var ErrUnavailable = errors.New("notification destination unavailable or denied")

const maxCount = 100000

type Event string

const (
	ServerOffline    Event = "server_offline"
	ServerRecovered  Event = "server_recovered"
	PanelUnavailable Event = "panel_unavailable"
	PanelRecovered   Event = "panel_recovered"
	RoutingFailure   Event = "routing_failure"
	DNSMismatch      Event = "dns_mismatch"
	RepeatedFailure  Event = "repeated_sync_failure"
	RecoveryRequired Event = "recovery_required"
)

func Events() []Event {
	return []Event{ServerOffline, ServerRecovered, PanelUnavailable, PanelRecovered, RoutingFailure, DNSMismatch, RepeatedFailure, RecoveryRequired}
}

type Configuration struct {
	Enabled         bool    `json:"enabled"`
	Events          []Event `json:"events"`
	DelaySeconds    int     `json:"delay_seconds"`
	CooldownSeconds int     `json:"cooldown_seconds"`
}

type Channel struct {
	ID                   string `json:"id"`
	Revision             int64  `json:"revision"`
	CredentialConfigured bool   `json:"credential_configured"`
	Configuration
	ciphertext string
}

type Change struct {
	Configuration
	Endpoint string `json:"endpoint,omitempty"`
	Revision int64  `json:"revision"`
}

type Delivery struct {
	Channel string    `json:"channel"`
	Event   Event     `json:"event"`
	Count   int       `json:"count"`
	At      time.Time `json:"at"`
	Outcome string    `json:"outcome"`
}

type Snapshot struct {
	Available bool       `json:"available"`
	Channels  []Channel  `json:"channels"`
	History   []Delivery `json:"history"`
}

type Service struct {
	db        *sql.DB
	vault     *credentials.Vault
	transport pelican.TransportFactory
	operation sync.Mutex
}

func New(db *sql.DB, vault *credentials.Vault, transport pelican.TransportFactory) *Service {
	return &Service{db: db, vault: vault, transport: transport}
}

type databaseReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func validID(id string) bool { return id == "discord" || id == "http" }

func load(ctx context.Context, db databaseReader, id string) (Channel, error) {
	channel := Channel{ID: id, Configuration: Configuration{Events: []Event{}, DelaySeconds: 30, CooldownSeconds: 300}}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT configuration,ciphertext,revision FROM notification_channels WHERE channel=?`, id).Scan(&raw, &channel.ciphertext, &channel.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return channel, nil
	}
	if err != nil {
		return channel, err
	}
	if err := json.Unmarshal([]byte(raw), &channel.Configuration); err != nil {
		return channel, ErrUnavailable
	}
	channel.CredentialConfigured = channel.ciphertext != ""
	return channel, nil
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	result := Snapshot{Available: s.vault != nil && s.transport != nil, Channels: []Channel{}, History: []Delivery{}}
	for _, id := range []string{"discord", "http"} {
		c, err := load(ctx, s.db, id)
		if err != nil {
			return result, err
		}
		result.Channels = append(result.Channels, c)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT channel,event,count,at,outcome FROM notification_history ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Delivery
		var at int64
		if err := rows.Scan(&item.Channel, &item.Event, &item.Count, &at, &item.Outcome); err != nil {
			return result, err
		}
		item.At = time.Unix(at, 0).UTC()
		result.History = append(result.History, item)
	}
	return result, rows.Err()
}

func (s *Service) Configure(ctx context.Context, id string, input Change) (Channel, error) {
	if !validID(id) || input.Revision < 0 || input.Events == nil || len(input.Events) > len(Events()) ||
		input.DelaySeconds < 0 || input.DelaySeconds > 3600 || input.CooldownSeconds < 15 || input.CooldownSeconds > 86400 {
		return Channel{}, ErrInvalid
	}
	seen := map[Event]bool{}
	for _, event := range input.Events {
		if seen[event] || !slices.Contains(Events(), event) {
			return Channel{}, ErrInvalid
		}
		seen[event] = true
	}
	s.operation.Lock()
	defer s.operation.Unlock()
	current, err := load(ctx, s.db, id)
	if err != nil {
		return Channel{}, err
	}
	if current.Revision != input.Revision {
		return Channel{}, ErrConflict
	}
	if input.Endpoint != "" {
		if _, err := s.endpointTransport(ctx, id, input.Endpoint); err != nil {
			return Channel{}, err
		}
		raw := []byte(input.Endpoint)
		defer clear(raw)
		current.ciphertext, err = s.vault.Seal("notification:"+id, raw)
		if err != nil {
			return Channel{}, ErrUnavailable
		}
	}
	if input.Enabled && (current.ciphertext == "" || s.vault == nil || s.transport == nil || len(input.Events) == 0) {
		return Channel{}, ErrUnavailable
	}
	current.Configuration = input.Configuration
	current.Revision++
	current.CredentialConfigured = current.ciphertext != ""
	config, _ := json.Marshal(current.Configuration)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Channel{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO notification_channels VALUES(?,?,?,?)
  ON CONFLICT(channel) DO UPDATE SET configuration=excluded.configuration,ciphertext=excluded.ciphertext,revision=excluded.revision`,
		id, string(config), current.ciphertext, current.Revision); err != nil {
		return Channel{}, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM notification_queue WHERE channel=?", id); err != nil {
		return Channel{}, err
	}
	return current, tx.Commit()
}

func (s *Service) endpointTransport(ctx context.Context, id, endpoint string) (http.RoundTripper, error) {
	if s.transport == nil || s.vault == nil || len(endpoint) > 2048 || !strings.HasPrefix(endpoint, "https://") || !pelican.ValidEndpoint(endpoint) {
		return nil, ErrUnavailable
	}
	parsed, _ := url.Parse(endpoint)
	if id == "discord" && (!strings.EqualFold(parsed.Host, "discord.com") || !strings.HasPrefix(parsed.Path, "/api/webhooks/")) {
		return nil, ErrUnavailable
	}
	transport, err := s.transport(ctx, endpoint)
	if err != nil {
		return nil, ErrUnavailable
	}
	return transport, nil
}

type sendResult struct {
	outcome    string
	retry      bool
	retryAfter time.Duration
}

func (s *Service) send(ctx context.Context, c Channel, event Event, count int) sendResult {
	failed := sendResult{outcome: "destination_unavailable"}
	raw, err := s.vault.Open("notification:"+c.ID, c.ciphertext)
	if err != nil {
		return failed
	}
	defer clear(raw)
	endpoint := string(raw)
	conn, err := s.endpointTransport(ctx, c.ID, endpoint)
	if err != nil {
		return failed
	}
	if closer, ok := conn.(interface{ CloseIdleConnections() }); ok {
		defer closer.CloseIdleConnections()
	}
	var payload []byte
	if c.ID == "discord" {
		payload, _ = json.Marshal(map[string]any{"content": fmt.Sprintf("Pelican MC Router · %s (%d)", strings.ReplaceAll(string(event), "_", " "), count), "allowed_mentions": map[string]any{"parse": []string{}}})
	} else {
		payload, _ = json.Marshal(map[string]any{"event": event, "count": count, "source": "pelican-mc-router"})
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return failed
	}
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: conn, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(request)
	if err != nil {
		return sendResult{outcome: "transport_error", retry: true}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return sendResult{outcome: "delivered"}
	}
	if resp.StatusCode == 429 {
		return sendResult{outcome: "rate_limited", retry: true, retryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	return sendResult{outcome: "provider_rejected", retry: resp.StatusCode >= 500}
}

func (s *Service) TestDelivery(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrInvalid
	}
	s.operation.Lock()
	defer s.operation.Unlock()
	c, err := load(ctx, s.db, id)
	if err != nil {
		return err
	}
	result := s.send(ctx, c, "test", 1)
	if err := s.recordDelivery(ctx, s.db, id, "test", 1, time.Now().Unix(), result.outcome); err != nil {
		return err
	}
	if result.outcome != "delivered" {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) Serve(ctx context.Context) error {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			bounded, cancel := context.WithTimeout(ctx, 12*time.Second)
			if err := s.process(bounded, time.Now()); err != nil && ctx.Err() == nil {
				log.Warn().Msg("notification delivery state unavailable")
			}
			cancel()
		}
	}
}

func (s *Service) ObserveChecks(ctx context.Context, results []monitoring.Result) error {
	signals := make([]signal, 0, len(results))
	for _, result := range results {
		if result.CheckedAt.IsZero() || result.Reason == "cycle_timeout" || result.Stale {
			continue
		}
		if result.State == "online" || result.State == "offline" {
			event := ServerOffline
			if result.State == "online" {
				event = ServerRecovered
			}
			signals = append(signals, signal{"server:" + result.ID, result.State, event, result.State == "offline"})
		}
		mismatch := false
		known := false
		for _, dns := range result.DNS {
			if dns.AddressState == "address_mismatch" || dns.SRVState == "address_mismatch" || dns.SRVState == "port_mismatch" || dns.SRVState == "missing_for_custom_port" {
				mismatch = true
			}
			if dns.AddressState == "verified" || dns.SRVState == "verified" {
				known = true
			}
		}
		if mismatch || known {
			signals = append(signals, signal{"dns:" + result.ID, fmt.Sprint(mismatch), DNSMismatch, mismatch})
		}
	}
	return s.observe(ctx, signals, time.Now())
}

func (s *Service) ObserveControlPlane(ctx context.Context, panel, routing string, repeated, recovery bool) error {
	signals := []signal{
		{"repeated", fmt.Sprint(repeated), RepeatedFailure, repeated},
		{"recovery", fmt.Sprint(recovery), RecoveryRequired, recovery},
	}
	if routing != "" {
		signals = append(signals, signal{"routing", routing, RoutingFailure, routing == "offline"})
	}
	if panel != "" {
		event := PanelUnavailable
		if panel == "online" {
			event = PanelRecovered
		}
		signals = append(signals, signal{"panel", panel, event, panel == "offline"})
	}
	return s.observe(ctx, signals, time.Now())
}
