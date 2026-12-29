package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// YOLO Mode (docs/YOLO-MODE.md): for a set time, in one conversation, the
// built-in assistant acts for its person without an Approval each time.
//
// It changes who is asked, never what is allowed:
//   - It is off until an administrator lets people use it, and every use
//     checks again that it still is.
//   - Turning it on takes several steps, kept and checked here and not in
//     the browser: a person with a password always enters it, however
//     recently they signed in; a person who signs in with SSO only agrees,
//     types a phrase and confirms once more after a wait.
//   - It belongs to the browser session that turned it on. It ends by itself
//     at its time or its spending cap, when that session ends, when the
//     person or an administrator ends it, and when the kill switch goes on.
//   - Only tools that say they may run unasked do (RequestInput.Asks).
//     Anything else waits for an Approval as always, so a tool nobody
//     thought about asks.
//   - What runs goes through the same checks as an approved request: the
//     kill switch, the permission rules, the act tier, the person's own
//     rights, change freezes and the audit log.

// schemaV14 adds YOLO Mode.
const schemaV14 = `
ALTER TABLE ai_policy ADD COLUMN yolo jsonb NOT NULL DEFAULT '{}';
ALTER TABLE ai_requests ADD COLUMN unasked boolean NOT NULL DEFAULT false, ADD COLUMN why text NOT NULL DEFAULT '';
CREATE TABLE ai_yolo(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT 1, user_id text NOT NULL, username text NOT NULL,
 session_id text NOT NULL, conversation_id uuid NOT NULL REFERENCES ai_conversations(id) ON DELETE CASCADE,
 state text NOT NULL DEFAULT 'confirming' CHECK(state IN ('confirming','on','ended')),
 method text NOT NULL CHECK(method IN ('password','prompts')), step integer NOT NULL DEFAULT 2, step_at timestamptz NOT NULL DEFAULT now(),
 minutes integer NOT NULL, cap_micros bigint NOT NULL, spent_micros bigint NOT NULL DEFAULT 0,
 acted integer NOT NULL DEFAULT 0, asked integer NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz, expires_at timestamptz, ended_at timestamptz, ended_why text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX ai_yolo_on ON ai_yolo(conversation_id) WHERE state='on';
CREATE INDEX ai_yolo_user ON ai_yolo(tenant_id,user_id,created_at DESC);
INSERT INTO module_migrations VALUES('ai',14);`

const (
	yoloPhrase = "YOLO MODE"
	// yoloWait is how long the last SSO step waits before it can be
	// confirmed, and yoloConfirmFor how long the steps may take together.
	yoloWait       = 3 * time.Second
	yoloConfirmFor = 10 * time.Minute
	yoloMaxUSD     = 1000
)

// yoloMinutes are the times YOLO Mode can be on for.
var yoloMinutes = []int{15, 60, 240}

// What a tool may name in RequestInput.Asks. AsksNever is the only one that
// always runs unasked; the two below it ask unless an administrator turned
// that off; any other text always asks, and says why.
const (
	AsksNever      = "never"
	AsksScripts    = "scripts"
	AsksProduction = "production"
)

// YoloPolicy says who may turn YOLO Mode on and how far it goes.
type YoloPolicy struct {
	Allowed bool `json:"allowed"`
	// Who is admins, or groups for administrators and the Groups.
	Who        string   `json:"who"`
	Groups     []string `json:"groups"`
	MaxMinutes int      `json:"maxMinutes"`
	MaxUSD     float64  `json:"maxUsd"`
	// RunScripts and RunProduction let it run Scripts and Flows, and act on
	// Servers tagged prod or production, without asking.
	RunScripts    bool `json:"runScripts"`
	RunProduction bool `json:"runProduction"`
}

func yoloPolicyOf(raw []byte) YoloPolicy {
	p := YoloPolicy{Who: "admins", MaxMinutes: 60, MaxUSD: 10}
	_ = json.Unmarshal(raw, &p)
	if p.Groups == nil {
		p.Groups = []string{}
	}
	return p
}

