package gateway

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/auditlog"
	"putra-trade/internal/decision"
	"putra-trade/internal/errs"
	"putra-trade/internal/news"
	"putra-trade/internal/prediction"
	"putra-trade/internal/store"
)

// Consumer-side interfaces to the business managers (SKILL 7.1). Tools reach
// data only through these; implementations are the real managers.
type instrumentReader interface {
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
	BarsInRange(ctx context.Context, ticker string, from time.Time, to time.Time) ([]store.MarketBar, error)
}

type modelReader interface {
	ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error)
	Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error)
}

type predictionReader interface {
	Prediction(ctx context.Context, id uuid.UUID) (prediction.Detail, error)
	LatestForTicker(ctx context.Context, ticker string) (prediction.Detail, error)
	Predictions(ctx context.Context, in prediction.ListInput) ([]prediction.Detail, *string, error)
	Shap(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error)
}

type decisionReader interface {
	Decision(ctx context.Context, id uuid.UUID) (decision.Detail, error)
	ForPrediction(ctx context.Context, predictionID uuid.UUID) (decision.Detail, error)
}

type auditReader interface {
	List(ctx context.Context, in auditlog.ListInput) ([]store.ActionLog, *string, error)
}

type newsSearcher interface {
	Search(ctx context.Context, in news.SearchInput) ([]store.NewsArticle, error)
}

type glossaryReader interface {
	GetTerm(ctx context.Context, key string) (store.GlossaryTerm, error)
}

// Deps carries the manager collaborators for NewDefault. A nil dependency
// omits its tools from the registry.
type Deps struct {
	Instruments instrumentReader
	Models      modelReader
	Predictions predictionReader
	Decisions   decisionReader
	AuditLogs   auditReader
	News        newsSearcher
	Glossary    glossaryReader
	Recorder    toolCallRecorder
	Audit       auditWriter
}

// NewDefault wires all 11 v1 tools from the given manager dependencies, the
// tool-call recorder and the audit writer.
func NewDefault(deps Deps, cfg Config) (*Gateway, error) {
	tools := []Tool{}
	if deps.Instruments != nil {
		tools = append(tools, newGetInstrumentTool(deps.Instruments))
		tools = append(tools, newGetPriceHistoryTool(deps.Instruments))
	}
	if deps.Models != nil {
		tools = append(tools, newGetModelInfoTool(deps.Models))
	}
	if deps.Predictions != nil {
		tools = append(tools,
			newGetLatestPredictionTool(deps.Predictions),
			newGetPredictionTool(deps.Predictions),
			newGetPredictionShapTool(deps.Predictions),
			newListPredictionHistoryTool(deps.Predictions),
		)
	}
	if deps.Decisions != nil {
		tools = append(tools, newGetDecisionTool(deps.Decisions))
	}
	if deps.AuditLogs != nil {
		tools = append(tools, newListActionLogsTool(deps.AuditLogs))
	}
	if deps.News != nil {
		tools = append(tools, newGetNewsTool(deps.News))
	}
	if deps.Glossary != nil {
		tools = append(tools, newExplainTermTool(deps.Glossary, deps.Predictions))
	}
	return New(tools, deps.Recorder, deps.Audit, cfg)
}

// --- shared helpers ---

var tickerPattern = regexp.MustCompile(`^[0-9A-Z]{1,8}\.KL$`)
var termKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
var entityTypePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

const (
	maxWindowDays     = 90
	defaultWindowDays = 30
	maxLimit          = 20
	maxTopN           = 20
	defaultTopN       = 10
)

type baseTool struct {
	name        string
	description string
	schema      json.RawMessage
}

func (t baseTool) Name() string                 { return t.name }
func (t baseTool) Description() string          { return t.description }
func (t baseTool) InputSchema() json.RawMessage { return t.schema }

func schema(raw string) json.RawMessage { return json.RawMessage(raw) }

// decodeArgs decodes tool arguments rejecting unknown members, using
// encoding/json/v2 on Go 1.27 (verified to compile without experiment
// flags). Every failure is a safe validation error.
func decodeArgs(args json.RawMessage, v any) error {
	trimmed := strings.TrimSpace(string(args))
	if trimmed == "" {
		trimmed = "{}"
	}
	if err := jsonv2.Unmarshal([]byte(trimmed), v, jsonv2.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%w: %w", errs.Invalid("invalid tool arguments"), err)
	}
	return nil
}

