package storage

import (
	"database/sql"
	"fmt"
	"time"
)

const scheduledColumns = `id, case_id, due_at, resolution_notice, adapter, target, ` + deliveryColumns
const outboxColumns = `id, case_id, next_attempt_at, resolution_notice, adapter, target, first_attempt_at, attempt_count, ` + deliveryColumns

// AddScheduledMessage inserts a durable later send.
func (s *Store) AddScheduledMessage(msg ScheduledMessage) (*ScheduledMessage, error) {
	if msg.DueAt.IsZero() {
		return nil, fmt.Errorf("add scheduled message: due time is required")
	}
	normalizeDelivery(&msg.DeliveryContent, msg.ResolutionNotice)
	if msg.Kind == KindResolutionNotice {
		msg.ResolutionNotice = true
	}
	args, err := deliveryArgs(msg.DeliveryContent)
	if err != nil {
		return nil, fmt.Errorf("add scheduled message: %w", err)
	}
	insertArgs := append([]any{nullableID(msg.CaseID), formatTime(msg.DueAt), boolToInt(msg.ResolutionNotice), msg.Adapter, msg.Target}, args...)
	res, err := s.db.Exec(`
		INSERT INTO scheduled_messages (case_id, due_at, resolution_notice, adapter, target, notice_id, source, subject, topic, severity, "time", received_at, title, body, kind, digest)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, insertArgs...)
	if err != nil {
		return nil, fmt.Errorf("add scheduled message: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("add scheduled message: %w", err)
	}
	msg.ID = id
	return &msg, nil
}

// RecordNextScheduledMessage records the next later send after a successful send.
func (s *Store) RecordNextScheduledMessage(msg ScheduledMessage) (*ScheduledMessage, error) {
	return s.AddScheduledMessage(msg)
}

// NextScheduledDueAt returns the earliest scheduled-message due time. A nil
// time means the scheduled-messages table is empty.
func (s *Store) NextScheduledDueAt() (*time.Time, error) {
	var due sql.NullString
	err := s.db.QueryRow(`SELECT due_at FROM scheduled_messages ORDER BY due_at, id LIMIT 1`).Scan(&due)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("next scheduled due time: %w", err)
	}
	if !due.Valid || due.String == "" {
		return nil, nil
	}
	t, err := parseTime(due.String)
	if err != nil {
		return nil, fmt.Errorf("next scheduled due time: %w", err)
	}
	return &t, nil
}

// ListDueScheduledMessages returns scheduled messages whose due time is at or before now.
func (s *Store) ListDueScheduledMessages(now time.Time) ([]ScheduledMessage, error) {
	rows, err := s.db.Query(`
		SELECT `+scheduledColumns+`
		FROM scheduled_messages
		WHERE due_at <= ?
		ORDER BY due_at, id
	`, formatTime(now))
	if err != nil {
		return nil, fmt.Errorf("list due scheduled messages: %w", err)
	}
	defer rows.Close()
	return scanScheduledMessages(rows)
}

// RemoveScheduledMessage deletes one scheduled message.
func (s *Store) RemoveScheduledMessage(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM scheduled_messages WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove scheduled message: %w", err)
	}
	return nil
}

// ScheduledMessageLive reports whether a scheduled message is still in the table.
func (s *Store) ScheduledMessageLive(id int64) (bool, error) {
	var found int
	err := s.db.QueryRow(`SELECT 1 FROM scheduled_messages WHERE id = ?`, id).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check scheduled message: %w", err)
	}
	return true, nil
}

// ListScheduledMessages returns every pending scheduled message.
func (s *Store) ListScheduledMessages() ([]ScheduledMessage, error) {
	rows, err := s.db.Query(`
		SELECT ` + scheduledColumns + `
		FROM scheduled_messages
		ORDER BY due_at, id
	`)
	if err != nil {
		return nil, fmt.Errorf("list scheduled messages: %w", err)
	}
	defer rows.Close()
	return scanScheduledMessages(rows)
}

// ListScheduledMessagesForCase returns pending scheduled messages for a case.
func (s *Store) ListScheduledMessagesForCase(caseID int64) ([]ScheduledMessage, error) {
	rows, err := s.db.Query(`
		SELECT `+scheduledColumns+`
		FROM scheduled_messages
		WHERE case_id = ?
		ORDER BY due_at, id
	`, caseID)
	if err != nil {
		return nil, fmt.Errorf("list scheduled messages for case: %w", err)
	}
	defer rows.Close()
	return scanScheduledMessages(rows)
}

// ListScheduledMessagesForTarget returns scheduled messages for one adapter target.
func (s *Store) ListScheduledMessagesForTarget(adapter, target string) ([]ScheduledMessage, error) {
	rows, err := s.db.Query(`
		SELECT `+scheduledColumns+`
		FROM scheduled_messages
		WHERE adapter = ? AND target = ?
		ORDER BY due_at, id
	`, adapter, target)
	if err != nil {
		return nil, fmt.Errorf("list scheduled messages for target: %w", err)
	}
	defer rows.Close()
	return scanScheduledMessages(rows)
}

// RemoveScheduledMessagesForTarget deletes scheduled messages for one adapter target.
func (s *Store) RemoveScheduledMessagesForTarget(adapter, target string) error {
	if _, err := s.db.Exec(`DELETE FROM scheduled_messages WHERE adapter = ? AND target = ?`, adapter, target); err != nil {
		return fmt.Errorf("remove scheduled messages for target: %w", err)
	}
	return nil
}

// RemoveScheduledMessagesForCase deletes scheduled messages that belong to a case.
func (s *Store) RemoveScheduledMessagesForCase(caseID int64) error {
	if _, err := s.db.Exec(`DELETE FROM scheduled_messages WHERE case_id = ?`, caseID); err != nil {
		return fmt.Errorf("remove scheduled messages for case: %w", err)
	}
	return nil
}

// MoveScheduledMessageToOutbox atomically removes a scheduled message and
// inserts the matching outbox entry. The row cannot remain in both tables or
// in neither table.
func (s *Store) MoveScheduledMessageToOutbox(scheduledID int64, nextAttemptAt time.Time) (*OutboxEntry, error) {
	if nextAttemptAt.IsZero() {
		nextAttemptAt = time.Now().UTC()
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("move scheduled message to outbox: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRow(`
		SELECT `+scheduledColumns+` FROM scheduled_messages WHERE id = ?
	`, scheduledID)
	msg, err := scanScheduled(row)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("move scheduled message to outbox: scheduled message %d not found", scheduledID)
	}
	if err != nil {
		return nil, fmt.Errorf("move scheduled message to outbox: %w", err)
	}

	args, err := deliveryArgs(msg.DeliveryContent)
	if err != nil {
		return nil, fmt.Errorf("move scheduled message to outbox: %w", err)
	}
	insertArgs := append([]any{nullableID(msg.CaseID), formatTime(nextAttemptAt), boolToInt(msg.ResolutionNotice), msg.Adapter, msg.Target, formatTime(nextAttemptAt)}, args...)
	res, err := tx.Exec(`
		INSERT INTO outbox (case_id, next_attempt_at, resolution_notice, adapter, target, first_attempt_at, attempt_count, notice_id, source, subject, topic, severity, "time", received_at, title, body, kind, digest)
		VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, insertArgs...)
	if err != nil {
		return nil, fmt.Errorf("move scheduled message to outbox: %w", err)
	}
	outboxID, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("move scheduled message to outbox: %w", err)
	}
	del, err := tx.Exec(`DELETE FROM scheduled_messages WHERE id = ?`, scheduledID)
	if err != nil {
		return nil, fmt.Errorf("move scheduled message to outbox: %w", err)
	}
	if err := requireAffectedOp(del, "move scheduled message to outbox", "scheduled message", scheduledID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("move scheduled message to outbox: %w", err)
	}
	return &OutboxEntry{
		ID:               outboxID,
		CaseID:           msg.CaseID,
		NextAttemptAt:    nextAttemptAt.UTC(),
		ResolutionNotice: msg.ResolutionNotice,
		Adapter:          msg.Adapter,
		Target:           msg.Target,
		FirstAttemptAt:   nextAttemptAt.UTC(),
		DeliveryContent:  msg.DeliveryContent,
	}, nil
}

