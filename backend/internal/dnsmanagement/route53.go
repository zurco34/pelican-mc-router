package dnsmanagement

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const route53Endpoint = "https://route53.amazonaws.com"
const route53Root = "/2013-04-01/hostedzone"

type route53 struct{ api remoteAPI }

func Route53Factory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, c Credential) (Provider, error) {
		api, err := pinnedAPI(ctx, policy, route53Endpoint)
		if err != nil {
			return nil, err
		}
		api.authorize = func(r *http.Request, body []byte) { signRoute53(r, body, c, time.Now().UTC()) }
		return route53{api}, nil
	}
}

func sum256(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func signRoute53(req *http.Request, body []byte, credential Credential, now time.Time) {
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	digest := sum256(body)
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", digest)
	keys := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	headers := "host:" + req.URL.Host + "\nx-amz-content-sha256:" + digest + "\nx-amz-date:" + stamp + "\n"
	if credential.Session != "" {
		req.Header.Set("X-Amz-Security-Token", credential.Session)
		keys = append(keys, "x-amz-security-token")
		headers += "x-amz-security-token:" + credential.Session + "\n"
	}
	// SigV4 sorts the encoded pairs and represents spaces as %20.
	params := req.URL.Query()
	for _, values := range params {
		sort.Strings(values)
	}
	query := strings.ReplaceAll(params.Encode(), "+", "%20")
	signed := strings.Join(keys, ";")
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), query, headers, signed, digest}, "\n")
	scope := day + "/us-east-1/route53/aws4_request"
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", stamp, scope, sum256([]byte(canonical))}, "\n")
	key := []byte("AWS4" + credential.Secret)
	for _, value := range []string{day, "us-east-1", "route53", "aws4_request", toSign} {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(value))
		clear(key)
		key = h.Sum(nil)
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+credential.Token+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(key))
	clear(key)
}

func remoteXML(ctx context.Context, api remoteAPI, method, path string, request, response any) error {
	var body []byte
	headers := http.Header{}
	if request != nil {
		var err error
		body, err = xml.Marshal(request)
		if err != nil {
			return ErrInvalid
		}
		headers.Set("Content-Type", "application/xml")
	}
	raw, _, err := api.send(ctx, method, path, headers, body)
	if err != nil {
		return err
	}
	if response != nil && xml.Unmarshal(raw, response) != nil {
		return ErrUnavailable
	}
	return nil
}

type awsZone struct {
	ID      string `xml:"Id"`
	Name    string `xml:"Name"`
	Private bool   `xml:"Config>PrivateZone"`
}

func (a route53) Zones(ctx context.Context) ([]Zone, error) {
	zones := []Zone{}
	query := url.Values{"maxitems": {"100"}}
	for page := 0; page < 20; page++ {
		var result struct {
			XMLName   xml.Name  `xml:"ListHostedZonesResponse"`
			Items     []awsZone `xml:"HostedZones>HostedZone"`
			Truncated bool      `xml:"IsTruncated"`
			Marker    string    `xml:"NextMarker"`
		}
		if err := remoteXML(ctx, a.api, http.MethodGet, route53Root+"?"+query.Encode(), nil, &result); err != nil {
			return nil, err
		}
		if len(zones)+len(result.Items) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, entry := range result.Items {
			id := strings.TrimPrefix(entry.ID, "/hostedzone/")
			if !validID(Route53, id) {
				return nil, ErrUnavailable
			}
			if !entry.Private {
				zones = append(zones, Zone{ID: id, Name: normalized(entry.Name)})
			}
		}
		if !result.Truncated {
			return zones, nil
		}
		if result.Marker == "" || query.Get("marker") == result.Marker {
			return nil, ErrUnavailable
		}
		query.Set("marker", result.Marker)
	}
	return nil, ErrUnavailable
}

type awsSet struct {
	Name       string   `xml:"Name"`
	Type       string   `xml:"Type"`
	Identifier string   `xml:"SetIdentifier,omitempty"`
	TTL        int      `xml:"TTL"`
	Records    []string `xml:"ResourceRecords>ResourceRecord>Value"`
	Alias      *struct {
		Name string `xml:"DNSName"`
	} `xml:"AliasTarget,omitempty"`
	HealthCheck   string `xml:"HealthCheckId,omitempty"`
	TrafficPolicy string `xml:"TrafficPolicyInstanceId,omitempty"`
}

