// Package model owns the ML model registry: it synchronizes model metadata from
// the existing Python ML server and serves the registered models to the API.
package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient"
	"putra-trade/internal/store"
)

// modelStore is the consumer-side persistence interface used by the model
// manager. It is implemented by *store.Store.
type modelStore interface {
	UpsertModel(ctx context.Context, in store.CreateModelInput) (store.MLModel, error)
	Models(ctx context.Context, in store.ListModelsFilter) ([]store.MLModel, error)
	Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error)
	ActiveModelForInstrument(ctx context.Context, instrumentID uuid.UUID) (store.MLModel, []store.ModelFeature, error)
	SetModelStatus(ctx context.Context, in store.SetModelStatusInput) (store.MLModel, error)
}

// instrumentReader resolves a ticker to its instrument for model activation and
// lookup. It is implemented by *store.Store.
type instrumentReader interface {
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
}

// modelCatalog is the consumer-side interface for the ML server registry. It is
// implemented by *mlclient.Client.
type modelCatalog interface {
	ListModels(ctx context.Context) ([]string, error)
	GetModelInfo(ctx context.Context, ticker string) (mlclient.ModelInfo, error)
}

// Option configures optional manager collaborators.
type Option func(*Manager)

// WithLogger sets the structured logger used for unknown features and skipped
// tickers.
func WithLogger(logger *slog.Logger) Option {
	return func(m *Manager) {
		if logger != nil {
			m.logger = logger
		}
	}
}

// Manager owns the ML model registry.
type Manager struct {
	models      modelStore
	instruments instrumentReader
	catalog     modelCatalog
	logger      *slog.Logger
}

// New returns a new model registry manager.
func New(models modelStore, instruments instrumentReader, catalog modelCatalog, opts ...Option) *Manager {
	m := &Manager{
		models:      models,
		instruments: instruments,
		catalog:     catalog,
		logger:      slog.Default(),
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// SyncFromMLServer reads the tickers known to the ML server, fetches each
// model's full schema, validates it and upserts the registry. New models are
// always stored as staging; promotion is an explicit admin call.
func (m *Manager) SyncFromMLServer(ctx context.Context) ([]store.MLModel, error) {
	tickers, err := m.catalog.ListModels(ctx)
	if err != nil {
		return nil, err
	}

	sort.Strings(tickers)

	synced := make([]store.MLModel, 0, len(tickers))
	for _, rawTicker := range tickers {
		requestTicker := normalizeTicker(rawTicker)

		info, err := m.catalog.GetModelInfo(ctx, requestTicker)
		if err != nil {
			return nil, err
		}
		if err := validateModelInfo(info); err != nil {
			return nil, err
		}

		ticker := normalizeTicker(info.Ticker)
		if ticker == "" {
			ticker = requestTicker
		}

		instrument, err := m.instruments.InstrumentByTicker(ctx, ticker)
		if err != nil {
			if errs.IsKind(err, errs.KindNotFound) {
				m.logger.WarnContext(ctx, "skipping ml model for unknown instrument", "ticker", ticker, "model", info.ModelName)
				continue
			}
			return nil, err
		}

		model, err := m.models.UpsertModel(ctx, store.CreateModelInput{
			Name:              info.ModelName,
			Version:           info.ModelVersion,
			InstrumentID:      instrument.ID,
			HorizonDays:       info.PredictionHorizon,
			Classes:           info.ClassLabels,
			TargetDefinition:  map[string]any{},
			TrainingInfo:      trainingInfo(info),
			EvaluationInfo:    map[string]any{},
			FeatureSchemaHash: featureSchemaHash(info.FeatureNames),
			Status:            "staging",
			Features:          m.featuresFor(ctx, info),
			ActionLog: &store.ActionLogInput{
				ActorType:  "system",
				EventType:  "model.synced",
				EntityType: "ml_model",
				Summary:    fmt.Sprintf("synced model %s version %s for %s", info.ModelName, info.ModelVersion, ticker),
				InputSnapshot: map[string]any{
					"ticker":        ticker,
					"feature_names": info.FeatureNames,
				},
				OutputSnapshot: map[string]any{
					"name":    info.ModelName,
					"version": info.ModelVersion,
					"status":  "staging",
				},
			},
		})
		if err != nil {
			return nil, err
		}
		synced = append(synced, model)
	}

	return synced, nil
}

// ListModels returns every registered model.
func (m *Manager) ListModels(ctx context.Context) ([]store.MLModel, error) {
	return m.models.Models(ctx, store.ListModelsFilter{})
}

// Model returns a registered model and its ordered feature definitions.
func (m *Manager) Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	return m.models.Model(ctx, id)
}

// ActiveModelForTicker returns the active model registered for the ticker.
func (m *Manager) ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error) {
	normalized := normalizeTicker(ticker)
	instrument, err := m.instruments.InstrumentByTicker(ctx, normalized)
	if err != nil {
		return store.MLModel{}, nil, err
	}
	return m.models.ActiveModelForInstrument(ctx, instrument.ID)
}