func (m *Module) yoloPolicy(ctx context.Context) (YoloPolicy, error) {
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT yolo FROM ai_policy WHERE tenant_id=$1`, tid(ctx)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return yoloPolicyOf(raw), err
}

// yoloRefused says why a person may not use YOLO Mode now, or nothing. It
// is asked when they turn it on and again before everything it runs.
func (m *Module) yoloRefused(ctx context.Context, userID string, p YoloPolicy) string {
	if !p.Allowed {
		return "YOLO Mode is off in AI Policy"
	}
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, userID).Scan(&role); err != nil {
		return "Your account could not be read"
	}
	if role != "admin" {
		if p.Who != "groups" {
			return "Only administrators may turn on YOLO Mode"
		}
		if in, err := m.inAnyGroup(ctx, userID, p.Groups); err != nil || !in {
			return "You are not in a group that may turn on YOLO Mode"
		}
	}
	pol, err := m.policy(ctx, nil)
	switch {
	case err != nil:
		return "The AI policy could not be read"
	case pol.KillSwitch:
		return "The AI kill switch is on"
	case !pol.ActEnabled:
		return "The act tier is off in AI Policy, so the assistant cannot act at all"
	case m.HasRight == nil || !m.HasRight(ctx, userID, RightAct):
		return "You need the Act with AI right"
	}
	return ""
}

// YoloView is one use of YOLO Mode.
type YoloView struct {
	ID             string `json:"id"`
	Username       string `json:"username,omitempty"`
	ConversationID string `json:"conversationId"`
	// Title is the conversation's, for its own person only: administrators
	// never see what others talk about.
	Title string `json:"title,omitempty"`
	// Method is password or prompts: how it was confirmed.
	Method    string     `json:"method"`
	Minutes   int        `json:"minutes"`
	CapUSD    float64    `json:"capUsd"`
	SpentUSD  float64    `json:"spentUsd"`
	Acted     int        `json:"acted"`
	Asked     int        `json:"asked"`
	On        bool       `json:"on"`
	StartedAt *time.Time `json:"startedAt"`
	ExpiresAt *time.Time `json:"expiresAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	EndedWhy  string     `json:"endedWhy,omitempty"`
}

const (
	whyTime  = "The time ran out."
	whySpent = "It reached its spending cap."
	whyOut   = "The sign-in it was turned on with ended."
)

// yoloLive is a grant that still counts.
const yoloLive = `y.state='on' AND y.expires_at>now() AND y.spent_micros<y.cap_micros AND EXISTS(SELECT 1 FROM sessions s WHERE s.id::text=y.session_id AND s.user_id::text=y.user_id AND s.expires_at>now())`

