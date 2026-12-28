package effluent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	slogAdapterName        = "slog"
	slogConfigVersion      = 1
	defaultSlogBackoff     = time.Second
	defaultSlogBackoffMax  = 30 * time.Second
	defaultSlogGiveUpAfter = time.Minute
	defaultSlogDeadAfter   = 10
	defaultSlogFileLimit   = 32 << 10
	slogRecordSeparator    = "\n"
	slogDigestMessageBreak = "\n\n"
)

func init() {
	RegisterCompiled(slogAdapterName, func() Adapter { return &slogAdapter{} })
}

type slogLaunchConfig struct {
	Backoff                      string `json:"backoff"`
	BackoffMax                   string `json:"backoff_max"`
	GiveUpAfter                  string `json:"give_up_after"`
	DeadAfterConsecutiveFailures *int   `json:"dead_after_consecutive_failures"`
}

type slogRuntimeConfig struct {
	Targets map[string]slogTargetConfig `json:"targets"`
}

type slogTargetConfig struct {
	Output string `json:"output"`
	Format string `json:"format"`
	Limit  *int   `json:"limit,omitempty"`
}

type slogAdapter struct {
	mu              sync.Mutex
	targets         map[string]slogTargetConfig
	backoff         time.Duration
	backoffMax      time.Duration
	giveUp          time.Duration
	deadAfter       int
	prepared        bool
	files           map[string]*sync.Mutex
	store           storage.Storage
	targetPublisher TargetPublisher
}

func (a *slogAdapter) Name() string { return slogAdapterName }

func (a *slogAdapter) Prepare(ctx context.Context, opts Options) error {
	launch, err := resolveSlogLaunchConfig(opts)
	if err != nil {
		return err
	}
	if err := seedSlogRuntimeConfig(opts); err != nil {
		return err
	}
	runtime, err := loadSlogRuntimeConfig(opts.Store)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(runtime.Targets))
	for name := range runtime.Targets {
		names = append(names, name)
	}
	if opts.TargetPublisher != nil {
		if err := opts.TargetPublisher.PublishTargets(ctx, names); err != nil {
			return err
		}
	} else if opts.Store != nil {
		if err := opts.Store.PublishTargets(ctx, slogAdapterName, names); err != nil {
			return err
		}
	}

	a.mu.Lock()
	a.targets = runtime.Targets
	a.backoff = launch.backoff
	a.backoffMax = launch.backoffMax
	a.giveUp = launch.giveUp
	a.deadAfter = launch.deadAfter
	a.prepared = true
	a.store = opts.Store
	a.targetPublisher = opts.TargetPublisher
	if a.files == nil {
		a.files = map[string]*sync.Mutex{}
	}
	a.mu.Unlock()
	return nil
}

func (a *slogAdapter) Start(ctx context.Context) error {
	a.mu.Lock()
	prepared := a.prepared
	a.mu.Unlock()
	if !prepared {
		return fmt.Errorf("slog adapter is not prepared")
	}
	<-ctx.Done()
	return nil
}

func (a *slogAdapter) Health(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.prepared {
		return fmt.Errorf("slog adapter is not prepared")
	}
	return nil
}

func (a *slogAdapter) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) {
	cfg, err := parseSlogRuntimeConfig(raw)
	if err != nil {
		return nil, err
	}
	normalized, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	return normalized, nil
}

func (a *slogAdapter) Send(ctx context.Context, delivery Delivery) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	target, ok := a.targets[delivery.Target]
	a.mu.Unlock()
	if !ok {
		return fmt.Errorf("unknown slog target %q", delivery.Target)
	}
	record, err := formatSlogDelivery(delivery, target.Format)
	if err != nil {
		return err
	}
	return a.writeRecord(target, record)
}

func (a *slogAdapter) SupportsDeliveryReceipts() bool { return false }

func (a *slogAdapter) Backoff(attempt int) time.Duration {
	a.mu.Lock()
	delay := a.backoff
	max := a.backoffMax
	a.mu.Unlock()
	if delay <= 0 {
		delay = defaultSlogBackoff
	}
	if max <= 0 {
		max = defaultSlogBackoffMax
	}
	if attempt < 1 {
		attempt = 1
	}
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= max {
			return max
		}
	}
	if delay > max {
		return max
	}
	return delay
}

func (a *slogAdapter) GiveUpAfter() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.giveUp <= 0 {
		return defaultSlogGiveUpAfter
	}
	return a.giveUp
}

