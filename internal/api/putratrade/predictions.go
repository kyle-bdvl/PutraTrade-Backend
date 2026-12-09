package putratrade

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/api/failure"
	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
	"putra-trade/internal/prediction"
	"putra-trade/internal/store"
)

// predictionManager is the unexported consumer-side interface for the
// prediction manager.
type predictionManager interface {
	Predict(ctx context.Context, in prediction.PredictInput) (prediction.Detail, error)
	Prediction(ctx context.Context, id uuid.UUID) (prediction.Detail, error)
	Predictions(ctx context.Context, in prediction.ListInput) ([]prediction.Detail, *string, error)
	LatestForTicker(ctx context.Context, ticker string) (prediction.Detail, error)
	Shap(ctx context.Context, id uuid.UUID, topN int) ([]store.ShapValue, error)
}

// predictionHandler serves the Phase 3 prediction endpoints.
type predictionHandler struct {
	predictions predictionManager
}

// newPredictionHandler returns a new prediction handler wired to the manager.
func newPredictionHandler(m predictionManager) predictionHandler {
	return predictionHandler{predictions: m}
}

// RegisterPredictionRoutes mounts the prediction routes on r. A nil manager
// registers nothing, so the routes stay absent when predictions are unwired.
// createRateLimit, when given, wraps POST /predictions only (strict
// per-user limit, SKILL 8.2); the GET routes are never limited.
func RegisterPredictionRoutes(r chi.Router, m predictionManager, createRateLimit ...func(http.Handler) http.Handler) {
	if m == nil {
		return
	}
	h := newPredictionHandler(m)
	if len(createRateLimit) > 0 && createRateLimit[0] != nil {
		r.With(createRateLimit[0]).Post("/predictions", h.Create)
	} else {
		r.Post("/predictions", h.Create)
	}
	r.Get("/predictions", h.List)
	r.Get("/predictions/{id}", h.Get)
	r.Get("/predictions/{id}/shap", h.Shap)
	r.Get("/instruments/{ticker}/predictions/latest", h.Latest)
}

// createPredictionRequest is the unexported POST /predictions body DTO.
type createPredictionRequest struct {
	Ticker   string `json:"ticker"`
	AsOfDate string `json:"as_of_date"`
}

// predictionModelResponse is the model reference inside a prediction DTO.
type predictionModelResponse struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Version string    `json:"version"`
}

// shapContributionResponse is one ranked SHAP contribution DTO.
type shapContributionResponse struct {
	Feature      string   `json:"feature"`
	DisplayName  string   `json:"display_name"`
	ShapValue    float64  `json:"shap_value"`
	FeatureValue *float64 `json:"feature_value"`
	Rank         int16    `json:"rank"`
}

// shapBlockResponse is the class-specific SHAP block of a prediction DTO.
type shapBlockResponse struct {
	Class         string                     `json:"class"`
	BaseValue     *float64                   `json:"base_value"`
	Contributions []shapContributionResponse `json:"contributions"`
}

// predictionResponse is the unexported prediction DTO. It contains only ML
// evidence, never news (P3).
type predictionResponse struct {
	ID                         uuid.UUID               `json:"id"`
	Ticker                     string                  `json:"ticker"`
	AsOfDate                   string                  `json:"as_of_date"`
	HorizonDays                int32                   `json:"horizon_days"`
	PredictedClass             string                  `json:"predicted_class"`
	RawTopClass                *string                 `json:"raw_top_class"`
	Probabilities              map[string]float64      `json:"probabilities"`
	ConfidenceThresholdApplied *float64                `json:"confidence_threshold_applied"`
	Model                      predictionModelResponse `json:"model"`
	Shap                       shapBlockResponse       `json:"shap"`
	CreatedAt                  time.Time               `json:"created_at"`
}

// predictionListResponse is the unexported prediction list DTO.
type predictionListResponse struct {
	Items      []predictionResponse `json:"items"`
	NextCursor *string              `json:"next_cursor"`
}

// shapDetailResponse is the unexported GET /predictions/{id}/shap DTO.
type shapDetailResponse struct {
	PredictionID  uuid.UUID                  `json:"prediction_id"`
	Class         string                     `json:"class"`
	BaseValue     *float64                   `json:"base_value"`
	Contributions []shapContributionResponse `json:"contributions"`
}

// Create handles POST /api/v1/predictions. It is idempotent per
// (model, as_of_date).
func (h predictionHandler) Create(w http.ResponseWriter, r *http.Request) {
	var body createPredictionRequest
	if err := request.Decode(r, &body); err != nil {
		failure.Respond(w, err)
		return
	}

	asOf, err := optionalBodyDate(body.AsOfDate)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	var requestedBy *uuid.UUID
	if userID := UserFrom(r.Context()); userID != uuid.Nil {
		requestedBy = &userID
	}

	detail, err := h.predictions.Predict(r.Context(), prediction.PredictInput{
		Ticker:      strings.ToUpper(strings.TrimSpace(body.Ticker)),
		AsOfDate:    asOf,
		RequestedBy: requestedBy,
		Source:      "api",
	})
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newPredictionResponse(detail))
}

