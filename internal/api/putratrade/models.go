package putratrade

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/api/failure"
	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// modelHandler serves the Phase 2 ML model registry endpoints.
type modelHandler struct {
	models modelManager
}

// newModelHandler returns a new model handler wired to the model manager.
func newModelHandler(m modelManager) modelHandler {
	return modelHandler{models: m}
}

// modelFeatureResponse is the unexported model feature DTO.
type modelFeatureResponse struct {
	FeatureKey  string  `json:"feature_key"`
	Ordinal     int32   `json:"ordinal"`
	DisplayName string  `json:"display_name"`
	Category    string  `json:"category"`
	Formula     string  `json:"formula"`
	GlossaryKey *string `json:"glossary_key"`
}

// modelResponse is the unexported model DTO. Detail responses include the
// ordered features and their formulas.
type modelResponse struct {
	ID                  uuid.UUID              `json:"id"`
	Name                string                 `json:"name"`
	Version             string                 `json:"version"`
	InstrumentID        uuid.UUID              `json:"instrument_id"`
	HorizonDays         int32                  `json:"horizon_days"`
	Classes             []string               `json:"classes"`
	ConfidenceThreshold *float64               `json:"confidence_threshold"`
	TargetDefinition    map[string]any         `json:"target_definition"`
	TrainingInfo        map[string]string      `json:"training_info"`
	EvaluationInfo      map[string]any         `json:"evaluation_info"`
	FeatureSchemaHash   string                 `json:"feature_schema_hash"`
	Status              string                 `json:"status"`
	RegisteredAt        time.Time              `json:"registered_at"`
	Features            []modelFeatureResponse `json:"features"`
}

// modelListResponse is the unexported model list DTO.
type modelListResponse struct {
	Items      []modelResponse `json:"items"`
	NextCursor *string         `json:"next_cursor"`
}

// List handles GET /api/v1/models.
func (h modelHandler) List(w http.ResponseWriter, r *http.Request) {
	models, err := h.models.ListModels(r.Context())
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, modelListResponse{Items: toModelResponses(models), NextCursor: nil})
}

// Get handles GET /api/v1/models/{id}.
func (h modelHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	model, features, err := h.models.Model(r.Context(), id)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newModelDetailResponse(model, features))
}

// Sync handles POST /api/v1/models/sync. It is admin-only.
func (h modelHandler) Sync(w http.ResponseWriter, r *http.Request) {
	models, err := h.models.SyncFromMLServer(r.Context())
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, modelListResponse{Items: toModelResponses(models), NextCursor: nil})
}

// Activate handles POST /api/v1/models/{id}/activate. It is admin-only.
func (h modelHandler) Activate(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	model, err := h.models.ActivateModel(r.Context(), id)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newModelResponse(model))
}

// ActiveForTicker handles GET /api/v1/instruments/{ticker}/model.
func (h modelHandler) ActiveForTicker(w http.ResponseWriter, r *http.Request) {
	ticker, err := request.Ticker(r, "ticker")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	model, features, err := h.models.ActiveModelForTicker(r.Context(), ticker)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newModelDetailResponse(model, features))
}

// AdminOnly returns chi-compatible middleware that requires the authenticated
// user to have the admin role.
func AdminOnly(users authManager) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			userID := UserFrom(r.Context())
			if userID == uuid.Nil {
				failure.Respond(w, errs.Unauthorized("authentication required"))
				return
			}
			user, err := users.Me(r.Context(), userID)
			if err != nil {
				failure.Respond(w, err)
				return
			}
			if user.Role != "admin" {
				failure.Respond(w, errs.Forbidden("admin role required"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// newModelResponse converts a store model into the model DTO.
func newModelResponse(m store.MLModel) modelResponse {
	classes := m.Classes
	if classes == nil {
		classes = []string{}
	}
	target := m.TargetDefinition
	if target == nil {
		target = map[string]any{}
	}
	training := m.TrainingInfo
	if training == nil {
		training = map[string]string{}
	}
	evaluation := m.EvaluationInfo
	if evaluation == nil {
		evaluation = map[string]any{}
	}

	return modelResponse{
		ID:                  m.ID,
		Name:                m.Name,
		Version:             m.Version,
		InstrumentID:        m.InstrumentID,
		HorizonDays:         m.HorizonDays,
		Classes:             classes,
		ConfidenceThreshold: m.ConfidenceThreshold,
		TargetDefinition:    target,
		TrainingInfo:        training,
		EvaluationInfo:      evaluation,
		FeatureSchemaHash:   m.FeatureSchemaHash,
		Status:              m.Status,
		RegisteredAt:        m.RegisteredAt,
		Features:            []modelFeatureResponse{},
	}
}

// newModelDetailResponse converts a store model plus its ordered features.
func newModelDetailResponse(m store.MLModel, features []store.ModelFeature) modelResponse {
	out := newModelResponse(m)
	out.Features = toModelFeatureResponses(features)
	return out
}

// toModelResponses normalizes nil slices into empty slices.
func toModelResponses(models []store.MLModel) []modelResponse {
	out := make([]modelResponse, 0, len(models))
	for _, m := range models {
		out = append(out, newModelResponse(m))
	}
	return out
}

// toModelFeatureResponses normalizes nil slices into empty slices.
func toModelFeatureResponses(features []store.ModelFeature) []modelFeatureResponse {
	out := make([]modelFeatureResponse, 0, len(features))
	for _, f := range features {
		out = append(out, modelFeatureResponse{
			FeatureKey:  f.FeatureKey,
			Ordinal:     f.Ordinal,
			DisplayName: f.DisplayName,
			Category:    f.Category,
			Formula:     f.Formula,
			GlossaryKey: f.GlossaryKey,
		})
	}
	return out
}
