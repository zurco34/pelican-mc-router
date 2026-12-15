package routepolicy

import (
	"context"
	"database/sql"
)

// ReplaceTx is used only under the runtime mutation lock after a full preview.
// Existing identities advance their revision, invalidating stale editor forms.
func (s *Store) ReplaceTx(ctx context.Context, tx *sql.Tx, policies []Policy) error {
	revisions := map[string]int64{}
	rows, err := tx.QueryContext(ctx, "SELECT server_uuid,revision FROM route_policies")
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var revision int64
		if err := rows.Scan(&id, &revision); err != nil {
			rows.Close()
			return err
		}
		revisions[id] = revision
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM route_policy_aliases"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM route_policies"); err != nil {
		return err
	}
	for _, policy := range policies {
		if err := validate(policy); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO route_policies(server_uuid,primary_hostname,excluded,revision,server_configuration) VALUES(?,?,?,?,?)", policy.ServerUUID, nullableString(policy.PrimaryHostname), policy.Excluded, revisions[policy.ServerUUID]+1, encodeConfiguration(policy.Configuration)); err != nil {
			return err
		}
		if err := replaceAliases(ctx, tx, policy.ServerUUID, policy.Aliases); err != nil {
			return err
		}
	}
	return nil
}
