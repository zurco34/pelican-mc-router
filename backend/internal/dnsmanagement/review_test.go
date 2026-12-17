package dnsmanagement

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

func reviewService(t *testing.T, providers map[string]ProviderFactory) *Service {
	t.Helper()
	db, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "dns.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	vault, err := credentials.New([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	if err != nil {
		t.Fatal(err)
	}
	return New(db, vault, providers)
}

func saveReviewed(t *testing.T, s *Service, change *Change) {
	t.Helper()
	preview, err := s.Change(t.Context(), *change, true)
	if err != nil || preview.Conflict {
		t.Fatalf("preview: %v, conflict=%t", err, preview.Conflict)
	}
	change.Preview = preview.Token
	if err := s.Save(t.Context(), *change); err != nil {
		t.Fatal(err)
	}
	change.Revision++
}

func TestInterruptedReconciliationResumesUnsubmittedRecordsAfterRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &reviewProvider{zone: Zone{ID: "1234", Name: "fixture.test"}, visible: map[string]Record{}, hidden: map[string]Record{}, afterCreate: cancel}
	providers := map[string]ProviderFactory{Domeneshop: func(context.Context, Credential) (Provider, error) { return p, nil }}
	s := reviewService(t, providers)
	routes := []PublicRoute{{Hostname: "first.fixture.test", ServerID: "first"}, {Hostname: "never-sent.fixture.test", ServerID: "second"}}
	source := func(context.Context) ([]PublicRoute, error) { return routes, nil }
	s.WithAutomation(source, nil)
	change := Change{Document: Document{Provider: Domeneshop, Enabled: true, ZoneName: p.zone.Name, ZoneID: p.zone.ID, Records: []Record{},
		Automation: &Automation{Mode: "static", IPv4: "192.0.2.55", TTL: 300, Port: 25565}},
		Credential: Credential{Token: "fixture-token", Secret: "fixture-secret"}}
	saveReviewed(t, s, &change)
	if err := s.Reconcile(ctx); !errors.Is(err, ErrVerification) {
		t.Fatalf("interruption: %v", err)
	}
	if len(p.writes) != 1 || p.writes[0] != "first.fixture.test" {
		t.Fatal("interrupted batch submitted unexpected writes")
	}
	p.afterCreate = nil
	routes = []PublicRoute{{Hostname: "other.fixture.test", ServerID: "other"}, {Hostname: "never-sent.fixture.test", ServerID: "second"}}
	s = New(s.db, s.vault, providers).WithAutomation(source, nil)
	if err := s.Reconcile(t.Context()); !errors.Is(err, ErrVerification) {
		t.Fatalf("expected pending readback, got %v", err)
	}
	if !slices.Equal(p.writes, []string{"first.fixture.test", "never-sent.fixture.test", "other.fixture.test"}) {
		t.Fatal("pending write blocked other records or was replayed", p.writes)
	}
	p.expose()
	if err := s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, exists := p.visible["first.fixture.test"]; exists {
		t.Fatal("previously authorized record was not removed after verified readback")
	}
	if len(p.visible) != 2 {
		t.Fatal("cleanup affected an unrelated record")
	}
	history, err := s.Activity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range history {
		if event.Hostname == "first.fixture.test" && event.Outcome == "delete_verified" {
			found = event.Provider == Domeneshop && event.Type == "A" && strings.Contains(string(event.Before), "192.0.2.55") && len(event.After) == 0
		}
	}
	if !found {
		t.Fatal("record-level delete audit missing")
	}
}

