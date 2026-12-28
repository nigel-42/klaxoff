package storage

import (
	"database/sql"
	"fmt"
	"time"
)

const timeLayout = "2006-01-02T15:04:05.000000000Z"

const caseColumns = `id, source, subject, topic, severity, escalation_level, next_escalation_at, started_at, notice_id, "time", received_at, title, body`

// GetCase looks up an open case by id. A missing or closed case returns (nil, nil).
func (s *Store) GetCase(id int64) (*Case, error) {
	row := s.db.QueryRow(`
		SELECT `+caseColumns+`
		FROM cases
		WHERE id = ?
	`, id)
	c, err := scanCase(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get case: %w", err)
	}
	return c, nil
}

// FindOpenCase looks up the open case for a source and subject.
// A missing case returns (nil, nil).
func (s *Store) FindOpenCase(source, subject string) (*Case, error) {
	row := s.db.QueryRow(`
		SELECT `+caseColumns+`
		FROM cases
		WHERE source = ? AND subject = ?
	`, source, subject)
	c, err := scanCase(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find open case: %w", err)
	}
	return c, nil
}

// OpenCase inserts a new open case. One open case is allowed per source and subject.
func (s *Store) OpenCase(c Case) (*Case, error) {
	if c.Source == "" || c.Subject == "" {
		return nil, fmt.Errorf("open case: source and subject are required")
	}
	if c.StartedAt.IsZero() {
		c.StartedAt = time.Now().UTC()
	}
	res, err := s.db.Exec(`
		INSERT INTO cases (source, subject, topic, severity, escalation_level, next_escalation_at, started_at, notice_id, "time", received_at, title, body)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, c.Source, c.Subject, c.Topic, c.Severity, c.EscalationLevel, formatTime(c.NextEscalationAt), formatTime(c.StartedAt), c.NoticeID, formatTime(c.Time), formatTime(c.ReceivedAt), c.Title, c.Body)
	if err != nil {
		return nil, fmt.Errorf("open case: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("open case: %w", err)
	}
	c.ID = id
	return &c, nil
}

// UpdateSeverity changes the severity of an open case.
func (s *Store) UpdateSeverity(id int64, severity string) error {
	res, err := s.db.Exec(`UPDATE cases SET severity = ? WHERE id = ?`, severity, id)
	if err != nil {
		return fmt.Errorf("update severity: %w", err)
	}
	return requireAffected(res, "update severity", id)
}

// UpdateEscalationState changes the escalation level and next escalation time.
func (s *Store) UpdateEscalationState(id int64, state EscalationState) error {
	res, err := s.db.Exec(`
		UPDATE cases SET escalation_level = ?, next_escalation_at = ? WHERE id = ?
	`, state.Level, formatTime(state.NextEscalationAt), id)
	if err != nil {
		return fmt.Errorf("update escalation state: %w", err)
	}
	return requireAffected(res, "update escalation state", id)
}

// RemoveCase deletes an open case when it is resolved, along with its
// scheduled messages and outbox entries.
func (s *Store) RemoveCase(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("remove case: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := closeCasePending(tx, id); err != nil {
		return fmt.Errorf("remove case: %w", err)
	}
	res, err := tx.Exec(`DELETE FROM cases WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("remove case: %w", err)
	}
	if err := requireAffected(res, "remove case", id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("remove case: %w", err)
	}
	return nil
}

// ListOpenCases returns every open case, for recovery after a restart.
func (s *Store) ListOpenCases() ([]Case, error) {
	rows, err := s.db.Query(`
		SELECT ` + caseColumns + `
		FROM cases
		ORDER BY id
	`)
	if err != nil {
		return nil, fmt.Errorf("list open cases: %w", err)
	}
	defer rows.Close()

	var out []Case
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, fmt.Errorf("list open cases: %w", err)
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list open cases: %w", err)
	}
	if out == nil {
		out = []Case{}
	}
	return out, nil
}

// ListCasesDueForEscalation returns open cases whose next escalation time is
// at or before now. Cases with no next escalation time are left out.
func (s *Store) ListCasesDueForEscalation(now time.Time) ([]Case, error) {
	rows, err := s.db.Query(`
		SELECT `+caseColumns+`
		FROM cases
		WHERE next_escalation_at IS NOT NULL AND next_escalation_at != '' AND next_escalation_at <= ?
		ORDER BY next_escalation_at, id
	`, formatTime(now))
	if err != nil {
		return nil, fmt.Errorf("list cases due for escalation: %w", err)
	}
	defer rows.Close()

	var out []Case
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, fmt.Errorf("list cases due for escalation: %w", err)
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list cases due for escalation: %w", err)
	}
	if out == nil {
		out = []Case{}
	}
	return out, nil
}

// NextEscalationDueAt returns the earliest next_escalation_at among open cases.
// A nil time means no open case has a next escalation time.
func (s *Store) NextEscalationDueAt() (*time.Time, error) {
	var due sql.NullString
	err := s.db.QueryRow(`
		SELECT next_escalation_at FROM cases
		WHERE next_escalation_at IS NOT NULL AND next_escalation_at != ''
		ORDER BY next_escalation_at, id LIMIT 1
	`).Scan(&due)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("next escalation due time: %w", err)
	}
	if !due.Valid || due.String == "" {
		return nil, nil
	}
	t, err := parseTime(due.String)
	if err != nil {
		return nil, fmt.Errorf("next escalation due time: %w", err)
	}
	return &t, nil
}

// ListOpenCasesForTopic returns open cases stored for one topic.
func (s *Store) ListOpenCasesForTopic(topic string) ([]Case, error) {
	rows, err := s.db.Query(`
		SELECT `+caseColumns+`
		FROM cases
		WHERE topic = ?
		ORDER BY id
	`, topic)
	if err != nil {
		return nil, fmt.Errorf("list open cases for topic: %w", err)
	}
	defer rows.Close()

	var out []Case
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, fmt.Errorf("list open cases for topic: %w", err)
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list open cases for topic: %w", err)
	}
	if out == nil {
		out = []Case{}
	}
	return out, nil
}

type caseScanner interface {
	Scan(dest ...any) error
}

func scanCase(row caseScanner) (*Case, error) {
	var c Case
	var next sql.NullString
	var started string
	var noticeTime, receivedAt sql.NullString
	if err := row.Scan(&c.ID, &c.Source, &c.Subject, &c.Topic, &c.Severity, &c.EscalationLevel, &next, &started, &c.NoticeID, &noticeTime, &receivedAt, &c.Title, &c.Body); err != nil {
		return nil, err
	}
	startedAt, err := parseTime(started)
	if err != nil {
		return nil, err
	}
	c.StartedAt = startedAt
	if next.Valid && next.String != "" {
		nextAt, err := parseTime(next.String)
		if err != nil {
			return nil, err
		}
		c.NextEscalationAt = nextAt
	}
	t, err := scanOptionalTime(noticeTime)
	if err != nil {
		return nil, err
	}
	c.Time = t
	received, err := scanOptionalTime(receivedAt)
	if err != nil {
		return nil, err
	}
	c.ReceivedAt = received
	return &c, nil
}

func formatTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(timeLayout)
}

func parseTime(value string) (time.Time, error) {
	t, err := time.Parse(timeLayout, value)
	if err != nil {
		t, err = time.Parse(time.RFC3339, value)
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("parse time %q: %w", value, err)
	}
	return t.UTC(), nil
}

func requireAffected(res sql.Result, op string, id int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if n == 0 {
		return fmt.Errorf("%s: case %d not found", op, id)
	}
	return nil
}
