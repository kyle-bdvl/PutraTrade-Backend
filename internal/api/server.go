package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"putra-trade/internal/agent/gateway"
	"putra-trade/internal/config"
	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient"
	"putra-trade/internal/store"
	"strings"
	"time"
)

// errServerOptions is returned when New is called without store, config or
// logger. It is logged once by main via the error returned from run.
var errServerOptions = errs.Internal("api server: options must not be nil")

type Options struct {
	Store  *store.Store
	Config *config.Config
	Logger *slog.Logger
}

type Server struct {
	store  *store.Store
	logger *slog.Logger
	config *config.Config
	ml     *mlclient.Client
	// gateway is the Phase 7 tool gateway, built in newRouter and consumed
	// by the Phase 8 agent manager built alongside it.
	gateway    *gateway.Gateway
	httpServer *http.Server
}

func New(opts Options) (*Server, error) {
	if opts.Store == nil || opts.Config == nil || opts.Logger == nil {
		return nil, errServerOptions
	}

	ml, err := mlclient.New(opts.Config.ML)
	if err != nil {
		return nil, fmt.Errorf("create ml client: %w", err)
	}

	s := &Server{
		store:  opts.Store,
		logger: opts.Logger,
		config: opts.Config,
		ml:     ml,
	}

	s.httpServer = newHTTPServer(opts.Config.Server.Address, newRouter(s))
	return s, nil
}

// Run Server func
func (s *Server) Run(ctx context.Context) error {
	defer func() {
		_ = s.ml.Close()
	}()

	stopped := make(chan error, 1)
	go func() { stopped <- s.httpServer.ListenAndServe() }()

	select {
	case err := <-stopped:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server failed to listen: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), s.config.Server.ShutdownTimeout)
		defer cancel()
		if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
			s.httpServer.Close()
			return fmt.Errorf("http server shutdown timed out: %w", err)
		}
		return nil
	}
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	if addr != "" && !strings.Contains(addr, ":") {
		addr = ":" + addr
	}

	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       35 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
}