func TestUncertainOperationRecoveryClearsOnlyAfterAbsence(t *testing.T) {
	p := &reviewProvider{zone: Zone{ID: "1234", Name: "fixture.test"}, visible: map[string]Record{}, lost: true}
	s := reviewService(t, map[string]ProviderFactory{Domeneshop: func(context.Context, Credential) (Provider, error) { return p, nil }})
	record := Record{Name: "play.fixture.test", Type: "A", Content: "192.0.2.55", TTL: 300}
	change := Change{Document: Document{Provider: Domeneshop, Enabled: true, ZoneName: p.zone.Name, ZoneID: p.zone.ID, Records: []Record{record}},
		Credential: Credential{Token: "fixture-token", Secret: "fixture-secret"}}
	saveReviewed(t, s, &change)
	if err := s.Reconcile(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if err := s.ClearOperation(t.Context(), "default", record.Name, "A", change.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("desired record could clear its unresolved operation", err)
	}
	change.Credential = Credential{}
	change.Records = []Record{}
	saveReviewed(t, s, &change)
	if err := s.ClearOperation(t.Context(), "default", record.Name, "A", change.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("existing foreign record could clear its unresolved operation", err)
	}
	delete(p.visible, record.Name)
	if err := s.ClearOperation(t.Context(), "default", record.Name, "A", change.Revision); err != nil {
		t.Fatal(err)
	}
	if len(p.writes) != 1 {
		t.Fatal("recovery made DNS changes")
	}
	history, err := s.Activity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(history)
	if !strings.Contains(string(raw), "create_cleared") || strings.Contains(string(raw), "fixture-secret") {
		t.Fatal("recovery audit missing or contained credentials")
	}
}

func TestSlowDNSAccountDoesNotBlockAnUnrelatedAccount(t *testing.T) {
	slow := &reviewProvider{zone: Zone{ID: "1234", Name: "slow.test"}, visible: map[string]Record{}}
	fast := &reviewProvider{zone: Zone{ID: "1235", Name: "fast.test"}, visible: map[string]Record{}}
	s := reviewService(t, map[string]ProviderFactory{Domeneshop: func(_ context.Context, c Credential) (Provider, error) {
		if c.Token == "slow-fixture" {
			return slow, nil
		}
		return fast, nil
	}})
	create := func(p *reviewProvider, name, scope string) Change {
		account, err := s.SaveAccount(t.Context(), AccountChange{Provider: Domeneshop, Label: name, Enabled: true, Credential: Credential{Token: name + "-fixture", Secret: "fixture-secret"}})
		if err != nil {
			t.Fatal(err)
		}
		change := Change{Document: Document{Provider: Domeneshop, Account: account.ID, Scope: scope, Enabled: true, ZoneID: p.zone.ID,
			ZoneName: p.zone.Name, Records: []Record{{Name: "play." + p.zone.Name, Type: "A", Content: "192.0.2.55", TTL: 300}}}}
		saveReviewed(t, s, &change)
		return change
	}
	slowScope := create(slow, "slow", "bf832075-f932-4dbf-a35d-b8e617cbbc49")
	fastScope := create(fast, "fast", "8d17c235-d142-48f4-8b01-04ba29651541")
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	defer func() { close(release); <-done }()
	slow.beforeRead = sync.OnceFunc(func() { close(started); <-release })
	go func() { defer close(done); _ = s.ReconcileScope(t.Context(), slowScope.Scope) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("slow account did not start")
	}
	bounded, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.ReconcileScope(bounded, fastScope.Scope); err != nil {
		t.Fatal("fast account could not reconcile", err)
	}
	if _, err := s.Test(bounded, TestRequest{Account: fastScope.Account}); err != nil {
		t.Fatal("healthy dashboard request blocked", err)
	}
	waiting, stop := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer stop()
	if _, err := s.Test(waiting, TestRequest{Account: slowScope.Account}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("same-account operations did not serialize", err)
	}
}

func TestCredentialPreviewRequiresZoneAndKeyring(t *testing.T) {
	s := New(nil, nil, nil)
	change := Change{Document: Document{Records: []Record{}}, Credential: Credential{Token: "fixture-token"}}
	for _, preview := range []bool{true, false} {
		if _, err := s.Change(t.Context(), change, preview); !errors.Is(err, ErrInvalid) {
			t.Fatal("missing zone was not rejected", err)
		}
		ready := change
		ready.ZoneID, ready.ZoneName = strings.Repeat("a", 32), "fixture.test"
		if _, err := s.Change(t.Context(), ready, preview); !errors.Is(err, ErrUnavailable) {
			t.Fatal("missing keyring was not rejected", err)
		}
	}
}

func TestProviderTTLAndBoundedRecordLimit(t *testing.T) {
	for _, cap := range (&Service{}).Capabilities() {
		if !validTTL(cap.Provider, cap.TTL.Default) {
			t.Fatalf("invalid default for %s", cap.Provider)
		}
	}
	for _, name := range []string{GoDaddy, Porkbun} {
		if validTTL(name, 300) || !validTTL(name, 600) {
			t.Fatalf("incorrect minimum for %s", name)
		}
	}
	if validTTL(Domeneshop, 301) || !validTTL(Cloudflare, 1) {
		t.Fatal("provider TTL step or automatic value was lost")
	}
	doc := Document{Provider: Domeneshop, ZoneName: "fixture.test", ZoneID: "1000", RecordLimit: 1, Records: []Record{
		{Name: "first.fixture.test", Type: "A", Content: "192.0.2.10", TTL: 300},
		{Name: "second.fixture.test", Type: "A", Content: "192.0.2.20", TTL: 300},
	}}
	if err := validDocument(&doc); !errors.Is(err, ErrInvalid) {
		t.Fatal("zone limit not enforced", err)
	}
	doc.RecordLimit = 70
	if err := validDocument(&doc); err != nil {
		t.Fatal(err)
	}
	doc.RecordLimit = 257
	if err := validDocument(&doc); !errors.Is(err, ErrInvalid) {
		t.Fatal("absolute cap not enforced", err)
	}
}

type reviewProvider struct {
	readOnly
	zone        Zone
	visible     map[string]Record
	hidden      map[string]Record
	writes      []string
	afterCreate func()
	beforeRead  func()
	lost        bool
}

func (p *reviewProvider) Zones(context.Context) ([]Zone, error) { return []Zone{p.zone}, nil }

func (p *reviewProvider) Records(ctx context.Context, _ Zone) ([]Record, error) {
	if p.beforeRead != nil {
		p.beforeRead()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var records []Record
	for _, record := range p.visible {
		records = append(records, record)
	}
	return records, nil
}

func (p *reviewProvider) Create(_ context.Context, _ Zone, record Record) (Record, error) {
	p.writes = append(p.writes, record.Name)
	record.ID = strconv.Itoa(1000 + len(p.writes))
	if p.hidden != nil {
		p.hidden[record.Name] = record
	} else {
		p.visible[record.Name] = record
	}
	if p.afterCreate != nil {
		p.afterCreate()
	}
	if p.lost {
		return Record{}, ErrUnavailable
	}
	return record, nil
}

func (p *reviewProvider) Delete(_ context.Context, _ Zone, record Record) error {
	delete(p.visible, record.Name)
	return nil
}

func (p *reviewProvider) expose() {
	for hostname, record := range p.hidden {
		p.visible[hostname] = record
	}
	p.hidden = nil
}

type resolverFixture struct{}

func (resolverFixture) LookupNetIP(_ context.Context, _ string, name string) ([]netip.Addr, error) {
	if name == "missing.fixture.test." {
		return nil, &net.DNSError{IsNotFound: true}
	}
	if name != "address.fixture.test." {
		return nil, errors.New("unexpected lookup")
	}
	return []netip.Addr{netip.MustParseAddr("192.0.2.55")}, nil
}
func (resolverFixture) LookupCNAME(context.Context, string) (string, error) {
	return "alias.fixture.test.", nil
}
func (resolverFixture) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	return "", []*net.SRV{{Target: "address.fixture.test.", Port: 25565}}, nil
}
func TestResolutionIsSeparateFromProviderReadback(t *testing.T) {
	results := resolveRecords(t.Context(), resolverFixture{}, []Record{
		{Name: "address.fixture.test", Type: "A", Content: "192.0.2.55"},
		{Name: "missing.fixture.test", Type: "AAAA", Content: "2001:db8::1"},
		{Name: "alias.fixture.test", Type: "CNAME", Content: "other.fixture.test"},
		{Name: "_minecraft._tcp.play.fixture.test", Type: "SRV", Data: &SRV{Target: "address.fixture.test", Port: 25565}},
	})
	for i, want := range []string{"observed", "missing", "different", "observed"} {
		if results[i].State != want {
			t.Fatalf("%s: got %s, want %s", results[i].Name, results[i].State, want)
		}
	}
}

func (p *reviewProvider) Update(_ context.Context, _ Zone, _ Record, record Record) error {
	if p.lost {
		return ErrUnavailable
	}
	p.visible[record.Name] = record
	return nil
}

func TestRecoveryPreservesPreviouslyConfirmedRecordInPausedZone(t *testing.T) {
	p := &reviewProvider{zone: Zone{ID: "1234", Name: "fixture.test"}, visible: map[string]Record{}}
	s := reviewService(t, map[string]ProviderFactory{Domeneshop: func(context.Context, Credential) (Provider, error) { return p, nil }})
	record := Record{Name: "play.fixture.test", Type: "A", Content: "192.0.2.55", TTL: 300}
	change := Change{Document: Document{Provider: Domeneshop, Enabled: true, ZoneName: p.zone.Name, ZoneID: p.zone.ID, Records: []Record{record}},
		Credential: Credential{Token: "fixture-token", Secret: "fixture-secret"}}
	saveReviewed(t, s, &change)
	if err := s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	change.Credential = Credential{}
	change.Records = []Record{{Name: record.Name, Type: "A", Content: "192.0.2.88", TTL: 300}}
	saveReviewed(t, s, &change)
	p.lost = true
	if err := s.Reconcile(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatal("expected unknown update response", err)
	}
	if err := s.ClearOperation(t.Context(), "default", record.Name, "A", change.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("active zone could clear an unchanged update", err)
	}
	change.Enabled = false
	saveReviewed(t, s, &change)
	if err := s.ClearOperation(t.Context(), "default", record.Name, "A", change.Revision); err != nil {
		t.Fatal(err)
	}
	owned, err := s.ownership(t.Context(), Document{Scope: "default"})
	if err != nil || owned[key(record)].id != "1001" || p.visible[record.Name].Content != record.Content {
		t.Fatal("recovery changed owned provider state", err)
	}
}

func TestSlowAccountDoesNotDelayFollowingDNSWorkerCycles(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	ticks := make(chan time.Time)
	healthy, slow, done := make(chan struct{}, 4), make(chan struct{}, 2), make(chan struct{})
	go func() {
		defer close(done)
		scheduleDNS(ctx, ticks, func(context.Context) []Snapshot {
			return []Snapshot{
				{Document: Document{Scope: "slow", Account: "slow", Enabled: true}},
				{Document: Document{Scope: "fast", Account: "fast", Enabled: true}},
			}
		}, func(ctx context.Context, id string) {
			if id == "slow" {
				slow <- struct{}{}
				<-ctx.Done()
				return
			}
			healthy <- struct{}{}
		})
	}()
	defer func() { cancel(); <-done }()
	ticks <- time.Now()
	select {
	case <-slow:
	case <-time.After(time.Second):
		t.Fatal("slow account never started")
	}
	select {
	case <-healthy:
	case <-time.After(time.Second):
		t.Fatal("healthy account never ran")
	}
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	retry := time.NewTicker(10 * time.Millisecond)
	defer retry.Stop()
	for {
		select {
		case <-healthy:
			select {
			case <-slow:
				t.Fatal("overlapping slow account pass started")
			default:
				return
			}
		case <-retry.C:
			select {
			case ticks <- time.Now():
			default:
			}
		case <-timeout.C:
			t.Fatal("slow account blocked the next healthy pass")
		}
	}
}
