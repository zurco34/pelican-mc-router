package dnsmanagement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const maxProviderItems = 1000

type remoteAPI struct {
	root      string
	client    *http.Client
	authorize func(*http.Request, []byte)
}

func pinnedAPI(ctx context.Context, policy pelican.TransportFactory, endpoint string) (remoteAPI, error) {
	if policy == nil {
		return remoteAPI{}, ErrUnavailable
	}
	transport, err := policy(ctx, endpoint)
	if err != nil || transport == nil {
		return remoteAPI{}, ErrUnavailable
	}
	return remoteAPI{root: endpoint, client: &http.Client{
		Transport: transport, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (a remoteAPI) send(ctx context.Context, method, path string, headers http.Header, body []byte) ([]byte, http.Header, error) {
	if path != "" && (path[0] != '/' || strings.HasPrefix(path, "//")) {
		return nil, nil, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, method, a.root+path, bytes.NewReader(body))
	if err != nil {
		return nil, nil, ErrInvalid
	}
	for key, values := range headers {
		req.Header[key] = values
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.authorize != nil {
		a.authorize(req, body)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return nil, nil, retryAfter(resp.Header.Get("Retry-After"))
	case http.StatusConflict, http.StatusPreconditionFailed:
		return nil, nil, ErrConflict
	case http.StatusNotFound:
		return nil, nil, errRecordNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, ErrUnavailable
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return nil, nil, ErrUnavailable
	}
	return data, resp.Header, nil
}

var errRecordNotFound = errors.New("DNS resource unavailable or no longer accessible")

func retryAfter(value string) limitError {
	wait := 30 * time.Second
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		wait = time.Duration(min(seconds, 900)) * time.Second
	} else if deadline, err := http.ParseTime(value); err == nil {
		wait = time.Until(deadline)
	}
	return limitError{min(15*time.Minute, max(15*time.Second, wait))}
}

func (a remoteAPI) json(ctx context.Context, method, path string, headers http.Header, body, result any) error {
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return ErrInvalid
		}
	}
	payload, _, err := a.send(ctx, method, path, headers, data)
	if err != nil {
		return err
	}
	if result != nil && (string(payload) == "null" || json.Unmarshal(payload, result) != nil) {
		return ErrUnavailable
	}
	return nil
}

func bearer(token string) func(*http.Request, []byte) {
	return func(req *http.Request, _ []byte) { req.Header.Set("Authorization", "Bearer "+token) }
}

func sameVersion(before, fresh Record) error {
	if fresh.ID != before.ID || recordFingerprint(fresh) != recordFingerprint(before) {
		return ErrConflict
	}
	return nil
}

func listedName(zone, host string) (string, error) {
	relative := strings.ToLower(host)
	if relative == "" || relative == "@" {
		return zone, nil
	}
	if !relativeHost.MatchString(relative) {
		return "", ErrUnavailable
	}
	return relative + "." + zone, nil
}

func relativeName(zone, name, apex string) (string, error) {
	if zone == name {
		return apex, nil
	}
	if host, ok := strings.CutSuffix(name, "."+zone); ok && relativeHost.MatchString(host) {
		return host, nil
	}
	return "", ErrInvalid
}

func addressContent(kind, value string) (string, error) {
	ip, err := netip.ParseAddr(value)
	if err != nil || ip.Is4In6() || ip.Is4() != (kind == "A") {
		return "", ErrUnavailable
	}
	return ip.String(), nil
}

func rrRecord(name, kind, id, content string, ttl int) (Record, error) {
	r := Record{ID: id, Name: normalized(name), Type: kind, TTL: ttl, Content: content}
	switch kind {
	case "A", "AAAA":
		value, err := addressContent(kind, content)
		if err != nil {
			return Record{}, err
		}
		r.Content = value
	case "CNAME":
		r.Content = normalized(content)
	case "SRV":
		fields := strings.Fields(content)
		if len(fields) != 4 {
			return Record{}, ErrUnavailable
		}
		priority, pErr := strconv.ParseUint(fields[0], 10, 16)
		weight, wErr := strconv.ParseUint(fields[1], 10, 16)
		port, portErr := strconv.ParseUint(fields[2], 10, 16)
		if pErr != nil || wErr != nil || portErr != nil {
			return Record{}, ErrUnavailable
		}
		r.Content = ""
		r.Data = &SRV{uint16(priority), uint16(weight), uint16(port), normalized(fields[3])}
	}
	return r, nil
}

func rrContent(record Record) string {
	switch record.Type {
	case "CNAME":
		return record.Content + "."
	case "SRV":
		return strconv.Itoa(int(record.Data.Priority)) + " " + strconv.Itoa(int(record.Data.Weight)) + " " + strconv.Itoa(int(record.Data.Port)) + " " + record.Data.Target + "."
	default:
		return record.Content
	}
}

// Only an authenticated provider can supply pagination cursors; the next
// request still goes to the configured HTTPS origin and original resource.
func nextPage(endpoint, path, next string) (string, error) {
	if next == "" {
		return "", nil
	}
	u, err := url.Parse(next)
	base, _ := url.Parse(endpoint + path)
	if err != nil || u.User != nil || u.Fragment != "" {
		return "", ErrUnavailable
	}
	u = base.ResolveReference(u)
	if u.Scheme != base.Scheme || u.Host != base.Host || u.EscapedPath() != base.EscapedPath() || u.RawQuery == "" {
		return "", ErrUnavailable
	}
	resource, _, _ := strings.Cut(path, "?")
	return resource + "?" + u.RawQuery, nil
}

type readOnly struct{}

func (readOnly) Create(context.Context, Zone, Record) (Record, error) { return Record{}, ErrInvalid }
func (readOnly) Update(context.Context, Zone, Record, Record) error   { return ErrInvalid }
func (readOnly) Delete(context.Context, Zone, Record) error           { return ErrInvalid }
