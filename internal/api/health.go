package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
)

// handleHealth responds with liveness status.
func handleHealth(w http.ResponseWriter, r *http.Request) {
	response.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleReadyz responds with readiness status, checking the database and the
// ML server (via a short-timeout ListModels call; the proto has no health RPC).
func handleReadyz(w http.ResponseWriter, r *http.Request, s *Server) {
	if err := s.store.Ping(r.Context()); err != nil {
		response.Error(w, fmt.Errorf("%w: %w", errs.Unavailable("database unavailable"), err))
		return
	}

	if s.ml != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if _, err := s.ml.ListModels(ctx); err != nil {
			response.Error(w, fmt.Errorf("%w: %w", errs.Unavailable("ml server unavailable"), err))
			return
		}
	}

	response.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
