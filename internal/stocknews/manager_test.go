package stocknews

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
	"putra-trade/pkg/inference"
)

// fakeStore is an in-memory cacheStore keyed by company_key|date.
type fakeStore struct {
	rows    map[string]store.StockNewsAnalysis
	upserts []store.UpsertStockNewsAnalysisInput
}

func newFakeStore() *fakeStore { return &fakeStore{rows: map[string]store.StockNewsAnalysis{}} }

func (f *fakeStore) key(company string, date time.Time) string {
	return store.StockNewsCompanyKey(company) + "|" + date.Format(dateLayout)
}

func (f *fakeStore) StockNewsAnalysis(_ context.Context, company string, date time.Time) (store.StockNewsAnalysis, error) {
	rec, ok := f.rows[f.key(company, date)]
	if !ok {
		return store.StockNewsAnalysis{}, store.ErrNotFound
	}
	return rec, nil
}

func (f *fakeStore) UpsertStockNewsAnalysis(_ context.Context, in store.UpsertStockNewsAnalysisInput) (store.StockNewsAnalysis, error) {
	f.upserts = append(f.upserts, in)
	rec := store.StockNewsAnalysis{
		Company: in.Company, CompanyKey: store.StockNewsCompanyKey(in.Company), Date: in.Date,
		OverallSentiment: in.OverallSentiment, Summary: in.Summary, Headlines: in.Headlines,
	}
	f.rows[f.key(in.Company, in.Date)] = rec
	return rec, nil
}

// fakeLLM answers tool requests with one get_stock_news call, then (when
// response_format is set) with finalJSON. With proseAfterFirstTool, the
// second loop call replies with plain assistant text (no tool calls), so
// the loop ends on a model turn like a real provider conversation.
type fakeLLM struct {
	calls             int
	finalJSON         string
	toolArgs          string
	toolCalls         int
	proseAfterTool    bool
	finalLastRole     string
	finalLastRoleSeen bool
}

func (f *fakeLLM) ChatCompletion(_ context.Context, req inference.ChatCompletionRequest) (*inference.ChatCompletionResponse, error) {
	f.calls++
	if req.ResponseFormat != nil {
		if len(req.Messages) > 0 {
			f.finalLastRole = req.Messages[len(req.Messages)-1].Role
			f.finalLastRoleSeen = true
		}
		return &inference.ChatCompletionResponse{Choices: []inference.Choice{{
			Message: inference.Message{Role: "assistant", Content: f.finalJSON},
		}}}, nil
	}
	f.toolCalls++
	if f.proseAfterTool && f.toolCalls > 1 {
		return &inference.ChatCompletionResponse{Choices: []inference.Choice{{
			Message: inference.Message{Role: "assistant", Content: "Here is the news for that day."},
		}}}, nil
	}
	args := f.toolArgs
	if args == "" {
		args = `{"company":"Maybank","date":"2026-12-14"}`
	}
	return &inference.ChatCompletionResponse{Choices: []inference.Choice{{
		Message: inference.Message{Role: "assistant", ToolCalls: []inference.ToolCall{{
			ID: "call_1", Type: "function",
			Function: inference.FunctionCall{Name: "get_stock_news", Arguments: args},
		}}},
	}}}, nil
}

func testManager() (*Manager, *fakeStore, *fakeLLM) {
	s := newFakeStore()
	llm := &fakeLLM{}
	m := New(s, llm, Config{Model: "test-model", MaxIterations: 6})
	m.fetch = func(_ context.Context, _ string, _ time.Time) ([]Headline, error) {
		return []Headline{
			{Title: "Maybank dividend", Source: "The Edge", Published: "2026-12-14T09:00:00+08:00", URL: "https://example.com/a"},
			{Title: "Maybank shares rise", Source: "Bernama", Published: "2026-12-14T11:00:00+08:00", URL: "https://example.com/b"},
		}, nil
	}
	return m, s, llm
}

func TestAnalyzeCacheHitSkipsLLM(t *testing.T) {
	m, s, llm := testManager()
	day := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	s.rows[s.key("Maybank", day)] = store.StockNewsAnalysis{
		Company: "Maybank", CompanyKey: "maybank", Date: day,
		OverallSentiment: "positive", Summary: "Good day",
		Headlines: []store.StockNewsHeadline{{Title: "T", Source: "S", URL: "https://example.com/a", Sentiment: "positive"}},
	}

	got, err := m.Analyze(context.Background(), "Maybank", "2026-12-14")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if llm.calls != 0 {
		t.Errorf("llm calls = %d, want 0 on cache hit", llm.calls)
	}
	if !got.Cached || got.OverallSentiment != "positive" || len(got.Headlines) != 1 {
		t.Errorf("got = %+v", got)
	}
}

func TestAnalyzeMissRunsToolFiltersInventedAndCaches(t *testing.T) {
	m, s, llm := testManager()
	// One real headline plus one the tool never returned.
	llm.finalJSON = `{"company":"Maybank","date":"2026-12-14","headlines":[` +
		`{"title":"Maybank dividend","source":"The Edge","url":"https://example.com/a","sentiment":"positive"},` +
		`{"title":"Invented","source":"Fake","url":"https://example.com/invented","sentiment":"negative"}` +
		`],"overall_sentiment":"positive","summary":"Dividend news lifted sentiment."}`

	got, err := m.Analyze(context.Background(), "Maybank", "2026-12-14")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if got.Cached {
		t.Errorf("fresh result must not be marked cached")
	}
	if len(got.Headlines) != 1 || got.Headlines[0].URL != "https://example.com/a" || got.Headlines[0].Sentiment != "positive" {
		t.Errorf("headlines = %+v, want only the tool-returned one", got.Headlines)
	}
	if len(s.upserts) != 1 || s.upserts[0].OverallSentiment != "positive" || len(s.upserts[0].Headlines) != 1 {
		t.Errorf("upserts = %+v", s.upserts)
	}
	callsAfterMiss := llm.calls

	// Second call is served from cache: no further LLM calls.
	again, err := m.Analyze(context.Background(), "maybank", "2026-12-14")
	if err != nil {
		t.Fatalf("Analyze (cached): %v", err)
	}
	if !again.Cached || llm.calls != callsAfterMiss {
		t.Errorf("cached = %v, llm calls %d -> %d", again.Cached, callsAfterMiss, llm.calls)
	}
}