// ActivateModel promotes a staging or retired model to active. Activation is
// refused for models the ML server marked unavailable.
func (m *Manager) ActivateModel(ctx context.Context, id uuid.UUID) (store.MLModel, error) {
	model, _, err := m.models.Model(ctx, id)
	if err != nil {
		return store.MLModel{}, err
	}
	if model.Status == "active" {
		return model, nil
	}
	if model.TrainingInfo["available"] != strconv.FormatBool(true) {
		return store.MLModel{}, errs.Invalid("model %s version %s is not available for activation", model.Name, model.Version)
	}

	return m.models.SetModelStatus(ctx, store.SetModelStatusInput{
		ID:     id,
		Status: "active",
		ActionLog: &store.ActionLogInput{
			ActorType:  "system",
			EventType:  "model.activated",
			EntityType: "ml_model",
			Summary:    fmt.Sprintf("activated model %s version %s", model.Name, model.Version),
			InputSnapshot: map[string]any{
				"model_id":        id,
				"previous_status": model.Status,
			},
			OutputSnapshot: map[string]any{"status": "active"},
		},
	})
}

// featuresFor maps the ordered ML feature names to per-model feature
// definitions, using the local catalog and falling back for unknown keys.
func (m *Manager) featuresFor(ctx context.Context, info mlclient.ModelInfo) []store.CreateModelFeatureInput {
	features := make([]store.CreateModelFeatureInput, 0, len(info.FeatureNames))
	for index, key := range info.FeatureNames {
		definition, ok := catalogFeature(info.ModelName, key)
		if !ok {
			m.logger.WarnContext(ctx, "unknown model feature, using fallback metadata", "model", info.ModelName, "feature", key)
			definition = featureDefinition{
				DisplayName: key,
				Category:    "unknown",
				Formula:     "",
			}
		}
		features = append(features, store.CreateModelFeatureInput{
			FeatureKey:  key,
			Ordinal:     int32(index + 1),
			DisplayName: definition.DisplayName,
			Category:    definition.Category,
			Formula:     definition.Formula,
			GlossaryKey: definition.GlossaryKey,
		})
	}
	return features
}

// validateModelInfo enforces the model contract before anything is persisted.
func validateModelInfo(info mlclient.ModelInfo) error {
	if strings.TrimSpace(info.Ticker) == "" {
		return errs.Internal("ml server returned a model without a ticker")
	}
	if strings.TrimSpace(info.ModelName) == "" {
		return errs.Internal("ml server returned a model without a name")
	}
	if strings.TrimSpace(info.ModelVersion) == "" {
		return errs.Internal("ml server returned a model without a version")
	}
	if info.PredictionHorizon <= 0 {
		return errs.Internal("model %s returned an invalid prediction horizon", info.ModelName)
	}

	if len(info.ClassLabels) == 0 {
		return errs.Internal("model %s returned no class labels", info.ModelName)
	}
	classes := make(map[string]struct{}, len(info.ClassLabels))
	for _, class := range info.ClassLabels {
		if strings.TrimSpace(class) == "" || class == "CLASS_LABEL_UNSPECIFIED" {
			return errs.Internal("model %s returned an unspecified class label", info.ModelName)
		}
		if _, exists := classes[class]; exists {
			return errs.Internal("model %s returned duplicate class label %s", info.ModelName, class)
		}
		classes[class] = struct{}{}
	}

	if len(info.FeatureNames) == 0 {
		return errs.Internal("model %s returned no feature names", info.ModelName)
	}
	features := make(map[string]struct{}, len(info.FeatureNames))
	for _, feature := range info.FeatureNames {
		if strings.TrimSpace(feature) == "" {
			return errs.Internal("model %s returned an empty feature name", info.ModelName)
		}
		if _, exists := features[feature]; exists {
			return errs.Internal("model %s returned duplicate feature name %s", info.ModelName, feature)
		}
		features[feature] = struct{}{}
	}
	if int(info.ExpectedFeatureCount) != len(info.FeatureNames) {
		return errs.Internal("model %s expected %d features but reported %d names", info.ModelName, info.ExpectedFeatureCount, len(info.FeatureNames))
	}

	return nil
}

// trainingInfo maps the non-column ML metadata into the training_info JSONB.
func trainingInfo(info mlclient.ModelInfo) map[string]string {
	return map[string]string{
		"model_type":           info.ModelType,
		"training_data_cutoff": info.TrainingDataCutoff,
		"training_timestamp":   info.TrainingTimestamp,
		"prediction_policy":    info.PredictionPolicy,
		"available":            strconv.FormatBool(info.Available),
	}
}

// featureSchemaHash is the sha256 of the ordered feature names.
func featureSchemaHash(featureNames []string) string {
	sum := sha256.Sum256([]byte(strings.Join(featureNames, "\n")))
	return hex.EncodeToString(sum[:])
}

// normalizeTicker trims and uppercases the ticker.
func normalizeTicker(ticker string) string {
	return strings.ToUpper(strings.TrimSpace(ticker))
}
