package effluent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	ntfyAdapterName        = "ntfy"
	ntfyConfigVersion      = 1
	defaultNtfyServerURL   = "https://ntfy.sh"
	defaultNtfyBackoff     = time.Second
	defaultNtfyBackoffMax  = 30 * time.Second
	defaultNtfyGiveUpAfter = time.Minute
	defaultNtfyDeadAfter   = 10
	ntfyMaxBodyBytes       = 4096
)

var ntfyTopicPattern = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

func init() {
	RegisterCompiled(ntfyAdapterName, func() Adapter { return &ntfyAdapter{} })
}

type ntfyLaunchConfig struct {
	Backoff                      string `json:"backoff"`
	BackoffMax                   string `json:"backoff_max"`
	GiveUpAfter                  string `json:"give_up_after"`
	DeadAfterConsecutiveFailures *int   `json:"dead_after_consecutive_failures"`
}

type ntfyRuntimeConfig struct {
	Targets map[string]ntfyTargetConfig `json:"targets"`
}

type ntfyTargetConfig struct {
	ServerURL   string `json:"server_url,omitempty"`
	Topic       string `json:"topic"`
	AccessToken string `json:"access_token,omitempty"`
	Actor       string `json:"actor,omitempty"`
	ClickURL    string `json:"click_url,omitempty"`
}

type ntfyAdapter struct {
	mu              sync.Mutex
	targets         map[string]ntfyTargetConfig
	backoff         time.Duration
	backoffMax      time.Duration
	giveUp          time.Duration
	deadAfter       int
	prepared        bool
	store           storage.Storage
	targetPublisher TargetPublisher
	client          *http.Client
}

func (a *ntfyAdapter) Name() string { return ntfyAdapterName }

func (a *ntfyAdapter) SecretTargetFields() []string { return []string{"access_token"} }

