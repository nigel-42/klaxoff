package storage

import (
	"database/sql"
	"fmt"
	"time"
)

const heldColumns = `id, case_id, adapter, target, window_ends_at, held_at, resolution_notice, ` + deliveryColumns

// AddHeldMessage stores a consolidation hold.
func (s *Store) AddHeldMessage(msg HeldMessage) (*HeldMessage, error) {
	if msg.WindowEndsAt.IsZero() {
		return nil, fmt.Errorf("add held message: window end is required")
	}
	if msg.HeldAt.IsZero() {
		return nil, fmt.Errorf("add held message: original time is required")
	}
	normalizeDelivery(&msg.DeliveryContent, msg.ResolutionNotice)
	if msg.Kind == KindResolutionNotice {
		msg.ResolutionNotice = true
	}
	args, err := deliveryArgs(msg.DeliveryContent)
	if err != nil {
		return nil, fmt.Errorf("add held message: %w", err)
	}
	insertArgs := append([]any{nullableID(msg.CaseID), msg.Adapter, msg.Target, formatTime(msg.WindowEndsAt), formatTime(msg.HeldAt), boolToInt(msg.ResolutionNotice)}, args...)
	res, err := s.db.Exec(`
		INSERT INTO held_messages (case_id, adapter, target, window_ends_at, held_at, resolution_notice, notice_id, source, subject, topic, severity, "time", received_at, title, body, kind, digest)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, insertArgs...)
	if err != nil {
		return nil, fmt.Errorf("add held message: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("add held message: %w", err)
	}
	msg.ID = id
	return &msg, nil
}

// ListHeldMessages returns every held message.
func (s *Store) ListHeldMessages() ([]HeldMessage, error) {
	rows, err := s.db.Query(`
		SELECT ` + heldColumns + `
		FROM held_messages ORDER BY window_ends_at, id
	`)
	if err != nil {
		return nil, fmt.Errorf("list held messages: %w", err)
	}
	defer rows.Close()
	return scanHeldMessages(rows)
}

// ListHeldMessagesForCase returns held messages that belong to one case.
func (s *Store) ListHeldMessagesForCase(caseID int64) ([]HeldMessage, error) {
	rows, err := s.db.Query(`
		SELECT `+heldColumns+`
		FROM held_messages
		WHERE case_id = ?
		ORDER BY window_ends_at, id
	`, caseID)
	if err != nil {
		return nil, fmt.Errorf("list held messages for case: %w", err)
	}
	defer rows.Close()
	return scanHeldMessages(rows)
}

// ListHeldMessagesForTarget returns held messages for one adapter target.
func (s *Store) ListHeldMessagesForTarget(adapter, target string) ([]HeldMessage, error) {
	rows, err := s.db.Query(`
		SELECT `+heldColumns+`
		FROM held_messages
		WHERE adapter = ? AND target = ?
		ORDER BY window_ends_at, id
	`, adapter, target)
	if err != nil {
		return nil, fmt.Errorf("list held messages for target: %w", err)
	}
	defer rows.Close()
	return scanHeldMessages(rows)
}

// RemoveHeldMessage deletes one held message.
func (s *Store) RemoveHeldMessage(id int64) error {
	res, err := s.db.Exec(`DELETE FROM held_messages WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("remove held message: %w", err)
	}
	return requireAffectedOp(res, "remove held message", "held message", id)
}

// RemoveHeldMessagesForTarget deletes held messages for one adapter target.
func (s *Store) RemoveHeldMessagesForTarget(adapter, target string) error {
	if _, err := s.db.Exec(`DELETE FROM held_messages WHERE adapter = ? AND target = ?`, adapter, target); err != nil {
		return fmt.Errorf("remove held messages for target: %w", err)
	}
	return nil
}

// RemoveHeldMessagesForCase deletes held messages that belong to a case,
// except held resolution notices, which lose the case link instead.
func (s *Store) RemoveHeldMessagesForCase(caseID int64) error {
	if _, err := s.db.Exec(`
		UPDATE held_messages SET case_id = NULL
		WHERE case_id = ? AND resolution_notice = 1
	`, caseID); err != nil {
		return fmt.Errorf("remove held messages for case: %w", err)
	}
	if _, err := s.db.Exec(`
		DELETE FROM held_messages WHERE case_id = ? AND resolution_notice = 0
	`, caseID); err != nil {
		return fmt.Errorf("remove held messages for case: %w", err)
	}
	return nil
}

func scanHeldMessages(rows *sql.Rows) ([]HeldMessage, error) {
	var out []HeldMessage
	for rows.Next() {
		msg, err := scanHeld(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *msg)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []HeldMessage{}
	}
	return out, nil
}

func scanHeld(row caseScanner) (*HeldMessage, error) {
	var msg HeldMessage
	var caseID sql.NullInt64
	var ends, heldAt string
	var resolution int
	var noticeID, source, subject, topic, severity, title, body, kind string
	var noticeTime, receivedAt, digest sql.NullString
	if err := row.Scan(&msg.ID, &caseID, &msg.Adapter, &msg.Target, &ends, &heldAt, &resolution, &noticeID, &source, &subject, &topic, &severity, &noticeTime, &receivedAt, &title, &body, &kind, &digest); err != nil {
		return nil, err
	}
	msg.ResolutionNotice = resolution != 0
	if caseID.Valid {
		id := caseID.Int64
		msg.CaseID = &id
	}
	t, err := parseTime(ends)
	if err != nil {
		return nil, err
	}
	msg.WindowEndsAt = t
	held, err := parseTime(heldAt)
	if err != nil {
		return nil, err
	}
	msg.HeldAt = held
	content, err := scanDelivery(&noticeID, &source, &subject, &topic, &severity, noticeTime, receivedAt, &title, &body, &kind, digest)
	if err != nil {
		return nil, err
	}
	msg.DeliveryContent = content
	return &msg, nil
}

// ListDueHeldMessages returns held messages whose window has ended.
func (s *Store) ListDueHeldMessages(now time.Time) ([]HeldMessage, error) {
	rows, err := s.db.Query(`
		SELECT `+heldColumns+`
		FROM held_messages
		WHERE window_ends_at <= ?
		ORDER BY window_ends_at, id
	`, formatTime(now))
	if err != nil {
		return nil, fmt.Errorf("list due held messages: %w", err)
	}
	defer rows.Close()
	return scanHeldMessages(rows)
}
