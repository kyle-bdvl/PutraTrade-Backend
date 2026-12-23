package mlclient

import (
	"context"
	"math"
	"os"
	"testing"
	"time"

	"putra-trade/internal/config"
)

// TestSmokeLiveServer exercises the real ML gRPC server, mirroring the
// Python client test (PutraTradeML test.py). It is skipped unless
// ML_SMOKE_ADDR is set, so normal offline `go test ./...` stays green.
func TestSmokeLiveServer(t *testing.T) {
	addr := os.Getenv("ML_SMOKE_ADDR")
	if addr == "" {
		t.Skip("set ML_SMOKE_ADDR to run against live ML server")
	}

	client, err := New(config.MLConfig{
		Addr:           addr,
		PredictTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()

	ctx := context.Background()

	tickers, err := client.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels() error = %v", err)
	}
	if len(tickers) == 0 {
		t.Fatalf("ListModels() returned no tickers")
	}
	t.Logf("ListModels: %v", tickers)

	ticker := tickers[0]
	info, err := client.GetModelInfo(ctx, ticker)
	if err != nil {
		t.Fatalf("GetModelInfo(%q) error = %v", ticker, err)
	}
	t.Logf("GetModelInfo(%q): available=%v expected_feature_count=%d features=%d model=%s/%s type=%s horizon=%d class_labels=%v",
		ticker, info.Available, info.ExpectedFeatureCount, len(info.FeatureNames),
		info.ModelName, info.ModelVersion, info.ModelType, info.PredictionHorizon, info.ClassLabels)
	if !info.Available {
		t.Fatalf("GetModelInfo(%q): model not available", ticker)
	}
	if int32(len(info.FeatureNames)) != info.ExpectedFeatureCount {
		t.Fatalf("GetModelInfo(%q): len(feature_names)=%d != expected_feature_count=%d",
			ticker, len(info.FeatureNames), info.ExpectedFeatureCount)
	}

	features := make([]Feature, 0, len(info.FeatureNames))
	for _, name := range info.FeatureNames {
		features = append(features, Feature{Name: name, Value: 0})
	}

	resp, err := client.Predict(ctx, PredictRequest{
		Ticker:   ticker,
		Features: features,
	})
	if err != nil {
		t.Fatalf("Predict(%q) error = %v", ticker, err)
	}
	t.Logf("Predict(%q): prediction=%s probabilities=%v model=%s/%s shap_entries=%d",
		ticker, resp.Prediction, resp.Probabilities, resp.Model.Name, resp.Model.Version,
		len(resp.Explanation.PredictedClassShap))

	if resp.Ticker != ticker {
		t.Errorf("Predict().Ticker = %q, want %q", resp.Ticker, ticker)
	}
	switch resp.Prediction {
	case "STILL", "UP", "DOWN":
	default:
		t.Errorf("Predict().Prediction = %q, want one of STILL, UP, DOWN", resp.Prediction)
	}
	if len(resp.Probabilities) != 3 {
		t.Errorf("len(Probabilities) = %d, want 3", len(resp.Probabilities))
	}
	sum := 0.0
	for _, p := range resp.Probabilities {
		sum += p.Probability
	}
	if math.Abs(sum-1) > 1e-3 {
		t.Errorf("probabilities sum = %f, want ~1 (tol 1e-3)", sum)
	}
	if len(resp.Explanation.PredictedClassShap) == 0 {
		t.Errorf("len(Explanation.PredictedClassShap) = 0, want > 0")
	}
}
