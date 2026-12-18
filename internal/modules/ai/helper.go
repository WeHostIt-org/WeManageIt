package ai

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Helpers are one-shot AI answers other areas ask for (Work's ticket
// summary, suggestions, reply drafts and alert explanations; docs/AI.md,
// "Helpers"). They go through the same permission engine, policy, keys,
// redaction, limits and usage as the assistant, never call tools, and
// return text only: what to do with it is the person's choice.

// HelperCall is one helper call.
type HelperCall struct {
	User platform.User
	// Feature names the helper in usage and audit, such as work.summary.
	Feature string
	// Node and Capability are what the permission engine is asked, with
	// the item the answer is about.
	Node, Capability string
	ItemKind, ItemID string
	System           string
	// Prompt builds the text sent, told whether the call is local (on the
	// private network) so it can leave out what only local models may see.
	Prompt    func(local bool) string
	MaxTokens int
}

// HelperResult is a helper's answer.
type HelperResult struct {
	Text     string `json:"text"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Locality is local or cloud.
	Locality string `json:"locality"`
	// Redacted says secrets and personal data were masked before sending.
	Redacted bool `json:"redacted"`
}

// helperRunes caps what one helper sends.
const helperRunes = 24000

// Help runs one helper call for a person. Errors that are the policy's or
// the person's to fix are Refusals (errors.Is ErrRefused); others say what
// failed without any key.
func (m *Module) Help(ctx context.Context, c HelperCall) (HelperResult, error) {
	if tenant.Of(ctx) != tenant.Platform {
		return HelperResult{}, refuse("not in tenants", "AI helpers are not available inside tenants")
	}
	if d := m.Decide(ctx, Question{UserID: c.User.ID, Node: c.Node, Capability: c.Capability, ItemKind: c.ItemKind, ItemID: c.ItemID}); !d.Allowed {
		return HelperResult{}, refuse("permissions", "AI is not allowed here: %s", d.Reason)
	}
	_, provider, model := m.assistantProviders(ctx, c.User, m.prefs(ctx, c.User.ID))
	if provider == "" || model == "" {
		return HelperResult{}, refuse("no provider", "no AI provider is available to you; add a local provider, or ask an administrator to enable one")
	}
	prov, ok := llm.ProviderOf(provider)
	if !ok || !prov.Chat {
		return HelperResult{}, refuse("no provider", "no chat provider is available to you")
	}
	local, err := m.authorize(ctx, Call{UserID: c.User.ID, Provider: provider, Model: model, Feature: c.Feature})
	if err != nil {
		return HelperResult{}, err
	}
	key, err := m.ResolveKey(ctx, c.User.ID, provider)
	if err != nil {
		return HelperResult{}, err
	}
	policy, err := m.policy(ctx, nil)
	if err != nil {
		return HelperResult{}, errors.New("could not read the AI policy")
	}
	settings, err := m.assistantSettings(ctx, nil)
	if err != nil {
		return HelperResult{}, errors.New("could not read the assistant settings")
	}
	pp, err := m.providerPolicy(ctx, provider)
	if err != nil {
		return HelperResult{}, errors.New("could not read the AI policy")
	}
	rules, redact := m.redactionFor(ctx, pp, policy, settings)
	red := NewRedactor(Redaction{}, nil)
	if redact {
		red = NewRedactor(rules, nil)
	}
	text, _ := red.MaskThenCut(c.Prompt(local), helperRunes)
	maxTokens := c.MaxTokens
	if maxTokens <= 0 || maxTokens > settings.ReplyTokens {
		maxTokens = settings.ReplyTokens
	}
	model0, err := llm.New(prov, endpointOf(pp), model, m.keyDoer(prov.API, key.Key, local))
	if err != nil {
		return HelperResult{}, scrub(err, key.Key)
	}
	price, priced := m.priceOf(ctx, model)
	release, err := m.Charge(ctx, c.User.ID, provider, priced)
	if err != nil {
		return HelperResult{}, err
	}
	defer release()
	msgs := []llm.Message{llm.Text("user", text)}
	est := estimateTokens(msgs, nil) + int64(maxTokens)
	var estMicros int64
	if priced {
		estMicros = price.Cost(llm.Usage{Input: estimateTokens(msgs, nil), Output: int64(maxTokens)})
	}
	releaseShared, err := m.chargeShared(ctx, c.User.ID, priced, est, estMicros)
	if err != nil {
		return HelperResult{}, err
	}
	defer releaseShared()
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	resp, err := model0.Chat(callCtx, llm.Request{System: c.System, Messages: msgs, MaxTokens: maxTokens, Stream: true, OnText: func(string) {}})
	micros := int64(0)
	if priced {
		micros = price.Cost(resp.Usage)
	}
	if resp.Usage.Total() > 0 || err == nil {
		m.Record(context.WithoutCancel(ctx), c.User.ID, provider, model, c.Feature, resp.Usage, micros, priced)
	}
	if err != nil {
		err = scrub(err, key.Key)
		slog.WarnContext(ctx, "AI helper call failed", "feature", c.Feature, "provider", provider, "error", err)
		return HelperResult{}, err
	}
	return HelperResult{
		Text:     strings.TrimSpace(red.RestoreText(resp.Message.TextOf())),
		Provider: prov.Title, Model: model,
		Locality: map[bool]string{true: "local", false: "cloud"}[local],
		Redacted: redact && red.Masked() > 0,
	}, nil
}
