# Storage interface

The database-agnostic contract is `storage.Storage`. `storage.Store` is the SQLite implementation (`var _ Storage = (*Store)(nil)`). Schema version stays `1` until Klaxoff 1.0.

## Open and schema

```go
func Open(path string) (*Store, error)
```

- Empty path fails.
- Parent directories are created with mode `0755`.
- SQLite uses one open connection and `PRAGMA foreign_keys = ON`.
- Fresh database (no schema version and no user tables): apply current schema, record version `1`, validate.
- Existing version `1`: validate tables and required columns; extra tables fail. Then apply current indexes with `CREATE INDEX IF NOT EXISTS`.
- Any other existing version: fail launch; do not migrate.

```go
const CurrentSchemaVersion = 1
```

Times are stored as UTC `2006-01-02T15:04:05.000000000Z`. Reads also accept RFC3339.

## Transactional boundaries

| Method | Boundary |
| --- | --- |
| `SaveIncomingNotice` | One transaction: input log, optional open/update/close case, clear scheduled/acks, scheduled rows, resolution notices, held rows |
| `MoveScheduledMessageToOutbox` | One transaction: insert outbox row and delete the scheduled row |
| `PublishSources` / `PublishAckSources` | One transaction replacing that adapter's list |
| `PublishTargets` | One transaction replacing targets and dropping removed targets' scheduled, outbox, held, and action-token rows |
| `SaveTopicConfig` / `AddTopic` / seed replace | One transaction replacing that topic's routing rows |
| `DeleteTopic` | One transaction deleting that topic's routing rows |
| `MintActionToken` | One transaction: prune expired TTL tokens, insert, trim count-mode tokens |
| `PruneInputLog` | One transaction: age delete, then size delete |
| `PruneOutputLog` | One transaction: age delete, then size delete |
| Schema apply | One transaction for tables, indexes, and version |

`AcknowledgeReceipt` deletes the outbox row. A missing id is ignored.

Closing a case keeps resolution-notice scheduled, outbox, and held rows, clears their `case_id`, and deletes ordinary pending work, case acks, and action tokens for that case.

## `storage.Storage`

```go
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
```

Missing lookups return `(nil, nil)` unless noted: `FindOpenCase`, `GetCase`, `GetTopicConfig`, `GetRoutingRule`, `GetTarget`, `GetCaseAck`, `LookupActionToken`, `GetOutboxEntry`, adapter config getters.

`QueryInputLog` / `ReadInputLogPage` and `QueryOutputLog` / `ReadOutputLogPage` return rows with `id` greater than `after_id`, ordered by `id`. Limit defaults to `100` and is capped at `1000`. `since` and `until` filter `received_at` or `recorded_at`. Schema version stays `1`.

`SaveInfluentAdapterConfig` / `SaveEffluentAdapterConfig` upsert the blob as given. Storage does not call `ValidateConfig`.

`MintActionToken` stores a salted SHA-256 hash and returns 32-byte hex plaintext. Plaintext is never stored.

`FindOpenCase` uses unique `(source, subject)`.

`GetMessageLogPruneIntervalSeconds` returns `3600` when the key is unset. `SaveRetentionSettings`, `SetMessageLogMaxDays`, `SetMessageLogMaxSize`, and `SetMessageLogPruneIntervalSeconds` reject invalid values: negative day or size limits, day limits above `106751`, and prune intervals `< 1`. `0` is accepted for the day and size limits.

`PruneInputLog` and `PruneOutputLog` read stored retention, run age pruning then size pruning in one transaction, and do not `VACUUM`. When `message_log_max_days == 0` or `message_log_max_size == 0`, the log is wiped. When `message_log_max_size > 0`, the newest row is kept even if it alone exceeds the size limit.

## Delivery kinds

| Constant | Value |
| --- | --- |
| `storage.KindNotice` | `notice` |
| `storage.KindResolutionNotice` | `resolution_notice` |
| `storage.KindDigest` | `digest` |

Digest JSON on scheduled, outbox, and held rows uses `storage.DigestItem` with keys `id`, `source`, `subject`, `topic`, `severity`, `time`, `received_at`, `title`, `body`, `resolution_notice`, `times`.

## Schema version 1

Required tables and columns:

| Table | Columns |
| --- | --- |
| `schema_version` | `id`, `version` |
| `cases` | `id`, `source`, `subject`, `topic`, `severity`, `escalation_level`, `next_escalation_at`, `started_at`, `notice_id`, `time`, `received_at`, `title`, `body` |
| `scheduled_messages` | `id`, `case_id`, `due_at`, `resolution_notice`, `adapter`, `target`, `notice_id`, `source`, `subject`, `topic`, `severity`, `time`, `received_at`, `title`, `body`, `kind`, `digest` |
| `outbox` | `id`, `case_id`, `next_attempt_at`, `resolution_notice`, `adapter`, `target`, `first_attempt_at`, `attempt_count`, `notice_id`, `source`, `subject`, `topic`, `severity`, `time`, `received_at`, `title`, `body`, `kind`, `digest` |
| `routing_rules` | `topic`, `severity`, `one_time` |
| `escalation_levels` | `topic`, `severity`, `level`, `duration_seconds`, `skip_cross_topic`, `ack_timeout_seconds` |
| `level_ack_sources` | `topic`, `severity`, `level`, `adapter`, `name` |
| `level_targets` | `topic`, `severity`, `level`, `adapter`, `target`, `repeat_seconds`, `resolution_notice`, `consolidation_quantity`, `consolidation_period_seconds` |
| `mute_rules` | `topic`, `severity`, `level`, `adapter`, `target`, `position`, `days`, `start_time`, `end_time`, `date`, `from_at`, `until_at` |
| `targets` | `adapter`, `name`, `consolidation_quantity`, `consolidation_period_seconds`, `dead` |
| `case_acks` | `case_id`, `adapter`, `target`, `acked_at` |
| `held_messages` | `id`, `case_id`, `adapter`, `target`, `window_ends_at`, `held_at`, `resolution_notice`, `notice_id`, `source`, `subject`, `topic`, `severity`, `time`, `received_at`, `title`, `body`, `kind`, `digest` |
| `sources` | `adapter`, `name` |
| `ack_sources` | `adapter`, `name` |
| `action_tokens` | `token_hash`, `salt`, `case_id`, `adapter`, `target`, `action_kind`, `created_at` |
| `influent_adapter_config` | `name`, `settings`, `blob_version` |
| `effluent_adapter_config` | `name`, `settings`, `blob_version` |
| `settings` | `key`, `value` |
| `input_log` | `id`, `received_at`, `payload` |
| `output_log` | `id`, `recorded_at`, `case_id`, `target`, `escalation_level`, `result`, `receipt` |

Constraints of note:

- `schema_version.id` is `1`
- `cases` unique `(source, subject)`
- `escalation_levels.level` check `0–255`
- `action_tokens.token_hash` primary key
- boolean columns are integers `0` / `1`

Indexes: `scheduled_messages_due_at`, `cases_next_escalation_at`, `action_tokens_case_id`, `action_tokens_target`, `action_tokens_retention`, `input_log_received_at_id` on `input_log(received_at, id)`, `output_log_recorded_at_id` on `output_log(recorded_at, id)`. Fresh databases create these indexes with the schema. Existing version `1` databases receive any missing current indexes at launch. `ValidateSchema` checks tables and columns, not indexes. Schema version stays `1`.

`settings` keys and defaults: [core-knobs-and-topics.md](core-knobs-and-topics.md).