func (a *ntfyAdapter) Prepare(ctx context.Context, opts Options) error {
	launch, err := resolveNtfyLaunchConfig(opts)
	if err != nil {
		return err
	}
	if err := seedNtfyRuntimeConfig(opts); err != nil {
		return err
	}
	runtime, err := loadNtfyRuntimeConfig(opts.Store)
	if err != nil {
		return err
	}
	names := ntfyTargetNames(runtime.Targets)
	if opts.TargetPublisher != nil {
		if err := opts.TargetPublisher.PublishTargets(ctx, names); err != nil {
			return err
		}
	} else if opts.Store != nil {
		if err := opts.Store.PublishTargets(ctx, ntfyAdapterName, names); err != nil {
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
	if a.client == nil {
		a.client = &http.Client{Timeout: 15 * time.Second}
	}
	a.mu.Unlock()
	return nil
}

func (a *ntfyAdapter) Start(ctx context.Context) error {
	a.mu.Lock()
	prepared := a.prepared
	a.mu.Unlock()
	if !prepared {
		return fmt.Errorf("ntfy adapter is not prepared")
	}
	<-ctx.Done()
	return nil
}

func (a *ntfyAdapter) Health(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.prepared {
		return fmt.Errorf("ntfy adapter is not prepared")
	}
	return nil
}

func (a *ntfyAdapter) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) {
	cfg, err := parseNtfyRuntimeConfig(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(cfg)
}

func (a *ntfyAdapter) Send(ctx context.Context, delivery Delivery) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	target, ok := a.targets[delivery.Target]
	client := a.client
	a.mu.Unlock()
	if !ok {
		return fmt.Errorf("unknown ntfy target %q", delivery.Target)
	}
	if client == nil {
		client = http.DefaultClient
	}
	payload, err := a.renderNtfyPayload(target, delivery)
	if err != nil {
		return err
	}
	return publishNtfy(ctx, client, target, payload)
}

func (a *ntfyAdapter) SupportsDeliveryReceipts() bool { return false }

func (a *ntfyAdapter) Backoff(attempt int) time.Duration {
	a.mu.Lock()
	delay := a.backoff
	max := a.backoffMax
	a.mu.Unlock()
	if delay <= 0 {
		delay = defaultNtfyBackoff
	}
	if max <= 0 {
		max = defaultNtfyBackoffMax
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

func (a *ntfyAdapter) GiveUpAfter() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.giveUp <= 0 {
		return defaultNtfyGiveUpAfter
	}
	return a.giveUp
}

func (a *ntfyAdapter) DeadAfterConsecutiveFailures() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.deadAfter <= 0 {
		return defaultNtfyDeadAfter
	}
	return a.deadAfter
}

type resolvedNtfyLaunch struct {
	backoff    time.Duration
	backoffMax time.Duration
	giveUp     time.Duration
	deadAfter  int
}

func resolveNtfyLaunchConfig(opts Options) (resolvedNtfyLaunch, error) {
	out := resolvedNtfyLaunch{
		backoff:    defaultNtfyBackoff,
		backoffMax: defaultNtfyBackoffMax,
		giveUp:     defaultNtfyGiveUpAfter,
		deadAfter:  defaultNtfyDeadAfter,
	}
	if len(opts.Config) > 0 {
		var cfg ntfyLaunchConfig
		if err := json.Unmarshal(opts.Config, &cfg); err != nil {
			return resolvedNtfyLaunch{}, fmt.Errorf("ntfy config: %w", err)
		}
		if err := applyNtfyLaunch(&out, cfg); err != nil {
			return resolvedNtfyLaunch{}, err
		}
	}
	if opts.LookupEnv != nil {
		if err := applyNtfyLaunchEnv(&out, opts.LookupEnv); err != nil {
			return resolvedNtfyLaunch{}, err
		}
	}
	if out.backoff <= 0 || out.backoffMax <= 0 || out.giveUp <= 0 || out.deadAfter <= 0 {
		return resolvedNtfyLaunch{}, fmt.Errorf("ntfy retry settings must be positive")
	}
	return out, nil
}

func applyNtfyLaunch(out *resolvedNtfyLaunch, cfg ntfyLaunchConfig) error {
	if strings.TrimSpace(cfg.Backoff) != "" {
		d, err := time.ParseDuration(cfg.Backoff)
		if err != nil {
			return fmt.Errorf("ntfy config backoff: %w", err)
		}
		out.backoff = d
	}
	if strings.TrimSpace(cfg.BackoffMax) != "" {
		d, err := time.ParseDuration(cfg.BackoffMax)
		if err != nil {
			return fmt.Errorf("ntfy config backoff_max: %w", err)
		}
		out.backoffMax = d
	}
	if strings.TrimSpace(cfg.GiveUpAfter) != "" {
		d, err := time.ParseDuration(cfg.GiveUpAfter)
		if err != nil {
			return fmt.Errorf("ntfy config give_up_after: %w", err)
		}
		out.giveUp = d
	}
	if cfg.DeadAfterConsecutiveFailures != nil {
		out.deadAfter = *cfg.DeadAfterConsecutiveFailures
	}
	return nil
}

func applyNtfyLaunchEnv(out *resolvedNtfyLaunch, lookup func(string) (string, bool)) error {
	if value, ok := lookup("BACKOFF"); ok && strings.TrimSpace(value) != "" {
		d, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("ntfy BACKOFF: %w", err)
		}
		out.backoff = d
	}
	if value, ok := lookup("BACKOFF_MAX"); ok && strings.TrimSpace(value) != "" {
		d, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("ntfy BACKOFF_MAX: %w", err)
		}
		out.backoffMax = d
	}
	if value, ok := lookup("GIVE_UP_AFTER"); ok && strings.TrimSpace(value) != "" {
		d, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("ntfy GIVE_UP_AFTER: %w", err)
		}
		out.giveUp = d
	}
	if value, ok := lookup("DEAD_AFTER_CONSECUTIVE_FAILURES"); ok && strings.TrimSpace(value) != "" {
		var n int
		if _, err := fmt.Sscanf(value, "%d", &n); err != nil {
			return fmt.Errorf("ntfy DEAD_AFTER_CONSECUTIVE_FAILURES: %w", err)
		}
		out.deadAfter = n
	}
	return nil
}

func seedNtfyRuntimeConfig(opts Options) error {
	if opts.Store == nil {
		return nil
	}
	existing, err := opts.Store.GetEffluentAdapterConfig(ntfyAdapterName)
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
	normalized, err := (&ntfyAdapter{}).ValidateConfig(raw)
	if err != nil {
		return err
	}
	return opts.Store.SaveEffluentAdapterConfig(storage.AdapterConfig{
		Name: ntfyAdapterName, Settings: string(normalized), BlobVersion: ntfyConfigVersion,
	})
}

