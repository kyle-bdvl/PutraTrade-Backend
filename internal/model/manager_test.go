package model

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient"
	"putra-trade/internal/store"
)

var _ modelStore = (*store.Store)(nil)
var _ instrumentReader = (*store.Store)(nil)
var _ modelCatalog = (*mlclient.Client)(nil)

func hasKind(err error, kind errs.Kind) bool {
	classified, ok := errs.Classified(err)
	return ok && classified.Kind == kind
}

// fakeModelStore records model upserts and serves a configurable registry.
type fakeModelStore struct {
	models     []store.MLModel
	features   map[uuid.UUID][]store.ModelFeature
	upserted   []store.CreateModelInput
	statuses   []store.SetModelStatusInput
	upsertErr  error
	statusErr  error
	activateID uuid.UUID
}

func (f *fakeModelStore) UpsertModel(_ context.Context, in store.CreateModelInput) (store.MLModel, error) {
	if f.upsertErr != nil {
		return store.MLModel{}, f.upsertErr
	}
	f.upserted = append(f.upserted, in)
	return store.MLModel{
		ID:           uuid.New(),
		Name:         in.Name,
		Version:      in.Version,
		InstrumentID: in.InstrumentID,
		HorizonDays:  in.HorizonDays,
		Classes:      in.Classes,
		Status:       in.Status,
	}, nil
}

func (f *fakeModelStore) Models(context.Context, store.ListModelsFilter) ([]store.MLModel, error) {
	return f.models, nil
}

func (f *fakeModelStore) Model(_ context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	for _, m := range f.models {
		if m.ID == id {
			return m, f.features[id], nil
		}
	}
	return store.MLModel{}, nil, errs.NotFound("model not found")
}

func (f *fakeModelStore) ActiveModelForInstrument(context.Context, uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	return store.MLModel{}, nil, errs.NotFound("model not found")
}

func (f *fakeModelStore) SetModelStatus(_ context.Context, in store.SetModelStatusInput) (store.MLModel, error) {
	if f.statusErr != nil {
		return store.MLModel{}, f.statusErr
	}
	f.statuses = append(f.statuses, in)
	for _, m := range f.models {
		if m.ID == in.ID {
			m.Status = in.Status
			return m, nil
		}
	}
	return store.MLModel{}, errs.NotFound("model not found")
}

// fakeInstrumentReader resolves only known tickers.
type fakeInstrumentReader struct {
	instruments map[string]store.Instrument
}

func (f fakeInstrumentReader) InstrumentByTicker(_ context.Context, ticker string) (store.Instrument, error) {
	if i, ok := f.instruments[ticker]; ok {
		return i, nil
	}
	return store.Instrument{}, errs.NotFound("instrument not found")
}

// fakeCatalog is a scripted ML server registry.
type fakeCatalog struct {
	tickers  []string
	info     map[string]mlclient.ModelInfo
	listErr  error
	infoErr  error
	requests []string
}

func (f *fakeCatalog) ListModels(context.Context) ([]string, error) {
	return f.tickers, f.listErr
}

func (f *fakeCatalog) GetModelInfo(_ context.Context, ticker string) (mlclient.ModelInfo, error) {
	f.requests = append(f.requests, ticker)
	if f.infoErr != nil {
		return mlclient.ModelInfo{}, f.infoErr
	}
	info, ok := f.info[ticker]
	if !ok {
		return mlclient.ModelInfo{}, errs.NotFound("model not found")
	}
	return info, nil
}

func validInfo(ticker string) mlclient.ModelInfo {
	return mlclient.ModelInfo{
		Ticker:               ticker,
		ModelName:            "maybank_xgb",
		ModelVersion:         "1.0.0",
		ModelType:            "xgboost",
		PredictionHorizon:    5,
		ClassLabels:          []string{"UP", "DOWN", "STILL"},
		FeatureNames:         []string{"rsi_14", "price_to_sma20"},
		ExpectedFeatureCount: 2,
		TrainingDataCutoff:   "2026-06-30",
		TrainingTimestamp:    "2026-07-01T00:00:00Z",
		Available:            true,
		PredictionPolicy:     "argmax",
	}
}

