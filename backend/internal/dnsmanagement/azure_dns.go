package dnsmanagement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const azureEndpoint = "https://management.azure.com"
const azureTokenEndpoint = "https://login.microsoftonline.com"
const azureDNSVersion = "?api-version=2018-05-01"

var resourceGroup = regexp.MustCompile(`^[A-Za-z0-9_.()-]{1,90}$`)

type azureDNS struct {
	api      remoteAPI
	resource string
}

func azureGUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && strings.EqualFold(id.String(), value) && id != uuid.Nil
}

func AzureDNSFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, c Credential) (Provider, error) {
		scope := strings.Split(c.User, "/")
		if len(scope) != 3 || !azureGUID(scope[0]) || !azureGUID(scope[1]) || !resourceGroup.MatchString(scope[2]) ||
			scope[2] == "." || scope[2] == ".." || !azureGUID(c.Token) {
			return nil, ErrInvalid
		}
		tokenAPI, err := pinnedAPI(ctx, policy, azureTokenEndpoint)
		if err != nil {
			return nil, err
		}
		values := url.Values{
			"grant_type": {"client_credentials"}, "client_id": {c.Token}, "client_secret": {c.Secret},
			"scope": {"https://management.azure.com//.default"},
		}
		raw, _, err := tokenAPI.send(ctx, http.MethodPost, "/"+scope[0]+"/oauth2/v2.0/token", http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, []byte(values.Encode()))
		var token struct {
			Token string `json:"access_token"`
			Type  string `json:"token_type"`
		}
		if err != nil || json.Unmarshal(raw, &token) != nil || token.Token == "" || !strings.EqualFold(token.Type, "Bearer") {
			return nil, ErrUnavailable
		}
		api, err := pinnedAPI(ctx, policy, azureEndpoint)
		if err != nil {
			return nil, err
		}
		api.authorize = bearer(token.Token)
		root := "/subscriptions/" + scope[1] + "/resourceGroups/" + url.PathEscape(scope[2]) + "/providers/Microsoft.Network/dnsZones"
		return azureDNS{api, root}, nil
	}
}

func (a azureDNS) Zones(ctx context.Context) ([]Zone, error) {
	zones := []Zone{}
	path := a.resource + azureDNSVersion
	for page := 0; path != "" && page < 20; page++ {
		var response struct {
			Items []struct {
				Name       string `json:"name"`
				Properties struct {
					Type string `json:"zoneType"`
				} `json:"properties"`
			} `json:"value"`
			Next string `json:"nextLink"`
		}
		if err := a.api.json(ctx, http.MethodGet, path, nil, nil, &response); err != nil {
			return nil, err
		}
		if response.Items == nil || len(zones)+len(response.Items) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, item := range response.Items {
			if item.Properties.Type != "Public" {
				continue
			}
			name := normalized(item.Name)
			zones = append(zones, Zone{ID: name, Name: name})
		}
		var err error
		path, err = nextPage(a.api.root, path, response.Next)
		if err != nil {
			return nil, err
		}
	}
	if path != "" {
		return nil, ErrUnavailable
	}
	return zones, nil
}

type azureSet struct {
	Name       string          `json:"name,omitempty"`
	Type       string          `json:"type,omitempty"`
	Version    string          `json:"etag,omitempty"`
	Properties azureProperties `json:"properties"`
}

