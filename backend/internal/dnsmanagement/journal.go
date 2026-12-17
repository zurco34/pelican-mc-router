package dnsmanagement

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"
)

type pendingOperation struct {
	recordKey
	action       string
	id           string
	fingerprint  string
	acknowledged bool
	before       *Record
	after        *Record
}

func (s *Service) pending(ctx context.Context, scope string) ([]pendingOperation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name,kind,action,provider_id,fingerprint,acknowledged,before_record,after_record
 FROM dns_pending_operations WHERE scope=? ORDER BY name,kind`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []pendingOperation
	for rows.Next() {
		var op pendingOperation
		var before, after string
		if err := rows.Scan(&op.name, &op.kind, &op.action, &op.id, &op.fingerprint, &op.acknowledged, &before, &after); err != nil {
			return nil, err
		}
		if before != "" && json.Unmarshal([]byte(before), &op.before) != nil ||
			after != "" && json.Unmarshal([]byte(after), &op.after) != nil {
			return nil, ErrUnavailable
		}
		result = append(result, op)
	}
	return result, rows.Err()
}

func recordJSON(record *Record) string {
	if record == nil {
		return ""
	}
	raw, _ := json.Marshal(record)
	return string(raw)
}

func (s *Service) beginOperation(ctx context.Context, current stored, op pendingOperation) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := tx.ExecContext(ctx, `INSERT INTO dns_pending_operations
 (scope,name,kind,action,before_record,after_record,provider_id)
 SELECT ?,?,?,?,?,?,? WHERE (SELECT count(*) FROM dns_pending_operations WHERE scope=?) < ?`,
		current.Scope, op.name, op.kind, op.action, recordJSON(op.before), recordJSON(op.after), op.id, current.Scope, maxRecordLimit)
	if err := changedOne(row, err); err != nil {
		return err
	}
	if err := recordActivity(ctx, tx, current, op, "submitted"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) finishSubmission(ctx context.Context, current stored, op pendingOperation, writeErr error) error {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(finish, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result := "uncertain"
	var rate limitError
	if writeErr == nil {
		result = "accepted"
		if _, err := tx.ExecContext(finish, `UPDATE dns_pending_operations SET acknowledged=1,provider_id=?
 WHERE scope=? AND name=? AND kind=?`, op.id, current.Scope, op.name, op.kind); err != nil {
			return err
		}
	} else if errors.Is(writeErr, ErrConflict) || errors.Is(writeErr, ErrInvalid) || errors.As(writeErr, &rate) {
		// A provider precondition rejection or local validation failure
		// is definitive. Leave the next plan free to inspect fresh state.
		result = "rejected"
		if _, err := tx.ExecContext(finish, `DELETE FROM dns_pending_operations WHERE scope=? AND name=? AND kind=?`, current.Scope, op.name, op.kind); err != nil {
			return err
		}
	}
	if err := recordActivity(finish, tx, current, op, result); err != nil {
		return err
	}
	return tx.Commit()
}

func (op pendingOperation) verified(current stored, observed []Record) (bool, *Record) {
	var found *Record
	for i := range observed {
		actual := &observed[i]
		if key(*actual) != op.recordKey {
			if op.id != "" && actual.ID == op.id {
				return false, nil
			}
			continue
		}
		if op.action == "delete" && actual.ID != op.id {
			continue
		}
		if found != nil {
			return false, nil
		}
		found = actual
	}
	if op.action == "delete" {
		return found == nil, nil
	}
	if found == nil || found.protected || !recordID(current.Provider, found.ID) {
		return false, nil
	}
	if current.Provider == Cloudflare || current.Provider == AzureDNS {
		if current.marker == "" || found.Comment != current.marker {
			return false, nil
		}
	}
	if op.id == "" {
		if current.Provider != Cloudflare {
			return false, nil
		}
	} else if found.ID != op.id || !op.acknowledged && current.Provider != Cloudflare {
		return false, nil
	}
	if op.action == "legacy" {
		return op.fingerprint != "" && recordFingerprint(*found) == op.fingerprint, found
	}
	return op.after != nil && sameRecord(*found, *op.after), found
}

func (s *Service) settle(ctx context.Context, current stored, observed []Record, pending []pendingOperation) ([]pendingOperation, error) {
	var unresolved []pendingOperation
	for _, op := range pending {
		ok, actual := op.verified(current, observed)
		if !ok {
			unresolved = append(unresolved, op)
			continue
		}
		if err := s.resolveOperation(ctx, current, op, actual, "verified"); err != nil {
			return nil, err
		}
	}
	return unresolved, nil
}

func (s *Service) resolveOperation(ctx context.Context, current stored, op pendingOperation, actual *Record, result string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if actual != nil {
		_, err = tx.ExecContext(ctx, rememberOwnership, current.Scope, actual.Name, actual.Type, actual.ID, recordFingerprint(*actual))
	} else if op.action == "delete" && result == "verified" || result == "cleared" {
		_, err = tx.ExecContext(ctx, `DELETE FROM dns_owned_records WHERE scope=? AND name=? AND kind=?`, current.Scope, op.name, op.kind)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dns_pending_operations WHERE scope=? AND name=? AND kind=?`, current.Scope, op.name, op.kind); err != nil {
		return err
	}
	if err := recordActivity(ctx, tx, current, op, result); err != nil {
		return err
	}
	return tx.Commit()
}

