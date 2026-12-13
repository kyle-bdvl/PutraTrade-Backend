// Package prediction owns ML predictions: it builds the engineered feature
// vector, calls the Python ML server, validates the response against the
// registered model contract and persists prediction + SHAP + audit atomically.
package prediction

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient"
	"putra-trade/internal/store"
)

// tickerPattern matches tradable Bursa tickers, e.g. '1155.KL'. The ^KLSE
// benchmark is never exposed through prediction routes.
var tickerPattern = regexp.MustCompile(`^[0-9A-Z]{1,8}\.KL$`)

var (
	errTickerRequired      = errs.Invalid("ticker is required")
	errInvalidTicker       = errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$")
	errInvalidRange        = errs.Invalid("to date must not be before from date")
	errInvalidCursor       = errs.Invalid("invalid cursor")
	errInvalidTopN         = errs.Invalid("top_n must not be negative")
	errInvalidAsOfFuture   = errs.Invalid("as_of_date must not be in the future")
	errImplausibleAsOfDate = errs.Invalid("as_of_date is not a plausible date")
	errNotFound            = errs.NotFound("prediction not found")
	errInvalidModelSchema  = errs.Internal("prediction: active model is missing its class or feature schema")
	errInvalidMLResponse   = errs.Internal("prediction: invalid ML server response")
)

// predictionStore is the consumer-side persistence interface used by the
// manager. It is implemented by *store.Store.
type predictionStore interface {
	CreatePrediction(ctx context.Context, in store.CreatePredictionInput) (store.Prediction, error)
	Prediction(ctx context.Context, id uuid.UUID) (store.Prediction, error)
	PredictionByModelAndDate(ctx context.Context, modelID uuid.UUID, asOf time.Time) (store.Prediction, error)
	Predictions(ctx context.Context, f store.ListPredictionsFilter) ([]store.Prediction, *string, error)
	LatestPredictionForInstrument(ctx context.Context, instrumentID uuid.UUID) (store.Prediction, error)
	ShapValues(ctx context.Context, predictionID uuid.UUID) ([]store.ShapValue, error)
	Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error)
	Instrument(ctx context.Context, id uuid.UUID) (store.Instrument, error)
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
	WriteActionLog(ctx context.Context, in store.ActionLogInput) error
}

// modelResolver resolves the active model for a ticker. It is implemented by
// *model.Manager.
type modelResolver interface {
	ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error)
}

// predictor calls the ML server. It is implemented by *mlclient.Client.
type predictor interface {
	Predict(ctx context.Context, req mlclient.PredictRequest) (mlclient.PredictResponse, error)
}

// featureBuilder computes the engineered feature vector. It is implemented by
// *features.Builder. The modelName selects per-model feature definitions
// (e.g. price_to_sma20), which the plan's Build-without-modelName cannot
// express, so it is part of the signature.
type featureBuilder interface {
	Build(ctx context.Context, modelName string, ticker string, asOf time.Time, featureNames []string) ([]mlclient.Feature, error)
}

// Config carries the optional prediction manager settings. A zero Config
// selects the documented defaults.
type Config struct {
	// Timeout bounds the ML server call. Zero keeps the mlclient's own
	// per-call timeout.
	Timeout time.Duration
}

// Manager creates and reads predictions.
type Manager struct {
	store    predictionStore
	models   modelResolver
	predict  predictor
	features featureBuilder
	timeout  time.Duration
}

// New returns a new prediction manager.
func New(s predictionStore, models modelResolver, predict predictor, features featureBuilder, cfg Config) *Manager {
	m := &Manager{
		store:    s,
		models:   models,
		predict:  predict,
		features: features,
	}
	if cfg.Timeout > 0 {
		m.timeout = cfg.Timeout
	}
	return m
}

// PredictInput is the validated input for creating a prediction.
type PredictInput struct {
	Ticker      string
	AsOfDate    time.Time
	RequestedBy *uuid.UUID
	Source      string
}

// ListInput narrows the prediction history query.
type ListInput struct {
	Ticker string
	From   *time.Time
	To     *time.Time
	Cursor *store.Cursor
	Limit  int
}

