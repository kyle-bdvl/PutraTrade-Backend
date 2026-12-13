package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"putra-trade/internal/agent"
	"putra-trade/internal/agent/gateway"
	"putra-trade/internal/api/putratrade"
	"putra-trade/internal/auditlog"
	"putra-trade/internal/auth"
	"putra-trade/internal/decision"
	"putra-trade/internal/features"
	"putra-trade/internal/glossary"
	"putra-trade/internal/instrument"
	"putra-trade/internal/llm"
	"putra-trade/internal/marketsrc"
	"putra-trade/internal/model"
	"putra-trade/internal/news"
	"putra-trade/internal/newsfeed"
	"putra-trade/internal/prediction"
)

// agentToolGateway is the gateway surface the agent manager consumes; it
// matches agent's unexported toolGateway interface structurally.
type agentToolGateway interface {
	Specs() []gateway.Spec
	Execute(ctx context.Context, call gateway.CallContext, name string, args json.RawMessage) (gateway.Result, error)
}

// newRouter builds the HTTP router with the shared middleware chain, the health
// endpoints and the versioned PutraTrade routes.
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

	// Phase 7 tool gateway: all 11 read-only tools wired from the manager
	// interfaces above, recorded through the store and audited through the
	// auditlog manager. Phase 8's agent manager consumes the gateway.
	gw, err := gateway.NewDefault(gateway.Deps{
		Instruments: instruments,
		Models:      models,
		Predictions: predictions,
		Decisions:   decisions,
		AuditLogs:   auditLogs,
		News:        newsMgr,
		Glossary:    glossaryMgr,
		Recorder:    s.store,
		Audit:       auditLogs,
	}, gateway.Config{Timeout: s.config.Agent.ToolTimeout, MaxBytes: s.config.Agent.ToolResultMaxBytes})
	if err != nil {
		s.logger.Error("failed to build tool gateway", "error", err)
	} else {
		s.gateway = gw
	}

	// Phase 8 agent: LLM provider switch + manager over the gateway. A nil
	// gateway degrades to no tools (explicit nil interface, not typed nil).
	var toolGW agentToolGateway
	if gw != nil {
		toolGW = gw
	}
	agentMgr := agent.New(s.store, llm.New(s.config.LLM), toolGW, auditLogs, predictions, decisions, newsMgr, instruments,
		agent.Config{
			MaxIterations:       s.config.LLM.MaxToolIterations,
			MaxUserMessageChars: s.config.Agent.MaxUserMessageChars,
		})

	// Phase 9 strict per-user rate limits (SKILL 8.2): POST /predictions and
	// all /agent/* routes, applied inside the JWT auth group.
	predictionLimiter := NewRateLimiter(
		s.config.RateLimit.PredictionPerMin,
		s.config.RateLimit.PredictionBurst,
	)
	agentLimiter := NewRateLimiter(
		s.config.RateLimit.AgentPerMin,
		s.config.RateLimit.AgentBurst,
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
		Agent:                     agentMgr,
		CreatePredictionRateLimit: predictionLimiter.Middleware,
		AgentRateLimit:            agentLimiter.Middleware,
	})

	return r
}
