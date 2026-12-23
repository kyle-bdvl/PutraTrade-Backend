package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/store/database"
)

// StockNewsHeadline is one cached headline with its per-headline sentiment.
type StockNewsHeadline struct {
	Title     string `json:"title"`
	Source    string `json:"source"`
	URL       string `json:"url"`
	Sentiment string `json:"sentiment"`
}

// StockNewsAnalysis is the cached sentiment analysis for one company on one
// calendar day (Malaysia time). A row present means the LLM tool call does
// not need to run again for that company+date.
type StockNewsAnalysis struct {
	ID               uuid.UUID
	Company          string
	CompanyKey       string
	Date             time.Time
	OverallSentiment string
	Summary          string
	Headlines        []StockNewsHeadline
	FetchedAt        time.Time
}

// UpsertStockNewsAnalysisInput is the input for UpsertStockNewsAnalysis.
type UpsertStockNewsAnalysisInput struct {
	Company          string
	Date             time.Time
	OverallSentiment string
	Summary          string
	Headlines        []StockNewsHeadline
}

// StockNewsCompanyKey normalizes a company name for cache lookups.
func StockNewsCompanyKey(company string) string {
	return strings.ToLower(strings.TrimSpace(company))
}

func stockNewsAnalysisRecord(r database.StockNewsAnalysis) StockNewsAnalysis {
	headlines := []StockNewsHeadline{}
	if len(r.Headlines) > 0 {
		_ = json.Unmarshal(r.Headlines, &headlines)
	}
	if headlines == nil {
		headlines = []StockNewsHeadline{}
	}
	return StockNewsAnalysis{
		ID:               r.ID,
		Company:          r.Company,
		CompanyKey:       r.CompanyKey,
		Date:             r.NewsDate,
		OverallSentiment: r.OverallSentiment,
		Summary:          r.Summary,
		Headlines:        headlines,
		FetchedAt:        r.FetchedAt,
	}
}

// StockNewsAnalysis returns the cached analysis for a company+date, or
// ErrNotFound (wrapped) when none is cached yet.
func (s *Store) StockNewsAnalysis(ctx context.Context, company string, date time.Time) (StockNewsAnalysis, error) {
	row, err := s.queries.GetStockNewsAnalysis(ctx, database.GetStockNewsAnalysisParams{
		CompanyKey: StockNewsCompanyKey(company),
		NewsDate:   dateOnlyUTC(date),
	})
	if err != nil {
		return StockNewsAnalysis{}, mapError(err)
	}
	return stockNewsAnalysisRecord(row), nil
}

// UpsertStockNewsAnalysis inserts or replaces the cached analysis for a
// company+date.
func (s *Store) UpsertStockNewsAnalysis(ctx context.Context, in UpsertStockNewsAnalysisInput) (StockNewsAnalysis, error) {
	headlines := in.Headlines
	if headlines == nil {
		headlines = []StockNewsHeadline{}
	}
	raw, err := json.Marshal(headlines)
	if err != nil {
		return StockNewsAnalysis{}, fmt.Errorf("marshal stock news headlines: %w", err)
	}
	row, err := s.queries.UpsertStockNewsAnalysis(ctx, database.UpsertStockNewsAnalysisParams{
		Company:          strings.TrimSpace(in.Company),
		CompanyKey:       StockNewsCompanyKey(in.Company),
		NewsDate:         dateOnlyUTC(in.Date),
		OverallSentiment: in.OverallSentiment,
		Summary:          in.Summary,
		Headlines:        raw,
	})
	if err != nil {
		return StockNewsAnalysis{}, mapError(err)
	}
	return stockNewsAnalysisRecord(row), nil
}

// var myLoc = mustLoadLocation("Asia/Kuala_Lumpur")
func dateOnlyUTC(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