func newTestManager(t *testing.T) (*Manager, *fakeModelStore, *fakeCatalog, fakeInstrumentReader) {
	t.Helper()
	ticker := "1155.KL"
	instrumentID := uuid.New()
	models := &fakeModelStore{features: map[uuid.UUID][]store.ModelFeature{}}
	instruments := fakeInstrumentReader{instruments: map[string]store.Instrument{
		ticker: {ID: instrumentID, Ticker: ticker, Kind: "stock"},
	}}
	catalog := &fakeCatalog{
		tickers: []string{ticker},
		info:    map[string]mlclient.ModelInfo{ticker: validInfo(ticker)},
	}
	m := New(models, instruments, catalog, Config{})
	return m, models, catalog, instruments
}

func TestSyncFromMLServerPersistsStagingModelWithFeatures(t *testing.T) {
	m, models, _, instruments := newTestManager(t)

	synced, err := m.SyncFromMLServer(context.Background())
	if err != nil {
		t.Fatalf("SyncFromMLServer() error = %v", err)
	}
	if len(synced) != 1 {
		t.Fatalf("synced = %d, want 1", len(synced))
	}
	if len(models.upserted) != 1 {
		t.Fatalf("upserted = %d, want 1", len(models.upserted))
	}

	in := models.upserted[0]
	if in.Status != "staging" {
		t.Errorf("status = %q, want staging", in.Status)
	}
	if in.InstrumentID != instruments.instruments["1155.KL"].ID {
		t.Errorf("instrument = %v, want resolved instrument", in.InstrumentID)
	}
	if in.FeatureSchemaHash == "" {
		t.Error("feature schema hash must be set")
	}
	if len(in.Features) != 2 {
		t.Fatalf("features = %d, want 2", len(in.Features))
	}
	if in.Features[0].FeatureKey != "rsi_14" || in.Features[0].Ordinal != 1 {
		t.Errorf("first feature = %+v", in.Features[0])
	}
	if in.Features[0].GlossaryKey == nil || *in.Features[0].GlossaryKey != "rsi" {
		t.Errorf("rsi glossary = %v", in.Features[0].GlossaryKey)
	}
	// price_to_sma20 is defined differently per model; the maybank entry wins.
	if in.Features[1].Formula != "(Close / SMA20) - 1" {
		t.Errorf("price_to_sma20 formula = %q", in.Features[1].Formula)
	}
	if in.ActionLog == nil || in.ActionLog.EventType != "model.synced" {
		t.Errorf("audit log = %+v", in.ActionLog)
	}
}

func TestSyncFromMLServerSkipsUnknownInstrument(t *testing.T) {
	m, models, catalog, _ := newTestManager(t)
	catalog.tickers = []string{"9999.KL"}
	catalog.info["9999.KL"] = validInfo("9999.KL")

	synced, err := m.SyncFromMLServer(context.Background())
	if err != nil {
		t.Fatalf("SyncFromMLServer() error = %v", err)
	}
	if len(synced) != 0 || len(models.upserted) != 0 {
		t.Errorf("unknown instruments must be skipped: synced=%d upserted=%d", len(synced), len(models.upserted))
	}
}

func TestSyncFromMLServerValidatesBeforePersisting(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*mlclient.ModelInfo)
	}{
		{"empty classes", func(i *mlclient.ModelInfo) { i.ClassLabels = nil }},
		{"unspecified class", func(i *mlclient.ModelInfo) { i.ClassLabels = []string{"CLASS_LABEL_UNSPECIFIED"} }},
		{"duplicate class", func(i *mlclient.ModelInfo) { i.ClassLabels = []string{"UP", "UP"} }},
		{"zero horizon", func(i *mlclient.ModelInfo) { i.PredictionHorizon = 0 }},
		{"empty features", func(i *mlclient.ModelInfo) { i.FeatureNames = nil }},
		{"duplicate features", func(i *mlclient.ModelInfo) { i.FeatureNames = []string{"rsi_14", "rsi_14"} }},
		{"feature count mismatch", func(i *mlclient.ModelInfo) { i.ExpectedFeatureCount = 3 }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, models, catalog, _ := newTestManager(t)
			info := validInfo("1155.KL")
			tt.mutate(&info)
			catalog.info["1155.KL"] = info

			_, err := m.SyncFromMLServer(context.Background())
			if !hasKind(err, errs.KindInternal) {
				t.Fatalf("error = %v, want internal", err)
			}
			if len(models.upserted) != 0 {
				t.Errorf("invalid model must not be persisted")
			}
		})
	}
}

