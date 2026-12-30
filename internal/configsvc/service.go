// Package configsvc validates and stores kind settings and rows.
package configsvc

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"

	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/storage"
)

// Service is the core config service.
type Service struct {
	Store     storage.Storage
	APIListen string

	mu       sync.RWMutex
	snapshot Snapshot
	onWrite  func()
}

// Snapshot is the in-memory config workers read.
type Snapshot struct {
	Settings map[string]storage.KindSettings
	Targets  []storage.KindRow
	Sources  []storage.KindRow
	Acks     []storage.KindRow
}

// RowInput is a create or replace payload.
type RowInput struct {
	Kind     string         `json:"kind"`
	Name     string         `json:"name"`
	Enabled  *bool          `json:"enabled"`
	Settings map[string]any `json:"settings"`
	Secrets  map[string]any `json:"secrets"`
}

// ValidationError carries per-field errors.
type ValidationError struct {
	Errors []kind.FieldError
}

func (e *ValidationError) Error() string {
	if len(e.Errors) == 0 {
		return "validation failed"
	}
	return e.Errors[0].Error()
}

// New returns a config service and loads the snapshot.
func New(store storage.Storage, apiListen string) (*Service, error) {
	s := &Service{Store: store, APIListen: apiListen}
	if err := s.Refresh(); err != nil {
		return nil, err
	}
	return s, nil
}

// OnWrite registers a callback after a committed write.
func (s *Service) OnWrite(fn func()) {
	s.onWrite = fn
}

// Snapshot returns the current in-memory config.
func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshot
}

// Refresh reloads the snapshot from storage.
func (s *Service) Refresh() error {
	settings, err := s.Store.ListKindSettings()
	if err != nil {
		return err
	}
	targets, err := s.Store.ListKindRows(storage.RowTableTargets, "")
	if err != nil {
		return err
	}
	sources, err := s.Store.ListKindRows(storage.RowTableSources, "")
	if err != nil {
		return err
	}
	acks, err := s.Store.ListKindRows(storage.RowTableAckSources, "")
	if err != nil {
		return err
	}
	byKind := map[string]storage.KindSettings{}
	for _, item := range settings {
		byKind[item.Kind] = item
	}
	s.mu.Lock()
	s.snapshot = Snapshot{Settings: byKind, Targets: targets, Sources: sources, Acks: acks}
	s.mu.Unlock()
	return nil
}

func (s *Service) committed() error {
	if err := s.Refresh(); err != nil {
		return err
	}
	if s.onWrite != nil {
		s.onWrite()
	}
	return nil
}

// PutKindSettings validates and stores kind settings.
func (s *Service) PutKindSettings(kindName string, settings, secrets map[string]any) error {
	k, err := kind.MustLookup(kindName)
	if err != nil {
		return err
	}
	stored, err := s.Store.GetKindSettings(kindName)
	if err != nil {
		return err
	}
	schema, err := kind.SchemaOf(k.Settings(), k.DescribeSettings())
	if err != nil {
		return err
	}
	mergedSecrets := map[string]any{}
	if stored != nil {
		mergedSecrets, _ = storage.DecodeJSONMap(stored.Secrets)
	}
	mergedSecrets = kind.MergeSecrets(schema, mergedSecrets, secrets)
	combined := map[string]any{}
	for key, value := range settings {
		combined[key] = value
	}
	for key, value := range mergedSecrets {
		combined[key] = value
	}
	dst := k.Settings()
	if err := kind.DecodeMap(dst, combined); err != nil {
		return &ValidationError{Errors: []kind.FieldError{{Field: "settings", Message: err.Error()}}}
	}
	if errs := kind.ValidateStruct(dst, "settings"); len(errs) > 0 {
		return &ValidationError{Errors: errs}
	}
	if errs := k.ValidateSettings(dst); len(errs) > 0 {
		return &ValidationError{Errors: prefixErrors("settings", errs)}
	}
	if errs := s.listenCollisions(kindName, dst); len(errs) > 0 {
		return &ValidationError{Errors: errs}
	}
	encoded, err := kind.EncodeMap(dst)
	if err != nil {
		return err
	}
	plain, secretVals := kind.SplitSecrets(schema, encoded)
	settingsJSON, _ := json.Marshal(plain)
	secretsJSON, _ := json.Marshal(secretVals)
	if err := s.Store.SaveKindSettings(storage.KindSettings{
		Kind: kindName, SettingsVersion: kind.SettingsVersion, Settings: string(settingsJSON), Secrets: string(secretsJSON),
	}); err != nil {
		return err
	}
	return s.committed()
}

