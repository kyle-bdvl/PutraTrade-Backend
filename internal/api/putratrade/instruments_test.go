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

	"putra-trade/internal/store"
)

type fakeInstrumentManager struct {
	ingested  int
	err       error
	gotTicker string
	gotFrom   time.Time
	gotTo     time.Time
	calls     int
}

func (f *fakeInstrumentManager) ListInstruments(context.Context, store.ListInstrumentsFilter) ([]store.Instrument, error) {
	return nil, f.err
}

func (f *fakeInstrumentManager) InstrumentByTicker(context.Context, string) (store.Instrument, error) {
	return store.Instrument{}, f.err
}

func (f *fakeInstrumentManager) BarsInRange(context.Context, string, time.Time, time.Time) ([]store.MarketBar, error) {
	return nil, f.err
}

func (f *fakeInstrumentManager) IngestBars(_ context.Context, ticker string, from, to time.Time) (int, error) {
	f.calls++
	f.gotTicker, f.gotFrom, f.gotTo = ticker, from, to
	return f.ingested, f.err
}

func ingestRequest(ticker, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/instruments/"+ticker+"/bars/ingest", strings.NewReader(body))
	req.SetPathValue("ticker", ticker)
	return req
}

func TestIngestBarsSuccess(t *testing.T) {
	fake := &fakeInstrumentManager{ingested: 7}
	handler := newInstrumentHandler(fake)

	rec := httptest.NewRecorder()
	handler.IngestBars(rec, ingestRequest("1155.KL", `{"from":"2026-01-01","to":"2026-01-31"}`))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body)
	}
	if fake.calls != 1 || fake.gotTicker != "1155.KL" {
		t.Fatalf("calls=%d ticker=%q, want 1/1155.KL", fake.calls, fake.gotTicker)
	}
	wantFrom := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	wantTo := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	if !fake.gotFrom.Equal(wantFrom) || !fake.gotTo.Equal(wantTo) {
		t.Errorf("dates = %v..%v, want %v..%v", fake.gotFrom, fake.gotTo, wantFrom, wantTo)
	}
	var body struct {
		Data ingestBarsResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Data.Ticker != "1155.KL" || body.Data.Ingested != 7 {
		t.Errorf("data = %+v, want ticker 1155.KL ingested 7", body.Data)
	}
}

func TestIngestBarsAcceptsBenchmarkTicker(t *testing.T) {
	fake := &fakeInstrumentManager{ingested: 3}
	handler := newInstrumentHandler(fake)

	rec := httptest.NewRecorder()
	handler.IngestBars(rec, ingestRequest("^KLSE", `{"from":"2026-01-01","to":"2026-01-31"}`))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body)
	}
	if fake.gotTicker != "^KLSE" {
		t.Errorf("ticker = %q, want ^KLSE", fake.gotTicker)
	}
}

// The chi {ticker} segment must match the URL-encoded benchmark ticker.
func TestIngestBarsRouteMatchesBenchmarkTicker(t *testing.T) {
	fake := &fakeInstrumentManager{ingested: 2}
	r := chi.NewRouter()
	r.Post("/instruments/{ticker}/bars/ingest", newInstrumentHandler(fake).IngestBars)

	for _, path := range []string{"/instruments/%5EKLSE/bars/ingest", "/instruments/^KLSE/bars/ingest"} {
		fake.calls = 0
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"from":"2026-01-01","to":"2026-01-31"}`)))
		if rec.Code != http.StatusOK {
			t.Errorf("path %q: status = %d, want 200; body=%s", path, rec.Code, rec.Body)
		}
		if fake.gotTicker != "^KLSE" {
			t.Errorf("path %q: ticker = %q, want ^KLSE", path, fake.gotTicker)
		}
	}
}

func TestIngestBarsRejectsInvalidRequests(t *testing.T) {
	cases := []struct {
		name   string
		ticker string
		body   string
	}{
		{"malformed json", "1155.KL", `{"from":`},
		{"unknown field", "1155.KL", `{"from":"2026-01-01","to":"2026-01-31","x":1}`},
		{"missing from", "1155.KL", `{"to":"2026-01-31"}`},
		{"missing to", "1155.KL", `{"from":"2026-01-01"}`},
		{"bad date format", "1155.KL", `{"from":"01/01/2026","to":"2026-01-31"}`},
		{"to before from", "1155.KL", `{"from":"2026-01-31","to":"2026-01-01"}`},
		{"invalid ticker", "not-a-ticker", `{"from":"2026-01-01","to":"2026-01-31"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeInstrumentManager{}
			handler := newInstrumentHandler(fake)

			rec := httptest.NewRecorder()
			handler.IngestBars(rec, ingestRequest(tc.ticker, tc.body))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body)
			}
			if fake.calls != 0 {
				t.Errorf("manager called %d times, want 0", fake.calls)
			}
		})
	}
}

func TestIngestBarsAdminOnly(t *testing.T) {
	body := `{"from":"2026-01-01","to":"2026-01-31"}`

	t.Run("rejects non-admin", func(t *testing.T) {
		fake := &fakeInstrumentManager{}
		handler := AdminOnly(fakeAuthManager{user: store.User{Role: "user"}})(
			http.HandlerFunc(newInstrumentHandler(fake).IngestBars))
		req := ingestRequest("1155.KL", body)
		req = req.WithContext(WithUser(req.Context(), uuid.New()))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body)
		}
		if fake.calls != 0 {
			t.Errorf("manager called %d times, want 0", fake.calls)
		}
	})

	t.Run("allows admin", func(t *testing.T) {
		fake := &fakeInstrumentManager{ingested: 1}
		handler := AdminOnly(fakeAuthManager{user: store.User{Role: "admin"}})(
			http.HandlerFunc(newInstrumentHandler(fake).IngestBars))
		req := ingestRequest("1155.KL", body)
		req = req.WithContext(WithUser(req.Context(), uuid.New()))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body)
		}
	})
}
