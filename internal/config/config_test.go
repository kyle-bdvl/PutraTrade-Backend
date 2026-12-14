package config

import (
	"path/filepath"
	"testing"
)

// clearInferenceEnv neutralizes every inference/rate-limit variable that
// could leak in from the developer's shell or .env, then applies env.
func clearInferenceEnv(t *testing.T, env map[string]string) {
	t.Helper()
	keys := []string{
		"APP_INFERENCE_BASE_URL", "APP_INFERENCE_API_KEY", "APP_INFERENCE_MODEL",
		"APP_INFERENCE_TIMEOUT", "APP_INFERENCE_MAX_TOOL_ITERATIONS",
		"APP_LLM_PROVIDER", "APP_LLM_MODEL", "APP_LLM_API_KEY",
		"APP_LLM_TIMEOUT", "APP_LLM_MAX_TOOL_ITERATIONS",
		"APP_RATE_LIMIT_STOCK_NEWS_PER_MIN", "APP_RATE_LIMIT_STOCK_NEWS_BURST",
		"APP_RATE_LIMIT_AGENT_PER_MIN", "APP_RATE_LIMIT_AGENT_BURST",
		"APP_DATABASE_DSN", "GOOSE_DBSTRING",
	}
	for _, k := range keys {
		t.Setenv(k, "")
	}
	t.Setenv("APP_DATABASE_DSN", "postgres://test:test@localhost:5432/test")
	for k, v := range env {
		t.Setenv(k, v)
	}
}

func loadTestConfig(t *testing.T) Config {
	t.Helper()
	c, err := Load(filepath.Join(t.TempDir(), "absent.env"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func TestLoadInferenceLegacyLLMFallback(t *testing.T) {
	clearInferenceEnv(t, map[string]string{
		"APP_LLM_PROVIDER": "deepseek",
		"APP_LLM_MODEL":    "deepseek-chat",
		"APP_LLM_API_KEY":  "legacy-key",
	})
	c := loadTestConfig(t)
	if c.Inference.BaseURL != "https://api.deepseek.com/v1" {
		t.Errorf("BaseURL = %q, want deepseek v1", c.Inference.BaseURL)
	}
	if c.Inference.Model != "deepseek-chat" || c.Inference.APIKey != "legacy-key" {
		t.Errorf("Model/APIKey = %q/%q", c.Inference.Model, c.Inference.APIKey)
	}
}

func TestLoadInferenceNewVarsWinOverLegacy(t *testing.T) {
	clearInferenceEnv(t, map[string]string{
		"APP_LLM_PROVIDER":         "gemini",
		"APP_INFERENCE_BASE_URL":   "https://example.invalid/v1",
		"APP_INFERENCE_MODEL":      "custom-model",
		"APP_RATE_LIMIT_AGENT_PER_MIN": "7",
	})
	c := loadTestConfig(t)
	if c.Inference.BaseURL != "https://example.invalid/v1" || c.Inference.Model != "custom-model" {
		t.Errorf("inference = %+v", c.Inference)
	}
	if c.RateLimit.StockNewsPerMin != 7 {
		t.Errorf("StockNewsPerMin = %d, want legacy fallback 7", c.RateLimit.StockNewsPerMin)
	}
}
