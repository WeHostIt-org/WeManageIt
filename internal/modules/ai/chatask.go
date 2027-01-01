package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Questions from chat (docs/CHATOPS.md): the assistant answers a linked
// person on Discord and the like with the same policy, permission rules,
// limits, redaction and audit as on its page. There it only ever reads: no
// request is opened, nothing is remembered, and YOLO Mode has no part in it.

// Asked is the answer to a question from chat.
type Asked struct {
	// Text is the reply, in Markdown, and Error why it ended early.
	Text, Error string
	// Model and Locality say what wrote it: local or cloud.
	Model, Locality string
	// Conversation is where it is kept, for a question that follows.
	Conversation string
}

// AskError is a refusal the person may read.
type AskError struct {
	Status  int
	Message string
}

func (e *AskError) Error() string { return e.Message }

// Ask answers a person's question, in the conversation named when it is
// theirs and still there, or in a new one.
func (m *Module) Ask(ctx context.Context, u platform.User, conversation, text string) (Asked, error) {
	no := func(status int, message string) (Asked, error) { return Asked{}, &AskError{status, message} }
	if tenant.Of(ctx) != tenant.Platform {
		return no(403, "The assistant is not available inside tenants yet")
	}
	if m.HasRight == nil || !m.HasRight(ctx, u.ID, RightUse) {
		return no(403, "This needs the Use AI right")
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > maxMessageRunes {
		return no(400, "Write a question of at most 8,000 characters")
	}
	if d := m.Decide(ctx, Question{UserID: u.ID, Node: "ai/ai-assistant", Capability: "available"}); !d.Allowed {
		return no(403, "The assistant is not available: "+d.Reason)
	}
	provider, model := m.evalModel(ctx, u, Eval{})
	prov, known := llm.ProviderOf(provider)
	if !known || !prov.Chat || model == "" || !modelPattern.MatchString(model) {
		return no(403, "No AI provider and model are available to you. An administrator can enable one under Artificial Intelligence")
	}
	local, err := m.authorize(ctx, Call{UserID: u.ID, Provider: provider, Model: model, Feature: "assistant"})
	if err != nil {
		return no(403, err.Error())
	}
	key, err := m.ResolveKey(ctx, u.ID, provider)
	if err != nil {
		return no(403, err.Error())
	}
	policy, err := m.policy(ctx, nil)
	if err != nil {
		return Asked{}, err
	}
	settings, err := m.assistantSettings(ctx, nil)
	if err != nil {
		return Asked{}, err
	}
	pp, err := m.providerPolicy(ctx, provider)
	if err != nil {
		return Asked{}, err
	}
	client, err := llm.New(prov, endpointOf(pp), model, m.keyDoer(prov.API, key.Key, local))
	if err != nil {
		return no(400, scrub(err, key.Key).Error())
	}
	id, sealed, err := m.askedIn(ctx, u.ID, conversation, text)
	if err != nil {
		return Asked{}, err
	}
	rules, redact := m.redactionFor(ctx, pp, policy, settings)
	var prior *Redactor
	if plain, ok := m.open(ctx, u.ID, id, sealed); redact && ok && plain != "" {
		prior = &Redactor{}
		if json.Unmarshal([]byte(plain), prior) != nil {
			prior = nil
		}
	}
	red := NewRedactor(rules, prior)
	if !redact {
		red = NewRedactor(Redaction{}, nil)
	}
	m.sweepTurns(ctx)
	turnID := newID()
	if status, message := m.startTurn(ctx, settings, turnID, u.ID, id, provider, model); status != 0 {
		return no(status, message)
	}
	save := context.WithoutCancel(ctx)
	end := func(state, problem string, tokens int64, tools int) {
		_, _ = m.DB.Exec(save, `UPDATE ai_turns SET state=$2,error=$3,tokens=$4,tools=$5,finished_at=now() WHERE id=$1::uuid`, turnID, state, clip(problem, 500), tokens, tools)
	}
	history, err := m.messages(ctx, u.ID, id, historyMessages)
	if err == nil {
		_, err = m.addMessage(ctx, u.ID, id, ChatMessage{Role: "user", Text: text, Page: "Chat"})
	}
	if err != nil {
		end("failed", "Could not save the message", 0, 0)
		return Asked{}, err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE ai_conversations SET provider=$3,model=$4 WHERE tenant_id=$1 AND id::text=$2`, tid(ctx), id, provider, clip(model, 200))

	run, cancel := context.WithCancelCause(context.WithValue(withTurn(ctx, turnID), yoloTurn{}, ""))
	defer cancel(nil)
	go m.watchTurn(run, cancel, turnID, u.ID, "")
	where := map[bool]string{true: "local", false: "cloud"}[local]
	t := &turn{m: m, ctx: run, u: u, convID: id, turnID: turnID, provider: provider, model: model, local: local, locality: where, red: red, redact: redact && red.Active(),
		key: key.Key, settings: settings, out: &sse{gone: true}, llm: client, policy: policy, tier: "read", temporary: true}
	t.price, t.priced = m.priceOf(ctx, provider, model)
	msg := t.run(history, text+"\n\n(Asked from a team chat. Answer in at most 150 words, without tables. You can only read here: to change something, name the page in WeManageIt.)")
	_, _ = m.addMessage(save, u.ID, id, msg)
	if t.redact {
		b, _ := json.Marshal(red)
		_, _ = m.DB.Exec(save, `UPDATE ai_conversations SET placeholders=$3 WHERE tenant_id=$1 AND id::text=$2`, tid(ctx), id, m.seal(ctx, u.ID, id, string(b)))
	}
	end(msg.State, msg.Error, t.usage.Total(), len(t.tools))
	if r, err := http.NewRequestWithContext(ctx, "POST", "http://core/", http.NoBody); err == nil {
		t.audit(r, msg)
	}
	if msg.Text == "" {
		if msg.Error == "" {
			msg.Error = "The model gave no answer"
		}
		return no(502, clip(msg.Error, 300))
	}
	return Asked{Text: msg.Text, Error: msg.Error, Model: prov.Title + " " + model, Locality: where, Conversation: id}, nil
}

// askedIn is the conversation a question from chat goes in, with its sealed
// placeholders.
func (m *Module) askedIn(ctx context.Context, userID, id, text string) (string, string, error) {
	var sealed string
	if id != "" && m.DB.QueryRow(ctx, `SELECT placeholders FROM ai_conversations WHERE tenant_id=$1 AND user_id=$2 AND id::text=$3 AND NOT temporary`, tid(ctx), userID, id).Scan(&sealed) == nil {
		return id, sealed, nil
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM ai_conversations WHERE tenant_id=$1 AND user_id=$2`, tid(ctx), userID).Scan(&n); err != nil {
		return "", "", err
	}
	if n >= maxConversations {
		return "", "", &AskError{409, "You keep 500 conversations at most. Clear some on the Assistant page first"}
	}
	id = newID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO ai_conversations(id,tenant_id,user_id,title) VALUES($1::uuid,$2,$3,$4)`, id, tid(ctx), userID, m.seal(ctx, userID, id, clip(text, 60)))
	if err == nil && tag.RowsAffected() != 1 {
		err = errors.New("the conversation was not kept")
	}
	return id, "", err
}
