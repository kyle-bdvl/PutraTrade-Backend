package putratrade

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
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

// ingestTickerPattern matches stock tickers ('1155.KL') plus the ^KLSE
// benchmark, which request.Ticker intentionally rejects. Ingestion is the
// only ticker route that accepts the benchmark, because feature building
// needs its bars.
var ingestTickerPattern = regexp.MustCompile(`^(?:\^KLSE|[0-9A-Z]{1,8}\.KL)$`)

// ingestBarsRequest is the unexported POST /{ticker}/bars/ingest body DTO.
type ingestBarsRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ingestBarsResponse is the unexported POST /{ticker}/bars/ingest DTO.
type ingestBarsResponse struct {
	Ticker   string `json:"ticker"`
	Ingested int    `json:"ingested"`
}

// IngestBars handles POST /api/v1/instruments/{ticker}/bars/ingest. It is
// admin-only (registered inside the AdminOnly group).
func (h instrumentHandler) IngestBars(w http.ResponseWriter, r *http.Request) {
	ticker := strings.ToUpper(strings.TrimSpace(r.PathValue("ticker")))
	if !ingestTickerPattern.MatchString(ticker) {
		response.Error(w, errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$ or be ^KLSE"))
		return
	}

	var body ingestBarsRequest
	if err := decodeIngestBarsJSON(r, &body); err != nil {
		response.Error(w, err)
		return
	}

	from, err := requiredBodyDate(body.From, "from")
	if err != nil {
		response.Error(w, err)
		return
	}
	to, err := requiredBodyDate(body.To, "to")
	if err != nil {
		response.Error(w, err)
		return
	}
	if to.Before(from) {
		response.Error(w, errs.Invalid("to date must not be before from date"))
		return
	}

	ingested, err := h.instruments.IngestBars(r.Context(), ticker, from, to)
	if err != nil {
		response.Error(w, err)
		return
	}

	response.JSON(w, http.StatusOK, ingestBarsResponse{Ticker: ticker, Ingested: ingested})
}

// requiredBodyDate parses a required YYYY-MM-DD body date.
func requiredBodyDate(value, key string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, errs.Invalid(fmt.Sprintf("%s is required", key))
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %w", errs.Invalid(fmt.Sprintf("%s must be a date formatted as YYYY-MM-DD", key)), err)
	}
	return parsed, nil
}

// decodeIngestBarsJSON strictly decodes a request body, rejecting unknown
// fields and trailing tokens (mirrors the stock-news decoder).
func decodeIngestBarsJSON(r *http.Request, dst any) error {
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