// Detail is a prediction enriched with its ticker, producing model (with
// ordered feature definitions) and, where loaded, its SHAP values.
type Detail struct {
	Prediction    store.Prediction
	Ticker        string
	Model         store.MLModel
	ModelFeatures []store.ModelFeature
	Shap          []store.ShapValue
}

// Predict validates and creates (or returns the stored) prediction for the
// ticker/as-of date. Validation failures of the ML response are never
// persisted.
func (m *Manager) Predict(ctx context.Context, in PredictInput) (Detail, error) {
	ticker, asOf, err := validatePredictInput(in)
	if err != nil {
		return Detail{}, err
	}

	model, modelFeatures, err := m.models.ActiveModelForTicker(ctx, ticker)
	if err != nil {
		return Detail{}, fmt.Errorf("find active model for %s: %w", ticker, err)
	}
	if len(model.Classes) == 0 || len(modelFeatures) == 0 {
		return Detail{}, fmt.Errorf("active model for %s is missing its class or feature schema: %w", ticker, errInvalidModelSchema)
	}

	// Idempotency: (model_id, as_of_date) is unique; return the stored row
	// without calling the feature builder or the ML server.
	existing, err := m.store.PredictionByModelAndDate(ctx, model.ID, asOf)
	if err == nil {
		return m.enrich(ctx, existing, model, modelFeatures, ticker, true)
	}
	if classified, ok := errs.Classified(err); !ok || classified.Kind != errs.KindNotFound {
		return Detail{}, fmt.Errorf("find prediction for model %s as of %s: %w", model.ID, asOf.Format("2006-01-02"), err)
	}

	orderedFeatures := orderedFeatureNames(modelFeatures)
	featureSet := make(map[string]struct{}, len(orderedFeatures))
	for _, name := range orderedFeatures {
		featureSet[name] = struct{}{}
	}

	built, err := m.features.Build(ctx, model.Name, ticker, asOf, orderedFeatures)
	if err != nil {
		return Detail{}, fmt.Errorf("build features for %s: %w", ticker, err)
	}
	featuresMap := make(map[string]float64, len(built))
	for _, f := range built {
		featuresMap[f.Name] = f.Value
	}

	predictCtx := ctx
	if m.timeout > 0 {
		var cancel context.CancelFunc
		predictCtx, cancel = context.WithTimeout(ctx, m.timeout)
		defer cancel()
	}

	resp, err := m.predict.Predict(predictCtx, mlclient.PredictRequest{
		Ticker:              ticker,
		Features:            built,
		PredictionTimestamp: asOf.Format(time.RFC3339),
	})
	if err != nil {
		return Detail{}, fmt.Errorf("predict for %s: %w", ticker, err)
	}

	if err := validateResponse(resp, ticker, model, featureSet); err != nil {
		m.writeFailedAudit(ctx, model, ticker, asOf, in.RequestedBy, err)
		return Detail{}, err
	}

	probabilities := make(map[string]float64, len(resp.Probabilities))
	rawTop := rawTopClass(resp.Probabilities)
	for _, p := range resp.Probabilities {
		probabilities[p.Label] = p.Probability
	}

	shapInputs, shapRows := rankShap(resp)

	source := in.Source
	if source != "api" && source != "scheduler" {
		source = "api"
	}

	actorType := "system"
	var actorID *uuid.UUID
	if in.RequestedBy != nil && *in.RequestedBy != uuid.Nil {
		actorType = "user"
		actorID = in.RequestedBy
	}

	shapClass := resp.Prediction
	shapBase := resp.Explanation.ShapBaseValue
	created, err := m.store.CreatePrediction(ctx, store.CreatePredictionInput{
		InstrumentID:               model.InstrumentID,
		ModelID:                    model.ID,
		AsOfDate:                   asOf,
		HorizonDays:                model.HorizonDays,
		PredictedClass:             resp.Prediction,
		RawTopClass:                &rawTop,
		Probabilities:              probabilities,
		ConfidenceThresholdApplied: model.ConfidenceThreshold,
		Features:                   featuresMap,
		MLMetadata: map[string]any{
			"prediction_policy": resp.Metadata.PredictionPolicy,
			"experimental":      resp.Metadata.Experimental,
			"shap_scale":        resp.Explanation.ShapScale,
		},
		ShapClass:     &shapClass,
		ShapBaseValue: &shapBase,
		Source:        source,
		RequestedBy:   actorID,
		ShapValues:    shapInputs,
		ActionLog: &store.ActionLogInput{
			ActorType:  actorType,
			ActorID:    actorID,
			EventType:  "prediction.created",
			EntityType: "prediction",
			Summary:    fmt.Sprintf("created prediction %s for %s as of %s", resp.Prediction, ticker, asOf.Format("2006-01-02")),
			InputSnapshot: map[string]any{
				"ticker":     ticker,
				"as_of_date": asOf.Format("2006-01-02"),
				"model":      model.Name,
				"version":    model.Version,
			},
			OutputSnapshot: map[string]any{
				"predicted_class": resp.Prediction,
				"raw_top_class":   rawTop,
				"probabilities":   probabilities,
				"horizon_days":    model.HorizonDays,
			},
		},
	})
	if err != nil {
		// Concurrent creation race: the (model_id, as_of_date) unique
		// constraint lost — fetch and return the stored prediction.
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindConflict {
			stored, ferr := m.store.PredictionByModelAndDate(ctx, model.ID, asOf)
			if ferr == nil {
				return m.enrich(ctx, stored, model, modelFeatures, ticker, true)
			}
		}
		return Detail{}, fmt.Errorf("create prediction for %s: %w", ticker, err)
	}

	for i := range shapRows {
		shapRows[i].PredictionID = created.ID
	}
	return Detail{
		Prediction:    created,
		Ticker:        ticker,
		Model:         model,
		ModelFeatures: modelFeatures,
		Shap:          shapRows,
	}, nil
}

