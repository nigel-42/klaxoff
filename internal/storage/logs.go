package storage

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// AppendInputLog records an incoming notice or user action.
func (s *Store) AppendInputLog(entry InputLogEntry) (*InputLogEntry, error) {
	if entry.ReceivedAt.IsZero() {
		entry.ReceivedAt = time.Now().UTC()
	}
	res, err := s.db.Exec(`INSERT INTO input_log (received_at, payload) VALUES (?, ?)`, formatTime(entry.ReceivedAt), entry.Payload)
	if err != nil {
		return nil, fmt.Errorf("append input log: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("append input log: %w", err)
	}
	entry.ID = id
	return &entry, nil
}

// ReadInputLog returns input log entries for diagnostics.
func (s *Store) ReadInputLog() ([]InputLogEntry, error) {
	rows, err := s.db.Query(`SELECT id, received_at, payload FROM input_log ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("read input log: %w", err)
	}
	defer rows.Close()

	var out []InputLogEntry
	for rows.Next() {
		var entry InputLogEntry
		var received string
		if err := rows.Scan(&entry.ID, &received, &entry.Payload); err != nil {
			return nil, fmt.Errorf("read input log: %w", err)
		}
		t, err := parseTime(received)
		if err != nil {
			return nil, fmt.Errorf("read input log: %w", err)
		}
		entry.ReceivedAt = t
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read input log: %w", err)
	}
	if out == nil {
		out = []InputLogEntry{}
	}
	return out, nil
}

// PruneInputLog removes input log entries older than the retention setting,
// then deletes the oldest remaining rows until this log is at or under the
// size limit.
func (s *Store) PruneInputLog(now time.Time) error {
	return s.pruneLog("input_log", "received_at", []string{"id", "received_at", "payload"}, now)
}

// AppendOutputLog records a delivery record.
func (s *Store) AppendOutputLog(entry OutputLogEntry) (*OutputLogEntry, error) {
	if entry.RecordedAt.IsZero() {
		entry.RecordedAt = time.Now().UTC()
	}
	res, err := s.db.Exec(`
		INSERT INTO output_log (recorded_at, case_id, target, escalation_level, result, receipt)
		VALUES (?, ?, ?, ?, ?, ?)
	`, formatTime(entry.RecordedAt), nullableID(entry.CaseID), entry.Target, entry.EscalationLevel, entry.Result, nullIfEmpty(entry.Receipt))
	if err != nil {
		return nil, fmt.Errorf("append output log: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("append output log: %w", err)
	}
	entry.ID = id
	return &entry, nil
}

// ReadOutputLog returns delivery records for diagnostics.
func (s *Store) ReadOutputLog() ([]OutputLogEntry, error) {
	rows, err := s.db.Query(`
		SELECT id, recorded_at, case_id, target, escalation_level, result, receipt
		FROM output_log ORDER BY id
	`)
	if err != nil {
		return nil, fmt.Errorf("read output log: %w", err)
	}
	defer rows.Close()

	var out []OutputLogEntry
	for rows.Next() {
		var entry OutputLogEntry
		var recorded string
		var caseID sql.NullInt64
		var receipt sql.NullString
		if err := rows.Scan(&entry.ID, &recorded, &caseID, &entry.Target, &entry.EscalationLevel, &entry.Result, &receipt); err != nil {
			return nil, fmt.Errorf("read output log: %w", err)
		}
		t, err := parseTime(recorded)
		if err != nil {
			return nil, fmt.Errorf("read output log: %w", err)
		}
		entry.RecordedAt = t
		if caseID.Valid {
			id := caseID.Int64
			entry.CaseID = &id
		}
		if receipt.Valid {
			entry.Receipt = receipt.String
		}
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read output log: %w", err)
	}
	if out == nil {
		out = []OutputLogEntry{}
	}
	return out, nil
}

// PruneOutputLog removes output log entries older than the retention setting,
// then deletes the oldest remaining rows until this log is at or under the
// size limit.
func (s *Store) PruneOutputLog(now time.Time) error {
	return s.pruneLog("output_log", "recorded_at", []string{
		"id", "recorded_at", "case_id", "target", "escalation_level", "result", "receipt",
	}, now)
}

func (s *Store) pruneLog(table, timeColumn string, columns []string, now time.Time) error {
	settings, err := s.GetRetentionSettings()
	if err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.UTC().Add(-time.Duration(settings.MessageLogMaxDays) * 24 * time.Hour)
	if _, err := s.db.Exec(`DELETE FROM `+table+` WHERE `+timeColumn+` < ?`, formatTime(cutoff)); err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	if err := s.pruneLogBySize(table, timeColumn, columns, settings.MessageLogMaxSize); err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	return nil
}

func (s *Store) pruneLogBySize(table, timeColumn string, columns []string, maxSize int64) error {
	sizeExpr := rowByteSizeExpr(columns)
	for {
		var size int64
		if err := s.db.QueryRow(`SELECT COALESCE(SUM(` + sizeExpr + `), 0) FROM ` + table).Scan(&size); err != nil {
			return err
		}
		if size <= maxSize {
			return nil
		}

		var id int64
		err := s.db.QueryRow(`SELECT id FROM ` + table + ` ORDER BY ` + timeColumn + ` ASC, id ASC LIMIT 1`).Scan(&id)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(`DELETE FROM `+table+` WHERE id = ?`, id); err != nil {
			return err
		}
	}
}

func rowByteSizeExpr(columns []string) string {
	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		parts = append(parts, `COALESCE(length(CAST(`+column+` AS BLOB)), 0)`)
	}
	return strings.Join(parts, " + ")
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
