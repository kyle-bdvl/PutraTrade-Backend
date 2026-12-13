package auditlog

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

var _ auditlogStore = (*store.Store)(nil)

// mockStore is a scripted auditlogStore with fn fields.
type mockStore struct {
	actionLogFn func(ctx context.Context, id uuid.UUID) (store.ActionLog, error)
	listFn      func(ctx context.Context, f store.ListActionLogsFilter) ([]store.ActionLog, *string, error)
	writeFn     func(ctx context.Context, in store.ActionLogInput) error

	lastFilter store.ListActionLogsFilter
	inputs     []store.ActionLogInput
}

func (s *mockStore) ActionLog(ctx context.Context, id uuid.UUID) (store.ActionLog, error) {
	if s.actionLogFn != nil {
		return s.actionLogFn(ctx, id)
	}
	return store.ActionLog{}, errs.NotFound("action log not found")
}

func (s *mockStore) ActionLogs(ctx context.Context, f store.ListActionLogsFilter) ([]store.ActionLog, *string, error) {
	s.lastFilter = f
	if s.listFn != nil {
		return s.listFn(ctx, f)
	}
	return []store.ActionLog{}, nil, nil
}

func (s *mockStore) WriteActionLog(ctx context.Context, in store.ActionLogInput) error {
	s.inputs = append(s.inputs, in)
	if s.writeFn != nil {
		return s.writeFn(ctx, in)
	}
	return nil
}

func TestListPassthroughAndCursor(t *testing.T) {
	next := "next-cursor"
	s := &mockStore{listFn: func(context.Context, store.ListActionLogsFilter) ([]store.ActionLog, *string, error) {
		return []store.ActionLog{{ID: uuid.New(), EventType: "prediction.created"}}, &next, nil
	}}
	m := New(s)
	entityID := uuid.New()
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	cursor := &store.Cursor{At: to, ID: uuid.New()}

	rows, gotNext, err := m.List(context.Background(), ListInput{
		EntityType: " prediction ", EntityID: &entityID, EventType: "prediction.created",
		From: &from, To: &to, Cursor: cursor, Limit: 5,
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(rows) != 1 || gotNext == nil || *gotNext != "next-cursor" {
		t.Errorf("rows/next = %+v / %v", rows, gotNext)
	}
	f := s.lastFilter
	if f.EntityType != "prediction" || f.EntityID == nil || *f.EntityID != entityID || f.EventType != "prediction.created" ||
		f.From != &from || f.To != &to || f.Cursor != cursor || f.Limit != 5 {
		t.Errorf("filter passthrough = %+v", f)
	}
}

func TestListValidation(t *testing.T) {
	m := New(&mockStore{})
	ctx := context.Background()
	from := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	nilID := uuid.Nil

	cases := []ListInput{
		{EntityID: &nilID},
		{From: &from, To: &to},
		{Cursor: &store.Cursor{}},
		{Limit: -1},
	}
	for i, in := range cases {
		_, _, err := m.List(ctx, in)
		if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
			t.Errorf("case %d error = %v, want invalid", i, err)
		}
	}
}

func TestGetValidationAndNotFound(t *testing.T) {
	m := New(&mockStore{})
	_, err := m.Get(context.Background(), uuid.Nil)
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Errorf("nil id error = %v, want invalid", err)
	}
	_, err = m.Get(context.Background(), uuid.New())
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindNotFound {
		t.Errorf("missing error = %v, want not found", err)
	}
}

func TestWriteDefaultsAndValidates(t *testing.T) {
	s := &mockStore{}
	m := New(s)
	err := m.Write(context.Background(), store.ActionLogInput{
		EventType: " agent.tool_called ", EntityType: " prediction ", Summary: " tool called ",
	})
	if err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if len(s.inputs) != 1 {
		t.Fatalf("writes = %d, want 1", len(s.inputs))
	}
	if got := s.inputs[0]; got.ActorType != "system" || got.EventType != "agent.tool_called" || got.EntityType != "prediction" || got.Summary != "tool called" {
		t.Errorf("normalized input = %+v", got)
	}

	for _, in := range []store.ActionLogInput{
		{EntityType: "prediction", Summary: "x"},
		{EventType: "x", Summary: "x"},
		{EventType: "x", EntityType: "prediction"},
		{EventType: "x", EntityType: "prediction", Summary: "x", ActorType: "robot"},
	} {
		err := m.Write(context.Background(), in)
		if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
			t.Errorf("Write(%+v) error = %v, want invalid", in, err)
		}
	}
}
