package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the application configuration. Nested sections are bound to
// environment variables via the envPrefix tag of each section, e.g. the ML
// section binds APP_ML_ADDR, APP_ML_TLS and APP_ML_PREDICT_TIMEOUT.
type Config struct {
	Environment string `env:"ENVIRONMENT"`

	Server    ServerConfig    `envPrefix:"APP_SERVER_"`
	Database  DatabaseConfig  `envPrefix:"APP_DATABASE_"`
	Auth      AuthConfig      `envPrefix:"APP_AUTH_"`
	ML        MLConfig        `envPrefix:"APP_ML_"`
	Inference InferenceConfig `envPrefix:"APP_INFERENCE_"`
	News      NewsConfig      `envPrefix:"APP_NEWS_"`
	Decision  DecisionConfig  `envPrefix:"APP_DECISION_"`
	RateLimit RateLimitConfig `envPrefix:"APP_RATE_LIMIT_"`
}

type ServerConfig struct {
	Address         string        `env:"ADDRESS"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`
	ReadTimeout     time.Duration `env:"READ_TIMEOUT" envDefault:"15s"`
	WriteTimeout    time.Duration `env:"WRITE_TIMEOUT" envDefault:"60s"`
}

type DatabaseConfig struct {
	DSN string `env:"DSN" envDefault:""`
}

type AuthConfig struct {
	JWTSecret string        `env:"JWT_SECRET" envDefault:""`
	AccessTTL time.Duration `env:"ACCESS_TTL" envDefault:"24h"`
}

type MLConfig struct {
	Addr           string        `env:"APP_ML_ADDR" envDefault:"90.0.0.00.0.0:50051"`
	TLS            bool          `env:"TLS"`
	PredictTimeout time.Duration `env:"PREDICT_TIMEOUT" envDefault:"20s"`
}

// InferenceConfig holds the OpenAI-compatible Chat Completions endpoint
// (pkg/inference) used for the stock-news tool loop. BaseURL is the API
// base (e.g. https://generativelanguage.googleapis.com/v1beta/openai,
// https://api.deepseek.com/v1); /chat/completions is appended by the client.
type InferenceConfig struct {
	BaseURL           string        `env:"APP_LLM_BASE_URL" envDefault:""`
	APIKey            string        `env:"APP_LLM_API_KEY" envDefault:""`
	Model             string        `env:"APP_LLM_MODEL" envDefault:""`
	Timeout           time.Duration `env:"TIMEOUT" envDefault:"45s"`
	MaxToolIterations int           `env:"MAX_TOOL_ITERATIONS" envDefault:"6"`
}

type NewsConfig struct {
	Provider string `env:"PROVIDER" envDefault:"noop"`
	APIKey   string `env:"API_KEY" envDefault:""`
}

// RateLimitConfig holds the per-user token-bucket limits applied strictly to
// POST /predictions and to POST /agent/stock-news. Values are requests per
// minute plus an allowed burst.
type RateLimitConfig struct {
	PredictionPerMin int `env:"PREDICTION_PER_MIN" envDefault:"10"`
	PredictionBurst  int `env:"PREDICTION_BURST" envDefault:"5"`
	StockNewsPerMin  int `env:"STOCK_NEWS_PER_MIN" envDefault:"30"`
	StockNewsBurst   int `env:"STOCK_NEWS_BURST" envDefault:"10"`
}

type DecisionConfig struct {
	PredictionMaxAgeDays int     `env:"PREDICTION_MAX_AGE_DAYS" envDefault:"3"`
	DefaultMinConfidence float64 `env:"DEFAULT_MIN_CONFIDENCE" envDefault:"0.5"`
}

