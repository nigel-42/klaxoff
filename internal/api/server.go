package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/reconcile"
	"github.com/nigel-42/klaxoff/internal/storage"
	"github.com/nigel-42/klaxoff/internal/supervise"
	"github.com/nigel-42/klaxoff/internal/version"
)

const shutdownTimeout = 5 * time.Second

// Server is the post-launch HTTP configuration and status API.
type Server struct {
	cfg        config.Config
	handler    *core.Handler
	store      storage.Storage
	supervisor *supervise.Supervisor
	configsvc  *configsvc.Service
	reconciler *reconcile.Reconciler
	logger     *slog.Logger
	token      string
	listen     string

	mu         sync.Mutex
	httpServer *http.Server
	listener   net.Listener
}

// Options are the dependencies for the config API server.
type Options struct {
	Config     config.Config
	Handler    *core.Handler
	Store      storage.Storage
	Supervisor *supervise.Supervisor
	ConfigSvc  *configsvc.Service
	Reconciler *reconcile.Reconciler
	Logger     *slog.Logger
}

// New returns an API server. It does not bind until Start.
func New(opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		cfg:        opts.Config,
		handler:    opts.Handler,
		store:      opts.Store,
		supervisor: opts.Supervisor,
		configsvc:  opts.ConfigSvc,
		reconciler: opts.Reconciler,
		logger:     logger,
		token:      opts.Config.APIToken,
		listen:     opts.Config.APIListen,
	}
}

// SetSupervisor attaches the legacy supervisor used by older tests.
func (s *Server) SetSupervisor(supervisor *supervise.Supervisor) {
	s.supervisor = supervisor
}

// Handler returns the authenticated HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerCoreRoutes(mux)
	s.registerKindRoutes(mux)
	return s.authorize(mux)
}

type healthResponse struct {
	Status    string        `json:"status"`
	LogPruner logPrunerJSON `json:"log_pruner"`
}

type logPrunerJSON struct {
	Running   bool   `json:"running"`
	Dead      bool   `json:"dead"`
	Failures  int    `json:"failures"`
	LastRun   string `json:"last_run"`
	LastError string `json:"last_error"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	status := "ok"
	var pruner core.LogPrunerStatus
	if s.handler != nil {
		pruner = s.handler.LogPrunerStatus()
	}
	if pruner.Dead {
		status = "degraded"
	}
	lastRun := ""
	if !pruner.LastRun.IsZero() {
		lastRun = pruner.LastRun.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, healthResponse{
		Status: status,
		LogPruner: logPrunerJSON{
			Running:   pruner.Running,
			Dead:      pruner.Dead,
			Failures:  pruner.Failures,
			LastRun:   lastRun,
			LastError: pruner.LastError,
		},
	})
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, version.Current())
}

// Bind listens on api_listen. An empty listen address disables the server.
func (s *Server) Bind() error {
	if s.listen == "" {
		return nil
	}
	ln, err := net.Listen("tcp", s.listen)
	if err != nil {
		return fmt.Errorf("api listen %s: %w", s.listen, err)
	}
	s.mu.Lock()
	s.listener = ln
	s.httpServer = &http.Server{Handler: s.Handler()}
	s.mu.Unlock()
	return nil
}

// Start binds api_listen if needed and serves until ctx is cancelled. An empty
// listen address disables the server.
func (s *Server) Start(ctx context.Context) error {
	if s.listen == "" {
		<-ctx.Done()
		return nil
	}
	s.mu.Lock()
	bound := s.listener != nil
	s.mu.Unlock()
	if !bound {
		if err := s.Bind(); err != nil {
			return err
		}
	}
	return s.Serve(ctx)
}

// Serve runs the bound API server until ctx is cancelled.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	ln := s.listener
	server := s.httpServer
	s.mu.Unlock()
	if s.listen == "" || ln == nil || server == nil {
		<-ctx.Done()
		return nil
	}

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
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		server.SetKeepAlivesEnabled(false)
		_ = server.Shutdown(shutdownCtx)
		_ = server.Close()
		<-errCh
		return nil
	case err := <-errCh:
		return err
	}
}

// Addr returns the bound listen address after Start has bound.
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return s.listen
	}
	return s.listener.Addr().String()
}
