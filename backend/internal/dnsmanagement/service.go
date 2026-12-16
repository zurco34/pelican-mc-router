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
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/zurco34/pelican-mc-router/internal/credentials"
)

type Service struct {
	db           *sql.DB
	vault        *credentials.Vault
	provider     ProviderFactory
	gate         chan struct{}
	mu           sync.Mutex
	blockedUntil time.Time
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
	Revision int64  `json:"revision"`
	Token    string `json:"api_token,omitempty"`
	Preview  string `json:"preview_token,omitempty"`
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

func New(db *sql.DB, vault *credentials.Vault, provider ProviderFactory) *Service {
	return &Service{db: db, vault: vault, provider: provider, gate: make(chan struct{}, 1)}
}

func (s *Service) load(ctx context.Context) (stored, error) {
	value := stored{Snapshot: Snapshot{Document: Document{Records: []Record{}}, State: "disabled", Available: s.vault != nil && s.provider != nil}}
	var data string
	var checked int64
	err := s.db.QueryRowContext(ctx, `SELECT revision,document,credential,ownership_marker,state,checked_at FROM dns_configuration WHERE singleton=1`).
		Scan(&value.Revision, &data, &value.ciphertext, &value.marker, &value.State, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	if json.Unmarshal([]byte(data), &value.Document) != nil {
		return value, ErrUnavailable
	}
	value.CredentialConfigured = value.ciphertext != ""
	if checked > 0 {
		at := time.Unix(checked, 0).UTC()
		value.CheckedAt = &at
	}
	return value, nil
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	value, err := s.load(ctx)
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

func (s *Service) providerFor(ctx context.Context, current stored, key string) (Provider, error) {
	if !current.Available {
		return nil, ErrUnavailable
	}
	s.mu.Lock()
	blocked := time.Now().Before(s.blockedUntil)
	s.mu.Unlock()
	if blocked {
		return nil, limitError{time.Minute}
	}
	if key != "" {
		if len(key) > 4096 || strings.TrimSpace(key) != key || strings.IndexFunc(key, unicode.IsControl) >= 0 {
			return nil, ErrInvalid
		}
		return s.provider(ctx, key)
	}
	raw, err := s.vault.Open("cloudflare:dns", current.ciphertext)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer clear(raw)
	return s.provider(ctx, string(raw))
}

func (s *Service) limit(err error) error {
	var rate limitError
	if errors.As(err, &rate) {
		s.mu.Lock()
		s.blockedUntil = time.Now().Add(rate.wait)
		s.mu.Unlock()
	}
	return err
}

func (s *Service) Test(ctx context.Context, token, zone string) ([]Zone, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	current, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	provider, err := s.providerFor(ctx, current, token)
	if err != nil {
		return nil, err
	}
	zones, err := provider.Zones(ctx)
	if err != nil {
		return nil, s.limit(err)
	}
	if zone != "" {
		if !providerID(zone) || !slices.ContainsFunc(zones, func(v Zone) bool { return v.ID == zone }) {
			return nil, ErrInvalid
		}
		if _, err := provider.Records(ctx, zone); err != nil {
			return nil, s.limit(err)
		}
	}
	return zones, nil
}

func (s *Service) ownership(ctx context.Context, zone string) (map[recordKey]string, error) {
	records := map[recordKey]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT name,kind,provider_id FROM dns_owned_records WHERE zone=?`, zone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k recordKey
		var id string
		if err := rows.Scan(&k.name, &k.kind, &id); err != nil {
			return nil, err
		}
		records[k] = id
	}
	return records, rows.Err()
}

func (s *Service) inspect(ctx context.Context, p Provider, doc Document, marker string) ([]Operation, error) {
	records, err := p.Records(ctx, doc.ZoneID)
	if err != nil {
		return nil, s.limit(err)
	}
	for i := range records {
		records[i].Name = normalized(records[i].Name)
	}
	owned, err := s.ownership(ctx, doc.ZoneID)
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
	if err := validDocument(&change.Document); err != nil {
		return Preview{}, err
	}
	current, err := s.load(ctx)
	if err != nil {
		return Preview{}, err
	}
	if current.Revision != change.Revision {
		return Preview{}, ErrConflict
	}
	result := Preview{Operations: []Operation{}}
	if current.ZoneID != "" && current.ZoneID != change.ZoneID {
		owned, err := s.ownership(ctx, current.ZoneID)
		if err != nil {
			return result, err
		}
		if len(owned) > 0 {
			return result, ErrConflict
		}
	}
	if change.Enabled || change.Token != "" {
		provider, err := s.providerFor(ctx, current, change.Token)
		if err != nil {
			return result, err
		}
		zones, err := provider.Zones(ctx)
		if err != nil {
			return result, s.limit(err)
		}
		if !slices.ContainsFunc(zones, func(z Zone) bool { return z.ID == change.ZoneID && normalized(z.Name) == change.ZoneName }) {
			return result, ErrInvalid
		}
		result.Operations, err = s.inspect(ctx, provider, change.Document, current.marker)
		if err != nil {
			return result, err
		}
		result.Conflict = slices.ContainsFunc(result.Operations, func(o Operation) bool { return o.Action == "conflict" })
	}
	key := change.Token
	confirmation := change.Preview
	change.Preview = ""
	if key != "" {
		change.Token = s.vault.PreviewBinding(key)
	}
	raw, _ := json.Marshal([]any{change, result.Operations})
	sum := sha256.Sum256(raw)
	result.Token = hex.EncodeToString(sum[:])
	if preview {
		return result, nil
	}
	if (change.Enabled || key != "") && (confirmation == "" || confirmation != result.Token) {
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
	if key != "" {
		raw := []byte(key)
		defer clear(raw)
		current.ciphertext, err = s.vault.Seal("cloudflare:dns", raw)
		if err != nil {
			return result, ErrUnavailable
		}
	}
	state := "disabled"
	if change.Enabled {
		state = "pending"
	}
	document, _ := json.Marshal(change.Document)
	_, err = s.db.ExecContext(ctx, `INSERT INTO dns_configuration
 (singleton,revision,document,credential,ownership_marker,state) VALUES(1,?,?,?,?,?)
 ON CONFLICT(singleton) DO UPDATE SET revision=excluded.revision,document=excluded.document,credential=excluded.credential,
 ownership_marker=excluded.ownership_marker,state=excluded.state,checked_at=0`, current.Revision+1, string(document), current.ciphertext, current.marker, state)
	return result, err
}

// Verify and persist the reviewed preview before the worker may perform writes.
func (s *Service) Save(ctx context.Context, change Change) error {
	_, err := s.Change(ctx, change, false)
	return err
}

func (s *Service) Reconcile(ctx context.Context) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.leave()
	current, err := s.load(ctx)
	if err != nil || !current.Enabled {
		return err
	}
	state := "matched"
	err = s.reconcile(ctx, current)
	if err != nil {
		state = "failed"
		if errors.Is(err, ErrConflict) {
			state = "conflict"
		}
		var rate limitError
		if errors.As(err, &rate) {
			state = "rate_limited"
		}
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, mark := s.db.ExecContext(finish, `UPDATE dns_configuration SET state=?,checked_at=? WHERE singleton=1`, state, time.Now().Unix())
	return errors.Join(err, mark)
}

func (s *Service) reconcile(ctx context.Context, current stored) error {
	provider, err := s.providerFor(ctx, current, "")
	if err != nil {
		return err
	}
	operations, err := s.inspect(ctx, provider, current.Document, current.marker)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(operations, func(op Operation) bool { return op.Action == "conflict" }) {
		return ErrConflict
	}
	for _, operation := range operations {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := operation.Record
		r.Comment = current.marker
		if r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME" {
			value := false
			r.Proxied = &value
		}
		zone := current.ZoneID
		switch operation.Action {
		case "create":
			if err := s.remember(ctx, zone, r, ""); err != nil {
				return err
			}
			saved, err := provider.Create(ctx, zone, r)
			if err != nil {
				return s.limit(err)
			}
			if normalized(saved.Name) != r.Name || saved.Type != r.Type || saved.Comment != current.marker || !providerID(saved.ID) {
				return ErrUnavailable
			}
			if err := s.remember(ctx, zone, r, saved.ID); err != nil {
				return err
			}
		case "match":
			if err := s.remember(ctx, zone, r, operation.Current.ID); err != nil {
				return err
			}
		case "update":
			if err := provider.Update(ctx, zone, operation.Current.ID, r); err != nil {
				return s.limit(err)
			}
			if err := s.remember(ctx, zone, r, operation.Current.ID); err != nil {
				return err
			}
		case "delete", "forget":
			if operation.Action == "delete" {
				if err := provider.Delete(ctx, zone, operation.Current.ID); err != nil {
					return s.limit(err)
				}
			}
			if _, err := s.db.ExecContext(ctx, `DELETE FROM dns_owned_records WHERE zone=? AND name=? AND kind=?`, zone, r.Name, r.Type); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) remember(ctx context.Context, zone string, r Record, id string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO dns_owned_records VALUES(?,?,?,?) ON CONFLICT(zone,name,kind) DO UPDATE SET provider_id=excluded.provider_id`, zone, r.Name, r.Type, id)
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
			bounded, cancel := context.WithTimeout(ctx, 35*time.Second)
			if err := s.Reconcile(bounded); err != nil && ctx.Err() == nil {
				log.Warn().Msg("DNS reconciliation incomplete")
			}
			cancel()
		}
	}
}
