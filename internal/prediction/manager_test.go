package prediction

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/features"
	"putra-trade/internal/mlclient"
	"putra-trade/internal/model"
	"putra-trade/internal/store"
)

var _ predictionStore = (*store.Store)(nil)
var _ predictor = (*mlclient.Client)(nil)
var _ featureBuilder = (*features.Builder)(nil)
var _ modelResolver = (*model.Manager)(nil)

func hasKind(err error, kind errs.Kind) bool {
	classified, ok := errs.Classified(err)
	return ok && classified.Kind == kind
}

// mockStore is a scripted predictionStore with fn fields.
type mockStore struct {
	createFn     func(ctx context.Context, in store.CreatePredictionInput) (store.Prediction, error)
	predictionFn func(ctx context.Context, id uuid.UUID) (store.Prediction, error)
	byDateFn     func(ctx context.Context, modelID uuid.UUID, asOf time.Time) (store.Prediction, error)
	listFn       func(ctx context.Context, f store.ListPredictionsFilter) ([]store.Prediction, *string, error)
	latestFn     func(ctx context.Context, instrumentID uuid.UUID) (store.Prediction, error)
	shapFn       func(ctx context.Context, predictionID uuid.UUID) ([]store.ShapValue, error)
	modelFn      func(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error)
	instrumentFn func(ctx context.Context, id uuid.UUID) (store.Instrument, error)
	byTickerFn   func(ctx context.Context, ticker string) (store.Instrument, error)
	auditFn      func(ctx context.Context, in store.ActionLogInput) error

	createdInputs []store.CreatePredictionInput
	auditInputs   []store.ActionLogInput
}

func (s *mockStore) CreatePrediction(ctx context.Context, in store.CreatePredictionInput) (store.Prediction, error) {
	s.createdInputs = append(s.createdInputs, in)
	if s.createFn != nil {
		return s.createFn(ctx, in)
	}
	return store.Prediction{
		ID:             uuid.New(),
		InstrumentID:   in.InstrumentID,
		ModelID:        in.ModelID,
		AsOfDate:       in.AsOfDate,
		HorizonDays:    in.HorizonDays,
		PredictedClass: in.PredictedClass,
		RawTopClass:    in.RawTopClass,
		Probabilities:  in.Probabilities,
		Features:       in.Features,
		ShapClass:      in.ShapClass,
		ShapBaseValue:  in.ShapBaseValue,
		Source:         in.Source,
		RequestedBy:    in.RequestedBy,
		CreatedAt:      time.Now(),
	}, nil
}

func (s *mockStore) Prediction(ctx context.Context, id uuid.UUID) (store.Prediction, error) {
	if s.predictionFn != nil {
		return s.predictionFn(ctx, id)
	}
	return store.Prediction{}, errs.NotFound("prediction not found")
}

func (s *mockStore) PredictionByModelAndDate(ctx context.Context, modelID uuid.UUID, asOf time.Time) (store.Prediction, error) {
	if s.byDateFn != nil {
		return s.byDateFn(ctx, modelID, asOf)
	}
	return store.Prediction{}, errs.NotFound("prediction not found")
}

func (s *mockStore) Predictions(ctx context.Context, f store.ListPredictionsFilter) ([]store.Prediction, *string, error) {
	if s.listFn != nil {
		return s.listFn(ctx, f)
	}
	return []store.Prediction{}, nil, nil
}

func (s *mockStore) LatestPredictionForInstrument(ctx context.Context, instrumentID uuid.UUID) (store.Prediction, error) {
	if s.latestFn != nil {
		return s.latestFn(ctx, instrumentID)
	}
	return store.Prediction{}, errs.NotFound("prediction not found")
}

func (s *mockStore) ShapValues(ctx context.Context, predictionID uuid.UUID) ([]store.ShapValue, error) {
	if s.shapFn != nil {
		return s.shapFn(ctx, predictionID)
	}
	return []store.ShapValue{}, nil
}

func (s *mockStore) Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	if s.modelFn != nil {
		return s.modelFn(ctx, id)
	}
	return testModel(), testFeatures(), nil
}

