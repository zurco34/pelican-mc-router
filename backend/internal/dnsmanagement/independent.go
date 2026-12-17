package dnsmanagement

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const deSECEndpoint = "https://desec.io"
const hetznerEndpoint = "https://api.hetzner.cloud/v1"
const ovhEndpoint = "https://api.eu.ovhcloud.com/v1"

type deSEC struct {
	readOnly
	api remoteAPI
}
type hetzner struct {
	readOnly
	api remoteAPI
}
type ovhcloud struct {
	readOnly
	api remoteAPI
}

func DeSECFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, c Credential) (Provider, error) {
		api, err := pinnedAPI(ctx, policy, deSECEndpoint)
		if err != nil {
			return nil, err
		}
		api.authorize = func(r *http.Request, _ []byte) { r.Header.Set("Authorization", "Token "+c.Token) }
		return deSEC{api: api}, nil
	}
}

func HetznerFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, c Credential) (Provider, error) {
		api, err := pinnedAPI(ctx, policy, hetznerEndpoint)
		if err != nil {
			return nil, err
		}
		api.authorize = bearer(c.Token)
		return hetzner{api: api}, nil
	}
}

func OVHcloudFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, c Credential) (Provider, error) {
		api, err := pinnedAPI(ctx, policy, ovhEndpoint)
		if err != nil {
			return nil, err
		}
		var serverTime int64
		clockAPI := api
		clockAPI.root = strings.TrimSuffix(api.root, "/v1") + "/1.0"
		if err := clockAPI.json(ctx, http.MethodGet, "/auth/time", nil, nil, &serverTime); err != nil {
			return nil, err
		}
		if serverTime <= 0 {
			return nil, ErrUnavailable
		}
		clock := time.Now()
		api.authorize = func(r *http.Request, body []byte) {
			timestamp := strconv.FormatInt(serverTime+int64(time.Since(clock)/time.Second), 10)
			value := strings.Join([]string{c.Secret, c.User, r.Method, r.URL.String(), string(body), timestamp}, "+")
			sum := sha1.Sum([]byte(value)) // OVHcloud's legacy API requires this signature format.
			r.Header.Set("X-Ovh-Application", c.Token)
			r.Header.Set("X-Ovh-Consumer", c.User)
			r.Header.Set("X-Ovh-Timestamp", timestamp)
			r.Header.Set("X-Ovh-Signature", "$1$"+hex.EncodeToString(sum[:]))
		}
		return ovhcloud{api: api}, nil
	}
}

func deSECPages[T any](ctx context.Context, api remoteAPI, resource string) ([]T, error) {
	items := []T{}
	path := resource + "?cursor="
	for page := 0; path != "" && page < 20; page++ {
		data, headers, err := api.send(ctx, http.MethodGet, path, nil, nil)
		if err != nil {
			return nil, err
		}
		var batch []T
		if json.Unmarshal(data, &batch) != nil || batch == nil || len(items)+len(batch) > maxProviderItems {
			return nil, ErrUnavailable
		}
		items = append(items, batch...)
		next := ""
		for _, link := range strings.Split(headers.Get("Link"), ",") {
			href, rel, ok := strings.Cut(link, ">")
			if ok && strings.Contains(rel, `rel="next"`) {
				next = strings.TrimPrefix(strings.TrimSpace(href), "<")
			}
		}
		path, err = nextPage(api.root, path, next)
		if err != nil {
			return nil, err
		}
	}
	if path != "" {
		return nil, ErrUnavailable
	}
	return items, nil
}

func (d deSEC) Zones(ctx context.Context) ([]Zone, error) {
	values, err := deSECPages[struct {
		Name string `json:"name"`
	}](ctx, d.api, "/api/v1/domains/")
	if err != nil {
		return nil, err
	}
	zones := make([]Zone, 0, len(values))
	for _, v := range values {
		name := normalized(v.Name)
		zones = append(zones, Zone{ID: name, Name: name})
	}
	return zones, nil
}

func (d deSEC) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if err := checkNamedZone(zone); err != nil {
		return nil, err
	}
	values, err := deSECPages[struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		TTL     int      `json:"ttl"`
		Records []string `json:"records"`
	}](ctx, d.api, "/api/v1/domains/"+zone.ID+"/rrsets/")
	if err != nil {
		return nil, err
	}
	records := []Record{}
	for _, v := range values {
		records, err = appendRRSet(records, v.Name, v.Type, "", v.Records, v.TTL)
		if err != nil {
			return nil, err
		}
	}
	return records, nil
}

