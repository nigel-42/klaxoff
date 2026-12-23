package storage

import (
	"database/sql"
	"fmt"
)

func migrateV2ToV3(db *sql.DB) error {
	cols, err := tableColumns(db, "held_messages")
	if err != nil {
		return fmt.Errorf("read held_messages columns: %w", err)
	}
	hasHeldAt := false
	for _, col := range cols {
		if col == "held_at" {
			hasHeldAt = true
			break
		}
	}
	if !hasHeldAt {
		if _, err := db.Exec(`ALTER TABLE held_messages ADD COLUMN held_at TEXT`); err != nil {
			return fmt.Errorf("add held_messages.held_at: %w", err)
		}
	}
	if _, err := db.Exec(`
		UPDATE held_messages
		SET held_at = window_ends_at
		WHERE held_at IS NULL OR held_at = ''
	`); err != nil {
		return fmt.Errorf("backfill held_messages.held_at: %w", err)
	}
	return nil
}
