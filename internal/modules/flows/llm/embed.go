package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
)

// Embeddings turn text into vectors for the RAG nodes (docs/FLOWS-RAG.md).
// Two request shapes cover the providers: the OpenAI Embeddings API
// (OpenAI, Mistral, Ollama, Voyage AI and compatible endpoints) and
// Gemini's batchEmbedContents. Like chat, every request goes through a
// Doer that adds the key at egress.

// Embedding purposes: a document stored for search, or a query searching
// it. Voyage AI and Gemini embed each a little differently; the others
// ignore it.
const (
	EmbedDocument = "document"
	EmbedQuery    = "query"
)

// EmbedRequest asks for the vectors of some texts.
type EmbedRequest struct {
	Texts []string
	// Purpose is EmbedDocument or EmbedQuery.
	Purpose string
	// Dimensions asks a model that can shorten its vectors for this many;
	// 0 is the model's own size.
	Dimensions int
}

// EmbedResponse is one vector per text, in order.
type EmbedResponse struct {
	Vectors [][]float32
	Usage   Usage
	Model   string
}

// Embedder is a provider's embedding model.
type Embedder interface {
	Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error)
}

// EmbedBatch is how many texts go in one request; every provider takes
// at least this many.
const EmbedBatch = 96

// NewEmbedder is an embedding model of a provider, reached at baseURL
// (the provider's own when empty) through doer.
func NewEmbedder(p Provider, baseURL, model string, doer Doer) (Embedder, error) {
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("choose an embedding model")
	}
	if !p.Embeddings {
		return nil, fmt.Errorf("%s has no embedding models; use an OpenAI, Gemini, Mistral, Ollama, Voyage AI or OpenAI-compatible Credential", p.Title)
	}
	base, err := baseOf(p, baseURL)
	if err != nil {
		return nil, err
	}
	if p.API == "gemini" {
		return &gmEmbedder{base: base, model: model, doer: doer}, nil
	}
	return &oaEmbedder{provider: p.Title, voyage: p.API == "voyage", base: base, model: model, doer: doer}, nil
}

// postJSON sends a JSON body and reads a JSON reply into out.
func postJSON(ctx context.Context, doer Doer, provider, u string, body, out any) error {
	raw, _ := json.Marshal(body)
	hr, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	res, err := doer.Do(hr)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return httpError(provider, res)
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(out); err != nil {
		return fmt.Errorf("%s sent a reply that is not JSON: %w", provider, err)
	}
	return nil
}

// checkVectors makes sure a reply has a usable vector for every text.
func checkVectors(provider string, vectors [][]float32, want int) error {
	if len(vectors) != want {
		return fmt.Errorf("%s sent %d vectors for %d texts", provider, len(vectors), want)
	}
	for _, v := range vectors {
		if len(v) == 0 {
			return fmt.Errorf("%s sent an empty vector", provider)
		}
		if len(v) != len(vectors[0]) {
			return fmt.Errorf("%s sent vectors of different sizes", provider)
		}
		for _, x := range v {
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
				return fmt.Errorf("%s sent a vector that is not numbers", provider)
			}
		}
	}
	return nil
}

// oaEmbedder speaks the OpenAI Embeddings API.
type oaEmbedder struct {
	provider string
	voyage   bool
	base     string
	model    string
	doer     Doer
}

func (o *oaEmbedder) Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error) {
	body := map[string]any{"model": o.model, "input": req.Texts}
	switch {
	case o.voyage:
		if req.Purpose != "" {
			body["input_type"] = req.Purpose
		}
		if req.Dimensions > 0 {
			body["output_dimension"] = req.Dimensions
		}
	default:
		body["encoding_format"] = "float"
		if req.Dimensions > 0 {
			body["dimensions"] = req.Dimensions
		}
	}
	var out struct {
		Model string `json:"model"`
		Data  []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int64 `json:"prompt_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := postJSON(ctx, o.doer, o.provider, o.base+"/embeddings", body, &out); err != nil {
		return EmbedResponse{}, err
	}
	vectors := make([][]float32, len(req.Texts))
	for i, d := range out.Data {
		at := d.Index
		if at < 0 || at >= len(vectors) || vectors[at] != nil {
			at = i
		}
		if at < len(vectors) {
			vectors[at] = d.Embedding
		}
	}
	if len(out.Data) != len(req.Texts) {
		return EmbedResponse{}, fmt.Errorf("%s sent %d vectors for %d texts", o.provider, len(out.Data), len(req.Texts))
	}
	if err := checkVectors(o.provider, vectors, len(req.Texts)); err != nil {
		return EmbedResponse{}, err
	}
	tokens := out.Usage.PromptTokens
	if tokens == 0 {
		tokens = out.Usage.TotalTokens
	}
	return EmbedResponse{Vectors: vectors, Usage: Usage{Input: tokens}, Model: orModel(out.Model, o.model)}, nil
}

// gmEmbedder speaks Gemini's batchEmbedContents.
type gmEmbedder struct {
	base  string
	model string
	doer  Doer
}

func (g *gmEmbedder) Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error) {
	task := ""
	switch req.Purpose {
	case EmbedDocument:
		task = "RETRIEVAL_DOCUMENT"
	case EmbedQuery:
		task = "RETRIEVAL_QUERY"
	}
	reqs := make([]map[string]any, len(req.Texts))
	for i, t := range req.Texts {
		r := map[string]any{"model": "models/" + g.model, "content": map[string]any{"parts": []map[string]any{{"text": t}}}}
		if task != "" {
			r["taskType"] = task
		}
		if req.Dimensions > 0 {
			r["outputDimensionality"] = req.Dimensions
		}
		reqs[i] = r
	}
	var out struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	u := fmt.Sprintf("%s/models/%s:batchEmbedContents", g.base, url.PathEscape(g.model))
	if err := postJSON(ctx, g.doer, "Gemini", u, map[string]any{"requests": reqs}, &out); err != nil {
		return EmbedResponse{}, err
	}
	vectors := make([][]float32, len(out.Embeddings))
	for i, e := range out.Embeddings {
		vectors[i] = e.Values
	}
	if err := checkVectors("Gemini", vectors, len(req.Texts)); err != nil {
		return EmbedResponse{}, err
	}
	// Gemini does not count an embedding request's tokens; such calls are
	// counted, unpriced.
	return EmbedResponse{Vectors: vectors, Model: g.model}, nil
}

func orModel(got, asked string) string {
	if got != "" {
		return got
	}
	return asked
}
