package storage

import (
	"context"
	"time"
)

const (
	// KindNotice is a normal outbound notice.
	KindNotice = "notice"
	// KindResolutionNotice is a case-resolution notice.
	KindResolutionNotice = "resolution_notice"
	// KindDigest is a summarized consolidation digest.
	KindDigest = "digest"
)

// Storage is the database-agnostic persistence interface. SQLite is the
// current implementation.
type Storage interface {
	Close() error
	SchemaVersion() (int, error)
	RecordSchemaVersion(version int) error
	ValidateSchema() error

	FindOpenCase(source, subject string) (*Case, error)
	GetCase(id int64) (*Case, error)
	OpenCase(c Case) (*Case, error)
	UpdateSeverity(id int64, severity string) error
	UpdateEscalationState(id int64, state EscalationState) error
	RemoveCase(id int64) error
	ListOpenCases() ([]Case, error)
	ListOpenCasesForTopic(topic string) ([]Case, error)
	ListCasesDueForEscalation(now time.Time) ([]Case, error)
	NextEscalationDueAt() (*time.Time, error)

	AddScheduledMessage(msg ScheduledMessage) (*ScheduledMessage, error)
	NextScheduledDueAt() (*time.Time, error)
	ListDueScheduledMessages(now time.Time) ([]ScheduledMessage, error)
	ListScheduledMessages() ([]ScheduledMessage, error)
	ListScheduledMessagesForCase(caseID int64) ([]ScheduledMessage, error)
	ListScheduledMessagesForTarget(adapter, target string) ([]ScheduledMessage, error)
	ScheduledMessageLive(id int64) (bool, error)
	RemoveScheduledMessage(id int64) error
	RemoveScheduledMessagesForCase(caseID int64) error
	RemoveScheduledMessagesForTarget(adapter, target string) error
	RecordNextScheduledMessage(msg ScheduledMessage) (*ScheduledMessage, error)

	MoveScheduledMessageToOutbox(scheduledID int64, nextAttemptAt time.Time) (*OutboxEntry, error)
	AcknowledgeReceipt(outboxID int64) error
	UpdateOutboxNextAttempt(outboxID int64, nextAttemptAt time.Time) error
	RemoveOutboxEntriesForCase(caseID int64) error
	RemoveOutboxEntriesForTarget(adapter, target string) error
	ListDueOutboxEntries(now time.Time) ([]OutboxEntry, error)
	ListOutboxEntries() ([]OutboxEntry, error)
	GetOutboxEntry(id int64) (*OutboxEntry, error)
	NextOutboxDueAt() (*time.Time, error)
	RecordOutboxAttempt(outboxID int64, attempt int, firstAttemptAt, nextAttemptAt time.Time) error

	GetTopicConfig(topic string) (*TopicConfig, error)
	SaveTopicConfig(cfg TopicConfig) error
	ListTopics() ([]string, error)
	AddTopic(cfg TopicConfig) error
	DeleteTopic(topic string) error
	TopicStored(topic string) (bool, error)
	SeedTopicsIfMissing(topics []TopicConfig) error
	GetRoutingRule(topic, severity string) (*RoutingRule, error)

	ListMuteRules(topic, severity string, level int, adapter, target string) ([]MuteRule, error)

	ListRoutingRules() ([]RoutingRule, error)
	SaveRoutingRules(rules []RoutingRule) error
	AddRoutingRule(rule RoutingRule) (*RoutingRule, error)
	DeleteRoutingRule(topic, severity string) error

	GetTarget(adapter, name string) (*Target, error)
	ListTargets() ([]Target, error)
	SaveTarget(target Target) error
	CreateTarget(target Target) (*Target, error)
	DeleteTarget(adapter, name string) error
	MarkTargetDead(adapter, name string) error
	RestartTarget(adapter, name string) error
	TargetDead(adapter, name string) (bool, error)
	PublishTargets(ctx context.Context, adapter string, targets []string) error

	ListSources(adapter string) ([]string, error)
	ListAllSources() ([]Source, error)
	PublishSources(ctx context.Context, adapter string, sources []string) error

	ListAckSources(adapter string) ([]string, error)
	ListAllAckSources() ([]AckSource, error)
	PublishAckSources(ctx context.Context, adapter string, ackSources []string) error
	AckSourcePublished(adapter, name string) (bool, error)

	GetCaseAck(caseID int64, adapter, target string) (*CaseAck, error)
	SaveCaseAck(ack CaseAck) error
	ListCaseAcks(caseID int64) ([]CaseAck, error)
	DeleteCaseAcksForCase(caseID int64) error

	MintActionToken(token ActionToken) (plaintext string, err error)
	LookupActionToken(plaintext string, now time.Time) (*ActionToken, error)
	ListActionTokens() ([]ActionToken, error)
	DeleteActionTokensForCase(caseID int64) error
	DeleteActionTokensForTarget(adapter, target string) error
	DeleteAllActionTokens() error
	PruneExpiredActionTokens(now time.Time) error

	AddHeldMessage(msg HeldMessage) (*HeldMessage, error)
	ListHeldMessages() ([]HeldMessage, error)
	ListHeldMessagesForCase(caseID int64) ([]HeldMessage, error)
	ListHeldMessagesForTarget(adapter, target string) ([]HeldMessage, error)
	RemoveHeldMessage(id int64) error
	RemoveHeldMessagesForCase(caseID int64) error
	RemoveHeldMessagesForTarget(adapter, target string) error

	GetInfluentAdapterConfig(name string) (*AdapterConfig, error)
	SaveInfluentAdapterConfig(cfg AdapterConfig) error
	ListInfluentAdapterConfig() ([]AdapterConfig, error)
	GetEffluentAdapterConfig(name string) (*AdapterConfig, error)
	SaveEffluentAdapterConfig(cfg AdapterConfig) error
	ListEffluentAdapterConfig() ([]AdapterConfig, error)

	GetKindSettings(kind string) (*KindSettings, error)
	SaveKindSettings(item KindSettings) error
	ListKindSettings() ([]KindSettings, error)
	CreateKindRow(table string, row KindRow) (*KindRow, error)
	GetKindRow(table string, id int64) (*KindRow, error)
	GetKindRowByName(table, kind, name string) (*KindRow, error)
	ListKindRows(table, kind string) ([]KindRow, error)
	SaveKindRow(table string, row KindRow) error
	DeleteKindRow(table string, id int64) error
	KindRowReferences(table string, id int64) ([]RowReference, error)
	EnsureKindRow(table, kind, name string) (*KindRow, error)

	GetTimezone() (string, error)
	SetTimezone(timezone string) error
	GetRetentionSettings() (RetentionSettings, error)
	SaveRetentionSettings(settings RetentionSettings) error
	SetMessageLogMaxDays(days int) error
	SetMessageLogMaxSize(size int64) error
	GetMessageLogPruneIntervalSeconds() (int, error)
	SetMessageLogPruneIntervalSeconds(seconds int) error
	GetActionTokenRetention() (ActionTokenRetention, error)
	SaveActionTokenRetention(settings ActionTokenRetention) error
	SeedSetupIfEmpty(setup SetupValues) error

	AppendInputLog(entry InputLogEntry) (*InputLogEntry, error)
	ReadInputLog() ([]InputLogEntry, error)
	QueryInputLog(query InputLogQuery) ([]InputLogEntry, error)
	ReadInputLogPage(afterID int64, limit int, since, until *time.Time) ([]InputLogEntry, error)
	PruneInputLog(now time.Time) error
	SaveIncomingNotice(write IncomingNoticeWrite) error

	AppendOutputLog(entry OutputLogEntry) (*OutputLogEntry, error)
	ReadOutputLog() ([]OutputLogEntry, error)
	QueryOutputLog(query OutputLogQuery) ([]OutputLogEntry, error)
	ReadOutputLogPage(afterID int64, limit int, since, until *time.Time, caseID *int64, target, result string) ([]OutputLogEntry, error)
	PruneOutputLog(now time.Time) error
}