func validateTicker(raw string) (string, error) {
	ticker := strings.ToUpper(strings.TrimSpace(raw))
	if ticker == "" {
		return "", errs.Invalid("ticker is required")
	}
	if !tickerPattern.MatchString(ticker) {
		return "", errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$")
	}
	return ticker, nil
}

func parseUUIDArg(raw, field string) (uuid.UUID, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return uuid.Nil, errs.Invalid(fmt.Sprintf("%s is required", field))
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, errs.Invalid(fmt.Sprintf("%s must be a valid UUID", field))
	}
	return id, nil
}

func parseDateArg(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return dateOnly(t), nil
	}
	return time.Time{}, errs.Invalid("date must be formatted as YYYY-MM-DD")
}

// resolveWindow applies defaults (to = today, from = to-30d; when only from is
// given, to = from+30d; when only to is given, from = to-30d) and enforces the
// 90-day bound.
func resolveWindow(fromRaw, toRaw string) (time.Time, time.Time, error) {
	var from, to time.Time
	var err error
	hasFrom := strings.TrimSpace(fromRaw) != ""
	hasTo := strings.TrimSpace(toRaw) != ""

	if hasFrom {
		from, err = parseDateArg(fromRaw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	if hasTo {
		to, err = parseDateArg(toRaw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	if !hasFrom && !hasTo {
		to = dateOnly(time.Now())
		from = to.AddDate(0, 0, -defaultWindowDays)
	} else if hasFrom && !hasTo {
		to = from.AddDate(0, 0, defaultWindowDays)
	} else if !hasFrom && hasTo {
		from = to.AddDate(0, 0, -defaultWindowDays)
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, errs.Invalid("to date must not be before from date")
	}
	if to.Sub(from) > maxWindowDays*24*time.Hour {
		return time.Time{}, time.Time{}, errs.Invalid("date window must not exceed 90 days")
	}
	return from, to, nil
}

func validateLimit(limit, def int) (int, error) {
	if limit < 0 {
		return 0, errs.Invalid("limit must not be negative")
	}
	if limit == 0 {
		return def, nil
	}
	if limit > maxLimit {
		return 0, errs.Invalid("limit must not exceed 20")
	}
	return limit, nil
}

func validateTopN(topN int) (int, error) {
	if topN < 0 {
		return 0, errs.Invalid("top_n must not be negative")
	}
	if topN == 0 {
		return defaultTopN, nil
	}
	if topN > maxTopN {
		return 0, errs.Invalid("top_n must not exceed 20")
	}
	return topN, nil
}

func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func strPtrValue(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func floatPtrValue(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func timePtr(t time.Time) *time.Time {
	v := t
	return &v
}

func makeEvidence(kind string, refs []EvidenceRef, asOf *time.Time, data any) Evidence {
	if refs == nil {
		refs = []EvidenceRef{}
	}
	return Evidence{Kind: kind, Refs: refs, AsOf: asOf, RetrievedAt: time.Now(), Data: data}
}

func okResult(ev Evidence) Result { return Result{Evidence: []Evidence{ev}} }

// sortedFeatures returns model features ordered by ordinal.
func sortedFeatures(features []store.ModelFeature) []store.ModelFeature {
	out := append([]store.ModelFeature(nil), features...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Ordinal < out[j].Ordinal })
	return out
}

func featureMaps(features []store.ModelFeature) []map[string]any {
	sorted := sortedFeatures(features)
	out := make([]map[string]any, 0, len(sorted))
	for _, f := range sorted {
		out = append(out, map[string]any{
			"feature_key":  f.FeatureKey,
			"display_name": f.DisplayName,
			"formula":      f.Formula,
			"category":     f.Category,
			"glossary_key": strPtrValue(f.GlossaryKey),
		})
	}
	return out
}

func featureByKey(features []store.ModelFeature) map[string]store.ModelFeature {
	out := make(map[string]store.ModelFeature, len(features))
	for _, f := range features {
		out[f.FeatureKey] = f
	}
	return out
}

// --- get_instrument ---

type getInstrumentTool struct {
	baseTool
	instruments instrumentReader
}

type tickerArgs struct {
	Ticker string `json:"ticker"`
}

func (t getInstrumentTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in tickerArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	ticker, err := validateTicker(in.Ticker)
	if err != nil {
		return Result{}, err
	}
	inst, err := t.instruments.InstrumentByTicker(ctx, ticker)
	if err != nil {
		return Result{}, err
	}
	data := map[string]any{
		"ticker":      inst.Ticker,
		"name":        inst.Name,
		"kind":        inst.Kind,
		"sector":      strPtrValue(inst.Sector),
		"exchange":    inst.Exchange,
		"profile":     strPtrValue(inst.Profile),
		"description": strPtrValue(inst.Description),
		"is_active":   inst.IsActive,
	}
	refs := []EvidenceRef{{Type: "instrument", ID: inst.ID.String()}}
	return okResult(makeEvidence(KindReference, refs, nil, data)), nil
}

func newGetInstrumentTool(r instrumentReader) getInstrumentTool {
	return getInstrumentTool{
		baseTool:    baseTool{name: "get_instrument", description: "Get reference information about a Bursa instrument by ticker.", schema: schema(`{"type":"object","properties":{"ticker":{"type":"string"}},"required":["ticker"],"additionalProperties":false}`)},
		instruments: r,
	}
}

// --- get_model_info ---

type getModelInfoTool struct {
	baseTool
	models modelReader
}

func (t getModelInfoTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in tickerArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	ticker, err := validateTicker(in.Ticker)
	if err != nil {
		return Result{}, err
	}
	model, features, err := t.models.ActiveModelForTicker(ctx, ticker)
	if err != nil {
		return Result{}, err
	}
	classes := model.Classes
	if classes == nil {
		classes = []string{}
	}
	data := map[string]any{
		"ticker":               ticker,
		"name":                 model.Name,
		"version":              model.Version,
		"horizon_days":         model.HorizonDays,
		"classes":              classes,
		"confidence_threshold": floatPtrValue(model.ConfidenceThreshold),
		"status":               model.Status,
		"features":             featureMaps(features),
	}
	refs := []EvidenceRef{
		{Type: "model", ID: model.ID.String()},
		{Type: "instrument", ID: model.InstrumentID.String()},
	}
	return okResult(makeEvidence(KindReference, refs, nil, data)), nil
}

// --- prediction payload builders ---

func shapContributions(rows []store.ShapValue, features []store.ModelFeature) []map[string]any {
	byKey := featureByKey(features)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		f := byKey[row.FeatureKey]
		display := f.DisplayName
		if display == "" {
			display = row.FeatureKey
		}
		out = append(out, map[string]any{
			"feature_key":   row.FeatureKey,
			"display_name":  display,
			"formula":       f.Formula,
			"shap_value":    row.ShapValue,
			"feature_value": floatPtrValue(row.FeatureValue),
			"rank":          row.Rank,
		})
	}
	return out
}

func predictionData(d prediction.Detail, withShap bool) map[string]any {
	p := d.Prediction
	probs := p.Probabilities
	if probs == nil {
		probs = map[string]float64{}
	}
	shapClass := p.PredictedClass
	if p.ShapClass != nil {
		shapClass = *p.ShapClass
	}
	data := map[string]any{
		"id":                           p.ID.String(),
		"ticker":                       d.Ticker,
		"as_of_date":                   p.AsOfDate.Format("2006-01-02"),
		"horizon_days":                 p.HorizonDays,
		"predicted_class":              p.PredictedClass,
		"raw_top_class":                strPtrValue(p.RawTopClass),
		"probabilities":                probs,
		"confidence_threshold_applied": floatPtrValue(p.ConfidenceThresholdApplied),
		"model": map[string]any{
			"name":    d.Model.Name,
			"version": d.Model.Version,
		},
	}
	if withShap {
		data["shap"] = map[string]any{
			"class":         shapClass,
			"base_value":    floatPtrValue(p.ShapBaseValue),
			"contributions": shapContributions(d.Shap, d.ModelFeatures),
		}
	}
	return data
}

func predictionRefs(d prediction.Detail) []EvidenceRef {
	refs := []EvidenceRef{{Type: "prediction", ID: d.Prediction.ID.String()}}
	if d.Model.ID != uuid.Nil {
		refs = append(refs, EvidenceRef{Type: "model", ID: d.Model.ID.String()})
	}
	return refs
}

// --- get_latest_prediction ---

type getLatestPredictionTool struct {
	baseTool
	predictions predictionReader
}

func (t getLatestPredictionTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in tickerArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	ticker, err := validateTicker(in.Ticker)
	if err != nil {
		return Result{}, err
	}
	detail, err := t.predictions.LatestForTicker(ctx, ticker)
	if err != nil {
		return Result{}, err
	}
	return okResult(makeEvidence(KindMLEvidence, predictionRefs(detail), timePtr(detail.Prediction.AsOfDate), predictionData(detail, true))), nil
}

// --- get_prediction ---

type predictionIDArgs struct {
	PredictionID string `json:"prediction_id"`
}

type getPredictionTool struct {
	baseTool
	predictions predictionReader
}

func (t getPredictionTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in predictionIDArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	id, err := parseUUIDArg(in.PredictionID, "prediction_id")
	if err != nil {
		return Result{}, err
	}
	detail, err := t.predictions.Prediction(ctx, id)
	if err != nil {
		return Result{}, err
	}
	return okResult(makeEvidence(KindMLEvidence, predictionRefs(detail), timePtr(detail.Prediction.AsOfDate), predictionData(detail, true))), nil
}

// --- get_prediction_shap ---

type shapArgs struct {
	PredictionID string `json:"prediction_id"`
	TopN         int    `json:"top_n"`
}

type getPredictionShapTool struct {
	baseTool
	predictions predictionReader
}

func (t getPredictionShapTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in shapArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	id, err := parseUUIDArg(in.PredictionID, "prediction_id")
	if err != nil {
		return Result{}, err
	}
	topN, err := validateTopN(in.TopN)
	if err != nil {
		return Result{}, err
	}
	detail, err := t.predictions.Prediction(ctx, id)
	if err != nil {
		return Result{}, err
	}
	rows, err := t.predictions.Shap(ctx, id, topN)
	if err != nil {
		return Result{}, err
	}
	p := detail.Prediction
	shapClass := p.PredictedClass
	if p.ShapClass != nil {
		shapClass = *p.ShapClass
	}
	data := map[string]any{
		"prediction_id": p.ID.String(),
		"shap_class":    shapClass,
		"base_value":    floatPtrValue(p.ShapBaseValue),
		"model":         map[string]any{"name": detail.Model.Name, "version": detail.Model.Version},
		"contributions": shapContributions(rows, detail.ModelFeatures),
	}
	return okResult(makeEvidence(KindMLEvidence, predictionRefs(detail), timePtr(p.AsOfDate), data)), nil
}

// --- list_prediction_history ---

type listPredictionHistoryArgs struct {
	Ticker string `json:"ticker"`
	From   string `json:"from"`
	To     string `json:"to"`
	Limit  int    `json:"limit"`
}

type listPredictionHistoryTool struct {
	baseTool
	predictions predictionReader
}

func (t listPredictionHistoryTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in listPredictionHistoryArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	ticker, err := validateTicker(in.Ticker)
	if err != nil {
		return Result{}, err
	}
	from, to, err := resolveWindow(in.From, in.To)
	if err != nil {
		return Result{}, err
	}
	limit, err := validateLimit(in.Limit, maxLimit)
	if err != nil {
		return Result{}, err
	}
	items, next, err := t.predictions.Predictions(ctx, prediction.ListInput{Ticker: ticker, From: &from, To: &to, Limit: limit})
	if err != nil {
		return Result{}, err
	}
	summaries := make([]map[string]any, 0, len(items))
	refs := []EvidenceRef{}
	seenModels := map[string]struct{}{}
	var asOf *time.Time
	for _, d := range items {
		p := d.Prediction
		probs := p.Probabilities
		if probs == nil {
			probs = map[string]float64{}
		}
		summaries = append(summaries, map[string]any{
			"id":              p.ID.String(),
			"as_of_date":      p.AsOfDate.Format("2006-01-02"),
			"predicted_class": p.PredictedClass,
			"probabilities":   probs,
			"horizon_days":    p.HorizonDays,
		})
		refs = append(refs, EvidenceRef{Type: "prediction", ID: p.ID.String()})
		if d.Model.ID != uuid.Nil {
			if _, dup := seenModels[d.Model.ID.String()]; !dup {
				seenModels[d.Model.ID.String()] = struct{}{}
				refs = append(refs, EvidenceRef{Type: "model", ID: d.Model.ID.String()})
			}
		}
		if asOf == nil {
			asOf = timePtr(p.AsOfDate)
		}
	}
	if asOf == nil {
		asOf = &to
	}
	data := map[string]any{
		"ticker":      ticker,
		"from":        from.Format("2006-01-02"),
		"to":          to.Format("2006-01-02"),
		"items":       summaries,
		"next_cursor": strPtrValue(next),
	}
	return okResult(makeEvidence(KindMLEvidence, refs, asOf, data)), nil
}

// --- get_decision ---

type getDecisionArgs struct {
	DecisionID   string `json:"decision_id"`
	PredictionID string `json:"prediction_id"`
}

type getDecisionTool struct {
	baseTool
	decisions decisionReader
}

func (t getDecisionTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in getDecisionArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	hasDecision := strings.TrimSpace(in.DecisionID) != ""
	hasPrediction := strings.TrimSpace(in.PredictionID) != ""
	if hasDecision == hasPrediction {
		return Result{}, errs.Invalid("exactly one of decision_id or prediction_id is required")
	}
	var detail decision.Detail
	var err error
	if hasDecision {
		id, perr := parseUUIDArg(in.DecisionID, "decision_id")
		if perr != nil {
			return Result{}, perr
		}
		detail, err = t.decisions.Decision(ctx, id)
	} else {
		id, perr := parseUUIDArg(in.PredictionID, "prediction_id")
		if perr != nil {
			return Result{}, perr
		}
		detail, err = t.decisions.ForPrediction(ctx, id)
	}
	if err != nil {
		return Result{}, err
	}
	d := detail.Decision
	evals := make([]map[string]any, 0, len(d.RulesEvaluated))
	for _, e := range d.RulesEvaluated {
		evals = append(evals, map[string]any{
			"rule":        e.Rule,
			"passed":      e.Passed,
			"reason_code": strPtrValue(e.ReasonCode),
			"detail":      e.Detail,
		})
	}
	reasonCodes := d.ReasonCodes
	if reasonCodes == nil {
		reasonCodes = []string{}
	}
	data := map[string]any{
		"id":              d.ID.String(),
		"prediction_id":   d.PredictionID.String(),
		"ticker":          detail.Ticker,
		"action":          d.Action,
		"status":          d.Status,
		"summary":         d.Summary,
		"reason_codes":    reasonCodes,
		"rules_version":   d.RulesVersion,
		"rules_evaluated": evals,
		"created_at":      d.CreatedAt,
	}
	refs := []EvidenceRef{
		{Type: "decision", ID: d.ID.String()},
		{Type: "prediction", ID: d.PredictionID.String()},
	}
	return okResult(makeEvidence(KindDecisionRecord, refs, timePtr(d.CreatedAt), data)), nil
}

// --- list_action_logs ---

type listActionLogsArgs struct {
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	From       string `json:"from"`
	To         string `json:"to"`
	Limit      int    `json:"limit"`
}

type listActionLogsTool struct {
	baseTool
	audit auditReader
}

func (t listActionLogsTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in listActionLogsArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	entityType := strings.TrimSpace(in.EntityType)
	if entityType == "" {
		return Result{}, errs.Invalid("entity_type is required")
	}
	if !entityTypePattern.MatchString(entityType) {
		return Result{}, errs.Invalid("entity_type must be lowercase words separated by underscores")
	}
	var entityID *uuid.UUID
	if strings.TrimSpace(in.EntityID) != "" {
		id, err := parseUUIDArg(in.EntityID, "entity_id")
		if err != nil {
			return Result{}, err
		}
		entityID = &id
	}
	from, to, err := resolveWindow(in.From, in.To)
	if err != nil {
		return Result{}, err
	}
	limit, err := validateLimit(in.Limit, maxLimit)
	if err != nil {
		return Result{}, err
	}
	rows, _, err := t.audit.List(ctx, auditlog.ListInput{EntityType: entityType, EntityID: entityID, From: &from, To: &to, Limit: limit})
	if err != nil {
		return Result{}, err
	}
	items := make([]map[string]any, 0, len(rows))
	refs := make([]EvidenceRef, 0, len(rows))
	var asOf *time.Time
	for _, row := range rows {
		inSnap := row.InputSnapshot
		if inSnap == nil {
			inSnap = map[string]any{}
		}
		outSnap := row.OutputSnapshot
		if outSnap == nil {
			outSnap = map[string]any{}
		}
		items = append(items, map[string]any{
			"id":              row.ID.String(),
			"occurred_at":     row.OccurredAt,
			"actor_type":      row.ActorType,
			"event_type":      row.EventType,
			"entity_type":     row.EntityType,
			"entity_id":       uuidPtrValue(row.EntityID),
			"summary":         row.Summary,
			"input_snapshot":  inSnap,
			"output_snapshot": outSnap,
		})
		refs = append(refs, EvidenceRef{Type: "action_log", ID: row.ID.String()})
		if asOf == nil {
			asOf = timePtr(row.OccurredAt)
		}
	}
	data := map[string]any{"entity_type": entityType, "items": items}
	return okResult(makeEvidence(KindActionLog, refs, asOf, data)), nil
}

func uuidPtrValue(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

// --- get_news (news_context only, never ml_evidence) ---

type getNewsArgs struct {
	Ticker string `json:"ticker"`
	From   string `json:"from"`
	To     string `json:"to"`
	Limit  int    `json:"limit"`
}

type getNewsTool struct {
	baseTool
	news newsSearcher
}

func (t getNewsTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in getNewsArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	ticker, err := validateTicker(in.Ticker)
	if err != nil {
		return Result{}, err
	}
	from, to, err := resolveWindow(in.From, in.To)
	if err != nil {
		return Result{}, err
	}
	limit, err := validateLimit(in.Limit, 10)
	if err != nil {
		return Result{}, err
	}
	articles, err := t.news.Search(ctx, news.SearchInput{Ticker: ticker, From: from, To: to, Limit: limit})
	if err != nil {
		return Result{}, err
	}
	items := make([]map[string]any, 0, len(articles))
	refs := make([]EvidenceRef, 0, len(articles))
	var asOf *time.Time
	for _, a := range articles {
		items = append(items, map[string]any{
			"title":        a.Title,
			"summary":      strPtrValue(a.Summary),
			"url":          a.URL,
			"source":       a.Source,
			"published_at": a.PublishedAt,
		})
		refs = append(refs, EvidenceRef{Type: "news_article", ID: a.ID.String()})
		if asOf == nil {
			asOf = timePtr(a.PublishedAt)
		}
	}
	data := map[string]any{"ticker": ticker, "articles": items}
	return okResult(makeEvidence(KindNewsContext, refs, asOf, data)), nil
}

// --- explain_term ---

type explainTermArgs struct {
	TermKey      string `json:"term_key"`
	FeatureKey   string `json:"feature_key"`
	PredictionID string `json:"prediction_id"`
}

type explainTermTool struct {
	baseTool
	glossary    glossaryReader
	predictions predictionReader
}

func glossaryTermMap(term store.GlossaryTerm) map[string]any {
	return map[string]any{
		"term_key":             term.Key,
		"title":                term.Title,
		"category":             term.Category,
		"beginner_description": term.BeginnerDescription,
		"how_to_read":          strPtrValue(term.HowToRead),
	}
}

func (t explainTermTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in explainTermArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	termKey := strings.TrimSpace(in.TermKey)
	featureKey := strings.TrimSpace(in.FeatureKey)
	predRaw := strings.TrimSpace(in.PredictionID)

	if termKey != "" && (featureKey != "" || predRaw != "") {
		return Result{}, errs.Invalid("term_key cannot be combined with feature_key/prediction_id")
	}
	if termKey != "" {
		if !termKeyPattern.MatchString(termKey) {
			return Result{}, errs.Invalid("term_key is invalid")
		}
		term, err := t.glossary.GetTerm(ctx, termKey)
		if err != nil {
			return Result{}, err
		}
		refs := []EvidenceRef{{Type: "glossary_term", ID: term.Key}}
		return okResult(makeEvidence(KindGlossary, refs, nil, glossaryTermMap(term))), nil
	}

	// Feature path: feature_key + prediction_id.
	if featureKey == "" || predRaw == "" {
		return Result{}, errs.Invalid("either term_key or feature_key with prediction_id is required")
	}
	if t.predictions == nil {
		return Result{}, errs.Unavailable("prediction reader unavailable")
	}
	id, err := parseUUIDArg(predRaw, "prediction_id")
	if err != nil {
		return Result{}, err
	}
	detail, err := t.predictions.Prediction(ctx, id)
	if err != nil {
		return Result{}, err
	}
	var feature *store.ModelFeature
	for i := range detail.ModelFeatures {
		if detail.ModelFeatures[i].FeatureKey == featureKey {
			feature = &detail.ModelFeatures[i]
			break
		}
	}
	if feature == nil {
		return Result{}, errs.NotFound("feature not found for prediction")
	}
	data := map[string]any{
		"feature_key":   feature.FeatureKey,
		"display_name":  feature.DisplayName,
		"formula":       feature.Formula,
		"category":      feature.Category,
		"glossary_key":  strPtrValue(feature.GlossaryKey),
		"prediction_id": detail.Prediction.ID.String(),
		"model":         map[string]any{"name": detail.Model.Name, "version": detail.Model.Version},
	}
	refs := []EvidenceRef{{Type: "prediction", ID: detail.Prediction.ID.String()}}
	if detail.Model.ID != uuid.Nil {
		refs = append(refs, EvidenceRef{Type: "model", ID: detail.Model.ID.String()})
	}
	if feature.GlossaryKey != nil && strings.TrimSpace(*feature.GlossaryKey) != "" && t.glossary != nil {
		term, terr := t.glossary.GetTerm(ctx, *feature.GlossaryKey)
		if terr == nil {
			data["term"] = glossaryTermMap(term)
			refs = append(refs, EvidenceRef{Type: "glossary_term", ID: term.Key})
		} else if classified, ok := errs.Classified(terr); !ok || classified.Kind != errs.KindNotFound {
			return Result{}, terr
		}
	}
	return okResult(makeEvidence(KindGlossary, refs, timePtr(detail.Prediction.AsOfDate), data)), nil
}

// --- get_price_history ---

type getPriceHistoryArgs struct {
	Ticker string `json:"ticker"`
	From   string `json:"from"`
	To     string `json:"to"`
}

type getPriceHistoryTool struct {
	baseTool
	instruments instrumentReader
}

func (t getPriceHistoryTool) Execute(ctx context.Context, _ CallContext, args json.RawMessage) (Result, error) {
	var in getPriceHistoryArgs
	if err := decodeArgs(args, &in); err != nil {
		return Result{}, err
	}
	ticker, err := validateTicker(in.Ticker)
	if err != nil {
		return Result{}, err
	}
	from, to, err := resolveWindow(in.From, in.To)
	if err != nil {
		return Result{}, err
	}
	inst, err := t.instruments.InstrumentByTicker(ctx, ticker)
	if err != nil {
		return Result{}, err
	}
	bars, err := t.instruments.BarsInRange(ctx, ticker, from, to)
	if err != nil {
		return Result{}, err
	}
	sort.SliceStable(bars, func(i, j int) bool { return bars[i].TradeDate.Before(bars[j].TradeDate) })

	data := map[string]any{
		"ticker":     inst.Ticker,
		"from":       from.Format("2006-01-02"),
		"to":         to.Format("2006-01-02"),
		"bars_count": len(bars),
		"first_date": nil,
		"last_date":  nil,
		"open_first": nil,
		"close_last": nil,
		"pct_change": nil,
		"high_max":   nil,
		"low_min":    nil,
	}
	var asOf *time.Time
	if len(bars) > 0 {
		first := bars[0]
		last := bars[len(bars)-1]
		highMax := math.Inf(-1)
		lowMin := math.Inf(1)
		for _, b := range bars {
			if b.High > highMax {
				highMax = b.High
			}
			if b.Low < lowMin {
				lowMin = b.Low
			}
		}
		var pct any
		if first.Open != 0 {
			pct = (last.Close - first.Open) / first.Open * 100
		}
		data["first_date"] = first.TradeDate.Format("2006-01-02")
		data["last_date"] = last.TradeDate.Format("2006-01-02")
		data["open_first"] = first.Open
		data["close_last"] = last.Close
		data["pct_change"] = pct
		data["high_max"] = highMax
		data["low_min"] = lowMin
		asOf = timePtr(last.TradeDate)
	}
	refs := []EvidenceRef{{Type: "instrument", ID: inst.ID.String()}}
	return okResult(makeEvidence(KindMarketData, refs, asOf, data)), nil
}

// --- tool constructors (names/descriptions/schemas) ---

func newGetModelInfoTool(r modelReader) getModelInfoTool {
	return getModelInfoTool{
		baseTool: baseTool{name: "get_model_info", description: "Get the active ML model for a ticker: name, version, horizon, classes, confidence threshold and feature formulas.", schema: schema(`{"type":"object","properties":{"ticker":{"type":"string"}},"required":["ticker"],"additionalProperties":false}`)},
		models:   r,
	}
}

func newGetLatestPredictionTool(r predictionReader) getLatestPredictionTool {
	return getLatestPredictionTool{
		baseTool:    baseTool{name: "get_latest_prediction", description: "Get the most recent ML prediction for a ticker, with probabilities and SHAP evidence.", schema: schema(`{"type":"object","properties":{"ticker":{"type":"string"}},"required":["ticker"],"additionalProperties":false}`)},
		predictions: r,
	}
}

func newGetPredictionTool(r predictionReader) getPredictionTool {
	return getPredictionTool{
		baseTool:    baseTool{name: "get_prediction", description: "Get one ML prediction by prediction_id, with probabilities and SHAP evidence.", schema: schema(`{"type":"object","properties":{"prediction_id":{"type":"string"}},"required":["prediction_id"],"additionalProperties":false}`)},
		predictions: r,
	}
}

func newGetPredictionShapTool(r predictionReader) getPredictionShapTool {
	return getPredictionShapTool{
		baseTool:    baseTool{name: "get_prediction_shap", description: "Get the top SHAP contributions for a prediction, with each feature's formula from the producing model.", schema: schema(`{"type":"object","properties":{"prediction_id":{"type":"string"},"top_n":{"type":"integer"}},"required":["prediction_id"],"additionalProperties":false}`)},
		predictions: r,
	}
}

func newListPredictionHistoryTool(r predictionReader) listPredictionHistoryTool {
	return listPredictionHistoryTool{
		baseTool:    baseTool{name: "list_prediction_history", description: "List summarized ML predictions for a ticker in a date window (max 90 days).", schema: schema(`{"type":"object","properties":{"ticker":{"type":"string"},"from":{"type":"string"},"to":{"type":"string"},"limit":{"type":"integer"}},"required":["ticker"],"additionalProperties":false}`)},
		predictions: r,
	}
}

func newGetDecisionTool(r decisionReader) getDecisionTool {
	return getDecisionTool{
		baseTool:  baseTool{name: "get_decision", description: "Get one decision by decision_id, or the latest decision for a prediction_id. Exactly one id is required.", schema: schema(`{"type":"object","properties":{"decision_id":{"type":"string"},"prediction_id":{"type":"string"}},"additionalProperties":false}`)},
		decisions: r,
	}
}

func newListActionLogsTool(r auditReader) listActionLogsTool {
	return listActionLogsTool{
		baseTool: baseTool{name: "list_action_logs", description: "List audit/action log entries for an entity_type (and optional entity_id) in a date window.", schema: schema(`{"type":"object","properties":{"entity_type":{"type":"string"},"entity_id":{"type":"string"},"from":{"type":"string"},"to":{"type":"string"},"limit":{"type":"integer"}},"required":["entity_type"],"additionalProperties":false}`)},
		audit:    r,
	}
}

func newGetNewsTool(r newsSearcher) getNewsTool {
	return getNewsTool{
		baseTool: baseTool{name: "get_news", description: "Get news context articles for a Bursa ticker (e.g. 1155.KL for Maybank, 0097.KL for ViTrox). News is context only and is not a model input.", schema: schema(`{"type":"object","properties":{"ticker":{"type":"string","description":"Bursa ticker ending in .KL (e.g. 1155.KL, 0097.KL)."},"from":{"type":"string","description":"Optional start date in YYYY-MM-DD format (defaults to 30 days before to)."},"to":{"type":"string","description":"Optional end date in YYYY-MM-DD format (defaults to today, or 30 days after from if only from is provided)."},"limit":{"type":"integer","description":"Optional maximum number of articles (1-20, default 10)."}},"required":["ticker"],"additionalProperties":false}`)},
		news:     r,
	}
}

func newExplainTermTool(g glossaryReader, p predictionReader) explainTermTool {
	return explainTermTool{
		baseTool:    baseTool{name: "explain_term", description: "Explain a glossary term_key, or a feature_key in the context of a prediction_id (returns that model's formula and glossary term).", schema: schema(`{"type":"object","properties":{"term_key":{"type":"string"},"feature_key":{"type":"string"},"prediction_id":{"type":"string"}},"additionalProperties":false}`)},
		glossary:    g,
		predictions: p,
	}
}

func newGetPriceHistoryTool(r instrumentReader) getPriceHistoryTool {
	return getPriceHistoryTool{
		baseTool:    baseTool{name: "get_price_history", description: "Get a summarized price history for a ticker: bar count, first/last dates, open/close, percent change, high max and low min over the window.", schema: schema(`{"type":"object","properties":{"ticker":{"type":"string"},"from":{"type":"string"},"to":{"type":"string"}},"required":["ticker"],"additionalProperties":false}`)},
		instruments: r,
	}
}
