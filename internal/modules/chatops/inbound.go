package chatops

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// RegisterPublic adds the addresses chat platforms post to. They are public:
// the platform's signature or secret is the only credential.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/chatops/{id}", m.receive)
	mux.HandleFunc("PUT /hooks/chatops/{id}/_matrix/app/v1/transactions/{txn}", m.receive)
	mux.HandleFunc("POST /hooks/chatops/{id}/_matrix/app/v1/ping", m.receive)
}

// receive takes a request from a chat platform. An unknown connection, one
// that is turned off and a request that cannot be verified answer alike.
func (m *Module) receive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	refused := func() { platform.Error(w, 401, "The request could not be verified") }
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) || m.Vault == nil {
		refused()
		return
	}
	// Whoever keeps sending what cannot be verified is turned away from
	// memory, before anything is read.
	from := id + " " + platform.AddressBucket(platform.ClientAddress(r))
	if m.unverified.count(m.now(), from) >= refusedMinute {
		platform.Error(w, 429, "Too many requests that could not be verified. Try again in a minute.")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		platform.Error(w, 413, "A request is at most 256 KB")
		return
	}
	// The connection's own row says which tenant it is in, whatever the
	// address the request came to. The work outlives the request, and
	// carries nothing of it.
	list, err := m.connections(tenant.AsPlatform(r.Context()), `id::text=$1 AND enabled`, id)
	if err != nil {
		platform.Error(w, 503, "Try again shortly")
		return
	}
	if len(list) == 0 {
		refused()
		return
	}
	c := list[0]
	if c.DialOut || strings.Contains(r.URL.Path, "/_matrix/") != (c.Provider == "matrix") {
		refused()
		return
	}
	ctx := tenant.With(context.Background(), c.tenant)
	reason := "not verified"
	var in Inbound
	if c.from(platform.ClientAddress(r)) {
		in, err = providers[c.Provider].Verify(m, c, r, body)
	} else {
		reason, err = "the address is not allowed", errUnverified
	}
	if err != nil {
		m.unverified.add(m.now(), from)
		// Written once a minute, counted in memory first: a request nobody
		// verified must not make the database work, or fill the trail.
		if m.unverified.add(m.now(), "said "+c.ID) == 1 && m.allow(ctx, "refused:"+c.ID, 1) {
			_, _ = m.DB.Exec(ctx, `UPDATE chatops_connections SET last_refused_at=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), c.ID, m.now())
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "chat platform", Action: "auth.failed", Resource: "ChatOps connection " + c.Name, Outcome: "denied", Category: "authentication",
				Address: platform.ClientAddress(r), Details: map[string]string{"provider": c.Provider, "reason": reason}})
		}
		refused()
		return
	}
	answer, start := m.deal(ctx, c, in)
	start()
	if answer == nil {
		// Slack takes an empty answer as "received".
		w.WriteHeader(200)
		return
	}
	platform.JSON(w, 200, answer)
}

// deal answers a verified request: what the platform is told at once, and
// the work that follows.
func (m *Module) deal(ctx context.Context, c Connection, in Inbound) (any, func()) {
	nothing := func() {}
	if in.Answer != nil {
		return in.Answer, nothing
	}
	if in.Ask != nil {
		return providers[c.Provider].Suggested(m.suggest(ctx, c, *in.Ask)), nothing
	}
	var work []Event
	for _, e := range in.Events {
		// A delivery already taken (a platform's retry, or a replay) is
		// acknowledged and does nothing.
		if !m.admit(ctx, c, e) || !m.firstDelivery(ctx, c.ID, e.ID) {
			continue
		}
		// Some platforms take a form only as the answer to the request.
		if modal := providers[c.Provider].Modal; modal != nil && mayForm(e) {
			if f := m.formFor(ctx, c, e); f != nil {
				return modal(*f), nothing
			}
		}
		work = append(work, e)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE chatops_connections SET last_event_at=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), c.ID, m.now())
	return in.Ack, func() {
		for _, e := range work {
			m.begin(func(ctx context.Context) { m.handle(ctx, c, e) }, ctx)
		}
	}
}

// admit counts an event and says whether it is taken. The narrowest limit
// comes first, so what one account sends too much of is not taken from its
// channel or the connection. Accounts that are not linked have a budget of
// their own and cannot use up that of the people who are.
func (m *Module) admit(ctx context.Context, c Connection, e Event) bool {
	over := func(key, detail, line string) bool {
		// Said and recorded once a minute, then nothing.
		if m.allow(ctx, "limited:"+key, 1) {
			m.begin(func(ctx context.Context) {
				m.record(ctx, c, e, platform.User{}, "too many commands", "refused", detail)
				m.reply(ctx, c, e, Message{Title: "Slow Down", Lines: []string{line + " Wait a minute and try again."}})
			}, ctx)
		}
		return false
	}
	who := "user:" + digest(c.ID, e.UserID)
	// The database is asked only until this Core alone has seen too many.
	if m.events.add(m.now(), who) > perUserMinute+1 {
		return false
	}
	if !m.allow(ctx, who, perUserMinute) {
		return over(who, "rate limit", "Too many commands.")
	}
	var linked bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM chatops_links WHERE tenant_id=$1 AND connection_id::text=$2 AND chat_user=$3)`, tenantOf(ctx), c.ID, e.UserID).Scan(&linked); err != nil {
		return false
	}
	if !linked {
		return m.allow(ctx, "unlinked:"+c.ID, unlinkedMinute)
	}
	if channel := "channel:" + digest(c.ID, e.ChannelID); !m.allow(ctx, channel, perChannelMinute) {
		return over(channel, "rate limit of the channel", "Too many commands in this channel.")
	}
	return m.allow(ctx, "connection:"+c.ID, perConnectionMinute)
}

// recordUnlinked records a refusal of an account nobody linked, once a
// minute for each account: anyone in the chat can cause one.
func (m *Module) recordUnlinked(ctx context.Context, c Connection, e Event, what, detail string) {
	if m.allow(ctx, "told:"+digest(c.ID, e.UserID), 1) {
		m.record(ctx, c, e, platform.User{}, what, "refused", detail)
	}
}

// begin runs work after the answer, a bounded number at once.
func (m *Module) begin(f func(context.Context), ctx context.Context) {
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		select {
		case m.slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-m.slots }()
		defer func() {
			if p := recover(); p != nil {
				slog.ErrorContext(ctx, "ChatOps: answering a command failed", "panic", p, "stack", string(debug.Stack()))
			}
		}()
		f(ctx)
	}()
}