func (s *mockStore) Instrument(ctx context.Context, id uuid.UUID) (store.Instrument, error) {
	if s.instrumentFn != nil {
		return s.instrumentFn(ctx, id)
	}
	return store.Instrument{ID: id, Ticker: "1155.KL", Kind: "stock"}, nil
}

func (s *mockStore) InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error) {
	if s.byTickerFn != nil {
		return s.byTickerFn(ctx, ticker)
	}
	return store.Instrument{ID: uuid.New(), Ticker: ticker, Kind: "stock"}, nil
}

func (s *mockStore) WriteActionLog(ctx context.Context, in store.ActionLogInput) error {
	s.auditInputs = append(s.auditInputs, in)
	if s.auditFn != nil {
		return s.auditFn(ctx, in)
	}
	return nil
}

// mockPredictor is a scripted ML predictor.
type mockPredictor struct {
	fn    func(ctx context.Context, req mlclient.PredictRequest) (mlclient.PredictResponse, error)
	calls int
	last  mlclient.PredictRequest
}

func (p *mockPredictor) Predict(ctx context.Context, req mlclient.PredictRequest) (mlclient.PredictResponse, error) {
	p.calls++
	p.last = req
	if p.fn != nil {
		return p.fn(ctx, req)
	}
	return validResponse(), nil
}

// mockFeatureBuilder is a scripted feature builder.
type mockFeatureBuilder struct {
	fn    func(ctx context.Context, modelName string, ticker string, asOf time.Time, featureNames []string) ([]mlclient.Feature, error)
	calls int
}

func (b *mockFeatureBuilder) Build(ctx context.Context, modelName string, ticker string, asOf time.Time, featureNames []string) ([]mlclient.Feature, error) {
	b.calls++
	if b.fn != nil {
		return b.fn(ctx, modelName, ticker, asOf, featureNames)
	}
	out := make([]mlclient.Feature, 0, len(featureNames))
	for _, name := range featureNames {
		out = append(out, mlclient.Feature{Name: name, Value: 1.5})
	}
	return out, nil
}

// mockModelResolver is a scripted active-model resolver.
type mockModelResolver struct {
	fn func(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error)
}

func (r mockModelResolver) ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error) {
	if r.fn != nil {
		return r.fn(ctx, ticker)
	}
	return testModel(), testFeatures(), nil
}

func testModel() store.MLModel {
	threshold := 0.5
	return store.MLModel{
		ID:                  uuid.New(),
		Name:                "maybank_xgb",
		Version:             "1.0.0",
		InstrumentID:        uuid.New(),
		HorizonDays:         5,
		Classes:             []string{"UP", "DOWN", "STILL"},
		ConfidenceThreshold: &threshold,
		Status:              "active",
	}
}

func testFeatures() []store.ModelFeature {
	return []store.ModelFeature{
		{FeatureKey: "rsi_14", Ordinal: 2, DisplayName: "RSI (14)"},
		{FeatureKey: "price_to_sma20", Ordinal: 1, DisplayName: "Price vs SMA20"},
	}
}

func validResponse() mlclient.PredictResponse {
	return mlclient.PredictResponse{
		Ticker:         "1155.KL",
		Prediction:     "UP",
		PredictedLabel: "UP",
		Probabilities: []mlclient.ClassProbability{
			{Label: "UP", Probability: 0.65},
			{Label: "DOWN", Probability: 0.20},
			{Label: "STILL", Probability: 0.15},
		},
		Model: mlclient.ModelReference{
			Name:              "maybank_xgb",
			Version:           "1.0.0",
			PredictionHorizon: 5,
		},
		Explanation: mlclient.PredictionExplanation{
			PredictedClassShap: []mlclient.FeatureContribution{
				{Feature: "rsi_14", FeatureValue: 61.2, ShapValue: -0.30},
				{Feature: "price_to_sma20", FeatureValue: 0.02, ShapValue: 0.50},
			},
			ShapScale:     "margin",
			ShapBaseValue: 0.33,
		},
		Metadata: mlclient.PredictionMetadata{
			Experimental:     true,
			PredictionPolicy: "argmax",
		},
	}
}

