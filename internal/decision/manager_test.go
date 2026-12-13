package decision

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

var _ decisionStore = (*store.Store)(nil)

// mockStore is a scripted decisionStore with fn fields.
type mockStore struct {
	predictionFn func(ctx context.Context, id uuid.UUID) (store.Prediction, error)
	modelFn      func(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error)
	instrumentFn func(ctx context.Context, id uuid.UUID) (store.Instrument, error)
	byTickerFn   func(ctx context.Context, ticker string) (store.Instrument, error)
	createFn     func(ctx context.Context, in store.CreateDecisionInput) (store.Decision, error)
	decisionFn   func(ctx context.Context, id uuid.UUID) (store.Decision, error)
	listFn       func(ctx context.Context, f store.ListDecisionsFilter) ([]store.Decision, *string, error)
	byPredFn     func(ctx context.Context, predictionID uuid.UUID) ([]store.Decision, error)

	created  []store.CreateDecisionInput
	lastList store.ListDecisionsFilter
}

func (s *mockStore) Prediction(ctx context.Context, id uuid.UUID) (store.Prediction, error) {
	if s.predictionFn != nil {
		return s.predictionFn(ctx, id)
	}
	return testPrediction(), nil
}

func (s *mockStore) Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	if s.modelFn != nil {
		return s.modelFn(ctx, id)
	}
	return testModel(), []store.ModelFeature{}, nil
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

func (s *mockStore) CreateDecision(ctx context.Context, in store.CreateDecisionInput) (store.Decision, error) {
	s.created = append(s.created, in)
	if s.createFn != nil {
		return s.createFn(ctx, in)
	}
	return store.Decision{
		ID:             uuid.New(),
		PredictionID:   in.PredictionID,
		InstrumentID:   in.InstrumentID,
		Action:         in.Action,
		Status:         in.Status,
		RulesVersion:   in.RulesVersion,
		RulesEvaluated: in.RulesEvaluated,
		ReasonCodes:    in.ReasonCodes,
		Summary:        in.Summary,
		CreatedBy:      in.CreatedBy,
		CreatedAt:      time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
	}, nil
}

func (s *mockStore) Decision(ctx context.Context, id uuid.UUID) (store.Decision, error) {
	if s.decisionFn != nil {
		return s.decisionFn(ctx, id)
	}
	return store.Decision{ID: id, Action: "OPEN", Status: "proposed", InstrumentID: uuid.New()}, nil
}

func (s *mockStore) Decisions(ctx context.Context, f store.ListDecisionsFilter) ([]store.Decision, *string, error) {
	s.lastList = f
	if s.listFn != nil {
		return s.listFn(ctx, f)
	}
	return []store.Decision{{ID: uuid.New(), Action: "OPEN", Status: "proposed", InstrumentID: testPrediction().InstrumentID}}, nil, nil
}

func (s *mockStore) DecisionsByPrediction(ctx context.Context, predictionID uuid.UUID) ([]store.Decision, error) {
	if s.byPredFn != nil {
		return s.byPredFn(ctx, predictionID)
	}
	return []store.Decision{{ID: uuid.New(), PredictionID: predictionID, Action: "OPEN", Status: "proposed", InstrumentID: testPrediction().InstrumentID}}, nil
}

// mockExecutor records calls; Evaluate must never call it in v1.
type mockExecutor struct{ calls int }

func (e *mockExecutor) Execute(context.Context, store.Decision) error {
	e.calls++
	return nil
}

func testPrediction() store.Prediction {
	return store.Prediction{
		ID:             uuid.New(),
		InstrumentID:   uuid.New(),
		ModelID:        uuid.New(),
		AsOfDate:       time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC),
		HorizonDays:    5,
		PredictedClass: "UP",
		Probabilities:  map[string]float64{"UP": 0.65, "DOWN": 0.2, "STILL": 0.15},
	}
}

func testModel() store.MLModel {
	threshold := 0.5
	return store.MLModel{
		ID:                  uuid.New(),
		Name:                "maybank_xgb",
		Version:             "1.0.0",
		Classes:             []string{"UP", "DOWN", "STILL"},
		ConfidenceThreshold: &threshold,
		Status:              "active",
	}
}

func fixedNow() func() time.Time {
	return func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) }
}

