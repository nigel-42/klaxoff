Superseded in part by [docs/planning/adapterKinds.md](adapterKinds.md). Kind listeners replaced the adapter supervisor named below. Log pruning itself is unchanged.

# Log pruning

This document records decisions agreed so far for step 11, log pruning (issue #21). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 11 is planning pruning of the input and output logs. Retention is already a stored setting. `storage.PruneInputLog` and `storage.PruneOutputLog` already exist. The due-message loop does not call them. This step records when pruning runs, how failures are reported, retention validation, SQLite prune details, and the ordered work for implementation.

This step records the #21 decisions below. It replaces the current size-prune behavior that deletes a newest row when that row alone is larger than `message_log_max_size`. When `message_log_max_size > 0`, keep that single newest row, matching slog file pruning.

The matching implementation is #22. The current schema version is 1. Until Klaxoff 1.0, schema changes stay at version 1. Do not bump the schema version. See [docs/planning/storage.md](storage.md).

Architecture decisions are also recorded in [docs/design.md](../design.md). Current launch, settings, and storage contracts remain in [docs/reference/](../reference/) until #22 updates those manuals.

TTL-mode action tokens are already agreed to be pruned on insert and during log pruning. See [docs/planning/acks.md](acks.md). Each prune pass also calls `PruneExpiredActionTokens`. Count-mode token retention stays on insert.

### Schedule and trigger

Add a configurable setting `message_log_prune_interval_seconds` in the SQLite `settings` table. Launch input `setup_message_log_prune_interval_seconds` seeds that setting only on an empty database, the same way `setup_message_log_max_days` and `setup_message_log_max_size` seed log retention. The default is `3600` (1 hour). The stored value must be `>= 1`.

`setup_message_log_prune_interval_seconds` follows the existing setup-value layers: YAML (`setup_message_log_prune_interval_seconds`), environment (`KLAXOFF_SETUP_MESSAGE_LOG_PRUNE_INTERVAL_SECONDS`), and flag (`--setup-message-log-prune-interval-seconds`). Seeding uses the existing order: defaults, then the config file, then environment variables, then flags. On later launches, when the database is not empty, that launch input does not change the stored interval.

The ongoing interval is the SQLite setting, so it can be changed while Klaxoff is running. Re-read `message_log_prune_interval_seconds` on each cycle, or through the settings read used for that cycle, so a runtime change takes effect without restart. When the key is unset, read the default `3600`. An existing database created before this setting is not empty, so later launches do not seed the missing key.

Run one prune pass immediately on startup, then repeat on the configured interval.

Pruning runs in its own dedicated goroutine. It does not run on the due-message loop. Supervise that goroutine by reusing or mirroring core's supervisor restart and backoff pattern: panic recovery, restart after a crash, and the existing launch-only supervision backoff and consecutive-failure limits (`supervision_restart_backoff_initial`, `supervision_restart_backoff_max`, and `supervision_dead_after_failures`). Graceful shutdown on context cancellation waits for any in-progress pass to finish.

### Failure reporting and independence

`PruneInputLog` and `PruneOutputLog` run independently on each pass. A failure on one log does not skip the other. `PruneExpiredActionTokens` also runs on that pass and does not skip either log prune.

Add internal topic `klaxoffCore.logPruningFailed`. The source is `klaxoffCore`. The subject is `logPruning`.

- `warning` severity when a prune pass returns an error, or when the supervisor catches a panic or crash and restarts the pruner goroutine.
- `critical` severity if the supervisor exhausts retries and stops the pruner.

If `klaxoffCore.logPruningFailed` has no matching route, fall back to slog, per standard internal-topic behavior. An unrouted internal topic is logged as `internal topic has no matching route` and does not emit `klaxoffCore.missingTopic`. Failure to submit the internal notice is logged, and pruning supervision continues.

### Retention semantics and validation

Age pruning runs first: delete rows older than `now - message_log_max_days * 24h`. Then size pruning runs: `message_log_max_size` is a per-log limit, measured as the sum of byte lengths across all columns via `length(CAST(col AS BLOB))`. Size pruning deletes oldest rows first, with `id` as the tie-breaker. Input-log age uses `received_at`. Output-log age uses `recorded_at`.

Validate at launch (`config.Validate`) and at storage save time:

- reject negative values for `message_log_max_days` and `message_log_max_size`
- reject `message_log_prune_interval_seconds < 1`
- reject `message_log_max_days` above the largest whole number of days for which `time.Duration(days) * 24h` does not overflow a signed 64-bit `time.Duration` (`106751`)

Launch validation applies to the setup values `setup_message_log_max_days`, `setup_message_log_max_size`, and `setup_message_log_prune_interval_seconds`. Storage save validation applies to `SaveRetentionSettings`, `SetMessageLogMaxDays`, `SetMessageLogMaxSize`, and the prune-interval save used for `message_log_prune_interval_seconds`. Accept `0` for `message_log_max_days` and `message_log_max_size`. `0` wipes that log on every prune pass. Log writes stay enabled. A later append still records the row; the next prune pass wipes it again if the setting is still `0`.

Oversized single row: when `message_log_max_size > 0`, always keep the single newest row even if it alone exceeds `message_log_max_size`. This matches slog file pruning, which keeps the newest record when that record is larger than the file limit. When `message_log_max_size == 0`, wipe all rows on every pass.

Default retention stays 30 days and 32 MiB per log when those keys are unset.

### SQLite storage details

Add composite indexes on `input_log(received_at, id)` and `output_log(recorded_at, id)` with `CREATE INDEX IF NOT EXISTS`. Apply those indexes on a fresh database and on an existing version 1 database at launch. Storage schema version stays at `1`. `ValidateSchema` currently checks tables and columns, not indexes.

Wrap each log's age delete and size delete in a single transaction, so a failure in the size step does not leave age deletes committed. `PruneInputLog` and `PruneOutputLog` each use their own transaction.

Disk reclamation sticks with SQLite's normal freelist reuse. Do not run `VACUUM` during pruning. That avoids exclusive write locks and temporary disk spikes, and keeps file size bounded at steady state.

No foreign keys reference `input_log` or `output_log`. `output_log.case_id` is a plain integer, not a `REFERENCES cases(id)` column. The logs are diagnostic. Rows tied to open cases are pruned normally and do not affect escalation.

`PruneInputLog` and `PruneOutputLog` already read stored retention settings. #22 keeps that read, adds the transaction, indexes, `0` wipe, and oversized-newest-row rule, and starts calling those methods from the supervised pruner.

## Implementation steps for #22

Each step is one commit and one sub-issue.

- 22.1 Config and settings validation: add `message_log_prune_interval_seconds` and `setup_message_log_prune_interval_seconds` (default `3600`, must be `>= 1`). Seed the interval only on an empty database. Re-read the stored interval so a runtime change can take effect without restart. Validate at `config.Validate` and at storage save time: reject negative `message_log_max_days` and `message_log_max_size`, reject prune interval `< 1`, reject `message_log_max_days` above `106751`, and accept `0` for the day and size limits.
- 22.2 Storage indexes and prune rules: add `CREATE INDEX IF NOT EXISTS` composite indexes on `input_log(received_at, id)` and `output_log(recorded_at, id)` for fresh and existing version 1 databases. Keep schema version 1. Wrap each log's age prune then size prune in one transaction. Keep the single newest row when `message_log_max_size > 0` and that row alone exceeds the limit. Wipe the log when `message_log_max_days == 0` or `message_log_max_size == 0`. Do not `VACUUM` during pruning. Cover these rules with storage tests, including independent input and output prune calls.
- 22.3 Supervised pruner and wiring: run a dedicated log-pruner goroutine that prunes immediately on startup and then on the stored interval. Run `PruneInputLog`, `PruneOutputLog`, and `PruneExpiredActionTokens` independently on each pass. Supervise the goroutine with restart and backoff. Wait for an in-progress pass on context cancellation. Emit `klaxoffCore.logPruningFailed` at `warning` on a prune error or a supervised restart, and at `critical` if retries are exhausted and the pruner stops. Fall back to slog when the topic is unrouted. Wire the goroutine in `cmd/klaxoff` beside the due-message loop and adapter supervisor.
- 22.4 Reference manuals: update `docs/reference/` to match the implemented prune interval, validation, indexes, prune rules, supervised goroutine, and `klaxoffCore.logPruningFailed`.

## Open questions

These items are still undecided, or are left for later.

- Configurable "this target vs. all targets" acks are deferred to post-1.0.
