package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/auditlog"
	"putra-trade/internal/decision"
	"putra-trade/internal/news"
	"putra-trade/internal/prediction"
	"putra-trade/internal/store"
)

// --- fake managers (fn fields where behavior varies) ---

type fakeInstruments struct {
	byTickerFn func(ctx context.Context, ticker string) (store.Instrument, error)
	barsFn     func(ctx context.Context, ticker string, from, to time.Time) ([]store.MarketBar, error)
}

func (f *fakeInstruments) InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error) {
	if f.byTickerFn != nil {
		return f.byTickerFn(ctx, ticker)
	}
	return testInstrument(), nil
}

func (f *fakeInstruments) BarsInRange(ctx context.Context, ticker string, from, to time.Time) ([]store.MarketBar, error) {
	if f.barsFn != nil {
		return f.barsFn(ctx, ticker, from, to)
	}
	return nil, nil
}

type fakeModels struct {
	activeFn func(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error)
}

func (f *fakeModels) ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error) {
	if f.activeFn != nil {
		return f.activeFn(ctx, ticker)
	}
	return testModel(), testFeatures(), nil
}

func (f *fakeModels) Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	return testModel(), testFeatures(), nil
}

type fakePredictions struct {
	predictionFn func(ctx context.Context, id uuid.UUID) (prediction.Detail, error)
	latestFn     func(ctx context.Context, ticker string) (prediction.Detail, error)
	listFn       func(ctx context.Context, in prediction.ListInput) ([]prediction.Detail, *string, error)
	shapFn       func(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error)
}

func (f *fakePredictions) Prediction(ctx context.Context, id uuid.UUID) (prediction.Detail, error) {
	if f.predictionFn != nil {
		return f.predictionFn(ctx, id)
	}
	return testDetail(), nil
}

func (f *fakePredictions) LatestForTicker(ctx context.Context, ticker string) (prediction.Detail, error) {
	if f.latestFn != nil {
		return f.latestFn(ctx, ticker)
	}
	return testDetail(), nil
}

func (f *fakePredictions) Predictions(ctx context.Context, in prediction.ListInput) ([]prediction.Detail, *string, error) {
	if f.listFn != nil {
		return f.listFn(ctx, in)
	}
	return []prediction.Detail{testDetail()}, nil, nil
}

func (f *fakePredictions) Shap(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error) {
	if f.shapFn != nil {
		return f.shapFn(ctx, id, topN)
	}
	rows := testDetail().Shap
	if topN > 0 && topN < len(rows) {
		rows = rows[:topN]
	}
	return rows, nil
}

type fakeDecisions struct {
	decisionFn   func(ctx context.Context, id uuid.UUID) (decision.Detail, error)
	forPredFn    func(ctx context.Context, predictionID uuid.UUID) (decision.Detail, error)
	forPredCalls int
}

func (f *fakeDecisions) Decision(ctx context.Context, id uuid.UUID) (decision.Detail, error) {
	if f.decisionFn != nil {
		return f.decisionFn(ctx, id)
	}
	return testDecisionDetail(), nil
}

func (f *fakeDecisions) ForPrediction(ctx context.Context, predictionID uuid.UUID) (decision.Detail, error) {
	f.forPredCalls++
	if f.forPredFn != nil {
		return f.forPredFn(ctx, predictionID)
	}
	return testDecisionDetail(), nil
}

type fakeAudit struct {
	listFn func(ctx context.Context, in auditlog.ListInput) ([]store.ActionLog, *string, error)
}

func (f *fakeAudit) List(ctx context.Context, in auditlog.ListInput) ([]store.ActionLog, *string, error) {
	if f.listFn != nil {
		return f.listFn(ctx, in)
	}
	return []store.ActionLog{testActionLog()}, nil, nil
}

type fakeNews struct {
	searchFn func(ctx context.Context, in news.SearchInput) ([]store.NewsArticle, error)
}

func (f *fakeNews) Search(ctx context.Context, in news.SearchInput) ([]store.NewsArticle, error) {
	if f.searchFn != nil {
		return f.searchFn(ctx, in)
	}
	return []store.NewsArticle{testArticle()}, nil
}

