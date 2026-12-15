package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
)

func (s *Store) ReplaceTx(ctx context.Context, tx *sql.Tx, cfg Configuration) error {
	if err := ValidateConfiguration(cfg); err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE discovery_configuration SET configuration=?,revision=revision+1 WHERE singleton=1", string(raw))
	return err
}
