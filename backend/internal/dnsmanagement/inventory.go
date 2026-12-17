package dnsmanagement

import (
	"context"
	"slices"
	"strings"
)

type RecordView struct {
	Record
	Status   string `json:"status"`
	ServerID string `json:"server_id,omitempty"`
}

func (s *Service) Records(ctx context.Context, scope string) ([]RecordView, error) {
	if !validScope(scope) {
		return nil, ErrInvalid
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	current, err := s.load(ctx, scope)
	if err != nil {
		return nil, err
	}
	if current.ZoneID == "" {
		return []RecordView{}, nil
	}
	provider, err := s.providerFor(ctx, current, current.Provider, Credential{})
	if err != nil {
		return nil, err
	}
	observed, err := provider.Records(ctx, Zone{ID: current.ZoneID, Name: current.ZoneName})
	if err != nil {
		return nil, s.limit(current.Account, err)
	}
	owned, err := s.ownership(ctx, current.Document)
	if err != nil {
		return nil, err
	}
	effective, servers, automationErr := s.expanded(ctx, current.Document)
	if automationErr != nil {
		effective = current.Document
	}
	desired := map[recordKey]Record{}
	names := map[string]string{}
	for _, row := range effective.Records {
		desired[key(row)] = row
		names[row.Name] = row.Type
	}
	result := make([]RecordView, 0, len(observed)+len(desired))
	for _, actual := range observed {
		actual.Name = normalized(actual.Name)
		k := key(actual)
		status := "unmanaged"
		wanted, expected := desired[k]
		if actual.Name != current.ZoneName && !strings.HasSuffix(actual.Name, "."+current.ZoneName) {
			return nil, ErrUnavailable
		}
		if row, tracked := owned[k]; tracked && owns(current.Provider, actual, row, current.marker) {
			status = "managed"
			if !expected {
				status = "pending_cleanup"
				if automationErr != nil {
					status = "verification_pending"
				}
			} else if !sameRecord(actual, wanted) {
				status = "drift"
			}
		} else if tracked || expected || (names[actual.Name] != "" && (names[actual.Name] == "CNAME" || actual.Type == "CNAME")) {
			status = "conflict"
		} else if actual.protected || actual.Type == "CNAME" || actual.Name == "*."+current.ZoneName {
			status = "external"
		}
		delete(desired, k)
		result = append(result, RecordView{Record: publicRecord(actual), Status: status, ServerID: servers[k]})
	}
	for _, row := range desired {
		status := "missing"
		if entry, tracked := owned[key(row)]; tracked && entry.id == "" {
			status = "uncertain"
		}
		result = append(result, RecordView{Record: publicRecord(row), Status: status, ServerID: servers[key(row)]})
	}
	slices.SortStableFunc(result, func(a, b RecordView) int {
		if order := strings.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return strings.Compare(a.Type, b.Type)
	})
	return result, nil
}

func publicRecord(r Record) Record {
	r.ID, r.Comment, r.Proxied = "", "", nil
	switch r.Type {
	case "A", "AAAA", "CNAME", "SRV":
	default:
		r.Content, r.Data = "", nil
	}
	return r
}