type fakeGlossary struct {
	getFn func(ctx context.Context, key string) (store.GlossaryTerm, error)
}

func (f *fakeGlossary) GetTerm(ctx context.Context, key string) (store.GlossaryTerm, error) {
	if f.getFn != nil {
		return f.getFn(ctx, key)
	}
	return testTerm(), nil
}

// --- fixtures ---

func strPtr(s string) *string { return &s }

func testInstrument() store.Instrument {
	return store.Instrument{
		ID: uuid.New(), Ticker: "1155.KL", Name: "Malayan Banking", Kind: "stock",
		Sector: strPtr("Banking"), Exchange: "XKLS", Profile: strPtr("dividend"), IsActive: true,
	}
}

func testModel() store.MLModel {
	threshold := 0.55
	return store.MLModel{
		ID: uuid.New(), Name: "maybank_xgb", Version: "1.0.0", InstrumentID: uuid.New(),
		HorizonDays: 5, Classes: []string{"UP", "DOWN", "STILL"}, ConfidenceThreshold: &threshold, Status: "active",
	}
}

func testFeatures() []store.ModelFeature {
	return []store.ModelFeature{
		{FeatureKey: "rsi_14", Ordinal: 1, DisplayName: "RSI (14)", Category: "momentum", Formula: "RSI over 14 closes", GlossaryKey: strPtr("rsi")},
		{FeatureKey: "price_to_sma20", Ordinal: 2, DisplayName: "Price vs SMA20", Category: "trend", Formula: "(Close/SMA20)-1", GlossaryKey: strPtr("sma")},
	}
}

func testDetail() prediction.Detail {
	p := store.Prediction{
		ID: uuid.New(), InstrumentID: uuid.New(), ModelID: uuid.New(),
		AsOfDate: time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC), HorizonDays: 5,
		PredictedClass: "UP", RawTopClass: strPtr("UP"),
		Probabilities: map[string]float64{"UP": 0.65, "DOWN": 0.2, "STILL": 0.15},
		ShapClass:     strPtr("UP"),
	}
	base := 0.33
	p.ShapBaseValue = &base
	fv1, fv2 := 61.2, 0.02
	return prediction.Detail{
		Prediction:    p,
		Ticker:        "1155.KL",
		Model:         testModel(),
		ModelFeatures: testFeatures(),
		Shap: []store.ShapValue{
			{PredictionID: p.ID, ShapClass: "UP", FeatureKey: "price_to_sma20", ShapValue: 0.21, FeatureValue: &fv2, Rank: 1},
			{PredictionID: p.ID, ShapClass: "UP", FeatureKey: "rsi_14", ShapValue: 0.10, FeatureValue: &fv1, Rank: 2},
		},
	}
}

func testDecisionDetail() decision.Detail {
	return decision.Detail{
		Decision: store.Decision{
			ID: uuid.New(), PredictionID: uuid.New(), InstrumentID: uuid.New(),
			Action: "OPEN", Status: "proposed", RulesVersion: "v1",
			ReasonCodes: []string{}, Summary: "all rules passed",
			RulesEvaluated: []store.RuleEvaluation{{Rule: "model_active", Passed: true, Detail: "model active"}},
			CreatedAt:      time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		},
		Ticker: "1155.KL",
	}
}

func testActionLog() store.ActionLog {
	return store.ActionLog{
		ID: uuid.New(), OccurredAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		ActorType: "system", EventType: "prediction.created", EntityType: "prediction",
		Summary: "created prediction", InputSnapshot: map[string]any{}, OutputSnapshot: map[string]any{},
	}
}

func testArticle() store.NewsArticle {
	return store.NewsArticle{
		ID: uuid.New(), Source: "fixture", URL: "https://example.com/a", Title: "Maybank news",
		Summary: strPtr("a summary"), PublishedAt: time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC),
	}
}

func testTerm() store.GlossaryTerm {
	return store.GlossaryTerm{
		Key: "sma", Title: "Simple Moving Average", Category: "trend",
		BeginnerDescription: "average price over a window", HowToRead: strPtr("compare price to the line"),
	}
}

