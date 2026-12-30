package kind

import (
	"encoding/json"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SchemaOf builds the field schema for a settings or row struct.
func SchemaOf(v any, desc map[string]FieldDesc) ([]FieldSchema, error) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return nil, fmt.Errorf("schema value is nil")
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			rv = reflect.New(rv.Type().Elem())
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("schema value must be a struct")
	}
	rt := rv.Type()
	out := make([]FieldSchema, 0, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if field.PkgPath != "" {
			continue
		}
		schema, err := fieldSchema(field, desc)
		if err != nil {
			return nil, err
		}
		out = append(out, schema)
	}
	return out, nil
}

func fieldSchema(field reflect.StructField, desc map[string]FieldDesc) (FieldSchema, error) {
	name := jsonName(field)
	typ, err := fieldType(field.Type)
	if err != nil {
		return FieldSchema{}, fmt.Errorf("%s: %w", name, err)
	}
	schema := FieldSchema{Name: name, Type: typ}
	schema.Required = tagBool(field, "required")
	schema.Secret = tagBool(field, "secret")
	schema.Format = field.Tag.Get("format")
	schema.Pattern = field.Tag.Get("pattern")
	schema.Unit = field.Tag.Get("unit")
	if raw := field.Tag.Get("default"); raw != "" {
		schema.Default = parseDefault(typ, raw)
	}
	schema.Min = tagFloat(field, "min")
	schema.Max = tagFloat(field, "max")
	schema.MinLength = tagInt(field, "min_length")
	schema.MaxLength = tagInt(field, "max_length")
	schema.MinItems = tagInt(field, "min_items")
	schema.MaxItems = tagInt(field, "max_items")
	if raw := field.Tag.Get("enum"); raw != "" {
		schema.Enum = parseEnum(raw)
		schema.Type = "enum"
	}
	if desc != nil {
		if d, ok := desc[name]; ok {
			schema.Label = d.Label
			schema.Help = d.Help
			schema.Placeholder = d.Placeholder
			schema.Group = d.Group
			schema.Advanced = d.Advanced
		}
	}
	return schema, nil
}

func jsonName(field reflect.StructField) string {
	tag := field.Tag.Get("json")
	if tag == "" || tag == "-" {
		return field.Name
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		return field.Name
	}
	return name
}

func fieldType(t reflect.Type) (string, error) {
	if t == reflect.TypeOf(time.Duration(0)) {
		return "duration", nil
	}
	switch t.Kind() {
	case reflect.String:
		return "string", nil
	case reflect.Int, reflect.Int64:
		return "int", nil
	case reflect.Bool:
		return "bool", nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.String {
			return "list", nil
		}
	}
	return "", fmt.Errorf("unsupported field type %s", t)
}

func tagBool(field reflect.StructField, key string) bool {
	v := strings.ToLower(strings.TrimSpace(field.Tag.Get(key)))
	return v == "true" || v == "1"
}

func tagFloat(field reflect.StructField, key string) *float64 {
	raw := strings.TrimSpace(field.Tag.Get(key))
	if raw == "" {
		return nil
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil
	}
	return &n
}

func tagInt(field reflect.StructField, key string) *int {
	raw := strings.TrimSpace(field.Tag.Get(key))
	if raw == "" {
		return nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return nil
	}
	return &n
}

func parseDefault(typ, raw string) any {
	switch typ {
	case "int", "duration":
		n, err := strconv.Atoi(raw)
		if err == nil {
			return n
		}
	case "bool":
		return raw == "true" || raw == "1"
	case "list":
		if raw == "" {
			return []string{}
		}
		return strings.Split(raw, ",")
	}
	return raw
}

func parseEnum(raw string) []EnumOption {
	parts := strings.Split(raw, ",")
	out := make([]EnumOption, 0, len(parts))
	for _, part := range parts {
		value, label, ok := strings.Cut(strings.TrimSpace(part), "|")
		if !ok {
			label = value
		}
		if value == "" {
			continue
		}
		out = append(out, EnumOption{Value: value, Label: label})
	}
	return out
}

// DecodeMap fills a struct from a settings map, applying defaults for missing fields.
func DecodeMap(dst any, values map[string]any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("decode destination must be a struct pointer")
	}
	rv = rv.Elem()
	rt := rv.Type()
	if values == nil {
		values = map[string]any{}
	}
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if field.PkgPath != "" {
			continue
		}
		name := jsonName(field)
		raw, ok := values[name]
		if !ok {
			if def := field.Tag.Get("default"); def != "" {
				raw = parseDefault(mustType(field.Type), def)
			} else {
				continue
			}
		}
		if err := setField(rv.Field(i), field.Type, raw); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func mustType(t reflect.Type) string {
	typ, _ := fieldType(t)
	return typ
}

