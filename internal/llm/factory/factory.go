// Package factory builds the configured llm.Provider (D-06: the provider is
// chosen explicitly; there is no silent fallback to the mock).
package factory

import (
	"fmt"

	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/anthropic"
	"smartcampaigncomposer/internal/llm/mock"
)

// New returns the provider selected by cfg.Provider.
func New(cfg config.LLM) (llm.Provider, error) {
	ecfg := llm.Config{Timeout: cfg.Timeout, MaxRepairAttempts: cfg.MaxRepairAttempts}
	switch cfg.Provider {
	case config.LLMProviderMock:
		return llm.NewEngine(mock.New(), ecfg), nil
	case config.LLMProviderAnthropic:
		b, err := anthropic.New(anthropic.Config{APIKey: cfg.APIKey, Model: cfg.Model})
		if err != nil {
			return nil, fmt.Errorf("llm provider %q: %w", cfg.Provider, err)
		}
		return llm.NewEngine(b, ecfg), nil
	default:
		return nil, fmt.Errorf("llm provider %q is not supported; use %q or %q", cfg.Provider, config.LLMProviderMock, config.LLMProviderAnthropic)
	}
}
