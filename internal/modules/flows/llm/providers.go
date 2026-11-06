package llm

import (
	"errors"
	"fmt"
	"strings"
)

// Provider is a kind of model service and its Credential type.
type Provider struct {
	// Name is the Credential type: ai_anthropic, ai_openai and so on.
	Name  string `json:"name"`
	Title string `json:"title"`
	// API is anthropic, openai (Chat Completions) or gemini.
	API string `json:"api"`
	// BaseURL is where requests go unless the Credential names another.
	BaseURL string `json:"baseUrl"`
	// Host is the default allowed host for the Credential.
	Host string `json:"host"`
	// Models are suggestions; any model name the provider serves works.
	Models []string `json:"models"`
}

// Providers are the model services AI nodes reach, bring your own key.
var Providers = []Provider{
	{Name: "ai_anthropic", Title: "Anthropic", API: "anthropic", BaseURL: "https://api.anthropic.com", Host: "api.anthropic.com",
		Models: []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-1"}},
	{Name: "ai_openai", Title: "OpenAI", API: "openai", BaseURL: "https://api.openai.com/v1", Host: "api.openai.com",
		Models: []string{}},
	{Name: "ai_xai", Title: "xAI Grok", API: "openai", BaseURL: "https://api.x.ai/v1", Host: "api.x.ai",
		Models: []string{}},
	{Name: "ai_deepseek", Title: "DeepSeek", API: "openai", BaseURL: "https://api.deepseek.com", Host: "api.deepseek.com",
		Models: []string{"deepseek-chat", "deepseek-reasoner"}},
	{Name: "ai_mistral", Title: "Mistral", API: "openai", BaseURL: "https://api.mistral.ai/v1", Host: "api.mistral.ai",
		Models: []string{}},
	{Name: "ai_gemini", Title: "Google Gemini", API: "gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta", Host: "generativelanguage.googleapis.com",
		Models: []string{}},
	{Name: "ai_ollama", Title: "Ollama", API: "openai", BaseURL: "http://localhost:11434/v1", Host: "localhost:11434",
		Models: []string{}},
	{Name: "ai_openai_compatible", Title: "OpenAI-compatible", API: "openai",
		Models: []string{}},
}

// ProviderNames are the AI Credential types.
func ProviderNames() []string {
	out := make([]string, len(Providers))
	for i, p := range Providers {
		out[i] = p.Name
	}
	return out
}

// ProviderOf finds a provider by its Credential type.
func ProviderOf(credentialType string) (Provider, bool) {
	for _, p := range Providers {
		if p.Name == credentialType {
			return p, true
		}
	}
	return Provider{}, false
}

// New is a model of a provider, reached at baseURL (the provider's own
// when empty) through doer.
func New(p Provider, baseURL, model string, doer Doer) (Model, error) {
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("choose a model")
	}
	if baseURL == "" {
		baseURL = p.BaseURL
	}
	if baseURL == "" {
		return nil, fmt.Errorf("give the %s Credential a base URL", p.Title)
	}
	baseURL = strings.TrimRight(baseURL, "/")
	switch p.API {
	case "anthropic":
		return newAnthropic(baseURL, model, doer), nil
	case "openai":
		return &openAI{provider: p.Title, base: baseURL, model: model, doer: doer}, nil
	case "gemini":
		return &gemini{base: baseURL, model: model, doer: doer}, nil
	}
	return nil, fmt.Errorf("%s is not a model provider", p.Name)
}

// IsClaude says a model is one of Anthropic's, whichever way it is
// reached.
func IsClaude(model string) bool { return strings.HasPrefix(strings.ToLower(model), "claude-") }