func TestSyncFromMLServerPropagatesCatalogErrors(t *testing.T) {
	m, _, catalog, _ := newTestManager(t)
	catalog.listErr = errs.Unavailable("ml server down")

	if _, err := m.SyncFromMLServer(context.Background()); !hasKind(err, errs.KindUnavailable) {
		t.Fatalf("error = %v, want unavailable", err)
	}
}

func TestActivateModelRefusesUnavailableModel(t *testing.T) {
	id := uuid.New()
	models := &fakeModelStore{
		models: []store.MLModel{{
			ID:           id,
			Name:         "maybank_xgb",
			Version:      "1.0.0",
			Status:       "staging",
			TrainingInfo: map[string]string{"available": "false"},
		}},
		features: map[uuid.UUID][]store.ModelFeature{},
	}
	m := New(models, fakeInstrumentReader{}, &fakeCatalog{}, Config{})

	_, err := m.ActivateModel(context.Background(), id)
	if !hasKind(err, errs.KindInvalid) {
		t.Fatalf("error = %v, want invalid", err)
	}
	if len(models.statuses) != 0 {
		t.Error("unavailable model must not be activated")
	}
}

func TestActivateModelPromotesAvailableModel(t *testing.T) {
	id := uuid.New()
	models := &fakeModelStore{
		models: []store.MLModel{{
			ID:           id,
			Name:         "maybank_xgb",
			Version:      "1.0.0",
			Status:       "staging",
			TrainingInfo: map[string]string{"available": "true"},
		}},
		features: map[uuid.UUID][]store.ModelFeature{},
	}
	m := New(models, fakeInstrumentReader{}, &fakeCatalog{}, Config{})

	activated, err := m.ActivateModel(context.Background(), id)
	if err != nil {
		t.Fatalf("ActivateModel() error = %v", err)
	}
	if activated.Status != "active" {
		t.Errorf("status = %q, want active", activated.Status)
	}
	if len(models.statuses) != 1 || models.statuses[0].ActionLog == nil {
		t.Errorf("activation must write an audit row: %+v", models.statuses)
	}
}

func TestFeatureSchemaHashIsOrderSensitive(t *testing.T) {
	a := featureSchemaHash([]string{"rsi_14", "macd"})
	b := featureSchemaHash([]string{"macd", "rsi_14"})
	if a == b {
		t.Error("feature schema hash must depend on feature order")
	}
	if a != featureSchemaHash([]string{"rsi_14", "macd"}) {
		t.Error("feature schema hash must be deterministic")
	}
}

func TestActiveModelForTickerRejectsUnknownInstrument(t *testing.T) {
	m := New(&fakeModelStore{}, fakeInstrumentReader{}, &fakeCatalog{}, Config{})
	if _, _, err := m.ActiveModelForTicker(context.Background(), "9999.KL"); !hasKind(err, errs.KindNotFound) {
		t.Fatalf("error = %v, want not found", err)
	}
}

func TestSyncFromMLServerWrapsStoreErrors(t *testing.T) {
	m, models, _, _ := newTestManager(t)
	want := errs.Conflict("duplicate model")
	models.upsertErr = want

	_, err := m.SyncFromMLServer(context.Background())
	// The fake returns this exact instance, so errors.Is matches by identity
	// as long as the manager preserves the chain with %w.
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	if !hasKind(err, errs.KindConflict) {
		t.Fatalf("error = %v, want conflict kind", err)
	}
}
