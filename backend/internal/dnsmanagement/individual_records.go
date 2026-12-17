package dnsmanagement

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const digitalOceanEndpoint = "https://api.digitalocean.com"
const goDaddyEndpoint = "https://api.godaddy.com"

type individualRecords struct {
	remoteAPI
	godaddy bool
}

func DigitalOceanFactory(policy pelican.TransportFactory) ProviderFactory {
	return individualRecordsFactory(policy, digitalOceanEndpoint, false)
}

func GoDaddyFactory(policy pelican.TransportFactory) ProviderFactory {
	return individualRecordsFactory(policy, goDaddyEndpoint, true)
}

func individualRecordsFactory(policy pelican.TransportFactory, endpoint string, godaddy bool) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, credential Credential) (Provider, error) {
		api, err := pinnedAPI(ctx, policy, endpoint)
		if err != nil {
			return nil, err
		}
		api.authorize = bearer(credential.Token)
		return individualRecords{api, godaddy}, nil
	}
}

type pageLinks struct {
	Pages struct {
		Next string `json:"next"`
	} `json:"pages"`
}

type godaddyLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

func getNext(links []godaddyLink) string {
	for _, link := range links {
		if link.Rel == "next" {
			return link.Href
		}
	}
	return ""
}

func (api individualRecords) Zones(ctx context.Context) ([]Zone, error) {
	path := "/v2/domains?per_page=100"
	if api.godaddy {
		path = "/v3/domains/domain-names?pageSize=100&lifecycleGroups=REGISTERED"
	}
	zones := []Zone{}
	for page := 0; path != "" && page < 20; page++ {
		next := ""
		if api.godaddy {
			var result struct {
				Items []struct {
					Name string `json:"domainName"`
				} `json:"items"`
				Links []godaddyLink `json:"links"`
			}
			if err := api.json(ctx, http.MethodGet, path, nil, nil, &result); err != nil {
				return nil, err
			}
			if result.Items == nil {
				return nil, ErrUnavailable
			}
			for _, item := range result.Items {
				name := normalized(item.Name)
				zones = append(zones, Zone{ID: name, Name: name})
			}
			next = getNext(result.Links)
		} else {
			var result struct {
				Domains []struct {
					Name string `json:"name"`
				} `json:"domains"`
				Links pageLinks `json:"links"`
			}
			if err := api.json(ctx, http.MethodGet, path, nil, nil, &result); err != nil {
				return nil, err
			}
			if result.Domains == nil {
				return nil, ErrUnavailable
			}
			for _, item := range result.Domains {
				name := normalized(item.Name)
				zones = append(zones, Zone{ID: name, Name: name})
			}
			next = result.Links.Pages.Next
		}
		var err error
		path, err = nextPage(api.root, path, next)
		if err != nil || len(zones) > maxProviderItems {
			return nil, ErrUnavailable
		}
	}
	if path != "" {
		return nil, ErrUnavailable
	}
	return zones, nil
}

