// Package putratrade contains the versioned REST API routes for PutraTrade.
// Route groups are mounted under /api/v1 by the shared router; health endpoints
// stay at the root.
package putratrade

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/api/response"
	"putra-trade/internal/auth"
	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// Deps carries the manager dependencies required by the versioned routes.
type Deps struct {
	Auth        authManager
	Instruments instrumentManager
	Glossary    glossaryManager
	Models      modelManager
	Predictions predictionManager
	AuditLogs   auditLogManager
	Decisions   decisionManager
	News        newsManager
	StockNews   stockNewsManager

	// CreatePredictionRateLimit, when non-nil, wraps POST /predictions only
	// (strict per-user limit, SKILL 8.2). StockNewsRateLimit, when non-nil,
	// wraps POST /agent/stock-news. Both are applied inside the JWT auth group
	// so the authenticated user is known to the limiter.
	CreatePredictionRateLimit func(http.Handler) http.Handler
	StockNewsRateLimit        func(http.Handler) http.Handler
}

// authManager is the unexported consumer-side interface for the auth manager.
type authManager interface {
	Register(ctx context.Context, in auth.RegisterInput) (auth.AuthResult, error)
	Login(ctx context.Context, in auth.LoginInput) (auth.AuthResult, error)
	Me(ctx context.Context, userID uuid.UUID) (store.User, error)
	ValidateToken(ctx context.Context, token string) (uuid.UUID, error)
}

// instrumentManager is the unexported consumer-side interface for the
// instrument manager.
type instrumentManager interface {
	ListInstruments(ctx context.Context, in store.ListInstrumentsFilter) ([]store.Instrument, error)
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
	BarsInRange(ctx context.Context, ticker string, from time.Time, to time.Time) ([]store.MarketBar, error)
	IngestBars(ctx context.Context, ticker string, from time.Time, to time.Time) (int, error)
}

// glossaryManager is the unexported consumer-side interface for the glossary
// manager.
type glossaryManager interface {
	ListTerms(ctx context.Context) ([]store.GlossaryTerm, error)
	GetTerm(ctx context.Context, key string) (store.GlossaryTerm, error)
}

// modelManager is the unexported consumer-side interface for the ML model
// registry manager.
type modelManager interface {
	ListModels(ctx context.Context) ([]store.MLModel, error)
	Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error)
	SyncFromMLServer(ctx context.Context) ([]store.MLModel, error)
	ActivateModel(ctx context.Context, id uuid.UUID) (store.MLModel, error)
	ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error)
}

// RegisterXRoutes mounts the Phase 1 versioned PutraTrade routes under /api/v1
// with the auth middleware protecting the authenticated resource group.
func RegisterXRoutes(r chi.Router, deps Deps) {
	api := chi.NewRouter()

	authHandler := newAuthHandler(deps.Auth)
	instrumentHandler := newInstrumentHandler(deps.Instruments)
	glossaryHandler := newGlossaryHandler(deps.Glossary)
	modelHandler := newModelHandler(deps.Models)

	api.Post("/auth/register", authHandler.Register)
	api.Post("/auth/login", authHandler.Login)

	api.Group(func(r chi.Router) {
		r.Use(AuthMiddleware(deps.Auth))

		r.Get("/auth/me", authHandler.Me)
		r.Get("/instruments", instrumentHandler.List)
		r.Get("/instruments/{ticker}", instrumentHandler.ByTicker)
		r.Get("/instruments/{ticker}/bars", instrumentHandler.BarsInRange)
		r.Get("/instruments/{ticker}/model", modelHandler.ActiveForTicker)
		r.Get("/models", modelHandler.List)
		r.Get("/models/{id}", modelHandler.Get)
		RegisterPredictionRoutes(r, deps.Predictions, deps.CreatePredictionRateLimit)
		RegisterActionLogRoutes(r, deps.AuditLogs)
		RegisterDecisionRoutes(r, deps.Decisions)
		RegisterNewsRoutes(r, deps.News)
		RegisterStockNewsRoutes(r, deps.StockNews, deps.StockNewsRateLimit)
		r.Get("/glossary", glossaryHandler.List)
		r.Get("/glossary/{key}", glossaryHandler.GetTerm)
	})

	api.Group(func(r chi.Router) {
		r.Use(AuthMiddleware(deps.Auth))
		r.Use(AdminOnly(deps.Auth))

		r.Post("/models/sync", modelHandler.Sync)
		r.Post("/models/{id}/activate", modelHandler.Activate)
		r.Post("/instruments/{ticker}/bars/ingest", instrumentHandler.IngestBars)
	})

	r.Mount("/api/v1", api)
}

// AuthMiddleware returns chi-compatible middleware that validates the JWT
// bearer token and stores the authenticated user ID in the request context.
func AuthMiddleware(m authManager) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := bearerToken(r)
			if token == "" {
				response.Error(w, errs.Unauthorized("missing bearer token"))
				return
			}
			userID, err := m.ValidateToken(r.Context(), token)
			if err != nil {
				response.Error(w, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), userID)))
		})
	}
}

// bearerToken extracts the token from the Authorization header. It accepts
// the header however it was pasted into a client: "Bearer <token>", a doubled
// "Bearer Bearer <token>" (pasting the full header value into Postman's Bearer
// Token field, which adds its own prefix), or the raw token with no scheme.
func bearerToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	for {
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			break
		}
		header = strings.TrimSpace(parts[1])
	}
	return header
}

// userContextKey is the context key type used for the authenticated user ID.
type userContextKey string

const userContextKeyValue userContextKey = "user_id"

// WithUser returns a context carrying the authenticated user ID.
func WithUser(ctx context.Context, userID uuid.UUID) context.Context {
	return context.WithValue(ctx, userContextKeyValue, userID)
}

// UserFrom returns the authenticated user ID stored in the context.
func UserFrom(ctx context.Context) uuid.UUID {
	if userID, ok := ctx.Value(userContextKeyValue).(uuid.UUID); ok {
		return userID
	}
	return uuid.Nil
}