func TestEvaluateTable(t *testing.T) {
	tests := []struct {
		name        string
		mutatePred  func(*store.Prediction)
		mutateModel func(*store.MLModel)
		wantAction  string
		wantCodes   []string
		wantAllPass bool
	}{
		{name: "UP high confidence opens", wantAction: "OPEN", wantAllPass: true},
		{name: "DOWN high confidence closes", mutatePred: func(p *store.Prediction) {
			p.PredictedClass = "DOWN"
			p.Probabilities = map[string]float64{"UP": 0.1, "DOWN": 0.8, "STILL": 0.1}
		}, wantAction: "CLOSE", wantAllPass: true},
		{name: "STILL holds", mutatePred: func(p *store.Prediction) {
			p.PredictedClass = "STILL"
			p.Probabilities = map[string]float64{"UP": 0.1, "DOWN": 0.1, "STILL": 0.8}
		}, wantAction: "HOLD", wantAllPass: true},
		{name: "UP low confidence no action", mutatePred: func(p *store.Prediction) {
			p.Probabilities["UP"] = 0.4
		}, wantAction: "NO_ACTION", wantCodes: []string{"below_min_confidence"}},
		{name: "retired model no action", mutateModel: func(mdl *store.MLModel) { mdl.Status = "retired" },
			wantAction: "NO_ACTION", wantCodes: []string{"model_not_active"}},
		{name: "staging model no action", mutateModel: func(mdl *store.MLModel) { mdl.Status = "staging" },
			wantAction: "NO_ACTION", wantCodes: []string{"model_not_active"}},
		{name: "stale prediction no action", mutatePred: func(p *store.Prediction) {
			p.AsOfDate = time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
		}, wantAction: "NO_ACTION", wantCodes: []string{"prediction_stale"}},
		{name: "unknown class no action", mutatePred: func(p *store.Prediction) {
			p.PredictedClass = "SIDEWAYS"
			p.Probabilities = map[string]float64{"SIDEWAYS": 0.9}
		}, wantAction: "NO_ACTION", wantCodes: []string{"unknown_class"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pred := testPrediction()
			if tt.mutatePred != nil {
				tt.mutatePred(&pred)
			}
			model := testModel()
			if tt.mutateModel != nil {
				tt.mutateModel(&model)
			}
			s := &mockStore{
				predictionFn: func(context.Context, uuid.UUID) (store.Prediction, error) { return pred, nil },
				modelFn: func(context.Context, uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
					return model, nil, nil
				},
			}
			exec := &mockExecutor{}
			m := New(s, Config{Executor: exec, Now: fixedNow()})

			detail, err := m.Evaluate(context.Background(), pred.ID, nil)
			if err != nil {
				t.Fatalf("Evaluate() error = %v", err)
			}
			if exec.calls != 0 {
				t.Errorf("executor calls = %d, want never called", exec.calls)
			}
			if detail.Ticker != "1155.KL" || detail.Decision.Action != tt.wantAction || detail.Decision.Status != "proposed" {
				t.Errorf("detail = %+v / %+v", detail.Decision, detail.Ticker)
			}
			if len(s.created) != 1 {
				t.Fatalf("created = %d, want 1", len(s.created))
			}
			in := s.created[0]
			if in.Action != tt.wantAction || in.Status != "proposed" || in.RulesVersion != "v1" || in.CreatedBy != "system" {
				t.Errorf("create input = %+v", in)
			}
			if in.ActionLog == nil || in.ActionLog.EventType != "decision.created" || in.ActionLog.EntityType != "decision" {
				t.Errorf("audit = %+v, want decision.created in tx", in.ActionLog)
			}
			// All 4 rules stored in fixed order.
			wantRules := []string{"model_active", "prediction_fresh", "min_confidence", "class_mapping"}
			if len(in.RulesEvaluated) != len(wantRules) {
				t.Fatalf("rules_evaluated = %+v, want 4 in order", in.RulesEvaluated)
			}
			for i, want := range wantRules {
				if in.RulesEvaluated[i].Rule != want {
					t.Errorf("rule[%d] = %q, want %q", i, in.RulesEvaluated[i].Rule, want)
				}
				if tt.wantAllPass && !in.RulesEvaluated[i].Passed {
					t.Errorf("rule[%d] %s should pass: %+v", i, want, in.RulesEvaluated[i])
				}
			}
			if len(in.ReasonCodes) != len(tt.wantCodes) {
				t.Errorf("reason_codes = %v, want %v", in.ReasonCodes, tt.wantCodes)
			} else {
				for i, want := range tt.wantCodes {
					if in.ReasonCodes[i] != want {
						t.Errorf("reason_codes[%d] = %q, want %q", i, in.ReasonCodes[i], want)
					}
				}
			}
			if in.Summary == "" {
				t.Error("summary must be non-empty deterministic text")
			}
		})
	}
}