// Prediction returns one prediction enriched with model and SHAP values.
func (m *Manager) Prediction(ctx context.Context, id uuid.UUID) (Detail, error) {
	p, err := m.store.Prediction(ctx, id)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return Detail{}, fmt.Errorf("get prediction %s: %w: %w", id, errNotFound, err)
		}
		return Detail{}, fmt.Errorf("get prediction %s: %w", id, err)
	}
	return m.enrich(ctx, p, store.MLModel{}, nil, "", true)
}

// Predictions returns a keyset-paginated prediction history.
func (m *Manager) Predictions(ctx context.Context, in ListInput) ([]Detail, *string, error) {
	ticker := normalizeTicker(in.Ticker)
	if ticker != "" && !tickerPattern.MatchString(ticker) {
		return nil, nil, errInvalidTicker
	}
	if in.From != nil && in.To != nil && in.To.Before(*in.From) {
		return nil, nil, errInvalidRange
	}
	if in.Cursor != nil && (in.Cursor.At.IsZero() || in.Cursor.ID == uuid.Nil) {
		return nil, nil, errInvalidCursor
	}

	rows, next, err := m.store.Predictions(ctx, store.ListPredictionsFilter{
		Ticker: ticker,
		From:   in.From,
		To:     in.To,
		Cursor: in.Cursor,
		Limit:  int32(in.Limit),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list predictions: %w", err)
	}

	out := make([]Detail, 0, len(rows))
	instCache := map[uuid.UUID]string{}
	modelCache := map[uuid.UUID]store.MLModel{}
	for _, p := range rows {
		d, err := m.enrichLight(ctx, p, instCache, modelCache)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, d)
	}
	return out, next, nil
}

// LatestForTicker returns the most recent prediction for the ticker.
func (m *Manager) LatestForTicker(ctx context.Context, ticker string) (Detail, error) {
	normalized, err := validateTicker(ticker)
	if err != nil {
		return Detail{}, err
	}
	instrument, err := m.store.InstrumentByTicker(ctx, normalized)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return Detail{}, fmt.Errorf("find instrument %s: %w: %w", normalized, errNotFound, err)
		}
		return Detail{}, fmt.Errorf("find instrument %s: %w", normalized, err)
	}
	p, err := m.store.LatestPredictionForInstrument(ctx, instrument.ID)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return Detail{}, fmt.Errorf("get latest prediction for %s: %w: %w", normalized, errNotFound, err)
		}
		return Detail{}, fmt.Errorf("get latest prediction for %s: %w", normalized, err)
	}
	return m.enrich(ctx, p, store.MLModel{}, nil, normalized, true)
}

