package dnsmanagement

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const domeneshopEndpoint = "https://api.domeneshop.no/v0"

const maxDomeneshopItems = 1000

var relativeHost = regexp.MustCompile(`^[a-z0-9_*\-]+(\.[a-z0-9_*\-]+)*$`)

type domeneshop struct {
	client     *http.Client
	credential Credential
}

func DomeneshopFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, credential Credential) (Provider, error) {
		transport, err := policy(ctx, domeneshopEndpoint)
		if err != nil || transport == nil {
			return nil, ErrUnavailable
		}
		return &domeneshop{credential: credential, client: &http.Client{
			Transport: transport, Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}, nil
	}
}

func (d *domeneshop) request(ctx context.Context, method, path string, body, result any, expect int) error {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return ErrInvalid
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, domeneshopEndpoint+path, payload)
	if err != nil {
		return ErrInvalid
	}
	req.SetBasicAuth(d.credential.Token, d.credential.Secret)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return limitError{time.Duration(min(max(wait, 120), 3600)) * time.Second}
	case http.StatusConflict:
		return ErrConflict
	}
	if resp.StatusCode != expect {
		return ErrUnavailable
	}
	if result != nil {
		const limit = 2 << 20
		raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || len(raw) > limit || json.Unmarshal(raw, result) != nil {
			return ErrUnavailable
		}
	}
	return nil
}

type domeneshopDomain struct {
	ID       int64  `json:"id"`
	Name     string `json:"domain"`
	Services struct {
		DNS bool `json:"dns"`
	} `json:"services"`
}

func (d *domeneshop) Zones(ctx context.Context) ([]Zone, error) {
	var domains []domeneshopDomain
	if err := d.request(ctx, http.MethodGet, "/domains", nil, &domains, http.StatusOK); err != nil {
		return nil, err
	}
	if domains == nil || len(domains) > maxDomeneshopItems {
		return nil, ErrUnavailable
	}
	zones := []Zone{}
	seen := map[int64]bool{}
	for _, domain := range domains {
		if domain.ID <= 0 || seen[domain.ID] {
			return nil, ErrUnavailable
		}
		seen[domain.ID] = true
		if domain.Services.DNS {
			zones = append(zones, Zone{ID: strconv.FormatInt(domain.ID, 10), Name: normalized(domain.Name)})
		}
	}
	return zones, nil
}

type domeneshopRecord struct {
	ID       int64   `json:"id,omitempty"`
	Host     string  `json:"host"`
	TTL      int     `json:"ttl"`
	Type     string  `json:"type"`
	Data     string  `json:"data"`
	Priority *uint16 `json:"priority,omitempty"`
	Weight   *uint16 `json:"weight,omitempty"`
	Port     *uint16 `json:"port,omitempty"`
}

func domeneshopID(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == value
}

func (r domeneshopRecord) record(zone Zone) (Record, error) {
	host := strings.ToLower(r.Host)
	if r.ID <= 0 || r.Type == "" || (host != "@" && !relativeHost.MatchString(host)) {
		return Record{}, ErrUnavailable
	}
	name := zone.Name
	if host != "@" {
		name = host + "." + name
	}
	result := Record{ID: strconv.FormatInt(r.ID, 10), Name: name, TTL: r.TTL, Type: r.Type, Content: r.Data}
	switch r.Type {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(r.Data)
		if err != nil {
			return Record{}, ErrUnavailable
		}
		result.Content = ip.String()
	case "CNAME":
		result.Content = normalized(r.Data)
	case "SRV":
		if r.Priority == nil || r.Weight == nil || r.Port == nil {
			return Record{}, ErrUnavailable
		}
		result.Content = ""
		result.Data = &SRV{Priority: *r.Priority, Weight: *r.Weight, Port: *r.Port, Target: normalized(r.Data)}
	}
	return result, nil
}

