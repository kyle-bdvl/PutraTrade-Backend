package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"putra-trade/internal/store/database"
)

// MLModel is the app-facing registered model domain record. It preserves model
// identity (name, version, classes, feature schema) exactly as registered.
type MLModel struct {
	ID                  uuid.UUID
	Name                string
	Version             string
	InstrumentID        uuid.UUID
	HorizonDays         int32
	Classes             []string
	ConfidenceThreshold *float64
	TargetDefinition    map[string]any
	TrainingInfo        map[string]string
	EvaluationInfo      map[string]any
	FeatureSchemaHash   string
	Status              string
	RegisteredAt        time.Time
}

// ModelFeature is the app-facing per-model feature definition. The formula is
// model-specific: the same key can mean different things for different models.
type ModelFeature struct {
	ModelID     uuid.UUID
	FeatureKey  string
	Ordinal     int32
	DisplayName string
	Category    string
	Formula     string
	GlossaryKey *string
}

// ListModelsFilter narrows the model registry query. An empty Status lists all
// statuses.
type ListModelsFilter struct {
	Status string
}

// CreateModelFeatureInput describes one ordered feature of a model.
type CreateModelFeatureInput struct {
	FeatureKey  string
	Ordinal     int32
	DisplayName string
	Category    string
	Formula     string
	GlossaryKey *string
}

// CreateModelInput is the input for the UpsertModel write mutation. It carries
// the model metadata, its ordered features and the audit row that must be
// written in the same transaction.
type CreateModelInput struct {
	Name                string
	Version             string
	InstrumentID        uuid.UUID
	HorizonDays         int32
	Classes             []string
	ConfidenceThreshold *float64
	TargetDefinition    map[string]any
	TrainingInfo        map[string]string
	EvaluationInfo      map[string]any
	FeatureSchemaHash   string
	Status              string
	Features            []CreateModelFeatureInput
	ActionLog           *ActionLogInput
}

// SetModelStatusInput is the input for the SetModelStatus write mutation. An
// optional audit row is written in the same transaction.
type SetModelStatusInput struct {
	ID        uuid.UUID
	Status    string
	ActionLog *ActionLogInput
}

// mlModelRecord converts the sqlc model into the app-facing model domain.
func mlModelRecord(m database.MlModel) MLModel {
	classes := m.Classes
	if classes == nil {
		classes = []string{}
	}
	return MLModel{
		ID:                  m.ID,
		Name:                m.Name,
		Version:             m.Version,
		InstrumentID:        m.InstrumentID,
		HorizonDays:         m.HorizonDays,
		Classes:             classes,
		ConfidenceThreshold: float64Pointer(m.ConfidenceThreshold),
		TargetDefinition:    objectMap(m.TargetDefinition),
		TrainingInfo:        stringMap(m.TrainingInfo),
		EvaluationInfo:      objectMap(m.EvaluationInfo),
		FeatureSchemaHash:   m.FeatureSchemaHash,
		Status:              m.Status,
		RegisteredAt:        m.RegisteredAt,
	}
}

// modelFeatureRecord converts the sqlc model feature into the app-facing
// feature domain.
func modelFeatureRecord(f database.ModelFeature) ModelFeature {
	return ModelFeature{
		ModelID:     f.ModelID,
		FeatureKey:  f.FeatureKey,
		Ordinal:     f.Ordinal,
		DisplayName: f.DisplayName,
		Category:    f.Category,
		Formula:     f.Formula,
		GlossaryKey: f.GlossaryKey,
	}
}

// UpsertModel writes a model and its ordered feature definitions. The model
// upsert preserves the existing status (promotion is an explicit admin action),
// and the audit row is written in the same transaction.
func (s *Store) UpsertModel(ctx context.Context, in CreateModelInput) (MLModel, error) {
	var out database.MlModel

	err := s.ExecTx(ctx, func(q *database.Queries) error {
		// CreateModel always inserts as 'staging' (see db/queries/ml_models.sql);
		// promotion to 'active' happens only via SetModelStatus. in.Status is
		// preserved on conflict and otherwise ignored.
		model, err := q.CreateModel(ctx, database.CreateModelParams{
			Name:                in.Name,
			Version:             in.Version,
			InstrumentID:        in.InstrumentID,
			HorizonDays:         in.HorizonDays,
			Classes:             in.Classes,
			ConfidenceThreshold: newFloat8(in.ConfidenceThreshold),
			TargetDefinition:    marshalObject(in.TargetDefinition),
			TrainingInfo:        marshalStringMap(in.TrainingInfo),
			EvaluationInfo:      marshalObject(in.EvaluationInfo),
			FeatureSchemaHash:   in.FeatureSchemaHash,
		})
		if err != nil {
			return err
		}

		if err := q.DeleteModelFeatures(ctx, model.ID); err != nil {
			return err
		}
		for _, f := range in.Features {
			if err := q.CreateModelFeature(ctx, database.CreateModelFeatureParams{
				ModelID:     model.ID,
				FeatureKey:  f.FeatureKey,
				Ordinal:     f.Ordinal,
				DisplayName: f.DisplayName,
				Category:    f.Category,
				Formula:     f.Formula,
				GlossaryKey: f.GlossaryKey,
			}); err != nil {
				return err
			}
		}

		if in.ActionLog != nil {
			log := *in.ActionLog
			if log.EntityID == nil {
				log.EntityID = &model.ID
			}
			if err := createActionLog(ctx, q, log); err != nil {
				return err
			}
		}

		out = model
		return nil
	})
	if err != nil {
		return MLModel{}, s.MapError(err)
	}
	return mlModelRecord(out), nil
}

