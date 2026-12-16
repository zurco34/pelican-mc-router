package routepolicy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Store owns durable route-policy records.
type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) Create(ctx context.Context, policy Policy) (Policy, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Policy{}, fmt.Errorf("begin route policy create: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	saved, err := s.createTx(ctx, tx, policy)
	if err != nil {
		return Policy{}, err
	}
	if err := tx.Commit(); err != nil {
		return Policy{}, fmt.Errorf("commit route policy create: %w", err)
	}
	return saved, nil
}

func (s *Store) createTx(ctx context.Context, tx *sql.Tx, policy Policy) (Policy, error) {
	if err := validate(policy); err != nil {
		return Policy{}, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO route_policies (server_uuid, primary_hostname, excluded, server_configuration)
		VALUES (?, ?, ?, ?)
	`, policy.ServerUUID, nullableString(policy.PrimaryHostname), policy.Excluded, encodeConfiguration(policy.Configuration)); err != nil {
		return Policy{}, fmt.Errorf("insert route policy: %w", err)
	}
	if err := replaceAliases(ctx, tx, policy.ServerUUID, policy.Aliases); err != nil {
		return Policy{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT revision FROM route_policies WHERE server_uuid=?`, policy.ServerUUID).Scan(&policy.Revision); err != nil {
		return Policy{}, fmt.Errorf("read created policy revision: %w", err)
	}

	return normalizedPolicy(policy), nil
}

func (s *Store) Get(ctx context.Context, serverUUID string) (Policy, error) {
	if strings.TrimSpace(serverUUID) == "" {
		return Policy{}, fmt.Errorf("get route policy: %w", ErrInvalid)
	}

	var policy Policy
	var primaryHostname, configuration sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT server_uuid, primary_hostname, excluded, revision, server_configuration
		FROM route_policies
		WHERE server_uuid = ?
	`, serverUUID).Scan(
		&policy.ServerUUID,
		&primaryHostname,
		&policy.Excluded,
		&policy.Revision,
		&configuration,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Policy{}, ErrNotFound
	}
	if err != nil {
		return Policy{}, fmt.Errorf("get route policy: %w", err)
	}
	if err := decodeConfiguration(configuration, &policy); err != nil {
		return Policy{}, err
	}
	if primaryHostname.Valid {
		policy.PrimaryHostname = primaryHostname.String
	}

	aliases, err := s.aliases(ctx, serverUUID)
	if err != nil {
		return Policy{}, err
	}
	policy.Aliases = aliases
	return policy, nil
}

func (s *Store) List(ctx context.Context) ([]Policy, error) {
	return ListTx(ctx, s.db)
}

// ListTx reads the canonical policy ordering within an existing transaction.
func ListTx(ctx context.Context, reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]Policy, error) {
	rows, err := reader.QueryContext(ctx, `
		SELECT p.server_uuid, p.primary_hostname, p.excluded, p.revision, p.server_configuration, a.hostname
		FROM route_policies p LEFT JOIN route_policy_aliases a USING (server_uuid)
		ORDER BY p.server_uuid, a.hostname
	`)
	if err != nil {
		return nil, fmt.Errorf("list route policies: %w", err)
	}
	defer rows.Close()
	policies := make([]Policy, 0)
	for rows.Next() {
		var policy Policy
		var primary, configuration, alias sql.NullString
		if err := rows.Scan(&policy.ServerUUID, &primary, &policy.Excluded, &policy.Revision, &configuration, &alias); err != nil {
			return nil, fmt.Errorf("scan route policy: %w", err)
		}
		if len(policies) == 0 || policies[len(policies)-1].ServerUUID != policy.ServerUUID {
			policy.PrimaryHostname = primary.String
			policy.Aliases = []string{}
			if err := decodeConfiguration(configuration, &policy); err != nil {
				return nil, err
			}
			policies = append(policies, policy)
		}
		if alias.Valid {
			last := &policies[len(policies)-1]
			last.Aliases = append(last.Aliases, alias.String)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate route policies: %w", err)
	}
	return policies, nil
}

func (s *Store) Update(ctx context.Context, policy Policy, expectedRevision int64) (Policy, error) {
	return s.update(ctx, policy, expectedRevision, false)
}

func (s *Store) UpdateServer(ctx context.Context, policy Policy, expectedRevision int64) (Policy, error) {
	return s.update(ctx, policy, expectedRevision, true)
}

func (s *Store) update(ctx context.Context, policy Policy, expectedRevision int64, manageServer bool) (Policy, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Policy{}, fmt.Errorf("begin route policy update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	saved, err := s.updateTx(ctx, tx, policy, expectedRevision, manageServer)
	if err != nil {
		return Policy{}, err
	}
	if err := tx.Commit(); err != nil {
		return Policy{}, fmt.Errorf("commit route policy update: %w", err)
	}
	return saved, nil
}

func (s *Store) updateTx(ctx context.Context, tx *sql.Tx, policy Policy, expectedRevision int64, manageServer bool) (Policy, error) {
	if err := validate(policy); err != nil {
		return Policy{}, err
	}
	if expectedRevision <= 0 {
		return Policy{}, fmt.Errorf("update route policy: %w", ErrInvalid)
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE route_policies
		SET primary_hostname = ?, excluded = ?, revision = revision + 1,
			updated_at = CURRENT_TIMESTAMP, server_configuration = ?
		WHERE server_uuid = ? AND revision = ? AND (? OR server_configuration IS NULL)
	`, nullableString(policy.PrimaryHostname), policy.Excluded, encodeConfiguration(policy.Configuration), policy.ServerUUID, expectedRevision, manageServer)
	if err != nil {
		return Policy{}, fmt.Errorf("update route policy: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return Policy{}, fmt.Errorf("check route policy update: %w", err)
	}
	if updated == 0 {
		exists, err := policyExists(ctx, tx, policy.ServerUUID)
		if err != nil {
			return Policy{}, err
		}
		if !exists {
			return Policy{}, ErrNotFound
		}
		return Policy{}, ErrConflict
	}
	if err := replaceAliases(ctx, tx, policy.ServerUUID, policy.Aliases); err != nil {
		return Policy{}, err
	}

	policy.Revision = expectedRevision + 1
	return normalizedPolicy(policy), nil
}

func (s *Store) Delete(ctx context.Context, serverUUID string, expectedRevision int64) error {
	return s.delete(ctx, serverUUID, expectedRevision, false)
}

func (s *Store) DeleteServer(ctx context.Context, serverUUID string, expectedRevision int64) error {
	return s.delete(ctx, serverUUID, expectedRevision, true)
}

func (s *Store) delete(ctx context.Context, serverUUID string, expectedRevision int64, manageServer bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin route policy delete: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.deleteTx(ctx, tx, serverUUID, expectedRevision, manageServer); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit route policy delete: %w", err)
	}
	return nil
}

