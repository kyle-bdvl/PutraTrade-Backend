package putratrade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/news"
	"putra-trade/internal/store"
)

// mockNewsManager is a scripted news manager with fn fields.
type mockNewsManager struct {
	searchFn func(ctx context.Context, in news.SearchInput) ([]store.NewsArticle, error)
	getFn    func(ctx context.Context, id uuid.UUID) (store.NewsArticle, error)
	lastIn   news.SearchInput
	lastID   uuid.UUID
}

func (m *mockNewsManager) Search(ctx context.Context, in news.SearchInput) ([]store.NewsArticle, error) {
	m.lastIn = in
	if m.searchFn != nil {
		return m.searchFn(ctx, in)
	}
	return []store.NewsArticle{sampleNewsArticle()}, nil
}

func (m *mockNewsManager) NewsArticle(ctx context.Context, id uuid.UUID) (store.NewsArticle, error) {
	m.lastID = id
	if m.getFn != nil {
		return m.getFn(ctx, id)
	}
	return sampleNewsArticle(), nil
}

func sampleNewsArticle() store.NewsArticle {
	summary := "Maybank summary"
	lang := "en"
	return store.NewsArticle{
		ID:            uuid.New(),
		Source:        "fixture",
		URL:           "https://fixture.putratrade.local/news/1",
		Title:         "Maybank headline",
		Summary:       &summary,
		PublishedAt:   time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC),
		Language:      &lang,
		FetchedAt:     time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC),
		InstrumentIDs: []uuid.UUID{uuid.New()},
	}
}

func newsRouter(m newsManager) http.Handler {
	r := chi.NewRouter()
	RegisterNewsRoutes(r, m)
	return r
}

func TestNewsGetHappyPathHasOnlyNewsFields(t *testing.T) {
	mock := &mockNewsManager{}
	id := uuid.New()
	rec := httptest.NewRecorder()
	newsRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/news/"+id.String(), nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	// P3: no prediction fields anywhere in the news DTO.
	for _, banned := range []string{`"probabilities"`, `"predicted_class"`, `"raw_top_class"`, `"shap"`, `"horizon_days"`, `"model"`} {
		if strings.Contains(body, banned) {
			t.Errorf("news DTO leaks prediction field %s: %s", banned, body)
		}
	}
	var wrapped struct {
		Data newsArticleResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wrapped); err != nil {
		t.Fatalf("decode: %v", err)
	}
	d := wrapped.Data
	if d.Source != "fixture" || d.Title != "Maybank headline" || d.Summary == nil || *d.Summary != "Maybank summary" ||
		d.Language == nil || *d.Language != "en" || len(d.InstrumentIDs) != 1 {
		t.Errorf("data = %+v", d)
	}
	if mock.lastID != id {
		t.Errorf("id passthrough = %v, want %v", mock.lastID, id)
	}
}

func TestNewsByTickerPassthroughAndEnvelope(t *testing.T) {
	mock := &mockNewsManager{}
	rec := httptest.NewRecorder()
	newsRouter(mock).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/instruments/1155.KL/news?from=2026-11-01&to=2026-12-01&limit=5", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got, ok := raw.Data["items"]; !ok || string(got) == "null" {
		t.Errorf("items = %s, want a non-null array", got)
	}
	// Search returns no cursor: next_cursor is present and null.
	if got, ok := raw.Data["next_cursor"]; !ok || string(got) != "null" {
		t.Errorf("next_cursor = %s (present=%v), want null", got, ok)
	}
	if mock.lastIn.Ticker != "1155.KL" || mock.lastIn.Limit != 5 ||
		mock.lastIn.From.Format("2006-01-02") != "2026-11-01" || mock.lastIn.To.Format("2006-01-02") != "2026-12-01" {
		t.Errorf("search input = %+v", mock.lastIn)
	}
}

func TestNewsErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	newsRouter(&mockNewsManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/news/not-a-uuid", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid id status = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	newsRouter(&mockNewsManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/instruments/XYZ/news", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid ticker status = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	newsRouter(&mockNewsManager{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/instruments/1155.KL/news?from=bad-date", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad date status = %d, want 400", rec.Code)
	}

	notFound := &mockNewsManager{getFn: func(context.Context, uuid.UUID) (store.NewsArticle, error) {
		return store.NewsArticle{}, errs.NotFound("news article not found")
	}}
	rec = httptest.NewRecorder()
	newsRouter(notFound).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/news/"+uuid.NewString(), nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing article status = %d, want 404", rec.Code)
	}

	unavailable := &mockNewsManager{searchFn: func(context.Context, news.SearchInput) ([]store.NewsArticle, error) {
		return nil, errs.Unavailable("news provider unavailable")
	}}
	rec = httptest.NewRecorder()
	newsRouter(unavailable).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/instruments/1155.KL/news", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("provider down status = %d, want 503", rec.Code)
	}
}

func TestNewsNormalizesNilCollections(t *testing.T) {
	article := sampleNewsArticle()
	article.InstrumentIDs = nil
	mock := &mockNewsManager{
		getFn:    func(context.Context, uuid.UUID) (store.NewsArticle, error) { return article, nil },
		searchFn: func(context.Context, news.SearchInput) ([]store.NewsArticle, error) { return nil, nil },
	}
	router := newsRouter(mock)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/news/"+uuid.NewString(), nil))
	if !strings.Contains(rec.Body.String(), `"instrument_ids":[]`) {
		t.Errorf("nil instrument_ids must normalize to []: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/instruments/1155.KL/news", nil))
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("nil items must normalize to []: %s", rec.Body.String())
	}
}

func TestNewsRoutesNilManagerRegistersNothing(t *testing.T) {
	rec := httptest.NewRecorder()
	newsRouter(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/news/"+uuid.NewString(), nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("nil manager status = %d, want 404 (no routes)", rec.Code)
	}
}
