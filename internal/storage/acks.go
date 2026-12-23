package storage

import (
	"database/sql"
	"fmt"
)

// GetCaseAck returns the live ack for one case and target.
func (s *Store) GetCaseAck(caseID int64, adapter, target string) (*CaseAck, error) {
	var ack CaseAck
	var acked string
	err := s.db.QueryRow(`
		SELECT case_id, adapter, target, acked_at
		FROM case_acks WHERE case_id = ? AND adapter = ? AND target = ?
	`, caseID, adapter, target).Scan(&ack.CaseID, &ack.Adapter, &ack.Target, &acked)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get case ack: %w", err)
	}
	t, err := parseTime(acked)
	if err != nil {
		return nil, fmt.Errorf("get case ack: %w", err)
	}
	ack.AckedAt = t
	return &ack, nil
}

// SaveCaseAck stores a live ack. Ack behavior itself stays in #20.
func (s *Store) SaveCaseAck(ack CaseAck) error {
	if ack.CaseID == 0 || ack.Adapter == "" || ack.Target == "" {
		return fmt.Errorf("save case ack: case, adapter, and target are required")
	}
	if ack.AckedAt.IsZero() {
		return fmt.Errorf("save case ack: ack time is required")
	}
	if _, err := s.db.Exec(`
		INSERT INTO case_acks (case_id, adapter, target, acked_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(case_id, adapter, target) DO UPDATE SET acked_at = excluded.acked_at
	`, ack.CaseID, ack.Adapter, ack.Target, formatTime(ack.AckedAt)); err != nil {
		return fmt.Errorf("save case ack: %w", err)
	}
	return nil
}

// ListCaseAcks returns live acks for a case.
func (s *Store) ListCaseAcks(caseID int64) ([]CaseAck, error) {
	rows, err := s.db.Query(`
		SELECT case_id, adapter, target, acked_at
		FROM case_acks WHERE case_id = ? ORDER BY adapter, target
	`, caseID)
	if err != nil {
		return nil, fmt.Errorf("list case acks: %w", err)
	}
	defer rows.Close()

	var out []CaseAck
	for rows.Next() {
		var ack CaseAck
		var acked string
		if err := rows.Scan(&ack.CaseID, &ack.Adapter, &ack.Target, &acked); err != nil {
			return nil, fmt.Errorf("list case acks: %w", err)
		}
		t, err := parseTime(acked)
		if err != nil {
			return nil, fmt.Errorf("list case acks: %w", err)
		}
		ack.AckedAt = t
		out = append(out, ack)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list case acks: %w", err)
	}
	if out == nil {
		out = []CaseAck{}
	}
	return out, nil
}

// DeleteCaseAcksForCase removes live acks for a case.
func (s *Store) DeleteCaseAcksForCase(caseID int64) error {
	if _, err := s.db.Exec(`DELETE FROM case_acks WHERE case_id = ?`, caseID); err != nil {
		return fmt.Errorf("delete case acks: %w", err)
	}
	return nil
}
