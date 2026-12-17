package dnsmanagement

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func TestDomeneshopScopedOwnershipAndRotation(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "dns.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	fixture := Credential{Token: "fixture-id", Secret: "fixture-secret"}
	zoneA, zoneB := "60629", "60630"
	writes := 0
	requests := []string{}
	lose := false
	gatewayFailure := false
	records := map[string]map[string]domeneshopRecord{
		zoneA: {"7": {ID: 7, Host: "externally-managed", Type: "A", TTL: 300, Data: "192.0.2.9"}},
		zoneB: {},
	}
	makeDomain := func(id int) map[string]any {
		return map[string]any{"id": id, "domain": map[int]string{60629: "one.test", 60630: "two.test"}[id], "services": map[string]bool{"dns": true}}
	}
	adapter := DomeneshopFactory(func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		if endpoint != domeneshopEndpoint {
			t.Fatal("unexpected endpoint")
		}
		return roundTrip(func(req *http.Request) (*http.Response, error) {
			user, password, ok := req.BasicAuth()
			if !ok || user != fixture.Token || password != fixture.Secret || gatewayFailure {
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("upstream error with private details"))}, nil
			}
			requests = append(requests, req.Method+" "+req.URL.Path)
			parts := strings.Split(strings.TrimPrefix(req.URL.Path, "/v0/domains"), "/")
			var payload any
			code := 200
			switch {
			case len(parts) == 1 && req.Method == http.MethodGet:
				payload = []any{makeDomain(60629), makeDomain(60630)}
			case len(parts) == 2 && req.Method == http.MethodGet:
				id, _ := strconv.Atoi(parts[1])
				payload = makeDomain(id)
			case len(parts) == 3 && req.Method == http.MethodGet:
				values := []domeneshopRecord{}
				for _, item := range records[parts[1]] {
					values = append(values, item)
				}
				payload = values
			case len(parts) == 4 && req.Method == http.MethodGet:
				payload = records[parts[1]][parts[3]]
			case len(parts) == 3 && req.Method == http.MethodPost:
				writes++
				var item domeneshopRecord
				if err := json.NewDecoder(req.Body).Decode(&item); err != nil {
					t.Fatal(err)
				}
				item.ID = int64(writes + 10)
				records[parts[1]][strconv.FormatInt(item.ID, 10)] = item
				if lose {
					return nil, errors.New("lost fixture response")
				}
				payload, code = domeneshopRecord{ID: item.ID}, 201
			case len(parts) == 4 && req.Method == http.MethodPut:
				writes++
				var item domeneshopRecord
				if err := json.NewDecoder(req.Body).Decode(&item); err != nil {
					t.Fatal(err)
				}
				item.ID, _ = strconv.ParseInt(parts[3], 10, 64)
				records[parts[1]][parts[3]] = item
				code = 204
			case len(parts) == 4 && req.Method == http.MethodDelete:
				writes++
				delete(records[parts[1]], parts[3])
				code = 204
			default:
				t.Fatal("unexpected mock provider request")
			}
			raw, _ := json.Marshal(payload)
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
		}), nil
	})
	service := New(db, vault, map[string]ProviderFactory{Domeneshop: adapter})
	account, err := service.SaveAccount(ctx, AccountChange{Provider: Domeneshop, Label: "Fixture DNS", Enabled: true, Credential: fixture})
	if err != nil {
		t.Fatal(err)
	}
	var ciphertext string
	if err := db.QueryRowContext(ctx, "SELECT credential FROM dns_accounts WHERE id=?", account.ID).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ciphertext, fixture.Token) || strings.Contains(ciphertext, fixture.Secret) {
		t.Fatal("cleartext credentials persisted")
	}
	changes := []Change{
		{Document: Document{Provider: Domeneshop, Account: account.ID, Scope: "cbd9d435-ae24-4363-a6ff-32edeea323d4", ZoneID: zoneA, ZoneName: "one.test", Enabled: true, Records: []Record{
			{Name: "externally-managed.one.test", Type: "A", TTL: 300, Content: "192.0.2.9"},
		}}},
		{Document: Document{Provider: Domeneshop, Account: account.ID, Scope: "71bf7c34-07be-4059-9707-11db9ed66148", ZoneID: zoneB, ZoneName: "two.test", Enabled: true, Records: []Record{
			{Name: "_minecraft._tcp.play.two.test", Type: "SRV", TTL: 600, Data: &SRV{Port: 25577, Target: "public.example.test", Priority: 0, Weight: 5}},
		}}},
	}
	if preview, err := service.Change(ctx, changes[0], true); err != nil || !preview.Conflict {
		t.Fatal("identical foreign record was not recognized", err)
	}
	changes[0].Records[0].Name = "play.one.test"
	save := func(change *Change) {
		t.Helper()
		preview, err := service.Change(ctx, *change, true)
		if err != nil || preview.Conflict {
			t.Fatal("preview failed", err)
		}
		change.Preview = preview.Token
		if err := service.Save(ctx, *change); err != nil {
			t.Fatal(err)
		}
		change.Revision++
	}
	for i := range changes {
		save(&changes[i])
	}
	if writes != 0 {
		t.Fatal("preview or save wrote provider records")
	}
	lose = true
	if err := service.ReconcileScope(ctx, changes[0].Scope); !errors.Is(err, ErrUnavailable) {
		t.Fatal("lost response must report failure", err)
	}
	service = New(db, vault, map[string]ProviderFactory{Domeneshop: adapter})
	lose = false
	if err := service.ReconcileScope(ctx, changes[0].Scope); !errors.Is(err, ErrConflict) || writes != 1 {
		t.Fatal("unacknowledged create was repeated or adopted after restart", err)
	}
	if err := service.ReconcileScope(ctx, changes[1].Scope); err != nil || writes != 2 {
		t.Fatal("independent scope was affected by a conflict", err)
	}
	r := records[zoneB]["12"]
	if r.Host != "_minecraft._tcp.play" || r.Port == nil || *r.Port != 25577 || r.TTL != 600 {
		t.Fatal("SRV fields were not correctly sent")
	}
	newCredential := Credential{Token: fixture.Token, Secret: "rotated-fixture-secret"}
	rotation := AccountChange{ID: account.ID, Provider: Domeneshop, Label: account.Label, Enabled: true, Revision: account.Revision, Credential: newCredential}
	if _, err := service.SaveAccount(ctx, rotation); !errors.Is(err, ErrUnavailable) {
		t.Fatal("invalid credentials replaced working credentials", err)
	}
	if err := service.ReconcileScope(ctx, changes[1].Scope); err != nil {
		t.Fatal("previous credential was lost", err)
	}
	fixture = newCredential
	if _, err := service.SaveAccount(ctx, rotation); err != nil {
		t.Fatal("rotation failed", err)
	}
	changes[1].Records[0].Data.Port = 25588
	save(&changes[1])
	if err := service.ReconcileScope(ctx, changes[1].Scope); err != nil || writes != 3 {
		t.Fatal("owned record was not updated", err)
	}
	gatewayFailure = true
	if err := service.ReconcileScope(ctx, changes[1].Scope); !errors.Is(err, ErrUnavailable) || writes != 3 {
		t.Fatal("provider outage altered DNS", err)
	}
	gatewayFailure = false
	changes[1].Records = []Record{}
	save(&changes[1])
	if err := service.ReconcileScope(ctx, changes[1].Scope); err != nil || writes != 4 || len(records[zoneA]) != 2 || len(records[zoneB]) != 0 {
		t.Fatal("cleanup affected unrelated records", err)
	}
	if !strings.Contains(strings.Join(requests, "\n"), "GET /v0/domains/60630/dns/12") {
		t.Fatal("mutation skipped the fingerprint preflight")
	}
}

