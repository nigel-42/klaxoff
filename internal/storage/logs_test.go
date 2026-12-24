package storage

import (
	"testing"
	"time"
)

func TestInputAndOutputLogsAppendAndRead(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)

	in, err := store.AppendInputLog(InputLogEntry{
		ReceivedAt: now,
		Payload:    `{"type":"klaxoff.notify","subject":"disk"}`,
	})
	if err != nil {
		t.Fatalf("AppendInputLog: %v", err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].ID != in.ID || inputs[0].Payload != in.Payload {
		t.Fatalf("ReadInputLog = %#v", inputs)
	}

	caseID := int64(7)
	out, err := store.AppendOutputLog(OutputLogEntry{
		RecordedAt:      now,
		CaseID:          &caseID,
		Target:          "slog:ops",
		EscalationLevel: 1,
		Result:          "sent",
		Receipt:         "ok",
	})
	if err != nil {
		t.Fatalf("AppendOutputLog: %v", err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != out.ID || outputs[0].Result != "sent" || outputs[0].Receipt != "ok" {
		t.Fatalf("ReadOutputLog = %#v", outputs)
	}
	if outputs[0].CaseID == nil || *outputs[0].CaseID != caseID {
		t.Fatalf("output case id = %#v", outputs[0].CaseID)
	}
}

func TestPruneLogsRemovesOnlyEntriesOlderThanRetention(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 7, MessageLogMaxSize: DefaultMessageLogMaxSize}); err != nil {
		t.Fatal(err)
	}

	old := now.Add(-8 * 24 * time.Hour)
	keep := now.Add(-6 * 24 * time.Hour)
	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: old, Payload: "old-in"}); err != nil {
		t.Fatal(err)
	}
	keptIn, err := store.AppendInputLog(InputLogEntry{ReceivedAt: keep, Payload: "keep-in"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: old, Target: "slog:ops", Result: "sent"}); err != nil {
		t.Fatal(err)
	}
	keptOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: keep, Target: "slog:ops", Result: "failed"})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.PruneInputLog(now); err != nil {
		t.Fatalf("PruneInputLog: %v", err)
	}
	if err := store.PruneOutputLog(now); err != nil {
		t.Fatalf("PruneOutputLog: %v", err)
	}

	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].ID != keptIn.ID {
		t.Fatalf("input log after prune = %#v, want only %d", inputs, keptIn.ID)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != keptOut.ID {
		t.Fatalf("output log after prune = %#v, want only %d", outputs, keptOut.ID)
	}
}

func TestPruneUsesStoredLogLimits(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	if err := store.SetMessageLogMaxDays(2); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMessageLogMaxSize(DefaultMessageLogMaxSize); err != nil {
		t.Fatal(err)
	}

	old, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-3 * 24 * time.Hour), Payload: "older-than-stored-limit"})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-24 * time.Hour), Payload: "within-stored-limit"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].ID != kept.ID {
		t.Fatalf("prune used stored days limit incorrectly, removed %d? got %#v", old.ID, inputs)
	}
}

func TestAgePruningHappensBeforeSizePruning(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 7, MessageLogMaxSize: 1 << 20}); err != nil {
		t.Fatal(err)
	}

	old, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-8 * 24 * time.Hour), Payload: "expired"})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-time.Hour), Payload: "recent"})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].ID != kept.ID {
		t.Fatalf("age prune should remove %d even when the log is under the size limit, got %#v", old.ID, inputs)
	}

	oldOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-8 * 24 * time.Hour), Target: "slog:ops", Result: "sent"})
	if err != nil {
		t.Fatal(err)
	}
	keptOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-time.Hour), Target: "slog:ops", Result: "sent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PruneOutputLog(now); err != nil {
		t.Fatal(err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != keptOut.ID {
		t.Fatalf("age prune should remove output %d even when the log is under the size limit, got %#v", oldOut.ID, outputs)
	}
}

