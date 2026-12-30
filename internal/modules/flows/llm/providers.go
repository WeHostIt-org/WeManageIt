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
	// Chat says the provider serves chat models, for LLM Call and AI
	// Agent; Embeddings that it serves embedding models, for the RAG nodes
	// (docs/FLOWS-RAG.md), with EmbeddingModels as suggestions.
	Chat            bool     `json:"chat"`
	Embeddings      bool     `json:"embeddings"`
	EmbeddingModels []string `json:"embeddingModels"`
}

// Providers are the model services AI nodes reach, bring your own key.
var Providers = []Provider{
	{Name: "ai_anthropic", Title: "Anthropic", API: "anthropic", BaseURL: "https://api.anthropic.com", Host: "api.anthropic.com",
		Models: []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-1"}, Chat: true, EmbeddingModels: []string{}},
	{Name: "ai_openai", Title: "OpenAI", API: "openai", BaseURL: "https://api.openai.com/v1", Host: "api.openai.com",
		Models: []string{}, Chat: true, Embeddings: true, EmbeddingModels: []string{"text-embedding-3-small", "text-embedding-3-large"}},
	{Name: "ai_xai", Title: "xAI Grok", API: "openai", BaseURL: "https://api.x.ai/v1", Host: "api.x.ai",
		Models: []string{}, Chat: true, EmbeddingModels: []string{}},
	{Name: "ai_deepseek", Title: "DeepSeek", API: "openai", BaseURL: "https://api.deepseek.com", Host: "api.deepseek.com",
		Models: []string{"deepseek-chat", "deepseek-reasoner"}, Chat: true, EmbeddingModels: []string{}},
	{Name: "ai_mistral", Title: "Mistral", API: "openai", BaseURL: "https://api.mistral.ai/v1", Host: "api.mistral.ai",
		Models: []string{}, Chat: true, Embeddings: true, EmbeddingModels: []string{"mistral-embed"}},
	{Name: "ai_gemini", Title: "Google Gemini", API: "gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta", Host: "generativelanguage.googleapis.com",
		Models: []string{}, Chat: true, Embeddings: true, EmbeddingModels: []string{"gemini-embedding-001"}},
	{Name: "ai_ollama", Title: "Ollama", API: "openai", BaseURL: "http://localhost:11434/v1", Host: "localhost:11434",
		Models: []string{}, Chat: true, Embeddings: true, EmbeddingModels: []string{"nomic-embed-text", "mxbai-embed-large"}},
	// Voyage AI serves embeddings only; Anthropic recommends it for
	// retrieval with Claude, which has no embedding models of its own.
	{Name: "ai_voyage", Title: "Voyage AI", API: "voyage", BaseURL: "https://api.voyageai.com/v1", Host: "api.voyageai.com",
		Models: []string{}, Embeddings: true, EmbeddingModels: []string{"voyage-3.5", "voyage-3.5-lite", "voyage-code-3"}},
	{Name: "ai_openai_compatible", Title: "OpenAI-compatible", API: "openai",
		Models: []string{}, Chat: true, Embeddings: true, EmbeddingModels: []string{}},
}

// ChatProviderNames are the Credential types of providers with chat
// models.
func ChatProviderNames() []string {
	var out []string
	for _, p := range Providers {
		if p.Chat {
			out = append(out, p.Name)
		}
	}
	return out
}

// EmbeddingProviderNames are the Credential types of providers with
// embedding models.
func EmbeddingProviderNames() []string {
	var out []string
	for _, p := range Providers {
		if p.Embeddings {
			out = append(out, p.Name)
		}
	}
	return out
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
	if !p.Chat {
		return nil, fmt.Errorf("%s serves embedding models only; use its Credential in the Embeddings and Vector Store nodes", p.Title)
	}
	baseURL, err := baseOf(p, baseURL)
	if err != nil {
		return nil, err
	}
	switch p.API {
	case "anthropic":
		return newAnthropic(baseURL, model, doer), nil
	case "openai":
		return &openAI{name: p.Name, provider: p.Title, base: baseURL, model: model, doer: doer}, nil
	case "gemini":
		return &gemini{base: baseURL, model: model, doer: doer}, nil
	}
	return nil, fmt.Errorf("%s is not a model provider", p.Name)
}

// baseOf is where a provider's requests go: the Credential's base URL, or
// the provider's own when it names none.
func baseOf(p Provider, baseURL string) (string, error) {
	if baseURL == "" {
		baseURL = p.BaseURL
	}
	if baseURL == "" {
		return "", fmt.Errorf("give the %s Credential a base URL", p.Title)
	}
	return strings.TrimRight(baseURL, "/"), nil
}

// IsClaude says a model is one of Anthropic's, whichever way it is
// reached.
func IsClaude(model string) bool { return strings.HasPrefix(strings.ToLower(model), "claude-") }
