package putratrade

import (
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/store"
)

// instrumentHandler serves the Phase 1 instrument endpoints.
type instrumentHandler struct {
	instruments instrumentManager
}

// newInstrumentHandler returns a new instrument handler wired to the manager.
func newInstrumentHandler(m instrumentManager) instrumentHandler {
	return instrumentHandler{instruments: m}
}

// instrumentResponse is the unexported Phase 1 instrument DTO.
type instrumentResponse struct {
	ID          uuid.UUID `json:"id"`
	Ticker      string    `json:"ticker"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	Sector      *string   `json:"sector"`
	Exchange    string    `json:"exchange"`
	Profile     *string   `json:"profile"`
	Description *string   `json:"description"`
	IsActive    bool      `json:"is_active"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// instrumentListResponse is the unexported Phase 1 instrument list DTO.
type instrumentListResponse struct {
	Items      []instrumentResponse `json:"items"`
	NextCursor *string              `json:"next_cursor"`
}

// barResponse is the unexported Phase 1 market bar DTO.
type barResponse struct {
	InstrumentID uuid.UUID `json:"instrument_id"`
	TradeDate    time.Time `json:"trade_date"`
	Open         float64   `json:"open"`
	High         float64   `json:"high"`
	Low          float64   `json:"low"`
	Close        float64   `json:"close"`
	Volume       *int64    `json:"volume"`
	Source       string    `json:"source"`
	Adjusted     bool      `json:"adjusted"`
	IngestedAt   time.Time `json:"ingested_at"`
}

// List handles GET /api/v1/instruments. It returns the active stocks.
func (h instrumentHandler) List(w http.ResponseWriter, r *http.Request) {
	items, err := h.instruments.ListInstruments(r.Context(), store.ListInstrumentsFilter{
		Kind:   "stock",
		Active: true,
	})
	if err != nil {
		response.Error(w, err)
		return
	}

	response.JSON(w, http.StatusOK, instrumentListResponse{Items: toInstrumentResponses(items), NextCursor: nil})
}

// ByTicker handles GET /api/v1/instruments/{ticker}.
func (h instrumentHandler) ByTicker(w http.ResponseWriter, r *http.Request) {
	ticker, err := request.Ticker(r, "ticker")
	if err != nil {
		response.Error(w, fmt.Errorf("parse ticker path parameter: %w", err))
		return
	}

	instrument, err := h.instruments.InstrumentByTicker(r.Context(), ticker)
	if err != nil {
		response.Error(w, fmt.Errorf("get instrument by ticker: %w", err))
		return
	}

	response.JSON(w, http.StatusOK, newInstrumentResponse(instrument))
}

// barListResponse is the unexported Phase 1 market bar list DTO.
type barListResponse struct {
	Items      []barResponse `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

// BarsInRange handles GET /api/v1/instruments/{ticker}/bars?from&to.
func (h instrumentHandler) BarsInRange(w http.ResponseWriter, r *http.Request) {
	ticker, err := request.Ticker(r, "ticker")
	if err != nil {
		response.Error(w, err)
		return
	}

	from, err := request.QueryDate(r, "from")
	if err != nil {
		response.Error(w, err)
		return
	}
	to, err := request.QueryDate(r, "to")
	if err != nil {
		response.Error(w, err)
		return
	}

	bars, err := h.instruments.BarsInRange(r.Context(), ticker, from, to)
	if err != nil {
		response.Error(w, err)
		return
	}

	response.JSON(w, http.StatusOK, barListResponse{Items: toBarResponses(bars), NextCursor: nil})
}

// newInstrumentResponse converts a store instrument into the instrument DTO.
func newInstrumentResponse(i store.Instrument) instrumentResponse {
	return instrumentResponse{
		ID:          i.ID,
		Ticker:      i.Ticker,
		Name:        i.Name,
		Kind:        i.Kind,
		Sector:      i.Sector,
		Exchange:    i.Exchange,
		Profile:     i.Profile,
		Description: i.Description,
		IsActive:    i.IsActive,
		CreatedAt:   i.CreatedAt,
		UpdatedAt:   i.UpdatedAt,
	}
}

// toInstrumentResponses normalizes nil slices into empty slices.
func toInstrumentResponses(items []store.Instrument) []instrumentResponse {
	out := make([]instrumentResponse, 0, len(items))
	for _, i := range items {
		out = append(out, newInstrumentResponse(i))
	}
	return out
}

// toBarResponses normalizes nil slices into empty slices.
func toBarResponses(bars []store.MarketBar) []barResponse {
	out := make([]barResponse, 0, len(bars))
	for _, b := range bars {
		out = append(out, barResponse{
			InstrumentID: b.InstrumentID,
			TradeDate:    b.TradeDate,
			Open:         b.Open,
			High:         b.High,
			Low:          b.Low,
			Close:        b.Close,
			Volume:       b.Volume,
			Source:       b.Source,
			Adjusted:     b.Adjusted,
			IngestedAt:   b.IngestedAt,
		})
	}
	return out
}