// Shap returns the prediction's SHAP values ordered by rank, optionally
// limited to the top N by |value|.
func (m *Manager) Shap(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error) {
	if topN < 0 {
		return nil, errInvalidTopN
	}
	if _, err := m.store.Prediction(ctx, id); err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return nil, fmt.Errorf("get prediction %s: %w: %w", id, errNotFound, err)
		}
		return nil, fmt.Errorf("get prediction %s: %w", id, err)
	}
	rows, err := m.store.ShapValues(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get SHAP values for prediction %s: %w", id, err)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Rank != rows[j].Rank {
			return rows[i].Rank < rows[j].Rank
		}
		return math.Abs(rows[i].ShapValue) > math.Abs(rows[j].ShapValue)
	})
	if topN > 0 && topN < len(rows) {
		rows = rows[:topN]
	}
	if rows == nil {
		rows = []store.ShapValue{}
	}
	return rows, nil
}

// validatePredictInput normalizes the ticker and as-of date and enforces the
// prediction request contract (never the ^KLSE benchmark, never future).
func validatePredictInput(in PredictInput) (string, time.Time, error) {
	ticker, err := validateTicker(in.Ticker)
	if err != nil {
		return "", time.Time{}, err
	}

	asOf := in.AsOfDate
	if asOf.IsZero() {
		asOf = time.Now()
	}
	asOf = dateOnly(asOf)
	today := dateOnly(time.Now())
	if asOf.After(today) {
		return "", time.Time{}, errInvalidAsOfFuture
	}
	if asOf.Before(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return "", time.Time{}, errImplausibleAsOfDate
	}
	return ticker, asOf, nil
}

// validateTicker normalizes and validates a tradable ticker.
func validateTicker(ticker string) (string, error) {
	normalized := normalizeTicker(ticker)
	if normalized == "" {
		return "", errTickerRequired
	}
	if !tickerPattern.MatchString(normalized) {
		return "", errInvalidTicker
	}
	return normalized, nil
}

// normalizeTicker trims and uppercases the ticker.
func normalizeTicker(ticker string) string {
	return strings.ToUpper(strings.TrimSpace(ticker))
}

// dateOnly returns the UTC midnight of the given day.
func dateOnly(value time.Time) time.Time {
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// orderedFeatureNames returns model feature keys ordered by ordinal.
func orderedFeatureNames(features []store.ModelFeature) []string {
	sorted := make([]store.ModelFeature, len(features))
	copy(sorted, features)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Ordinal < sorted[j].Ordinal })
	out := make([]string, 0, len(sorted))
	for _, f := range sorted {
		out = append(out, f.FeatureKey)
	}
	return out
}

