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

func normalizeLogLimit(limit int) int {
	if limit <= 0 {
		return DefaultLogQueryLimit
	}
	if limit > MaxLogQueryLimit {
		return MaxLogQueryLimit
	}
	return limit
}

// QueryInputLog returns a filtered page of input-log rows ordered by id.
func (s *Store) QueryInputLog(query InputLogQuery) ([]InputLogEntry, error) {
	limit := normalizeLogLimit(query.Limit)
	args := []any{query.AfterID}
	where := []string{"id > ?"}
	if query.Since != nil {
		where = append(where, "received_at >= ?")
		args = append(args, formatTime(query.Since.UTC()))
	}
	if query.Until != nil {
		where = append(where, "received_at <= ?")
		args = append(args, formatTime(query.Until.UTC()))
	}
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT id, received_at, payload FROM input_log
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY id
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query input log: %w", err)
	}
	defer rows.Close()

	var out []InputLogEntry
	for rows.Next() {
		var entry InputLogEntry
		var received string
		if err := rows.Scan(&entry.ID, &received, &entry.Payload); err != nil {
			return nil, fmt.Errorf("query input log: %w", err)
		}
		t, err := parseTime(received)
		if err != nil {
			return nil, fmt.Errorf("query input log: %w", err)
		}
		entry.ReceivedAt = t
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query input log: %w", err)
	}
	if out == nil {
		out = []InputLogEntry{}
	}
	return out, nil
}

// ReadInputLogPage returns a filtered page of input-log rows.
func (s *Store) ReadInputLogPage(afterID int64, limit int, since, until *time.Time) ([]InputLogEntry, error) {
	return s.QueryInputLog(InputLogQuery{AfterID: afterID, Limit: limit, Since: since, Until: until})
}

// PruneInputLog removes input log entries older than the retention setting,
// then deletes the oldest remaining rows until this log is at or under the
// size limit. Age and size deletes run in one transaction. A max-days or
// max-size of 0 wipes the log. When max-size is greater than 0, the newest
// row is kept even if it alone exceeds the size limit.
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

// QueryOutputLog returns a filtered page of output-log rows ordered by id.
func (s *Store) QueryOutputLog(query OutputLogQuery) ([]OutputLogEntry, error) {
	limit := normalizeLogLimit(query.Limit)
	args := []any{query.AfterID}
	where := []string{"id > ?"}
	if query.Since != nil {
		where = append(where, "recorded_at >= ?")
		args = append(args, formatTime(query.Since.UTC()))
	}
	if query.Until != nil {
		where = append(where, "recorded_at <= ?")
		args = append(args, formatTime(query.Until.UTC()))
	}
	if query.CaseID != nil {
		where = append(where, "case_id = ?")
		args = append(args, *query.CaseID)
	}
	if query.Target != "" {
		where = append(where, "target = ?")
		args = append(args, query.Target)
	}
	if query.Result != "" {
		where = append(where, "result = ?")
		args = append(args, query.Result)
	}
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT id, recorded_at, case_id, target, escalation_level, result, receipt
		FROM output_log
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY id
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query output log: %w", err)
	}
	defer rows.Close()

	var out []OutputLogEntry
	for rows.Next() {
		var entry OutputLogEntry
		var recorded string
		var caseID sql.NullInt64
		var receipt sql.NullString
		if err := rows.Scan(&entry.ID, &recorded, &caseID, &entry.Target, &entry.EscalationLevel, &entry.Result, &receipt); err != nil {
			return nil, fmt.Errorf("query output log: %w", err)
		}
		t, err := parseTime(recorded)
		if err != nil {
			return nil, fmt.Errorf("query output log: %w", err)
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
		return nil, fmt.Errorf("query output log: %w", err)
	}
	if out == nil {
		out = []OutputLogEntry{}
	}
	return out, nil
}

// ReadOutputLogPage returns a filtered page of output-log rows.
func (s *Store) ReadOutputLogPage(afterID int64, limit int, since, until *time.Time, caseID *int64, target, result string) ([]OutputLogEntry, error) {
	return s.QueryOutputLog(OutputLogQuery{
		AfterID: afterID,
		Limit:   limit,
		Since:   since,
		Until:   until,
		CaseID:  caseID,
		Target:  target,
		Result:  result,
	})
}

// PruneOutputLog removes output log entries older than the retention setting,
// then deletes the oldest remaining rows until this log is at or under the
// size limit. Age and size deletes run in one transaction. A max-days or
// max-size of 0 wipes the log. When max-size is greater than 0, the newest
// row is kept even if it alone exceeds the size limit.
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

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	defer func() { _ = tx.Rollback() }()

	if settings.MessageLogMaxDays == 0 || settings.MessageLogMaxSize == 0 {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return fmt.Errorf("prune %s: %w", table, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("prune %s: %w", table, err)
		}
		return nil
	}

	cutoff := now.UTC().Add(-time.Duration(settings.MessageLogMaxDays) * 24 * time.Hour)
	if _, err := tx.Exec(`DELETE FROM `+table+` WHERE `+timeColumn+` < ?`, formatTime(cutoff)); err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	if err := pruneLogBySize(tx, table, timeColumn, columns, settings.MessageLogMaxSize); err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("prune %s: %w", table, err)
	}
	return nil
}

func pruneLogBySize(tx *sql.Tx, table, timeColumn string, columns []string, maxSize int64) error {
	sizeExpr := rowByteSizeExpr(columns)
	_, err := tx.Exec(`
WITH sized AS (
  SELECT id,
         `+sizeExpr+` AS row_bytes,
         SUM(`+sizeExpr+`) OVER (ORDER BY `+timeColumn+`, id) AS oldest_first
  FROM `+table+`
),
total AS (
  SELECT COALESCE(SUM(`+sizeExpr+`), 0) AS n FROM `+table+`
),
newest AS (
  SELECT id FROM `+table+` ORDER BY `+timeColumn+` DESC, id DESC LIMIT 1
)
DELETE FROM `+table+`
WHERE id IN (
  SELECT id FROM sized, total
  WHERE total.n > ?
    AND oldest_first - row_bytes < total.n - ?
)
AND id NOT IN (SELECT id FROM newest)`, maxSize, maxSize)
	return err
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
