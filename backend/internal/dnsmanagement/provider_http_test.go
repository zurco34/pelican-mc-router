package dnsmanagement

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func providerFixture(t *testing.T, endpoint string, responses map[string]string, auth func(*http.Request) bool) func(context.Context, string) (http.RoundTripper, error) {
	t.Helper()
	return func(_ context.Context, checked string) (http.RoundTripper, error) {
		if checked != endpoint {
			t.Fatal("provider endpoint mismatch")
		}
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			if !auth(r) {
				t.Fatal("incorrect provider authentication")
			}
			response, ok := responses[r.Method+" "+r.URL.Path]
			if !ok {
				t.Errorf("unexpected fixture request %s %s", r.Method, r.URL.Path)
				return nil, ErrUnavailable
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response)), Header: http.Header{}}, nil
		}), nil
	}
}

func TestProvidersReadOfficialRecordShapes(t *testing.T) {
	bearerFixture := func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer synthetic" }
	tests := []struct {
		name, endpoint string
		zone           Zone
		responses      map[string]string
		auth           func(*http.Request) bool
	}{
		// Named, recordset and record-ID providers all return the same model.
		{"porkbun", porkbunEndpoint, Zone{"example.test", "example.test"}, map[string]string{
			"POST /api/json/v3/domain/listAll":            `{"status":"SUCCESS","domains":[{"domain":"example.test"}]}`,
			"POST /api/json/v3/dns/retrieve/example.test": `{"status":"SUCCESS","records":[{"id":"1","name":"_minecraft._tcp.play.example.test","type":"SRV","content":"2 25577 edge.example.test","prio":"5","ttl":"600"}]}`,
		}, func(r *http.Request) bool {
			return r.Header.Get("X-API-Key") == "synthetic" && r.Header.Get("X-Secret-API-Key") == "fixture-secret"
		}},
		{"godaddy", goDaddyEndpoint, Zone{"example.test", "example.test"}, map[string]string{
			"GET /v3/domains/domain-names":                   `{"items":[{"domain":"example.test"}]}`,
			"GET /v3/domains/zones/example.test/dns-records": `{"items":[{"recordId":"opaque_id","name":"play","type":"SRV","service":"_minecraft","protocol":"_tcp","data":"edge.example.test","priority":5,"weight":2,"port":25577,"ttl":600}]}`,
		}, bearerFixture},
		{"digitalocean", digitalOceanEndpoint, Zone{"example.test", "example.test"}, map[string]string{
			"GET /v2/domains":                      `{"domains":[{"name":"example.test"}]}`,
			"GET /v2/domains/example.test/records": `{"domain_records":[{"id":1,"name":"_minecraft._tcp.play","type":"SRV","data":"edge.example.test.","priority":5,"weight":2,"port":25577,"ttl":600}]}`,
		}, bearerFixture},
		{"namecheap", namecheapEndpoint, Zone{"example.test", "example.test"}, map[string]string{
			"GET /xml.response": `<ApiResponse Status="OK"><CommandResponse><DomainGetListResult><Domain Name="example.test" IsOurDNS="true" IsExpired="false"/></DomainGetListResult><Paging><TotalItems>1</TotalItems><CurrentPage>1</CurrentPage><PageSize>100</PageSize></Paging><DomainDNSGetHostsResult Domain="example.test" IsUsingOurDNS="true"><host HostId="1" Name="_minecraft._tcp.play" Type="SRV" Address="5 2 25577 edge.example.test." TTL="600"/></DomainDNSGetHostsResult></CommandResponse></ApiResponse>`,
		}, func(r *http.Request) bool {
			return r.URL.Query().Get("ApiKey") == "synthetic" && r.URL.Query().Get("ClientIp") == "192.0.2.44"
		}},
		{"desec", deSECEndpoint, Zone{"example.test", "example.test"}, map[string]string{
			"GET /api/v1/domains/":                     `[{"name":"example.test"}]`,
			"GET /api/v1/domains/example.test/rrsets/": `[{"name":"_minecraft._tcp.play.example.test.","type":"SRV","records":["5 2 25577 edge.example.test."],"ttl":600}]`,
		}, func(r *http.Request) bool { return r.Header.Get("Authorization") == "Token synthetic" }},
		{"hetzner", hetznerEndpoint, Zone{"101", "example.test"}, map[string]string{
			"GET /v1/zones":            `{"zones":[{"name":"example.test","id":101}]}`,
			"GET /v1/zones/101":        `{"zone":{"name":"example.test","id":101,"ttl":600}}`,
			"GET /v1/zones/101/rrsets": `{"rrsets":[{"name":"_minecraft._tcp.play","type":"SRV","records":[{"value":"5 2 25577 edge.example.test."}],"ttl":null}]}`,
		}, bearerFixture},
		{"ovhcloud", ovhEndpoint, Zone{"example.test", "example.test"}, map[string]string{
			"GET /1.0/auth/time":                        `1800000000`,
			"GET /v1/domain/zone":                       `["example.test"]`,
			"GET /v1/domain/zone/example.test/record":   `[1]`,
			"GET /v1/domain/zone/example.test/record/1": `{"id":1,"zone":"example.test","subDomain":"_minecraft._tcp.play","fieldType":"SRV","target":"5 2 25577 edge.example.test.","ttl":600}`,
		}, func(r *http.Request) bool {
			return r.URL.Path == "/1.0/auth/time" || r.Header.Get("X-Ovh-Application") == "synthetic" && r.Header.Get("X-Ovh-Consumer") == "fixture-user" && strings.HasPrefix(r.Header.Get("X-Ovh-Signature"), "$1$")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider, err := Factories(providerFixture(t, tc.endpoint, tc.responses, tc.auth))[tc.name](t.Context(), Credential{Token: "synthetic", Secret: "fixture-secret", User: "fixture-user", ClientIP: "192.0.2.44"})
			if err != nil {
				t.Fatal(err)
			}
			zones, err := provider.Zones(t.Context())
			if err != nil || len(zones) != 1 || zones[0] != tc.zone {
				t.Fatal("domain discovery mismatch", zones, err)
			}
			rows, err := provider.Records(t.Context(), zones[0])
			if err != nil || len(rows) != 1 || rows[0].Name != "_minecraft._tcp.play.example.test" || rows[0].TTL != 600 || rows[0].Data == nil ||
				*rows[0].Data != (SRV{Port: 25577, Weight: 2, Priority: 5, Target: "edge.example.test"}) {
				t.Fatal("provider SRV mapping mismatch", rows, err)
			}
			capabilities, _ := capability(tc.name)
			if !capabilities.Writable {
				if _, err := provider.Create(t.Context(), tc.zone, rows[0]); !errors.Is(err, ErrInvalid) {
					t.Fatal("unsupported mutation enabled", err)
				}
			}
		})
	}
}