// CreateRow validates and inserts a row.
func (s *Service) CreateRow(table string, input RowInput) (*storage.KindRow, error) {
	row, err := s.buildRow(table, 0, input, nil)
	if err != nil {
		return nil, err
	}
	created, err := s.Store.CreateKindRow(table, *row)
	if err != nil {
		return nil, err
	}
	if err := s.committed(); err != nil {
		return nil, err
	}
	return created, nil
}

// ReplaceRow validates and replaces a row.
func (s *Service) ReplaceRow(table string, id int64, input RowInput) (*storage.KindRow, error) {
	existing, err := s.Store.GetKindRow(table, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, fmt.Errorf("row %d not found", id)
	}
	if input.Kind == "" {
		input.Kind = existing.Kind
	}
	row, err := s.buildRow(table, id, input, existing)
	if err != nil {
		return nil, err
	}
	if err := s.Store.SaveKindRow(table, *row); err != nil {
		return nil, err
	}
	if table == storage.RowTableTargets && existing.Name != row.Name {
		// Delivery rows keep the previous kind/name until rewritten by core.
	}
	if err := s.committed(); err != nil {
		return nil, err
	}
	return s.Store.GetKindRow(table, id)
}

// DeleteRow deletes a row or returns the referencing levels.
func (s *Service) DeleteRow(table string, id int64) error {
	if err := s.Store.DeleteKindRow(table, id); err != nil {
		return err
	}
	return s.committed()
}

func (s *Service) buildRow(table string, id int64, input RowInput, existing *storage.KindRow) (*storage.KindRow, error) {
	if strings.TrimSpace(input.Name) == "" {
		return nil, &ValidationError{Errors: []kind.FieldError{{Field: "name", Message: "is required"}}}
	}
	k, err := kind.MustLookup(input.Kind)
	if err != nil {
		return nil, &ValidationError{Errors: []kind.FieldError{{Field: "kind", Message: err.Error()}}}
	}
	rowType := rowTypeForTable(table)
	if !supportsRow(k, rowType) {
		return nil, &ValidationError{Errors: []kind.FieldError{{Field: "kind", Message: "does not support this row type"}}}
	}
	other, err := s.Store.GetKindRowByName(table, input.Kind, input.Name)
	if err != nil {
		return nil, err
	}
	if other != nil && other.ID != id {
		return nil, &ValidationError{Errors: []kind.FieldError{{Field: "name", Message: "must be unique per kind"}}}
	}
	schema, err := kind.SchemaOf(k.Row(rowType), k.DescribeRow(rowType))
	if err != nil {
		return nil, err
	}
	storedSecrets := map[string]any{}
	if existing != nil {
		storedSecrets, _ = storage.DecodeJSONMap(existing.Secrets)
	}
	mergedSecrets := kind.MergeSecrets(schema, storedSecrets, input.Secrets)
	combined := map[string]any{}
	for key, value := range input.Settings {
		combined[key] = value
	}
	for key, value := range mergedSecrets {
		combined[key] = value
	}
	dst := k.Row(rowType)
	if err := kind.DecodeMap(dst, combined); err != nil {
		return nil, &ValidationError{Errors: []kind.FieldError{{Field: "settings", Message: err.Error()}}}
	}
	if errs := kind.ValidateStruct(dst, "settings"); len(errs) > 0 {
		return nil, &ValidationError{Errors: errs}
	}
	if errs := k.ValidateRow(rowType, dst); len(errs) > 0 {
		return nil, &ValidationError{Errors: prefixErrors("settings", errs)}
	}
	encoded, err := kind.EncodeMap(dst)
	if err != nil {
		return nil, err
	}
	plain, secretVals := kind.SplitSecrets(schema, encoded)
	settingsJSON, _ := json.Marshal(plain)
	secretsJSON, _ := json.Marshal(secretVals)
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	} else if existing != nil {
		enabled = existing.Enabled
	}
	return &storage.KindRow{
		ID: id, Kind: input.Kind, Name: input.Name, Enabled: enabled,
		SettingsVersion: kind.SettingsVersion, Settings: string(settingsJSON), Secrets: string(secretsJSON),
	}, nil
}