// Default returns the development defaults.
func Default() Config {
	return Config{
		Environment: "development",
		Server: ServerConfig{
			Address:         ":8080",
			ShutdownTimeout: 10 * time.Second,
			ReadTimeout:     15 * time.Second,
			WriteTimeout:    60 * time.Second,
		},
		Database: DatabaseConfig{
			DSN: "",
		},
		Auth: AuthConfig{
			JWTSecret: "",
			AccessTTL: 24 * time.Hour,
		},
		ML: MLConfig{
			Addr:           "ml-server:50051",
			PredictTimeout: 20 * time.Second,
		},
		Inference: InferenceConfig{
			Timeout:           45 * time.Second,
			MaxToolIterations: 6,
		},
		News: NewsConfig{
			Provider: "noop",
		},
		Decision: DecisionConfig{
			PredictionMaxAgeDays: 3,
			DefaultMinConfidence: 0.5,
		},
		RateLimit: RateLimitConfig{
			PredictionPerMin: 10,
			PredictionBurst:  5,
			StockNewsPerMin:  30,
			StockNewsBurst:   10,
		},
	}
}

// Load reads the configuration from the .env file (if present) and environment variables.
func Load(path string) (Config, error) {
	loadEnv(path)

	c := Default()

	if v := os.Getenv("ENVIRONMENT"); v != "" {
		c.Environment = v
	}

	// Server
	if v := os.Getenv("APP_SERVER_ADDRESS"); v != "" {
		c.Server.Address = v
	}
	if v := os.Getenv("APP_SERVER_SHUTDOWN_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.Server.ShutdownTimeout = d
		}
	}
	if v := os.Getenv("APP_SERVER_READ_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.Server.ReadTimeout = d
		}
	}
	if v := os.Getenv("APP_SERVER_WRITE_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.Server.WriteTimeout = d
		}
	}

	// Database
	if v := os.Getenv("APP_DATABASE_DSN"); v != "" {
		c.Database.DSN = v
	}
	if c.Database.DSN == "" {
		if dsn := os.Getenv("GOOSE_DBSTRING"); dsn != "" {
			c.Database.DSN = dsn
		}
	}

	// Auth
	if v := os.Getenv("APP_AUTH_JWT_SECRET"); v != "" {
		c.Auth.JWTSecret = v
	}
	if v := os.Getenv("APP_AUTH_ACCESS_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.Auth.AccessTTL = d
		}
	}

	// ML
	if v := os.Getenv("APP_ML_ADDR"); v != "" {
		c.ML.Addr = v
	}
	if v := os.Getenv("APP_ML_TLS"); v != "" {
		if b, err := parseBool(v); err == nil {
			c.ML.TLS = b
		}
	}
	if v := os.Getenv("APP_ML_PREDICT_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.ML.PredictTimeout = d
		}
	}

	// Inference (Chat Completions). Legacy APP_LLM_* variables are still
	// honoured as fallbacks so existing .env files keep working: the old
	// provider name maps to its OpenAI-compatible base URL.
	if v := os.Getenv("APP_INFERENCE_BASE_URL"); v != "" {
		c.Inference.BaseURL = v
	}
	if c.Inference.BaseURL == "" {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("APP_LLM_PROVIDER"))) {
		case "gemini":
			c.Inference.BaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"
		case "deepseek":
			c.Inference.BaseURL = "https://api.deepseek.com/v1"
		case "openai":
			c.Inference.BaseURL = "https://api.openai.com/v1"
		}
	}
	if v := os.Getenv("APP_INFERENCE_API_KEY"); v != "" {
		c.Inference.APIKey = v
	} else if v := os.Getenv("APP_LLM_API_KEY"); v != "" {
		c.Inference.APIKey = v
	}
	if v := os.Getenv("APP_INFERENCE_MODEL"); v != "" {
		c.Inference.Model = v
	} else if v := os.Getenv("APP_LLM_MODEL"); v != "" {
		c.Inference.Model = v
	}
	if v := os.Getenv("APP_INFERENCE_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.Inference.Timeout = d
		}
	} else if v := os.Getenv("APP_LLM_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.Inference.Timeout = d
		}
	}
	if v := os.Getenv("APP_INFERENCE_MAX_TOOL_ITERATIONS"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.Inference.MaxToolIterations = n
		}
	} else if v := os.Getenv("APP_LLM_MAX_TOOL_ITERATIONS"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.Inference.MaxToolIterations = n
		}
	}

	// News
	if v := os.Getenv("APP_NEWS_PROVIDER"); v != "" {
		c.News.Provider = v
	}
	if v := os.Getenv("APP_NEWS_API_KEY"); v != "" {
		c.News.APIKey = v
	}

	// Decision
	if v := os.Getenv("APP_DECISION_PREDICTION_MAX_AGE_DAYS"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.Decision.PredictionMaxAgeDays = n
		}
	}
	if v := os.Getenv("APP_DECISION_DEFAULT_MIN_CONFIDENCE"); v != "" {
		if f, err := parseFloat(v); err == nil {
			c.Decision.DefaultMinConfidence = f
		}
	}

	// Rate limits
	if v := os.Getenv("APP_RATE_LIMIT_PREDICTION_PER_MIN"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.RateLimit.PredictionPerMin = n
		}
	}
	if v := os.Getenv("APP_RATE_LIMIT_PREDICTION_BURST"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.RateLimit.PredictionBurst = n
		}
	}
	// Legacy APP_RATE_LIMIT_AGENT_* names are honoured as fallbacks.
	if v := os.Getenv("APP_RATE_LIMIT_STOCK_NEWS_PER_MIN"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.RateLimit.StockNewsPerMin = n
		}
	} else if v := os.Getenv("APP_RATE_LIMIT_AGENT_PER_MIN"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.RateLimit.StockNewsPerMin = n
		}
	}
	if v := os.Getenv("APP_RATE_LIMIT_STOCK_NEWS_BURST"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.RateLimit.StockNewsBurst = n
		}
	} else if v := os.Getenv("APP_RATE_LIMIT_AGENT_BURST"); v != "" {
		if n, err := parseInt(v); err == nil {
			c.RateLimit.StockNewsBurst = n
		}
	}

	return c, c.Validate()
}

