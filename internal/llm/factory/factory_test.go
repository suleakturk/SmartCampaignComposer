package factory_test

import (
	"context"
	"testing"
	"time"

	"smartcampaigncomposer/internal/config"
	"smartcampaigncomposer/internal/llm"
	"smartcampaigncomposer/internal/llm/factory"
)

func TestNew(t *testing.T) {
	base := config.LLM{Model: "claude-sonnet-5-5", Timeout: time.Second, MaxRepairAttempts: 2}
	for name, tc := range map[string]struct {
		mut     func(*config.LLM)
		wantErr bool
	}{
		"mock needs no key":      {func(c *config.LLM) { c.Provider = config.LLMProviderMock }, false},
		"anthropic with key":     {func(c *config.LLM) { c.Provider = config.LLMProviderAnthropic; c.APIKey = "k" }, false},
		"anthropic without key":  {func(c *config.LLM) { c.Provider = config.LLMProviderAnthropic }, true},
		"empty provider":         {func(c *config.LLM) {}, true},
		"unknown provider":       {func(c *config.LLM) { c.Provider = "openai" }, true},
		"provider name is exact": {func(c *config.LLM) { c.Provider = "mock "; c.APIKey = "k" }, true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := base
			tc.mut(&cfg)
			p, err := factory.New(cfg)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tc.wantErr)
			}
			if err == nil && p == nil {
				t.Fatal("nil provider")
			}
		})
	}
}

func TestNew_MockWorksEndToEnd(t *testing.T) {
	p, err := factory.New(config.LLM{Provider: config.LLMProviderMock, Timeout: time.Second, MaxRepairAttempts: 2})
	if err != nil {
		t.Fatal(err)
	}
	prop, u, err := p.GenerateSegment(context.Background(), llm.SegmentRequest{Brief: "Ankara", Cities: []llm.City{{Code: "ankara", Name: "Ankara"}}})
	if err != nil || !prop.Valid() || u.Provider != "mock" {
		t.Fatalf("err = %v, proposal = %+v, usage = %+v", err, prop, u)
	}
}
