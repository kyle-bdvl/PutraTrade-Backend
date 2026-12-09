-- +goose Up

INSERT INTO instruments (ticker, name, kind, sector, exchange, profile, description, is_active) VALUES
    ('1155.KL', 'Maybank Investment Bank Berhad', 'stock', 'Banking', 'XKLS', 'dividend', 'Maybank Investment Bank Berhad - banking sector blue chip known for dividend yield.', true),
    ('0097.KL', 'ViTrox Semiconductor Berhad', 'stock', 'Semiconductor Equipment', 'XKLS', 'cyclical', 'ViTrox Semiconductor Berhad - semiconductor equipment maker known for cyclical demand.', true),
    ('^KLSE', 'FBM Kuala Lumpur Composite Index', 'index', NULL, 'XKLS', NULL, 'FBM Kuala Lumpur Composite Index - the benchmark index of the Bursa Malaysia market.', true)
ON CONFLICT (ticker) DO NOTHING;

INSERT INTO glossary_terms (key, title, category, beginner_description, how_to_read) VALUES
    ('rsi', 'Relative Strength Index (RSI)', 'momentum', 'The Relative Strength Index (RSI) is a momentum oscillator that measures the speed and magnitude of recent price changes to indicate overbought or oversold conditions.', NULL),
    ('macd', 'Moving Average Convergence Divergence (MACD)', 'momentum', 'The Moving Average Convergence Divergence (MACD) is a trend-following momentum indicator that tracks the relationship between two moving averages.', NULL),
    ('sma', 'Simple Moving Average (SMA)', 'trend', 'The Simple Moving Average (SMA) is the average of closing prices over a set period, used to identify trend direction.', NULL),
    ('adx', 'Average Directional Index (ADX)', 'trend', 'The Average Directional Index (ADX) measures the strength of a trend, not its direction.', NULL),
    ('atr', 'Average True Range (ATR)', 'volatility', 'The Average True Range (ATR) measures the average true range of price movement and is used to gauge volatility.', NULL),
    ('volatility', 'Volatility', 'risk', 'Volatility is the degree of variation in a trading price over time and is often measured by annualized standard deviation of returns.', NULL),
    ('volume_ratio', 'Volume Ratio', 'volume', 'The volume ratio compares current period volume to a baseline volume and helps confirm whether price moves are supported by participation.', NULL),
    ('high_52_week', '52-Week High', 'price', 'A 52-week high is the highest price an instrument has traded at over the past year and is often used as a reference point.', NULL),
    ('relative_strength', 'Relative Strength vs KLCI', 'indexing', 'Relative strength compares an instrument against the FBM Kuala Lumpur Composite Index to see if it is outperforming the market.', NULL),
    ('shap', 'SHAP', 'model', 'SHAP (SHapley Additive exPlanations) explains how each feature contributed to a machine learning prediction.', NULL),
    ('prediction_probability', 'Prediction Probability', 'model', 'A prediction probability is the model confidence that the predicted class will occur, expressed as a value between zero and one.', NULL),
    ('confidence_threshold', 'Confidence Threshold', 'model', 'A confidence threshold is the minimum probability required for a prediction to be accepted as valid.', NULL)
ON CONFLICT (key) DO NOTHING;

-- +goose Down
-- Only remove seed rows that nothing references yet: on a used database the
-- plain DELETEs below fail with FK violations (model_features.glossary_key,
-- market_bars/ml_models/predictions/news_article_instruments/decisions/
-- chat_sessions.instrument_id), which would break `goose down`/`redo`/`reset`.
-- Referenced seed rows are deliberately left in place rather than destroying
-- the rows that depend on them; a full reset drops the tables right after.
DELETE FROM glossary_terms g
WHERE g.key IN ('rsi', 'macd', 'sma', 'adx', 'atr', 'volatility', 'volume_ratio', 'high_52_week', 'relative_strength', 'shap', 'prediction_probability', 'confidence_threshold')
  AND NOT EXISTS (SELECT 1 FROM model_features mf WHERE mf.glossary_key = g.key);

DELETE FROM instruments i
WHERE i.ticker IN ('1155.KL', '0097.KL', '^KLSE')
  AND NOT EXISTS (SELECT 1 FROM market_bars mb WHERE mb.instrument_id = i.id)
  AND NOT EXISTS (SELECT 1 FROM ml_models m WHERE m.instrument_id = i.id)
  AND NOT EXISTS (SELECT 1 FROM predictions p WHERE p.instrument_id = i.id)
  AND NOT EXISTS (SELECT 1 FROM news_article_instruments nai WHERE nai.instrument_id = i.id)
  AND NOT EXISTS (SELECT 1 FROM decisions d WHERE d.instrument_id = i.id)
  AND NOT EXISTS (SELECT 1 FROM chat_sessions cs WHERE cs.instrument_id = i.id);