func encodeDomeneshopRecord(zone Zone, record Record) (domeneshopRecord, error) {
	host, relative := strings.CutSuffix(record.Name, "."+zone.Name)
	if record.Name == zone.Name {
		host = "@"
	} else if !relative || !relativeHost.MatchString(host) {
		return domeneshopRecord{}, ErrInvalid
	}
	value := domeneshopRecord{Host: host, TTL: record.TTL, Type: record.Type, Data: record.Content}
	if record.Type == "SRV" {
		if record.Data == nil {
			return domeneshopRecord{}, ErrInvalid
		}
		value.Data = record.Data.Target
		value.Priority, value.Weight, value.Port = &record.Data.Priority, &record.Data.Weight, &record.Data.Port
	}
	return value, nil
}

func (d *domeneshop) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if !domeneshopID(zone.ID) {
		return nil, ErrInvalid
	}
	path := "/domains/" + zone.ID
	var domain domeneshopDomain
	if err := d.request(ctx, http.MethodGet, path, nil, &domain, http.StatusOK); err != nil {
		return nil, err
	}
	if strconv.FormatInt(domain.ID, 10) != zone.ID || normalized(domain.Name) != zone.Name || !domain.Services.DNS {
		return nil, ErrConflict
	}
	var raw []domeneshopRecord
	if err := d.request(ctx, http.MethodGet, path+"/dns", nil, &raw, http.StatusOK); err != nil {
		return nil, err
	}
	if raw == nil || len(raw) > maxDomeneshopItems {
		return nil, ErrUnavailable
	}
	records := make([]Record, 0, len(raw))
	seen := map[int64]bool{}
	for _, entry := range raw {
		record, err := entry.record(zone)
		if err != nil || seen[entry.ID] {
			return nil, ErrUnavailable
		}
		seen[entry.ID] = true
		records = append(records, record)
	}
	return records, nil
}

func (d *domeneshop) Create(ctx context.Context, zone Zone, record Record) (Record, error) {
	if !domeneshopID(zone.ID) {
		return Record{}, ErrInvalid
	}
	value, err := encodeDomeneshopRecord(zone, record)
	if err != nil {
		return Record{}, err
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := d.request(ctx, http.MethodPost, "/domains/"+zone.ID+"/dns", value, &created, http.StatusCreated); err != nil {
		return Record{}, err
	}
	if created.ID <= 0 {
		return Record{}, ErrUnavailable
	}
	record.ID = strconv.FormatInt(created.ID, 10)
	return record, nil
}

// The API doesn't support conditional mutations. Check the current ID and
// fingerprint once more immediately before an update or delete.
func (d *domeneshop) checkedRecordPath(ctx context.Context, zone Zone, before Record) (string, error) {
	if !domeneshopID(zone.ID) || !domeneshopID(before.ID) {
		return "", ErrInvalid
	}
	path := "/domains/" + zone.ID + "/dns/" + before.ID
	var raw domeneshopRecord
	if err := d.request(ctx, http.MethodGet, path, nil, &raw, http.StatusOK); err != nil {
		return "", err
	}
	current, err := raw.record(zone)
	if err != nil || current.ID != before.ID || recordFingerprint(current) != recordFingerprint(before) {
		return "", ErrConflict
	}
	return path, nil
}

func (d *domeneshop) Update(ctx context.Context, zone Zone, before, record Record) error {
	value, err := encodeDomeneshopRecord(zone, record)
	if err != nil {
		return err
	}
	path, err := d.checkedRecordPath(ctx, zone, before)
	if err != nil {
		return err
	}
	return d.request(ctx, http.MethodPut, path, value, nil, http.StatusNoContent)
}

func (d *domeneshop) Delete(ctx context.Context, zone Zone, before Record) error {
	path, err := d.checkedRecordPath(ctx, zone, before)
	if err != nil {
		return err
	}
	return d.request(ctx, http.MethodDelete, path, nil, nil, http.StatusNoContent)
}