func TestSizePruningRemovesOldestRowsUntilEachLogIsUnderItsLimit(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)

	first, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-3 * time.Hour), Payload: "oldest-input-row"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-2 * time.Hour), Payload: "middle-input-row"})
	if err != nil {
		t.Fatal(err)
	}
	third, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-time.Hour), Payload: "newest-input-row"})
	if err != nil {
		t.Fatal(err)
	}

	limit := inputRowBytes(t, store, third.ID) + inputRowBytes(t, store, second.ID)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: limit}); err != nil {
		t.Fatal(err)
	}
	if inputLogBytes(t, store) <= limit {
		t.Fatal("setup should start over the input log size limit")
	}

	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 || inputs[0].ID != second.ID || inputs[1].ID != third.ID {
		t.Fatalf("input size prune = %#v, want oldest row %d removed", inputs, first.ID)
	}
	if got := inputLogBytes(t, store); got > limit {
		t.Fatalf("input log size %d still over limit %d", got, limit)
	}

	outFirst, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-3 * time.Hour), Target: "slog:ops", Result: "sent", Receipt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	outSecond, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-2 * time.Hour), Target: "slog:ops", Result: "sent", Receipt: "two"})
	if err != nil {
		t.Fatal(err)
	}
	outThird, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-time.Hour), Target: "slog:ops", Result: "failed", Receipt: "three"})
	if err != nil {
		t.Fatal(err)
	}
	outLimit := outputRowBytes(t, store, outThird.ID) + outputRowBytes(t, store, outSecond.ID)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: outLimit}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneOutputLog(now); err != nil {
		t.Fatal(err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 2 || outputs[0].ID != outSecond.ID || outputs[1].ID != outThird.ID {
		t.Fatalf("output size prune = %#v, want oldest row %d removed", outputs, outFirst.ID)
	}
	if got := outputLogBytes(t, store); got > outLimit {
		t.Fatalf("output log size %d still over limit %d", got, outLimit)
	}
}

func TestSizePruneOfOneLogDoesNotPruneTheOther(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)

	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-2 * time.Hour), Payload: "input-one-payload"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-time.Hour), Payload: "input-two-payload"}); err != nil {
		t.Fatal(err)
	}
	keptOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-time.Hour), Target: "slog:ops", Result: "sent"})
	if err != nil {
		t.Fatal(err)
	}

	inputSize := inputLogBytes(t, store)
	outputSize := outputLogBytes(t, store)
	if outputSize >= inputSize {
		t.Fatalf("setup sizes input=%d output=%d, want input larger", inputSize, outputSize)
	}
	limit := inputSize - 1
	if outputSize > limit {
		t.Fatalf("setup output size %d should already be under limit %d", outputSize, limit)
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: limit}); err != nil {
		t.Fatal(err)
	}

	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != keptOut.ID {
		t.Fatalf("pruning the input log changed the output log: %#v", outputs)
	}

	if err := store.PruneOutputLog(now); err != nil {
		t.Fatal(err)
	}
	outputs, err = store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != keptOut.ID {
		t.Fatalf("output log under its own limit was pruned: %#v", outputs)
	}
}

func TestSizeCountingUsesBytesForNonASCIIText(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	payload := "日本語"
	if len([]rune(payload)) == len([]byte(payload)) {
		t.Fatal("test payload must use more bytes than characters")
	}

	first, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-2 * time.Hour), Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-time.Hour), Payload: payload})
	if err != nil {
		t.Fatal(err)
	}

	byteSize := inputLogBytes(t, store)
	charSize := inputLogChars(t, store)
	if byteSize <= charSize {
		t.Fatalf("byte size %d should exceed character size %d", byteSize, charSize)
	}
	limit := byteSize - 1
	if limit < charSize {
		t.Fatalf("limit %d should stay at or above character size %d so a character count would skip pruning", limit, charSize)
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: limit}); err != nil {
		t.Fatal(err)
	}

	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].ID != second.ID {
		t.Fatalf("byte-based prune = %#v, want oldest non-ASCII row %d removed", inputs, first.ID)
	}
}

