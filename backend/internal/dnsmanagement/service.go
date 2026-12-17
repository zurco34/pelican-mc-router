// Package dnsmanagement plans and reconciles owned DNS records from saved policy.
package dnsmanagement

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
)

type Service struct {
	db             *sql.DB
	vault          *credentials.Vault
	providers      map[string]ProviderFactory
	gate           chan struct{}
	blockedUntil   map[string]time.Time
	backoff        map[string]time.Duration
	routes         RoutesSource
	dynamicAddress DynamicAddressSource
}

type Snapshot struct {
	Document
	Revision             int64      `json:"revision"`
	Available            bool       `json:"available"`
	CredentialConfigured bool       `json:"credential_configured"`
	State                string     `json:"state"`
	CheckedAt            *time.Time `json:"checked_at"`
}

type Change struct {
	Document
	Credential
	Revision int64  `json:"revision"`
	Preview  string `json:"preview_token,omitempty"`
}

type TestRequest struct {
	Credential
	Provider string `json:"provider,omitempty"`
	ZoneID   string `json:"zone_id"`
	Account  string `json:"account,omitempty"`
}

type Preview struct {
	Operations []Operation `json:"operations"`
	Token      string      `json:"preview_token"`
	Conflict   bool        `json:"conflict"`
}

type stored struct {
	Snapshot
	ciphertext, marker string
}

func New(db *sql.DB, vault *credentials.Vault, providers map[string]ProviderFactory) *Service {
	return &Service{db: db, vault: vault, providers: providers, gate: make(chan struct{}, 1), blockedUntil: make(map[string]time.Time), backoff: make(map[string]time.Duration)}
}

const defaultScope = "default"

func scopeID(id string) string {
	if id == "" {
		return defaultScope
	}
	return id
}

func validScope(id string) bool {
	if id == "" || id == defaultScope {
		return true
	}
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id && parsed != uuid.Nil
}

func (s *Service) load(ctx context.Context, scope string) (stored, error) {
	scope = scopeID(scope)
	value := stored{Snapshot: Snapshot{Document: Document{Scope: scope, Provider: Cloudflare, Records: []Record{}}, State: "disabled", Available: s.vault != nil && len(s.providers) > 0}}
	var data string
	var checked int64
	var account, provider string
	var enabled bool
	err := s.db.QueryRowContext(ctx, `SELECT d.revision,d.document,a.credential,d.ownership_marker,d.state,d.checked_at,a.id,a.provider,a.enabled
 FROM dns_scopes d JOIN dns_accounts a ON a.id=d.account WHERE d.id=?`, scope).
		Scan(&value.Revision, &data, &value.ciphertext, &value.marker, &value.State, &checked, &account, &provider, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	if json.Unmarshal([]byte(data), &value.Document) != nil || !validProvider(provider) {
		return value, ErrUnavailable
	}
	value.Scope, value.Provider, value.Account = scope, provider, account
	value.CredentialConfigured = value.ciphertext != ""
	if !enabled {
		value.State = "account_disabled"
	}
	if checked > 0 {
		at := time.Unix(checked, 0).UTC()
		value.CheckedAt = &at
	}
	return value, nil
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	return s.ScopeSnapshot(ctx, defaultScope)
}

func (s *Service) ScopeSnapshot(ctx context.Context, scope string) (Snapshot, error) {
	if !validScope(scope) {
		return Snapshot{}, ErrInvalid
	}
	value, err := s.load(ctx, scope)
	if err == nil && value.Revision == 0 && scopeID(scope) != defaultScope {
		err = ErrInvalid
	}
	return value.Snapshot, err
}

func (s *Service) enter(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) leave() { <-s.gate }

func credentialScope(account, provider string) string {
	if scopeID(account) == defaultScope && provider == Cloudflare {
		return "cloudflare:dns"
	}
	return provider + ":dns:" + scopeID(account)
}

func (s *Service) providerFor(ctx context.Context, current stored, name string, credential Credential) (Provider, error) {
	if !validProvider(name) || !validCredential(name, credential) {
		return nil, ErrInvalid
	}
	factory := s.providers[name]
	if s.vault == nil || factory == nil || current.State == "account_disabled" {
		return nil, ErrUnavailable
	}
	account := scopeID(current.Account)
	if retry := time.Until(s.blockedUntil[account]); retry > 0 {
		return nil, limitError{retry}
	}
	if credential != (Credential{}) {
		return factory(ctx, credential)
	}
	if name != current.Provider || current.ciphertext == "" {
		return nil, ErrUnavailable
	}
	raw, err := s.vault.Open(credentialScope(account, name), current.ciphertext)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer clear(raw)
	if account == defaultScope && name == Cloudflare {
		credential.Token = string(raw)
	} else if json.Unmarshal(raw, &credential) != nil {
		return nil, ErrUnavailable
	}
	if credential.Token == "" || !validCredential(name, credential) {
		return nil, ErrUnavailable
	}
	return factory(ctx, credential)
}

func validCredential(name string, c Credential) bool {
	if c == (Credential{}) {
		return true
	}
	valid := func(value string, maxLength int) bool {
		return value != "" && len(value) <= maxLength && strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) < 0
	}
	cap, ok := capability(name)
	if !ok || !valid(c.Token, 4096) {
		return false
	}
	if c.Session != "" && (name != Route53 || !valid(c.Session, 3000)) {
		return false
	}
	if cap.Secret != (c.Secret != "") || cap.Account != (c.User != "") || cap.ClientIP != (c.ClientIP != "") {
		return false
	}
	return (!cap.Secret || valid(c.Token, 512) && !strings.Contains(c.Token, ":") && valid(c.Secret, 512)) &&
		(!cap.Account || valid(c.User, 254)) && (!cap.ClientIP || valid(c.ClientIP, 45))
}

