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
