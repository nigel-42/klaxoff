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

	AddScheduledMessage(msg ScheduledMessage) (*ScheduledMessage, error)
	ListDueScheduledMessages(now time.Time) ([]ScheduledMessage, error)
	ScheduledMessageLive(id int64) (bool, error)
	RemoveScheduledMessagesForCase(caseID int64) error
	RecordNextScheduledMessage(msg ScheduledMessage) (*ScheduledMessage, error)

	MoveScheduledMessageToOutbox(scheduledID int64, nextAttemptAt time.Time) (*OutboxEntry, error)
	AcknowledgeReceipt(outboxID int64) error
	UpdateOutboxNextAttempt(outboxID int64, nextAttemptAt time.Time) error
	RemoveOutboxEntriesForCase(caseID int64) error
	ListDueOutboxEntries(now time.Time) ([]OutboxEntry, error)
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

// ScheduledMessage is a durable later send. CaseID is empty for work that is
// not tied to a case.
type ScheduledMessage struct {
	ID      int64
	CaseID  *int64
	DueAt   time.Time
	Payload string
}

// OutboxEntry is a send whose delivery receipt has not been confirmed.
type OutboxEntry struct {
	ID            int64
	CaseID        *int64
	NextAttemptAt time.Time
	Payload       string
}
