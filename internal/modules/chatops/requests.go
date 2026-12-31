package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Commands that change something important wait for a confirmation. Where
// the connection confirms in the app (the default) the person opens a link,
// signs in as themselves with a recent sign-in, and confirms there; the
// link itself gives nothing. A request belongs to one person, works once
// and expires.

const waitingTitle = "Confirm First"

// request is the call to Core's API a confirmation makes. It is sealed in
// the database: an Action's values may be secrets.
type request struct {
	// Command is the command it came from, and Runnable the Action or
	// Procedure it starts: both are checked again when it is confirmed.
	Command  string `json:"command"`
	Runnable string `json:"runnable,omitempty"`
	// Own is the ID of the administrators' command it came from, and Book
	// the Runbook an alert's button starts.
	Own  string `json:"own,omitempty"`
	Book string `json:"book,omitempty"`

	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   map[string]any `json:"body,omitempty"`
	// Done is what is said when it worked, and Page the page to open.
	Done string `json:"done"`
	Page string `json:"page,omitempty"`
	// Note is added to the threads of the alert Alert, with who did it. A
	// request without a Path does only that.
	Note  string `json:"note,omitempty"`
	Alert int64  `json:"alert,omitempty"`
}

// wait keeps a command until its person confirms it.
func (s *session) wait(ctx context.Context, command, summary, confirmIn string, r request) (Message, error) {
	m := s.m
	r.Command = command
	if s.c.appOnly() {
		// Nothing there proves who a second person is.
		if confirmIn == "second" {
			return Message{}, refuse(403, "This needs a second person, which "+providers[s.c.Provider].Label+" cannot prove. Use the app.")
		}
		confirmIn = "app"
	}
	plain, err := json.Marshal(r)
	if err != nil {
		return Message{}, err
	}
	id := platform.ID()
	if confirmIn == "app" && m.base(ctx) == "" {
		return Message{}, refuse(503, "This needs a confirmation in the app, and WeManageIt's public address is not set. Ask an administrator.")
	}
	sealed, err := m.keys().Seal(ctx, tenantOf(ctx), requestPurpose, id, string(plain))
	if err != nil {
		return Message{}, err
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO chatops_requests(tenant_id,id,connection_id,channel,link_id,user_id,command,summary,sealed,confirm_in,created_at,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		tenantOf(ctx), id, s.c.ID, s.e.ChannelID, s.link, s.u.ID, command, clip(s.c.scrub(summary), 400), sealed, confirmIn, m.now(), m.now().Add(requestLife)); err != nil {
		return Message{}, err
	}
	msg := Message{Title: waitingTitle, Lines: []string{summary + "."}}
	cancel := Button{Label: "Cancel", Value: "no:" + id, Command: "cancel " + id[:8]}
	if confirmIn == "app" {
		msg.Lines = append(msg.Lines, "Open the app to confirm within 10 minutes. It asks you to sign in again if you have not lately.")
		msg.Links = []Link{{"Confirm in WeManageIt", m.base(ctx) + "/#ChatOps?request=" + id}}
		msg.Buttons = []Button{cancel}
		return msg, nil
	}
	msg.Buttons = []Button{{Label: "Confirm", Value: "yes:" + id, Command: "confirm " + id[:8], Danger: true}, cancel}
	if confirmIn == "second" {
		// The channel is asked, because the person who asked may not answer.
		msg.Lines = append(msg.Lines, "Asked by "+s.u.Username+". Another person has to confirm it within 10 minutes.")
		msg = s.cfg.dress("confirm", msg, s.words(msg, command))
		if _, err := m.post(ctx, s.c, s.e.ChannelID, "", msg); err != nil {
			slog.WarnContext(ctx, "ChatOps: a second person could not be asked", "connection", s.c.ID, "error", err)
			m.failed(ctx, id, s.u.ID)
			return Message{}, refuse(502, "The channel could not be asked for a second person. The bot may not post here.")
		}
		s.public = false
		return Message{Title: waitingTitle, Lines: []string{summary + ".", "Another person in this channel has to confirm it within 10 minutes."}, Buttons: []Button{cancel}}, nil
	}
	msg.Lines = append(msg.Lines, "Confirm within 10 minutes.")
	return msg, nil
}

// take uses up a waiting request of a person: of the pressed button's or
// typed ID, and only where it may be confirmed (in: chat or app).
func (m *Module) take(ctx context.Context, id, user, link, in, state string) (request, string, error) {
	var r request
	if len(id) < 8 || strings.Trim(id, "0123456789abcdef-") != "" {
		return r, "", refuse(404, "Nothing is waiting under that ID.")
	}
	var full, sealed, summary string
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text,sealed,summary FROM chatops_requests WHERE tenant_id=$1 AND id::text LIKE $2||'%' AND user_id::text=$3 AND ($4='' OR link_id::text=$4) AND ($5='' OR confirm_in=$5)
 AND state='waiting' AND expires_at>$6 FOR UPDATE`, tenantOf(ctx), id, user, link, in, m.now())
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			n++
			if err := rows.Scan(&full, &sealed, &summary); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if n != 1 {
			return pgx.ErrNoRows
		}
		_, err = tx.Exec(ctx, `UPDATE chatops_requests SET state=$3,answered_at=$4 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), full, state, m.now())
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return r, "", refuse(404, "Nothing is waiting under that ID. It may have expired, been answered, or need confirming in the app.")
	}
	if err != nil {
		return r, "", err
	}
	plain, err := m.keys().Open(ctx, tenantOf(ctx), requestPurpose, full, sealed)
	if err != nil {
		return r, "", err
	}
	return r, summary, json.Unmarshal([]byte(plain), &r)
}

