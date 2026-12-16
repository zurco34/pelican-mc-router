package settings

import (
	"context"
	"database/sql"
)

func (s *Store) WriteTx(_ context.Context, tx *sql.Tx, value Settings) error {
	return saveValues(tx, value, false)
}

// PromoteSetupTx shares the original pending-generation bootstrap transaction.
func (s *Store) PromoteSetupTx(ctx context.Context, tx *sql.Tx, generation string) error {
	var value Settings
	if err := tx.QueryRowContext(ctx, "SELECT pelican_url,pelican_secret_name,router_domain,pelican_ciphertext FROM pending_setup WHERE id=1 AND generation=?", generation).Scan(&value.PelicanURL, &value.PelicanSecretName, &value.RouterDomain, &value.PelicanCiphertext); err != nil {
		return err
	}
	if err := saveValues(tx, value, true); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM pending_setup WHERE id=1 AND generation=?", generation)
	return err
}
