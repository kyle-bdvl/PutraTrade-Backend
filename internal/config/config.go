package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config is the application configuration. Nested sections are bound to
// environment variables via the envPrefix tag of each section, e.g. the ML
// section binds APP_ML_ADDR, APP_ML_TLS and APP_ML_PREDICT_TIMEOUT.
type Config struct {
	Environment string `env:"ENVIRONMENT"`

	Server   ServerConfig   `envPrefix:"APP_SERVER_"`
	Database DatabaseConfig `envPrefix:"APP_DATABASE_"`
	Auth     AuthConfig     `envPrefix:"APP_AUTH_"`
	ML       MLConfig       `envPrefix:"APP_ML_"`
	LLM      LLMConfig      `envPrefix:"APP_LLM_"`
	News     NewsConfig     `envPrefix:"APP_NEWS_"`
	Agent    AgentConfig    `envPrefix:"APP_AGENT_"`
	Decision DecisionConfig `envPrefix:"APP_DECISION_"`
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
	Addr           string        `env:"ADDR" envDefault:"ml-server:50051"`
	TLS            bool          `env:"TLS"`
	PredictTimeout time.Duration `env:"PREDICT_TIMEOUT" envDefault:"20s"`
}

type LLMConfig struct {
	Provider          string        `env:"PROVIDER" envDefault:"gemini"`
	Model             string        `env:"MODEL" envDefault:""`
	APIKey            string        `env:"API_KEY" envDefault:""`
	Timeout           time.Duration `env:"TIMEOUT" envDefault:"45s"`
	MaxToolIterations int           `env:"MAX_TOOL_ITERATIONS" envDefault:"6"`
}

type NewsConfig struct {
	Provider string `env:"PROVIDER" envDefault:"noop"`
	APIKey   string `env:"API_KEY" envDefault:""`
}

type AgentConfig struct {
	ToolTimeout         time.Duration `env:"TOOL_TIMEOUT" envDefault:"10s"`
	ToolResultMaxBytes  int           `env:"TOOL_RESULT_MAX_BYTES" envDefault:"16384"`
	MaxUserMessageChars int           `env:"MAX_USER_MESSAGE_CHARS" envDefault:"2000"`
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
		LLM: LLMConfig{
			Provider:          "gemini",
			Timeout:           45 * time.Second,
			MaxToolIterations: 6,
		},
		News: NewsConfig{
			Provider: "noop",
		},
		Agent: AgentConfig{
			ToolTimeout:         10 * time.Second,
			ToolResultMaxBytes:  16384,
			MaxUserMessageChars: 2000,
		},
		Decision: DecisionConfig{
			PredictionMaxAgeDays: 3,
			DefaultMinConfidence: 0.5,
		},
	}
}

// Load reads the configuration from environment variables.
func Load(path string) (Config, error) {
	c := Default()

	if err := env.Parse(&c); err != nil {
		return Config{}, err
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

	return errors.Join(invalid...)
}