// recheck reads the connection's rules and the person again: either may
// have changed while a request waited.
func (s *session) recheck(ctx context.Context, r request) error {
	c, err := s.m.connection(ctx, s.c.ID)
	if err != nil || !c.Enabled {
		return refuse(409, "The chat connection is turned off")
	}
	u, ok := s.m.ActiveUser(tenant.AsPlatform(ctx), s.u.ID)
	if !ok {
		return refuse(403, "Your account may not act")
	}
	if s.cfg, err = s.m.config(ctx); err != nil {
		return err
	}
	s.c, s.u = c, u
	var listed bool
	if s.ch, listed = c.channel(s.e.ChannelID); !listed {
		return refuse(403, "The channel is no longer on the connection's list.")
	}
	return s.may(ctx, r)
}

// may says whether the channel and the command's rules allow a request now,
// and with a runnable that Action or Procedure.
func (s *session) may(ctx context.Context, r request) error {
	rule, _, name, known := s.ruleOf(r)
	switch {
	case r.Own != "" && !known:
		return refuse(409, "The command changed while it waited. Send it again.")
	case r.Own != "":
		return s.narrowed(ctx, name, rule, true)
	case r.Book != "":
		if !slices.Contains(s.ch.Commands, "alert-actions") || !s.offersRunbook(ctx, r.Book, r.Alert) {
			return refuse(403, "This channel does not allow that Runbook.")
		}
		return nil
	}
	x, ok := specOf(r.Command)
	if !ok || !s.offered(x) {
		return refuse(404, "That command is not available here.")
	}
	if !slices.Contains(s.ch.Commands, x.group) {
		return refuse(403, "This channel does not allow "+x.name+".")
	}
	if x.name == "run" && !slices.Contains(s.ch.Runnable, r.Runnable) {
		return refuse(403, "This channel does not allow that Action or Procedure.")
	}
	if x.name == "incident" && !slices.Contains(s.ch.Commands, "incidents") {
		return refuse(403, "This channel does not allow changing incidents.")
	}
	return s.narrowed(ctx, x.name, rule, false)
}

