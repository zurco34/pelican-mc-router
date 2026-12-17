package dnsmanagement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

const googleDNSEndpoint = "https://dns.googleapis.com"
const googleOAuthEndpoint = "https://oauth2.googleapis.com"

var googleProject = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

type googleDNS struct {
	api     remoteAPI
	project string
}

func GoogleDNSFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, c Credential) (Provider, error) {
		var key struct {
			Type       string `json:"type"`
			Email      string `json:"client_email"`
			KeyID      string `json:"private_key_id"`
			PrivateKey string `json:"private_key"`
			Project    string `json:"project_id"`
		}
		if json.Unmarshal([]byte(c.Token), &key) != nil || key.Type != "service_account" || !googleProject.MatchString(key.Project) || key.Email == "" || key.PrivateKey == "" {
			return nil, ErrInvalid
		}
		// Ignore any endpoint supplied by the uploaded credential document.
		oauth, err := pinnedAPI(ctx, policy, googleOAuthEndpoint)
		if err != nil {
			return nil, err
		}
		config := jwt.Config{Email: key.Email, PrivateKey: []byte(key.PrivateKey), PrivateKeyID: key.KeyID, TokenURL: googleOAuthEndpoint + "/token", Scopes: []string{"https://www.googleapis.com/auth/ndev.clouddns.readwrite"}}
		token, err := config.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, oauth.client)).Token()
		clear(config.PrivateKey)
		if err != nil || token.AccessToken == "" {
			return nil, ErrUnavailable
		}
		api, err := pinnedAPI(ctx, policy, googleDNSEndpoint)
		if err != nil {
			return nil, err
		}
		api.authorize = bearer(token.AccessToken)
		return googleDNS{api, key.Project}, nil
	}
}

type googleZone struct {
	ID         string `json:"id"`
	Name       string `json:"dnsName"`
	Visibility string `json:"visibility"`
}

func (g googleDNS) root() string { return "/dns/v1/projects/" + g.project + "/managedZones" }

func (g googleDNS) Zones(ctx context.Context) ([]Zone, error) {
	zones := []Zone{}
	query := url.Values{"maxResults": {"100"}}
	for page := 0; page < 20; page++ {
		var result struct {
			Zones []googleZone `json:"managedZones"`
			Next  string       `json:"nextPageToken"`
		}
		if err := g.api.json(ctx, http.MethodGet, g.root()+"?"+query.Encode(), nil, nil, &result); err != nil {
			return nil, err
		}
		if len(zones)+len(result.Zones) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, item := range result.Zones {
			if item.Visibility == "private" {
				continue
			}
			if !validID(GoogleDNS, item.ID) || item.Name == "" {
				return nil, ErrUnavailable
			}
			zones = append(zones, Zone{ID: item.ID, Name: normalized(item.Name)})
		}
		if result.Next == "" {
			return zones, nil
		}
		if result.Next == query.Get("pageToken") {
			return nil, ErrUnavailable
		}
		query.Set("pageToken", result.Next)
	}
	return nil, ErrUnavailable
}

type googleSet struct {
	Name          string          `json:"name"`
	Type          string          `json:"type"`
	TTL           int             `json:"ttl"`
	Records       []string        `json:"rrdatas,omitempty"`
	RoutingPolicy json.RawMessage `json:"routingPolicy,omitempty"`
}

func (g googleDNS) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if !validID(GoogleDNS, zone.ID) {
		return nil, ErrInvalid
	}
	path := g.root() + "/" + zone.ID
	var identity googleZone
	if err := g.api.json(ctx, http.MethodGet, path, nil, nil, &identity); err != nil {
		return nil, err
	}
	if identity.ID != zone.ID || normalized(identity.Name) != zone.Name || identity.Visibility == "private" {
		return nil, ErrConflict
	}
	records := []Record{}
	query := url.Values{"maxResults": {"100"}}
	for page := 0; page < 20; page++ {
		var result struct {
			Sets []googleSet `json:"rrsets"`
			Next string      `json:"nextPageToken"`
		}
		if err := g.api.json(ctx, http.MethodGet, path+"/rrsets?"+query.Encode(), nil, nil, &result); err != nil {
			return nil, err
		}
		if len(records)+len(result.Sets) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, item := range result.Sets {
			if len(item.RoutingPolicy) != 0 && string(item.RoutingPolicy) != "null" {
				records = append(records, Record{Name: normalized(item.Name), Type: item.Type, TTL: item.TTL, protected: true})
				continue
			}
			var err error
			records, err = appendRRSet(records, item.Name, item.Type, recordSetID(item.Name, item.Type), item.Records, item.TTL)
			if err != nil {
				return nil, err
			}
		}
		if result.Next == "" {
			return records, nil
		}
		if result.Next == query.Get("pageToken") {
			return nil, ErrUnavailable
		}
		query.Set("pageToken", result.Next)
	}
	return nil, ErrUnavailable
}

func (g googleDNS) change(ctx context.Context, zone Zone, add, remove []googleSet) error {
	if !validID(GoogleDNS, zone.ID) {
		return ErrInvalid
	}
	body := struct {
		Add    []googleSet `json:"additions,omitempty"`
		Delete []googleSet `json:"deletions,omitempty"`
	}{add, remove}
	var reply struct {
		ID string `json:"id"`
	}
	if err := g.api.json(ctx, http.MethodPost, g.root()+"/"+zone.ID+"/changes", nil, body, &reply); err != nil {
		return err
	}
	if reply.ID == "" {
		return ErrUnavailable
	}
	return nil
}

func googleRecord(record Record) googleSet {
	return googleSet{Name: record.Name + ".", Type: record.Type, TTL: record.TTL, Records: []string{rrContent(record)}}
}

func (g googleDNS) Create(ctx context.Context, zone Zone, r Record) (Record, error) {
	if err := g.change(ctx, zone, []googleSet{googleRecord(r)}, nil); err != nil {
		return Record{}, err
	}
	r.ID = recordSetID(r.Name, r.Type)
	return r, nil
}
func (g googleDNS) Update(ctx context.Context, zone Zone, before, r Record) error {
	return g.change(ctx, zone, []googleSet{googleRecord(r)}, []googleSet{googleRecord(before)})
}
func (g googleDNS) Delete(ctx context.Context, zone Zone, before Record) error {
	return g.change(ctx, zone, nil, []googleSet{googleRecord(before)})
}
