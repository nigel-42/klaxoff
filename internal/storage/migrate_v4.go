package storage

import (
	"database/sql"
	"fmt"
)

func migrateV3ToV4(db *sql.DB) error {
	cols, err := tableColumns(db, "targets")
	if err != nil {
		return fmt.Errorf("read targets columns: %w", err)
	}
	hasDead := false
	for _, col := range cols {
		if col == "dead" {
			hasDead = true
			break
		}
	}
	if !hasDead {
		if _, err := db.Exec(`ALTER TABLE targets ADD COLUMN dead INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("add targets.dead: %w", err)
		}
	}
	for _, stmt := range currentIndexStatements() {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("create outbound indexes: %w", err)
		}
	}
	return nil
}