func (s *Service) listenCollisions(kindName string, settings any) []kind.FieldError {
	encoded, err := kind.EncodeMap(settings)
	if err != nil {
		return nil
	}
	listen, _ := encoded["listen"].(string)
	if strings.TrimSpace(listen) == "" {
		return nil
	}
	want := normalizeListen(listen)
	if s.APIListen != "" && normalizeListen(s.APIListen) == want {
		return []kind.FieldError{{Field: "settings.listen", Message: "collides with admin API listen address"}}
	}
	snap := s.Snapshot()
	for other, item := range snap.Settings {
		if other == kindName {
			continue
		}
		values, _ := storage.DecodeJSONMap(item.Settings)
		got, _ := values["listen"].(string)
		if got != "" && normalizeListen(got) == want {
			return []kind.FieldError{{Field: "settings.listen", Message: "collides with kind " + other}}
		}
	}
	return nil
}

func normalizeListen(value string) string {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return value
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "*"
	}
	return host + ":" + port
}

func rowTypeForTable(table string) string {
	switch table {
	case storage.RowTableTargets:
		return kind.RowTarget
	case storage.RowTableSources:
		return kind.RowSource
	default:
		return kind.RowAckSource
	}
}

func supportsRow(k kind.Kind, rowType string) bool {
	for _, item := range k.RowTypes() {
		if item == rowType {
			return true
		}
	}
	return false
}

func prefixErrors(prefix string, errs []kind.FieldError) []kind.FieldError {
	out := make([]kind.FieldError, 0, len(errs))
	for _, err := range errs {
		if err.Field != "" && !strings.HasPrefix(err.Field, prefix+".") {
			err.Field = prefix + "." + err.Field
		}
		out = append(out, err)
	}
	return out
}

// PublicRow returns an API-safe row with redacted secrets.
func PublicRow(table string, row storage.KindRow) (map[string]any, error) {
	k, err := kind.MustLookup(row.Kind)
	if err != nil {
		settings, _ := storage.DecodeJSONMap(row.Settings)
		return map[string]any{
			"id": row.ID, "kind": row.Kind, "name": row.Name, "enabled": row.Enabled,
			"created_at": row.CreatedAt, "updated_at": row.UpdatedAt,
			"settings_version": row.SettingsVersion, "settings": settings, "secrets": map[string]any{},
		}, nil
	}
	rowType := rowTypeForTable(table)
	schema, err := kind.SchemaOf(k.Row(rowType), k.DescribeRow(rowType))
	if err != nil {
		return nil, err
	}
	settings, _ := storage.DecodeJSONMap(row.Settings)
	secrets, _ := storage.DecodeJSONMap(row.Secrets)
	return map[string]any{
		"id":               row.ID,
		"kind":             row.Kind,
		"name":             row.Name,
		"enabled":          row.Enabled,
		"created_at":       row.CreatedAt,
		"updated_at":       row.UpdatedAt,
		"settings_version": row.SettingsVersion,
		"settings":         settings,
		"secrets":          kind.RedactSecrets(schema, secrets),
	}, nil
}
