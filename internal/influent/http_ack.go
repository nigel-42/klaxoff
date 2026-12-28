package influent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	httpAckAdapterName   = "http-ack"
	defaultHTTPAckListen = ":8081"
	httpAckConfigVersion = 1
)

func init() {
	RegisterCompiled(httpAckAdapterName, func() Adapter { return &httpAckAdapter{} })
}

type httpAckLaunchConfig struct {
	Listen string `json:"listen"`
}

type httpAckSourceConfig struct {
	BaseURL string `json:"base_url"`
}

// HTTPAckRuntimeConfig is the versioned http-ack blob stored in influent_adapter_config.
type HTTPAckRuntimeConfig struct {
	Keys       []HTTPKeyEntry                 `json:"keys"`
	AckSources map[string]httpAckSourceConfig `json:"ack_sources"`
}

type httpAckSetupConfig struct {
	Keys       []httpSetupKey                 `json:"keys"`
	AckSources map[string]httpAckSourceConfig `json:"ack_sources"`
}

type httpAckAdapter struct {
	mu                 sync.Mutex
	listen             string
	runtime            HTTPAckRuntimeConfig
	listener           net.Listener
	server             *http.Server
	sink               Sink
	actionSink         ActionSink
	store              storage.Storage
	sourcePublisher    SourcePublisher
	ackSourcePublisher AckSourcePublisher
}

func (a *httpAckAdapter) Name() string { return httpAckAdapterName }

func (a *httpAckAdapter) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) {
	cfg, err := parseHTTPAckRuntimeConfig(raw)
	if err != nil {
		return nil, err
	}
	normalized, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	return normalized, nil
}

func (a *httpAckAdapter) Prepare(ctx context.Context, opts Options) error {
	listen, err := resolveHTTPAckListen(opts)
	if err != nil {
		return err
	}
	if err := seedHTTPAckRuntimeConfig(opts.Store, opts.Setup); err != nil {
		return err
	}
	runtime, err := loadHTTPAckRuntimeConfig(opts.Store)
	if err != nil {
		return err
	}
	if err := publishHTTPAckSources(ctx, opts, runtime); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listen, err)
	}

	a.mu.Lock()
	a.listen = listen
	a.runtime = runtime
	a.listener = ln
	a.sink = opts.Sink
	a.actionSink = opts.ActionSink
	a.store = opts.Store
	a.sourcePublisher = opts.SourcePublisher
	a.ackSourcePublisher = opts.AckSourcePublisher
	a.mu.Unlock()
	return nil
}

func resolveHTTPAckListen(opts Options) (string, error) {
	listen := defaultHTTPAckListen
	if len(opts.Config) > 0 {
		var cfg httpAckLaunchConfig
		if err := json.Unmarshal(opts.Config, &cfg); err != nil {
			return "", fmt.Errorf("http-ack config: %w", err)
		}
		if strings.TrimSpace(cfg.Listen) != "" {
			listen = cfg.Listen
		}
	}
	if opts.LookupEnv != nil {
		if value, ok := opts.LookupEnv("LISTEN"); ok && strings.TrimSpace(value) != "" {
			listen = value
		}
	}
	return listen, nil
}

func (a *httpAckAdapter) Start(ctx context.Context) error {
	a.mu.Lock()
	ln := a.listener
	sink := a.sink
	actionSink := a.actionSink
	a.mu.Unlock()
	if ln == nil {
		return fmt.Errorf("http-ack adapter is not prepared")
	}
	if sink == nil {
		return fmt.Errorf("http-ack adapter sink is not prepared")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.HandleFunc("POST /v1/notices", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		keys := HTTPRuntimeConfig{Keys: a.runtime.Keys}
		a.mu.Unlock()
		handleNoticePOST(w, r, sink, keys)
	})
	mux.HandleFunc("GET /v1/ack/{token}", func(w http.ResponseWriter, r *http.Request) {
		handleActionConfirm(w, r, ActionKindAck)
	})
	mux.HandleFunc("GET /v1/resolve/{token}", func(w http.ResponseWriter, r *http.Request) {
		handleActionConfirm(w, r, ActionKindResolve)
	})
	mux.HandleFunc("POST /v1/ack/{token}", func(w http.ResponseWriter, r *http.Request) {
		handleActionPOST(w, r, actionSink, ActionKindAck)
	})
	mux.HandleFunc("POST /v1/resolve/{token}", func(w http.ResponseWriter, r *http.Request) {
		handleActionPOST(w, r, actionSink, ActionKindResolve)
	})
	server := &http.Server{Handler: mux}

	a.mu.Lock()
	a.server = server
	a.mu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		err := server.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.SetKeepAlivesEnabled(false)
		_ = server.Shutdown(shutdownCtx)
		_ = server.Close()
		<-errCh
		a.mu.Lock()
		a.server = nil
		a.listener = nil
		a.mu.Unlock()
		return nil
	case err := <-errCh:
		a.mu.Lock()
		a.server = nil
		a.listener = nil
		a.mu.Unlock()
		return err
	}
}