func (a *slogAdapter) DeadAfterConsecutiveFailures() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.deadAfter <= 0 {
		return defaultSlogDeadAfter
	}
	return a.deadAfter
}

type resolvedSlogLaunch struct {
	backoff    time.Duration
	backoffMax time.Duration
	giveUp     time.Duration
	deadAfter  int
}

func resolveSlogLaunchConfig(opts Options) (resolvedSlogLaunch, error) {
	out := resolvedSlogLaunch{
		backoff:    defaultSlogBackoff,
		backoffMax: defaultSlogBackoffMax,
		giveUp:     defaultSlogGiveUpAfter,
		deadAfter:  defaultSlogDeadAfter,
	}
	if len(opts.Config) > 0 {
		var cfg slogLaunchConfig
		if err := json.Unmarshal(opts.Config, &cfg); err != nil {
			return resolvedSlogLaunch{}, fmt.Errorf("slog config: %w", err)
		}
		if err := applySlogLaunch(&out, cfg); err != nil {
			return resolvedSlogLaunch{}, err
		}
	}
	if opts.LookupEnv != nil {
		if value, ok := opts.LookupEnv("BACKOFF"); ok && strings.TrimSpace(value) != "" {
			d, err := time.ParseDuration(value)
			if err != nil {
				return resolvedSlogLaunch{}, fmt.Errorf("slog BACKOFF: %w", err)
			}
			out.backoff = d
		}
		if value, ok := opts.LookupEnv("BACKOFF_MAX"); ok && strings.TrimSpace(value) != "" {
			d, err := time.ParseDuration(value)
			if err != nil {
				return resolvedSlogLaunch{}, fmt.Errorf("slog BACKOFF_MAX: %w", err)
			}
			out.backoffMax = d
		}
		if value, ok := opts.LookupEnv("GIVE_UP_AFTER"); ok && strings.TrimSpace(value) != "" {
			d, err := time.ParseDuration(value)
			if err != nil {
				return resolvedSlogLaunch{}, fmt.Errorf("slog GIVE_UP_AFTER: %w", err)
			}
			out.giveUp = d
		}
		if value, ok := opts.LookupEnv("DEAD_AFTER_CONSECUTIVE_FAILURES"); ok && strings.TrimSpace(value) != "" {
			var n int
			if _, err := fmt.Sscanf(value, "%d", &n); err != nil {
				return resolvedSlogLaunch{}, fmt.Errorf("slog DEAD_AFTER_CONSECUTIVE_FAILURES: %w", err)
			}
			out.deadAfter = n
		}
	}
	if out.backoff <= 0 || out.backoffMax <= 0 || out.giveUp <= 0 || out.deadAfter <= 0 {
		return resolvedSlogLaunch{}, fmt.Errorf("slog retry settings must be positive")
	}
	return out, nil
}

func applySlogLaunch(out *resolvedSlogLaunch, cfg slogLaunchConfig) error {
	if strings.TrimSpace(cfg.Backoff) != "" {
		d, err := time.ParseDuration(cfg.Backoff)
		if err != nil {
			return fmt.Errorf("slog config backoff: %w", err)
		}
		out.backoff = d
	}
	if strings.TrimSpace(cfg.BackoffMax) != "" {
		d, err := time.ParseDuration(cfg.BackoffMax)
		if err != nil {
			return fmt.Errorf("slog config backoff_max: %w", err)
		}
		out.backoffMax = d
	}
	if strings.TrimSpace(cfg.GiveUpAfter) != "" {
		d, err := time.ParseDuration(cfg.GiveUpAfter)
		if err != nil {
			return fmt.Errorf("slog config give_up_after: %w", err)
		}
		out.giveUp = d
	}
	if cfg.DeadAfterConsecutiveFailures != nil {
		out.deadAfter = *cfg.DeadAfterConsecutiveFailures
	}
	return nil
}

func seedSlogRuntimeConfig(opts Options) error {
	if opts.Store == nil {
		return nil
	}
	existing, err := opts.Store.GetEffluentAdapterConfig(slogAdapterName)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil
	}
	raw := opts.Setup
	if len(raw) == 0 {
		raw = json.RawMessage(`{"targets":{}}`)
	}
	normalized, err := (&slogAdapter{}).ValidateConfig(raw)
	if err != nil {
		return err
	}
	return opts.Store.SaveEffluentAdapterConfig(storage.AdapterConfig{
		Name:        slogAdapterName,
		Settings:    string(normalized),
		BlobVersion: slogConfigVersion,
	})
}