type individualRecord struct {
	NumericID int64   `json:"id,omitempty"`
	OpaqueID  string  `json:"recordId,omitempty"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Data      string  `json:"data"`
	TTL       int     `json:"ttl"`
	Priority  *uint16 `json:"priority,omitempty"`
	Port      *uint16 `json:"port,omitempty"`
	Weight    *uint16 `json:"weight,omitempty"`
	Service   string  `json:"service,omitempty"`
	Protocol  string  `json:"protocol,omitempty"`
}

func (api individualRecords) resource(zone Zone) string {
	if api.godaddy {
		return "/v3/domains/zones/" + zone.ID + "/dns-records"
	}
	return "/v2/domains/" + zone.ID + "/records"
}

func (api individualRecords) provider() string {
	if api.godaddy {
		return GoDaddy
	}
	return DigitalOcean
}

func (api individualRecords) decode(zone Zone, item individualRecord) (Record, error) {
	id := strconv.FormatInt(item.NumericID, 10)
	if api.godaddy {
		id = item.OpaqueID
	}
	if !recordID(api.provider(), id) || item.Type == "" {
		return Record{}, ErrUnavailable
	}
	name, err := listedName(zone.Name, item.Name)
	if err != nil {
		return Record{}, err
	}
	content := item.Data
	if item.Type == "SRV" {
		if item.Priority == nil || item.Weight == nil || item.Port == nil {
			return Record{}, ErrUnavailable
		}
		if api.godaddy && item.Service != "" && item.Protocol != "" {
			prefix := item.Service + "." + item.Protocol + "."
			if !strings.HasPrefix(name, prefix) {
				name = prefix + name
			}
		}
		target, err := resolveTarget(zone.Name, item.Data, !api.godaddy)
		if err != nil {
			return Record{}, err
		}
		content = strconv.Itoa(int(*item.Priority)) + " " + strconv.Itoa(int(*item.Weight)) + " " + strconv.Itoa(int(*item.Port)) + " " + target
	} else if item.Type == "CNAME" {
		content, err = resolveTarget(zone.Name, item.Data, !api.godaddy)
		if err != nil {
			return Record{}, err
		}
	}
	return rrRecord(name, item.Type, id, content, item.TTL)
}

func resolveTarget(zone, target string, relative bool) (string, error) {
	if target == "." {
		return ".", nil
	}
	if target == "@" {
		return zone, nil
	}
	if !relative || strings.HasSuffix(target, ".") {
		return normalized(target), nil
	}
	return listedName(zone, target)
}

func (api individualRecords) encode(zone Zone, r Record) (individualRecord, error) {
	name, err := relativeName(zone.Name, r.Name, "@")
	if err != nil {
		return individualRecord{}, err
	}
	item := individualRecord{Name: name, Type: r.Type, Data: r.Content, TTL: r.TTL}
	if r.Type == "CNAME" && !api.godaddy {
		item.Data += "."
	}
	if r.Type == "SRV" {
		item.Priority, item.Weight, item.Port = &r.Data.Priority, &r.Data.Weight, &r.Data.Port
		item.Data = r.Data.Target
		if api.godaddy {
			item.Service, item.Protocol = "_minecraft", "_tcp"
			item.Name = strings.TrimPrefix(name, "_minecraft._tcp")
			item.Name = strings.TrimPrefix(item.Name, ".")
			if item.Name == "" {
				item.Name = "@"
			}
		} else {
			item.Data += "."
		}
	}
	return item, nil
}

func (api individualRecords) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if err := checkNamedZone(zone); err != nil {
		return nil, err
	}
	base := api.resource(zone)
	path := base + "?per_page=100"
	if api.godaddy {
		path = base + "?pageSize=100"
	}
	records := []Record{}
	seen := map[string]bool{}
	for page := 0; path != "" && page < 20; page++ {
		var raw []individualRecord
		var next string
		if api.godaddy {
			var response struct {
				Items []individualRecord `json:"items"`
				Links []godaddyLink      `json:"links"`
			}
			if err := api.json(ctx, http.MethodGet, path, nil, nil, &response); err != nil {
				return nil, err
			}
			raw, next = response.Items, getNext(response.Links)
		} else {
			var response struct {
				Records []individualRecord `json:"domain_records"`
				Links   pageLinks          `json:"links"`
			}
			if err := api.json(ctx, http.MethodGet, path, nil, nil, &response); err != nil {
				return nil, err
			}
			raw, next = response.Records, response.Links.Pages.Next
		}
		if raw == nil || len(records)+len(raw) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, item := range raw {
			record, err := api.decode(zone, item)
			if err != nil || seen[record.ID] {
				return nil, ErrUnavailable
			}
			seen[record.ID] = true
			records = append(records, record)
		}
		var err error
		path, err = nextPage(api.root, path, next)
		if err != nil {
			return nil, err
		}
	}
	if path != "" {
		return nil, ErrUnavailable
	}
	return records, nil
}

func (api individualRecords) write(ctx context.Context, method, path string, body, result any) error {
	headers := http.Header{}
	if api.godaddy {
		id, err := uuid.NewRandom()
		if err != nil {
			return ErrUnavailable
		}
		headers.Set("Idempotency-Key", id.String())
	}
	return api.json(ctx, method, path, headers, body, result)
}

func (api individualRecords) Create(ctx context.Context, zone Zone, record Record) (Record, error) {
	if err := checkNamedZone(zone); err != nil {
		return Record{}, err
	}
	item, err := api.encode(zone, record)
	if err != nil {
		return Record{}, err
	}
	var payload json.RawMessage
	if err := api.write(ctx, http.MethodPost, api.resource(zone), item, &payload); err != nil {
		return Record{}, err
	}
	if api.godaddy {
		err = json.Unmarshal(payload, &item)
	} else {
		var result struct {
			Record individualRecord `json:"domain_record"`
		}
		err = json.Unmarshal(payload, &result)
		item = result.Record
	}
	if err != nil {
		return Record{}, ErrUnavailable
	}
	saved, err := api.decode(zone, item)
	if err != nil || !sameRecord(saved, record) {
		return Record{}, ErrUnavailable
	}
	return saved, nil
}

func (api individualRecords) verifiedPath(ctx context.Context, zone Zone, before Record) (string, error) {
	records, err := api.Records(ctx, zone)
	if err != nil {
		return "", err
	}
	for _, r := range records {
		if r.ID == before.ID {
			return api.resource(zone) + "/" + r.ID, sameVersion(before, r)
		}
	}
	return "", ErrConflict
}

func (api individualRecords) Update(ctx context.Context, zone Zone, before, record Record) error {
	path, err := api.verifiedPath(ctx, zone, before)
	if err != nil {
		return err
	}
	item, err := api.encode(zone, record)
	if err != nil {
		return err
	}
	method := http.MethodPatch
	if api.godaddy {
		method = http.MethodPut
	}
	return api.write(ctx, method, path, item, nil)
}

func (api individualRecords) Delete(ctx context.Context, zone Zone, before Record) error {
	path, err := api.verifiedPath(ctx, zone, before)
	if err != nil {
		return err
	}
	return api.write(ctx, http.MethodDelete, path, nil, nil)
}