func recordSetID(name, kind string) string { return sum256([]byte(normalized(name) + "|" + kind)) }

func (a route53) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if !validID(Route53, zone.ID) {
		return nil, ErrInvalid
	}
	path := route53Root + "/" + zone.ID
	var identity struct {
		Zone awsZone `xml:"HostedZone"`
	}
	if err := remoteXML(ctx, a.api, http.MethodGet, path, nil, &identity); err != nil {
		return nil, err
	}
	if strings.TrimPrefix(identity.Zone.ID, "/hostedzone/") != zone.ID || normalized(identity.Zone.Name) != zone.Name || identity.Zone.Private {
		return nil, ErrConflict
	}
	records := []Record{}
	query := url.Values{"maxitems": {"100"}}
	for page := 0; page < 20; page++ {
		var result struct {
			XMLName   xml.Name `xml:"ListResourceRecordSetsResponse"`
			Sets      []awsSet `xml:"ResourceRecordSets>ResourceRecordSet"`
			Truncated bool     `xml:"IsTruncated"`
			Name      string   `xml:"NextRecordName"`
			Type      string   `xml:"NextRecordType"`
			ID        string   `xml:"NextRecordIdentifier"`
		}
		if err := remoteXML(ctx, a.api, http.MethodGet, path+"/rrset?"+query.Encode(), nil, &result); err != nil {
			return nil, err
		}
		if len(records)+len(result.Sets) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, entry := range result.Sets {
			if entry.Identifier != "" || entry.Alias != nil || entry.HealthCheck != "" || entry.TrafficPolicy != "" {
				records = append(records, Record{Name: normalized(entry.Name), Type: entry.Type, TTL: entry.TTL, protected: true})
				continue
			}
			var err error
			records, err = appendRRSet(records, entry.Name, entry.Type, recordSetID(entry.Name, entry.Type), entry.Records, entry.TTL)
			if err != nil {
				return nil, err
			}
		}
		if !result.Truncated {
			return records, nil
		}
		if result.Name == "" || result.Type == "" || (result.Name == query.Get("name") && result.Type == query.Get("type") && result.ID == query.Get("identifier")) {
			return nil, ErrUnavailable
		}
		query.Set("name", result.Name)
		query.Set("type", result.Type)
		query.Del("identifier")
		if result.ID != "" {
			query.Set("identifier", result.ID)
		}
	}
	return nil, ErrUnavailable
}

type awsChange struct {
	Action string `xml:"Action"`
	Set    awsSet `xml:"ResourceRecordSet"`
}

func (a route53) change(ctx context.Context, zone Zone, changes []awsChange) error {
	if !validID(Route53, zone.ID) {
		return ErrInvalid
	}
	request := struct {
		XMLName xml.Name    `xml:"https://route53.amazonaws.com/doc/2013-04-01/ ChangeResourceRecordSetsRequest"`
		Changes []awsChange `xml:"ChangeBatch>Changes>Change"`
	}{Changes: changes}
	var reply struct {
		XMLName xml.Name `xml:"ChangeResourceRecordSetsResponse"`
		ID      string   `xml:"ChangeInfo>Id"`
	}
	if err := remoteXML(ctx, a.api, http.MethodPost, route53Root+"/"+zone.ID+"/rrset", request, &reply); err != nil {
		return err
	}
	if !strings.HasPrefix(reply.ID, "/change/") {
		return ErrUnavailable
	}
	return nil
}

func awsRecord(record Record) awsSet {
	return awsSet{Name: record.Name + ".", Type: record.Type, TTL: record.TTL, Records: []string{rrContent(record)}}
}

func (a route53) Create(ctx context.Context, zone Zone, r Record) (Record, error) {
	if err := a.change(ctx, zone, []awsChange{{"CREATE", awsRecord(r)}}); err != nil {
		return Record{}, err
	}
	r.ID = recordSetID(r.Name, r.Type)
	return r, nil
}
func (a route53) Update(ctx context.Context, zone Zone, before, r Record) error {
	return a.change(ctx, zone, []awsChange{{"DELETE", awsRecord(before)}, {"CREATE", awsRecord(r)}})
}
func (a route53) Delete(ctx context.Context, zone Zone, before Record) error {
	return a.change(ctx, zone, []awsChange{{"DELETE", awsRecord(before)}})
}