func newTestManager(s *mockStore, p *mockPredictor, b *mockFeatureBuilder) *Manager {
	return New(s, mockModelResolver{}, p, b, Config{})
}

func TestPredictHappyPathRanksShapAndRawTop(t *testing.T) {
	s := &mockStore{}
	p := &mockPredictor{}
	b := &mockFeatureBuilder{}
	m := newTestManager(s, p, b)
	asOf := time.Date(2026, 11, 20, 15, 30, 0, 0, time.Local)

	detail, err := m.Predict(context.Background(), PredictInput{Ticker: "1155.kl", AsOfDate: asOf})
	if err != nil {
		t.Fatalf("Predict() error = %v", err)
	}
	if detail.Prediction.PredictedClass != "UP" {
		t.Errorf("predicted_class = %q, want UP", detail.Prediction.PredictedClass)
	}
	if detail.Prediction.RawTopClass == nil || *detail.Prediction.RawTopClass != "UP" {
		t.Errorf("raw_top_class = %v, want UP", detail.Prediction.RawTopClass)
	}
	if len(detail.Shap) != 2 || detail.Shap[0].FeatureKey != "price_to_sma20" || detail.Shap[0].Rank != 1 || detail.Shap[1].FeatureKey != "rsi_14" || detail.Shap[1].Rank != 2 {
		t.Errorf("shap ranking = %+v", detail.Shap)
	}
	if len(s.createdInputs) != 1 {
		t.Fatalf("created inputs = %d, want 1", len(s.createdInputs))
	}
	in := s.createdInputs[0]
	if in.ActionLog == nil || in.ActionLog.EventType != "prediction.created" {
		t.Errorf("audit log = %+v, want prediction.created in tx", in.ActionLog)
	}
	if in.MLMetadata["prediction_policy"] != "argmax" || in.MLMetadata["experimental"] != true || in.MLMetadata["shap_scale"] != "margin" {
		t.Errorf("ml_metadata = %+v", in.MLMetadata)
	}
	if in.ConfidenceThresholdApplied == nil || *in.ConfidenceThresholdApplied != 0.5 {
		t.Errorf("confidence threshold = %v, want 0.5 from model", in.ConfidenceThresholdApplied)
	}
	// Explicit timestamp and ordered features sent to the ML server.
	if p.last.PredictionTimestamp != "2026-11-20T00:00:00Z" {
		t.Errorf("prediction_timestamp = %q, want as-of ISO8601", p.last.PredictionTimestamp)
	}
	if len(p.last.Features) != 2 || p.last.Features[0].Name != "price_to_sma20" || p.last.Features[1].Name != "rsi_14" {
		t.Errorf("features sent = %+v, want model ordinal order", p.last.Features)
	}
	if len(s.auditInputs) != 0 {
		t.Errorf("no standalone audit expected on success, got %d", len(s.auditInputs))
	}
}