// Validate checks the required configuration values.
func (c Config) Validate() error {
	var invalid []error

	check := func(field string, ok bool) {
		if !ok {
			invalid = append(invalid, fmt.Errorf("%s is invalid", field))
		}
	}

	check(
		"environment",
		c.Environment == "production" || c.Environment == "development",
	)

	check("server.address", c.Server.Address != "")
	check("server.shutdown_timeout", c.Server.ShutdownTimeout > 0)

	check("database.dsn", c.Database.DSN != "")

	check("ratelimit.prediction_per_min", c.RateLimit.PredictionPerMin > 0)
	check("ratelimit.prediction_burst", c.RateLimit.PredictionBurst > 0)
	check("ratelimit.stock_news_per_min", c.RateLimit.StockNewsPerMin > 0)
	check("ratelimit.stock_news_burst", c.RateLimit.StockNewsBurst > 0)

	return errors.Join(invalid...)
}

// FindProjectRoot locates the repository root containing go.mod starting from the working directory.
func FindProjectRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "."
}

func loadEnv(path string) {
	if path == "" {
		candidate := filepath.Join(FindProjectRoot(), ".env")
		if _, err := os.Stat(candidate); err == nil {
			path = candidate
		} else {
			path = ".env"
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			k := strings.TrimSpace(parts[0])
			v := strings.TrimSpace(parts[1])
			v = strings.Trim(v, `"'`)
			if os.Getenv(k) == "" {
				_ = os.Setenv(k, v)
			}
		}
	}
}

func parseBool(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "y", "on":
		return true, nil
	case "0", "false", "no", "n", "off":
		return false, nil
	default:
		return strconv.ParseBool(v)
	}
}

func parseInt(v string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, err
	}
	return n, nil
}

func parseFloat(v string) (float64, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return 0, err
	}
	return f, nil
}