func defaultDeps() Deps {
	return Deps{
		Instruments: &fakeInstruments{},
		Models:      &fakeModels{},
		Predictions: &fakePredictions{},
		Decisions:   &fakeDecisions{},
		AuditLogs:   &fakeAudit{},
		News:        &fakeNews{},
		Glossary:    &fakeGlossary{},
		Recorder:    &mockRecorder{},
		Audit:       &mockAudit{},
	}
}

func mustDefault(t *testing.T, deps Deps) *Gateway {
	t.Helper()
	g, err := NewDefault(deps, Config{})
	if err != nil {
		t.Fatalf("NewDefault() error = %v", err)
	}
	return g
}

func exec(t *testing.T, g *Gateway, tool, rawArgs string) Result {
	t.Helper()
	res, err := g.Execute(context.Background(), testCallContext(), tool, json.RawMessage(rawArgs))
	if err != nil {
		t.Fatalf("Execute(%s) Go error = %v", tool, err)
	}
	return res
}

func dataMap(t *testing.T, res Result) map[string]any {
	t.Helper()
	if res.Error != nil {
		t.Fatalf("unexpected structured error: %+v", res.Error)
	}
	if len(res.Evidence) != 1 {
		t.Fatalf("evidence = %+v, want exactly 1 envelope", res.Evidence)
	}
	raw, err := json.Marshal(res.Evidence[0].Data)
	if err != nil {
		t.Fatalf("marshal data: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal data: %v", err)
	}
	return out
}

func TestNewDefaultHasElevenTools(t *testing.T) {
	g := mustDefault(t, defaultDeps())
	want := []string{
		"explain_term", "get_decision", "get_instrument", "get_latest_prediction",
		"get_model_info", "get_news", "get_prediction", "get_prediction_shap",
		"get_price_history", "list_action_logs", "list_prediction_history",
	}
	got := g.ToolNames()
	if len(got) != len(want) {
		t.Fatalf("ToolNames = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ToolNames = %v, want %v", got, want)
		}
	}
}

func TestToolEvidenceKindsFixed(t *testing.T) {
	detail := testDetail()
	predID := detail.Prediction.ID.String()

	cases := []struct {
		tool string
		args string
		kind string
	}{
		{"get_instrument", `{"ticker":"1155.KL"}`, KindReference},
		{"get_model_info", `{"ticker":"1155.KL"}`, KindReference},
		{"get_latest_prediction", `{"ticker":"1155.KL"}`, KindMLEvidence},
		{"get_prediction", `{"prediction_id":"` + predID + `"}`, KindMLEvidence},
		{"get_prediction_shap", `{"prediction_id":"` + predID + `","top_n":1}`, KindMLEvidence},
		{"list_prediction_history", `{"ticker":"1155.KL"}`, KindMLEvidence},
		{"get_decision", `{"decision_id":"` + uuid.NewString() + `"}`, KindDecisionRecord},
		{"list_action_logs", `{"entity_type":"prediction"}`, KindActionLog},
		{"get_news", `{"ticker":"1155.KL"}`, KindNewsContext},
		{"explain_term", `{"term_key":"sma"}`, KindGlossary},
		{"get_price_history", `{"ticker":"1155.KL"}`, KindMarketData},
	}
	g := mustDefault(t, defaultDeps())
	for _, tc := range cases {
		res := exec(t, g, tc.tool, tc.args)
		if res.Error != nil {
			t.Errorf("%s: unexpected error %+v", tc.tool, res.Error)
			continue
		}
		if len(res.Evidence) != 1 || res.Evidence[0].Kind != tc.kind {
			t.Errorf("%s kind = %+v, want %q", tc.tool, res.Evidence, tc.kind)
		}
	}
	// P3 structural check: news data never carries ML fields.
	newsRes := exec(t, g, "get_news", `{"ticker":"1155.KL"}`)
	raw, _ := json.Marshal(newsRes)
	for _, banned := range []string{"predicted_class", "probabilities", "shap"} {
		if strings.Contains(string(raw), banned) {
			t.Errorf("get_news payload contains ML field %q: %s", banned, raw)
		}
	}
}