func TestPredictRejectsInvalidResponses(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*mlclient.PredictResponse)
	}{
		{"unknown class", func(r *mlclient.PredictResponse) { r.Prediction = "SIDEWAYS"; r.PredictedLabel = "SIDEWAYS" }},
		{"unspecified class", func(r *mlclient.PredictResponse) { r.Prediction = "CLASS_LABEL_UNSPECIFIED"; r.PredictedLabel = "" }},
		{"label mismatch", func(r *mlclient.PredictResponse) { r.PredictedLabel = "DOWN" }},
		{"probabilities do not sum to 1", func(r *mlclient.PredictResponse) {
			r.Probabilities = []mlclient.ClassProbability{{Label: "UP", Probability: 0.5}}
		}},
		{"duplicate probability label", func(r *mlclient.PredictResponse) {
			r.Probabilities = []mlclient.ClassProbability{
				{Label: "UP", Probability: 0.5},
				{Label: "UP", Probability: 0.3},
				{Label: "DOWN", Probability: 0.2},
			}
		}},
		{"unknown probability class", func(r *mlclient.PredictResponse) {
			r.Probabilities = []mlclient.ClassProbability{
				{Label: "UP", Probability: 0.6},
				{Label: "LEFT", Probability: 0.4},
			}
		}},
		{"version mismatch", func(r *mlclient.PredictResponse) { r.Model.Version = "9.9.9" }},
		{"name mismatch", func(r *mlclient.PredictResponse) { r.Model.Name = "other_xgb" }},
		{"horizon mismatch", func(r *mlclient.PredictResponse) { r.Model.PredictionHorizon = 1 }},
		{"shap outside schema", func(r *mlclient.PredictResponse) {
			r.Explanation.PredictedClassShap = append(r.Explanation.PredictedClassShap,
				mlclient.FeatureContribution{Feature: "macd_diff", ShapValue: 0.1})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &mockStore{}
			resp := validResponse()
			tt.mutate(&resp)
			p := &mockPredictor{fn: func(context.Context, mlclient.PredictRequest) (mlclient.PredictResponse, error) {
				return resp, nil
			}}
			m := newTestManager(s, p, &mockFeatureBuilder{})

			_, err := m.Predict(context.Background(), PredictInput{Ticker: "1155.KL", AsOfDate: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)})
			if !hasKind(err, errs.KindInternal) {
				t.Fatalf("error = %v, want internal", err)
			}
			if len(s.createdInputs) != 0 {
				t.Errorf("invalid ML response must never be persisted")
			}
			if len(s.auditInputs) != 1 || s.auditInputs[0].EventType != "prediction.failed" {
				t.Errorf("prediction.failed audit = %+v, want one attempt", s.auditInputs)
			}
		})
	}
}

func TestPredictIdempotentSkipsMLCall(t *testing.T) {
	model := testModel()
	existing := store.Prediction{
		ID:             uuid.New(),
		ModelID:        model.ID,
		InstrumentID:   model.InstrumentID,
		PredictedClass: "DOWN",
		AsOfDate:       time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
	}
	s := &mockStore{
		byDateFn: func(context.Context, uuid.UUID, time.Time) (store.Prediction, error) {
			return existing, nil
		},
	}
	p := &mockPredictor{}
	b := &mockFeatureBuilder{}
	m := New(s, mockModelResolver{fn: func(context.Context, string) (store.MLModel, []store.ModelFeature, error) {
		return model, testFeatures(), nil
	}}, p, b, Config{})

	detail, err := m.Predict(context.Background(), PredictInput{Ticker: "1155.KL", AsOfDate: existing.AsOfDate})
	if err != nil {
		t.Fatalf("Predict() error = %v", err)
	}
	if detail.Prediction.ID != existing.ID {
		t.Errorf("idempotent return = %v, want stored %v", detail.Prediction.ID, existing.ID)
	}
	if p.calls != 0 || b.calls != 0 {
		t.Errorf("idempotent return must skip builder and ML call: builder=%d predictor=%d", b.calls, p.calls)
	}
	if len(s.createdInputs) != 0 {
		t.Error("idempotent return must not create a row")
	}
}

func TestPredictValidatesInput(t *testing.T) {
	m := newTestManager(&mockStore{}, &mockPredictor{}, &mockFeatureBuilder{})
	ctx := context.Background()

	if _, err := m.Predict(ctx, PredictInput{Ticker: "^KLSE"}); !hasKind(err, errs.KindInvalid) {
		t.Errorf("benchmark ticker error = %v, want invalid", err)
	}
	if _, err := m.Predict(ctx, PredictInput{Ticker: "1155.KL", AsOfDate: time.Now().AddDate(0, 0, 1)}); !hasKind(err, errs.KindInvalid) {
		t.Errorf("future as-of error = %v, want invalid", err)
	}
	if _, err := m.Predict(ctx, PredictInput{Ticker: "1155"}); !hasKind(err, errs.KindInvalid) {
		t.Errorf("malformed ticker error = %v, want invalid", err)
	}
}