func loadSlogRuntimeConfig(store storage.Storage) (slogRuntimeConfig, error) {
	if store == nil {
		return slogRuntimeConfig{Targets: map[string]slogTargetConfig{}}, nil
	}
	cfg, err := store.GetEffluentAdapterConfig(slogAdapterName)
	if err != nil {
		return slogRuntimeConfig{}, err
	}
	if cfg == nil {
		return slogRuntimeConfig{Targets: map[string]slogTargetConfig{}}, nil
	}
	return parseSlogRuntimeConfig(json.RawMessage(cfg.Settings))
}

func parseSlogRuntimeConfig(raw json.RawMessage) (slogRuntimeConfig, error) {
	if len(raw) == 0 {
		return slogRuntimeConfig{Targets: map[string]slogTargetConfig{}}, nil
	}
	var cfg slogRuntimeConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return slogRuntimeConfig{}, fmt.Errorf("slog runtime config: %w", err)
	}
	if cfg.Targets == nil {
		cfg.Targets = map[string]slogTargetConfig{}
	}
	for name, target := range cfg.Targets {
		if strings.TrimSpace(name) == "" {
			return slogRuntimeConfig{}, fmt.Errorf("slog target name is required")
		}
		normalized, err := normalizeSlogTarget(target)
		if err != nil {
			return slogRuntimeConfig{}, fmt.Errorf("slog target %s: %w", name, err)
		}
		cfg.Targets[name] = normalized
	}
	return cfg, nil
}

func normalizeSlogTarget(target slogTargetConfig) (slogTargetConfig, error) {
	output := strings.TrimSpace(target.Output)
	format := strings.TrimSpace(target.Format)
	if output == "" {
		return slogTargetConfig{}, fmt.Errorf("output is required")
	}
	if format == "" {
		return slogTargetConfig{}, fmt.Errorf("format is required")
	}
	if format != "text" && format != "json" {
		return slogTargetConfig{}, fmt.Errorf("format must be text or json")
	}
	target.Output = output
	target.Format = format
	if output != "stdout" && output != "stderr" {
		if target.Limit == nil {
			limit := defaultSlogFileLimit
			target.Limit = &limit
		} else if *target.Limit <= 0 {
			return slogTargetConfig{}, fmt.Errorf("limit must be positive")
		}
	}
	return target, nil
}

func formatSlogDelivery(delivery Delivery, format string) (string, error) {
	if delivery.Kind == storage.KindDigest || len(delivery.Digest) > 0 {
		return formatSlogDigest(delivery, format)
	}
	msg, err := formatSlogMessage(delivery.ID, delivery.Source, delivery.Subject, delivery.Topic, delivery.Severity, delivery.Time, delivery.ReceivedAt, delivery.Title, delivery.Body, delivery.ResolutionNotice, format)
	if err != nil {
		return "", err
	}
	return appendSlogActions(msg, delivery.AckActions, delivery.ResolveActions, format)
}

