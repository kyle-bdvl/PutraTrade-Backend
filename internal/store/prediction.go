package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"putra-trade/internal/store/database"
)

type Prediction struct {
	ID                         uuid.UUID
	InstrumentID               uuid.UUID
	ModelID                    uuid.UUID
	AsOfDate                   time.Time
	HorizonDays                int32
	PredictedClass             string
	RawTopClass                *string
	Probabilities              map[string]float64
	ConfidenceThresholdApplied *float64
	Features                   map[string]float64
	MLMetadata                 map[string]any
	ShapClass                  *string
	ShapBaseValue              *float64
	Source                     string
	RequestedBy                *uuid.UUID
	CreatedAt                  time.Time
}

type ShapValue struct {
	PredictionID uuid.UUID
	ShapClass    string
	FeatureKey   string
	ShapValue    float64
	FeatureValue *float64
	Rank         int16
}

type ListPredictionsFilter struct {
	Ticker string
	From   *time.Time
	To     *time.Time
	Cursor *Cursor
	Limit  int32
}

// Cursor is an opaque keyset pagination position: the ordering timestamp and
// the entity id that follow it.
type Cursor struct {
	At time.Time
	ID uuid.UUID
}

type CreateShapValueInput struct {
	ShapClass    string
	FeatureKey   string
	ShapValue    float64
	FeatureValue *float64
	Rank         int16
}

type CreatePredictionInput struct {
	InstrumentID               uuid.UUID
	ModelID                    uuid.UUID
	AsOfDate                   time.Time
	HorizonDays                int32
	PredictedClass             string
	RawTopClass                *string
	Probabilities              map[string]float64
	ConfidenceThresholdApplied *float64
	Features                   map[string]float64
	MLMetadata                 map[string]any
	ShapClass                  *string
	ShapBaseValue              *float64
	Source                     string
	RequestedBy                *uuid.UUID
	ShapValues                 []CreateShapValueInput
	ActionLog                  *ActionLogInput
}

func predictionRecord(p database.Prediction) Prediction {
	return Prediction{
		ID:                         p.ID,
		InstrumentID:               p.InstrumentID,
		ModelID:                    p.ModelID,
		AsOfDate:                   p.AsOfDate,
		HorizonDays:                p.HorizonDays,
		PredictedClass:             p.PredictedClass,
		RawTopClass:                p.RawTopClass,
		Probabilities:              float64Map(p.Probabilities),
		ConfidenceThresholdApplied: float64Pointer(p.ConfidenceThresholdApplied),
		Features:                   float64Map(p.Features),
		MLMetadata:                 objectMap(p.MlMetadata),
		ShapClass:                  p.ShapClass,
		ShapBaseValue:              float64Pointer(p.ShapBaseValue),
		Source:                     p.Source,
		RequestedBy:                uuidPointer(p.RequestedBy),
		CreatedAt:                  p.CreatedAt,
	}
}

func shapRecord(s database.PredictionShapValue) ShapValue {
	return ShapValue{
		PredictionID: s.PredictionID,
		ShapClass:    s.ShapClass,
		FeatureKey:   s.FeatureKey,
		ShapValue:    s.ShapValue,
		FeatureValue: float64Pointer(s.FeatureValue),
		Rank:         s.Rank,
	}
}