func setField(fv reflect.Value, ft reflect.Type, raw any) error {
	if ft == reflect.TypeOf(time.Duration(0)) {
		secs, err := asInt(raw)
		if err != nil {
			return err
		}
		fv.SetInt(int64(time.Duration(secs) * time.Second))
		return nil
	}
	switch ft.Kind() {
	case reflect.String:
		fv.SetString(fmt.Sprint(raw))
	case reflect.Bool:
		switch v := raw.(type) {
		case bool:
			fv.SetBool(v)
		case string:
			fv.SetBool(v == "true" || v == "1")
		default:
			return fmt.Errorf("want bool")
		}
	case reflect.Int, reflect.Int64:
		n, err := asInt(raw)
		if err != nil {
			return err
		}
		fv.SetInt(int64(n))
	case reflect.Slice:
		list, err := asStringList(raw)
		if err != nil {
			return err
		}
		fv.Set(reflect.ValueOf(list))
	default:
		return fmt.Errorf("unsupported type")
	}
	return nil
}

func asInt(raw any) (int, error) {
	switch v := raw.(type) {
	case int:
		return v, nil
	case int64:
		return int(v), nil
	case float64:
		return int(v), nil
	case json.Number:
		n, err := v.Int64()
		return int(n), err
	case string:
		return strconv.Atoi(v)
	case time.Duration:
		return int(v / time.Second), nil
	default:
		return 0, fmt.Errorf("want int")
	}
}

func asStringList(raw any) ([]string, error) {
	switch v := raw.(type) {
	case []string:
		return v, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
		}
		return out, nil
	default:
		return nil, fmt.Errorf("want list")
	}
}

// EncodeMap converts a struct to a settings map. Durations become integer seconds.
func EncodeMap(v any) (map[string]any, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	rt := rv.Type()
	out := map[string]any{}
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if field.PkgPath != "" {
			continue
		}
		name := jsonName(field)
		fv := rv.Field(i)
		if field.Type == reflect.TypeOf(time.Duration(0)) {
			out[name] = int(time.Duration(fv.Int()) / time.Second)
			continue
		}
		out[name] = fv.Interface()
	}
	return out, nil
}

// ValidateStruct applies tag rules and optional Validate().
func ValidateStruct(v any, prefix string) []FieldError {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	rt := rv.Type()
	var errs []FieldError
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if field.PkgPath != "" {
			continue
		}
		name := jsonName(field)
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		errs = append(errs, validateField(path, field, rv.Field(i))...)
	}
	if validator, ok := v.(Validator); ok {
		for _, err := range validator.Validate() {
			if prefix != "" && err.Field != "" && !strings.Contains(err.Field, ".") {
				err.Field = prefix + "." + err.Field
			}
			errs = append(errs, err)
		}
	}
	return errs
}

func validateField(path string, field reflect.StructField, fv reflect.Value) []FieldError {
	var errs []FieldError
	required := tagBool(field, "required")
	if field.Type == reflect.TypeOf(time.Duration(0)) {
		secs := int(time.Duration(fv.Int()) / time.Second)
		if required && secs == 0 && field.Tag.Get("default") == "" {
			errs = append(errs, FieldError{Field: path, Message: "is required"})
		}
		if min := tagFloat(field, "min"); min != nil && float64(secs) < *min {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must be >= %v", *min)})
		}
		if max := tagFloat(field, "max"); max != nil && float64(secs) > *max {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must be <= %v", *max)})
		}
		return errs
	}
	switch field.Type.Kind() {
	case reflect.String:
		s := fv.String()
		if required && strings.TrimSpace(s) == "" {
			errs = append(errs, FieldError{Field: path, Message: "is required"})
			return errs
		}
		if s == "" {
			return errs
		}
		if min := tagInt(field, "min_length"); min != nil && len(s) < *min {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must be at least %d characters", *min)})
		}
		if max := tagInt(field, "max_length"); max != nil && len(s) > *max {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must be at most %d characters", *max)})
		}
		if pattern := field.Tag.Get("pattern"); pattern != "" {
			ok, err := regexp.MatchString(pattern, s)
			if err != nil || !ok {
				errs = append(errs, FieldError{Field: path, Message: "has an invalid format"})
			}
		}
		if format := field.Tag.Get("format"); format != "" {
			if msg := checkFormat(format, s); msg != "" {
				errs = append(errs, FieldError{Field: path, Message: msg})
			}
		}
		if raw := field.Tag.Get("enum"); raw != "" && !enumHas(parseEnum(raw), s) {
			errs = append(errs, FieldError{Field: path, Message: "is not an allowed value"})
		}
	case reflect.Int, reflect.Int64:
		n := fv.Int()
		if min := tagFloat(field, "min"); min != nil && float64(n) < *min {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must be >= %v", *min)})
		}
		if max := tagFloat(field, "max"); max != nil && float64(n) > *max {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must be <= %v", *max)})
		}
	case reflect.Slice:
		n := fv.Len()
		if required && n == 0 {
			errs = append(errs, FieldError{Field: path, Message: "is required"})
		}
		if min := tagInt(field, "min_items"); min != nil && n < *min {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must have at least %d items", *min)})
		}
		if max := tagInt(field, "max_items"); max != nil && n > *max {
			errs = append(errs, FieldError{Field: path, Message: fmt.Sprintf("must have at most %d items", *max)})
		}
	}
	return errs
}