// List handles GET /api/v1/predictions?ticker&from&to&limit&cursor.
func (h predictionHandler) List(w http.ResponseWriter, r *http.Request) {
	from, err := optionalQueryDate(r, "from")
	if err != nil {
		failure.Respond(w, err)
		return
	}
	to, err := optionalQueryDate(r, "to")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	var cursor *store.Cursor
	if encoded := r.URL.Query().Get("cursor"); encoded != "" {
		decoded, err := request.DecodeCursor(encoded)
		if err != nil {
			failure.Respond(w, err)
			return
		}
		cursor = &store.Cursor{At: decoded.At, ID: decoded.ID}
	}

	items, next, err := h.predictions.Predictions(r.Context(), prediction.ListInput{
		Ticker: strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("ticker"))),
		From:   from,
		To:     to,
		Cursor: cursor,
		Limit:  request.QueryInt(r, "limit", 20),
	})
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, predictionListResponse{Items: toPredictionResponses(items), NextCursor: next})
}

// Get handles GET /api/v1/predictions/{id}.
func (h predictionHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	detail, err := h.predictions.Prediction(r.Context(), id)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newPredictionResponse(detail))
}

// Shap handles GET /api/v1/predictions/{id}/shap?top_n.
func (h predictionHandler) Shap(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	topN := request.QueryInt(r, "top_n", 0)
	if _, present := r.URL.Query()["top_n"]; present && topN == 0 && r.URL.Query().Get("top_n") != "0" && r.URL.Query().Get("top_n") != "" {
		// QueryInt falls back to the default on unparsable input; an
		// explicit non-numeric top_n is a client error.
		failure.Respond(w, errs.Invalid("top_n must be an integer"))
		return
	}

	detail, err := h.predictions.Prediction(r.Context(), id)
	if err != nil {
		failure.Respond(w, err)
		return
	}
	rows, err := h.predictions.Shap(r.Context(), id, topN)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newShapDetailResponse(detail, rows))
}

// Latest handles GET /api/v1/instruments/{ticker}/predictions/latest.
func (h predictionHandler) Latest(w http.ResponseWriter, r *http.Request) {
	ticker, err := request.Ticker(r, "ticker")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	detail, err := h.predictions.LatestForTicker(r.Context(), ticker)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newPredictionResponse(detail))
}

// newPredictionResponse converts an enriched prediction into the prediction
// DTO, normalizing nil maps and slices to empty ones.
func newPredictionResponse(d prediction.Detail) predictionResponse {
	p := d.Prediction

	probabilities := p.Probabilities
	if probabilities == nil {
		probabilities = map[string]float64{}
	}

	class := p.PredictedClass
	if p.ShapClass != nil {
		class = *p.ShapClass
	}

	return predictionResponse{
		ID:                         p.ID,
		Ticker:                     d.Ticker,
		AsOfDate:                   p.AsOfDate.Format("2006-01-02"),
		HorizonDays:                p.HorizonDays,
		PredictedClass:             p.PredictedClass,
		RawTopClass:                p.RawTopClass,
		Probabilities:              probabilities,
		ConfidenceThresholdApplied: p.ConfidenceThresholdApplied,
		Model: predictionModelResponse{
			ID:      d.Model.ID,
			Name:    d.Model.Name,
			Version: d.Model.Version,
		},
		Shap: shapBlockResponse{
			Class:         class,
			BaseValue:     p.ShapBaseValue,
			Contributions: toShapContributionResponses(d.Shap, d.ModelFeatures),
		},
		CreatedAt: p.CreatedAt,
	}
}

// newShapDetailResponse converts the SHAP rows of a prediction into its DTO.
func newShapDetailResponse(d prediction.Detail, rows []store.ShapValue) shapDetailResponse {
	p := d.Prediction
	class := p.PredictedClass
	if p.ShapClass != nil {
		class = *p.ShapClass
	}
	return shapDetailResponse{
		PredictionID:  p.ID,
		Class:         class,
		BaseValue:     p.ShapBaseValue,
		Contributions: toShapContributionResponses(rows, d.ModelFeatures),
	}
}

// toPredictionResponses normalizes nil slices into empty slices.
func toPredictionResponses(items []prediction.Detail) []predictionResponse {
	out := make([]predictionResponse, 0, len(items))
	for _, d := range items {
		out = append(out, newPredictionResponse(d))
	}
	return out
}

// toShapContributionResponses maps SHAP rows to DTOs with the producing
// model's display names, normalizing nil slices to empty ones.
func toShapContributionResponses(rows []store.ShapValue, features []store.ModelFeature) []shapContributionResponse {
	displayNames := make(map[string]string, len(features))
	for _, f := range features {
		displayNames[f.FeatureKey] = f.DisplayName
	}

	out := make([]shapContributionResponse, 0, len(rows))
	for _, row := range rows {
		name := displayNames[row.FeatureKey]
		if name == "" {
			name = row.FeatureKey
		}
		out = append(out, shapContributionResponse{
			Feature:      row.FeatureKey,
			DisplayName:  name,
			ShapValue:    row.ShapValue,
			FeatureValue: row.FeatureValue,
			Rank:         row.Rank,
		})
	}
	return out
}

// optionalBodyDate parses an optional YYYY-MM-DD body date (zero when empty).
func optionalBodyDate(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, errs.Invalid("as_of_date must be a date formatted as YYYY-MM-DD")
	}
	return parsed, nil
}

// optionalQueryDate parses an optional YYYY-MM-DD query parameter (nil when
// absent or empty).
func optionalQueryDate(r *http.Request, key string) (*time.Time, error) {
	value := strings.TrimSpace(r.URL.Query().Get(key))
	if value == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, errs.Invalid("%s must be a date formatted as YYYY-MM-DD", key)
	}
	return &parsed, nil
}