func (s *Store) CreatePrediction(ctx context.Context, in CreatePredictionInput) (Prediction, error) {
	var out database.Prediction
	err := s.ExecTx(ctx, func(q *database.Queries) error {
		p, err := q.CreatePrediction(ctx, database.CreatePredictionParams{
			InstrumentID:               in.InstrumentID,
			ModelID:                    in.ModelID,
			AsOfDate:                   in.AsOfDate,
			HorizonDays:                in.HorizonDays,
			PredictedClass:             in.PredictedClass,
			RawTopClass:                in.RawTopClass,
			Probabilities:              marshalFloat64Map(in.Probabilities),
			ConfidenceThresholdApplied: newFloat8(in.ConfidenceThresholdApplied),
			Features:                   marshalFloat64Map(in.Features),
			MlMetadata:                 marshalObject(in.MLMetadata),
			ShapClass:                  in.ShapClass,
			ShapBaseValue:              newFloat8(in.ShapBaseValue),
			Source:                     in.Source,
			RequestedBy:                uuidValue(in.RequestedBy),
		})
		if err != nil {
			return err
		}
		for _, sv := range in.ShapValues {
			if err := q.CreateShapValue(ctx, database.CreateShapValueParams{
				PredictionID: p.ID,
				ShapClass:    sv.ShapClass,
				FeatureKey:   sv.FeatureKey,
				ShapValue:    sv.ShapValue,
				FeatureValue: newFloat8(sv.FeatureValue),
				Rank:         sv.Rank,
			}); err != nil {
				return err
			}
		}
		if in.ActionLog != nil {
			log := *in.ActionLog
			if log.EntityID == nil {
				log.EntityID = &p.ID
			}
			if err := createActionLog(ctx, q, log); err != nil {
				return err
			}
		}
		out = p
		return nil
	})
	if err != nil {
		return Prediction{}, s.MapError(err)
	}
	return predictionRecord(out), nil
}

func (s *Store) Prediction(ctx context.Context, id uuid.UUID) (Prediction, error) {
	p, err := s.queries.GetPrediction(ctx, id)
	if err != nil {
		return Prediction{}, s.MapError(err)
	}
	return predictionRecord(p), nil
}

func (s *Store) PredictionByModelAndDate(ctx context.Context, modelID uuid.UUID, asOf time.Time) (Prediction, error) {
	p, err := s.queries.GetPredictionByModelAndDate(ctx, database.GetPredictionByModelAndDateParams{ModelID: modelID, AsOfDate: asOf})
	if err != nil {
		return Prediction{}, s.MapError(err)
	}
	return predictionRecord(p), nil
}

func (s *Store) Predictions(ctx context.Context, f ListPredictionsFilter) ([]Prediction, *string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	params := database.ListPredictionsParams{
		Ticker:   f.Ticker,
		FromDate: time.Time{},
		ToDate:   time.Time{},
		CursorAt: time.Time{},
		RowLimit: limit + 1,
	}
	if f.From != nil {
		params.FromDate = *f.From
	}
	if f.To != nil {
		params.ToDate = *f.To
	}
	if f.Cursor != nil {
		params.CursorAt = f.Cursor.At
		params.CursorID = f.Cursor.ID
	}
	rows, err := s.queries.ListPredictions(ctx, params)
	if err != nil {
		return nil, nil, s.MapError(err)
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		c := encodePredictionCursor(Cursor{At: last.AsOfDate, ID: last.ID})
		next = &c
	}
	out := make([]Prediction, 0, len(rows))
	for _, r := range rows {
		out = append(out, predictionRecord(r))
	}
	return out, next, nil
}

func (s *Store) LatestPredictionForInstrument(ctx context.Context, instrumentID uuid.UUID) (Prediction, error) {
	p, err := s.queries.GetLatestPredictionForInstrument(ctx, instrumentID)
	if err != nil {
		return Prediction{}, s.MapError(err)
	}
	return predictionRecord(p), nil
}

func (s *Store) ShapValues(ctx context.Context, predictionID uuid.UUID) ([]ShapValue, error) {
	rows, err := s.queries.ListShapValues(ctx, predictionID)
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]ShapValue, 0, len(rows))
	for _, r := range rows {
		out = append(out, shapRecord(r))
	}
	return out, nil
}

func marshalFloat64Map(m map[string]float64) json.RawMessage {
	if m == nil {
		return json.RawMessage(`{}`)
	}
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

func float64Map(raw json.RawMessage) map[string]float64 {
	out := map[string]float64{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func uuidPointer(id pgtype.UUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}
	v := uuid.UUID(id.Bytes)
	return &v
}

func encodePredictionCursor(c Cursor) string {
	raw := []byte(c.At.UTC().Format(time.RFC3339Nano) + "|" + c.ID.String())
	return base64.RawURLEncoding.EncodeToString(raw)
}
