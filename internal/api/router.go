package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"putra-trade/internal/api/putratrade"
	"putra-trade/internal/auditlog"
	"putra-trade/internal/auth"
	"putra-trade/internal/decision"
	"putra-trade/internal/features"
	"putra-trade/internal/glossary"
	"putra-trade/internal/instrument"
	"putra-trade/internal/marketsrc"
	"putra-trade/internal/model"
	"putra-trade/internal/news"
	"putra-trade/internal/newsfeed"
	"putra-trade/internal/prediction"
	"putra-trade/internal/stocknews"
	"putra-trade/pkg/inference"
)

// newRouter builds the HTTP router with the shared middleware chain, the health
// endpoints and the versioned PutraTrade routes. Each manager is wired
// independently: the stock-news agent (the only LLM flow) does not depend on
// predictions, instruments or any other API — the frontend calls those
// itself and builds its own prompt.
func newRouter(s *Server) http.Handler {
	r := chi.NewRouter()

	// CorrelationID outermost so Logging's request context carries the ID;
	// Logging still outside Recovery so recovered panics (written via
	// response.Error) are recorded and logged once by Logging.
	r.Use(CorrelationID())
	r.Use(Logging(s.logger))
	r.Use(Recovery())

	r.Get("/healthz", handleHealth)
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) { handleReadyz(w, r, s) })

	models := model.New(s.store, s.store, s.ml, model.Config{Logger: s.logger})
	instruments := instrument.New(s.store, instrument.Config{BarSource: marketsrc.New()})
	glossaryMgr := glossary.New(s.store)
	predictions := prediction.New(s.store, models, s.ml, features.New(s.store), prediction.Config{Timeout: s.config.ML.PredictTimeout})
	auditLogs := auditlog.New(s.store)
	decisions := decision.New(s.store, decision.Config{
		MaxAgeDays:           s.config.Decision.PredictionMaxAgeDays,
		DefaultMinConfidence: s.config.Decision.DefaultMinConfidence,
	})
	newsMgr := news.New(s.store, newsfeed.New(s.config.News), news.Config{})

	// The only LLM wiring: the Chat Completions client in pkg/inference
	// plus the stock-news manager, whose sole tool is get_stock_news.
	// A cache hit in the store skips the LLM entirely.
	inferenceClient := inference.NewClient(s.config.Inference.BaseURL, s.config.Inference.APIKey, nil)
	stockNewsMgr := stocknews.New(s.store, inferenceClient, stocknews.Config{
		Model:         s.config.Inference.Model,
		Timeout:       s.config.Inference.Timeout,
		MaxIterations: s.config.Inference.MaxToolIterations,
	})

	// Strict per-user rate limits (SKILL 8.2): POST /predictions and
	// POST /agent/stock-news, applied inside the JWT auth group.
	predictionLimiter := NewRateLimiter(
		s.config.RateLimit.PredictionPerMin,
		s.config.RateLimit.PredictionBurst,
	)
	stockNewsLimiter := NewRateLimiter(
		s.config.RateLimit.StockNewsPerMin,
		s.config.RateLimit.StockNewsBurst,
	)

	putratrade.RegisterXRoutes(r, putratrade.Deps{
		Auth:                      auth.New(s.store, auth.NewJWTSigner(s.config.Auth.JWTSecret, s.config.Auth.AccessTTL)),
		Instruments:               instruments,
		Glossary:                  glossaryMgr,
		Models:                    models,
		Predictions:               predictions,
		AuditLogs:                 auditLogs,
		Decisions:                 decisions,
		News:                      newsMgr,
		StockNews:                 stockNewsMgr,
		CreatePredictionRateLimit: predictionLimiter.Middleware,
		StockNewsRateLimit:        stockNewsLimiter.Middleware,
	})

	return r
}
