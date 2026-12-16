package dnsmanagement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const cloudflareEndpoint = "https://api.cloudflare.com/client/v4"

type Provider interface {
	Zones(context.Context) ([]Zone, error)
	Records(context.Context, string) ([]Record, error)
	Create(context.Context, string, Record) (Record, error)
	Update(context.Context, string, string, Record) error
	Delete(context.Context, string, string) error
}

type ProviderFactory func(context.Context, string) (Provider, error)

type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Record struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	TTL     int    `json:"ttl"`
	Proxied *bool  `json:"proxied,omitempty"`
	Comment string `json:"comment,omitempty"`
	Data    *SRV   `json:"data,omitempty"`
}

type SRV struct {
	Priority uint16 `json:"priority"`
	Weight   uint16 `json:"weight"`
	Port     uint16 `json:"port"`
	Target   string `json:"target"`
}

type cloudflare struct {
	client *http.Client
	secret string
}

type limitError struct{ wait time.Duration }

func (e limitError) Error() string { return "DNS provider rate limited" }

func CloudflareFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, secret string) (Provider, error) {
		transport, err := policy(ctx, cloudflareEndpoint)
		if err != nil {
			return nil, ErrUnavailable
		}
		return &cloudflare{secret: secret, client: &http.Client{
			Transport: transport, Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}, nil
	}
}

type envelope struct {
	Success    bool            `json:"success"`
	Result     json.RawMessage `json:"result"`
	Pagination struct {
		Page       int `json:"page"`
		Count      int `json:"count"`
		TotalPages int `json:"total_pages"`
		TotalCount int `json:"total_count"`
	} `json:"result_info"`
}

func (c *cloudflare) request(ctx context.Context, method, path string, body *Record) (envelope, error) {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return envelope{}, ErrInvalid
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, cloudflareEndpoint+path, payload)
	if err != nil {
		return envelope{}, ErrInvalid
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return envelope{}, ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return envelope{}, limitError{time.Duration(min(max(seconds, 120), 3600)) * time.Second}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return envelope{}, ErrUnavailable
	}
	const maxBytes = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		return envelope{}, ErrUnavailable
	}
	var result envelope
	if json.Unmarshal(raw, &result) != nil || !result.Success {
		return envelope{}, ErrUnavailable
	}
	return result, nil
}

func list[T any](ctx context.Context, c *cloudflare, path string) ([]T, error) {
	items := []T{}
	for page := 1; page <= 10; page++ {
		env, err := c.request(ctx, http.MethodGet, path+"?per_page=100&page="+strconv.Itoa(page), nil)
		if err != nil {
			return nil, err
		}
		var batch []T
		if json.Unmarshal(env.Result, &batch) != nil || batch == nil || env.Pagination.Page != page || env.Pagination.Count != len(batch) || env.Pagination.TotalPages < 0 || env.Pagination.TotalPages > 10 {
			return nil, ErrUnavailable
		}
		items = append(items, batch...)
		if page >= env.Pagination.TotalPages {
			if env.Pagination.TotalCount != len(items) {
				return nil, ErrUnavailable
			}
			return items, nil
		}
	}
	return nil, errors.New("DNS provider list exceeded inspection budget")
}

func (c *cloudflare) Zones(ctx context.Context) ([]Zone, error) { return list[Zone](ctx, c, "/zones") }
func (c *cloudflare) Records(ctx context.Context, zone string) ([]Record, error) {
	if !providerID(zone) {
		return nil, ErrInvalid
	}
	return list[Record](ctx, c, "/zones/"+zone+"/dns_records")
}
func (c *cloudflare) Create(ctx context.Context, zone string, record Record) (Record, error) {
	if !providerID(zone) {
		return Record{}, ErrInvalid
	}
	env, err := c.request(ctx, http.MethodPost, "/zones/"+zone+"/dns_records", &record)
	if err != nil {
		return Record{}, err
	}
	var result Record
	if json.Unmarshal(env.Result, &result) != nil || !providerID(result.ID) {
		return Record{}, ErrUnavailable
	}
	return result, nil
}
func (c *cloudflare) Update(ctx context.Context, zone, id string, record Record) error {
	if !providerID(zone) || !providerID(id) {
		return ErrInvalid
	}
	_, err := c.request(ctx, http.MethodPatch, "/zones/"+zone+"/dns_records/"+id, &record)
	return err
}
func (c *cloudflare) Delete(ctx context.Context, zone, id string) error {
	if !providerID(zone) || !providerID(id) {
		return ErrInvalid
	}
	_, err := c.request(ctx, http.MethodDelete, "/zones/"+zone+"/dns_records/"+id, nil)
	return err
}