func (s *Store) deleteTx(ctx context.Context, tx *sql.Tx, serverUUID string, expectedRevision int64, manageServer bool) error {
	if strings.TrimSpace(serverUUID) == "" || expectedRevision <= 0 {
		return fmt.Errorf("delete route policy: %w", ErrInvalid)
	}

	var revision int64
	var configuration sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT revision, server_configuration FROM route_policies WHERE server_uuid = ?
	`, serverUUID).Scan(&revision, &configuration)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("get route policy for delete: %w", err)
	}
	if revision != expectedRevision || (configuration.Valid && !manageServer) {
		return ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM route_policy_aliases WHERE server_uuid = ?
	`, serverUUID); err != nil {
		return fmt.Errorf("remove route policy aliases: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM route_policies WHERE server_uuid = ?
	`, serverUUID); err != nil {
		return fmt.Errorf("delete route policy: %w", err)
	}

	return nil
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func policyExists(ctx context.Context, query queryer, serverUUID string) (bool, error) {
	var found int
	if err := query.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM route_policies WHERE server_uuid = ?)
	`, serverUUID).Scan(&found); err != nil {
		return false, fmt.Errorf("check route policy existence: %w", err)
	}
	return found == 1, nil
}

func (s *Store) aliases(ctx context.Context, serverUUID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT hostname FROM route_policy_aliases
		WHERE server_uuid = ? ORDER BY hostname
	`, serverUUID)
	if err != nil {
		return nil, fmt.Errorf("list route policy aliases: %w", err)
	}
	defer rows.Close()

	aliases := make([]string, 0)
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			return nil, fmt.Errorf("scan route policy alias: %w", err)
		}
		aliases = append(aliases, alias)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate route policy aliases: %w", err)
	}
	return aliases, nil
}

func replaceAliases(ctx context.Context, tx *sql.Tx, serverUUID string, aliases []string) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM route_policy_aliases WHERE server_uuid = ?
	`, serverUUID); err != nil {
		return fmt.Errorf("remove route policy aliases: %w", err)
	}
	for _, alias := range aliases {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO route_policy_aliases (server_uuid, hostname) VALUES (?, ?)
		`, serverUUID, alias); err != nil {
			return fmt.Errorf("insert route policy alias: %w", err)
		}
	}
	return nil
}

func validate(policy Policy) error {
	if strings.TrimSpace(policy.ServerUUID) == "" {
		return fmt.Errorf("route policy server UUID: %w", ErrInvalid)
	}

	aliases := make(map[string]struct{}, len(policy.Aliases))
	for _, alias := range policy.Aliases {
		if strings.TrimSpace(alias) == "" {
			return fmt.Errorf("route policy alias: %w", ErrInvalid)
		}
		if _, exists := aliases[alias]; exists {
			return fmt.Errorf("duplicate route policy alias: %w", ErrInvalid)
		}
		aliases[alias] = struct{}{}
	}
	return nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func encodeConfiguration(configuration *ServerConfiguration) any {
	if configuration == nil {
		return nil
	}
	// All fields have fixed JSON encodings.
	data, _ := json.Marshal(configuration)
	return string(data)
}

func decodeConfiguration(data sql.NullString, policy *Policy) error {
	if data.Valid {
		policy.Configuration = &ServerConfiguration{}
		if err := json.Unmarshal([]byte(data.String), policy.Configuration); err != nil {
			return errors.New("decode persisted server configuration")
		}
	}
	return nil
}

func normalizedPolicy(policy Policy) Policy {
	policy.Aliases = append([]string{}, policy.Aliases...)
	slices.Sort(policy.Aliases)
	return policy
}

// ChangeServer atomically applies one policy and its durable recovery metadata.
// The callback performs only SQL on the supplied transaction.
func (s *Store) ChangeServer(ctx context.Context, policy Policy, revision int64, remove bool, save func(*sql.Tx) error) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var saved Policy
	switch {
	case remove:
		err = s.deleteTx(ctx, tx, policy.ServerUUID, revision, true)
	case revision == 0:
		saved, err = s.createTx(ctx, tx, policy)
	default:
		saved, err = s.updateTx(ctx, tx, policy, revision, true)
	}
	if err != nil {
		return 0, err
	}
	if err := save(tx); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return saved.Revision, nil
}