func TestAnalyzeNoHeadlinesForcesNeutralEmpty(t *testing.T) {
	m, _, llm := testManager()
	m.fetch = func(_ context.Context, _ string, _ time.Time) ([]Headline, error) {
		return []Headline{}, nil
	}
	// Model hallucinates despite the empty tool result; must be discarded.
	llm.finalJSON = `{"company":"Maybank","date":"2026-12-14","headlines":[` +
		`{"title":"Fake","source":"F","url":"https://example.com/fake","sentiment":"positive"}` +
		`],"overall_sentiment":"positive","summary":"Great news."}`

	got, err := m.Analyze(context.Background(), "Maybank", "2026-12-14")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(got.Headlines) != 0 || got.OverallSentiment != "neutral" {
		t.Errorf("got = %+v, want empty + neutral", got)
	}
	if got.Summary != "No headlines were found for Maybank on 2026-12-14." {
		t.Errorf("summary = %q", got.Summary)
	}
}

func TestAnalyzeValidationErrors(t *testing.T) {
	m, _, _ := testManager()
	for _, tc := range []struct{ company, date string }{
		{"", "2026-12-14"},
		{"Maybank", "14/12/2026"},
		{"Maybank", "2026-13-01"},
	} {
		_, err := m.Analyze(context.Background(), tc.company, tc.date)
		if err == nil {
			t.Errorf("Analyze(%q, %q): want error", tc.company, tc.date)
			continue
		}
		classified, ok := errs.Classified(err)
		if !ok || classified.Kind != errs.KindInvalid {
			t.Errorf("Analyze(%q, %q): err = %v, want classified invalid", tc.company, tc.date, err)
		}
	}
}

func TestAnalyzeLLMUnavailableWhenNotConfigured(t *testing.T) {
	m := New(newFakeStore(), nil, Config{})
	_, err := m.Analyze(context.Background(), "Maybank", "2026-12-14")
	if err == nil {
		t.Fatal("want error")
	}
	if classified, ok := errs.Classified(err); !ok || classified.Kind != errs.KindUnavailable {
		t.Errorf("err = %v, want unavailable", err)
	}
}

// Clients see only the generic classified message, but the root cause must
// stay in the chain so server logs show what the provider actually said.
// Regression: when the tool loop ends on an assistant turn (model replied
// with prose), the final response_format call must still end on a user
// turn — Gemini rejects requests ending with a model turn.
func TestAnalyzeFinalCallEndsWithUserTurn(t *testing.T) {
	m, _, llm := testManager()
	llm.proseAfterTool = true
	llm.finalJSON = `{"company":"Maybank","date":"2026-12-14","headlines":[` +
		`{"title":"Maybank dividend","source":"The Edge","url":"https://example.com/a","sentiment":"positive"}` +
		`],"overall_sentiment":"positive","summary":"Dividend news lifted sentiment."}`

	got, err := m.Analyze(context.Background(), "Maybank", "2026-12-14")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !llm.finalLastRoleSeen || llm.finalLastRole != "user" {
		t.Errorf("final call last role = %q (seen=%v), want user", llm.finalLastRole, llm.finalLastRoleSeen)
	}
	if len(got.Headlines) != 1 {
		t.Errorf("headlines = %+v, want the one tool-returned headline", got.Headlines)
	}
}

func TestMapLLMErrorPreservesCauseForLogs(t *testing.T) {
	cause := errors.New("inference provider returned HTTP 400: missing thought_signature")
	err := mapLLMError(cause)

	classified, ok := errs.Classified(err)
	if !ok {
		t.Fatalf("err %v is not classified", err)
	}
	if classified.Kind != errs.KindUnavailable {
		t.Errorf("kind = %v, want Unavailable", classified.Kind)
	}
	if classified.Message != errLLMUnavailable.Message {
		t.Errorf("client message = %q, want generic %q", classified.Message, errLLMUnavailable.Message)
	}
	if !errors.Is(err, cause) {
		t.Errorf("cause lost from chain: %v", err)
	}
	if !strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("log string missing provider detail: %v", err)
	}
}

func TestMapLLMErrorPreservesTimeoutCause(t *testing.T) {
	err := mapLLMError(context.DeadlineExceeded)
	classified, ok := errs.Classified(err)
	if !ok || classified.Kind != errs.KindTimeout {
		t.Fatalf("err = %v, want classified Timeout", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline cause lost: %v", err)
	}
}

func TestAnalysisJSONShape(t *testing.T) {
	a := Analysis{Company: "Maybank", Date: "2026-12-14", Headlines: []store.StockNewsHeadline{},
		OverallSentiment: "neutral", Summary: "None.", Cached: true}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"company":"Maybank","date":"2026-12-14","headlines":[],"overall_sentiment":"neutral","summary":"None.","cached":true}`
	if string(raw) != want {
		t.Errorf("json = %s\nwant %s", raw, want)
	}
}
