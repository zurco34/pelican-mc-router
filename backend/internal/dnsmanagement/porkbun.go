package dnsmanagement

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const porkbunEndpoint = "https://api.porkbun.com/api/json/v3"

type porkbun struct{ remoteAPI }

func PorkbunFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, credential Credential) (Provider, error) {
		api, err := pinnedAPI(ctx, policy, porkbunEndpoint)
		if err != nil {
			return nil, err
		}
		api.authorize = func(req *http.Request, _ []byte) {
			req.Header.Set("X-API-Key", credential.Token)
			req.Header.Set("X-Secret-API-Key", credential.Secret)
		}
		return porkbun{api}, nil
	}
}

type porkbunNumeric string

func (n *porkbunNumeric) UnmarshalJSON(raw []byte) error {
	value := strings.Trim(string(raw), `"`)
	if value == "" || value == "null" {
		*n = ""
		return nil
	}
	if _, err := strconv.ParseInt(value, 10, 64); err != nil {
		return ErrUnavailable
	}
	*n = porkbunNumeric(value)
	return nil
}

type porkbunEnvelope struct {
	Status  string         `json:"status"`
	ID      porkbunNumeric `json:"id"`
	Domains []struct {
		Domain string `json:"domain"`
	} `json:"domains"`
	Records []struct {
		ID       porkbunNumeric `json:"id"`
		Name     string         `json:"name"`
		Type     string         `json:"type"`
		Content  string         `json:"content"`
		TTL      porkbunNumeric `json:"ttl"`
		Priority porkbunNumeric `json:"prio"`
	} `json:"records"`
}

func (p porkbun) post(ctx context.Context, path string, body any) (porkbunEnvelope, error) {
	var response porkbunEnvelope
	if body == nil {
		body = struct{}{}
	}
	err := p.json(ctx, http.MethodPost, path, nil, body, &response)
	if err != nil {
		return response, err
	}
	if response.Status != "SUCCESS" {
		return response, ErrUnavailable
	}
	return response, nil
}

func (p porkbun) Zones(ctx context.Context) ([]Zone, error) {
	zones := []Zone{}
	for start := 0; start < maxProviderItems; start += 1000 {
		result, err := p.post(ctx, "/domain/listAll", map[string]string{"start": strconv.Itoa(start)})
		if err != nil {
			return nil, err
		}
		if result.Domains == nil || len(zones)+len(result.Domains) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, d := range result.Domains {
			name := normalized(d.Domain)
			zones = append(zones, Zone{ID: name, Name: name})
		}
		// listAll returns up to 1000 domains. Reject an account at the limit
		// so an incomplete list cannot be mistaken for the entire account.
		if len(result.Domains) < 1000 {
			return zones, nil
		}
	}
	return nil, ErrUnavailable
}

func (p porkbun) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if err := checkNamedZone(zone); err != nil {
		return nil, err
	}
	result, err := p.post(ctx, "/dns/retrieve/"+zone.ID, nil)
	if err != nil {
		return nil, err
	}
	if result.Records == nil || len(result.Records) > maxProviderItems {
		return nil, ErrUnavailable
	}
	records := make([]Record, 0, len(result.Records))
	for _, item := range result.Records {
		ttl, err := strconv.Atoi(string(item.TTL))
		if err != nil || !domeneshopID(string(item.ID)) {
			return nil, ErrUnavailable
		}
		content := item.Content
		if item.Type == "SRV" {
			content = string(item.Priority) + " " + content
		}
		record, err := rrRecord(item.Name, item.Type, string(item.ID), content, ttl)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func porkbunBody(zone Zone, record Record) (map[string]string, error) {
	if err := checkNamedZone(zone); err != nil {
		return nil, err
	}
	name, err := relativeName(zone.Name, record.Name, "")
	if err != nil {
		return nil, err
	}
	body := map[string]string{"name": name, "type": record.Type, "content": record.Content, "ttl": strconv.Itoa(record.TTL)}
	if record.Type == "SRV" {
		priority, content, _ := strings.Cut(rrContent(record), " ")
		body["prio"], body["content"] = priority, content
	}
	return body, nil
}

func (p porkbun) Create(ctx context.Context, zone Zone, record Record) (Record, error) {
	body, err := porkbunBody(zone, record)
	if err != nil {
		return Record{}, err
	}
	result, err := p.post(ctx, "/dns/create/"+zone.ID, body)
	if err != nil {
		return Record{}, err
	}
	if !domeneshopID(string(result.ID)) {
		return Record{}, ErrUnavailable
	}
	record.ID = string(result.ID)
	return record, nil
}

func (p porkbun) change(ctx context.Context, zone Zone, before Record, operation string, body any) error {
	records, err := p.Records(ctx, zone)
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.ID != before.ID {
			continue
		}
		if err := sameVersion(before, record); err != nil {
			return err
		}
		_, err = p.post(ctx, "/dns/"+operation+"/"+zone.ID+"/"+record.ID, body)
		return err
	}
	return ErrConflict
}

func (p porkbun) Update(ctx context.Context, zone Zone, before, record Record) error {
	body, err := porkbunBody(zone, record)
	if err != nil {
		return err
	}
	return p.change(ctx, zone, before, "edit", body)
}

func (p porkbun) Delete(ctx context.Context, zone Zone, before Record) error {
	return p.change(ctx, zone, before, "delete", nil)
}