func (m *Module) yoloList(ctx context.Context, where string, args ...any) ([]YoloView, error) {
	rows, err := m.DB.Query(ctx, `SELECT y.id::text,y.username,y.conversation_id::text,y.method,y.minutes,y.cap_micros,y.spent_micros,y.acted,y.asked,
 `+yoloLive+`,y.started_at,y.expires_at,COALESCE(y.ended_at,CASE WHEN y.expires_at<=now() THEN y.expires_at END),
 CASE WHEN y.ended_why<>'' THEN y.ended_why WHEN y.spent_micros>=y.cap_micros THEN '`+whySpent+`' WHEN y.expires_at<=now() THEN '`+whyTime+`' WHEN NOT (`+yoloLive+`) THEN '`+whyOut+`' ELSE '' END,
 y.user_id,c.title FROM ai_yolo y JOIN ai_conversations c ON c.id=y.conversation_id
 WHERE y.state<>'confirming' AND y.tenant_id=$1 AND `+where, append([]any{tid(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []YoloView{}
	for rows.Next() {
		var v YoloView
		var limit, spent int64
		var userID, sealed string
		if err := rows.Scan(&v.ID, &v.Username, &v.ConversationID, &v.Method, &v.Minutes, &limit, &spent, &v.Acted, &v.Asked, &v.On, &v.StartedAt, &v.ExpiresAt, &v.EndedAt, &v.EndedWhy, &userID, &sealed); err != nil {
			return nil, err
		}
		v.CapUSD, v.SpentUSD = float64(limit)/1e6, float64(spent)/1e6
		if v.Title, _ = m.open(ctx, userID, v.ConversationID, sealed); v.Title == "" {
			v.Title = "New conversation"
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// YoloState is what a person's pages need: whether they may turn it on,
// how, and what is on.
type YoloState struct {
	Allowed bool   `json:"allowed"`
	Why     string `json:"why,omitempty"`
	// Method is password or prompts: how this person confirms.
	Method        string  `json:"method"`
	Minutes       []int   `json:"minutes"`
	MaxUSD        float64 `json:"maxUsd"`
	RunScripts    bool    `json:"runScripts"`
	RunProduction bool    `json:"runProduction"`
	// Active are the person's own that are on; Last is the newest one of
	// the conversation asked about, on or ended.
	Active []YoloView `json:"active"`
	Last   *YoloView  `json:"last"`
}

func (m *Module) yoloMethod(ctx context.Context, userID string) string {
	if m.LocalPassword == nil || m.LocalPassword(ctx, userID) {
		return "password"
	}
	return "prompts"
}

func (m *Module) getYolo(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	out := YoloState{Minutes: []int{}, Active: []YoloView{}}
	if tenant.Of(ctx) != tenant.Platform {
		platform.JSON(w, 200, out)
		return
	}
	p, err := m.yoloPolicy(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	out.Why = m.yoloRefused(ctx, u.ID, p)
	out.Allowed, out.Method = out.Why == "", m.yoloMethod(ctx, u.ID)
	out.MaxUSD, out.RunScripts, out.RunProduction = p.MaxUSD, p.RunScripts, p.RunProduction
	for _, n := range yoloMinutes {
		if n <= p.MaxMinutes {
			out.Minutes = append(out.Minutes, n)
		}
	}
	if out.Active, err = m.yoloList(ctx, `y.user_id=$2 AND `+yoloLive+` ORDER BY y.started_at DESC`, u.ID); err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	if id := r.URL.Query().Get("conversation"); id != "" {
		list, err := m.yoloList(ctx, `y.user_id=$2 AND y.conversation_id::text=$3 ORDER BY y.started_at DESC LIMIT 1`, u.ID, id)
		if err != nil {
			platform.Error(w, 500, "Could not read YOLO Mode")
			return
		}
		if len(list) > 0 {
			out.Last = &list[0]
		}
	}
	platform.JSON(w, 200, out)
}

// session is the browser session a request comes from, or "".
func (m *Module) session(r *http.Request) string {
	if m.BrowserSession == nil {
		return ""
	}
	return m.BrowserSession(r)
}

// yoloBrowser lets a person's own browser session through: an API key, a
// token or an AI client can never turn YOLO Mode on.
func (m *Module) yoloBrowser(w http.ResponseWriter, r *http.Request) (platform.User, bool) {
	if closedInTenants(w, r) {
		return platform.User{}, false
	}
	u, ok := m.userWithUse(w, r)
	if !ok {
		return u, false
	}
	if _, ai := platform.AIPrincipalFrom(r.Context()); ai || m.session(r) == "" {
		platform.Error(w, 403, "YOLO Mode needs you, signed in with a browser")
		return u, false
	}
	return u, true
}

// YoloBegin is step 1: where, how long and how much.
type YoloBegin struct {
	ConversationID string  `json:"conversationId"`
	Minutes        int     `json:"minutes"`
	MaxUSD         float64 `json:"maxUsd"`
}

// YoloStep answers which step comes next; at On, YOLO Mode is on.
type YoloStep struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Step   int    `json:"step"`
	Steps  int    `json:"steps"`
	// WaitSeconds is how long the last SSO step waits.
	WaitSeconds int  `json:"waitSeconds,omitempty"`
	On          bool `json:"on"`
}

func yoloSteps(method string) int {
	if method == "password" {
		return 3
	}
	return 4
}

func (m *Module) beginYolo(w http.ResponseWriter, r *http.Request) {
	u, ok := m.yoloBrowser(w, r)
	if !ok {
		return
	}
	var in YoloBegin
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, err := m.yoloPolicy(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	if why := m.yoloRefused(ctx, u.ID, p); why != "" {
		platform.Error(w, 403, why)
		return
	}
	if !slices.Contains(yoloMinutes, in.Minutes) || in.Minutes > p.MaxMinutes {
		platform.Error(w, 400, "Choose one of the times your administrator allows")
		return
	}
	if math.IsNaN(in.MaxUSD) || in.MaxUSD <= 0 || in.MaxUSD > p.MaxUSD {
		platform.Error(w, 400, "Choose a spending cap above 0, up to what your administrator allows")
		return
	}
	method, id := m.yoloMethod(ctx, u.ID), newID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO ai_yolo(id,tenant_id,user_id,username,conversation_id,method,minutes,cap_micros,session_id)
 SELECT $1::uuid,$2,$3,$4,c.id,$6,$7,$8,$9 FROM ai_conversations c WHERE c.tenant_id=$2 AND c.user_id=$3 AND c.id::text=$5`,
		id, tid(ctx), u.ID, u.Username, in.ConversationID, method, in.Minutes, int64(math.Round(in.MaxUSD*1e6)), m.session(r))
	if err != nil {
		platform.Error(w, 500, "Could not start")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Conversation not found")
		return
	}
	// Steps nobody finished are not kept.
	_, _ = m.DB.Exec(ctx, `DELETE FROM ai_yolo WHERE state='confirming' AND created_at<now()-interval '1 hour'`)
	platform.JSON(w, 201, YoloStep{ID: id, Method: method, Step: 2, Steps: yoloSteps(method)})
}

// YoloConfirm answers the step the server is at.
type YoloConfirm struct {
	Step int `json:"step"`
	// Agreed are the three statements of step 2.
	Agreed   []bool `json:"agreed,omitempty"`
	Password string `json:"password,omitempty"`
	Phrase   string `json:"phrase,omitempty"`
}

func (m *Module) confirmYolo(w http.ResponseWriter, r *http.Request) {
	u, ok := m.yoloBrowser(w, r)
	if !ok {
		return
	}
	var in YoloConfirm
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var method string
	var step int
	var stepAt, created time.Time
	err := m.DB.QueryRow(ctx, `SELECT method,step,step_at,created_at FROM ai_yolo WHERE id::text=$1 AND tenant_id=$2 AND user_id=$3 AND session_id=$4 AND state='confirming'`, id, tid(ctx), u.ID, m.session(r)).
		Scan(&method, &step, &stepAt, &created)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && time.Since(created) > yoloConfirmFor {
		platform.Error(w, 409, "That took too long; start again")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	if in.Step != step {
		platform.Error(w, 409, "Take the steps in order; start again")
		return
	}
	p, err := m.yoloPolicy(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	if why := m.yoloRefused(ctx, u.ID, p); why != "" {
		platform.Error(w, 403, why)
		return
	}
	if step == 2 {
		if len(in.Agreed) != 3 || slices.Contains(in.Agreed, false) {
			platform.Error(w, 400, "Agree to all three to go on")
			return
		}
		m.nextYoloStep(w, r, id, method, 3)
		return
	}
	// How the person confirms is asked again: an account that has a
	// password always enters it.
	if now := m.yoloMethod(ctx, u.ID); now != method {
		platform.Error(w, 409, "Your account changed; start again")
		return
	}
	if method == "password" {
		// Always the password itself, with the same lockout as sign-in.
		if m.CheckPassword == nil || !m.CheckPassword(w, r, u.ID, in.Password) {
			if m.CheckPassword == nil {
				platform.Error(w, 503, "The password cannot be checked now")
			}
			return
		}
		m.startYolo(w, r, u, id, step)
		return
	}
	if step == 3 {
		if strings.ToUpper(strings.Join(strings.Fields(in.Phrase), " ")) != yoloPhrase {
			platform.Error(w, 400, "Type "+yoloPhrase+" to go on")
			return
		}
		m.nextYoloStep(w, r, id, method, 4)
		return
	}
	if time.Since(stepAt) < yoloWait {
		platform.Error(w, 409, "Wait a moment, then confirm")
		return
	}
	// Someone who is not an administrator and has no password here signs in
	// again with their provider if they have not recently.
	if u.Role != "admin" && (m.StepUp == nil || !m.StepUp(w, r)) {
		return
	}
	m.startYolo(w, r, u, id, step)
}

func (m *Module) nextYoloStep(w http.ResponseWriter, r *http.Request, id, method string, to int) {
	tag, err := m.DB.Exec(r.Context(), `UPDATE ai_yolo SET step=$2,step_at=now() WHERE id::text=$1 AND state='confirming' AND step=$2-1`, id, to)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Start again")
		return
	}
	out := YoloStep{ID: id, Method: method, Step: to, Steps: yoloSteps(method)}
	if to == 4 {
		out.WaitSeconds = int(yoloWait / time.Second)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) startYolo(w http.ResponseWriter, r *http.Request, u platform.User, id string, step int) {
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not turn on YOLO Mode") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	// An earlier one of this conversation that ran out makes room.
	if _, err = tx.Exec(ctx, `UPDATE ai_yolo y SET state='ended',ended_at=LEAST(now(),y.expires_at),ended_why=CASE WHEN y.spent_micros>=y.cap_micros THEN '`+whySpent+`' WHEN y.expires_at<=now() THEN '`+whyTime+`' WHEN NOT (`+yoloLive+`) THEN '`+whyOut+`' ELSE 'It was turned on again.' END
 WHERE y.state='on' AND y.conversation_id=(SELECT conversation_id FROM ai_yolo WHERE id::text=$1)`, id); err != nil {
		fail()
		return
	}
	var conv, method string
	var minutes int
	var limit int64
	err = tx.QueryRow(ctx, `UPDATE ai_yolo SET state='on',started_at=now(),expires_at=now()+make_interval(mins=>minutes) WHERE id::text=$1 AND user_id=$2 AND state='confirming' AND step=$3 RETURNING conversation_id::text,method,minutes,cap_micros`,
		id, u.ID, step).Scan(&conv, &method, &minutes, &limit)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pe) && pe.Code == "23505" {
		platform.Error(w, 409, "Start again")
		return
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "ai.yolo.on", "ai/yolo/"+id, "success", nil,
			map[string]any{"conversation": conv, "confirmedWith": method, "minutes": minutes, "capUsd": float64(limit) / 1e6})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fail()
		return
	}
	platform.JSON(w, 200, YoloStep{ID: id, Method: method, Step: step, Steps: yoloSteps(method), On: true})
}

// endYolo ends one: the person's own, or anyone's for an administrator. It
// never waits for a sign-in.
func (m *Module) endYolo(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	var owner string
	if err := m.DB.QueryRow(ctx, `SELECT user_id FROM ai_yolo WHERE id::text=$1 AND tenant_id=$2 AND state<>'confirming'`, id, tid(ctx)).Scan(&owner); err != nil || owner != u.ID && !realAdmin(r) {
		platform.Error(w, 404, "Not found")
		return
	}
	why := "You ended it."
	if owner != u.ID {
		why = u.Username + " ended it."
	}
	tag, err := m.DB.Exec(ctx, `UPDATE ai_yolo y SET state='ended',ended_at=now(),ended_why=$2 WHERE y.id::text=$1 AND `+yoloLive, id, why)
	if err != nil {
		platform.Error(w, 500, "Could not end YOLO Mode")
		return
	}
	if tag.RowsAffected() > 0 {
		platform.Audit(m.DB, r, "ai.yolo.off", "ai/yolo/"+id, "success")
	}
	platform.JSON(w, 200, map[string]bool{"ended": true})
}

// yoloActive lists everyone's that are on, for administrators: who, how it
// was confirmed and how much it did, never what the conversation is about.
func (m *Module) yoloActive(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	list, err := m.yoloList(r.Context(), yoloLive+` ORDER BY y.started_at DESC`)
	if err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	me := platform.CurrentUser(r).Username
	for i := range list {
		if list[i].Username != me {
			list[i].Title = ""
		}
	}
	platform.JSON(w, 200, list)
}

// looser says next lets YOLO Mode do more than before.
func (p YoloPolicy) looser(next YoloPolicy) bool {
	if !next.Allowed {
		return false
	}
	more := !p.Allowed || next.MaxMinutes > p.MaxMinutes || next.MaxUSD > p.MaxUSD || next.RunScripts && !p.RunScripts || next.RunProduction && !p.RunProduction || next.Who == "groups" && p.Who != "groups"
	for _, g := range next.Groups {
		more = more || next.Who == "groups" && !slices.Contains(p.Groups, g)
	}
	return more
}

func (m *Module) getYoloPolicy(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	p, err := m.yoloPolicy(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) putYoloPolicy(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	in := yoloPolicyOf(nil)
	if !platform.Decode(w, r, &in) {
		return
	}
	switch {
	case in.Who != "admins" && in.Who != "groups":
		platform.Error(w, 400, "Choose who may turn it on")
		return
	case in.Who == "groups" && len(in.Groups) == 0:
		platform.Error(w, 400, "Choose at least one group, or administrators only")
		return
	case !slices.Contains(yoloMinutes, in.MaxMinutes):
		platform.Error(w, 400, "The longest time is 15 minutes, 1 hour or 4 hours")
		return
	case math.IsNaN(in.MaxUSD) || in.MaxUSD <= 0 || in.MaxUSD > yoloMaxUSD:
		platform.Error(w, 400, "The most it may spend is above 0 and at most 1,000 dollars")
		return
	case len(in.Groups) > 100:
		platform.Error(w, 400, "Choose at most 100 groups")
		return
	}
	if in.Groups == nil {
		in.Groups = []string{}
	}
	ctx := r.Context()
	before, err := m.yoloPolicy(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read YOLO Mode")
		return
	}
	if before.looser(in) && (m.StepUp == nil || !m.StepUp(w, r)) {
		return
	}
	fail := func() { platform.Error(w, 500, "Could not save YOLO Mode") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	raw, _ := json.Marshal(in)
	if err = ensurePolicy(ctx, tx); err == nil {
		_, err = tx.Exec(ctx, `UPDATE ai_policy SET yolo=$2,updated_by=$3,updated_at=now() WHERE tenant_id=$1`, tid(ctx), raw, platform.CurrentUser(r).Username)
	}
	if err == nil && !in.Allowed {
		err = endAllYolo(ctx, tx, "YOLO Mode was turned off in AI Policy.")
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "ai.yolo.policy", "ai/policy/yolo", "success", before, in)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fail()
		return
	}
	platform.JSON(w, 200, in)
}

// endAllYolo ends every one that is on, in tx.
func endAllYolo(ctx context.Context, tx pgx.Tx, why string) error {
	_, err := tx.Exec(ctx, `UPDATE ai_yolo y SET state='ended',ended_at=now(),ended_why=$2 WHERE y.tenant_id=$1 AND `+yoloLive, tid(ctx), why)
	return err
}

type yoloTurn struct{}

// yoloOf is the browser session a turn came from, which YOLO Mode must
// belong to; "" is none, and everything asks.
func yoloOf(ctx context.Context) string { s, _ := ctx.Value(yoloTurn{}).(string); return s }

// yoloID is the conversation's YOLO Mode that is on, or "". It answers ""
// too when its person may no longer use it.
func (m *Module) yoloID(ctx context.Context, userID, convID string) (string, YoloPolicy) {
	p, err := m.yoloPolicy(ctx)
	session := yoloOf(ctx)
	if err != nil || session == "" {
		return "", p
	}
	var id string
	if err := m.DB.QueryRow(ctx, `SELECT y.id::text FROM ai_yolo y WHERE y.tenant_id=$1 AND y.user_id=$2 AND y.conversation_id::text=$3 AND y.session_id=$4 AND `+yoloLive, tid(ctx), userID, convID, session).Scan(&id); err != nil {
		return "", p
	}
	if m.yoloRefused(ctx, userID, p) != "" {
		return "", p
	}
	return id, p
}

// asksWhy says why a request waits for a person even in YOLO Mode, or
// nothing when it may run.
func (p YoloPolicy) asksWhy(asks string) string {
	switch asks {
	case AsksNever:
		return ""
	case AsksScripts:
		if p.RunScripts {
			return ""
		}
		return "Your administrator has Scripts and Flows ask first"
	case AsksProduction:
		if p.RunProduction {
			return ""
		}
		return "This is a production Server, which asks first"
	case "":
		return "This always asks, YOLO Mode or not"
	}
	return asks
}

// spendYolo counts a model call against the conversation's YOLO Mode.
func (m *Module) spendYolo(ctx context.Context, userID, convID string, micros int64) {
	if micros > 0 {
		_, _ = m.DB.Exec(ctx, `UPDATE ai_yolo SET spent_micros=spent_micros+$4 WHERE tenant_id=$1 AND user_id=$2 AND conversation_id::text=$3 AND state='on' AND expires_at>now()`, tid(ctx), userID, convID, micros)
	}
}