func TestGetPredictionShapFormulasAndBase(t *testing.T) {
	detail := testDetail()
	deps := defaultDeps()
	deps.Predictions = &fakePredictions{
		predictionFn: func(context.Context, uuid.UUID) (prediction.Detail, error) { return detail, nil },
		shapFn: func(_ context.Context, _ uuid.UUID, topN int) ([]store.ShapValue, error) {
			rows := detail.Shap
			if topN > 0 && topN < len(rows) {
				rows = rows[:topN]
			}
			return rows, nil
		},
	}
	// Detail model id must match prediction's model for refs sanity.
	g := mustDefault(t, deps)
	res := exec(t, g, "get_prediction_shap", `{"prediction_id":"`+detail.Prediction.ID.String()+`","top_n":1}`)
	data := dataMap(t, res)
	if data["shap_class"] != "UP" || data["base_value"] != 0.33 {
		t.Fatalf("shap header = %v, want class UP base 0.33", data)
	}
	contribs, ok := data["contributions"].([]any)
	if !ok || len(contribs) != 1 {
		t.Fatalf("contributions = %v, want 1", data["contributions"])
	}
	first := contribs[0].(map[string]any)
	if first["formula"] != "(Close/SMA20)-1" || first["display_name"] != "Price vs SMA20" {
		t.Fatalf("first contribution = %v, want producing-model formula", first)
	}
}

func TestGetPriceHistoryAggregates(t *testing.T) {
	bars := []store.MarketBar{
		{TradeDate: date(3), Open: 11, High: 15, Low: 10, Close: 12.5},
		{TradeDate: date(1), Open: 10, High: 12, Low: 9, Close: 11},
		{TradeDate: date(2), Open: 11, High: 13, Low: 10.5, Close: 11.5},
	}
	deps := defaultDeps()
	deps.Instruments = &fakeInstruments{barsFn: func(context.Context, string, time.Time, time.Time) ([]store.MarketBar, error) {
		return bars, nil
	}}
	g := mustDefault(t, deps)
	res := exec(t, g, "get_price_history", `{"ticker":"1155.KL","from":"2026-11-01","to":"2026-11-30"}`)
	data := dataMap(t, res)
	checks := map[string]any{
		"bars_count": float64(3), "open_first": 10.0, "close_last": 12.5,
		"pct_change": 25.0, "high_max": 15.0, "low_min": 9.0,
		"first_date": "2026-11-01", "last_date": "2026-11-03",
	}
	for k, want := range checks {
		if got := data[k]; got != want {
			t.Errorf("data[%s] = %v, want %v (all: %v)", k, got, want, data)
		}
	}
}

func date(day int) time.Time { return time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC) }

func TestExplainTermFeaturePath(t *testing.T) {
	detail := testDetail()
	deps := defaultDeps()
	deps.Predictions = &fakePredictions{
		predictionFn: func(context.Context, uuid.UUID) (prediction.Detail, error) { return detail, nil },
	}
	g := mustDefault(t, deps)
	res := exec(t, g, "explain_term", `{"feature_key":"price_to_sma20","prediction_id":"`+detail.Prediction.ID.String()+`"}`)
	data := dataMap(t, res)
	if data["formula"] != "(Close/SMA20)-1" {
		t.Fatalf("formula = %v", data["formula"])
	}
	term, ok := data["term"].(map[string]any)
	if !ok || term["beginner_description"] != "average price over a window" {
		t.Fatalf("term = %v, want glossary term for feature", data["term"])
	}
	foundGlossaryRef := false
	for _, ref := range res.Evidence[0].Refs {
		if ref.Type == "glossary_term" && ref.ID == "sma" {
			foundGlossaryRef = true
		}
	}
	if !foundGlossaryRef {
		t.Fatalf("refs = %+v, want glossary_term/sma", res.Evidence[0].Refs)
	}
}