func loadNtfyRuntimeConfig(store storage.Storage) (ntfyRuntimeConfig, error) {
	if store == nil {
		return ntfyRuntimeConfig{Targets: map[string]ntfyTargetConfig{}}, nil
	}
	cfg, err := store.GetEffluentAdapterConfig(ntfyAdapterName)
	if err != nil {
		return ntfyRuntimeConfig{}, err
	}
	if cfg == nil {
		return ntfyRuntimeConfig{Targets: map[string]ntfyTargetConfig{}}, nil
	}
	return parseNtfyRuntimeConfig(json.RawMessage(cfg.Settings))
}

func parseNtfyRuntimeConfig(raw json.RawMessage) (ntfyRuntimeConfig, error) {
	cfg := ntfyRuntimeConfig{Targets: map[string]ntfyTargetConfig{}}
	if len(raw) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ntfyRuntimeConfig{}, fmt.Errorf("ntfy runtime config: %w", err)
	}
	if cfg.Targets == nil {
		cfg.Targets = map[string]ntfyTargetConfig{}
	}
	for name, target := range cfg.Targets {
		normalized, err := normalizeNtfyTarget(name, target)
		if err != nil {
			return ntfyRuntimeConfig{}, err
		}
		cfg.Targets[name] = normalized
	}
	return cfg, nil
}

func normalizeNtfyTarget(name string, target ntfyTargetConfig) (ntfyTargetConfig, error) {
	if strings.TrimSpace(name) == "" {
		return ntfyTargetConfig{}, fmt.Errorf("ntfy target name is required")
	}
	target.Topic = strings.TrimSpace(target.Topic)
	if target.Topic == "" {
		return ntfyTargetConfig{}, fmt.Errorf("ntfy target %s topic is required", name)
	}
	if !ntfyTopicPattern.MatchString(target.Topic) {
		return ntfyTargetConfig{}, fmt.Errorf("ntfy target %s topic is invalid", name)
	}
	server := strings.TrimSpace(target.ServerURL)
	if server == "" {
		server = defaultNtfyServerURL
	}
	parsed, err := url.Parse(server)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ntfyTargetConfig{}, fmt.Errorf("ntfy target %s server_url is invalid", name)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ntfyTargetConfig{}, fmt.Errorf("ntfy target %s server_url must be http or https", name)
	}
	target.ServerURL = strings.TrimRight(parsed.String(), "/")
	target.Actor = strings.TrimSpace(target.Actor)
	target.ClickURL = strings.TrimSpace(target.ClickURL)
	target.AccessToken = strings.TrimSpace(target.AccessToken)
	return target, nil
}

func ntfyTargetNames(targets map[string]ntfyTargetConfig) []string {
	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	return names
}

type ntfyPublish struct {
	Topic    string       `json:"topic"`
	Title    string       `json:"title,omitempty"`
	Message  string       `json:"message"`
	Priority int          `json:"priority,omitempty"`
	Tags     []string     `json:"tags,omitempty"`
	Click    string       `json:"click,omitempty"`
	Actions  []ntfyAction `json:"actions,omitempty"`
}

type ntfyAction struct {
	Action  string            `json:"action"`
	Label   string            `json:"label"`
	URL     string            `json:"url"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Clear   bool              `json:"clear,omitempty"`
}

func (a *ntfyAdapter) renderNtfyPayload(target ntfyTargetConfig, delivery Delivery) (ntfyPublish, error) {
	title := delivery.Title
	if title == "" {
		title = delivery.Subject
	}
	message := delivery.Body
	if message == "" {
		message = title
	}
	return ntfyPublish{
		Topic:   target.Topic,
		Title:   title,
		Message: message,
		Click:   target.ClickURL,
	}, nil
}

func publishNtfy(ctx context.Context, client *http.Client, target ntfyTargetConfig, payload ntfyPublish) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.ServerURL+"/", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if target.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+target.AccessToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("ntfy publish retryable: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return fmt.Errorf("ntfy publish retryable: status %d", resp.StatusCode)
	}
	return fmt.Errorf("ntfy publish permanent: status %d", resp.StatusCode)
}
