package putratrade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/prediction"
	"putra-trade/internal/store"
)

// mockPredictionManager is a scripted prediction manager with fn fields.
type mockPredictionManager struct {
	predictFn func(ctx context.Context, in prediction.PredictInput) (prediction.Detail, error)
	getFn     func(ctx context.Context, id uuid.UUID) (prediction.Detail, error)
	listFn    func(ctx context.Context, in prediction.ListInput) ([]prediction.Detail, *string, error)
	latestFn  func(ctx context.Context, ticker string) (prediction.Detail, error)
	shapFn    func(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error)
	lastInput prediction.PredictInput
	lastList  prediction.ListInput
}

func (m *mockPredictionManager) Predict(ctx context.Context, in prediction.PredictInput) (prediction.Detail, error) {
	m.lastInput = in
	if m.predictFn != nil {
		return m.predictFn(ctx, in)
	}
	return sampleDetail(), nil
}

func (m *mockPredictionManager) Prediction(ctx context.Context, id uuid.UUID) (prediction.Detail, error) {
	if m.getFn != nil {
		return m.getFn(ctx, id)
	}
	return sampleDetail(), nil
}

func (m *mockPredictionManager) Predictions(ctx context.Context, in prediction.ListInput) ([]prediction.Detail, *string, error) {
	m.lastList = in
	if m.listFn != nil {
		return m.listFn(ctx, in)
	}
	next := "next-cursor"
	return []prediction.Detail{sampleDetail()}, &next, nil
}

func (m *mockPredictionManager) LatestForTicker(ctx context.Context, ticker string) (prediction.Detail, error) {
	if m.latestFn != nil {
		return m.latestFn(ctx, ticker)
	}
	return sampleDetail(), nil
}

func (m *mockPredictionManager) Shap(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error) {
	if m.shapFn != nil {
		return m.shapFn(ctx, id, topN)
	}
	return sampleDetail().Shap, nil
}

func sampleDetail() prediction.Detail {
	rawTop := "UP"
	shapClass := "UP"
	base := 0.33
	threshold := 0.5
	featureValue := 61.2
	modelID := uuid.New()
	return prediction.Detail{
		Prediction: store.Prediction{
			ID:                         uuid.New(),
			InstrumentID:               uuid.New(),
			ModelID:                    modelID,
			AsOfDate:                   time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
			HorizonDays:                5,
			PredictedClass:             "UP",
			RawTopClass:                &rawTop,
			Probabilities:              map[string]float64{"UP": 0.65, "DOWN": 0.2, "STILL": 0.15},
			ConfidenceThresholdApplied: &threshold,
			ShapClass:                  &shapClass,
			ShapBaseValue:              &base,
			CreatedAt:                  time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		},
		Ticker: "1155.KL",
		Model:  store.MLModel{ID: modelID, Name: "maybank_xgb", Version: "1.0.0", HorizonDays: 5},
		ModelFeatures: []store.ModelFeature{
			{FeatureKey: "rsi_14", DisplayName: "RSI (14)"},
		},
		Shap: []store.ShapValue{
			{ShapClass: "UP", FeatureKey: "rsi_14", ShapValue: 0.18, FeatureValue: &featureValue, Rank: 1},
		},
	}
}

func predictionRouter(m predictionManager) http.Handler {
	r := chi.NewRouter()
	RegisterPredictionRoutes(r, m, nil)
	return r
}

type predictionEnvelope struct {
	Data predictionResponse `json:"data"`
}