func TestPredictPropagatesUnavailableWithoutPersisting(t *testing.T) {
	s := &mockStore{}
	p := &mockPredictor{fn: func(context.Context, mlclient.PredictRequest) (mlclient.PredictResponse, error) {
		return mlclient.PredictResponse{}, errs.Unavailable("ml server is unavailable")
	}}
	m := newTestManager(s, p, &mockFeatureBuilder{})

	_, err := m.Predict(context.Background(), PredictInput{Ticker: "1155.KL", AsOfDate: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)})
	if !hasKind(err, errs.KindUnavailable) {
		t.Fatalf("error = %v, want unavailable", err)
	}
	if len(s.createdInputs) != 0 {
		t.Error("unavailable ML call must not persist")
	}
}

func TestPredictConflictFetchesStored(t *testing.T) {
	model := testModel()
	asOf := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	stored := store.Prediction{ID: uuid.New(), ModelID: model.ID, InstrumentID: model.InstrumentID, PredictedClass: "UP", AsOfDate: asOf}
	byDateCalls := 0
	s := &mockStore{
		createFn: func(context.Context, store.CreatePredictionInput) (store.Prediction, error) {
			return store.Prediction{}, errs.Conflict("duplicate")
		},
		byDateFn: func(context.Context, uuid.UUID, time.Time) (store.Prediction, error) {
			byDateCalls++
			if byDateCalls == 1 {
				return store.Prediction{}, errs.NotFound("not yet")
			}
			return stored, nil
		},
	}
	m := New(s, mockModelResolver{fn: func(context.Context, string) (store.MLModel, []store.ModelFeature, error) {
		return model, testFeatures(), nil
	}}, &mockPredictor{}, &mockFeatureBuilder{}, Config{})

	detail, err := m.Predict(context.Background(), PredictInput{Ticker: "1155.KL", AsOfDate: asOf})
	if err != nil {
		t.Fatalf("Predict() error = %v", err)
	}
	if detail.Prediction.ID != stored.ID {
		t.Errorf("fetch-on-conflict id = %v, want %v", detail.Prediction.ID, stored.ID)
	}
}

func TestShapTopNAndPredictionNotFound(t *testing.T) {
	predID := uuid.New()
	s := &mockStore{
		predictionFn: func(context.Context, uuid.UUID) (store.Prediction, error) {
			return store.Prediction{ID: predID}, nil
		},
		shapFn: func(context.Context, uuid.UUID) ([]store.ShapValue, error) {
			return []store.ShapValue{
				{PredictionID: predID, FeatureKey: "rsi_14", ShapValue: 0.1, Rank: 2},
				{PredictionID: predID, FeatureKey: "price_to_sma20", ShapValue: 0.5, Rank: 1},
			}, nil
		},
	}
	m := newTestManager(s, &mockPredictor{}, &mockFeatureBuilder{})

	rows, err := m.Shap(context.Background(), predID, 1)
	if err != nil {
		t.Fatalf("Shap() error = %v", err)
	}
	if len(rows) != 1 || rows[0].FeatureKey != "price_to_sma20" {
		t.Errorf("top-1 shap = %+v", rows)
	}
	if _, err := m.Shap(context.Background(), predID, -1); !hasKind(err, errs.KindInvalid) {
		t.Errorf("negative top_n error = %v, want invalid", err)
	}

	missing := newTestManager(&mockStore{}, &mockPredictor{}, &mockFeatureBuilder{})
	if _, err := missing.Shap(context.Background(), uuid.New(), 0); !hasKind(err, errs.KindNotFound) {
		t.Errorf("missing prediction shap error = %v, want not found", err)
	}
}

func TestLatestForTicker(t *testing.T) {
	pred := store.Prediction{ID: uuid.New(), PredictedClass: "STILL"}
	s := &mockStore{
		latestFn: func(context.Context, uuid.UUID) (store.Prediction, error) { return pred, nil },
	}
	m := newTestManager(s, &mockPredictor{}, &mockFeatureBuilder{})

	detail, err := m.LatestForTicker(context.Background(), "1155.KL")
	if err != nil {
		t.Fatalf("LatestForTicker() error = %v", err)
	}
	if detail.Prediction.ID != pred.ID || detail.Ticker != "1155.KL" {
		t.Errorf("latest = %+v", detail)
	}
}
