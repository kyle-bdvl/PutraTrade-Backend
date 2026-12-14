package putratrade

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
	"putra-trade/internal/stocknews"
)

// disclaimer is the static educational disclaimer included in agent
// payloads.
// const disclaimer = "Educational information only — not financial advice. PutraTrade predictions are model outputs, not guarantees, and nothing here is a recommendation to buy or sell."

// stockNewsManager is the unexported consumer-side interface for the
// stock-news manager (the only LLM flow: the get_stock_news tool loop).
type stockNewsManager interface {
	Analyze(ctx context.Context, company, date string) (stocknews.Analysis, error)
}

// stockNewsHandler serves the stock-news agent endpoint.
type stockNewsHandler struct {
	news stockNewsManager
}

func newStockNewsHandler(m stockNewsManager) stockNewsHandler { return stockNewsHandler{news: m} }

// RegisterStockNewsRoutes mounts POST /agent/stock-news on r. A nil manager
// registers nothing. A non-nil rateLimit wraps the route (strict per-user
// limit, inside the JWT auth group).
func RegisterStockNewsRoutes(r chi.Router, m stockNewsManager, rateLimit func(http.Handler) http.Handler) {
	if m == nil {
		return
	}
	h := newStockNewsHandler(m)
	routes := r
	if rateLimit != nil {
		routes = r.With(rateLimit)
	}
	routes.Post("/agent/stock-news", h.Analyze)
}

type stockNewsRequest struct {
	Company string `json:"company"`
	Ticker  string `json:"ticker"`
	Date    string `json:"date"`
}

type stockNewsHeadlineResponse struct {
	Title     string `json:"title"`
	Source    string `json:"source"`
	URL       string `json:"url"`
	Sentiment string `json:"sentiment"`
}

type stockNewsResponse struct {
	Company          string                      `json:"company"`
	Date             string                      `json:"date"`
	Headlines        []stockNewsHeadlineResponse `json:"headlines"`
	OverallSentiment string                      `json:"overall_sentiment"`
	Summary          string                      `json:"summary"`
	Cached           bool                        `json:"cached"`
}

// Analyze handles POST /api/v1/agent/stock-news with {company|ticker, date}.
// The manager serves the DB cache when present and otherwise runs the
// get_stock_news LLM tool loop.
func (h stockNewsHandler) Analyze(w http.ResponseWriter, r *http.Request) {
	var body stockNewsRequest
	if err := decodeStockNewsJSON(r, &body); err != nil {
		response.Error(w, err)
		return
	}
	company := strings.TrimSpace(body.Company)
	if company == "" {
		company = strings.TrimSpace(body.Ticker)
	}
	result, err := h.news.Analyze(r.Context(), company, body.Date)
	if err != nil {
		response.Error(w, err)
		return
	}
	response.JSON(w, http.StatusOK, newStockNewsResponse(result))
}

func newStockNewsResponse(a stocknews.Analysis) stockNewsResponse {
	headlines := make([]stockNewsHeadlineResponse, 0, len(a.Headlines))
	for _, h := range a.Headlines {
		headlines = append(headlines, stockNewsHeadlineResponse(h))
	}
	return stockNewsResponse{
		Company:          a.Company,
		Date:             a.Date,
		Headlines:        headlines,
		OverallSentiment: a.OverallSentiment,
		Summary:          a.Summary,
		Cached:           a.Cached,
	}
}

// decodeStockNewsJSON strictly decodes a request body, rejecting unknown
// fields and trailing tokens.
func decodeStockNewsJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errs.Invalid("request body is required")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %w", errs.Invalid("request body must be valid JSON"), err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return fmt.Errorf("%w: %w", errs.Invalid("request body must be a single JSON object"), err)
		}
		return errs.Invalid("request body must be a single JSON object")
	}
	return nil
}