// validateResponse checks the ML response against the registered model
// contract. Any failure is an internal error: the response does not match
// the model identity (P5), class labels (P6) or feature schema it was
// requested under, and must never be persisted.
func validateResponse(resp mlclient.PredictResponse, ticker string, model store.MLModel, featureSet map[string]struct{}) error {
	fail := func(format string, args ...any) error {
		detail := fmt.Sprintf("ml server response failed validation: "+format, args...)
		return fmt.Errorf("%s: %w", detail, errInvalidMLResponse)
	}

	if resp.Ticker != "" && normalizeTicker(resp.Ticker) != ticker {
		return fail("ticker mismatch")
	}
	if resp.Model.Name != model.Name {
		return fail("model name mismatch")
	}
	if resp.Model.Version != model.Version {
		return fail("model version mismatch")
	}
	if resp.Model.PredictionHorizon != model.HorizonDays {
		return fail("model horizon mismatch")
	}

	classes := make(map[string]struct{}, len(model.Classes))
	for _, c := range model.Classes {
		classes[strings.TrimSpace(c)] = struct{}{}
	}

	if resp.Prediction == "" || resp.Prediction == "CLASS_LABEL_UNSPECIFIED" {
		return fail("unspecified predicted class")
	}
	if _, ok := classes[resp.Prediction]; !ok {
		return fail("predicted class %q is not a model class", resp.Prediction)
	}
	// predicted_label may be empty (older servers), but when present it must
	// equal the predicted class string.
	if resp.PredictedLabel != "" && resp.PredictedLabel != resp.Prediction {
		return fail("predicted_label does not match predicted class")
	}

	if len(resp.Probabilities) == 0 {
		return fail("no probabilities returned")
	}
	seen := make(map[string]struct{}, len(resp.Probabilities))
	sum := 0.0
	for _, p := range resp.Probabilities {
		if _, ok := classes[p.Label]; !ok {
			return fail("probability for unknown class %q", p.Label)
		}
		if _, dup := seen[p.Label]; dup {
			return fail("duplicate probability for class %q", p.Label)
		}
		seen[p.Label] = struct{}{}
		if math.IsNaN(p.Probability) || math.IsInf(p.Probability, 0) || p.Probability < 0 || p.Probability > 1 {
			return fail("probability for %q is out of range", p.Label)
		}
		sum += p.Probability
	}
	if math.Abs(sum-1) > 1e-3 {
		return fail("probabilities sum to %f, not 1", sum)
	}

	shapSeen := make(map[string]struct{}, len(resp.Explanation.PredictedClassShap))
	for _, c := range resp.Explanation.PredictedClassShap {
		if _, ok := featureSet[c.Feature]; !ok {
			return fail("SHAP feature %q is not in the model schema", c.Feature)
		}
		if _, dup := shapSeen[c.Feature]; dup {
			return fail("duplicate SHAP feature %q", c.Feature)
		}
		shapSeen[c.Feature] = struct{}{}
		if math.IsNaN(c.ShapValue) || math.IsInf(c.ShapValue, 0) || math.IsNaN(c.FeatureValue) || math.IsInf(c.FeatureValue, 0) {
			return fail("SHAP value for %q is not finite", c.Feature)
		}
	}
	// The proto carries only predicted-class SHAP (no separate shap_class),
	// so the SHAP class is by construction resp.Prediction, validated above
	// as a known model class.
	return nil
}

// rawTopClass returns the probability argmax (first maximum wins ties).
func rawTopClass(probabilities []mlclient.ClassProbability) string {
	best := ""
	bestValue := math.Inf(-1)
	for _, p := range probabilities {
		if p.Probability > bestValue {
			bestValue = p.Probability
			best = p.Label
		}
	}
	return best
}

// rankShap ranks contributions by |shap value| descending (feature name
// breaks ties deterministically) and builds both the store input rows and
// the domain rows of the created prediction.
func rankShap(resp mlclient.PredictResponse) ([]store.CreateShapValueInput, []store.ShapValue) {
	contributions := make([]mlclient.FeatureContribution, len(resp.Explanation.PredictedClassShap))
	copy(contributions, resp.Explanation.PredictedClassShap)
	sort.SliceStable(contributions, func(i, j int) bool {
		absI, absJ := math.Abs(contributions[i].ShapValue), math.Abs(contributions[j].ShapValue)
		if absI != absJ {
			return absI > absJ
		}
		return contributions[i].Feature < contributions[j].Feature
	})

	inputs := make([]store.CreateShapValueInput, 0, len(contributions))
	rows := make([]store.ShapValue, 0, len(contributions))
	for i, c := range contributions {
		value := c.FeatureValue
		inputs = append(inputs, store.CreateShapValueInput{
			ShapClass:    resp.Prediction,
			FeatureKey:   c.Feature,
			ShapValue:    c.ShapValue,
			FeatureValue: &value,
			Rank:         int16(i + 1),
		})
		rows = append(rows, store.ShapValue{
			ShapClass:    resp.Prediction,
			FeatureKey:   c.Feature,
			ShapValue:    c.ShapValue,
			FeatureValue: &value,
			Rank:         int16(i + 1),
		})
	}
	return inputs, rows
}

