package influent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	defaultHTTPListen = ":8080"
	maxNoticeBody     = 1 << 20
)

func init() {
	RegisterCompiled(httpAdapterName, func() Adapter { return &httpAdapter{} })
}

type httpLaunchConfig struct {
	Listen string `json:"listen"`
}

type httpNoticeJSON struct {
	ID               string          `json:"id"`
	Source           string          `json:"source"`
	Type             string          `json:"type"`
	Subject          string          `json:"subject"`
	Time             time.Time       `json:"time"`
	Topic            string          `json:"topic"`
	Severity         string          `json:"severity"`
	SeverityDecrease bool            `json:"severitydecrease"`
	Title            string          `json:"title"`
	Body             string          `json:"body"`
	Data             core.NoticeData `json:"data"`
}

// httpAdapter serves plain HTTP notices. TLS is left to a reverse proxy.
type httpAdapter struct {
	mu              sync.Mutex
	listen          string
	keys            HTTPRuntimeConfig
	listener        net.Listener
	server          *http.Server
	sink            Sink
	store           storage.Storage
	sourcePublisher SourcePublisher
}

func (a *httpAdapter) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) {
	cfg, err := parseHTTPRuntimeConfig(raw)
	if err != nil {
		return nil, err
	}
	normalized, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	return normalized, nil
}

func (a *httpAdapter) Name() string { return httpAdapterName }

func (a *httpAdapter) Prepare(ctx context.Context, opts Options) error {
	listen, err := resolveHTTPListen(opts)
	if err != nil {
		return err
	}
	if err := SeedHTTPRuntimeConfig(opts.Store, opts.Setup); err != nil {
		return err
	}
	keys, err := loadHTTPRuntimeConfig(opts.Store)
	if err != nil {
		return err
	}
	if err := publishHTTPSources(ctx, opts, keys); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listen, err)
	}

	a.mu.Lock()
	a.listen = listen
	a.keys = keys
	a.listener = ln
	a.sink = opts.Sink
	a.store = opts.Store
	a.sourcePublisher = opts.SourcePublisher
	a.mu.Unlock()
	return nil
}

func resolveHTTPListen(opts Options) (string, error) {
	listen := defaultHTTPListen
	if len(opts.Config) > 0 {
		var cfg httpLaunchConfig
		if err := json.Unmarshal(opts.Config, &cfg); err != nil {
			return "", fmt.Errorf("http config: %w", err)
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

func (a *httpAdapter) Start(ctx context.Context) error {
	a.mu.Lock()
	ln := a.listener
	sink := a.sink
	a.mu.Unlock()
	if ln == nil {
		return fmt.Errorf("http adapter is not prepared")
	}
	if sink == nil {
		return fmt.Errorf("http adapter sink is not prepared")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("POST /v1/notices", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		keys := a.keys
		a.mu.Unlock()
		a.handleNotices(w, r, sink, keys)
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

func (a *httpAdapter) Health(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener == nil || a.server == nil {
		return fmt.Errorf("http adapter is not serving")
	}
	return nil
}

// Addr returns the bound listen address after Prepare.
func (a *httpAdapter) Addr() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener == nil {
		return a.listen
	}
	return a.listener.Addr().String()
}

func (a *httpAdapter) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (a *httpAdapter) handleNotices(w http.ResponseWriter, r *http.Request, sink Sink, keys HTTPRuntimeConfig) {
	handleNoticePOST(w, r, sink, keys)
}

func handleNoticePOST(w http.ResponseWriter, r *http.Request, sink Sink, keys HTTPRuntimeConfig) {
	defer func() {
		if recover() != nil {
			http.Error(w, "temporary failure", http.StatusServiceUnavailable)
		}
	}()

	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxNoticeBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}

	notice, err := decodeNoticeJSON(body)
	if err != nil {
		if !keyMatchesAny(keys, token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}

	matched, allowed := matchAPIKey(keys, token, notice.Source)
	if !matched {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := notice.Validate(); err != nil {
		http.Error(w, "invalid notice", http.StatusBadRequest)
		return
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if err := sink.Submit(r.Context(), notice); err != nil {
		if core.IsInvalid(err) {
			http.Error(w, "invalid notice", http.StatusBadRequest)
			return
		}
		if core.IsTemporary(err) {
			http.Error(w, "temporary failure", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "temporary failure", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"status":"accepted"}`))
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}
	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if token == "" {
		return "", false
	}
	return token, true
}

func decodeNoticeJSON(body []byte) (core.Notice, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var raw httpNoticeJSON
	if err := dec.Decode(&raw); err != nil {
		return core.Notice{}, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return core.Notice{}, fmt.Errorf("invalid notice json")
	}
	data := raw.Data
	if data.Title == "" {
		data.Title = raw.Title
	}
	if data.Body == "" {
		data.Body = raw.Body
	}
	return core.Notice{
		ID:               raw.ID,
		Source:           raw.Source,
		Type:             raw.Type,
		Subject:          raw.Subject,
		Time:             raw.Time,
		Topic:            raw.Topic,
		Severity:         raw.Severity,
		SeverityDecrease: raw.SeverityDecrease,
		Data:             data,
	}, nil
}

func keyMatchesAny(keys HTTPRuntimeConfig, token string) bool {
	matched := false
	for _, entry := range keys.Keys {
		if apiKeyMatches(entry, token) {
			matched = true
		}
	}
	return matched
}

func publishHTTPSources(ctx context.Context, opts Options, keys HTTPRuntimeConfig) error {
	sources := sourcesFromKeys(keys)
	if opts.SourcePublisher != nil {
		return opts.SourcePublisher.PublishSources(ctx, sources)
	}
	if opts.Store != nil {
		return opts.Store.PublishSources(ctx, httpAdapterName, sources)
	}
	return nil
}

func sourcesFromKeys(keys HTTPRuntimeConfig) []string {
	seen := map[string]struct{}{}
	var sources []string
	for _, key := range keys.Keys {
		for _, source := range key.Sources {
			source = strings.TrimSpace(source)
			if source == "" {
				continue
			}
			if _, ok := seen[source]; ok {
				continue
			}
			seen[source] = struct{}{}
			sources = append(sources, source)
		}
	}
	return sources
}

func matchAPIKey(keys HTTPRuntimeConfig, token, source string) (bool, bool) {
	matched := false
	allowed := false
	for _, entry := range keys.Keys {
		if apiKeyMatches(entry, token) {
			matched = true
			if sourceAllowed(entry, source) {
				allowed = true
			}
		}
	}
	return matched, allowed
}
