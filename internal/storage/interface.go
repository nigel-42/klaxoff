package storage

import "time"

// Storage is the database-agnostic persistence interface. SQLite is the
// current implementation.
type Storage interface {
	Close() error
	SchemaVersion() (int, error)
	RecordSchemaVersion(version int) error
	ValidateSchema() error
	AttemptMigration() error

	FindOpenCase(source, subject string) (*Case, error)
	OpenCase(c Case) (*Case, error)
	UpdateSeverity(id int64, severity string) error
	UpdateEscalationState(id int64, state EscalationState) error
	RemoveCase(id int64) error
	ListOpenCases() ([]Case, error)
}

// Case is an open stored case. History of resolved cases lives in the logs.
type Case struct {
	ID               int64
	Source           string
	Subject          string
	Severity         string
	EscalationLevel  int
	NextEscalationAt time.Time
	StartedAt        time.Time
}

// EscalationState is the time-based escalation position of a case.
type EscalationState struct {
	Level            int
	NextEscalationAt time.Time
}
