package effluent

import (
	"encoding/json"
	"testing"
)

type secretStub struct{}

func (secretStub) SecretTargetFields() []string { return []string{"access_token"} }

func TestSecretTargetConfigInterface(t *testing.T) {
	var adapter SecretTargetConfig = secretStub{}
	fields := adapter.SecretTargetFields()
	if len(fields) != 1 || fields[0] != "access_token" {
		t.Fatalf("fields = %#v", fields)
	}
}

func TestRedactSecretFieldsShowsSetStatus(t *testing.T) {
	raw, err := RedactSecretFields(json.RawMessage(`{"topic":"alerts","access_token":"secret"}`), []string{"access_token"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	status, ok := got["access_token"].(map[string]any)
	if !ok || status["set"] != true {
		t.Fatalf("redacted = %#v", got)
	}
	if got["topic"] != "alerts" {
		t.Fatalf("topic changed: %#v", got)
	}

	raw, err = RedactSecretFields(json.RawMessage(`{"topic":"alerts"}`), []string{"access_token"})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	status, ok = got["access_token"].(map[string]any)
	if !ok || status["set"] != false {
		t.Fatalf("unset redaction = %#v", got)
	}
}

func TestMergeSecretFieldsKeepsOmittedAndClearsEmpty(t *testing.T) {
	stored := json.RawMessage(`{"topic":"alerts","access_token":"keep-me"}`)

	merged, err := MergeSecretFields(stored, json.RawMessage(`{"topic":"ops"}`), []string{"access_token"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(merged, &got); err != nil {
		t.Fatal(err)
	}
	if got["access_token"] != "keep-me" || got["topic"] != "ops" {
		t.Fatalf("omitted secret = %#v", got)
	}

	merged, err = MergeSecretFields(stored, json.RawMessage(`{"topic":"ops","access_token":""}`), []string{"access_token"})
	if err != nil {
		t.Fatal(err)
	}
	got = map[string]any{}
	if err := json.Unmarshal(merged, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["access_token"]; ok {
		t.Fatalf("empty secret was not cleared: %#v", got)
	}

	merged, err = MergeSecretFields(stored, json.RawMessage(`{"topic":"ops","access_token":"new"}`), []string{"access_token"})
	if err != nil {
		t.Fatal(err)
	}
	got = map[string]any{}
	if err := json.Unmarshal(merged, &got); err != nil {
		t.Fatal(err)
	}
	if got["access_token"] != "new" {
		t.Fatalf("replaced secret = %#v", got)
	}
}

func TestSlogDoesNotImplementSecretTargetConfig(t *testing.T) {
	var adapter Adapter = &slogAdapter{}
	if _, ok := adapter.(SecretTargetConfig); ok {
		t.Fatal("slog should not implement SecretTargetConfig")
	}
}
