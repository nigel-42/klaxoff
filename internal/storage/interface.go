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

	GetTopicConfig(topic string) (*TopicConfig, error)
	SaveTopicConfig(cfg TopicConfig) error
	ListTopics() ([]string, error)
	AddTopic(cfg TopicConfig) error
	DeleteTopic(topic string) error
	EditTopicEscalation(topic, severity, definition string) error
	EditTopicAckLimits(topic, ackLimits string) error

	ListMuteSchedules() ([]MuteSchedule, error)
	SaveMuteSchedule(schedule MuteSchedule) error
	AddMuteSchedule(schedule MuteSchedule) (*MuteSchedule, error)
	DeleteMuteSchedule(id int64) error

	ListRoutingRules() ([]RoutingRule, error)
	SaveRoutingRules(rules []RoutingRule) error
	AddRoutingRule(rule RoutingRule) (*RoutingRule, error)
	DeleteRoutingRule(id int64) error

	GetTarget(id int64) (*Target, error)
	ListTargets() ([]Target, error)
	SaveTarget(target Target) error
	CreateTarget(target Target) (*Target, error)
	DeleteTarget(id int64) error

	GetInfluentAdapterConfig(name string) (*AdapterConfig, error)
	SaveInfluentAdapterConfig(cfg AdapterConfig) error
	GetEffluentAdapterConfig(name string) (*AdapterConfig, error)
	SaveEffluentAdapterConfig(cfg AdapterConfig) error
	ListEffluentAdapterConfig() ([]AdapterConfig, error)

	GetTimezone() (string, error)
	SetTimezone(timezone string) error
	GetRetentionSettings() (RetentionSettings, error)
	SaveRetentionSettings(settings RetentionSettings) error
	SetMessageLogMaxDays(days int) error
	SetMessageLogMaxSize(size int64) error
	SeedSetupIfEmpty(setup SetupValues) error

	AppendInputLog(entry InputLogEntry) (*InputLogEntry, error)
	ReadInputLog() ([]InputLogEntry, error)
	PruneInputLog(now time.Time) error
	SaveIncomingNotice(write IncomingNoticeWrite) error

	AppendOutputLog(entry OutputLogEntry) (*OutputLogEntry, error)
	ReadOutputLog() ([]OutputLogEntry, error)
	PruneOutputLog(now time.Time) error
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
	ID               int64
	CaseID           *int64
	DueAt            time.Time
	Payload          string
	ResolutionNotice bool
}

// OutboxEntry is a send whose delivery receipt has not been confirmed.
type OutboxEntry struct {
	ID               int64
	CaseID           *int64
	NextAttemptAt    time.Time
	Payload          string
	ResolutionNotice bool
}

// TopicConfig is the full stored definition for one dotted topic name.
// Escalations are keyed by severity. The nested JSON shapes stay open until
// the full schema is designed.
type TopicConfig struct {
	Topic         string
	Configuration string
	Escalations   map[string]string
	AckLimits     string
}

// MuteSchedule is a mute for one topic and target.
type MuteSchedule struct {
	ID       int64
	Topic    string
	Target   string
	Schedule string
}

// RoutingRule is one stored routing rule.
type RoutingRule struct {
	ID   int64
	Rule string
}

// Target is one recipient and channel target.
type Target struct {
	ID         int64
	Definition string
}

// AdapterConfig is a plugin settings blob and its version. Storage saves the
// blob as given; the core asks the plugin to validate before calling save.
type AdapterConfig struct {
	Name        string
	Settings    string
	BlobVersion int
}

// RetentionSettings are the log prune thresholds. Defaults are 30 days and
// 32 MiB per log. A saved message_log_max_size is left unchanged.
type RetentionSettings struct {
	MessageLogMaxDays int
	MessageLogMaxSize int64
}

const (
	DefaultTimezone          = "UTC"
	DefaultMessageLogMaxDays = 30
	DefaultMessageLogMaxSize = 32 << 20
	settingTimezone          = "timezone"
	settingMessageLogMaxDays = "message_log_max_days"
	settingMessageLogMaxSize = "message_log_max_size"
)

// SetupValues are database setup values used only to seed an empty database.
// They are not the ongoing configured state of timezone or log retention.
type SetupValues struct {
	Timezone          string
	MessageLogMaxDays int
	MessageLogMaxSize int64
}

// InputLogEntry is one stored incoming notice or user action.
type InputLogEntry struct {
	ID         int64
	ReceivedAt time.Time
	Payload    string
}

// IncomingNoticeWrite is the set of writes for one incoming notice. All of
// them succeed in one transaction, or none of them do.
type IncomingNoticeWrite struct {
	Log                   InputLogEntry
	OpenCase              *Case
	UpdateCase            *Case
	CloseCase             *int64
	ClearScheduledForCase *int64
	Scheduled             *ScheduledMessage
	ResolutionNotices     []ScheduledMessage
}

// OutputLogEntry is one delivery record.
type OutputLogEntry struct {
	ID              int64
	RecordedAt      time.Time
	CaseID          *int64
	Target          string
	EscalationLevel int
	Result          string
	Receipt         string
}