func TestEvaluateActorAndNotFound(t *testing.T) {
	s := &mockStore{}
	m := New(s, Config{Now: fixedNow()})
	actor := uuid.New()
	detail, err := m.Evaluate(context.Background(), uuid.New(), &actor)
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if detail.Decision.CreatedBy != actor.String() {
		t.Errorf("created_by = %q, want actor id", detail.Decision.CreatedBy)
	}
	if len(s.created) != 1 || s.created[0].ActionLog == nil || s.created[0].ActionLog.ActorType != "user" ||
		s.created[0].ActionLog.ActorID == nil || *s.created[0].ActionLog.ActorID != actor {
		t.Errorf("audit actor = %+v", s.created)
	}

	_, err = m.Evaluate(context.Background(), uuid.Nil, nil)
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Errorf("nil prediction id error = %v, want invalid", err)
	}

	missing := New(&mockStore{predictionFn: func(context.Context, uuid.UUID) (store.Prediction, error) {
		return store.Prediction{}, errs.NotFound("prediction not found")
	}}, Config{Now: fixedNow()})
	_, err = missing.Evaluate(context.Background(), uuid.New(), nil)
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindNotFound {
		t.Errorf("missing prediction error = %v, want not found", err)
	}
}

func TestDecisionAndDecisions(t *testing.T) {
	next := "next-cursor"
	instrumentID := uuid.New()
	s := &mockStore{
		decisionFn: func(context.Context, uuid.UUID) (store.Decision, error) {
			return store.Decision{ID: uuid.New(), Action: "OPEN", Status: "proposed", InstrumentID: instrumentID}, nil
		},
		byTickerFn: func(context.Context, string) (store.Instrument, error) {
			return store.Instrument{ID: instrumentID, Ticker: "1155.KL"}, nil
		},
		listFn: func(context.Context, store.ListDecisionsFilter) ([]store.Decision, *string, error) {
			return []store.Decision{{ID: uuid.New(), Action: "CLOSE", Status: "proposed", InstrumentID: instrumentID}}, &next, nil
		},
	}
	m := New(s, Config{Now: fixedNow()})
	ctx := context.Background()

	detail, err := m.Decision(ctx, uuid.New())
	if err != nil {
		t.Fatalf("Decision() error = %v", err)
	}
	if detail.Ticker != "1155.KL" || detail.Decision.Action != "OPEN" {
		t.Errorf("decision detail = %+v", detail)
	}
	_, err = m.Decision(ctx, uuid.Nil)
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Errorf("nil decision id error = %v, want invalid", err)
	}

	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	rows, gotNext, err := m.Decisions(ctx, ListInput{Ticker: "1155.KL", From: &from, To: &to, Limit: 5})
	if err != nil {
		t.Fatalf("Decisions() error = %v", err)
	}
	if len(rows) != 1 || rows[0].Ticker != "1155.KL" || gotNext == nil || *gotNext != "next-cursor" {
		t.Errorf("rows/next = %+v / %v", rows, gotNext)
	}
	if s.lastList.InstrumentID == nil || *s.lastList.InstrumentID != instrumentID || s.lastList.Limit != 5 {
		t.Errorf("list filter = %+v, want resolved instrument", s.lastList)
	}

	_, _, err = m.Decisions(ctx, ListInput{Ticker: "^KLSE"})
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Errorf("benchmark ticker error = %v, want invalid", err)
	}
	_, _, err = m.Decisions(ctx, ListInput{From: &to, To: &from})
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Errorf("reversed range error = %v, want invalid", err)
	}
	_, _, err = m.Decisions(ctx, ListInput{Limit: -1})
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Errorf("negative limit error = %v, want invalid", err)
	}
}

func TestForPrediction(t *testing.T) {
	instID := uuid.New()
	latest := store.Decision{ID: uuid.New(), Action: "OPEN", Status: "proposed", InstrumentID: instID}
	older := store.Decision{ID: uuid.New(), Action: "HOLD", Status: "proposed", InstrumentID: instID}
	s := &mockStore{
		byPredFn: func(context.Context, uuid.UUID) ([]store.Decision, error) {
			return []store.Decision{latest, older}, nil
		},
		instrumentFn: func(context.Context, uuid.UUID) (store.Instrument, error) {
			return store.Instrument{ID: instID, Ticker: "1155.KL"}, nil
		},
	}
	m := New(s, Config{Now: fixedNow()})
	detail, err := m.ForPrediction(context.Background(), uuid.New())
	if err != nil {
		t.Fatalf("ForPrediction() error = %v", err)
	}
	if detail.Decision.ID != latest.ID || detail.Ticker != "1155.KL" {
		t.Errorf("detail = %+v, want latest first", detail)
	}
	_, err = m.ForPrediction(context.Background(), uuid.Nil)
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Errorf("nil prediction id error = %v, want invalid", err)
	}
	empty := New(&mockStore{byPredFn: func(context.Context, uuid.UUID) ([]store.Decision, error) {
		return []store.Decision{}, nil
	}}, Config{Now: fixedNow()})
	_, err = empty.ForPrediction(context.Background(), uuid.New())
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindNotFound {
		t.Errorf("no decisions error = %v, want not_found", err)
	}
}
