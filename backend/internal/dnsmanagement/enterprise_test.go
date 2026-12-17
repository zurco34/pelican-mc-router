package dnsmanagement

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func fixtureResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestRoute53ProtectedSetsAndAtomicChange(t *testing.T) {
	mutations := 0
	factory := Route53Factory(func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		if endpoint != route53Endpoint {
			t.Fatal("unexpected Route 53 endpoint")
		}
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			if !strings.Contains(r.Header.Get("Authorization"), "/us-east-1/route53/aws4_request") || r.Header.Get("X-Amz-Security-Token") != "fixture-session" {
				t.Fatal("request did not use scoped AWS SigV4 credentials")
			}
			switch r.Method + " " + r.URL.Path {
			case "GET " + route53Root:
				return fixtureResponse(200, `<ListHostedZonesResponse><HostedZones><HostedZone><Id>/hostedzone/Z123</Id><Name>example.test.</Name></HostedZone><HostedZone><Id>/hostedzone/Z234</Id><Name>private.test.</Name><Config><PrivateZone>true</PrivateZone></Config></HostedZone></HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>`), nil
			case "GET " + route53Root + "/Z123":
				return fixtureResponse(200, `<GetHostedZoneResponse><HostedZone><Id>/hostedzone/Z123</Id><Name>example.test.</Name></HostedZone></GetHostedZoneResponse>`), nil
			case "GET " + route53Root + "/Z123/rrset":
				return fixtureResponse(200, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>play.example.test.</Name><Type>A</Type><TTL>300</TTL><ResourceRecords><ResourceRecord><Value>192.0.2.80</Value></ResourceRecord></ResourceRecords></ResourceRecordSet><ResourceRecordSet><Name>alias.example.test.</Name><Type>A</Type><AliasTarget><DNSName>upstream.test.</DNSName></AliasTarget></ResourceRecordSet></ResourceRecordSets></ListResourceRecordSetsResponse>`), nil
			case "POST " + route53Root + "/Z123/rrset":
				mutations++
				var req struct {
					Changes []awsChange `xml:"ChangeBatch>Changes>Change"`
				}
				if err := xml.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Changes) != 2 ||
					req.Changes[0].Action != "DELETE" || req.Changes[0].Set.Records[0] != "192.0.2.80" ||
					req.Changes[1].Action != "CREATE" || req.Changes[1].Set.Records[0] != "192.0.2.81" {
					t.Fatal("Route 53 update was not an exact, atomic replacement", err)
				}
				return fixtureResponse(200, `<ChangeResourceRecordSetsResponse><ChangeInfo><Id>/change/fixture</Id></ChangeInfo></ChangeResourceRecordSetsResponse>`), nil
			default:
				t.Fatal("unexpected fixture request")
				return nil, ErrUnavailable
			}
		}), nil
	})
	p, err := factory(t.Context(), Credential{Token: "fixture-access", Secret: "fixture-secret", Session: "fixture-session"})
	if err != nil {
		t.Fatal(err)
	}
	zones, err := p.Zones(t.Context())
	if err != nil || len(zones) != 1 {
		t.Fatal("public zone discovery mismatch", err)
	}
	records, err := p.Records(t.Context(), zones[0])
	if err != nil || len(records) != 2 || !records[1].protected {
		t.Fatal("advanced provider record was not protected", err)
	}
	before := records[0]
	desired := before
	desired.Content = "192.0.2.81"
	if err := p.Update(t.Context(), zones[0], before, desired); err != nil || mutations != 1 {
		t.Fatal("conditional batch failed", err)
	}
}

func TestGoogleDNSUsesFixedOAuthAndExactChange(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "fixture-project", "client_email": "fixture@example.test",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})),
		"token_uri":   "https://invalid.example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	factory := GoogleDNSFactory(func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		if endpoint != googleDNSEndpoint && endpoint != googleOAuthEndpoint {
			t.Fatal("credential file redirected provider authentication")
		}
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			if endpoint == googleOAuthEndpoint {
				if r.URL.Path != "/token" || r.ParseForm() != nil || r.FormValue("assertion") == "" {
					t.Fatal("missing signed OAuth assertion")
				}
				return fixtureResponse(200, `{"access_token":"fixture-access","expires_in":3600,"token_type":"Bearer"}`), nil
			}
			if r.Header.Get("Authorization") != "Bearer fixture-access" {
				t.Fatal("OAuth token not applied")
			}
			switch r.Method + " " + r.URL.Path {
			case "GET /dns/v1/projects/fixture-project/managedZones":
				return fixtureResponse(200, `{"managedZones":[{"id":"101","dnsName":"example.test.","visibility":"public"},{"id":"102","dnsName":"private.test.","visibility":"private"}]}`), nil
			case "GET /dns/v1/projects/fixture-project/managedZones/101":
				return fixtureResponse(200, `{"id":"101","dnsName":"example.test.","visibility":"public"}`), nil
			case "GET /dns/v1/projects/fixture-project/managedZones/101/rrsets":
				return fixtureResponse(200, `{"rrsets":[{"name":"play.example.test.","type":"A","ttl":300,"rrdatas":["192.0.2.80"]},{"name":"foreign.example.test.","type":"A","ttl":300,"routingPolicy":{"geo":{}}}]}`), nil
			case "POST /dns/v1/projects/fixture-project/managedZones/101/changes":
				var change struct{ Additions, Deletions []googleSet }
				if err := json.NewDecoder(r.Body).Decode(&change); err != nil || len(change.Additions) != 1 || len(change.Deletions) != 1 ||
					change.Additions[0].Records[0] != "192.0.2.81" || change.Deletions[0].Records[0] != "192.0.2.80" {
					t.Fatal("unsafe Cloud DNS change", err)
				}
				return fixtureResponse(200, `{"id":"1","status":"pending"}`), nil
			default:
				t.Fatal("unexpected Google DNS fixture request")
				return nil, ErrUnavailable
			}
		}), nil
	})
	p, err := factory(t.Context(), Credential{Token: string(credential)})
	if err != nil {
		t.Fatal(err)
	}
	zones, err := p.Zones(t.Context())
	if err != nil || len(zones) != 1 {
		t.Fatal("public zone discovery mismatch", err)
	}
	records, err := p.Records(t.Context(), zones[0])
	if err != nil || len(records) != 2 || !records[1].protected {
		t.Fatal("routing policy was not protected", err)
	}
	before := records[0]
	desired := before
	desired.Content = "192.0.2.81"
	if err := p.Update(t.Context(), zones[0], before, desired); err != nil {
		t.Fatal(err)
	}
}

func TestAzureDNSRejectsStaleETagAndExistingRecord(t *testing.T) {
	const tenant = "11111111-cccc-4444-bbbb-aaaaaaaaaaaa"
	const subscription = "99999999-cccc-4444-bbbb-aaaaaaaaaaaa"
	const app = "88888888-cccc-4444-bbbb-aaaaaaaaaaaa"
	factory := AzureDNSFactory(func(_ context.Context, endpoint string) (http.RoundTripper, error) {
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			if endpoint == azureTokenEndpoint {
				if r.URL.Path != "/"+tenant+"/oauth2/v2.0/token" || r.ParseForm() != nil || r.Form.Get("client_id") != app ||
					r.Form.Get("scope") != "https://management.azure.com//.default" {
					t.Fatal("unexpected Azure token request")
				}
				return fixtureResponse(200, `{"access_token":"fixture-access","token_type":"Bearer"}`), nil
			}
			if endpoint != azureEndpoint || r.Header.Get("Authorization") != "Bearer fixture-access" {
				t.Fatal("unexpected Azure API authorization")
			}
			switch {
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/dnsZones"):
				return fixtureResponse(200, `{"value":[{"name":"example.test","properties":{"zoneType":"Public"}}]}`), nil
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/recordsets"):
				return fixtureResponse(200, `{"value":[{"name":"play","type":"Microsoft.Network/dnsZones/A","etag":"fixture-etag","properties":{"TTL":300,"ARecords":[{"ipv4Address":"192.0.2.80"}],"metadata":{"pelican-mc-router":"fixture-marker"}}}]}`), nil
			case r.Method == "PUT" && r.Header.Get("If-None-Match") == "*":
				return fixtureResponse(412, ""), nil
			case r.Method == "PUT" && r.Header.Get("If-Match") == "fixture-etag":
				return fixtureResponse(412, ""), nil
			default:
				t.Fatal("Azure write was not conditional")
				return nil, ErrUnavailable
			}
		}), nil
	})
	p, err := factory(t.Context(), Credential{Token: app, Secret: "fixture-secret", User: tenant + "/" + subscription + "/fixture-group"})
	if err != nil {
		t.Fatal(err)
	}
	zones, err := p.Zones(t.Context())
	if err != nil || len(zones) != 1 {
		t.Fatal("public zone discovery mismatch", err)
	}
	rows, err := p.Records(t.Context(), zones[0])
	if err != nil || len(rows) != 1 || rows[0].Comment != "fixture-marker" {
		t.Fatal("Azure record metadata missing", err)
	}
	if _, err := p.Create(t.Context(), zones[0], rows[0]); !errors.Is(err, ErrConflict) {
		t.Fatal("create could overwrite", err)
	}
	if err := p.Update(t.Context(), zones[0], rows[0], rows[0]); !errors.Is(err, ErrConflict) {
		t.Fatal("stale ETag accepted", err)
	}
}
