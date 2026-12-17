// Package panels persists additional Pelican connections and their discovery rules.
package panels

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/discovery"
)

const MaxAdditional = 4

var ErrConflict = errors.New("panel revision conflict")
var ErrNotFound = errors.New("panel not found")
var ErrInUse = errors.New("panel is referenced by a manual registration")

type Connection struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	URL        string                  `json:"url"`
	BaseDomain string                  `json:"base_domain"`
	Enabled    bool                    `json:"enabled"`
	Revision   int64                   `json:"revision"`
	Discovery  discovery.Configuration `json:"discovery"`
	Ciphertext string                  `json:"-"`
}

type Change struct {
	Connection
	APIKey string `json:"api_key,omitempty"`
}

type View struct {
	Connection
	Status                string    `json:"status"`
	Reason                string    `json:"reason,omitempty"`
	LastAttemptAt         time.Time `json:"last_attempt_at"`
	LastCompleteDiscovery time.Time `json:"last_complete_discovery"`
	CredentialsConfigured bool      `json:"credentials_configured"`
}

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

type reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) List(ctx context.Context) ([]Connection, error) { return List(ctx, s.db) }

func List(ctx context.Context, db reader) ([]Connection, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, name, url, base_domain, enabled, revision, discovery, credential FROM pelican_panels ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Connection{}
	for rows.Next() {
		var c Connection
		var configuration string
		err := rows.Scan(&c.ID, &c.Name, &c.URL, &c.BaseDomain, &c.Enabled, &c.Revision, &configuration, &c.Ciphertext)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(configuration), &c.Discovery); err != nil {
			return nil, errors.New("decode panel discovery configuration")
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

func (s *Store) Change(ctx context.Context, c Connection, remove bool, finish func(*sql.Tx) error) (Connection, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Connection{}, err
	}
	defer func() { _ = tx.Rollback() }()
	raw, err := json.Marshal(c.Discovery)
	if err != nil {
		return Connection{}, err
	}
	before := c.Revision
	c.Revision++
	var result sql.Result
	switch {
	case remove:
		result, err = tx.ExecContext(ctx, "DELETE FROM pelican_panels WHERE id=? AND revision=?", c.ID, before)
	case before == 0:
		result, err = tx.ExecContext(ctx, "INSERT INTO pelican_panels(id,name,url,base_domain,enabled,revision,discovery,credential) VALUES(?,?,?,?,?,?,?,?)",
			c.ID, c.Name, c.URL, c.BaseDomain, c.Enabled, c.Revision, string(raw), c.Ciphertext)
	default:
		result, err = tx.ExecContext(ctx, "UPDATE pelican_panels SET name=?,url=?,base_domain=?,enabled=?,revision=?,discovery=?,credential=? WHERE id=? AND revision=?",
			c.Name, c.URL, c.BaseDomain, c.Enabled, c.Revision, string(raw), c.Ciphertext, c.ID, before)
	}
	if err != nil {
		return Connection{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return Connection{}, err
	}
	if count != 1 {
		return Connection{}, ErrConflict
	}
	if err := finish(tx); err != nil {
		return Connection{}, err
	}
	return c, tx.Commit()
}
