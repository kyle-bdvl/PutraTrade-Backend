package decision

import (
	"fmt"
	"strings"
	"time"

	"putra-trade/internal/store"
)

// RulesVersion is the version stamped on every decision's rules_evaluated.
const RulesVersion = "v1"

// RuleResult is one rule's outcome. ReasonCode is empty when the rule passes.
type RuleResult struct {
	Rule       string
	Passed     bool
	ReasonCode string
	Detail     string
}

// RuleContext carries everything a rule needs: the prediction under
// evaluation, its producing model, the evaluation time and the configured
// thresholds ([OPEN] #3 defaults: max age 3 days, default min confidence 0.5).
type RuleContext struct {
	Prediction           store.Prediction
	Model                store.MLModel
	Now                  time.Time
	MaxAgeDays           int
	DefaultMinConfidence float64
}

// Rule is one decision rule. Rules run in a fixed order and ALL results are
// stored in rules_evaluated.
type Rule interface {
	Name() string
	Eval(ctx RuleContext) RuleResult
}

// DefaultRules returns the v1 rules in their fixed evaluation order.
func DefaultRules() []Rule {
	return []Rule{
		modelActiveRule{},
		predictionFreshRule{},
		minConfidenceRule{},
		classMappingRule{},
	}
}

// --- Rule 1: model_active -------------------------------------------------

// modelActiveRule requires the producing model to be active.
type modelActiveRule struct{}

func (modelActiveRule) Name() string { return "model_active" }

func (modelActiveRule) Eval(ctx RuleContext) RuleResult {
	if ctx.Model.Status == "active" {
		return RuleResult{Rule: "model_active", Passed: true, Detail: fmt.Sprintf("model %s %s is active", ctx.Model.Name, ctx.Model.Version)}
	}
	return RuleResult{
		Rule:       "model_active",
		Passed:     false,
		ReasonCode: "model_not_active",
		Detail:     fmt.Sprintf("model %s %s has status %q, not active", ctx.Model.Name, ctx.Model.Version, ctx.Model.Status),
	}
}

// --- Rule 2: prediction_fresh ---------------------------------------------

// predictionFreshRule bounds the prediction's calendar age at evaluation
// time: age = dateOnly(Now) - dateOnly(AsOfDate) in calendar days, and must
// be within MaxAgeDays (default 3). Calendar days (not trading days) are used
// because the config value is in days and there is no trading-calendar
// dependency in v1; this is documented, deterministic behaviour.
type predictionFreshRule struct{}

func (predictionFreshRule) Name() string { return "prediction_fresh" }

func (predictionFreshRule) Eval(ctx RuleContext) RuleResult {
	maxAge := ctx.MaxAgeDays
	if maxAge <= 0 {
		maxAge = 3
	}
	ageDays := int(dateOnly(ctx.Now).Sub(dateOnly(ctx.Prediction.AsOfDate)).Hours() / 24)
	if ageDays < 0 {
		return RuleResult{
			Rule:       "prediction_fresh",
			Passed:     false,
			ReasonCode: "prediction_in_future",
			Detail:     fmt.Sprintf("prediction as-of %s is after evaluation date %s", ctx.Prediction.AsOfDate.Format("2006-01-02"), dateOnly(ctx.Now).Format("2006-01-02")),
		}
	}
	if ageDays > maxAge {
		return RuleResult{
			Rule:       "prediction_fresh",
			Passed:     false,
			ReasonCode: "prediction_stale",
			Detail:     fmt.Sprintf("prediction is %d calendar days old (as of %s), exceeding max age %d days", ageDays, ctx.Prediction.AsOfDate.Format("2006-01-02"), maxAge),
		}
	}
	return RuleResult{
		Rule:   "prediction_fresh",
		Passed: true,
		Detail: fmt.Sprintf("prediction is %d calendar days old (as of %s), within max age %d days", ageDays, ctx.Prediction.AsOfDate.Format("2006-01-02"), maxAge),
	}
}

// --- Rule 3: min_confidence -----------------------------------------------

// minConfidenceRule requires the predicted class's probability to meet the
// model's confidence threshold when set, else the configured default (0.5).
type minConfidenceRule struct{}

