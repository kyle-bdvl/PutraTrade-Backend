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
	"putra-trade/internal/auditlog"
	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// auditLogManager is the unexported consumer-side interface for the auditlog
// manager.
type auditLogManager interface {
	List(ctx context.Context, in auditlog.ListInput) ([]store.ActionLog, *string, error)
	Get(ctx context.Context, id uuid.UUID) (store.ActionLog, error)
}

// actionLogHandler serves the read-only action-log endpoints.
type actionLogHandler struct {
	logs auditLogManager
}

func newActionLogHandler(m auditLogManager) actionLogHandler {
	return actionLogHandler{logs: m}
}

// RegisterActionLogRoutes mounts the action-log routes on r. A nil manager
// registers nothing, so the routes stay absent when audit logs are unwired.
func RegisterActionLogRoutes(r chi.Router, m auditLogManager) {
	if m == nil {
		return
	}
	h := newActionLogHandler(m)
	r.Get("/action-logs", h.List)
	r.Get("/action-logs/{id}", h.Get)
}

// actionLogResponse is the unexported audit-log DTO.
type actionLogResponse struct {
	ID             uuid.UUID      `json:"id"`
	CorrelationID  uuid.UUID      `json:"correlation_id"`
	OccurredAt     time.Time      `json:"occurred_at"`
	ActorType      string         `json:"actor_type"`
	ActorID        *uuid.UUID     `json:"actor_id"`
	EventType      string         `json:"event_type"`
	EntityType     string         `json:"entity_type"`
	EntityID       *uuid.UUID     `json:"entity_id"`
	Summary        string         `json:"summary"`
	InputSnapshot  map[string]any `json:"input_snapshot"`
	OutputSnapshot map[string]any `json:"output_snapshot"`
}

// actionLogListResponse is the unexported action-log list DTO.
type actionLogListResponse struct {
	Items      []actionLogResponse `json:"items"`
	NextCursor *string             `json:"next_cursor"`
}

// List handles GET /api/v1/action-logs?entity_type&entity_id&event_type&from&to&limit&cursor.
func (h actionLogHandler) List(w http.ResponseWriter, r *http.Request) {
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

	var entityID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("entity_id")); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			failure.Respond(w, errs.Invalid("entity_id must be a valid UUID"))
			return
		}
		entityID = &parsed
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

	items, next, err := h.logs.List(r.Context(), auditlog.ListInput{
		EntityType: strings.TrimSpace(r.URL.Query().Get("entity_type")),
		EntityID:   entityID,
		EventType:  strings.TrimSpace(r.URL.Query().Get("event_type")),
		From:       from,
		To:         to,
		Cursor:     cursor,
		Limit:      request.QueryInt(r, "limit", 20),
	})
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, actionLogListResponse{Items: toActionLogResponses(items), NextCursor: next})
}

// Get handles GET /api/v1/action-logs/{id}.
func (h actionLogHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	row, err := h.logs.Get(r.Context(), id)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newActionLogResponse(row))
}

// newActionLogResponse converts an audit row into its DTO, normalizing nil
// snapshots to empty objects.
func newActionLogResponse(row store.ActionLog) actionLogResponse {
	input := row.InputSnapshot
	if input == nil {
		input = map[string]any{}
	}
	output := row.OutputSnapshot
	if output == nil {
		output = map[string]any{}
	}
	return actionLogResponse{
		ID:             row.ID,
		CorrelationID:  row.CorrelationID,
		OccurredAt:     row.OccurredAt,
		ActorType:      row.ActorType,
		ActorID:        row.ActorID,
		EventType:      row.EventType,
		EntityType:     row.EntityType,
		EntityID:       row.EntityID,
		Summary:        row.Summary,
		InputSnapshot:  input,
		OutputSnapshot: output,
	}
}

// toActionLogResponses normalizes nil slices into empty slices.
func toActionLogResponses(items []store.ActionLog) []actionLogResponse {
	out := make([]actionLogResponse, 0, len(items))
	for _, row := range items {
		out = append(out, newActionLogResponse(row))
	}
	return out
}