func TestSizePruneBreaksTimestampTiesByID(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	stamp := now.Add(-time.Hour)

	first, err := store.AppendInputLog(InputLogEntry{ReceivedAt: stamp, Payload: "tie-one"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.AppendInputLog(InputLogEntry{ReceivedAt: stamp, Payload: "tie-two"})
	if err != nil {
		t.Fatal(err)
	}
	third, err := store.AppendInputLog(InputLogEntry{ReceivedAt: stamp, Payload: "tie-three"})
	if err != nil {
		t.Fatal(err)
	}
	if !(first.ID < second.ID && second.ID < third.ID) {
		t.Fatalf("ids = %d %d %d, want increasing insert order", first.ID, second.ID, third.ID)
	}

	limit := inputRowBytes(t, store, third.ID)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: limit}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].ID != third.ID {
		t.Fatalf("tie prune = %#v, want only newest id %d", inputs, third.ID)
	}

	outFirst, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: stamp, Target: "slog:ops", Result: "sent"})
	if err != nil {
		t.Fatal(err)
	}
	outSecond, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: stamp, Target: "slog:ops", Result: "failed"})
	if err != nil {
		t.Fatal(err)
	}
	outLimit := outputRowBytes(t, store, outSecond.ID)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: outLimit}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneOutputLog(now); err != nil {
		t.Fatal(err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != outSecond.ID {
		t.Fatalf("output tie prune = %#v, want only newest id %d, removed %d", outputs, outSecond.ID, outFirst.ID)
	}
}

func TestSizePruneKeepsOversizedNewestRowWhenLimitIsPositive(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)

	small, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-2 * time.Hour), Payload: "small"})
	if err != nil {
		t.Fatal(err)
	}
	huge, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-time.Hour), Payload: "this-newest-row-is-larger-than-the-limit"})
	if err != nil {
		t.Fatal(err)
	}
	limit := inputRowBytes(t, store, huge.ID) - 1
	if limit < inputRowBytes(t, store, small.ID) {
		t.Fatal("setup should leave the newest row larger than the limit")
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: limit}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].ID != huge.ID {
		t.Fatalf("oversized newest input row should be kept, got %#v", inputs)
	}

	outSmall, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-2 * time.Hour), Target: "slog:ops", Result: "sent"})
	if err != nil {
		t.Fatal(err)
	}
	outHuge, err := store.AppendOutputLog(OutputLogEntry{
		RecordedAt: now.Add(-time.Hour),
		Target:     "slog:ops-with-a-very-long-target-name-for-size",
		Result:     "sent",
		Receipt:    "receipt-bytes",
	})
	if err != nil {
		t.Fatal(err)
	}
	outLimit := outputRowBytes(t, store, outHuge.ID) - 1
	if outLimit < outputRowBytes(t, store, outSmall.ID) {
		t.Fatal("setup should leave the newest output row larger than the limit")
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: outLimit}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneOutputLog(now); err != nil {
		t.Fatal(err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != outHuge.ID {
		t.Fatalf("oversized newest output row should be kept, got %#v", outputs)
	}
}

func TestZeroRetentionWipesLogsOnEveryPassWithoutDisablingWrites(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)

	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now, Payload: "keep-until-zero-days"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now, Target: "slog:ops", Result: "sent"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 0, MessageLogMaxSize: DefaultMessageLogMaxSize}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneOutputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 0 || len(outputs) != 0 {
		t.Fatalf("zero max days should wipe logs, inputs=%#v outputs=%#v", inputs, outputs)
	}

	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now, Payload: "written-while-days-are-zero"}); err != nil {
		t.Fatal(err)
	}
	inputs, err = store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 {
		t.Fatalf("log writes should stay enabled when max days is 0, got %#v", inputs)
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err = store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 0 {
		t.Fatalf("next prune should wipe the log again while max days is 0, got %#v", inputs)
	}

	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now, Payload: "keep-until-zero-size"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now, Target: "slog:ops", Result: "sent"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: 0}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneOutputLog(now); err != nil {
		t.Fatal(err)
	}
	inputs, err = store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	outputs, err = store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 0 || len(outputs) != 0 {
		t.Fatalf("zero max size should wipe logs, inputs=%#v outputs=%#v", inputs, outputs)
	}
}

