package llm

import "math"

// Price is what a model costs in US dollars per million tokens, which is
// also micro-dollars per token.
type Price struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	// The Long prices apply when a call's prompt is over LongAbove tokens;
	// 0 means one price. A cache price of 0 there is the usual one.
	LongAbove      int64   `json:"longAbove,omitempty"`
	LongInput      float64 `json:"longInput,omitempty"`
	LongOutput     float64 `json:"longOutput,omitempty"`
	LongCacheRead  float64 `json:"longCacheRead,omitempty"`
	LongCacheWrite float64 `json:"longCacheWrite,omitempty"`
}

// claudePrices are Anthropic's list prices; administrators price other
// models themselves. A cache write costs 1.25 times input. Checked against
// Anthropic's pricing page on 2026-12-28.
var claudePrices = map[string]Price{
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	"claude-fable-5-1":  {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-opus-5":     {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-8":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	"claude-haiku-5-5": {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125,
		LongAbove: 100_000, LongInput: 0.50, LongOutput: 2.50, LongCacheRead: 0.05, LongCacheWrite: 0.625},
}

// BuiltinPrice is a model's built-in price, if it has one.
func BuiltinPrice(model string) (Price, bool) {
	p, ok := claudePrices[model]
	return p, ok
}

// BuiltinPrices are the built-in prices, by model.
func BuiltinPrices() map[string]Price {
	out := make(map[string]Price, len(claudePrices))
	for k, v := range claudePrices {
		out[k] = v
	}
	return out
}

// Cost is what usage cost at a price, in micro-dollars, rounded up.
func (p Price) Cost(u Usage) int64 {
	in, out, read, write := p.Input, p.Output, p.CacheRead, p.CacheWrite
	if p.LongAbove > 0 && u.Input+u.CacheRead+u.CacheWrite > p.LongAbove {
		in, out = p.LongInput, p.LongOutput
		if p.LongCacheRead > 0 {
			read = p.LongCacheRead
		}
		if p.LongCacheWrite > 0 {
			write = p.LongCacheWrite
		}
	}
	c := float64(u.Input)*in + float64(u.Output)*out + float64(u.CacheRead)*read + float64(u.CacheWrite)*write
	return int64(math.Ceil(c))
}