func TestProviderPaginationCannotRedirectSecrets(t *testing.T) {
	for _, link := range []string{"https://fixture.attacker.test/v2/domains?page=2", "/v2/other?page=2", "//fixture.attacker.test/v2/domains?page=2"} {
		if _, err := nextPage(digitalOceanEndpoint, "/v2/domains?page=1", link); !errors.Is(err, ErrUnavailable) {
			t.Fatal("unsafe pagination accepted")
		}
	}
	if next, err := nextPage(digitalOceanEndpoint, "/v2/domains?page=1", digitalOceanEndpoint+"/v2/domains?page=2"); err != nil || next != "/v2/domains?page=2" {
		t.Fatal("valid provider pagination failed")
	}
	if rate := retryAfter("900000"); rate.wait != 15*time.Minute {
		t.Fatal("provider retry deadline escaped the bound")
	}
}

func TestIDProvidersMutateOnlyReviewedRecord(t *testing.T) {
	for _, name := range []string{Porkbun, GoDaddy, DigitalOcean} {
		t.Run(name, func(t *testing.T) {
			zone := Zone{ID: "example.test", Name: "example.test"}
			id := "45"
			root := "/v2/domains/example.test/records"
			if name == GoDaddy {
				id = "id_45"
				root = "/v3/domains/zones/example.test/dns-records"
			}
			if name == Porkbun {
				root = "/api/json/v3/dns"
			}
			before := Record{ID: id, Name: "play.example.test", TTL: 600, Type: "A", Content: "192.0.2.80"}
			desired := before
			desired.Content = "192.0.2.81"
			current := before.Content
			writes := 0
			policy := func(_ context.Context, _ string) (http.RoundTripper, error) {
				return roundTrip(func(req *http.Request) (*http.Response, error) {
					path := req.URL.Path
					if name == DigitalOcean && path == root && req.Method == http.MethodGet {
						return fixtureResponse(200, `{"domain_records":[{"id":45,"name":"play","ttl":600,"type":"A","data":"`+current+`"}]}`), nil
					}
					if name == GoDaddy && path == root && req.Method == http.MethodGet {
						return fixtureResponse(200, `{"items":[{"recordId":"id_45","name":"play","ttl":600,"type":"A","data":"`+current+`"}]}`), nil
					}
					if name == Porkbun && path == root+"/retrieve/example.test" {
						return fixtureResponse(200, `{"status":"SUCCESS","records":[{"id":"45","name":"play.example.test","ttl":600,"type":"A","content":"`+current+`","prio":"0"}]}`), nil
					}
					writes++
					if name == Porkbun {
						if path != root+"/edit/example.test/"+id && path != root+"/delete/example.test/"+id {
							t.Fatal("Porkbun write exceeded desired record")
						}
						return fixtureResponse(200, `{"status":"SUCCESS"}`), nil
					}
					if path != root+"/"+id {
						t.Fatal("write exceeded the individual record")
					}
					if name == GoDaddy && req.Header.Get("Idempotency-Key") == "" {
						t.Fatal("GoDaddy mutation lacks idempotency header")
					}
					return fixtureResponse(204, ""), nil
				}), nil
			}
			p, err := Factories(policy)[name](t.Context(), Credential{Token: "fixture-token", Secret: "fixture-secret"})
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Update(t.Context(), zone, before, desired); err != nil || writes != 1 {
				t.Fatal("owned update failed", err)
			}
			current = "192.0.2.82"
			if err := p.Delete(t.Context(), zone, before); !errors.Is(err, ErrConflict) || writes != 1 {
				t.Fatal("foreign-edited record was not protected", err)
			}
		})
	}
}