type azureProperties struct {
	TTL int `json:"TTL"`
	A   []struct {
		Address string `json:"ipv4Address"`
	} `json:"ARecords,omitempty"`
	AAAA []struct {
		Address string `json:"ipv6Address"`
	} `json:"AAAARecords,omitempty"`
	CNAME *struct {
		Name string `json:"cname"`
	} `json:"CNAMERecord,omitempty"`
	SRV    []azureSRV `json:"SRVRecords,omitempty"`
	Target *struct {
		ID string `json:"id"`
	} `json:"targetResource,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type azureSRV struct {
	Priority uint16 `json:"priority"`
	Weight   uint16 `json:"weight"`
	Port     uint16 `json:"port"`
	Target   string `json:"target"`
}

func (a azureDNS) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if err := checkNamedZone(zone); err != nil {
		return nil, err
	}
	records := []Record{}
	path := a.resource + "/" + zone.ID + "/recordsets" + azureDNSVersion
	for page := 0; path != "" && page < 20; page++ {
		var response struct {
			Items []azureSet `json:"value"`
			Next  string     `json:"nextLink"`
		}
		if err := a.api.json(ctx, http.MethodGet, path, nil, nil, &response); err != nil {
			return nil, err
		}
		if response.Items == nil || len(records)+len(response.Items) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, item := range response.Items {
			r, err := azureRecords(zone, item)
			if err != nil || len(records)+len(r) > maxProviderItems {
				return nil, ErrUnavailable
			}
			records = append(records, r...)
		}
		var err error
		path, err = nextPage(a.api.root, path, response.Next)
		if err != nil {
			return nil, err
		}
	}
	if path != "" {
		return nil, ErrUnavailable
	}
	return records, nil
}

func azureRecords(zone Zone, item azureSet) ([]Record, error) {
	typePath := strings.Split(item.Type, "/")
	kind := strings.ToUpper(typePath[len(typePath)-1])
	name, err := listedName(zone.Name, item.Name)
	if err != nil || kind == "" {
		return nil, ErrUnavailable
	}
	value := item.Properties
	if value.Target != nil && value.Target.ID != "" {
		return []Record{{Name: name, Type: kind, TTL: value.TTL, protected: true}}, nil
	}
	contents := []string{}
	switch kind {
	case "A":
		for _, a := range value.A {
			contents = append(contents, a.Address)
		}
	case "AAAA":
		for _, a := range value.AAAA {
			contents = append(contents, a.Address)
		}
	case "CNAME":
		if value.CNAME != nil {
			contents = append(contents, value.CNAME.Name)
		}
	case "SRV":
		for _, r := range value.SRV {
			contents = append(contents, strconv.Itoa(int(r.Priority))+" "+strconv.Itoa(int(r.Weight))+" "+strconv.Itoa(int(r.Port))+" "+r.Target)
		}
	default:
		// Infrastructure sets still prevent a conflicting CNAME at this name.
		return []Record{{Name: name, Type: kind, TTL: value.TTL, protected: true}}, nil
	}
	if len(contents) == 0 {
		return []Record{{Name: name, Type: kind, TTL: value.TTL, protected: true}}, nil
	}
	records, err := appendRRSet(nil, name, kind, recordSetID(name, kind), contents, value.TTL)
	if err != nil {
		return nil, err
	}
	for i := range records {
		records[i].version = item.Version
		records[i].Comment = value.Metadata["pelican-mc-router"]
	}
	return records, nil
}

func (a azureDNS) recordPath(zone Zone, r Record) (string, error) {
	if err := checkNamedZone(zone); err != nil {
		return "", err
	}
	host, err := relativeName(zone.Name, r.Name, "@")
	if err != nil {
		return "", err
	}
	return a.resource + "/" + zone.ID + "/" + r.Type + "/" + url.PathEscape(host) + azureDNSVersion, nil
}

func azureBody(r Record) azureSet {
	p := azureProperties{TTL: r.TTL, Metadata: map[string]string{"pelican-mc-router": r.Comment}}
	switch r.Type {
	case "A":
		p.A = append(p.A, struct {
			Address string `json:"ipv4Address"`
		}{r.Content})
	case "AAAA":
		p.AAAA = append(p.AAAA, struct {
			Address string `json:"ipv6Address"`
		}{r.Content})
	case "CNAME":
		p.CNAME = &struct {
			Name string `json:"cname"`
		}{r.Content + "."}
	case "SRV":
		p.SRV = []azureSRV{{r.Data.Priority, r.Data.Weight, r.Data.Port, r.Data.Target + "."}}
	}
	return azureSet{Properties: p}
}

func (a azureDNS) Create(ctx context.Context, zone Zone, r Record) (Record, error) {
	path, err := a.recordPath(zone, r)
	if err != nil {
		return Record{}, err
	}
	headers := http.Header{}
	headers.Set("If-None-Match", "*")
	var response azureSet
	if err := a.api.json(ctx, http.MethodPut, path, headers, azureBody(r), &response); err != nil {
		return Record{}, err
	}
	rows, err := azureRecords(zone, response)
	if err != nil || len(rows) != 1 || rows[0].protected || rows[0].Comment != r.Comment || !sameRecord(rows[0], r) || rows[0].version == "" {
		return Record{}, ErrUnavailable
	}
	return rows[0], nil
}

func (a azureDNS) Update(ctx context.Context, zone Zone, before, r Record) error {
	path, err := a.recordPath(zone, r)
	if err != nil {
		return err
	}
	if before.version == "" || before.protected {
		return ErrConflict
	}
	headers := http.Header{}
	headers.Set("If-Match", before.version)
	return a.api.json(ctx, http.MethodPut, path, headers, azureBody(r), nil)
}

func (a azureDNS) Delete(ctx context.Context, zone Zone, before Record) error {
	path, err := a.recordPath(zone, before)
	if err != nil {
		return err
	}
	if before.version == "" || before.protected {
		return ErrConflict
	}
	headers := http.Header{}
	headers.Set("If-Match", before.version)
	return a.api.json(ctx, http.MethodDelete, path, headers, nil, nil)
}