// do makes a confirmed call as the person, as they are now.
func (s *session) do(ctx context.Context, r request) (Message, error) {
	if err := s.recheck(ctx, r); err != nil {
		return Message{}, err
	}
	rule, key, name, _ := s.ruleOf(r)
	if err := s.m.claim(ctx, key, name, rule.Wait); err != nil {
		return Message{}, err
	}
	s.public = s.cfg.visible(rule)
	if r.Path == "" {
		if err := s.acknowledges(); err != nil {
			return Message{}, err
		}
		s.m.noteAlert(ctx, r.Alert, r.Note+" by "+s.u.Username+".")
		return Message{Title: "Done", Lines: []string{r.Done}}, nil
	}
	var out struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	var raw json.RawMessage
	if err := s.api(ctx, r.Method, r.Path, r.Body, &raw); err != nil {
		return Message{}, err
	}
	_ = json.Unmarshal(raw, &out)
	if r.Note != "" {
		s.m.noteAlert(ctx, r.Alert, r.Note+" by "+s.u.Username+".")
	}
	msg := Message{Title: "Done", Lines: []string{r.Done}}
	if r.Command == "issue" && out.Key != "" {
		msg.Lines = []string{"Created " + out.Key + "."}
		msg.Links = s.appLink(ctx, "Open "+out.Key, "work/"+out.Key)
	}
	if r.Page != "" {
		page := r.Page
		if out.ID != "" {
			page += "?run=" + out.ID
			if r.Page == "Executions" && s.m.RunStates != nil {
				msg.follow = &followed{Run: out.ID, Page: r.Page, Command: name}
				msg.Lines = append(msg.Lines, "You are told here when it ends.")
			}
		}
		msg.Links = s.appLink(ctx, "Open "+r.Page, page)
	}
	return msg, nil
}

// answerRequest is confirm and cancel, typed or pressed.
func (s *session) answerRequest(ctx context.Context, cmd parsed) (Message, error) {
	if len(cmd.args) != 1 {
		return Message{}, refuse(400, "Give the ID, such as "+cmd.name+" 1a2b3c4d.")
	}
	if msg, ok, err := s.second(ctx, cmd.args[0], cmd.name == "confirm"); ok {
		return msg, err
	}
	if cmd.name == "cancel" {
		_, summary, err := s.m.take(ctx, cmd.args[0], s.u.ID, s.link, "", "cancelled")
		if err != nil {
			return Message{}, err
		}
		return Message{Title: "Cancelled", Lines: []string{summary + "."}}, nil
	}
	if s.c.appOnly() {
		return Message{}, refuse(403, "Confirm this in WeManageIt, under ChatOps.")
	}
	r, _, err := s.m.take(ctx, cmd.args[0], s.u.ID, s.link, "chat", "done")
	if err != nil {
		return Message{}, err
	}
	msg, err := s.do(ctx, r)
	if err != nil {
		s.m.failed(ctx, cmd.args[0], s.u.ID)
	}
	return msg, err
}

func (m *Module) failed(ctx context.Context, id, user string) {
	_, _ = m.DB.Exec(ctx, `UPDATE chatops_requests SET state='failed' WHERE tenant_id=$1 AND id::text LIKE $2||'%' AND user_id::text=$3 AND state='done'`, tenantOf(ctx), id, user)
}

