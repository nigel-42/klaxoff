package storage

import (
	"database/sql"
	"fmt"
)

func migrateV4ToV5(db *sql.DB) error {
	cols, err := tableColumns(db, "outbox")
	if err != nil {
		return fmt.Errorf("read outbox columns: %w", err)
	}
	have := map[string]bool{}
	for _, col := range cols {
		have[col] = true
	}
	if !have["first_attempt_at"] {
		if _, err := db.Exec(`ALTER TABLE outbox ADD COLUMN first_attempt_at TEXT`); err != nil {
			return fmt.Errorf("add outbox.first_attempt_at: %w", err)
		}
	}
	if !have["attempt_count"] {
		if _, err := db.Exec(`ALTER TABLE outbox ADD COLUMN attempt_count INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("add outbox.attempt_count: %w", err)
		}
	}
	if _, err := db.Exec(`
		UPDATE outbox
		SET first_attempt_at = next_attempt_at
		WHERE first_attempt_at IS NULL OR first_attempt_at = ''
	`); err != nil {
		return fmt.Errorf("backfill outbox.first_attempt_at: %w", err)
	}
	return nil
}
