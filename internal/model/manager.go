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

var (
	errInvalidModelInfo  = errs.Internal("model: invalid info from ML server")
	errModelNotAvailable = errs.Invalid("model: not available for activation")
	errNotFound          = errs.NotFound("model not found")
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

// Config carries the optional model registry settings. A zero Config selects
// the documented defaults.
type Config struct {
	// Logger is the structured logger used for unknown features and skipped
	// tickers (default slog.Default()).
	Logger *slog.Logger
}

// Manager owns the ML model registry.
type Manager struct {
	models      modelStore
	instruments instrumentReader
	catalog     modelCatalog
	logger      *slog.Logger
}

// New returns a new model registry manager.
func New(models modelStore, instruments instrumentReader, catalog modelCatalog, cfg Config) *Manager {
	m := &Manager{
		models:      models,
		instruments: instruments,
		catalog:     catalog,
		logger:      slog.Default(),
	}
	if cfg.Logger != nil {
		m.logger = cfg.Logger
	}
	return m
}

// SyncFromMLServer reads the tickers known to the ML server, fetches each
// model's full schema, validates it and upserts the registry. New models are
// always stored as staging; promotion is an explicit admin call.
func (m *Manager) SyncFromMLServer(ctx context.Context) ([]store.MLModel, error) {
	tickers, err := m.catalog.ListModels(ctx)
	if err != nil {
		return nil, fmt.Errorf("list models from ML server: %w", err)
	}

	sort.Strings(tickers)

	synced := make([]store.MLModel, 0, len(tickers))
	for _, rawTicker := range tickers {
		requestTicker := normalizeTicker(rawTicker)

		info, err := m.catalog.GetModelInfo(ctx, requestTicker)
		if err != nil {
			return nil, fmt.Errorf("get model info for %s: %w", requestTicker, err)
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
			if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
				// Handled locally: the model is skipped, the error is not returned.
				m.logger.WarnContext(ctx, "skipping ml model for unknown instrument", "ticker", ticker, "model", info.ModelName)
				continue
			}
			return nil, fmt.Errorf("find instrument %s: %w", ticker, err)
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
			return nil, fmt.Errorf("upsert model %s: %w", info.ModelName, err)
		}
		synced = append(synced, model)
	}

	return synced, nil
}

// ListModels returns every registered model.
func (m *Manager) ListModels(ctx context.Context) ([]store.MLModel, error) {
	models, err := m.models.Models(ctx, store.ListModelsFilter{})
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	return models, nil
}

// Model returns a registered model and its ordered feature definitions.
func (m *Manager) Model(ctx context.Context, id uuid.UUID) (store.MLModel, []store.ModelFeature, error) {
	model, features, err := m.models.Model(ctx, id)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return store.MLModel{}, nil, fmt.Errorf("get model %s: %w: %w", id, errNotFound, err)
		}
		return store.MLModel{}, nil, fmt.Errorf("get model %s: %w", id, err)
	}
	return model, features, nil
}

// ActiveModelForTicker returns the active model registered for the ticker.
func (m *Manager) ActiveModelForTicker(ctx context.Context, ticker string) (store.MLModel, []store.ModelFeature, error) {
	normalized := normalizeTicker(ticker)
	instrument, err := m.instruments.InstrumentByTicker(ctx, normalized)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return store.MLModel{}, nil, fmt.Errorf("find instrument %s: %w: %w", normalized, errNotFound, err)
		}
		return store.MLModel{}, nil, fmt.Errorf("find instrument %s: %w", normalized, err)
	}
	model, features, err := m.models.ActiveModelForInstrument(ctx, instrument.ID)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return store.MLModel{}, nil, fmt.Errorf("get active model for %s: %w: %w", normalized, errNotFound, err)
		}
		return store.MLModel{}, nil, fmt.Errorf("get active model for %s: %w", normalized, err)
	}
	return model, features, nil
}

// ActivateModel promotes a staging or retired model to active. Activation is
// refused for models the ML server marked unavailable.
func (m *Manager) ActivateModel(ctx context.Context, id uuid.UUID) (store.MLModel, error) {
	model, _, err := m.models.Model(ctx, id)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return store.MLModel{}, fmt.Errorf("get model %s: %w: %w", id, errNotFound, err)
		}
		return store.MLModel{}, fmt.Errorf("get model %s: %w", id, err)
	}
	if model.Status == "active" {
		return model, nil
	}
	if model.TrainingInfo["available"] != strconv.FormatBool(true) {
		return store.MLModel{}, fmt.Errorf("model %s version %s is not available for activation: %w", model.Name, model.Version, errModelNotAvailable)
	}

	activated, err := m.models.SetModelStatus(ctx, store.SetModelStatusInput{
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
	if err != nil {
		return store.MLModel{}, fmt.Errorf("activate model %s: %w", id, err)
	}
	return activated, nil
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
		return fmt.Errorf("ml server returned a model without a ticker: %w", errInvalidModelInfo)
	}
	if strings.TrimSpace(info.ModelName) == "" {
		return fmt.Errorf("ml server returned a model without a name: %w", errInvalidModelInfo)
	}
	if strings.TrimSpace(info.ModelVersion) == "" {
		return fmt.Errorf("ml server returned a model without a version: %w", errInvalidModelInfo)
	}
	if info.PredictionHorizon <= 0 {
		return fmt.Errorf("model %s returned an invalid prediction horizon: %w", info.ModelName, errInvalidModelInfo)
	}

	if len(info.ClassLabels) == 0 {
		return fmt.Errorf("model %s returned no class labels: %w", info.ModelName, errInvalidModelInfo)
	}
	classes := make(map[string]struct{}, len(info.ClassLabels))
	for _, class := range info.ClassLabels {
		if strings.TrimSpace(class) == "" || class == "CLASS_LABEL_UNSPECIFIED" {
			return fmt.Errorf("model %s returned an unspecified class label: %w", info.ModelName, errInvalidModelInfo)
		}
		if _, exists := classes[class]; exists {
			return fmt.Errorf("model %s returned duplicate class label %s: %w", info.ModelName, class, errInvalidModelInfo)
		}
		classes[class] = struct{}{}
	}

	if len(info.FeatureNames) == 0 {
		return fmt.Errorf("model %s returned no feature names: %w", info.ModelName, errInvalidModelInfo)
	}
	features := make(map[string]struct{}, len(info.FeatureNames))
	for _, feature := range info.FeatureNames {
		if strings.TrimSpace(feature) == "" {
			return fmt.Errorf("model %s returned an empty feature name: %w", info.ModelName, errInvalidModelInfo)
		}
		if _, exists := features[feature]; exists {
			return fmt.Errorf("model %s returned duplicate feature name %s: %w", info.ModelName, feature, errInvalidModelInfo)
		}
		features[feature] = struct{}{}
	}
	if int(info.ExpectedFeatureCount) != len(info.FeatureNames) {
		return fmt.Errorf("model %s expected %d features but reported %d names: %w", info.ModelName, info.ExpectedFeatureCount, len(info.FeatureNames), errInvalidModelInfo)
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
