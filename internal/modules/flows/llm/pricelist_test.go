package llm

import (
	"testing"
)

const testList = `{
 "sample_spec": {"litellm_provider": "one of https://docs.litellm.ai/docs/providers", "input_cost_per_token": 0.0, "mode": "chat"},
 "gpt-test": {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": 1.25e-06, "output_cost_per_token": 1e-05, "cache_read_input_token_cost": 1.25e-07,
  "input_cost_per_token_above_200k_tokens": 2.5e-06, "output_cost_per_token_above_200k_tokens": 1.5e-05, "input_cost_per_token_above_200k_tokens_batches": 1e-06},
 "gemini/gemini-test": {"litellm_provider": "gemini", "mode": "chat", "input_cost_per_token": 3e-07, "output_cost_per_token": 2.5e-06},
 "deepseek-chat": {"litellm_provider": "deepseek", "mode": "chat", "input_cost_per_token": 9e-07, "output_cost_per_token": 1e-06},
 "deepseek/deepseek-chat": {"litellm_provider": "deepseek", "mode": "chat", "input_cost_per_token": 2.8e-07, "input_cost_per_token_cache_hit": 2.8e-08, "output_cost_per_token": 4.2e-07},
 "voyage/voyage-test": {"litellm_provider": "voyage", "mode": "embedding", "input_cost_per_token": 6e-08, "output_cost_per_token": 0.0},
 "xai/free-test": {"litellm_provider": "xai", "mode": "chat", "input_cost_per_token": 0.0, "output_cost_per_token": 0.0},
 "xai/negative": {"litellm_provider": "xai", "mode": "chat", "input_cost_per_token": -1e-06, "output_cost_per_token": 1e-06},
 "gpt-image-test": {"litellm_provider": "openai", "mode": "image_generation", "input_cost_per_token": 5e-06},
 "azure/gpt-test": {"litellm_provider": "azure", "mode": "chat", "input_cost_per_token": 9e-06, "output_cost_per_token": 9e-06},
 "ollama/llama": {"litellm_provider": "ollama", "mode": "chat", "input_cost_per_token": 1e-06, "output_cost_per_token": 1e-06},
 "broken": 7
}`

func TestParsePriceList(t *testing.T) {
	list, err := ParsePriceList([]byte(testList))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Price{}
	for _, p := range list {
		got[p.Provider+" "+p.Model] = p.Price
	}
	want := map[string]Price{
		"ai_openai gpt-test": {Input: 1.25, Output: 10, CacheRead: 0.125, CacheWrite: 1.25, LongAbove: 200_000, LongInput: 2.5, LongOutput: 15},
		// Cached tokens cost the input price where the list has none.
		"ai_gemini gemini-test":     {Input: 0.3, Output: 2.5, CacheRead: 0.3, CacheWrite: 0.3},
		"ai_deepseek deepseek-chat": {Input: 0.28, Output: 0.42, CacheRead: 0.028, CacheWrite: 0.28},
		"ai_voyage voyage-test":     {Input: 0.06, CacheRead: 0.06, CacheWrite: 0.06},
	}
	if len(got) != len(want) {
		t.Fatalf("prices = %+v", got)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %+v, want %+v", k, got[k], w)
		}
	}
	for _, bad := range []string{"", "[]", "<html>", "{}", `{"azure/x":{"litellm_provider":"azure","mode":"chat","input_cost_per_token":1}}`} {
		if _, err := ParsePriceList([]byte(bad)); err == nil {
			t.Errorf("%q was taken for a price list", bad)
		}
	}
}