func (minConfidenceRule) Name() string { return "min_confidence" }

func (minConfidenceRule) Eval(ctx RuleContext) RuleResult {
	threshold := ctx.DefaultMinConfidence
	if threshold <= 0 {
		threshold = 0.5
	}
	thresholdSource := "configured default"
	if ctx.Model.ConfidenceThreshold != nil {
		threshold = *ctx.Model.ConfidenceThreshold
		thresholdSource = "model threshold"
	}
	class := ctx.Prediction.PredictedClass
	prob, ok := ctx.Prediction.Probabilities[class]
	if !ok {
		return RuleResult{
			Rule:       "min_confidence",
			Passed:     false,
			ReasonCode: "missing_probability",
			Detail:     fmt.Sprintf("no probability recorded for predicted class %s", class),
		}
	}
	if prob >= threshold {
		return RuleResult{
			Rule:   "min_confidence",
			Passed: true,
			Detail: fmt.Sprintf("predicted class %s probability %.2f meets %s %.2f", class, prob, thresholdSource, threshold),
		}
	}
	return RuleResult{
		Rule:       "min_confidence",
		Passed:     false,
		ReasonCode: "below_min_confidence",
		Detail:     fmt.Sprintf("predicted class %s probability %.2f is below %s %.2f", class, prob, thresholdSource, threshold),
	}
}

// --- Rule 4: class_mapping ------------------------------------------------

// classMappingRule maps the predicted class to a proposed action:
// UP -> OPEN, DOWN -> CLOSE, STILL -> HOLD (chosen over NO_ACTION so a fresh,
// confident STILL records an explicit hold decision; [OPEN] #3 left this
// ambiguous). An unknown class fails and yields NO_ACTION.
type classMappingRule struct{}

func (classMappingRule) Name() string { return "class_mapping" }

func (classMappingRule) Eval(ctx RuleContext) RuleResult {
	class := ctx.Prediction.PredictedClass
	switch class {
	case "UP":
		return RuleResult{Rule: "class_mapping", Passed: true, Detail: "predicted class UP maps to OPEN"}
	case "DOWN":
		return RuleResult{Rule: "class_mapping", Passed: true, Detail: "predicted class DOWN maps to CLOSE"}
	case "STILL":
		return RuleResult{Rule: "class_mapping", Passed: true, Detail: "predicted class STILL maps to HOLD"}
	default:
		return RuleResult{
			Rule:       "class_mapping",
			Passed:     false,
			ReasonCode: "unknown_class",
			Detail:     fmt.Sprintf("predicted class %q has no action mapping", class),
		}
	}
}

// mappedAction returns the action for a predicted class, or NO_ACTION for an
// unknown class.
func mappedAction(class string) string {
	switch class {
	case "UP":
		return "OPEN"
	case "DOWN":
		return "CLOSE"
	case "STILL":
		return "HOLD"
	default:
		return "NO_ACTION"
	}
}

// determineAction is the deterministic action rule: any failed rule yields
// NO_ACTION; otherwise the class mapping decides.
func determineAction(class string, results []RuleResult) string {
	for _, r := range results {
		if !r.Passed {
			return "NO_ACTION"
		}
	}
	return mappedAction(class)
}

// summarize builds the deterministic, rule-generated summary (never LLM text).
func summarize(ticker string, pred store.Prediction, action string, results []RuleResult) string {
	if action == "NO_ACTION" {
		var failed []string
		for _, r := range results {
			if !r.Passed {
				failed = append(failed, fmt.Sprintf("%s failed: %s", r.Rule, r.Detail))
			}
		}
		if len(failed) == 0 {
			return fmt.Sprintf("No action proposed for %s (predicted %s).", ticker, pred.PredictedClass)
		}
		return fmt.Sprintf("No action proposed for %s (predicted %s): %s.", ticker, pred.PredictedClass, strings.Join(failed, "; "))
	}
	return fmt.Sprintf("%s proposed for %s based on predicted %s: all %d rules passed.", action, ticker, pred.PredictedClass, len(results))
}

// dateOnly returns the UTC midnight of the given day.
func dateOnly(value time.Time) time.Time {
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