func checkFormat(format, value string) string {
	switch format {
	case "url":
		u, err := url.Parse(value)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return "must be a URL"
		}
	case "email":
		if _, err := mail.ParseAddress(value); err != nil {
			return "must be an email address"
		}
	case "hostport":
		if _, _, err := net.SplitHostPort(value); err != nil {
			if !strings.HasPrefix(value, ":") {
				return "must be a host:port listen address"
			}
			if _, err := strconv.Atoi(strings.TrimPrefix(value, ":")); err != nil {
				return "must be a host:port listen address"
			}
		}
	case "path":
		if strings.TrimSpace(value) == "" {
			return "must be a path"
		}
	}
	return ""
}

func enumHas(opts []EnumOption, value string) bool {
	for _, opt := range opts {
		if opt.Value == value {
			return true
		}
	}
	return false
}

// CompletenessErrors reports missing labels or Describe entries for unknown fields.
func CompletenessErrors(typeName string, v any, desc map[string]FieldDesc) []string {
	schema, err := SchemaOf(v, desc)
	if err != nil {
		return []string{typeName + ": " + err.Error()}
	}
	known := map[string]struct{}{}
	var errs []string
	for _, field := range schema {
		known[field.Name] = struct{}{}
		if strings.TrimSpace(field.Label) == "" {
			errs = append(errs, typeName+"."+field.Name+" is missing a label")
		}
	}
	for name := range desc {
		if _, ok := known[name]; !ok {
			errs = append(errs, typeName+" Describe names unknown field "+name)
		}
	}
	return errs
}

// SplitSecrets separates secret and non-secret fields using the schema.
func SplitSecrets(schema []FieldSchema, values map[string]any) (settings, secrets map[string]any) {
	settings = map[string]any{}
	secrets = map[string]any{}
	secret := map[string]struct{}{}
	for _, field := range schema {
		if field.Secret {
			secret[field.Name] = struct{}{}
		}
	}
	for key, value := range values {
		if _, ok := secret[key]; ok {
			secrets[key] = value
			continue
		}
		settings[key] = value
	}
	return settings, secrets
}

// RedactSecrets returns a copy of secrets with set/not-set status only.
func RedactSecrets(schema []FieldSchema, secrets map[string]any) map[string]any {
	out := map[string]any{}
	for _, field := range schema {
		if !field.Secret {
			continue
		}
		set := false
		if secrets != nil {
			if v, ok := secrets[field.Name]; ok && strings.TrimSpace(fmt.Sprint(v)) != "" {
				set = true
			}
		}
		out[field.Name] = map[string]any{"set": set}
	}
	return out
}

// MergeSecrets applies the omitted-keeps / empty-clears rule.
func MergeSecrets(schema []FieldSchema, stored, update map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range stored {
		out[k] = v
	}
	for _, field := range schema {
		if !field.Secret {
			continue
		}
		if update == nil {
			continue
		}
		value, present := update[field.Name]
		if !present {
			continue
		}
		if value == nil || strings.TrimSpace(fmt.Sprint(value)) == "" {
			delete(out, field.Name)
			continue
		}
		out[field.Name] = value
	}
	return out
}
