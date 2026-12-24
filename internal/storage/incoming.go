package storage

import (
	"fmt"
	"time"
)

// SaveIncomingNotice performs all writes for an incoming notice in one
// database transaction: the input log entry, the case open or close as
// applicable, and a scheduled message due now. All succeed, or none do.
func (s *Store) SaveIncomingNotice(write IncomingNoticeWrite) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("save incoming notice: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	entry := write.Log
	if entry.ReceivedAt.IsZero() {
		entry.ReceivedAt = time.Now().UTC()
	}
	if _, err := tx.Exec(`INSERT INTO input_log (received_at, payload) VALUES (?, ?)`, formatTime(entry.ReceivedAt), entry.Payload); err != nil {
		return fmt.Errorf("save incoming notice: %w", err)
	}

	var openedID int64
	if write.OpenCase != nil {
		c := *write.OpenCase
		if c.Source == "" || c.Subject == "" {
			return fmt.Errorf("save incoming notice: source and subject are required")
		}
		if c.StartedAt.IsZero() {
			c.StartedAt = time.Now().UTC()
		}
		res, err := tx.Exec(`
			INSERT INTO cases (source, subject, topic, severity, escalation_level, next_escalation_at, started_at, notice_id, "time", received_at, title, body)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, c.Source, c.Subject, c.Topic, c.Severity, c.EscalationLevel, formatTime(c.NextEscalationAt), formatTime(c.StartedAt), c.NoticeID, formatTime(c.Time), formatTime(c.ReceivedAt), c.Title, c.Body)
		if err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
		openedID, err = res.LastInsertId()
		if err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
	}

	if write.UpdateCase != nil {
		c := *write.UpdateCase
		if c.ID == 0 {
			return fmt.Errorf("save incoming notice: update case id is required")
		}
		res, err := tx.Exec(`
			UPDATE cases SET topic = ?, severity = ?, escalation_level = ?, next_escalation_at = ?, notice_id = ?, "time" = ?, received_at = ?, title = ?, body = ? WHERE id = ?
		`, c.Topic, c.Severity, c.EscalationLevel, formatTime(c.NextEscalationAt), c.NoticeID, formatTime(c.Time), formatTime(c.ReceivedAt), c.Title, c.Body, c.ID)
		if err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
		if err := requireAffected(res, "save incoming notice", c.ID); err != nil {
			return err
		}
	}

	if write.ClearScheduledForCase != nil {
		if _, err := tx.Exec(`DELETE FROM scheduled_messages WHERE case_id = ?`, *write.ClearScheduledForCase); err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
	}
	if write.ClearAcksForCase != nil {
		if _, err := tx.Exec(`DELETE FROM case_acks WHERE case_id = ?`, *write.ClearAcksForCase); err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
	}

	if write.CloseCase != nil {
		id := *write.CloseCase
		if err := closeCasePending(tx, id); err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
		res, err := tx.Exec(`DELETE FROM cases WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
		if err := requireAffected(res, "save incoming notice", id); err != nil {
			return err
		}
	}

	for _, msg := range write.Scheduled {
		if msg.CaseID == nil && openedID != 0 {
			id := openedID
			msg.CaseID = &id
		}
		if err := insertScheduled(tx, msg); err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
	}
	for _, msg := range write.ResolutionNotices {
		msg.ResolutionNotice = true
		msg.Kind = KindResolutionNotice
		msg.CaseID = nil
		if err := insertScheduled(tx, msg); err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
	}
	for _, held := range write.Held {
		if held.CaseID == nil && openedID != 0 && !held.ResolutionNotice {
			id := openedID
			held.CaseID = &id
		}
		if err := insertHeld(tx, held); err != nil {
			return fmt.Errorf("save incoming notice: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save incoming notice: %w", err)
	}
	return nil
}

func insertScheduled(tx execer, msg ScheduledMessage) error {
	if msg.DueAt.IsZero() {
		return fmt.Errorf("scheduled message due time is required")
	}
	normalizeDelivery(&msg.DeliveryContent, msg.ResolutionNotice)
	if msg.Kind == KindResolutionNotice {
		msg.ResolutionNotice = true
	}
	args, err := deliveryArgs(msg.DeliveryContent)
	if err != nil {
		return err
	}
	insertArgs := append([]any{nullableID(msg.CaseID), formatTime(msg.DueAt), boolToInt(msg.ResolutionNotice), msg.Adapter, msg.Target}, args...)
	_, err = tx.Exec(`
		INSERT INTO scheduled_messages (case_id, due_at, resolution_notice, adapter, target, notice_id, source, subject, topic, severity, "time", received_at, title, body, kind, digest)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, insertArgs...)
	return err
}

func insertHeld(tx execer, msg HeldMessage) error {
	if msg.WindowEndsAt.IsZero() {
		return fmt.Errorf("held message window end is required")
	}
	if msg.HeldAt.IsZero() {
		return fmt.Errorf("held message original time is required")
	}
	normalizeDelivery(&msg.DeliveryContent, msg.ResolutionNotice)
	if msg.Kind == KindResolutionNotice {
		msg.ResolutionNotice = true
	}
	args, err := deliveryArgs(msg.DeliveryContent)
	if err != nil {
		return err
	}
	insertArgs := append([]any{nullableID(msg.CaseID), msg.Adapter, msg.Target, formatTime(msg.WindowEndsAt), formatTime(msg.HeldAt), boolToInt(msg.ResolutionNotice)}, args...)
	_, err = tx.Exec(`
		INSERT INTO held_messages (case_id, adapter, target, window_ends_at, held_at, resolution_notice, notice_id, source, subject, topic, severity, "time", received_at, title, body, kind, digest)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, insertArgs...)
	return err
}

// closeCasePending drops ordinary pending work for a case. Held resolution
// notices keep their flag and lose the case link so closing the case cannot
// drop them or violate the cases foreign key.
func closeCasePending(tx execer, id int64) error {
	if _, err := tx.Exec(`
		UPDATE scheduled_messages SET case_id = NULL
		WHERE case_id = ? AND resolution_notice = 1
	`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM scheduled_messages WHERE case_id = ? AND resolution_notice = 0
	`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE outbox SET case_id = NULL
		WHERE case_id = ? AND resolution_notice = 1
	`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM outbox WHERE case_id = ? AND resolution_notice = 0
	`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE held_messages SET case_id = NULL
		WHERE case_id = ? AND resolution_notice = 1
	`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM held_messages WHERE case_id = ? AND resolution_notice = 0
	`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM case_acks WHERE case_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM action_tokens WHERE case_id = ?`, id); err != nil {
		return err
	}
	return nil
}