func TestZeroWipeOfOneLogDoesNotPruneTheOther(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now, Payload: "input"}); err != nil {
		t.Fatal(err)
	}
	keptOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now, Target: "slog:ops", Result: "sent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 0, MessageLogMaxSize: DefaultMessageLogMaxSize}); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].ID != keptOut.ID {
		t.Fatalf("wiping the input log changed the output log: %#v", outputs)
	}
}

func TestLogPruneIndexesExistOnFreshAndExistingV1Databases(t *testing.T) {
	path := t.TempDir() + "/klaxoff.db"
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	assertLogPruneIndexes(t, store)
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != 1 {
		t.Fatalf("schema version = %d, want 1", version)
	}
	if _, err := store.db.Exec(`DROP INDEX input_log_received_at_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`DROP INDEX output_log_recorded_at_id`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	assertLogPruneIndexes(t, store)
	version, err = store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != 1 {
		t.Fatalf("reopened schema version = %d, want 1", version)
	}
}

func TestPruneRollsBackAgeDeletesWhenSizePruneFails(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	old, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-8 * 24 * time.Hour), Payload: "expired"})
	if err != nil {
		t.Fatal(err)
	}
	recent, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-2 * time.Hour), Payload: "recent-size-victim"})
	if err != nil {
		t.Fatal(err)
	}
	newest, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-time.Hour), Payload: "newest"})
	if err != nil {
		t.Fatal(err)
	}
	limit := inputRowBytes(t, store, newest.ID)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 7, MessageLogMaxSize: limit}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`
		CREATE TRIGGER fail_size_prune BEFORE DELETE ON input_log
		WHEN OLD.payload = 'recent-size-victim'
		BEGIN
			SELECT RAISE(ABORT, 'size prune failed');
		END
	`); err != nil {
		t.Fatal(err)
	}

	if err := store.PruneInputLog(now); err == nil {
		t.Fatal("expected size prune failure")
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 3 {
		t.Fatalf("failed prune should roll back age deletes, got %#v", inputs)
	}
	if inputs[0].ID != old.ID || inputs[1].ID != recent.ID || inputs[2].ID != newest.ID {
		t.Fatalf("rolled back input log = %#v", inputs)
	}

	if _, err := store.db.Exec(`DROP TRIGGER fail_size_prune`); err != nil {
		t.Fatal(err)
	}
	oldOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-8 * 24 * time.Hour), Target: "slog:ops", Result: "sent", Receipt: "expired"})
	if err != nil {
		t.Fatal(err)
	}
	recentOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-2 * time.Hour), Target: "slog:ops", Result: "sent", Receipt: "recent-size-victim"})
	if err != nil {
		t.Fatal(err)
	}
	newestOut, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: now.Add(-time.Hour), Target: "slog:ops", Result: "sent", Receipt: "newest"})
	if err != nil {
		t.Fatal(err)
	}
	outLimit := outputRowBytes(t, store, newestOut.ID)
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 7, MessageLogMaxSize: outLimit}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`
		CREATE TRIGGER fail_output_size_prune BEFORE DELETE ON output_log
		WHEN OLD.receipt = 'recent-size-victim'
		BEGIN
			SELECT RAISE(ABORT, 'size prune failed');
		END
	`); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneOutputLog(now); err == nil {
		t.Fatal("expected output size prune failure")
	}
	outputs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 3 || outputs[0].ID != oldOut.ID || outputs[1].ID != recentOut.ID || outputs[2].ID != newestOut.ID {
		t.Fatalf("failed output prune should roll back age deletes, got %#v", outputs)
	}
}

func TestPruneDoesNotVacuum(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	payload := make([]byte, 2048)
	for i := range payload {
		payload[i] = 'x'
	}
	for i := 0; i < 40; i++ {
		if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: now.Add(-40 * 24 * time.Hour), Payload: string(payload)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PruneInputLog(now); err != nil {
		t.Fatal(err)
	}
	var freelist int
	if err := store.db.QueryRow(`PRAGMA freelist_count`).Scan(&freelist); err != nil {
		t.Fatal(err)
	}
	if freelist == 0 {
		t.Fatal("prune should leave deleted pages on the SQLite freelist instead of running VACUUM")
	}
}

func assertLogPruneIndexes(t *testing.T, store *Store) {
	t.Helper()
	for _, name := range []string{"input_log_received_at_id", "output_log_recorded_at_id"} {
		var found string
		err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&found)
		if err != nil {
			t.Fatalf("missing index %s: %v", name, err)
		}
	}
}

func TestDefaultMessageLogMaxSizeIs32MiB(t *testing.T) {
	if DefaultMessageLogMaxSize != 32<<20 {
		t.Fatalf("DefaultMessageLogMaxSize = %d, want %d", DefaultMessageLogMaxSize, 32<<20)
	}
	store := openTestStore(t)
	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageLogMaxDays != 30 {
		t.Fatalf("default max days = %d, want 30", got.MessageLogMaxDays)
	}
	if got.MessageLogMaxSize != 32<<20 {
		t.Fatalf("default max size = %d, want 32 MiB", got.MessageLogMaxSize)
	}
}

func TestSavedMessageLogMaxSizeIsNotOverwritten(t *testing.T) {
	store := openTestStore(t)
	saved := RetentionSettings{MessageLogMaxDays: 30, MessageLogMaxSize: 1 << 20}
	if err := store.SaveRetentionSettings(saved); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got != saved {
		t.Fatalf("saved retention = %#v, want %#v", got, saved)
	}
}

func inputLogBytes(t *testing.T, store *Store) int64 {
	t.Helper()
	return logBytes(t, store, `SELECT COALESCE(SUM(
		COALESCE(length(CAST(id AS BLOB)), 0) +
		COALESCE(length(CAST(received_at AS BLOB)), 0) +
		COALESCE(length(CAST(payload AS BLOB)), 0)
	), 0) FROM input_log`)
}

func inputLogChars(t *testing.T, store *Store) int64 {
	t.Helper()
	return logBytes(t, store, `SELECT COALESCE(SUM(
		COALESCE(length(id), 0) +
		COALESCE(length(received_at), 0) +
		COALESCE(length(payload), 0)
	), 0) FROM input_log`)
}

func outputLogBytes(t *testing.T, store *Store) int64 {
	t.Helper()
	return logBytes(t, store, `SELECT COALESCE(SUM(
		COALESCE(length(CAST(id AS BLOB)), 0) +
		COALESCE(length(CAST(recorded_at AS BLOB)), 0) +
		COALESCE(length(CAST(case_id AS BLOB)), 0) +
		COALESCE(length(CAST(target AS BLOB)), 0) +
		COALESCE(length(CAST(escalation_level AS BLOB)), 0) +
		COALESCE(length(CAST(result AS BLOB)), 0) +
		COALESCE(length(CAST(receipt AS BLOB)), 0)
	), 0) FROM output_log`)
}

func inputRowBytes(t *testing.T, store *Store, id int64) int64 {
	t.Helper()
	var n int64
	err := store.db.QueryRow(`SELECT
		COALESCE(length(CAST(id AS BLOB)), 0) +
		COALESCE(length(CAST(received_at AS BLOB)), 0) +
		COALESCE(length(CAST(payload AS BLOB)), 0)
		FROM input_log WHERE id = ?`, id).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func outputRowBytes(t *testing.T, store *Store, id int64) int64 {
	t.Helper()
	var n int64
	err := store.db.QueryRow(`SELECT
		COALESCE(length(CAST(id AS BLOB)), 0) +
		COALESCE(length(CAST(recorded_at AS BLOB)), 0) +
		COALESCE(length(CAST(case_id AS BLOB)), 0) +
		COALESCE(length(CAST(target AS BLOB)), 0) +
		COALESCE(length(CAST(escalation_level AS BLOB)), 0) +
		COALESCE(length(CAST(result AS BLOB)), 0) +
		COALESCE(length(CAST(receipt AS BLOB)), 0)
		FROM output_log WHERE id = ?`, id).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func logBytes(t *testing.T, store *Store, query string) int64 {
	t.Helper()
	var n int64
	if err := store.db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
