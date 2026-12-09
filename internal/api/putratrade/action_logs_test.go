package putratrade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/auditlog"
	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// mockAuditLogManager is a scripted auditlog manager with fn fields.
type mockAuditLogManager struct {
	listFn func(ctx context.Context, in auditlog.ListInput) ([]store.ActionLog, *string, error)
	getFn  func(ctx context.Context, id uuid.UUID) (store.ActionLog, error)
	last   auditlog.ListInput
}

func (m *mockAuditLogManager) List(ctx context.Context, in auditlog.ListInput) ([]store.ActionLog, *string, error) {
	m.last = in
	if m.listFn != nil {
		return m.listFn(ctx, in)
	}
	next := "next-cursor"
	return []store.ActionLog{sampleActionLog()}, &next, nil
}

func (m *mockAuditLogManager) Get(ctx context.Context, id uuid.UUID) (store.ActionLog, error) {
	if m.getFn != nil {
		return m.getFn(ctx, id)
	}
	return sampleActionLog(), nil
}

func sampleActionLog() store.ActionLog {
	actorID := uuid.New()
	return store.ActionLog{
		ID:             uuid.New(),
		CorrelationID:  uuid.New(),
		OccurredAt:     time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		ActorType:      "user",
		ActorID:        &actorID,
		EventType:      "prediction.created",
		EntityType:     "prediction",
		Summary:        "created prediction UP for 1155.KL",
		InputSnapshot:  map[string]any{"ticker": "1155.KL"},
		OutputSnapshot: map[string]any{"predicted_class": "UP"},
	}
}

func actionLogRouter(m auditLogManager) http.Handler {
	r := chi.NewRouter()
	RegisterActionLogRoutes(r, m)
	return r
}

func TestActionLogListHappyPathAndCursorPassthrough(t *testing.T) {
	mock := &mockAuditLogManager{}
	entityID := uuid.New()
	rec := httptest.NewRecorder()
	url := "/action-logs?entity_type=prediction&entity_id=" + entityID.String() + "&event_type=prediction.created&from=2026-11-01&to=2026-11-30&limit=5"
	actionLogRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data actionLogListResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.NextCursor == nil || *body.Data.NextCursor != "next-cursor" || len(body.Data.Items) != 1 {
		t.Errorf("list = %+v", body.Data)
	}
	if mock.last.EntityType != "prediction" || mock.last.EventType != "prediction.created" || mock.last.EntityID == nil || *mock.last.EntityID != entityID || mock.last.Limit != 5 {
		t.Errorf("manager input = %+v", mock.last)
	}
	if mock.last.From == nil || mock.last.From.Format("2006-01-02") != "2026-11-01" || mock.last.To == nil || mock.last.To.Format("2006-01-02") != "2026-11-30" {
		t.Errorf("manager dates = %v / %v", mock.last.From, mock.last.To)
	}
}

func TestActionLogListRejectsBadUUIDAndDate(t *testing.T) {
	for _, url := range []string{
		"/action-logs?entity_id=not-a-uuid",
		"/action-logs?from=20-11-2026",
		"/action-logs?to=2026/11/20",
		"/action-logs?cursor=garbage",
	} {
		rec := httptest.NewRecorder()
		actionLogRouter(&mockAuditLogManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400; body=%s", url, rec.Code, rec.Body.String())
		}
	}
}

func TestActionLogGetHappyAndNotFound(t *testing.T) {
	rec := httptest.NewRecorder()
	actionLogRouter(&mockAuditLogManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/action-logs/"+uuid.NewString(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data actionLogResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.EventType != "prediction.created" || body.Data.InputSnapshot["ticker"] != "1155.KL" {
		t.Errorf("data = %+v", body.Data)
	}

	rec = httptest.NewRecorder()
	actionLogRouter(&mockAuditLogManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/action-logs/not-a-uuid", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid id status = %d, want 400", rec.Code)
	}

	mock := &mockAuditLogManager{getFn: func(context.Context, uuid.UUID) (store.ActionLog, error) {
		return store.ActionLog{}, errs.NotFound("action log not found")
	}}
	rec = httptest.NewRecorder()
	actionLogRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/action-logs/"+uuid.NewString(), nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing status = %d, want 404", rec.Code)
	}
}

func TestActionLogNormalizesNilSnapshots(t *testing.T) {
	row := sampleActionLog()
	row.InputSnapshot = nil
	row.OutputSnapshot = nil
	mock := &mockAuditLogManager{getFn: func(context.Context, uuid.UUID) (store.ActionLog, error) { return row, nil }}
	rec := httptest.NewRecorder()
	actionLogRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/action-logs/"+uuid.NewString(), nil))

	var body struct {
		Data actionLogResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.InputSnapshot == nil || body.Data.OutputSnapshot == nil {
		t.Errorf("nil snapshots must normalize to empty: %+v", body.Data)
	}
}