// Models returns registered models, optionally filtered by status.
func (s *Store) Models(ctx context.Context, in ListModelsFilter) ([]MLModel, error) {
	models, err := s.queries.ListModels(ctx, in.Status)
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]MLModel, 0, len(models))
	for _, m := range models {
		out = append(out, mlModelRecord(m))
	}
	return out, nil
}

// Model returns a registered model together with its ordered feature
// definitions. Store getters carry no "Get" prefix.
func (s *Store) Model(ctx context.Context, id uuid.UUID) (MLModel, []ModelFeature, error) {
	model, err := s.queries.GetModel(ctx, id)
	if err != nil {
		return MLModel{}, nil, s.MapError(err)
	}
	features, err := s.modelFeatures(ctx, model.ID)
	if err != nil {
		return MLModel{}, nil, err
	}
	return mlModelRecord(model), features, nil
}

// ActiveModelForInstrument returns the active model for an instrument together
// with its ordered feature definitions.
func (s *Store) ActiveModelForInstrument(ctx context.Context, instrumentID uuid.UUID) (MLModel, []ModelFeature, error) {
	model, err := s.queries.GetActiveModelForInstrument(ctx, database.GetActiveModelForInstrumentParams{
		InstrumentID: instrumentID,
		HorizonDays:  pgtype.Int4{}, // NULL = newest active across horizons (legacy behavior)
	})
	if err != nil {
		return MLModel{}, nil, s.MapError(err)
	}
	features, err := s.modelFeatures(ctx, model.ID)
	if err != nil {
		return MLModel{}, nil, err
	}
	return mlModelRecord(model), features, nil
}

// SetModelStatus changes a model's status. Activating a model retires any other
// active model for the same instrument and horizon inside the same transaction.
func (s *Store) SetModelStatus(ctx context.Context, in SetModelStatusInput) (MLModel, error) {
	var out database.MlModel

	err := s.ExecTx(ctx, func(q *database.Queries) error {
		current, err := q.GetModel(ctx, in.ID)
		if err != nil {
			return err
		}

		if in.Status == "active" {
			if err := q.RetireActiveModels(ctx, database.RetireActiveModelsParams{
				InstrumentID: current.InstrumentID,
				HorizonDays:  current.HorizonDays,
				ID:           current.ID,
			}); err != nil {
				return err
			}
		}

		if err := q.SetModelStatus(ctx, database.SetModelStatusParams{
			Status: in.Status,
			ID:     in.ID,
		}); err != nil {
			return err
		}

		updated, err := q.GetModel(ctx, in.ID)
		if err != nil {
			return err
		}

		if in.ActionLog != nil {
			log := *in.ActionLog
			if log.EntityID == nil {
				log.EntityID = &in.ID
			}
			if err := createActionLog(ctx, q, log); err != nil {
				return err
			}
		}

		out = updated
		return nil
	})
	if err != nil {
		return MLModel{}, s.MapError(err)
	}
	return mlModelRecord(out), nil
}

// modelFeatures loads the ordered feature definitions of a model.
func (s *Store) modelFeatures(ctx context.Context, modelID uuid.UUID) ([]ModelFeature, error) {
	features, err := s.queries.ListModelFeatures(ctx, modelID)
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]ModelFeature, 0, len(features))
	for _, f := range features {
		out = append(out, modelFeatureRecord(f))
	}
	return out, nil
}

// float64Pointer converts a nullable pgtype.Float8 into a *float64.
func float64Pointer(f pgtype.Float8) *float64 {
	if !f.Valid {
		return nil
	}
	v := f.Float64
	return &v
}

// newFloat8 builds a nullable pgtype.Float8 from a *float64.
func newFloat8(f *float64) pgtype.Float8 {
	if f == nil {
		return pgtype.Float8{}
	}
	return pgtype.Float8{Float64: *f, Valid: true}
}
