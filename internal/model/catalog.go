package model

import "strings"

// featureDefinition is the locally seeded metadata for one model feature. The
// ML server returns only ordered feature names; display names, categories,
// formulas and glossary links live here.
type featureDefinition struct {
	DisplayName string
	Category    string
	Formula     string
	GlossaryKey *string
}

// featureCatalog is keyed by model name and then by feature key. The same key
// can be defined differently per model (see price_to_sma20), so per-model
// entries take precedence over the "default" bucket.
var featureCatalog = map[string]map[string]featureDefinition{
	"maybank_xgb": {
		"price_to_sma20": {
			DisplayName: "Price vs SMA20",
			Category:    "trend",
			Formula:     "(Close / SMA20) - 1",
			GlossaryKey: glossaryKey("sma"),
		},
	},
	"vitrox_xgb": {
		"price_to_sma20": {
			DisplayName: "Price vs SMA20 (ATR-normalized)",
			Category:    "trend",
			Formula:     "(Close - SMA20) / (ATR14 + 1e-8)",
			GlossaryKey: glossaryKey("sma"),
		},
	},
	"default": {
		"rsi_14": {
			DisplayName: "RSI (14)",
			Category:    "momentum",
			Formula:     "Wilder's Relative Strength Index over 14 periods",
			GlossaryKey: glossaryKey("rsi"),
		},
		"macd": {
			DisplayName: "MACD",
			Category:    "momentum",
			Formula:     "EMA(12) - EMA(26), with a 9-period signal line",
			GlossaryKey: glossaryKey("macd"),
		},
		"sma_20": {
			DisplayName: "SMA (20)",
			Category:    "trend",
			Formula:     "mean(Close, 20)",
			GlossaryKey: glossaryKey("sma"),
		},
		"price_to_sma20": {
			DisplayName: "Price vs SMA20",
			Category:    "trend",
			Formula:     "(Close / SMA20) - 1",
			GlossaryKey: glossaryKey("sma"),
		},
		"adx_14": {
			DisplayName: "ADX (14)",
			Category:    "trend",
			Formula:     "14-period Average Directional Index",
			GlossaryKey: glossaryKey("adx"),
		},
		"atr_14": {
			DisplayName: "ATR (14)",
			Category:    "volatility",
			Formula:     "14-period Average True Range",
			GlossaryKey: glossaryKey("atr"),
		},
		"volatility_20": {
			DisplayName: "Volatility (20)",
			Category:    "risk",
			Formula:     "standard deviation of returns over 20 periods",
			GlossaryKey: glossaryKey("volatility"),
		},
		"volume_ratio": {
			DisplayName: "Volume Ratio",
			Category:    "volume",
			Formula:     "Volume / mean(Volume, 20)",
			GlossaryKey: glossaryKey("volume_ratio"),
		},
		"high_52_week_distance": {
			DisplayName: "Distance to 52-Week High",
			Category:    "price",
			Formula:     "(Close / Highest High over 52 weeks) - 1",
			GlossaryKey: glossaryKey("high_52_week"),
		},
		"relative_strength_klci": {
			DisplayName: "Relative Strength vs KLCI",
			Category:    "indexing",
			Formula:     "return(ticker, 20) - return(^KLSE, 20)",
			GlossaryKey: glossaryKey("relative_strength"),
		},
	},
}

// catalogFeature looks up a feature definition for a model. Per-model entries
// take precedence, then the default bucket.
func catalogFeature(modelName string, featureKey string) (featureDefinition, bool) {
	if features, ok := featureCatalog[strings.ToLower(modelName)]; ok {
		if definition, ok := features[featureKey]; ok {
			return definition, true
		}
	}
	if features, ok := featureCatalog["default"]; ok {
		if definition, ok := features[featureKey]; ok {
			return definition, true
		}
	}
	return featureDefinition{}, false
}

// glossaryKey returns a pointer to a glossary term key.
func glossaryKey(key string) *string {
	return &key
}