// Request is a command waiting for its person's confirmation.
type Request struct {
	ID         string    `json:"id"`
	Connection string    `json:"connection"`
	Provider   string    `json:"provider"`
	Channel    string    `json:"channel"`
	Command    string    `json:"command"`
	Summary    string    `json:"summary"`
	ConfirmIn  string    `json:"confirmIn"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

func (m *Module) waiting(ctx context.Context, user string) ([]Request, error) {
	rows, err := m.DB.Query(ctx, `SELECT q.id::text,c.name,c.provider,COALESCE((SELECT h.name FROM chatops_channels h WHERE h.connection_id=c.id AND h.channel=q.channel),q.channel),q.command,q.summary,q.confirm_in,q.created_at,q.expires_at
 FROM chatops_requests q JOIN chatops_connections c ON c.id=q.connection_id WHERE q.tenant_id=$1 AND q.user_id::text=$2 AND q.state='waiting' AND q.expires_at>$3 ORDER BY q.created_at DESC LIMIT 50`, tenantOf(ctx), user, m.now())
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Request, error) {
		var q Request
		return q, row.Scan(&q.ID, &q.Connection, &q.Provider, &q.Channel, &q.Command, &q.Summary, &q.ConfirmIn, &q.CreatedAt, &q.ExpiresAt)
	})
	if list == nil {
		list = []Request{}
	}
	return list, err
}

// confirmRequest confirms a waiting command in the app, with a recent
// sign-in, and answers in chat too.
func (m *Module) confirmRequest(w http.ResponseWriter, r *http.Request) {
	m.answerInApp(w, r, true)
}

func (m *Module) cancelRequest(w http.ResponseWriter, r *http.Request) {
	m.answerInApp(w, r, false)
}

func (m *Module) answerInApp(w http.ResponseWriter, r *http.Request, confirm bool) {
	ctx := r.Context()
	id, user := r.PathValue("id"), platform.CurrentUser(r)
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Nothing is waiting under that ID")
		return
	}
	var connection, channel, chatUser, command, where string
	if err := m.DB.QueryRow(ctx, `SELECT q.connection_id::text,q.channel,l.chat_user,q.command,q.confirm_in FROM chatops_requests q JOIN chatops_links l ON l.id=q.link_id
 WHERE q.tenant_id=$1 AND q.id::text=$2 AND q.user_id::text=$3 AND q.state='waiting' AND q.expires_at>$4`, tenantOf(ctx), id, user.ID, m.now()).Scan(&connection, &channel, &chatUser, &command, &where); err != nil {
		platform.Error(w, 404, "Nothing is waiting under that ID. It may have expired or been answered.")
		return
	}
	if confirm && where == "second" {
		platform.Error(w, 403, "Another person has to confirm this, in the channel it was asked in")
		return
	}
	c, err := m.connection(ctx, connection)
	if err != nil || !c.Enabled {
		platform.Error(w, 409, "The chat connection is turned off")
		return
	}
	if confirm {
		if m.Recent == nil {
			platform.Error(w, 503, "Confirming needs a recent sign-in, which is unavailable")
			return
		}
		if !m.Recent(w, r) {
			return
		}
	}
	state := map[bool]string{true: "done", false: "cancelled"}[confirm]
	q, summary, err := m.take(ctx, id, user.ID, "", "", state)
	if err != nil {
		fail(w, r, err)
		return
	}
	// The call is made as the person's own account, not with whatever this
	// request was raised to.
	u, ok := m.ActiveUser(tenant.AsPlatform(ctx), user.ID)
	if !ok {
		platform.Error(w, 403, "Your account may not act")
		return
	}
	e := Event{UserID: chatUser, ChannelID: channel}
	s := &session{m: m, c: c, e: e, u: u, uid: u.ID}
	msg := Message{Title: "Cancelled", Lines: []string{summary + "."}}
	if confirm {
		msg, err = s.do(ctx, q)
	}
	// Recording and telling the chat are the platform's work, not confined
	// to what the page may reach.
	after := tenant.With(tenant.AsPlatform(context.WithoutCancel(ctx)), c.tenant)
	if err != nil {
		m.failed(ctx, id, user.ID)
		m.record(after, c, e, u, command+" confirmed in the app", "failed", err.Error())
		fail(w, r, err)
		return
	}
	m.record(after, c, e, u, command+map[bool]string{true: " confirmed in the app", false: " cancelled in the app"}[confirm], "done", summary)
	if confirm {
		m.begin(func(ctx context.Context) {
			if id, err := m.post(ctx, c, channel, "", Message{Title: "Done", Lines: append(slices.Clone(msg.Lines), "Confirmed by "+u.Username+"."), Links: msg.Links}); err == nil && id != "" {
				m.follow(ctx, c, e, u, id, msg.follow)
			}
		}, after)
	}
	platform.JSON(w, 200, map[string]string{"result": strings.Join(msg.Lines, " ")})
}
