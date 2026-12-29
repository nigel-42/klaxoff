package effluent

import (
	"encoding/json"
	"fmt"
)

// RedactSecretFields copies target JSON and replaces each secret field with
// {"set": true} or {"set": false}. Non-object input is returned unchanged.
func RedactSecretFields(raw json.RawMessage, fields []string) (json.RawMessage, error) {
	if len(fields) == 0 || len(raw) == 0 {
		return raw, nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	for _, field := range fields {
		value, ok := obj[field]
		obj[field] = SecretStatus{Set: secretIsSet(value) && ok}
	}
	return json.Marshal(obj)
}

// MergeSecretFields applies an update onto stored target JSON. An omitted
// secret field keeps the stored value. An explicit empty string clears it.
func MergeSecretFields(stored, update json.RawMessage, fields []string) (json.RawMessage, error) {
	if len(fields) == 0 {
		return update, nil
	}
	merged := map[string]any{}
	if len(stored) > 0 {
		if err := json.Unmarshal(stored, &merged); err != nil {
			return nil, fmt.Errorf("stored target: %w", err)
		}
	}
	updateObj := map[string]any{}
	if len(update) > 0 {
		if err := json.Unmarshal(update, &updateObj); err != nil {
			return nil, fmt.Errorf("update target: %w", err)
		}
	}
	secret := map[string]struct{}{}
	for _, field := range fields {
		secret[field] = struct{}{}
	}
	for key, value := range updateObj {
		if _, isSecret := secret[key]; !isSecret {
			merged[key] = value
			continue
		}
		if value == nil {
			delete(merged, key)
			continue
		}
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("%s must be a string", key)
		}
		if text == "" {
			delete(merged, key)
			continue
		}
		merged[key] = text
	}
	return json.Marshal(merged)
}

func secretIsSet(value any) bool {
	text, ok := value.(string)
	return ok && text != ""
}
