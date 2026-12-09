// Package decision owns the rule-engine evaluation of predictions into
// proposed decisions (P1, P4). A prediction never triggers action by itself;
// this manager applies the v1 rules and writes its own record. Decisions are
// created as "proposed" and are never executed in v1: the executor is a
// no-op by default and Evaluate never calls it.
package decision

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// tickerPattern matches tradable Bursa tickers, e.g. '1155.KL'.
var tickerPattern = regexp.MustCompile(`^[0-9A-Z]{1,8}\.KL$`)

// decisionStore is the consumer-side persistence interface used by the
// manager. It is implemented by *store.Store.
type decisionStore interface {
	CreateDecision(ctx context.Context, in store.CreateDecisionInput) (store.Decision, error)
	Decision(ctx context.Context, id uuid.UUID) (store.Decision, error)
	Decisions(ctx context.Context, f store.ListDecisionsFilter) ([]store.Decision, *string, error)
	DecisionsByPrediction(ctx context.Context, predictionID uuid.UUID) ([]store.Decision, error)
	Prediction(ctx context.Context, id uuid.UUID) (store.Prediction, error)
	Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error)
	Instrument(ctx context.Context, id uuid.UUID) (store.Instrument, error)
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
}

// executor executes a decision. The v1 default is a no-op and Evaluate never
// calls it: decisions stay "proposed" ([OPEN] #3 execution semantics).
type executor interface {
	Execute(ctx context.Context, d store.Decision) error
}

// noopExecutor is the default executor: it does nothing.
type noopExecutor struct{}

func (noopExecutor) Execute(context.Context, store.Decision) error { return nil }

// Option configures optional manager collaborators.
type Option func(*Manager)

// WithRules replaces the default v1 rule set. An empty slice is ignored.
func WithRules(rules []Rule) Option {
	return func(m *Manager) {
		if len(rules) > 0 {
			m.rules = rules
		}
	}
}

// WithMaxAgeDays sets the prediction freshness bound in calendar days.
func WithMaxAgeDays(days int) Option {
	return func(m *Manager) {
		if days > 0 {
			m.maxAgeDays = days
		}
	}
}

// WithDefaultMinConfidence sets the fallback confidence threshold used when
// the model has no threshold of its own.
func WithDefaultMinConfidence(v float64) Option {
	return func(m *Manager) {
		if v > 0 && v <= 1 {
			m.defaultMinConfidence = v
		}
	}
}

// WithExecutor sets the decision executor. It defaults to a no-op that
// Evaluate never calls in v1.
func WithExecutor(e executor) Option {
	return func(m *Manager) {
		if e != nil {
			m.executor = e
		}
	}
}

// WithNow overrides the evaluation clock (tests).
func WithNow(now func() time.Time) Option {
	return func(m *Manager) {
		if now != nil {
			m.now = now
		}
	}
}

// Manager evaluates predictions into proposed decisions.
type Manager struct {
	store                decisionStore
	rules                []Rule
	executor             executor
	maxAgeDays           int
	defaultMinConfidence float64
	now                  func() time.Time
}

