package llm

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// DefaultPriceList is LiteLLM's public price list, a JSON object of models
// with their price per token. It names models as their providers do.
const DefaultPriceList = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"

// listProviders are the providers whose prices a list may set, by the
// list's names. Ollama runs models locally and an OpenAI-compatible
// server's prices are its own, so neither is priced from a list.
var listProviders = map[string]string{
	"anthropic": "ai_anthropic", "openai": "ai_openai", "text-completion-openai": "ai_openai", "xai": "ai_xai",
	"deepseek": "ai_deepseek", "mistral": "ai_mistral", "gemini": "ai_gemini", "voyage": "ai_voyage",
}

// ListedPrice is one provider's price for a model in a price list.
type ListedPrice struct {
	Provider, Model string
	Price
}

var (
	longPrice   = regexp.MustCompile(`^input_cost_per_token_above_(\d+)k_tokens$`)
	listedModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,199}$`)
)

// ParsePriceList reads a list in LiteLLM's format: the text models of the
// providers above that have a price. Entries that make no sense are left
// out; a list without any usable price is an error.
func ParsePriceList(raw []byte) ([]ListedPrice, error) {
	var list map[string]json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, errors.New("the price list is not a JSON object of models")
	}
	found := map[[2]string]ListedPrice{}
	for name, entry := range list {
		var f map[string]any
		if json.Unmarshal(entry, &f) != nil {
			continue
		}
		listed, _ := f["litellm_provider"].(string)
		provider, ok := listProviders[listed]
		if !ok {
			continue
		}
		switch mode, _ := f["mode"].(string); mode {
		case "chat", "completion", "responses", "embedding":
		default:
			continue
		}
		model, prefixed := strings.CutPrefix(name, listed+"/")
		if !listedModel.MatchString(model) {
			continue
		}
		p, ok := listPrice(f)
		if !ok {
			continue
		}
		// A model may be listed with and without its provider's name; the
		// one with it says for sure whose price it is.
		key := [2]string{provider, model}
		if _, seen := found[key]; seen && !prefixed {
			continue
		}
		found[key] = ListedPrice{Provider: provider, Model: model, Price: p}
	}
	if len(found) == 0 {
		return nil, errors.New("the price list has no price for a model of a provider WeManageIt knows")
	}
	out := make([]ListedPrice, 0, len(found))
	for _, p := range found {
		out = append(out, p)
	}
	return out, nil
}

// listPrice is an entry's price in dollars per million tokens. An entry
// without a price, or with a price of 0 for everything, has none: calls
// must not look free because a list does not know.
func listPrice(f map[string]any) (Price, bool) {
	bad := false
	get := func(key string) (float64, bool) {
		v, ok := f[key].(float64)
		if !ok {
			return 0, false
		}
		// Rounded, since a price per token times a million is not exact.
		v = math.Round(v*1e12) / 1e6
		if v < 0 || v > 10000 {
			bad = true
		}
		return v, true
	}
	or := func(key string, other float64) float64 {
		if v, ok := get(key); ok {
			return v
		}
		return other
	}
	in, ok := get("input_cost_per_token")
	if !ok {
		return Price{}, false
	}
	p := Price{Input: in, Output: or("output_cost_per_token", 0)}
	p.CacheRead = or("cache_read_input_token_cost", or("input_cost_per_token_cache_hit", in))
	p.CacheWrite = or("cache_creation_input_token_cost", in)
	for key := range f {
		m := longPrice.FindStringSubmatch(key)
		if m == nil {
			continue
		}
		above, _ := strconv.ParseInt(m[1], 10, 64)
		above *= 1000
		if above == 0 || p.LongAbove > 0 && p.LongAbove <= above {
			continue
		}
		suffix := "_above_" + m[1] + "k_tokens"
		p.LongAbove = above
		p.LongInput = or(key, in)
		p.LongOutput = or("output_cost_per_token"+suffix, p.Output)
		p.LongCacheRead = or("cache_read_input_token_cost"+suffix, 0)
		p.LongCacheWrite = or("cache_creation_input_token_cost"+suffix, 0)
	}
	return p, !bad && (p.Input > 0 || p.Output > 0)
}

// RowQuerier reads one row: a pool or a transaction.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PriceOf is a provider's price for a model: an administrator's own, else
// the one fetched from the price list, else the built-in one.
func PriceOf(ctx context.Context, db RowQuerier, provider, model string) (Price, bool) {
	var p Price
	if db.QueryRow(ctx, `SELECT input,output,cache_read,cache_write FROM ai_prices WHERE model=$1 AND archived_at IS NULL`, model).
		Scan(&p.Input, &p.Output, &p.CacheRead, &p.CacheWrite) == nil {
		return p, true
	}
	if db.QueryRow(ctx, `SELECT input,output,cache_read,cache_write,long_above,long_input,long_output,long_cache_read,long_cache_write
 FROM ai_price_list WHERE provider=$1 AND model=$2`, provider, model).
		Scan(&p.Input, &p.Output, &p.CacheRead, &p.CacheWrite, &p.LongAbove, &p.LongInput, &p.LongOutput, &p.LongCacheRead, &p.LongCacheWrite) == nil {
		return p, true
	}
	return BuiltinPrice(model)
}