func TestAcknowledgedDNSWriteWaitsForProviderReadback(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "dns.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	p := &delayedProvider{}
	newService := func() *Service {
		return New(db, vault, map[string]ProviderFactory{Domeneshop: func(context.Context, Credential) (Provider, error) { return p, nil }})
	}
	service := newService()
	change := Change{Document: Document{Provider: Domeneshop, ZoneID: "1234", ZoneName: "fixture.test", Enabled: true,
		Records: []Record{{Name: "play.fixture.test", Type: "A", TTL: 300, Content: "192.0.2.55"}}}, Credential: Credential{Token: "fixture-token", Secret: "fixture-secret"}}
	preview, err := service.Change(ctx, change, true)
	if err != nil {
		t.Fatal(err)
	}
	change.Preview = preview.Token
	if err := service.Save(ctx, change); err != nil {
		t.Fatal(err)
	}
	if err := service.Reconcile(ctx); !errors.Is(err, ErrVerification) || p.writes != 1 {
		t.Fatal("an acknowledged but unreadable write was reported as verified", err)
	}
	service = newService()
	if err := service.Reconcile(ctx); !errors.Is(err, ErrVerification) || p.writes != 1 {
		t.Fatal("verification retried a write across a restart", err)
	}
	p.available = true
	if err := service.Reconcile(ctx); err != nil || p.writes != 1 {
		t.Fatal("readback did not confirm the existing record", err)
	}
	snapshot, err := service.Snapshot(ctx)
	if err != nil || snapshot.State != "matched" {
		t.Fatal("verification state did not update", err)
	}
}

type delayedProvider struct {
	readOnly
	record    Record
	writes    int
	available bool
}

func (*delayedProvider) Zones(context.Context) ([]Zone, error) {
	return []Zone{{ID: "1234", Name: "fixture.test"}}, nil
}
func (p *delayedProvider) Records(context.Context, Zone) ([]Record, error) {
	if !p.available {
		return []Record{}, nil
	}
	return []Record{p.record}, nil
}
func (p *delayedProvider) Create(_ context.Context, _ Zone, r Record) (Record, error) {
	r.ID = "777"
	p.record = r
	p.writes++
	return r, nil
}
