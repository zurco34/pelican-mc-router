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
	CanClear bool   `json:"can_clear,omitempty"`
}

func (s *Service) Records(ctx context.Context, scope string) ([]RecordView, error) {
	if !validScope(scope) {
		return nil, ErrInvalid
	}
	current, unlock, err := s.lockScope(ctx, scope)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if current.ZoneID == "" {
		return []RecordView{}, nil
	}
	provider, err := s.providerFor(ctx, current, current.Provider, Credential{})
	if err != nil {
		return nil, err
	}
	observed, err := s.observe(ctx, provider, current.Document)
	if err != nil {
		return nil, err
	}
	pending, err := s.pending(ctx, current.Scope)
	if err != nil {
		return nil, err
	}
	waiting := make(map[recordKey]pendingOperation, len(pending))
	for _, op := range pending {
		waiting[op.recordKey] = op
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
		canClear := false
		if op, exists := waiting[k]; exists {
			status = operationStatus(op)
			canClear = recoveryMode(current, op, observed, owned) == "preserved"
			delete(waiting, k)
		}
		delete(desired, k)
		result = append(result, RecordView{Record: publicRecord(actual), Status: status, ServerID: servers[k], CanClear: canClear})
	}
	for _, row := range desired {
		status := "missing"
		if entry, tracked := owned[key(row)]; tracked && entry.id == "" {
			status = "uncertain"
		}
		if op, exists := waiting[key(row)]; exists {
			status = operationStatus(op)
			delete(waiting, key(row))
		}
		result = append(result, RecordView{Record: publicRecord(row), Status: status, ServerID: servers[key(row)]})
	}
	for _, op := range waiting {
		record := Record{Name: op.name, Type: op.kind}
		if op.after != nil {
			record = *op.after
		} else if op.before != nil {
			record = *op.before
		}
		canClear := automationErr == nil && names[op.name] == "" && recoveryMode(current, op, observed, owned) == "cleared"
		result = append(result, RecordView{Record: publicRecord(record), Status: operationStatus(op), CanClear: canClear})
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

func operationStatus(op pendingOperation) string {
	if op.acknowledged {
		return "verification_pending"
	}
	return "uncertain"
}