func TestGetDecisionByPredictionUsesForPrediction(t *testing.T) {
	fake := &fakeDecisions{}
	deps := defaultDeps()
	deps.Decisions = fake
	g := mustDefault(t, deps)

	res := exec(t, g, "get_decision", `{"prediction_id":"`+uuid.NewString()+`"}`)
	_ = dataMap(t, res)
	if fake.forPredCalls != 1 {
		t.Fatalf("ForPrediction calls = %d, want 1", fake.forPredCalls)
	}

	bad := exec(t, g, "get_decision", `{"decision_id":"`+uuid.NewString()+`","prediction_id":"`+uuid.NewString()+`"}`)
	if bad.Error == nil || bad.Error.Kind != ErrKindInvalid {
		t.Fatalf("both-ids result = %+v, want invalid", bad)
	}
	none := exec(t, g, "get_decision", `{}`)
	if none.Error == nil || none.Error.Kind != ErrKindInvalid {
		t.Fatalf("no-ids result = %+v, want invalid", none)
	}
}

func TestToolArgValidation(t *testing.T) {
	g := mustDefault(t, defaultDeps())
	cases := []struct{ tool, args string }{
		{"get_instrument", `{"ticker":"^KLSE"}`},
		{"get_instrument", `{"ticker":""}`},
		{"get_prediction", `{"prediction_id":"not-a-uuid"}`},
		{"get_prediction_shap", `{"prediction_id":"` + uuid.NewString() + `","top_n":21}`},
		{"list_prediction_history", `{"ticker":"1155.KL","limit":21}`},
		{"list_prediction_history", `{"ticker":"1155.KL","from":"2026-01-01","to":"2026-06-01"}`},
		{"get_news", `{"ticker":"1155.KL","limit":-1}`},
		{"get_price_history", `{"ticker":"1155.KL","from":"2026-11-30","to":"2026-11-01"}`},
		{"explain_term", `{"feature_key":"rsi_14"}`},
		{"list_action_logs", `{"entity_type":"Prediction"}`},
	}
	for _, tc := range cases {
		res := exec(t, g, tc.tool, tc.args)
		if res.Error == nil || res.Error.Kind != ErrKindInvalid {
			t.Errorf("%s %s = %+v, want invalid", tc.tool, tc.args, res.Error)
		}
	}
}

func TestListPredictionHistorySummarized(t *testing.T) {
	detail := testDetail()
	var gotInput prediction.ListInput
	deps := defaultDeps()
	deps.Predictions = &fakePredictions{listFn: func(_ context.Context, in prediction.ListInput) ([]prediction.Detail, *string, error) {
		gotInput = in
		return []prediction.Detail{detail}, nil, nil
	}}
	g := mustDefault(t, deps)
	res := exec(t, g, "list_prediction_history", `{"ticker":"1155.KL","from":"2026-11-01","to":"2026-11-30","limit":5}`)
	data := dataMap(t, res)
	if gotInput.Limit != 5 || gotInput.Ticker != "1155.KL" {
		t.Fatalf("list input = %+v", gotInput)
	}
	items, ok := data["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items = %v", data["items"])
	}
	item := items[0].(map[string]any)
	if item["predicted_class"] != "UP" {
		t.Fatalf("item = %v", item)
	}
	if _, hasShap := item["shap"]; hasShap {
		t.Fatalf("history items must be summarized without shap: %v", item)
	}
}

func TestGetModelInfoFeatures(t *testing.T) {
	g := mustDefault(t, defaultDeps())
	res := exec(t, g, "get_model_info", `{"ticker":"1155.KL"}`)
	data := dataMap(t, res)
	if data["name"] != "maybank_xgb" || data["horizon_days"] != float64(5) {
		t.Fatalf("model data = %v", data)
	}
	feats, ok := data["features"].([]any)
	if !ok || len(feats) != 2 {
		t.Fatalf("features = %v", data["features"])
	}
	second := feats[1].(map[string]any)
	if second["formula"] != "(Close/SMA20)-1" || second["glossary_key"] != "sma" {
		t.Fatalf("second feature = %v", second)
	}
}
