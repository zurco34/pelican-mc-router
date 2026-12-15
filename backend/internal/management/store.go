package management

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type Store struct {
	db       *sql.DB
	defaults Options
}

func NewStore(db *sql.DB, defaults Options) *Store {
	defaults.Monitoring.ExpectedProxyIPs = append([]string{}, defaults.Monitoring.ExpectedProxyIPs...)
	return &Store{db: db, defaults: defaults}
}
func (s *Store) Load(ctx context.Context) (Options, int64, string, time.Time, error) {
	var raw sql.NullString
	var revision int64
	var state, at string
	err := s.db.QueryRowContext(ctx, "SELECT options,revision,state,changed_at FROM management_configuration WHERE singleton=1").Scan(&raw, &revision, &state, &at)
	if err != nil {
		return Options{}, 0, "", time.Time{}, err
	}
	options := s.defaults
	if raw.Valid {
		if err := json.Unmarshal([]byte(raw.String), &options); err != nil {
			return Options{}, 0, "", time.Time{}, errors.New("decode operational configuration")
		}
	}
	options.Monitoring.ExpectedProxyIPs = append([]string{}, options.Monitoring.ExpectedProxyIPs...)
	stamp, err := time.Parse(time.RFC3339Nano, at)
	return options, revision, state, stamp, err
}
func (s *Store) Mark(ctx context.Context, state string) error {
	if state != "pending" && state != "failed" {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revision int64
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM management_configuration WHERE singleton=1").Scan(&revision); err != nil {
		return err
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, "UPDATE management_configuration SET state=?,changed_at=? WHERE singleton=1", state, at); err != nil {
		return err
	}
	if err := appendEvent(ctx, tx, at, revision+1, state); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Commit(ctx context.Context, options Options, expected int64, persist func(*sql.Tx) error) error {
	if err := ValidateOptions(options); err != nil {
		return err
	}
	raw, err := json.Marshal(options)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, "UPDATE management_configuration SET options=?,revision=revision+1,state='applied',changed_at=? WHERE singleton=1 AND revision=?", string(raw), at, expected)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	if err := persist(tx); err != nil {
		return err
	}
	if err := appendEvent(ctx, tx, at, expected+1, "applied"); err != nil {
		return err
	}
	return tx.Commit()
}
func appendEvent(ctx context.Context, tx *sql.Tx, at string, revision int64, state string) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO configuration_history(occurred_at,revision,state) VALUES(?,?,?)", at, revision, state); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM configuration_history WHERE id NOT IN (SELECT id FROM configuration_history ORDER BY id DESC LIMIT 1000)")
	return err
}
func (s *Store) History(ctx context.Context) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT occurred_at,revision,state FROM configuration_history ORDER BY id DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var event Event
		var at string
		if err := rows.Scan(&at, &event.Revision, &event.State); err != nil {
			return nil, err
		}
		event.OccurredAt, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
func (s *Store) Recover(ctx context.Context) error {
	_, _, state, _, err := s.Load(ctx)
	if err != nil {
		return err
	}
	if state == "pending" {
		return s.Mark(ctx, "failed")
	}
	return nil
}
