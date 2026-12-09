-- +goose Up

INSERT INTO instruments (ticker, name, kind, sector, exchange, profile, description, is_active) VALUES
    ('1155.KL', 'Maybank Investment Bank Berhad', 'stock', 'Banking', 'XKLS', 'dividend', 'Maybank Investment Bank Berhad - banking sector blue chip known for dividend yield.', true),
    ('0097.KL', 'ViTrox Semiconductor Berhad', 'stock', 'Semiconductor Equipment', 'XKLS', 'cyclical', 'ViTrox Semiconductor Berhad - semiconductor equipment maker known for cyclical demand.', true),
    ('^KLSE', 'FBM Kuala Lumpur Composite Index', 'index', NULL, 'XKLS', NULL, 'FBM Kuala Lumpur Composite Index - the benchmark index of the Bursa Malaysia market.', true);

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
    ('confidence_threshold', 'Confidence Threshold', 'model', 'A confidence threshold is the minimum probability required for a prediction to be accepted as valid.', NULL);

-- +goose Down
DELETE FROM glossary_terms;
DELETE FROM instruments;