// AcknowledgeReceipt deletes an outbox entry after delivery is confirmed.
// A missing entry is ignored so a late receipt after give-up is a no-op.
func (s *Store) AcknowledgeReceipt(outboxID int64) error {
	if _, err := s.db.Exec(`DELETE FROM outbox WHERE id = ?`, outboxID); err != nil {
		return fmt.Errorf("acknowledge receipt: %w", err)
	}
	return nil
}

// GetOutboxEntry returns one outbox entry. A missing entry returns (nil, nil).
func (s *Store) GetOutboxEntry(id int64) (*OutboxEntry, error) {
	row := s.db.QueryRow(`
		SELECT `+outboxColumns+`
		FROM outbox WHERE id = ?
	`, id)
	entry, err := scanOutbox(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get outbox entry: %w", err)
	}
	return entry, nil
}

// ListOutboxEntries returns every unconfirmed outbox entry.
func (s *Store) ListOutboxEntries() ([]OutboxEntry, error) {
	rows, err := s.db.Query(`
		SELECT ` + outboxColumns + `
		FROM outbox
		ORDER BY id
	`)
	if err != nil {
		return nil, fmt.Errorf("list outbox entries: %w", err)
	}
	defer rows.Close()

	var out []OutboxEntry
	for rows.Next() {
		entry, err := scanOutbox(rows)
		if err != nil {
			return nil, fmt.Errorf("list outbox entries: %w", err)
		}
		out = append(out, *entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list outbox entries: %w", err)
	}
	if out == nil {
		out = []OutboxEntry{}
	}
	return out, nil
}

// UpdateOutboxNextAttempt records the next retry time chosen by the plugin.
func (s *Store) UpdateOutboxNextAttempt(outboxID int64, nextAttemptAt time.Time) error {
	res, err := s.db.Exec(`UPDATE outbox SET next_attempt_at = ? WHERE id = ?`, formatTime(nextAttemptAt), outboxID)
	if err != nil {
		return fmt.Errorf("update outbox next attempt: %w", err)
	}
	return requireAffectedOp(res, "update outbox next attempt", "outbox entry", outboxID)
}

// RemoveOutboxEntriesForTarget deletes outbox entries for one adapter target.
func (s *Store) RemoveOutboxEntriesForTarget(adapter, target string) error {
	if _, err := s.db.Exec(`DELETE FROM outbox WHERE adapter = ? AND target = ?`, adapter, target); err != nil {
		return fmt.Errorf("remove outbox entries for target: %w", err)
	}
	return nil
}

// RemoveOutboxEntriesForCase deletes outbox entries that belong to a case.
func (s *Store) RemoveOutboxEntriesForCase(caseID int64) error {
	if _, err := s.db.Exec(`DELETE FROM outbox WHERE case_id = ?`, caseID); err != nil {
		return fmt.Errorf("remove outbox entries for case: %w", err)
	}
	return nil
}

// ListDueOutboxEntries returns outbox entries whose next attempt time is at or before now.
func (s *Store) ListDueOutboxEntries(now time.Time) ([]OutboxEntry, error) {
	rows, err := s.db.Query(`
		SELECT `+outboxColumns+`
		FROM outbox
		WHERE next_attempt_at <= ?
		ORDER BY next_attempt_at, id
	`, formatTime(now))
	if err != nil {
		return nil, fmt.Errorf("list due outbox entries: %w", err)
	}
	defer rows.Close()

	var out []OutboxEntry
	for rows.Next() {
		entry, err := scanOutbox(rows)
		if err != nil {
			return nil, fmt.Errorf("list due outbox entries: %w", err)
		}
		out = append(out, *entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list due outbox entries: %w", err)
	}
	if out == nil {
		out = []OutboxEntry{}
	}
	return out, nil
}

func scanScheduledMessages(rows *sql.Rows) ([]ScheduledMessage, error) {
	var out []ScheduledMessage
	for rows.Next() {
		msg, err := scanScheduled(rows)
		if err != nil {
			return nil, fmt.Errorf("list due scheduled messages: %w", err)
		}
		out = append(out, *msg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list due scheduled messages: %w", err)
	}
	if out == nil {
		out = []ScheduledMessage{}
	}
	return out, nil
}

func scanScheduled(row caseScanner) (*ScheduledMessage, error) {
	var msg ScheduledMessage
	var caseID sql.NullInt64
	var dueAt string
	var resolutionNotice int
	var noticeID, source, subject, topic, severity, title, body, kind string
	var noticeTime, receivedAt, digest sql.NullString
	if err := row.Scan(&msg.ID, &caseID, &dueAt, &resolutionNotice, &msg.Adapter, &msg.Target, &noticeID, &source, &subject, &topic, &severity, &noticeTime, &receivedAt, &title, &body, &kind, &digest); err != nil {
		return nil, err
	}
	msg.ResolutionNotice = resolutionNotice != 0
	if caseID.Valid {
		id := caseID.Int64
		msg.CaseID = &id
	}
	t, err := parseTime(dueAt)
	if err != nil {
		return nil, err
	}
	msg.DueAt = t
	content, err := scanDelivery(&noticeID, &source, &subject, &topic, &severity, noticeTime, receivedAt, &title, &body, &kind, digest)
	if err != nil {
		return nil, err
	}
	msg.DeliveryContent = content
	return &msg, nil
}

func scanOutbox(row caseScanner) (*OutboxEntry, error) {
	var entry OutboxEntry
	var caseID sql.NullInt64
	var next string
	var resolutionNotice int
	var first sql.NullString
	var noticeID, source, subject, topic, severity, title, body, kind string
	var noticeTime, receivedAt, digest sql.NullString
	if err := row.Scan(&entry.ID, &caseID, &next, &resolutionNotice, &entry.Adapter, &entry.Target, &first, &entry.AttemptCount, &noticeID, &source, &subject, &topic, &severity, &noticeTime, &receivedAt, &title, &body, &kind, &digest); err != nil {
		return nil, err
	}
	entry.ResolutionNotice = resolutionNotice != 0
	if caseID.Valid {
		id := caseID.Int64
		entry.CaseID = &id
	}
	t, err := parseTime(next)
	if err != nil {
		return nil, err
	}
	entry.NextAttemptAt = t
	if first.Valid && first.String != "" {
		firstAt, err := parseTime(first.String)
		if err != nil {
			return nil, err
		}
		entry.FirstAttemptAt = firstAt
	}
	content, err := scanDelivery(&noticeID, &source, &subject, &topic, &severity, noticeTime, receivedAt, &title, &body, &kind, digest)
	if err != nil {
		return nil, err
	}
	entry.DeliveryContent = content
	return &entry, nil
}

// NextOutboxDueAt returns the earliest outbox next-attempt time.
func (s *Store) NextOutboxDueAt() (*time.Time, error) {
	var due sql.NullString
	err := s.db.QueryRow(`SELECT next_attempt_at FROM outbox ORDER BY next_attempt_at, id LIMIT 1`).Scan(&due)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("next outbox due time: %w", err)
	}
	if !due.Valid || due.String == "" {
		return nil, nil
	}
	t, err := parseTime(due.String)
	if err != nil {
		return nil, fmt.Errorf("next outbox due time: %w", err)
	}
	return &t, nil
}

// RecordOutboxAttempt stores the retry count and next attempt time.
func (s *Store) RecordOutboxAttempt(outboxID int64, attempt int, firstAttemptAt, nextAttemptAt time.Time) error {
	res, err := s.db.Exec(`
		UPDATE outbox SET attempt_count = ?, first_attempt_at = ?, next_attempt_at = ? WHERE id = ?
	`, attempt, formatTime(firstAttemptAt), formatTime(nextAttemptAt), outboxID)
	if err != nil {
		return fmt.Errorf("record outbox attempt: %w", err)
	}
	return requireAffectedOp(res, "record outbox attempt", "outbox entry", outboxID)
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func nullableID(id *int64) any {
	if id == nil {
		return nil
	}
	return *id
}

func requireAffectedOp(res sql.Result, op, kind string, id int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if n == 0 {
		return fmt.Errorf("%s: %s %d not found", op, kind, id)
	}
	return nil
}