type activityRecord struct {
	Content string `json:"content,omitempty"`
	TTL     int    `json:"ttl"`
	Data    *SRV   `json:"data,omitempty"`
}

// Keep DNS values only for supported types and validate provider-supplied
// values before putting them into durable history.
func auditValue(record *Record) string {
	if record == nil {
		return ""
	}
	clean := activityRecord{TTL: record.TTL}
	switch record.Type {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(record.Content)
		if err != nil || ip.Zone() != "" {
			return ""
		}
		clean.Content = ip.String()
	case "CNAME":
		if !auditHostname(record.Content) {
			return ""
		}
		clean.Content = normalized(record.Content)
	case "SRV":
		if record.Data == nil || !auditHostname(record.Data.Target) {
			return ""
		}
		clean.Data = record.Data
	default:
		return ""
	}
	raw, _ := json.Marshal(clean)
	return string(raw)
}

func auditHostname(value string) bool {
	name := normalized(value)
	return name != "" && len(name) <= 253 && relativeHost.MatchString(name) && !strings.ContainsAny(name, "_*")
}

func recordActivity(ctx context.Context, tx *sql.Tx, current stored, op pendingOperation, result string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO dns_activity
 (scope,outcome,happened_at,provider,hostname,record_type,operation,before_value,after_value)
 VALUES(?,?,?,?,?,?,?,?,?)`, current.Scope, op.action+"_"+result, time.Now().Unix(), current.Provider,
		op.name, op.kind, op.action, auditValue(op.before), auditValue(op.after))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, trimActivity)
	return err
}

const trimActivity = `DELETE FROM dns_activity WHERE sequence <= (SELECT max(sequence)-256 FROM dns_activity)`

func pendingResult(pending []pendingOperation) error {
	var result error
	for _, op := range pending {
		if !op.acknowledged {
			return ErrConflict
		}
		result = ErrVerification
	}
	return result
}

func pendingForName(pending []pendingOperation, name string) bool {
	for _, op := range pending {
		if op.name == name {
			return true
		}
	}
	return false
}

func (s *Service) hasOwnership(ctx context.Context, scope string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dns_owned_records WHERE scope=?
 UNION ALL SELECT 1 FROM dns_pending_operations WHERE scope=?)`, scope, scope).Scan(&exists)
	return exists, err
}

// ClearOperation releases a journal entry after an operator has independently
// checked the provider. A fresh read must show either an absent, undesired
// record or the exact prior owned record in a paused zone.
func (s *Service) ClearOperation(ctx context.Context, scope, hostname, kind string, revision int64) error {
	if !validScope(scope) || hostname != normalized(hostname) || !slices.Contains(dnsRecordTypes(), kind) {
		return ErrInvalid
	}
	current, unlock, err := s.lockScope(ctx, scope)
	if err != nil {
		return err
	}
	defer unlock()
	if current.Revision != revision || current.ZoneID == "" {
		return ErrConflict
	}
	ops, err := s.pending(ctx, current.Scope)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if op.name != hostname || op.kind != kind {
			continue
		}
		provider, err := s.providerFor(ctx, current, current.Provider, Credential{})
		if err != nil {
			return err
		}
		observed, err := s.observe(ctx, provider, current.Document)
		if err != nil {
			return err
		}
		owned, err := s.ownership(ctx, current.Document)
		if err != nil {
			return err
		}
		mode := recoveryMode(current, op, observed, owned)
		if mode == "" {
			return ErrConflict
		}
		if mode == "cleared" {
			document := current.Document
			document.Enabled = true
			effective, _, err := s.expanded(ctx, document)
			if err != nil {
				return err
			}
			for _, desired := range effective.Records {
				if desired.Name == hostname {
					return ErrConflict
				}
			}
		}
		return s.resolveOperation(ctx, current, op, nil, mode)
	}
	return ErrConflict
}

func recoveryMode(current stored, op pendingOperation, observed []Record, owned map[recordKey]ownedRecord) string {
	present := false
	for _, entry := range observed {
		if op.id != "" && entry.ID == op.id && key(entry) != op.recordKey {
			return ""
		}
		if entry.Name != op.name {
			continue
		}
		if present || current.Enabled || op.before == nil || key(entry) != op.recordKey ||
			entry.ID != op.before.ID || recordFingerprint(entry) != recordFingerprint(*op.before) {
			return ""
		}
		ownership, tracked := owned[op.recordKey]
		if !tracked || !owns(current.Provider, entry, ownership, current.marker) {
			return ""
		}
		present = true
	}
	if present {
		return "preserved"
	}
	return "cleared"
}
