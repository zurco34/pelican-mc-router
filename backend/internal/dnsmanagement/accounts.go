package dnsmanagement

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

type Account struct {
	ID                   string     `json:"id"`
	Provider             string     `json:"provider"`
	Label                string     `json:"label"`
	Enabled              bool       `json:"enabled"`
	Revision             int64      `json:"revision"`
	CredentialConfigured bool       `json:"credential_configured"`
	CheckedAt            *time.Time `json:"checked_at"`
}

type AccountChange struct {
	ID       string `json:"id,omitempty"`
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Enabled  bool   `json:"enabled"`
	Revision int64  `json:"revision"`
	Credential
}

type Activity struct {
	Provider  string          `json:"provider,omitempty"`
	Hostname  string          `json:"hostname,omitempty"`
	Type      string          `json:"record_type,omitempty"`
	Operation string          `json:"operation,omitempty"`
	Before    json.RawMessage `json:"before,omitempty"`
	After     json.RawMessage `json:"after,omitempty"`
	Scope     string          `json:"scope"`
	Outcome   string          `json:"outcome"`
	CheckedAt time.Time       `json:"checked_at"`
}

func (s *Service) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,provider,label,enabled,revision,credential<>'',checked_at FROM dns_accounts ORDER BY label,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Account{}
	for rows.Next() {
		var item Account
		var checked int64
		if err := rows.Scan(&item.ID, &item.Provider, &item.Label, &item.Enabled, &item.Revision, &item.CredentialConfigured, &checked); err != nil {
			return nil, err
		}
		if checked > 0 {
			at := time.Unix(checked, 0).UTC()
			item.CheckedAt = &at
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Service) accountStored(ctx context.Context, account string) (stored, error) {
	if !validScope(account) {
		return stored{}, ErrInvalid
	}
	account = scopeID(account)
	var current stored
	current.Provider, current.Account = Cloudflare, account
	var enabled bool
	err := s.db.QueryRowContext(ctx, `SELECT provider,enabled,revision,credential FROM dns_accounts WHERE id=?`, account).
		Scan(&current.Provider, &enabled, &current.Revision, &current.ciphertext)
	if errors.Is(err, sql.ErrNoRows) && account == defaultScope {
		return current, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return current, ErrInvalid
	}
	if !enabled {
		current.State = "account_disabled"
	}
	return current, err
}

func (s *Service) SaveAccount(ctx context.Context, change AccountChange) (Account, error) {
	change.Label = strings.TrimSpace(change.Label)
	if !validProvider(change.Provider) || !validCredential(change.Provider, change.Credential) ||
		!validScope(change.ID) || change.Label == "" || len(change.Label) > 80 || strings.IndexFunc(change.Label, unicode.IsControl) >= 0 {
		return Account{}, ErrInvalid
	}
	creating := change.ID == ""
	accountKey := change.ID
	if creating {
		accountKey = "new:" + change.Provider
	}
	unlock, err := s.lockAccounts(ctx, accountKey)
	if err != nil {
		return Account{}, err
	}
	defer unlock()
	var current stored
	if creating {
		if change.Revision != 0 || change.Credential == (Credential{}) {
			return Account{}, ErrInvalid
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return Account{}, err
		}
		change.ID = id.String()
		current.Account = accountKey
	} else {
		var err error
		current, err = s.accountStored(ctx, change.ID)
		if err != nil {
			return Account{}, err
		}
		if current.Revision != change.Revision || current.Provider != change.Provider || current.ciphertext == "" {
			return Account{}, ErrConflict
		}
	}

	var checked int64
	if change.Credential != (Credential{}) || change.Enabled && current.State == "account_disabled" {
		current.State = ""
		provider, err := s.providerFor(ctx, current, change.Provider, change.Credential)
		if err != nil {
			return Account{}, err
		}
		zones, err := provider.Zones(ctx)
		if err != nil {
			return Account{}, s.limit(current.Account, err)
		}
		scopes, err := s.Scopes(ctx)
		if err != nil {
			return Account{}, err
		}
		for _, scope := range scopes {
			if scope.Account != change.ID || scope.ZoneID == "" {
				continue
			}
			if !slices.ContainsFunc(zones, func(z Zone) bool { return z.ID == scope.ZoneID && normalized(z.Name) == scope.ZoneName }) {
				return Account{}, ErrUnavailable
			}
			if _, err := provider.Records(ctx, Zone{ID: scope.ZoneID, Name: scope.ZoneName}); err != nil {
				return Account{}, s.limit(current.Account, err)
			}
		}
		checked = time.Now().Unix()
		s.limit(current.Account, nil)
	}
	if change.Credential != (Credential{}) {
		var err error
		current.ciphertext, err = s.seal(change.ID, change.Provider, change.Credential)
		if err != nil {
			return Account{}, err
		}
	}
	if err := s.lockSettings(ctx); err != nil {
		return Account{}, err
	}
	defer s.unlockSettings()
	if creating {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM dns_accounts`).Scan(&count); err != nil {
			return Account{}, err
		}
		if count >= 16 {
			return Account{}, ErrInvalid
		}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO dns_accounts (id,provider,label,credential,enabled,revision,checked_at) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET label=excluded.label,credential=excluded.credential,enabled=excluded.enabled,revision=excluded.revision,
 checked_at=max(dns_accounts.checked_at,excluded.checked_at)`,
		change.ID, change.Provider, change.Label, current.ciphertext, change.Enabled, change.Revision+1, checked)
	if err != nil {
		return Account{}, err
	}
	accounts, err := s.Accounts(ctx)
	if err != nil {
		return Account{}, err
	}
	for _, account := range accounts {
		if account.ID == change.ID {
			return account, nil
		}
	}
	return Account{}, ErrUnavailable
}

func (s *Service) RemoveAccount(ctx context.Context, id string, revision int64) error {
	if !validScope(id) || id == "" || id == defaultScope {
		return ErrInvalid
	}
	unlock, err := s.lockAccounts(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	result, err := s.db.ExecContext(ctx, `DELETE FROM dns_accounts WHERE id=? AND revision=? AND
 NOT EXISTS(SELECT 1 FROM dns_scopes WHERE account=?)`, id, revision, id)
	if err := changedOne(result, err); err != nil {
		return err
	}
	s.limit(id, nil)
	return nil
}

func (s *Service) RemoveScope(ctx context.Context, id string, revision int64) error {
	if !validScope(id) || id == "" || id == defaultScope {
		return ErrInvalid
	}
	_, unlock, err := s.lockScope(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.lockSettings(ctx); err != nil {
		return err
	}
	defer s.unlockSettings()
	result, err := s.db.ExecContext(ctx, `DELETE FROM dns_scopes WHERE id=? AND revision=? AND state='disabled' AND
 NOT EXISTS(SELECT 1 FROM dns_owned_records WHERE scope=?) AND
 NOT EXISTS(SELECT 1 FROM dns_pending_operations WHERE scope=?)`, id, revision, id, id)
	return changedOne(result, err)
}

func changedOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Service) Scopes(ctx context.Context) ([]Snapshot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM dns_scopes ORDER BY zone_name,id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	scopes := make([]Snapshot, 0, len(ids))
	for _, id := range ids {
		row, err := s.load(ctx, id)
		if err != nil {
			return nil, err
		}
		if row.Revision > 0 {
			scopes = append(scopes, row.Snapshot)
		}
	}
	return scopes, nil
}

func (s *Service) report(ctx context.Context, scope, account, state string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `UPDATE dns_scopes SET state=?,checked_at=? WHERE id=?`, state, at, scope); err != nil {
		return err
	}
	if state == "matched" {
		if _, err := tx.ExecContext(ctx, `UPDATE dns_accounts SET checked_at=? WHERE id=?`, at, account); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO dns_activity (scope,outcome,happened_at) VALUES(?,?,?)`, scope, state, at); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, trimActivity); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Activity(ctx context.Context) ([]Activity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT scope,outcome,happened_at,provider,hostname,record_type,operation,before_value,after_value
 FROM dns_activity ORDER BY sequence DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Activity{}
	for rows.Next() {
		var item Activity
		var at int64
		var before, after string
		if err := rows.Scan(&item.Scope, &item.Outcome, &at, &item.Provider, &item.Hostname, &item.Type, &item.Operation, &before, &after); err != nil {
			return nil, err
		}
		item.CheckedAt = time.Unix(at, 0).UTC()
		item.Before, item.After = json.RawMessage(before), json.RawMessage(after)
		result = append(result, item)
	}
	return result, rows.Err()
}