// firstDelivery remembers a delivery's ID and says whether it is new.
func (m *Module) firstDelivery(ctx context.Context, connection, id string) bool {
	tag, err := m.DB.Exec(ctx, `INSERT INTO chatops_seen(tenant_id,id,connection_id,delivery,seen_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, tenantOf(ctx), platform.ID(), connection, id, m.now())
	return err == nil && tag.RowsAffected() == 1
}

// session is one person's command being answered.
type session struct {
	m   *Module
	c   Connection
	e   Event
	ch  Channel
	u   platform.User
	uid string
	// link is the row that ties the chat account to the person.
	link string
	// cfg are the published settings, and public says that the answer is for
	// the whole channel.
	cfg    Config
	public bool
	// incident is the number of the incident whose room this is, or 0.
	room int64
	// shown are the rules that say who sees the answer, where a shortcut
	// runs a built-in command.
	shown *Rules
}

// source names the chat account in audit entries, next to the person.
func (s *session) source() string {
	return "chatops:" + s.c.Provider + ":" + s.e.ChannelID + ":" + s.e.UserID
}

// reply answers the person; the ID is that of a message that can be changed
// later, if there is one.
func (m *Module) reply(ctx context.Context, c Connection, e Event, msg Message) (string, bool) {
	id, err := providers[c.Provider].Reply(ctx, m, c, e, c.clean(msg))
	if err != nil {
		slog.WarnContext(ctx, "ChatOps: an answer could not be sent", "connection", c.ID, "provider", c.Provider, "error", err)
	}
	return id, err == nil
}

// record keeps what happened: the page's list, and the audit trail with the
// platform, the channel, the chat account and the command. what never holds
// argument values.
func (m *Module) record(ctx context.Context, c Connection, e Event, u platform.User, what, outcome, detail string) {
	what, detail = clip(c.scrub(oneLine(what)), 200), clip(c.scrub(oneLine(detail)), 300)
	_, _ = m.DB.Exec(ctx, `INSERT INTO chatops_activity(tenant_id,id,at,connection_id,channel,chat_user,chat_name,username,command,outcome,detail) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		tenantOf(ctx), platform.ID(), m.now(), c.ID, e.ChannelID, e.UserID, clip(oneLine(e.UserName), 100), u.Username, what, outcome, detail)
	actor := u.Username
	if actor == "" {
		actor = "unlinked chat account"
	}
	actor += " via chatops:" + c.Provider + ":" + e.ChannelID + ":" + e.UserID
	audited := map[string]string{"done": "success", "waiting": "started", "refused": "denied", "failed": "failed"}[outcome]
	if err := platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, ActorID: u.ID, Action: "chatops.command", Resource: what, Outcome: audited,
		Details: map[string]string{"via": "chatops", "provider": c.Provider, "connection": c.Name, "channel": e.ChannelID, "chatUser": e.UserID, "command": what, "detail": detail}}); err != nil {
		slog.ErrorContext(ctx, "ChatOps: a command could not be audited", "error", err)
	}
}