func appendRRSet(records []Record, name, kind, id string, values []string, ttl int) ([]Record, error) {
	if len(records)+len(values) > maxProviderItems || len(values) == 0 || name == "" || kind == "" {
		return nil, ErrUnavailable
	}
	for _, value := range values {
		r, err := rrRecord(name, kind, id, value, ttl)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, nil
}

type hetznerPagination struct {
	Pagination struct {
		Next int `json:"next_page"`
	} `json:"pagination"`
}

func (h hetzner) Zones(ctx context.Context) ([]Zone, error) {
	zones := []Zone{}
	for page, requests := 1, 0; page > 0 && requests < 20; requests++ {
		var response struct {
			Zones []struct {
				Name string `json:"name"`
				ID   int64  `json:"id"`
			} `json:"zones"`
			Meta hetznerPagination `json:"meta"`
		}
		if err := h.api.json(ctx, http.MethodGet, "/zones?per_page=50&page="+strconv.Itoa(page), nil, nil, &response); err != nil {
			return nil, err
		}
		if response.Zones == nil || len(zones)+len(response.Zones) > maxProviderItems {
			return nil, ErrUnavailable
		}
		for _, item := range response.Zones {
			zones = append(zones, Zone{ID: strconv.FormatInt(item.ID, 10), Name: normalized(item.Name)})
		}
		next := response.Meta.Pagination.Next
		if next == 0 {
			return zones, nil
		}
		if next <= page {
			return nil, ErrUnavailable
		}
		page = next
	}
	return nil, ErrUnavailable
}

func (h hetzner) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if !domeneshopID(zone.ID) {
		return nil, ErrInvalid
	}
	var identity struct {
		Zone struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			TTL  int    `json:"ttl"`
		} `json:"zone"`
	}
	path := "/zones/" + zone.ID
	if err := h.api.json(ctx, http.MethodGet, path, nil, nil, &identity); err != nil {
		return nil, err
	}
	if strconv.FormatInt(identity.Zone.ID, 10) != zone.ID || normalized(identity.Zone.Name) != zone.Name {
		return nil, ErrConflict
	}
	records := []Record{}
	for page, requests := 1, 0; page > 0 && requests < 20; requests++ {
		var response struct {
			Sets []struct {
				Name    string `json:"name"`
				Type    string `json:"type"`
				TTL     *int   `json:"ttl"`
				Records []struct {
					Value string `json:"value"`
				} `json:"records"`
			} `json:"rrsets"`
			Meta hetznerPagination `json:"meta"`
		}
		if err := h.api.json(ctx, http.MethodGet, path+"/rrsets?per_page=50&page="+strconv.Itoa(page), nil, nil, &response); err != nil {
			return nil, err
		}
		if response.Sets == nil {
			return nil, ErrUnavailable
		}
		for _, item := range response.Sets {
			name, err := listedName(zone.Name, item.Name)
			if err != nil {
				return nil, err
			}
			values := make([]string, 0, len(item.Records))
			for _, r := range item.Records {
				values = append(values, r.Value)
			}
			ttl := identity.Zone.TTL
			if item.TTL != nil {
				ttl = *item.TTL
			}
			records, err = appendRRSet(records, name, item.Type, "", values, ttl)
			if err != nil {
				return nil, err
			}
		}
		next := response.Meta.Pagination.Next
		if next == 0 {
			return records, nil
		}
		if next <= page {
			return nil, ErrUnavailable
		}
		page = next
	}
	return nil, ErrUnavailable
}

func (o ovhcloud) Zones(ctx context.Context) ([]Zone, error) {
	var names []string
	err := o.api.json(ctx, http.MethodGet, "/domain/zone", nil, nil, &names)
	if err != nil {
		return nil, err
	}
	if names == nil || len(names) > maxProviderItems {
		return nil, ErrUnavailable
	}
	zones := make([]Zone, 0, len(names))
	for _, name := range names {
		name = normalized(name)
		zones = append(zones, Zone{ID: name, Name: name})
	}
	return zones, nil
}

func (o ovhcloud) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if err := checkNamedZone(zone); err != nil {
		return nil, err
	}
	path := "/domain/zone/" + zone.ID + "/record"
	var ids []int64
	if err := o.api.json(ctx, http.MethodGet, path, nil, nil, &ids); err != nil {
		return nil, err
	}
	// This API returns only IDs, so bound the number of per-record reads.
	if ids == nil || len(ids) > 128 {
		return nil, ErrUnavailable
	}
	records := make([]Record, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return nil, ErrUnavailable
		}
		seen[id] = true
		var entry struct {
			ID     int64  `json:"id"`
			Zone   string `json:"zone"`
			Name   string `json:"subDomain"`
			Type   string `json:"fieldType"`
			Target string `json:"target"`
			TTL    int    `json:"ttl"`
		}
		value := strconv.FormatInt(id, 10)
		if err := o.api.json(ctx, http.MethodGet, path+"/"+value, nil, nil, &entry); err != nil {
			return nil, err
		}
		if id != entry.ID || normalized(entry.Zone) != zone.Name {
			return nil, ErrConflict
		}
		name, err := listedName(zone.Name, entry.Name)
		if err != nil {
			return nil, err
		}
		item, err := rrRecord(name, entry.Type, value, entry.Target, entry.TTL)
		if err != nil {
			return nil, err
		}
		records = append(records, item)
	}
	return records, nil
}