// New returns a new decision manager with the default v1 rules, a no-op
// executor, a 3-day freshness bound and a 0.5 default confidence threshold.
func New(s decisionStore, opts ...Option) *Manager {
	m := &Manager{
		store:                s,
		rules:                DefaultRules(),
		executor:             noopExecutor{},
		maxAgeDays:           3,
		defaultMinConfidence: 0.5,
		now:                  time.Now,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// ListInput narrows the decision history query. Ticker is resolved to an
// instrument by the manager.
type ListInput struct {
	Ticker string
	From   *time.Time
	To     *time.Time
	Cursor *store.Cursor
	Limit  int
}

// Detail is a decision enriched with its instrument ticker.
type Detail struct {
	Decision store.Decision
	Ticker   string
}

// Evaluate loads the prediction and its model, runs all rules in fixed
// order, persists a proposed decision plus its audit event in one store
// transaction, and returns it. It never executes the decision.
func (m *Manager) Evaluate(ctx context.Context, predictionID uuid.UUID, actorID *uuid.UUID) (Detail, error) {
	if predictionID == uuid.Nil {
		return Detail{}, errs.Invalid("prediction id must be a valid UUID")
	}
	pred, err := m.store.Prediction(ctx, predictionID)
	if err != nil {
		return Detail{}, err
	}
	model, _, err := m.store.Model(ctx, pred.ModelID)
	if err != nil {
		return Detail{}, err
	}
	instrument, err := m.store.Instrument(ctx, pred.InstrumentID)
	if err != nil {
		return Detail{}, err
	}

	ruleCtx := RuleContext{
		Prediction:           pred,
		Model:                model,
		Now:                  m.now(),
		MaxAgeDays:           m.maxAgeDays,
		DefaultMinConfidence: m.defaultMinConfidence,
	}
	results := make([]RuleResult, 0, len(m.rules))
	for _, rule := range m.rules {
		results = append(results, rule.Eval(ruleCtx))
	}
	action := determineAction(pred.PredictedClass, results)

	evals := make([]store.RuleEvaluation, 0, len(results))
	reasonCodes := []string{}
	for _, r := range results {
		eval := store.RuleEvaluation{Rule: r.Rule, Passed: r.Passed, Detail: r.Detail}
		if r.ReasonCode != "" {
			code := r.ReasonCode
			eval.ReasonCode = &code
			reasonCodes = append(reasonCodes, code)
		}
		evals = append(evals, eval)
	}
	summary := summarize(instrument.Ticker, pred, action, results)

	createdBy := "system"
	actorType := "system"
	var auditActorID *uuid.UUID
	if actorID != nil && *actorID != uuid.Nil {
		createdBy = actorID.String()
		actorType = "user"
		auditActorID = actorID
	}

	created, err := m.store.CreateDecision(ctx, store.CreateDecisionInput{
		PredictionID:   pred.ID,
		InstrumentID:   pred.InstrumentID,
		Action:         action,
		Status:         "proposed",
		RulesVersion:   RulesVersion,
		RulesEvaluated: evals,
		ReasonCodes:    reasonCodes,
		Summary:        summary,
		CreatedBy:      createdBy,
		ActionLog: &store.ActionLogInput{
			ActorType:  actorType,
			ActorID:    auditActorID,
			EventType:  "decision.created",
			EntityType: "decision",
			Summary:    fmt.Sprintf("created %s decision for %s (prediction %s)", action, instrument.Ticker, pred.PredictedClass),
			InputSnapshot: map[string]any{
				"prediction_id":   pred.ID.String(),
				"ticker":          instrument.Ticker,
				"predicted_class": pred.PredictedClass,
				"model":           model.Name,
				"model_version":   model.Version,
			},
			OutputSnapshot: map[string]any{
				"action":          action,
				"status":          "proposed",
				"rules_version":   RulesVersion,
				"reason_codes":    reasonCodes,
				"rules_evaluated": evals,
			},
		},
	})
	if err != nil {
		return Detail{}, err
	}
	// The executor is deliberately NOT called: v1 decisions stay "proposed"
	// and execution is behind the executor interface ([OPEN] #3).
	return Detail{Decision: created, Ticker: instrument.Ticker}, nil
}

// Decision returns one decision enriched with its ticker.
func (m *Manager) Decision(ctx context.Context, id uuid.UUID) (Detail, error) {
	if id == uuid.Nil {
		return Detail{}, errs.Invalid("id must be a valid UUID")
	}
	d, err := m.store.Decision(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	instrument, err := m.store.Instrument(ctx, d.InstrumentID)
	if err != nil {
		return Detail{}, err
	}
	return Detail{Decision: d, Ticker: instrument.Ticker}, nil
}

// ForPrediction returns the most recent decision evaluated for a prediction,
// enriched with its ticker.
func (m *Manager) ForPrediction(ctx context.Context, predictionID uuid.UUID) (Detail, error) {
	if predictionID == uuid.Nil {
		return Detail{}, errs.Invalid("prediction id must be a valid UUID")
	}
	rows, err := m.store.DecisionsByPrediction(ctx, predictionID)
	if err != nil {
		return Detail{}, err
	}
	if len(rows) == 0 {
		return Detail{}, errs.NotFound("decision not found for prediction")
	}
	d := rows[0]
	instrument, err := m.store.Instrument(ctx, d.InstrumentID)
	if err != nil {
		return Detail{}, err
	}
	return Detail{Decision: d, Ticker: instrument.Ticker}, nil
}

// Decisions returns a keyset-paginated decision history, optionally filtered
// by ticker (resolved to an instrument) and creation window.
func (m *Manager) Decisions(ctx context.Context, in ListInput) ([]Detail, *string, error) {
	ticker := strings.ToUpper(strings.TrimSpace(in.Ticker))
	var instrumentID *uuid.UUID
	resolvedTicker := ""
	if ticker != "" {
		if !tickerPattern.MatchString(ticker) {
			return nil, nil, errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$")
		}
		instrument, err := m.store.InstrumentByTicker(ctx, ticker)
		if err != nil {
			return nil, nil, err
		}
		instrumentID = &instrument.ID
		resolvedTicker = instrument.Ticker
	}
	if in.From != nil && in.To != nil && in.To.Before(*in.From) {
		return nil, nil, errs.Invalid("to date must not be before from date")
	}
	if in.Cursor != nil && (in.Cursor.At.IsZero() || in.Cursor.ID == uuid.Nil) {
		return nil, nil, errs.Invalid("invalid cursor")
	}
	if in.Limit < 0 {
		return nil, nil, errs.Invalid("limit must not be negative")
	}
	limit := in.Limit
	if limit > 100 {
		limit = 100
	}

	rows, next, err := m.store.Decisions(ctx, store.ListDecisionsFilter{
		InstrumentID: instrumentID,
		From:         in.From,
		To:           in.To,
		Cursor:       in.Cursor,
		Limit:        int32(limit),
	})
	if err != nil {
		return nil, nil, err
	}

	out := make([]Detail, 0, len(rows))
	instCache := map[uuid.UUID]string{}
	if resolvedTicker != "" && instrumentID != nil {
		instCache[*instrumentID] = resolvedTicker
	}
	for _, d := range rows {
		tcker, ok := instCache[d.InstrumentID]
		if !ok {
			instrument, err := m.store.Instrument(ctx, d.InstrumentID)
			if err != nil {
				return nil, nil, err
			}
			tcker = instrument.Ticker
			instCache[d.InstrumentID] = tcker
		}
		out = append(out, Detail{Decision: d, Ticker: tcker})
	}
	return out, next, nil
}