// writeFailedAudit records a prediction.failed audit event on a best-effort
// basis: the validation error itself is what the caller returns.
func (m *Manager) writeFailedAudit(ctx context.Context, model store.MLModel, ticker string, asOf time.Time, requestedBy *uuid.UUID, reason error) {
	actorType := "system"
	var actorID *uuid.UUID
	if requestedBy != nil && *requestedBy != uuid.Nil {
		actorType = "user"
		actorID = requestedBy
	}
	modelID := model.ID
	errorKind := errInvalidMLResponse.Code
	if classified, ok := errs.Classified(reason); ok {
		errorKind = classified.Code
	}
	_ = m.store.WriteActionLog(ctx, store.ActionLogInput{
		ActorType:  actorType,
		ActorID:    actorID,
		EventType:  "prediction.failed",
		EntityType: "ml_model",
		EntityID:   &modelID,
		Summary:    fmt.Sprintf("prediction validation failed for %s as of %s", ticker, asOf.Format("2006-01-02")),
		InputSnapshot: map[string]any{
			"ticker":     ticker,
			"as_of_date": asOf.Format("2006-01-02"),
			"model":      model.Name,
			"version":    model.Version,
		},
		OutputSnapshot: map[string]any{
			"error_kind": errorKind,
		},
	})
}

// enrich loads the producing model, its feature definitions, the ticker and
// (when withShap) the SHAP rows for a stored prediction. Non-empty hints
// (model/ticker already resolved by the caller) skip their loads.
func (m *Manager) enrich(ctx context.Context, p store.Prediction, model store.MLModel, features []store.ModelFeature, ticker string, withShap bool) (Detail, error) {
	d := Detail{Prediction: p, Ticker: ticker, Model: model, ModelFeatures: features}

	if d.Model.ID == uuid.Nil {
		loaded, loadedFeatures, err := m.store.Model(ctx, p.ModelID)
		if err != nil {
			return Detail{}, fmt.Errorf("get model %s for prediction %s: %w", p.ModelID, p.ID, err)
		}
		d.Model = loaded
		d.ModelFeatures = loadedFeatures
	}
	if d.Ticker == "" {
		instrument, err := m.store.Instrument(ctx, p.InstrumentID)
		if err != nil {
			return Detail{}, fmt.Errorf("get instrument %s for prediction %s: %w", p.InstrumentID, p.ID, err)
		}
		d.Ticker = instrument.Ticker
	}
	if withShap {
		rows, err := m.store.ShapValues(ctx, p.ID)
		if err != nil {
			return Detail{}, fmt.Errorf("get SHAP values for prediction %s: %w", p.ID, err)
		}
		if rows == nil {
			rows = []store.ShapValue{}
		}
		d.Shap = rows
	} else {
		d.Shap = []store.ShapValue{}
	}
	if d.ModelFeatures == nil {
		d.ModelFeatures = []store.ModelFeature{}
	}
	return d, nil
}

// enrichLight enriches a list row with ticker and model identity only (no
// SHAP load, no per-row feature definitions beyond the producing model).
func (m *Manager) enrichLight(ctx context.Context, p store.Prediction, instCache map[uuid.UUID]string, modelCache map[uuid.UUID]store.MLModel) (Detail, error) {
	ticker, ok := instCache[p.InstrumentID]
	if !ok {
		instrument, err := m.store.Instrument(ctx, p.InstrumentID)
		if err != nil {
			return Detail{}, fmt.Errorf("get instrument %s for prediction %s: %w", p.InstrumentID, p.ID, err)
		}
		ticker = instrument.Ticker
		instCache[p.InstrumentID] = ticker
	}
	model, ok := modelCache[p.ModelID]
	if !ok {
		loaded, _, err := m.store.Model(ctx, p.ModelID)
		if err != nil {
			return Detail{}, fmt.Errorf("get model %s for prediction %s: %w", p.ModelID, p.ID, err)
		}
		model = loaded
		modelCache[p.ModelID] = model
	}
	return Detail{
		Prediction:    p,
		Ticker:        ticker,
		Model:         model,
		ModelFeatures: []store.ModelFeature{},
		Shap:          []store.ShapValue{},
	}, nil
}
