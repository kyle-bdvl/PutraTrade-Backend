package decision

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/store"
)

func ruleContext() RuleContext {
	threshold := 0.5
	return RuleContext{
		Prediction: store.Prediction{
			ID:             uuid.New(),
			InstrumentID:   uuid.New(),
			ModelID:        uuid.New(),
			AsOfDate:       time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC),
			PredictedClass: "UP",
			Probabilities:  map[string]float64{"UP": 0.65, "DOWN": 0.2, "STILL": 0.15},
		},
		Model: store.MLModel{
			ID:                  uuid.New(),
			Name:                "maybank_xgb",
			Version:             "1.0.0",
			Classes:             []string{"UP", "DOWN", "STILL"},
			ConfidenceThreshold: &threshold,
			Status:              "active",
		},
		Now:                  time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
		MaxAgeDays:           3,
		DefaultMinConfidence: 0.5,
	}
}

func TestDefaultRulesOrder(t *testing.T) {
	rules := DefaultRules()
	want := []string{"model_active", "prediction_fresh", "min_confidence", "class_mapping"}
	if len(rules) != len(want) {
		t.Fatalf("rules = %d, want %d", len(rules), len(want))
	}
	for i, rule := range rules {
		if rule.Name() != want[i] {
			t.Errorf("rule[%d] = %q, want %q", i, rule.Name(), want[i])
		}
	}
}

func TestModelActiveRule(t *testing.T) {
	ctx := ruleContext()
	if got := (modelActiveRule{}).Eval(ctx); !got.Passed || got.ReasonCode != "" {
		t.Errorf("active = %+v, want pass", got)
	}
	for _, status := range []string{"retired", "staging", ""} {
		ctx.Model.Status = status
		got := (modelActiveRule{}).Eval(ctx)
		if got.Passed || got.ReasonCode != "model_not_active" {
			t.Errorf("status %q = %+v, want fail model_not_active", status, got)
		}
	}
}

func TestPredictionFreshRule(t *testing.T) {
	tests := []struct {
		name       string
		asOf       time.Time
		now        time.Time
		maxAge     int
		wantPassed bool
		wantCode   string
	}{
		{"same day", time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC), 3, true, ""},
		{"exactly max age", time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC), 3, true, ""},
		{"stale", time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC), 3, false, "prediction_stale"},
		{"future", time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC), 3, false, "prediction_in_future"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := ruleContext()
			ctx.Prediction.AsOfDate = tt.asOf
			ctx.Now = tt.now
			ctx.MaxAgeDays = tt.maxAge
			got := (predictionFreshRule{}).Eval(ctx)
			if got.Passed != tt.wantPassed || got.ReasonCode != tt.wantCode {
				t.Errorf("fresh = %+v, want passed=%v code=%q", got, tt.wantPassed, tt.wantCode)
			}
		})
	}
}

func TestMinConfidenceRule(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func(*RuleContext)
		wantPassed bool
		wantCode   string
	}{
		{"model threshold met", func(*RuleContext) {}, true, ""},
		{"model threshold missed", func(c *RuleContext) { c.Prediction.Probabilities["UP"] = 0.4 }, false, "below_min_confidence"},
		{"default threshold missed", func(c *RuleContext) {
			c.Model.ConfidenceThreshold = nil
			c.DefaultMinConfidence = 0.7
		}, false, "below_min_confidence"},
		{"default threshold met at boundary", func(c *RuleContext) {
			c.Model.ConfidenceThreshold = nil
			c.Prediction.Probabilities["UP"] = 0.5
		}, true, ""},
		{"missing probability", func(c *RuleContext) { c.Prediction.Probabilities = map[string]float64{"DOWN": 1} }, false, "missing_probability"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := ruleContext()
			tt.mutate(&ctx)
			got := (minConfidenceRule{}).Eval(ctx)
			if got.Passed != tt.wantPassed || got.ReasonCode != tt.wantCode {
				t.Errorf("confidence = %+v, want passed=%v code=%q", got, tt.wantPassed, tt.wantCode)
			}
		})
	}
}

func TestClassMappingRule(t *testing.T) {
	tests := []struct {
		class      string
		wantPassed bool
		wantCode   string
		wantDetail string
	}{
		{"UP", true, "", "predicted class UP maps to OPEN"},
		{"DOWN", true, "", "predicted class DOWN maps to CLOSE"},
		{"STILL", true, "", "predicted class STILL maps to HOLD"},
		{"SIDEWAYS", false, "unknown_class", `predicted class "SIDEWAYS" has no action mapping`},
	}
	for _, tt := range tests {
		t.Run(tt.class, func(t *testing.T) {
			ctx := ruleContext()
			ctx.Prediction.PredictedClass = tt.class
			got := (classMappingRule{}).Eval(ctx)
			if got.Passed != tt.wantPassed || got.ReasonCode != tt.wantCode || got.Detail != tt.wantDetail {
				t.Errorf("mapping = %+v, want passed=%v code=%q detail=%q", got, tt.wantPassed, tt.wantCode, tt.wantDetail)
			}
		})
	}
}