func (s *Service) seal(account, name string, credential Credential) (string, error) {
	if s.vault == nil {
		return "", ErrUnavailable
	}
	var raw []byte
	if account == defaultScope && name == Cloudflare {
		raw = []byte(credential.Token)
	} else {
		raw, _ = json.Marshal(credential)
	}
	defer clear(raw)
	if len(raw) > 4096 {
		return "", ErrInvalid
	}
	value, err := s.vault.Seal(credentialScope(account, name), raw)
	if err != nil {
		return "", ErrUnavailable
	}
	return value, nil
}

func (s *Service) limit(account string, err error) error {
	account = scopeID(account)
	if err == nil {
		delete(s.backoff, account)
		delete(s.blockedUntil, account)
		return nil
	}
	var rate limitError
	if errors.As(err, &rate) {
		wait := min(15*time.Minute, max(15*time.Second, s.backoff[account]*2, rate.wait))
		s.backoff[account] = wait
		s.blockedUntil[account] = time.Now().Add(wait)
	}
	return err
}

func (s *Service) Test(ctx context.Context, input TestRequest) ([]Zone, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	current, err := s.accountStored(ctx, input.Account)
	if err != nil {
		return nil, err
	}
	name := input.Provider
	if name == "" {
		name = current.Provider
	}
	provider, err := s.providerFor(ctx, current, name, input.Credential)
	if err != nil {
		return nil, err
	}
	zones, err := provider.Zones(ctx)
	if err != nil {
		return nil, s.limit(input.Account, err)
	}
	if input.ZoneID != "" {
		index := slices.IndexFunc(zones, func(v Zone) bool { return v.ID == input.ZoneID })
		if !validID(name, input.ZoneID) || index < 0 {
			return nil, ErrInvalid
		}
		if _, err := provider.Records(ctx, zones[index]); err != nil {
			return nil, s.limit(input.Account, err)
		}
	}
	if input.Credential == (Credential{}) && current.ciphertext != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE dns_accounts SET checked_at=? WHERE id=?`, time.Now().Unix(), current.Account); err != nil {
			return nil, err
		}
	}
	return zones, s.limit(input.Account, nil)
}

func (s *Service) ownership(ctx context.Context, doc Document) (map[recordKey]ownedRecord, error) {
	records := map[recordKey]ownedRecord{}
	rows, err := s.db.QueryContext(ctx, `SELECT name,kind,provider_id,fingerprint FROM dns_owned_records WHERE scope=?`, doc.Scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k recordKey
		var entry ownedRecord
		if err := rows.Scan(&k.name, &k.kind, &entry.id, &entry.fingerprint); err != nil {
			return nil, err
		}
		records[k] = entry
	}
	return records, rows.Err()
}

func (s *Service) inspect(ctx context.Context, p Provider, doc Document, marker string) ([]Operation, error) {
	records, err := p.Records(ctx, Zone{ID: doc.ZoneID, Name: doc.ZoneName})
	if err != nil {
		return nil, s.limit(doc.Account, err)
	}
	for i := range records {
		records[i].Name = normalized(records[i].Name)
		if records[i].Name != doc.ZoneName && !strings.HasSuffix(records[i].Name, "."+doc.ZoneName) {
			return nil, ErrUnavailable
		}
	}
	owned, err := s.ownership(ctx, doc)
	if err != nil {
		return nil, err
	}
	return plan(doc, records, owned, marker), nil
}

func (s *Service) Change(ctx context.Context, change Change, preview bool) (Preview, error) {
	if err := s.enter(ctx); err != nil {
		return Preview{}, err
	}
	defer s.leave()
	change.Scope = scopeID(change.Scope)
	change.Account = scopeID(change.Account)
	if err := validDocument(&change.Document); err != nil {
		return Preview{}, err
	}
	if !validCredential(change.Provider, change.Credential) {
		return Preview{}, ErrInvalid
	}
	current, err := s.load(ctx, change.Scope)
	if err != nil {
		return Preview{}, err
	}
	if current.Revision != change.Revision {
		return Preview{}, ErrConflict
	}
	result := Preview{Operations: []Operation{}}
	switching := current.Provider != change.Provider || current.Account != "" && current.Account != change.Account
	if current.ZoneID != "" && (switching || current.ZoneID != change.ZoneID) {
		owned, err := s.ownership(ctx, current.Document)
		if err != nil {
			return result, err
		}
		if len(owned) > 0 {
			return result, ErrConflict
		}
	}
	replacing := change.Credential != (Credential{})
	account, err := s.accountStored(ctx, change.Account)
	if err != nil {
		return result, err
	}
	legacy := change.Scope == defaultScope && change.Account == defaultScope
	if !legacy && (replacing || account.Provider != change.Provider) {
		return result, ErrInvalid
	}
	if legacy && account.Provider != change.Provider && !replacing {
		return result, ErrInvalid
	}
	if change.Default {
		var exists bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dns_scopes WHERE id<>? AND json_extract(document,'$.default_domain')=1)`, change.Scope).Scan(&exists); err != nil {
			return result, err
		}
		if exists {
			return result, ErrConflict
		}
	}
	if change.ZoneName != "" {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dns_scopes WHERE id<>? AND zone_name<>'' AND
 (zone_name=? OR substr(zone_name,-length(?)-1)='.'||? OR substr(?,-length(zone_name)-1)='.'||zone_name))`,
			change.Scope, change.ZoneName, change.ZoneName, change.ZoneName, change.ZoneName).Scan(&exists); err != nil {
			return result, err
		}
		if exists != 0 {
			return result, ErrConflict
		}
	}
	if change.ZoneID != "" && (change.Enabled || replacing || current.ZoneID != change.ZoneID || switching) {
		provider, err := s.providerFor(ctx, account, change.Provider, change.Credential)
		if err != nil {
			return result, err
		}
		zones, err := provider.Zones(ctx)
		if err != nil {
			return result, s.limit(change.Account, err)
		}
		if !slices.ContainsFunc(zones, func(z Zone) bool { return z.ID == change.ZoneID && normalized(z.Name) == change.ZoneName }) {
			return result, ErrInvalid
		}
		effective, _, err := s.expanded(ctx, change.Document)
		if err != nil {
			return result, err
		}
		result.Operations, err = s.inspect(ctx, provider, effective, current.marker)
		if err != nil {
			return result, err
		}
		result.Conflict = slices.ContainsFunc(result.Operations, func(o Operation) bool { return o.Action == "conflict" })
	}
	secret := change.Credential
	confirmation := change.Preview
	change.Preview = ""
	if replacing {
		data, _ := json.Marshal(secret)
		change.Credential = Credential{Token: s.vault.PreviewBinding(string(data))}
		clear(data)
	}
	raw, _ := json.Marshal([]any{change, account.Revision, result.Operations})
	sum := sha256.Sum256(raw)
	result.Token = hex.EncodeToString(sum[:])
	for i := range result.Operations {
		if before := result.Operations[i].Current; before != nil {
			before.Comment = ""
		}
	}
	if preview {
		return result, nil
	}
	if (change.Enabled || replacing) && (confirmation == "" || confirmation != result.Token) {
		return result, ErrConflict
	}
	if change.Enabled && result.Conflict {
		return result, ErrConflict
	}
	if current.marker == "" {
		marker, err := uuid.NewRandom()
		if err != nil {
			return result, err
		}
		current.marker = "pelican-mc-router:" + marker.String()
	}
	if replacing {
		account.ciphertext, err = s.seal(change.Account, change.Provider, secret)
		if err != nil {
			return result, err
		}
	}
	if legacy && replacing && change.ZoneID == "" {
		return result, ErrInvalid
	}
	state := "disabled"
	if change.Enabled {
		state = "pending"
	}
	document, _ := json.Marshal(change.Document)
	if current.Revision == 0 {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM dns_scopes`).Scan(&count); err != nil {
			return result, err
		}
		if count >= 32 {
			return result, ErrInvalid
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if legacy {
		abilities, _ := capability(change.Provider)
		if replacing {
			var other int
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dns_scopes WHERE account=? AND id<>?)`, defaultScope, defaultScope).Scan(&other); err != nil {
				return result, err
			}
			if other != 0 {
				return result, ErrConflict
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO dns_accounts (id,provider,label,credential) VALUES(?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET provider=excluded.provider,label=excluded.label,credential=excluded.credential,
 revision=dns_accounts.revision+1 WHERE excluded.credential<>dns_accounts.credential`,
			defaultScope, change.Provider, abilities.Name, account.ciphertext)
		if err != nil {
			return result, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO dns_scopes (id,account,zone_name,revision,document,ownership_marker,state) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET account=excluded.account,zone_name=excluded.zone_name,revision=excluded.revision,document=excluded.document,
 state=excluded.state,checked_at=0`, change.Scope, change.Account, change.ZoneName, current.Revision+1, string(document), current.marker, state)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// Verify and persist the reviewed preview before the worker may perform writes.
func (s *Service) Save(ctx context.Context, change Change) error {
	_, err := s.Change(ctx, change, false)
	return err
}

var ErrVerification = errors.New("awaiting confirmation of an acknowledged DNS change")

func (s *Service) Reconcile(ctx context.Context) error { return s.ReconcileScope(ctx, defaultScope) }

func (s *Service) ReconcileScope(ctx context.Context, scope string) error {
	if !validScope(scope) {
		return ErrInvalid
	}
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.leave()
	current, err := s.load(ctx, scope)
	if err != nil || !current.Enabled || current.State == "account_disabled" {
		return err
	}
	state := "matched"
	err = s.reconcile(ctx, current)
	if err != nil && current.State == "verification_pending" {
		err = errors.Join(ErrVerification, err)
	}
	if err != nil {
		state = "failed"
		if errors.Is(err, ErrConflict) {
			state = "conflict"
		}
		if errors.Is(err, ErrDiscovery) {
			state = "discovery_unavailable"
		}
		var rate limitError
		if errors.As(err, &rate) {
			state = "rate_limited"
		}
		if errors.Is(err, ErrVerification) {
			state = "verification_pending"
		}
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	mark := s.report(finish, current.Scope, current.Account, state)
	return errors.Join(err, mark)
}

func (s *Service) reconcile(ctx context.Context, current stored) error {
	provider, err := s.providerFor(ctx, current, current.Provider, Credential{})
	if err != nil {
		return err
	}
	effective, _, err := s.expanded(ctx, current.Document)
	if err != nil {
		return err
	}
	operations, err := s.inspect(ctx, provider, effective, current.marker)
	if err != nil {
		if current.State == "verification_pending" {
			return errors.Join(ErrVerification, err)
		}
		return err
	}
	if current.State == "verification_pending" {
		return s.verify(ctx, current, operations)
	}
	if slices.ContainsFunc(operations, func(op Operation) bool { return op.Action == "conflict" }) {
		return ErrConflict
	}
	wrote := false
	for _, operation := range operations {
		if err := ctx.Err(); err != nil {
			if wrote {
				return errors.Join(ErrVerification, err)
			}
			return err
		}
		if operation.Action == "match" {
			if err := s.confirm(ctx, current.Scope, *operation.Current, operation.Current.ID); err != nil {
				return err
			}
			continue
		}
		if operation.Action == "forget" {
			if err := s.forget(ctx, current.Scope, operation.Record); err != nil {
				return err
			}
			continue
		}
		if err := s.mutate(ctx, provider, current, operation); err != nil {
			return err
		}
		wrote = true
	}
	if wrote {
		observed, err := s.inspect(ctx, provider, effective, current.marker)
		if err != nil {
			return errors.Join(ErrVerification, err)
		}
		return s.verify(ctx, current, observed)
	}
	return s.limit(current.Account, nil)
}

func (s *Service) mutate(ctx context.Context, provider Provider, current stored, op Operation) error {
	r := op.Record
	if current.Provider == Cloudflare || current.Provider == AzureDNS {
		r.Comment = current.marker
	}
	if current.Provider == Cloudflare && (r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME") {
		value := false
		r.Proxied = &value
	}
	zone := Zone{ID: current.ZoneID, Name: current.ZoneName}
	var err error
	switch op.Action {
	case "create":
		if err := s.remember(ctx, current.Scope, r, ""); err != nil {
			return err
		}
		var saved Record
		saved, err = provider.Create(ctx, zone, r)
		if err == nil {
			if normalized(saved.Name) != r.Name || saved.Type != r.Type || current.Provider == Cloudflare && saved.Comment != current.marker ||
				!recordID(current.Provider, saved.ID) || !sameRecord(saved, r) {
				err = ErrUnavailable
			} else {
				err = s.confirm(ctx, current.Scope, saved, saved.ID)
			}
		}
	case "update":
		err = provider.Update(ctx, zone, *op.Current, r)
		if err == nil {
			err = s.confirm(ctx, current.Scope, r, op.Current.ID)
		}
	case "delete":
		err = provider.Delete(ctx, zone, *op.Current)
	}
	outcome := op.Action + "_accepted"
	if err != nil {
		outcome = op.Action + "_failed"
	}
	audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, auditErr := s.db.ExecContext(audit, `INSERT INTO dns_activity (scope,outcome,happened_at) VALUES(?,?,?)`, current.Scope, outcome, time.Now().Unix())
	return errors.Join(s.limit(current.Account, err), auditErr)
}

func (s *Service) verify(ctx context.Context, current stored, operations []Operation) error {
	pending := false
	for _, op := range operations {
		switch op.Action {
		case "match":
			if err := s.confirm(ctx, current.Scope, *op.Current, op.Current.ID); err != nil {
				return errors.Join(ErrVerification, err)
			}
		case "forget":
			if err := s.forget(ctx, current.Scope, op.Record); err != nil {
				return errors.Join(ErrVerification, err)
			}
		default:
			pending = true
		}
	}
	if pending {
		return ErrVerification
	}
	return s.limit(current.Account, nil)
}

func (s *Service) forget(ctx context.Context, scope string, r Record) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM dns_owned_records WHERE scope=? AND name=? AND kind=?`, scope, r.Name, r.Type)
	return err
}

func (s *Service) confirm(ctx context.Context, scope string, r Record, id string) error {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	return s.remember(finish, scope, r, id)
}

func (s *Service) remember(ctx context.Context, scope string, r Record, id string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO dns_owned_records (scope,name,kind,provider_id,fingerprint) VALUES(?,?,?,?,?)
 ON CONFLICT(scope,name,kind) DO UPDATE SET provider_id=excluded.provider_id,fingerprint=excluded.fingerprint`, scope, r.Name, r.Type, id, recordFingerprint(r))
	return err
}

func (s *Service) Serve(ctx context.Context) error {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			scopes, err := s.Scopes(ctx)
			if err != nil {
				log.Warn().Msg("DNS scopes unavailable")
				continue
			}
			for _, scope := range scopes {
				if ctx.Err() != nil {
					return nil
				}
				if !scope.Enabled || scope.State == "account_disabled" {
					continue
				}
				bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
				err := s.ReconcileScope(bounded, scope.Scope)
				cancel()
				if err != nil && ctx.Err() == nil {
					log.Warn().Msg("DNS reconciliation incomplete")
				}
			}
		}
	}
}