// DeliveryContent is the native notice content stored on cases and delivery rows.
// NoticeID is the source notice id. The row primary key remains ID.
type DeliveryContent struct {
	NoticeID   string
	Source     string
	Subject    string
	Topic      string
	Severity   string
	Time       time.Time
	ReceivedAt time.Time
	Title      string
	Body       string
	Kind       string
	Digest     []DigestItem
}

// DigestItem is one summarized message inside a digest delivery.
type DigestItem struct {
	NoticeID         string      `json:"id"`
	Source           string      `json:"source"`
	Subject          string      `json:"subject"`
	Topic            string      `json:"topic"`
	Severity         string      `json:"severity"`
	Time             time.Time   `json:"time"`
	ReceivedAt       time.Time   `json:"received_at"`
	Title            string      `json:"title"`
	Body             string      `json:"body"`
	ResolutionNotice bool        `json:"resolution_notice,omitempty"`
	Times            []time.Time `json:"times"`
}

// Case is an open stored case. History of resolved cases lives in the logs.
type Case struct {
	ID               int64
	Source           string
	Subject          string
	Topic            string
	Severity         string
	EscalationLevel  int
	NextEscalationAt time.Time
	StartedAt        time.Time
	NoticeID         string
	Time             time.Time
	ReceivedAt       time.Time
	Title            string
	Body             string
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
	ResolutionNotice bool
	Adapter          string
	Target           string
	DeliveryContent
}