func (a *httpAckAdapter) Health(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener == nil || a.server == nil {
		return fmt.Errorf("http-ack adapter is not serving")
	}
	return nil
}

func (a *httpAckAdapter) FormatAction(ctx context.Context, req ActionFormatRequest) (string, error) {
	a.mu.Lock()
	runtime := a.runtime
	a.mu.Unlock()
	src, ok := runtime.AckSources[req.AckSource]
	if !ok {
		return "", fmt.Errorf("unknown ack source %q", req.AckSource)
	}
	base := strings.TrimRight(strings.TrimSpace(src.BaseURL), "/")
	if base == "" {
		return "", fmt.Errorf("ack source %q is missing base_url", req.AckSource)
	}
	kind := req.Kind
	if kind != ActionKindAck && kind != ActionKindResolve {
		return "", fmt.Errorf("invalid action kind %q", req.Kind)
	}
	if strings.TrimSpace(req.Token) == "" {
		return "", fmt.Errorf("action token is required")
	}
	return base + "/v1/" + kind + "/" + req.Token, nil
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func handleActionConfirm(w http.ResponseWriter, r *http.Request, kind string) {
	token := r.PathValue("token")
	if strings.TrimSpace(token) == "" {
		http.Error(w, "invalid action token", http.StatusBadRequest)
		return
	}
	actionPath := "/v1/" + kind + "/" + html.EscapeString(token)
	label := "Acknowledge"
	if kind == ActionKindResolve {
		label = "Resolve"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><body><form method="POST" action="%s"><button type="submit">%s</button></form></body></html>`, actionPath, label)
}

func handleActionPOST(w http.ResponseWriter, r *http.Request, sink ActionSink, kind string) {
	if sink == nil {
		http.Error(w, "temporary failure", http.StatusServiceUnavailable)
		return
	}
	token := r.PathValue("token")
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = strings.TrimSpace(r.URL.Query().Get("actor"))
	}
	err := sink.SubmitAction(r.Context(), UserAction{Kind: kind, Token: token, Actor: actor})
	if err == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
		return
	}
	if core.IsInvalidActionToken(err) {
		http.Error(w, "invalid action token", http.StatusNotFound)
		return
	}
	if core.IsCaseAlreadyClosed(err) {
		http.Error(w, "case already closed", http.StatusConflict)
		return
	}
	if core.IsInvalid(err) {
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	http.Error(w, "temporary failure", http.StatusServiceUnavailable)
}

func parseHTTPAckRuntimeConfig(raw json.RawMessage) (HTTPAckRuntimeConfig, error) {
	if len(raw) == 0 {
		return HTTPAckRuntimeConfig{Keys: []HTTPKeyEntry{}, AckSources: map[string]httpAckSourceConfig{}}, nil
	}
	var cfg HTTPAckRuntimeConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return HTTPAckRuntimeConfig{}, fmt.Errorf("http-ack runtime config: %w", err)
	}
	if cfg.Keys == nil {
		cfg.Keys = []HTTPKeyEntry{}
	}
	if cfg.AckSources == nil {
		cfg.AckSources = map[string]httpAckSourceConfig{}
	}
	if err := ensureKeyIDs(cfg.Keys); err != nil {
		return HTTPAckRuntimeConfig{}, err
	}
	for i, key := range cfg.Keys {
		if err := validateHashedKey(key); err != nil {
			return HTTPAckRuntimeConfig{}, fmt.Errorf("http-ack runtime config key %d: %w", i, err)
		}
	}
	for name, src := range cfg.AckSources {
		if strings.TrimSpace(name) == "" {
			return HTTPAckRuntimeConfig{}, fmt.Errorf("http-ack ack source name is required")
		}
		if strings.TrimSpace(src.BaseURL) == "" {
			return HTTPAckRuntimeConfig{}, fmt.Errorf("http-ack ack source %s needs base_url", name)
		}
		src.BaseURL = strings.TrimRight(strings.TrimSpace(src.BaseURL), "/")
		cfg.AckSources[name] = src
	}
	return cfg, nil
}

func seedHTTPAckRuntimeConfig(store storage.Storage, setup json.RawMessage) error {
	if store == nil {
		return fmt.Errorf("seed http-ack runtime config: store is required")
	}
	existing, err := store.GetInfluentAdapterConfig(httpAckAdapterName)
	if err != nil {
		return fmt.Errorf("seed http-ack runtime config: %w", err)
	}
	if existing != nil {
		return nil
	}
	cfg, err := httpAckRuntimeFromSetup(setup)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("seed http-ack runtime config: %w", err)
	}
	normalized, err := (&httpAckAdapter{}).ValidateConfig(raw)
	if err != nil {
		return err
	}
	return store.SaveInfluentAdapterConfig(storage.AdapterConfig{
		Name:        httpAckAdapterName,
		Settings:    string(normalized),
		BlobVersion: httpAckConfigVersion,
	})
}

func httpAckRuntimeFromSetup(setup json.RawMessage) (HTTPAckRuntimeConfig, error) {
	if len(setup) == 0 {
		return HTTPAckRuntimeConfig{Keys: []HTTPKeyEntry{}, AckSources: map[string]httpAckSourceConfig{}}, nil
	}
	var parsed httpAckSetupConfig
	if err := json.Unmarshal(setup, &parsed); err != nil {
		return HTTPAckRuntimeConfig{}, fmt.Errorf("http-ack setup: %w", err)
	}
	httpSetup := httpSetupConfig{Keys: parsed.Keys}
	keys, err := runtimeConfigFromSetup(mustJSON(httpSetup))
	if err != nil {
		return HTTPAckRuntimeConfig{}, err
	}
	out := HTTPAckRuntimeConfig{Keys: keys.Keys, AckSources: parsed.AckSources}
	if out.AckSources == nil {
		out.AckSources = map[string]httpAckSourceConfig{}
	}
	return out, nil
}

func mustJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

func loadHTTPAckRuntimeConfig(store storage.Storage) (HTTPAckRuntimeConfig, error) {
	if store == nil {
		return HTTPAckRuntimeConfig{}, fmt.Errorf("http-ack runtime config: store is required")
	}
	existing, err := store.GetInfluentAdapterConfig(httpAckAdapterName)
	if err != nil {
		return HTTPAckRuntimeConfig{}, err
	}
	if existing == nil {
		return parseHTTPAckRuntimeConfig(nil)
	}
	cfg, err := parseHTTPAckRuntimeConfig(json.RawMessage(existing.Settings))
	if err != nil {
		return HTTPAckRuntimeConfig{}, err
	}
	if err := persistHTTPRuntimeConfig(store, httpAckAdapterName, existing.Settings, cfg); err != nil {
		return HTTPAckRuntimeConfig{}, err
	}
	return cfg, nil
}

func publishHTTPAckSources(ctx context.Context, opts Options, runtime HTTPAckRuntimeConfig) error {
	sources := sourcesFromKeys(HTTPRuntimeConfig{Keys: runtime.Keys})
	if opts.SourcePublisher != nil {
		if err := opts.SourcePublisher.PublishSources(ctx, sources); err != nil {
			return err
		}
	} else if opts.Store != nil {
		if err := opts.Store.PublishSources(ctx, httpAckAdapterName, sources); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(runtime.AckSources))
	for name := range runtime.AckSources {
		names = append(names, name)
	}
	if opts.AckSourcePublisher != nil {
		return opts.AckSourcePublisher.PublishAckSources(ctx, names)
	}
	if opts.Store != nil {
		return opts.Store.PublishAckSources(ctx, httpAckAdapterName, names)
	}
	return nil
}
