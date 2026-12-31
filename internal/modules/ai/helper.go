package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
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
	// Files are pictures (or, with a provider that reads them, short
	// videos) the answer is about; they are sent as they are.
	Files []HelperFile
}

// HelperFile is a picture or video a helper looks at.
type HelperFile struct {
	MIME string
	Data []byte
}

// helperFileTokens is what a picture counts for before the call; the
// provider's own count is what is recorded.
const helperFileTokens = 1600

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

// helperBytes caps what one helper sends, in bytes, after masking; callers
// budget their prompts under it (Work keeps 20,000 bytes).
const helperBytes = 24000

// schemaV12 (Work WK9) lets helper calls hold a running turn: they count under the
// assistant's per-person and installation limits on replies running at
// once, with the item they are about for a per-item limit.
const schemaV12 = `ALTER TABLE ai_turns ALTER COLUMN conversation_id DROP NOT NULL;
ALTER TABLE ai_turns ADD COLUMN kind text NOT NULL DEFAULT 'chat' CHECK(kind IN ('chat','helper'));
ALTER TABLE ai_turns ADD COLUMN item text NOT NULL DEFAULT '';
CREATE INDEX ai_turns_running_item ON ai_turns(tenant_id, item) WHERE state='running' AND item<>'';
INSERT INTO module_migrations VALUES('ai',12);`

// HelperReady says a helper could run for a person: the permission
// engine allows it, the kill switch is off, and a chat provider with a
// key is available to them. No model is called.
func (m *Module) HelperReady(ctx context.Context, u platform.User, q Question) bool {
	if tenant.Of(ctx) != tenant.Platform {
		return false
	}
	q.UserID = u.ID
	if !m.Decide(ctx, q).Allowed {
		return false
	}
	if p, err := m.policy(ctx, nil); err != nil || p.KillSwitch {
		return false
	}
	_, provider, model := m.assistantProviders(ctx, u, m.prefs(ctx, u.ID))
	if provider == "" || model == "" {
		return false
	}
	if prov, ok := llm.ProviderOf(provider); !ok || !prov.Chat {
		return false
	}
	_, err := m.ResolveKey(ctx, u.ID, provider)
	return err == nil
}

// helperPerItem caps the helpers running at once on one item, for
// everyone together.
const helperPerItem = 2

// startHelper takes a running slot for a helper call under the same lock
// and limits as assistant replies. release ends it; while it runs, it
// beats so the sweep does not end it.
func (m *Module) startHelper(ctx context.Context, s AssistantSettings, userID, provider, model, item string) (release func(), err error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprint("ai_turns:", tid(ctx))); err != nil {
		return nil, err
	}
	var mine, all, here int
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE user_id=$2), count(*), count(*) FILTER (WHERE item=$3 AND $3<>'') FROM ai_turns
 WHERE tenant_id=$1 AND state='running' AND heartbeat_at >= now() - make_interval(secs => $4)`, tid(ctx), userID, item, turnStale.Seconds()).Scan(&mine, &all, &here); err != nil {
		return nil, err
	}
	switch {
	case mine >= s.MaxRunningPerson:
		return nil, refuse("busy", "you have %d AI answers being written already; wait for one to end", mine)
	case all >= s.MaxRunningTotal:
		return nil, refuse("busy", "AI is writing as many answers as this installation allows at once; try again shortly")
	case here >= helperPerItem:
		return nil, refuse("busy", "AI helpers are already running on this item; wait for them to end")
	}
	id := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO ai_turns(id,tenant_id,user_id,kind,item,provider,model) VALUES($1::uuid,$2,$3,'helper',$4,$5,$6)`,
		id, tid(ctx), userID, item, provider, clip(model, 200)); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(turnStale / 3)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE ai_turns SET heartbeat_at=now() WHERE id=$1::uuid AND state='running'`, id)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE ai_turns SET state='done',finished_at=now() WHERE id=$1::uuid AND state='running'`, id)
		})
	}, nil
}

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
	item := ""
	if c.ItemID != "" {
		item = c.ItemKind + ":" + c.ItemID
	}
	endHelper, err := m.startHelper(ctx, settings, c.User.ID, provider, model, item)
	if err != nil {
		if errors.Is(err, ErrRefused) {
			return HelperResult{}, err
		}
		return HelperResult{}, errors.New("could not start the AI helper")
	}
	defer endHelper()
	rules, redact := m.redactionFor(ctx, pp, policy, settings)
	red := NewRedactor(Redaction{}, nil)
	if redact {
		red = NewRedactor(rules, nil)
	}
	text, _ := red.MaskThenCut(c.Prompt(local), helperBytes)
	maxTokens := c.MaxTokens
	if maxTokens <= 0 || maxTokens > settings.ReplyTokens {
		maxTokens = settings.ReplyTokens
	}
	model0, err := llm.New(prov, endpointOf(pp), model, m.keyDoer(prov.API, key.Key, local))
	if err != nil {
		return HelperResult{}, scrub(err, key.Key)
	}
	price, priced := m.priceOf(ctx, provider, model)
	release, err := m.Charge(ctx, c.User.ID, provider, priced)
	if err != nil {
		return HelperResult{}, err
	}
	defer release()
	msgs := []llm.Message{llm.Text("user", text)}
	for _, f := range c.Files {
		if !strings.HasPrefix(f.MIME, "image/") && prov.API != "gemini" {
			return HelperResult{}, refuse("no provider", "%s reads pictures, not videos; choose Gemini for videos", prov.Title)
		}
		msgs[0].Content = append(msgs[0].Content, llm.Part{Type: llm.PartImage, MediaType: f.MIME, Data: base64.StdEncoding.EncodeToString(f.Data)})
	}
	input := estimateTokens(msgs, nil) + helperFileTokens*int64(len(c.Files))
	est := input + int64(maxTokens)
	var estMicros int64
	if priced {
		estMicros = price.Cost(llm.Usage{Input: input, Output: int64(maxTokens)})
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