func formatSlogDigest(delivery Delivery, format string) (string, error) {
	parts := make([]string, 0, len(delivery.Digest))
	for _, item := range delivery.Digest {
		part, err := formatSlogMessage(item.ID, item.Source, item.Subject, item.Topic, item.Severity, item.Time, item.ReceivedAt, item.Title, item.Body, item.ResolutionNotice, format)
		if err != nil {
			return "", err
		}
		if len(item.Times) > 0 && format == "text" {
			stamps := make([]string, 0, len(item.Times))
			for _, ts := range item.Times {
				stamps = append(stamps, ts.UTC().Format(time.RFC3339Nano))
			}
			part += " times=" + strings.Join(stamps, ",")
		}
		part, err = appendSlogActions(part, item.AckActions, item.ResolveActions, format)
		if err != nil {
			return "", err
		}
		parts = append(parts, part)
	}
	if format == "json" {
		payload := map[string]any{
			"kind":     storage.KindDigest,
			"adapter":  delivery.Adapter,
			"target":   delivery.Target,
			"messages": delivery.Digest,
		}
		if len(delivery.AckActions) > 0 {
			payload["ack_actions"] = delivery.AckActions
		}
		if len(delivery.ResolveActions) > 0 {
			payload["resolve_actions"] = delivery.ResolveActions
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	return strings.Join(parts, slogDigestMessageBreak), nil
}

func formatSlogMessage(id, source, subject, topic, severity string, when, received time.Time, title, body string, resolution bool, format string) (string, error) {
	if format == "json" {
		payload := map[string]any{
			"id":                id,
			"source":            source,
			"subject":           subject,
			"topic":             topic,
			"severity":          severity,
			"title":             title,
			"body":              body,
			"resolution_notice": resolution,
		}
		if !when.IsZero() {
			payload["time"] = when.UTC().Format(time.RFC3339Nano)
		}
		if !received.IsZero() {
			payload["received_at"] = received.UTC().Format(time.RFC3339Nano)
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	var b strings.Builder
	if resolution {
		b.WriteString("resolution")
	} else {
		b.WriteString("notice")
	}
	if id != "" {
		b.WriteString(" id=")
		b.WriteString(id)
	}
	if source != "" {
		b.WriteString(" source=")
		b.WriteString(source)
	}
	if subject != "" {
		b.WriteString(" subject=")
		b.WriteString(subject)
	}
	if topic != "" {
		b.WriteString(" topic=")
		b.WriteString(topic)
	}
	if severity != "" {
		b.WriteString(" severity=")
		b.WriteString(severity)
	}
	if title != "" {
		b.WriteString(" title=")
		b.WriteString(title)
	}
	if body != "" {
		b.WriteString(" body=")
		b.WriteString(body)
	}
	return b.String(), nil
}

func appendSlogActions(record string, acks, resolves []string, format string) (string, error) {
	if len(acks) == 0 && len(resolves) == 0 {
		return record, nil
	}
	if format == "json" {
		var payload map[string]any
		if err := json.Unmarshal([]byte(record), &payload); err != nil {
			return "", err
		}
		if len(acks) > 0 {
			payload["ack_actions"] = acks
		}
		if len(resolves) > 0 {
			payload["resolve_actions"] = resolves
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	var b strings.Builder
	b.WriteString(record)
	for _, action := range acks {
		b.WriteString(" ack=")
		b.WriteString(action)
	}
	for _, action := range resolves {
		b.WriteString(" resolve=")
		b.WriteString(action)
	}
	return b.String(), nil
}

func (a *slogAdapter) writeRecord(target slogTargetConfig, record string) error {
	line := record + slogRecordSeparator
	switch target.Output {
	case "stdout":
		return writeFull(os.Stdout, line)
	case "stderr":
		return writeFull(os.Stderr, line)
	default:
		lock := a.fileLock(target.Output)
		lock.Lock()
		defer lock.Unlock()
		f, err := os.OpenFile(target.Output, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		if err := writeFull(f, line); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		limit := defaultSlogFileLimit
		if target.Limit != nil {
			limit = *target.Limit
		}
		return pruneSlogFile(target.Output, limit)
	}
}

func (a *slogAdapter) fileLock(path string) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.files == nil {
		a.files = map[string]*sync.Mutex{}
	}
	lock, ok := a.files[path]
	if !ok {
		lock = &sync.Mutex{}
		a.files[path] = lock
	}
	return lock
}

func writeFull(w io.Writer, data string) error {
	n, err := io.WriteString(w, data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return fmt.Errorf("short write: wrote %d of %d bytes", n, len(data))
	}
	return nil
}

func pruneSlogFile(path string, limit int) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(data) <= limit {
		return nil
	}
	records := splitSlogRecords(data)
	if len(records) == 0 {
		return nil
	}
	if len(records[len(records)-1]) > limit {
		return os.WriteFile(path, records[len(records)-1], 0o644)
	}
	kept := records
	for len(kept) > 1 && recordsSize(kept) > limit {
		kept = kept[1:]
	}
	return os.WriteFile(path, joinSlogRecords(kept), 0o644)
}

func splitSlogRecords(data []byte) [][]byte {
	if len(data) == 0 {
		return nil
	}
	parts := strings.SplitAfter(string(data), slogRecordSeparator)
	var records [][]byte
	for _, part := range parts {
		if part == "" {
			continue
		}
		records = append(records, []byte(part))
	}
	return records
}

func recordsSize(records [][]byte) int {
	n := 0
	for _, record := range records {
		n += len(record)
	}
	return n
}

func joinSlogRecords(records [][]byte) []byte {
	var out []byte
	for _, record := range records {
		out = append(out, record...)
	}
	return out
}
