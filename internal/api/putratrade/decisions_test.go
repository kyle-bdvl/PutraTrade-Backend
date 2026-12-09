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

	"putra-trade/internal/decision"
	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// mockDecisionManager is a scripted decision manager with fn fields.
type mockDecisionManager struct {
	evaluateFn func(ctx context.Context, predictionID uuid.UUID, actorID *uuid.UUID) (decision.Detail, error)
	getFn      func(ctx context.Context, id uuid.UUID) (decision.Detail, error)
	listFn     func(ctx context.Context, in decision.ListInput) ([]decision.Detail, *string, error)
	lastActor  *uuid.UUID
	lastList   decision.ListInput
	lastPredID uuid.UUID
}

func (m *mockDecisionManager) Evaluate(ctx context.Context, predictionID uuid.UUID, actorID *uuid.UUID) (decision.Detail, error) {
	m.lastPredID = predictionID
	m.lastActor = actorID
	if m.evaluateFn != nil {
		return m.evaluateFn(ctx, predictionID, actorID)
	}
	return sampleDecisionDetail(), nil
}

func (m *mockDecisionManager) Decision(ctx context.Context, id uuid.UUID) (decision.Detail, error) {
	if m.getFn != nil {
		return m.getFn(ctx, id)
	}
	return sampleDecisionDetail(), nil
}

func (m *mockDecisionManager) Decisions(ctx context.Context, in decision.ListInput) ([]decision.Detail, *string, error) {
	m.lastList = in
	if m.listFn != nil {
		return m.listFn(ctx, in)
	}
	next := "next-cursor"
	return []decision.Detail{sampleDecisionDetail()}, &next, nil
}

func sampleDecisionDetail() decision.Detail {
	code := "probe_code"
	return decision.Detail{
		Decision: store.Decision{
			ID:           uuid.New(),
			PredictionID: uuid.New(),
			Action:       "OPEN",
			Status:       "proposed",
			Summary:      "OPEN proposed for 1155.KL based on predicted UP: all 4 rules passed.",
			ReasonCodes:  []string{},
			RulesVersion: "v1",
			RulesEvaluated: []store.RuleEvaluation{
				{Rule: "model_active", Passed: true, Detail: "model maybank_xgb 1.0.0 is active"},
				{Rule: "min_confidence", Passed: false, ReasonCode: &code, Detail: "below threshold"},
			},
			CreatedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		},
		Ticker: "1155.KL",
	}
}

func decisionRouter(m decisionManager) http.Handler {
	r := chi.NewRouter()
	RegisterDecisionRoutes(r, m)
	return r
}

func TestDecisionEvaluateHappyPath(t *testing.T) {
	mock := &mockDecisionManager{}
	predID := uuid.New()
	rec := httptest.NewRecorder()
	decisionRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/predictions/"+predID.String()+"/decisions", strings.NewReader(`{}`)))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data decisionResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	d := body.Data
	if d.Ticker != "1155.KL" || d.Action != "OPEN" || d.Status != "proposed" || d.RulesVersion != "v1" {
		t.Errorf("data = %+v", d)
	}
	if d.ReasonCodes == nil || len(d.RulesEvaluated) != 2 || d.RulesEvaluated[0].ReasonCode != nil ||
		d.RulesEvaluated[1].ReasonCode == nil || *d.RulesEvaluated[1].ReasonCode != "probe_code" {
		t.Errorf("rules = %+v codes=%v", d.RulesEvaluated, d.ReasonCodes)
	}
	if mock.lastPredID != predID {
		t.Errorf("prediction id passthrough = %v, want %v", mock.lastPredID, predID)
	}
	// No authenticated user in context on this bare router: actor stays nil.
	if mock.lastActor != nil {
		t.Errorf("actor = %v, want nil without user context", mock.lastActor)
	}
}

func TestDecisionEvaluateErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	decisionRouter(&mockDecisionManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/predictions/not-a-uuid/decisions", strings.NewReader(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid id status = %d, want 400", rec.Code)
	}

	mock := &mockDecisionManager{evaluateFn: func(context.Context, uuid.UUID, *uuid.UUID) (decision.Detail, error) {
		return decision.Detail{}, errs.NotFound("prediction not found")
	}}
	rec = httptest.NewRecorder()
	decisionRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/predictions/"+uuid.NewString()+"/decisions", strings.NewReader(`{}`)))
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing prediction status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
}

func TestDecisionListAndGet(t *testing.T) {
	mock := &mockDecisionManager{}
	rec := httptest.NewRecorder()
	decisionRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/decisions?ticker=1155.KL&from=2026-11-01&to=2026-11-30&limit=5", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var listBody struct {
		Data decisionListResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if listBody.Data.NextCursor == nil || *listBody.Data.NextCursor != "next-cursor" || len(listBody.Data.Items) != 1 {
		t.Errorf("list = %+v", listBody.Data)
	}
	if mock.lastList.Ticker != "1155.KL" || mock.lastList.Limit != 5 || mock.lastList.From == nil || mock.lastList.From.Format("2006-01-02") != "2026-11-01" {
		t.Errorf("list input = %+v", mock.lastList)
	}

	rec = httptest.NewRecorder()
	decisionRouter(&mockDecisionManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/decisions?from=bad-date", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad date status = %d, want 400", rec.Code)
	}

	getMock := &mockDecisionManager{getFn: func(context.Context, uuid.UUID) (decision.Detail, error) {
		return decision.Detail{}, errs.NotFound("decision not found")
	}}
	rec = httptest.NewRecorder()
	decisionRouter(getMock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/decisions/"+uuid.NewString(), nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing decision status = %d, want 404", rec.Code)
	}
}

func TestDecisionNormalizesNilCollections(t *testing.T) {
	detail := sampleDecisionDetail()
	detail.Decision.ReasonCodes = nil
	detail.Decision.RulesEvaluated = nil
	mock := &mockDecisionManager{getFn: func(context.Context, uuid.UUID) (decision.Detail, error) { return detail, nil }}
	rec := httptest.NewRecorder()
	decisionRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/decisions/"+uuid.NewString(), nil))

	var body struct {
		Data decisionResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.ReasonCodes == nil || body.Data.RulesEvaluated == nil {
		t.Errorf("nil collections must normalize to empty: %+v", body.Data)
	}
}
