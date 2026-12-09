package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"putra-trade/internal/api/putratrade"
	"putra-trade/internal/auth"
	"putra-trade/internal/glossary"
	"putra-trade/internal/instrument"
	"putra-trade/internal/model"
)

// newRouter builds the HTTP router with the shared middleware chain, the health
// endpoints and the versioned PutraTrade routes.
func newRouter(s *Server) http.Handler {
	r := chi.NewRouter()

	r.Use(Recovery())
	r.Use(Logging(s.logger))
	r.Use(CorrelationID())

	r.Get("/healthz", handleHealth)
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) { handleReadyz(w, r, s) })

	putratrade.RegisterXRoutes(r, putratrade.Deps{
		Auth:        auth.New(s.store, auth.NewJWTSigner(s.config.Auth.JWTSecret, s.config.Auth.AccessTTL)),
		Instruments: instrument.New(s.store),
		Glossary:    glossary.New(s.store),
		Models:      model.New(s.store, s.store, s.ml, model.WithLogger(s.logger)),
	})

	return r
}
