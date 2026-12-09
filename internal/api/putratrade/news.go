package putratrade

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/api/failure"
	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/news"
	"putra-trade/internal/store"
)

// newsManager is the unexported consumer-side interface for the news manager.
type newsManager interface {
	Search(ctx context.Context, in news.SearchInput) ([]store.NewsArticle, error)
	NewsArticle(ctx context.Context, id uuid.UUID) (store.NewsArticle, error)
}

// newsHandler serves the Phase 6 news endpoints.
type newsHandler struct {
	news newsManager
}

func newNewsHandler(m newsManager) newsHandler {
	return newsHandler{news: m}
}

// RegisterNewsRoutes mounts the news routes on r. A nil manager registers
// nothing, so the routes stay absent when news is unwired.
func RegisterNewsRoutes(r chi.Router, m newsManager) {
	if m == nil {
		return
	}
	h := newNewsHandler(m)
	r.Get("/news/{id}", h.Get)
	r.Get("/instruments/{ticker}/news", h.ByTicker)
}

// newsArticleResponse is the unexported news DTO. It contains only news
// fields (P3): no prediction, probability or SHAP fields ever appear here.
type newsArticleResponse struct {
	ID            uuid.UUID   `json:"id"`
	Source        string      `json:"source"`
	URL           string      `json:"url"`
	Title         string      `json:"title"`
	Summary       *string     `json:"summary"`
	PublishedAt   time.Time   `json:"published_at"`
	Language      *string     `json:"language"`
	InstrumentIDs []uuid.UUID `json:"instrument_ids"`
}

// newsListResponse is the unexported news list DTO. Search returns no
// cursor, so next_cursor is always null; the field stays for envelope
// consistency with the prediction list.
type newsListResponse struct {
	Items      []newsArticleResponse `json:"items"`
	NextCursor *string               `json:"next_cursor"`
}

// Get handles GET /api/v1/news/{id}.
func (h newsHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	article, err := h.news.NewsArticle(r.Context(), id)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newNewsArticleResponse(article))
}

// ByTicker handles GET /api/v1/instruments/{ticker}/news?from&to&limit.
func (h newsHandler) ByTicker(w http.ResponseWriter, r *http.Request) {
	ticker, err := request.Ticker(r, "ticker")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	fromPtr, err := optionalQueryDate(r, "from")
	if err != nil {
		failure.Respond(w, err)
		return
	}
	toPtr, err := optionalQueryDate(r, "to")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	var from, to time.Time
	if fromPtr != nil {
		from = *fromPtr
	}
	if toPtr != nil {
		to = *toPtr
	}

	articles, err := h.news.Search(r.Context(), news.SearchInput{
		Ticker: ticker,
		From:   from,
		To:     to,
		Limit:  request.QueryInt(r, "limit", 10),
	})
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newsListResponse{
		Items:      toNewsArticleResponses(articles),
		NextCursor: nil,
	})
}

// newNewsArticleResponse converts a news article into its DTO, normalizing
// a nil InstrumentIDs slice to an empty one.
func newNewsArticleResponse(a store.NewsArticle) newsArticleResponse {
	instrumentIDs := a.InstrumentIDs
	if instrumentIDs == nil {
		instrumentIDs = []uuid.UUID{}
	}
	return newsArticleResponse{
		ID:            a.ID,
		Source:        a.Source,
		URL:           a.URL,
		Title:         a.Title,
		Summary:       a.Summary,
		PublishedAt:   a.PublishedAt,
		Language:      a.Language,
		InstrumentIDs: instrumentIDs,
	}
}

// toNewsArticleResponses normalizes nil slices into empty slices.
func toNewsArticleResponses(items []store.NewsArticle) []newsArticleResponse {
	out := make([]newsArticleResponse, 0, len(items))
	for _, a := range items {
		out = append(out, newNewsArticleResponse(a))
	}
	return out
}