const notLinked = "This chat account is not linked. Open ChatOps in WeManageIt, choose Link Chat Account and send the code here: link <code>."

// handle answers one event.
func (m *Module) handle(ctx context.Context, c Connection, e Event) {
	if e.Value == "join" && c.Provider == "matrix" {
		if err := m.call(ctx, c, "POST", m.address(c, "")+"/_matrix/client/v3/rooms/"+url.PathEscape(e.ChannelID)+"/join", bearer(c.secrets["asToken"]), map[string]any{}, nil); err != nil {
			slog.WarnContext(ctx, "ChatOps: joining a listed room failed", "connection", c.ID, "error", err)
		}
		return
	}
	if e.Outdated {
		m.renew(ctx, c)
	}
	s := &session{m: m, c: c, e: e}
	var allowed bool
	s.ch, allowed = m.allowedIn(ctx, s)
	var err error
	if s.cfg, err = m.config(ctx); err != nil {
		slog.ErrorContext(ctx, "ChatOps: the settings could not be read", "error", err)
		m.reply(ctx, c, e, Message{Title: "Not Done", Lines: []string{"WeManageIt could not do that. Try again, or use the app."}})
		return
	}
	cmd, cmdErr := s.read(e)
	// Linking and help work in any chat, such as a private one with the bot.
	switch cmd.name {
	case "link":
		s.doLink(ctx, cmd)
		return
	case "help":
		m.reply(ctx, c, e, s.help(allowed))
		return
	}
	linked := m.DB.QueryRow(ctx, `UPDATE chatops_links SET last_used_at=$4 WHERE tenant_id=$1 AND connection_id::text=$2 AND chat_user=$3 RETURNING id::text,user_id::text`, tenantOf(ctx), c.ID, e.UserID, m.now()).Scan(&s.link, &s.uid) == nil
	if s.answersPublic(cmd, linked) {
		s.publicStatus(ctx)
		return
	}
	if cmd.name == "whoami" {
		s.whoami(ctx, linked, allowed)
		return
	}
	if !linked {
		m.recordUnlinked(ctx, c, e, cmd.word(), "not linked")
		m.reply(ctx, c, e, Message{Title: "Link Your Account First", Lines: []string{notLinked}})
		return
	}
	u, ok := m.ActiveUser(ctx, s.uid)
	if !ok {
		m.record(ctx, c, e, platform.User{}, cmd.word(), "refused", "the linked account is not active")
		m.reply(ctx, c, e, Message{Title: "Not Allowed", Lines: []string{"The linked WeManageIt account is not active."}})
		return
	}
	s.u = u
	if cmd.name == "unlink" {
		_, err := m.DB.Exec(ctx, `DELETE FROM chatops_links WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), s.link)
		s.finish(ctx, cmd, Message{Title: "Unlinked", Lines: []string{"This chat account no longer acts as " + u.Username + "."}}, err)
		return
	}
	if !allowed {
		m.record(ctx, c, e, u, cmd.word(), "refused", "the channel is not on the allow list")
		m.reply(ctx, c, e, Message{Title: "Not Allowed Here", Lines: []string{"This channel is not on the connection's list, so commands are not taken from it. Its ID is " + e.ChannelID + "."}})
		return
	}
	var msg Message
	if err = cmdErr; err == nil && cmd.own != nil && len(cmd.args) == 2 && (e.Value != "" || (e.Form != "" && cmd.args[1] != "")) {
		var known map[string]string
		if known, err = s.fromAlert(ctx, *cmd.own, cmd.args[1]); err == nil {
			if cmd.typed == nil {
				cmd.typed = map[string]string{}
			}
			maps.Copy(cmd.typed, known)
		}
	}
	if err == nil && s.openForm(ctx, cmd) {
		return
	}
	if err == nil && cmd.asks() {
		// The assistant takes longer than a command may.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), askTime)
		defer cancel()
	}
	if err == nil {
		msg, err = s.run(ctx, cmd)
	}
	s.finish(ctx, cmd, msg, err)
}

// read reads an event as a command: a built-in one, or one of the
// administrators' own.
func (s *session) read(e Event) (parsed, error) {
	if e.Form != "" {
		return s.sent(e)
	}
	p := parse(e)
	own := func(x OwnCommand, words []string) (parsed, error) {
		p.own, p.name = &x, x.Name
		var err error
		if p.typed = e.Named; p.typed == nil {
			p.typed, err = x.typed(words)
		}
		return p, err
	}
	if p.name == "own" && e.Value != "" && len(p.args) == 2 {
		if x, ok := s.cfg.ownID(p.args[0]); ok {
			p.own, p.name = &x, x.Name
			return p, nil
		}
		return p, refuse(404, "This button was taken away.")
	}
	if e.Value != "" {
		return p, nil
	}
	if e.Slash != "" {
		if e.Slash == "status" && s.cfg.publicIn(s.c) {
			p.name = "public"
			return p, nil
		}
		if x, ok := s.cfg.own(e.Slash); ok {
			return own(x, split(clip(e.Text, 2000)))
		}
		if s.c.Provider != "slack" {
			p.name = "unknown"
			return p, nil
		}
	}
	if y, builtIn := specOf(p.name); !builtIn || (y.later && len(e.Words) == 0) {
		if x, ok := s.cfg.own(p.name); ok {
			return own(x, p.args)
		}
	}
	return p, nil
}

// words are the fields a design of an answer, a confirmation or an error can
// use.
func (s *session) words(msg Message, command string) map[string]any {
	return map[string]any{"title": msg.Title, "body": strings.Join(msg.Lines, "\n"), "user": s.u.Username, "command": command}
}

// finish records and sends a command's answer.
func (s *session) finish(ctx context.Context, cmd parsed, msg Message, err error) {
	outcome, detail := "done", ""
	switch x := err.(type) {
	case nil:
		if msg.Title == waitingTitle {
			outcome = "waiting"
		}
	case refusal:
		outcome, detail = "refused", x.message
		if x.status >= 500 {
			outcome = "failed"
		}
		msg = Message{Title: "Not Done", Lines: []string{x.message}}
	default:
		slog.ErrorContext(ctx, "ChatOps: a command failed", "command", cmd.word(), "error", err)
		outcome, detail = "failed", "internal error"
		msg = Message{Title: "Not Done", Lines: []string{"WeManageIt could not do that. Try again, or use the app."}}
	}
	s.m.record(ctx, s.c, s.e, s.u, cmd.label(), outcome, detail)
	kind := map[string]string{"done": "answer", "waiting": "confirm"}[outcome]
	if kind == "" {
		kind = "error"
	}
	msg = s.cfg.dress(kind, msg, s.words(msg, cmd.word()))
	if outcome == "done" && s.public && providers[s.c.Provider].Private {
		// The channel sees the answer with who asked; refusals stay with the
		// person.
		said := msg
		by := "Asked by " + s.u.Username
		if cmd.name != "confirm" {
			by += " with " + cmd.word()
		}
		said.Lines = append(slices.Clone(msg.Lines), by+".")
		id, err := s.m.post(ctx, s.c, s.e.ChannelID, "", said)
		if err == nil {
			s.m.follow(ctx, s.c, s.e, s.u, id, msg.follow)
			msg = Message{Title: "Done", Lines: []string{"The answer is in the channel."}}
		} else {
			slog.WarnContext(ctx, "ChatOps: an answer could not be shown to the channel", "connection", s.c.ID, "error", err)
			msg.Lines = append(slices.Clone(msg.Lines), "The bot may not post here, so only you see this.")
		}
	}
	if id, ok := s.m.reply(ctx, s.c, s.e, msg); ok {
		s.m.follow(ctx, s.c, s.e, s.u, id, msg.follow)
	}
}

// renew registers a connection's commands again, after a command came in the
// form of an earlier version. The platform shows people the new ones within
// a few minutes; until then the old form works.
func (m *Module) renew(ctx context.Context, c Connection) {
	if !m.allow(ctx, "renew:"+c.ID, 1) {
		return
	}
	if _, err := providers[c.Provider].Register(ctx, m, c, m.base(ctx)+c.Endpoint); err != nil {
		slog.WarnContext(ctx, "ChatOps: renewing the commands failed", "connection", c.ID, "provider", c.Provider, "error", err)
	}
}

// doLink ties the chat account that sent a code to the person who made it.
func (s *session) doLink(ctx context.Context, cmd parsed) {
	m, c, e := s.m, s.c, s.e
	refused := func(why, line string) {
		m.recordUnlinked(ctx, c, e, "link", why)
		m.reply(ctx, c, e, Message{Title: "Not Linked", Lines: []string{line}})
	}
	if !m.allow(ctx, "link:"+digest(c.ID, e.UserID), linkTriesMinute) {
		refused("too many tries", "Too many tries. Wait a minute, then send the code again.")
		return
	}
	code := strings.Join(cmd.args, " ")
	if len(tidyCode(code)) != codeLength {
		refused("no whole code", "That is not a whole code. A code has four groups of four letters and digits. Copy it from WeManageIt, under ChatOps, and send link with the code.")
		return
	}
	var user string
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The code is used up by the first account that sends it.
		if err := tx.QueryRow(ctx, `DELETE FROM chatops_codes WHERE tenant_id=$1 AND connection_id::text=$2 AND digest=$3 AND expires_at>$4 RETURNING user_id::text`,
			tenantOf(ctx), c.ID, codeDigest(c.ID, code), m.now()).Scan(&user); err != nil {
			return err
		}
		// Linking again starts afresh: what the old link was waiting to do
		// goes with it.
		if _, err := tx.Exec(ctx, `DELETE FROM chatops_links WHERE tenant_id=$1 AND connection_id::text=$2 AND chat_user=$3`, tenantOf(ctx), c.ID, e.UserID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO chatops_links(tenant_id,id,connection_id,chat_user,chat_name,user_id,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			tenantOf(ctx), platform.ID(), c.ID, e.UserID, clip(oneLine(e.UserName), 100), user, m.now())
		return err
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.ErrorContext(ctx, "ChatOps: linking a chat account failed", "connection", c.ID, "error", err)
			refused("internal error", "WeManageIt could not link the account. Try again shortly.")
			return
		}
		if other := m.codeFor(ctx, code); other != "" {
			refused("code for another connection", "This code is for the connection "+other+". Make one for "+c.Name+" in WeManageIt, under ChatOps.")
			return
		}
		refused("wrong or expired code", "The code is wrong or has expired. Make a new one in WeManageIt, under ChatOps: only the newest one works, once, for 10 minutes.")
		return
	}
	u, ok := m.ActiveUser(ctx, user)
	if !ok {
		_, _ = m.DB.Exec(ctx, `DELETE FROM chatops_links WHERE tenant_id=$1 AND connection_id::text=$2 AND chat_user=$3`, tenantOf(ctx), c.ID, e.UserID)
		refused("the account is not active", "The WeManageIt account that made the code is not active.")
		return
	}
	m.record(ctx, c, e, u, "link", "done", "")
	m.reply(ctx, c, e, Message{Title: "Linked", Lines: []string{"This chat account now acts as " + u.Username + ", with that account's rights. Send help to see what you can do, or unlink to stop."}})
}

// codeFor names the tenant's connection a working code was made for, when it
// was sent to another one; "" when there is none. Whoever holds the code was
// shown that name with it.
func (m *Module) codeFor(ctx context.Context, code string) string {
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.name,k.digest FROM chatops_codes k JOIN chatops_connections c ON c.id=k.connection_id AND c.tenant_id=k.tenant_id WHERE k.tenant_id=$1 AND k.expires_at>$2`, tenantOf(ctx), m.now())
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, digest string
		if rows.Scan(&id, &name, &digest) == nil && hmac.Equal([]byte(digest), []byte(codeDigest(id, code))) {
			return name
		}
	}
	return ""
}

