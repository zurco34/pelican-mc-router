package dnsmanagement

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

	"github.com/zurco34/pelican-mc-router/internal/credentials"
	"github.com/zurco34/pelican-mc-router/internal/storage/sqlite"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCloudflareOwnershipPreviewDriftAndCleanup(t *testing.T) {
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
	zone := strings.Repeat("a", 32)
	foreignID := strings.Repeat("b", 32)
	ownedID := strings.Repeat("c", 32)
	testKey := "fixture-provider-key"
	writes := 0
	records := []Record{{ID: foreignID, Name: "foreign.example.test", Type: "A", Content: "192.0.2.9", TTL: 300}}
	uncertain := false
	provider := CloudflareFactory(func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		if endpoint != cloudflareEndpoint {
			t.Fatal("provider endpoint changed")
		}
		return roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Authorization") != "Bearer "+testKey {
				t.Fatal("provider key missing")
			}
			var result any
			switch {
			case req.Method == "GET" && req.URL.Path == "/client/v4/zones":
				result = []Zone{{ID: zone, Name: "example.test"}}
			case req.Method == "GET" && strings.HasSuffix(req.URL.Path, "/dns_records"):
				result = records
			case req.Method == "POST":
				writes++
				var r Record
				if err := json.NewDecoder(req.Body).Decode(&r); err != nil {
					t.Fatal(err)
				}
				r.ID = ownedID
				records = append(records, r)
				if uncertain {
					uncertain = false
					return nil, errors.New("synthetic lost reply")
				}
				result = r
			case req.Method == "PATCH":
				writes++
				if !strings.HasSuffix(req.URL.Path, ownedID) {
					t.Fatal("foreign update attempted")
				}
				var r Record
				if err := json.NewDecoder(req.Body).Decode(&r); err != nil {
					t.Fatal(err)
				}
				r.ID = ownedID
				records[1] = r
				result = r
			case req.Method == "DELETE":
				writes++
				if !strings.HasSuffix(req.URL.Path, ownedID) {
					t.Fatal("foreign cleanup attempted")
				}
				records = records[:1]
				result = map[string]string{"id": ownedID}
			default:
				t.Fatal("unexpected DNS provider request")
			}
			count := 1
			if value, ok := result.([]Record); ok {
				count = len(value)
			}
			data, _ := json.Marshal(map[string]any{"success": true, "result": result, "result_info": map[string]int{"page": 1, "count": count, "total_pages": 1, "total_count": count}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data))), Header: http.Header{}}, nil
		}), nil
	})
	service := New(db, vault, map[string]ProviderFactory{Cloudflare: provider})
	if err := service.Reconcile(ctx); err != nil || writes != 0 {
		t.Fatal("disabled DNS wrote to provider", err)
	}
	change := Change{Document: Document{Enabled: true, ZoneName: "example.test", ZoneID: zone, Records: []Record{{Name: "foreign.example.test", Type: "A", Content: "192.0.2.20", TTL: 300}}}, Credential: Credential{Token: testKey}}
	output, err := service.Change(ctx, change, true)
	if err != nil || !output.Conflict || writes != 0 {
		t.Fatal("preview did not detect foreign record", err)
	}
	change.Preview = output.Token
	if err := service.Save(ctx, change); !errors.Is(err, ErrConflict) {
		t.Fatal("foreign record could be adopted", err)
	}
	change.Records[0].Name = "play.example.test"
	output, err = service.Change(ctx, change, true)
	if err != nil || output.Conflict || writes != 0 {
		t.Fatal("new record preview failed", err)
	}
	change.Preview = output.Token
	if err := service.Save(ctx, change); err != nil || writes != 0 {
		t.Fatal("saving state changed DNS prematurely", err)
	}
	uncertain = true
	if err := service.Reconcile(ctx); err == nil || writes != 1 {
		t.Fatal("lost response should report unknown outcome", err)
	}
	if err := service.Reconcile(ctx); err != nil || writes != 1 {
		t.Fatal("lost response created another record", err)
	}
	records[1].Content = "192.0.2.23"
	if err := service.Reconcile(ctx); err != nil || writes != 2 || records[1].Content != "192.0.2.20" {
		t.Fatal("owned drift not restored", err)
	}
	snap, err := service.Snapshot(ctx)
	raw, _ := json.Marshal(snap)
	if err != nil || strings.Contains(string(raw), testKey) {
		t.Fatal("provider key exposed", err)
	}
	change.Revision = snap.Revision
	change.Records = []Record{}
	change.Token = ""
	output, err = service.Change(ctx, change, true)
	if err != nil || len(output.Operations) != 1 || output.Operations[0].Action != "delete" {
		t.Fatal("owned cleanup not previewed", err)
	}
	change.Preview = output.Token
	if err := service.Save(ctx, change); err != nil {
		t.Fatal(err)
	}
	if err := service.Reconcile(ctx); err != nil || len(records) != 1 || records[0].ID != foreignID {
		t.Fatal("cleanup affected foreign records", err)
	}
}

func TestSupportedRecordValidation(t *testing.T) {
	doc := Document{Enabled: true, ZoneName: "example.test", ZoneID: strings.Repeat("a", 32)}
	for _, record := range []Record{
		{Name: "play.example.test", TTL: 300, Type: "AAAA", Content: "2001:db8::1"},
		{Name: "play.example.test", TTL: 300, Type: "CNAME", Content: "proxy.example.test"},
		{Name: "_minecraft._tcp.play.example.test", TTL: 300, Type: "SRV", Data: &SRV{Port: 25565, Target: "proxy.example.test"}},
	} {
		doc.Records = []Record{record}
		if err := validDocument(&doc); err != nil {
			t.Fatalf("valid %s rejected: %v", record.Type, err)
		}
	}
	for _, record := range []Record{
		{Name: "foreign.test", TTL: 300, Type: "A", Content: "192.0.2.1"},
		{Name: "example.test", TTL: 300, Type: "A", Content: "127.0.0.1"},
		{Name: "_minecraft._tcp.example.test", TTL: 300, Type: "SRV", Data: &SRV{Port: 0, Target: "proxy.example.test"}},
	} {
		doc.Records = []Record{record}
		if err := validDocument(&doc); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid record accepted")
		}
	}
}