func TestPredictionCreateHappyPath(t *testing.T) {
	mock := &mockPredictionManager{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/predictions", strings.NewReader(`{"ticker":"1155.KL","as_of_date":"2026-11-20"}`))
	predictionRouter(mock).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body predictionEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	d := body.Data
	if d.Ticker != "1155.KL" || d.PredictedClass != "UP" || d.AsOfDate != "2026-11-20" {
		t.Errorf("data = %+v", d)
	}
	if d.Model.Name != "maybank_xgb" || d.Model.Version != "1.0.0" {
		t.Errorf("model ref = %+v", d.Model)
	}
	if len(d.Shap.Contributions) != 1 || d.Shap.Contributions[0].DisplayName != "RSI (14)" || d.Shap.Class != "UP" {
		t.Errorf("shap = %+v", d.Shap)
	}
	if mock.lastInput.Ticker != "1155.KL" || mock.lastInput.AsOfDate.Format("2006-01-02") != "2026-11-20" || mock.lastInput.Source != "api" {
		t.Errorf("manager input = %+v", mock.lastInput)
	}
}

func TestPredictionCreateRejectsBadDate(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/predictions", strings.NewReader(`{"ticker":"1155.KL","as_of_date":"20-11-2026"}`))
	predictionRouter(&mockPredictionManager{}).ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func TestPredictionCreateMapsManagerErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"invalid ticker", errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$"), http.StatusBadRequest},
		{"model not found", errs.NotFound("no active model"), http.StatusNotFound},
		{"ml unavailable", errs.Unavailable("ml server is unavailable"), http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockPredictionManager{predictFn: func(context.Context, prediction.PredictInput) (prediction.Detail, error) {
				return prediction.Detail{}, tt.err
			}}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/predictions", strings.NewReader(`{"ticker":"1155.KL"}`))
			predictionRouter(mock).ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

func TestPredictionGetRejectsInvalidIDAndMapsNotFound(t *testing.T) {
	rec := httptest.NewRecorder()
	predictionRouter(&mockPredictionManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/predictions/not-a-uuid", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid id status = %d, want 400", rec.Code)
	}

	mock := &mockPredictionManager{getFn: func(context.Context, uuid.UUID) (prediction.Detail, error) {
		return prediction.Detail{}, errs.NotFound("prediction not found")
	}}
	rec = httptest.NewRecorder()
	predictionRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/predictions/"+uuid.NewString(), nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing prediction status = %d, want 404", rec.Code)
	}
}

func TestPredictionListIncludesNextCursor(t *testing.T) {
	mock := &mockPredictionManager{}
	rec := httptest.NewRecorder()
	predictionRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/predictions?ticker=1155.KL&limit=5", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data predictionListResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.NextCursor == nil || *body.Data.NextCursor != "next-cursor" {
		t.Errorf("next_cursor = %v, want next-cursor", body.Data.NextCursor)
	}
	if len(body.Data.Items) != 1 || mock.lastList.Ticker != "1155.KL" || mock.lastList.Limit != 5 {
		t.Errorf("items/list input = %+v / %+v", body.Data.Items, mock.lastList)
	}
}

func TestPredictionListNormalizesNilCollections(t *testing.T) {
	detail := sampleDetail()
	detail.Prediction.Probabilities = nil
	detail.Shap = nil
	mock := &mockPredictionManager{getFn: func(context.Context, uuid.UUID) (prediction.Detail, error) {
		return detail, nil
	}}
	rec := httptest.NewRecorder()
	predictionRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/predictions/"+uuid.NewString(), nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body predictionEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.Probabilities == nil || body.Data.Shap.Contributions == nil {
		t.Errorf("nil collections must normalize to empty: %+v", body.Data)
	}
}

func TestPredictionLatestRejectsBenchmarkTicker(t *testing.T) {
	rec := httptest.NewRecorder()
	predictionRouter(&mockPredictionManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/instruments/%5EKLSE/predictions/latest", nil))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func TestPredictionShapHappyPath(t *testing.T) {
	rec := httptest.NewRecorder()
	predictionRouter(&mockPredictionManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/predictions/"+uuid.NewString()+"/shap?top_n=1", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data shapDetailResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.Class != "UP" || len(body.Data.Contributions) != 1 || body.Data.Contributions[0].Feature != "rsi_14" {
		t.Errorf("shap detail = %+v", body.Data)
	}
}