// OutboxEntry is a send whose delivery receipt has not been confirmed.
type OutboxEntry struct {
	ID               int64
	CaseID           *int64
	NextAttemptAt    time.Time
	ResolutionNotice bool
	Adapter          string
	Target           string
	FirstAttemptAt   time.Time
	AttemptCount     int
	DeliveryContent
}

// TopicConfig is the full stored definition for one dotted topic name.
type TopicConfig struct {
	Topic  string
	Routes []RoutingRule
}

// RoutingRule is one topic and severity routing definition.
type RoutingRule struct {
	Topic    string
	Severity string
	OneTime  bool
	Levels   []EscalationLevel
}

// EscalationLevel is one level of a topic and severity schedule.
type EscalationLevel struct {
	Level             int
	DurationSeconds   *int
	SkipCrossTopic    bool
	AckTimeoutSeconds int
	AckSources        []string
	Targets           []LevelTarget
}

// LevelTarget is one effluent target on one escalation level.
type LevelTarget struct {
	Adapter                    string
	Target                     string
	RepeatSeconds              *int
	ResolutionNotice           bool
	ConsolidationQuantity      *int
	ConsolidationPeriodSeconds *int
	Mutes                      []MuteRule
}

// MuteRule is one range mute for a target on a level. Rules are stored in
// position order.
type MuteRule struct {
	Position  int
	Days      []string
	StartTime string
	EndTime   string
	Date      string
	FromAt    string
	UntilAt   string
}

// Target is one published effluent target, keyed by adapter and name.
type Target struct {
	ID                         int64
	Adapter                    string
	Name                       string
	Enabled                    bool
	ConsolidationQuantity      *int
	ConsolidationPeriodSeconds *int
	Dead                       bool
}

// CaseAck is a live ack for one case and target.
type CaseAck struct {
	CaseID  int64
	Adapter string
	Target  string
	AckedAt time.Time
}

const (
	// ActionKindAck is an acknowledgement action token.
	ActionKindAck = "ack"
	// ActionKindResolve is a user-resolve action token.
	ActionKindResolve = "resolve"
)

// ActionToken is a stored hashed action token. Plaintext is never stored.
type ActionToken struct {
	TokenHash  string
	Salt       string
	CaseID     int64
	Adapter    string
	Target     string
	ActionKind string
	CreatedAt  time.Time
}

// ActionTokenRetention is mutually exclusive count or TTL retention.
// Count mode is the default. MaxPerTarget 0 with a zero TTL means the default cap.
type ActionTokenRetention struct {
	MaxPerTarget int
	TTL          time.Duration
}

// HeldMessage is a consolidation hold until the digest window ends.
type HeldMessage struct {
	ID               int64
	CaseID           *int64
	Adapter          string
	Target           string
	WindowEndsAt     time.Time
	HeldAt           time.Time
	ResolutionNotice bool
	DeliveryContent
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
	DefaultTimezone                       = "UTC"
	DefaultMessageLogMaxDays              = 30
	DefaultMessageLogMaxSize              = 32 << 20
	DefaultMessageLogPruneIntervalSeconds = 3600
	// MaxMessageLogMaxDays is the largest whole number of days for which
	// time.Duration(days)*24h does not overflow a signed 64-bit duration.
	MaxMessageLogMaxDays           = 106751
	DefaultActionTokenMaxPerTarget = 10
	settingTimezone                = "timezone"
	settingMessageLogMaxDays       = "message_log_max_days"
	settingMessageLogMaxSize       = "message_log_max_size"
	settingMessageLogPruneInterval = "message_log_prune_interval_seconds"
	settingActionTokenMaxPerTarget = "action_token_max_per_target"
	settingActionTokenTTL          = "action_token_ttl"
)

// SetupValues are database setup values used only to seed an empty database.
// They are not the ongoing configured state of timezone or log retention.
type SetupValues struct {
	Timezone                       string
	MessageLogMaxDays              int
	MessageLogMaxSize              int64
	MessageLogPruneIntervalSeconds int
}

// Source is one published influent source, qualified by adapter.
type Source struct {
	Adapter string
	Name    string
}

// AckSource is one published influent ack source, qualified by adapter.
type AckSource struct {
	Adapter string
	Name    string
}

const (
	DefaultLogQueryLimit = 100
	MaxLogQueryLimit     = 1000
)

// InputLogQuery filters a page of input-log rows. AfterID returns rows with
// id greater than that value. Limit defaults to 100 and is capped at 1000.
type InputLogQuery struct {
	AfterID int64
	Limit   int
	Since   *time.Time
	Until   *time.Time
}

// OutputLogQuery filters a page of output-log rows.
type OutputLogQuery struct {
	AfterID int64
	Limit   int
	Since   *time.Time
	Until   *time.Time
	CaseID  *int64
	Target  string
	Result  string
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
	ClearAcksForCase      *int64
	Scheduled             []ScheduledMessage
	ResolutionNotices     []ScheduledMessage
	Held                  []HeldMessage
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
