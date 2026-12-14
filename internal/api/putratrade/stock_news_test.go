package putratrade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"putra-trade/internal/errs"
	"putra-trade/internal/stocknews"
	"putra-trade/internal/store"
)

// fakeStockNewsManager records the last Analyze call.
type fakeStockNewsManager struct {
	gotCompany, gotDate string
	result              stocknews.Analysis
	err                 error
}

func (f *fakeStockNewsManager) Analyze(_ context.Context, company, date string) (stocknews.Analysis, error) {
	f.gotCompany, f.gotDate = company, date
	if f.err != nil {
		return stocknews.Analysis{}, f.err
	}
	return f.result, nil
}

func stockNewsTestRouter(m stockNewsManager) http.Handler {
	r := chi.NewRouter()
	RegisterStockNewsRoutes(r, m, nil)
	return r
}

func TestStockNewsHandlerAcceptsTickerOrCompany(t *testing.T) {
	for _, body := range []string{
		`{"company":"Maybank","date":"2026-12-14"}`,
		`{"ticker":"Maybank","date":"2026-12-14"}`,
	} {
		fake := &fakeStockNewsManager{result: stocknews.Analysis{
			Company: "Maybank", Date: "2026-12-14", OverallSentiment: "positive",
			Summary:   "Good day.",
			Headlines: []store.StockNewsHeadline{{Title: "T", Source: "S", URL: "https://example.com/a", Sentiment: "positive"}},
		}}
		req := httptest.NewRequest(http.MethodPost, "/agent/stock-news", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		stockNewsTestRouter(fake).ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("body %s: status = %d, want 200 (%s)", body, rec.Code, rec.Body.String())
		}
		if fake.gotCompany != "Maybank" || fake.gotDate != "2026-12-14" {
			t.Errorf("manager got (%q,%q), want (Maybank,2026-12-14)", fake.gotCompany, fake.gotDate)
		}
		var envelope struct {
			Data struct {
				Company          string `json:"company"`
				OverallSentiment string `json:"overall_sentiment"`
				Cached           bool   `json:"cached"`
				Headlines        []struct {
					URL string `json:"url"`
				} `json:"headlines"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		out := envelope.Data
		if out.Company != "Maybank" || out.OverallSentiment != "positive" || out.Cached || len(out.Headlines) != 1 {
			t.Errorf("response = %+v", out)
		}
	}
}

func TestStockNewsHandlerRejectsBadRequests(t *testing.T) {
	fake := &fakeStockNewsManager{}
	for _, tc := range []struct {
		name string
		body string
	}{
		{"not json", `{`},
		{"unknown field", `{"company":"Maybank","date":"2026-12-14","prompt":"hi"}`},
		{"trailing value", `{"company":"Maybank","date":"2026-12-14"} {}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/agent/stock-news", strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		stockNewsTestRouter(fake).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", tc.name, rec.Code)
		}
	}

	// Manager validation errors surface as 400.
	fake.err = errs.Invalid("company is required")
	req := httptest.NewRequest(http.MethodPost, "/agent/stock-news", strings.NewReader(`{"date":"2026-12-14"}`))
	rec := httptest.NewRecorder()
	stockNewsTestRouter(fake).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("empty company: status = %d, want 400", rec.Code)
	}
}

func TestRegisterStockNewsRoutesNilManagerRegistersNothing(t *testing.T) {
	r := chi.NewRouter()
	RegisterStockNewsRoutes(r, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/agent/stock-news", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for unwired route", rec.Code)
	}
}