func (s *session) whoami(ctx context.Context, linked, allowed bool) {
	lines := []string{"Your chat ID is " + s.e.UserID + ".", "This channel's ID is " + s.e.ChannelID + "."}
	if linked {
		if u, ok := s.m.ActiveUser(ctx, s.uid); ok {
			lines = append(lines, "You act as "+u.Username+".")
		}
	} else {
		lines = append(lines, notLinked)
	}
	if !allowed {
		lines = append(lines, "An administrator has not listed this channel for commands.")
	}
	s.m.reply(ctx, s.c, s.e, Message{Title: "Who You Are", Lines: lines})
}

// answer is a response of Core's API to a call made as the person.
type answer struct {
	head   http.Header
	status int
	body   []byte
	over   bool
}

func (a *answer) Header() http.Header { return a.head }
func (a *answer) WriteHeader(code int) {
	if a.status == 0 {
		a.status = code
	}
}
func (a *answer) Write(b []byte) (int, error) {
	a.WriteHeader(200)
	if len(a.body)+len(b) > 8<<20 {
		a.over = true
		return 0, io.ErrShortWrite
	}
	a.body = append(a.body, b...)
	return len(b), nil
}

// api calls Core's API as the linked person, in the connection's tenant,
// and reads the answer into out. What Core refuses is a refusal with
// Core's own words.
func (s *session) api(ctx context.Context, method, path string, in, out any) error {
	if s.m.API == nil {
		return refuse(503, "WeManageIt is not ready. Try again shortly.")
	}
	ctx = platform.WithAutomation(platform.WithUser(platform.WithoutFlowRun(tenant.With(tenant.AsPlatform(ctx), s.c.tenant)), s.u), s.source())
	// Handlers expect a body, as a server always gives them one.
	var body io.Reader = http.NoBody
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://core"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// The gate acts in this tenant or refuses; the person's home does not
	// apply.
	req.Header.Set("X-WMI-Tenant", s.c.tenant.String())
	res := &answer{head: http.Header{}}
	s.m.API.ServeHTTP(res, req)
	if res.over {
		return refuse(500, "The answer is too large for chat. Use the app.")
	}
	if res.status == 0 {
		res.status = 200
	}
	if res.status > 299 {
		var e platform.ErrorBody
		_ = json.Unmarshal(res.body, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("WeManageIt answered %d", res.status)
		}
		if res.status == 404 && e.Error == "404 page not found" {
			e.Error = "Not found"
		}
		return refuse(res.status, clip(oneLine(e.Error), 300))
	}
	if out != nil && len(res.body) > 0 {
		return json.Unmarshal(res.body, out)
	}
	return nil
}
