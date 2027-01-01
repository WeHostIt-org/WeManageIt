package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"wemanageit/internal/platform/tenant"
)

// A connection Core makes itself needs no address the platform can reach:
// commands arrive over a WebSocket that Core opens with the bot's own token,
// which is what proves them. Only the active Core connects.

const (
	dialEvery = 10 * time.Second
	// dialRest is the wait after a connection broke, doubled up to dialMost,
	// and dialRefused the one after the platform refused the bot: trying
	// sooner does not help, and Discord resets a token that tries too often.
	dialRest    = 5 * time.Second
	dialMost    = 5 * time.Minute
	dialRefused = 30 * time.Minute
	// dialPing is how often a quiet Slack connection is tested.
	dialPing = 30 * time.Second
	maxFrame = 4 << 20
)

// dialRefusal is an answer that stays the same until someone changes the
// connection or the bot.
type dialRefusal struct{ message string }

func (e dialRefusal) Error() string { return e.message }

// dialed is one connection as it is made again and again.
type dialed struct {
	// up reports that it stands.
	up func()
	// session, resume and seq let Discord send what was missed.
	session, resume string
	seq             atomic.Int64
}

// dialAll keeps the connections that Core makes, until ctx ends.
func (m *Module) dialAll(ctx context.Context) {
	ctx = tenant.AsPlatform(ctx)
	type running struct {
		version int
		stop    context.CancelFunc
	}
	now := map[string]running{}
	if _, err := m.DB.Exec(ctx, `UPDATE chatops_connections SET dial_state='connecting',dial_problem='' WHERE dial_out AND dial_state='connected'`); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "ChatOps: reading the connections failed", "error", err)
	}
	t := time.NewTicker(dialEvery)
	defer t.Stop()
	for {
		rows, err := m.DB.Query(ctx, `SELECT id::text,version FROM chatops_connections WHERE dial_out AND enabled`)
		want := map[string]int{}
		if err == nil {
			for rows.Next() {
				var id string
				var version int
				if err = rows.Scan(&id, &version); err == nil {
					want[id] = version
				}
			}
			rows.Close()
			err = errors.Join(err, rows.Err())
		}
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "ChatOps: reading the connections failed", "error", err)
			}
		} else {
			for id, x := range now {
				if v, there := want[id]; !there || v != x.version {
					x.stop()
					delete(now, id)
				}
			}
			for id, version := range want {
				if _, there := now[id]; !there {
					one, stop := context.WithCancel(ctx)
					now[id] = running{version, stop}
					go m.keep(one, id, version)
				}
			}
		}
		select {
		case <-ctx.Done():
			for _, x := range now {
				x.stop()
			}
			return
		case <-t.C:
		}
	}
}

// keep makes one connection, and again when it breaks.
func (m *Module) keep(ctx context.Context, id string, version int) {
	defer func() {
		if p := recover(); p != nil {
			slog.ErrorContext(ctx, "ChatOps: a connection failed", "connection", id, "panic", p)
		}
	}()
	d, rest := &dialed{}, dialRest
	say := func(state, problem string) {
		if ctx.Err() != nil {
			return
		}
		_, _ = m.DB.Exec(ctx, `UPDATE chatops_connections SET dial_state=$3,dial_problem=$4,dial_at=$5 WHERE id::text=$1 AND version=$2 AND (dial_state<>$3 OR dial_problem<>$4)`, id, version, state, problem, m.now())
	}
	for ctx.Err() == nil {
		list, err := m.connections(ctx, `id::text=$1 AND enabled AND dial_out`, id)
		if err == nil && (len(list) == 0 || list[0].Version != version) {
			return
		}
		if err == nil {
			c := list[0]
			stood := false
			d.up = func() {
				stood = true
				say("connected", "")
			}
			err = providers[c.Provider].Dial(tenant.With(ctx, c.tenant), m, c, d)
			if stood {
				rest = dialRest
			}
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				// The platform asked for a new connection, which is no problem.
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
				continue
			}
			err = errors.New(clip(c.scrub(oneLine(err.Error())), 300) + map[bool]string{true: "\x00"}[isDialRefusal(err)])
		}
		text, refused := strings.CutSuffix(err.Error(), "\x00")
		slog.WarnContext(ctx, "ChatOps: a connection to a chat platform ended", "connection", id, "error", text)
		say("problem", text)
		wait := rest + rand.N(rest/2)
		if refused {
			wait = dialRefused
		} else {
			rest = min(rest*2, dialMost)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func isDialRefusal(err error) bool {
	var x dialRefusal
	return errors.As(err, &x)
}

// socket opens a WebSocket at an address the platform gave.
func (m *Module) socket(ctx context.Context, c Connection, address string) (*websocket.Conn, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.Scheme != "wss" && m.Hosts[c.Provider] == "") {
		return nil, errors.New("the platform gave an address that is not valid")
	}
	if err := m.allowed(ctx, c, u.Hostname()); err != nil {
		return nil, err
	}
	conn, _, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPClient: m.client(c)})
	if err != nil {
		// The address may hold a ticket, so it is not repeated.
		return nil, errors.New(strings.ReplaceAll(err.Error(), address, "the platform's address"))
	}
	conn.SetReadLimit(maxFrame)
	return conn, nil
}

// arrived takes what came over a connection, with its settings as they are
// now.
func (m *Module) arrived(ctx context.Context, c Connection, in Inbound) (any, func(), bool) {
	list, err := m.connections(tenant.AsPlatform(ctx), `id::text=$1 AND enabled AND dial_out`, c.ID)
	if err != nil || len(list) == 0 {
		return nil, nil, false
	}
	// The work outlives this one, and carries nothing of it.
	answer, start := m.deal(tenant.With(context.Background(), c.tenant), list[0], in)
	return answer, start, true
}

// aside runs work beside reading, which must not wait.
func (m *Module) aside(ctx context.Context, f func(context.Context)) {
	// What arrived is answered although the connection ends.
	m.begin(f, context.WithoutCancel(ctx))
}

// frame is a message of Discord's gateway.
type frame struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int64          `json:"s"`
	T  string          `json:"t"`
}

// discordDial is one connection to Discord's gateway. It asks for no events
// but the interactions, which every bot gets.
func discordDial(ctx context.Context, m *Module, c Connection, d *dialed) error {
	address := d.resume
	if d.session == "" || address == "" {
		d.session, d.resume = "", ""
		d.seq.Store(0)
		var gate struct {
			URL   string `json:"url"`
			Limit struct {
				Remaining *int `json:"remaining"`
			} `json:"session_start_limit"`
		}
		if err := m.call(ctx, c, "GET", m.address(c, discordAPI)+"/gateway/bot", discordAuth(c), nil, &gate); err != nil {
			if strings.Contains(err.Error(), "answered 401") {
				return dialRefusal{"Discord does not accept the bot token"}
			}
			return err
		}
		if gate.Limit.Remaining != nil && *gate.Limit.Remaining < 10 {
			return dialRefusal{"The bot connected too often today, and Discord wants it to wait"}
		}
		address = gate.URL
	}
	u, err := url.Parse(address)
	if err != nil {
		return errors.New("Discord gave an address that is not valid")
	}
	u.RawQuery = "v=10&encoding=json"
	conn, err := m.socket(ctx, c, u.String())
	if err != nil {
		// A stored address may be gone; the next try asks for one.
		d.session = ""
		return err
	}
	// Another code than 1000 keeps the session, so what is missed follows.
	defer conn.Close(4000, "")
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var hello struct {
		D struct {
			Every int64 `json:"heartbeat_interval"`
		} `json:"d"`
	}
	first, done := context.WithTimeout(ctx, 20*time.Second)
	err = wsjson.Read(first, conn, &hello)
	done()
	if err != nil || hello.D.Every < 1000 {
		return errors.New("Discord did not greet the bot")
	}
	beat := func() error {
		var seq any
		if n := d.seq.Load(); n > 0 {
			seq = n
		}
		return wsjson.Write(ctx, conn, map[string]any{"op": 1, "d": seq})
	}
	var heard atomic.Bool
	heard.Store(true)
	go func() {
		every := time.Duration(min(hello.D.Every, 120_000)) * time.Millisecond
		wait := time.Duration(rand.Float64() * float64(every))
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = every
			if !heard.Swap(false) {
				cancel(errors.New("Discord stopped answering"))
				return
			}
			if beat() != nil {
				return
			}
		}
	}()
	if d.session != "" {
		err = wsjson.Write(ctx, conn, map[string]any{"op": 6, "d": map[string]any{"token": c.secrets["botToken"], "session_id": d.session, "seq": d.seq.Load()}})
	} else {
		err = wsjson.Write(ctx, conn, map[string]any{"op": 2, "d": map[string]any{"token": c.secrets["botToken"], "intents": 0,
			"properties": map[string]string{"os": "linux", "browser": "WeManageIt", "device": "WeManageIt"}}})
	}
	for err == nil {
		var x frame
		if err = wsjson.Read(ctx, conn, &x); err != nil {
			break
		}
		if x.S != nil {
			d.seq.Store(*x.S)
		}
		switch x.Op {
		case 0:
			switch x.T {
			case "READY":
				var ready struct {
					Session     string `json:"session_id"`
					Resume      string `json:"resume_gateway_url"`
					Application struct {
						ID string `json:"id"`
					} `json:"application"`
				}
				if json.Unmarshal(x.D, &ready) != nil {
					return errors.New("Discord's answer was not understood")
				}
				if ready.Application.ID != "" && ready.Application.ID != c.Settings["applicationId"] {
					return dialRefusal{"The bot token belongs to another application"}
				}
				d.session, d.resume = ready.Session, ready.Resume
				d.up()
			case "RESUMED":
				d.up()
			case "INTERACTION_CREATE":
				raw := x.D
				m.aside(ctx, func(ctx context.Context) { m.interaction(ctx, c, raw) })
			}
		case 1:
			err = beat()
		case 7:
			// A new connection is wanted.
			return nil
		case 9:
			var again bool
			if _ = json.Unmarshal(x.D, &again); !again {
				d.session = ""
			}
			time.Sleep(time.Second)
			return nil
		case 11:
			heard.Store(true)
		}
	}
	if why := context.Cause(ctx); why != nil && !errors.Is(why, context.Canceled) {
		return why
	}
	switch websocket.CloseStatus(err) {
	case 4004:
		d.session = ""
		return dialRefusal{"Discord does not accept the bot token"}
	case 4010, 4011, 4012, 4013, 4014:
		d.session = ""
		return dialRefusal{fmt.Sprintf("Discord does not take the connection (%d)", websocket.CloseStatus(err))}
	case 4003, 4007, 4009, 1000, 1001:
		d.session = ""
		return nil
	}
	return errors.New("the connection to Discord broke")
}

// interaction answers an interaction from the gateway. Discord wants the
// first answer before anything else about it.
func (m *Module) interaction(ctx context.Context, c Connection, raw []byte) {
	in, err := readDiscord(c, raw)
	if err != nil {
		return
	}
	var at struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &at) != nil || !snowflake.MatchString(at.ID) || at.Token == "" {
		return
	}
	answer, start, ok := m.arrived(ctx, c, in)
	if !ok || answer == nil {
		return
	}
	if err := m.call(ctx, c, "POST", m.address(c, discordAPI)+"/interactions/"+at.ID+"/"+url.PathEscape(at.Token)+"/callback", nil, answer, nil); err != nil {
		slog.WarnContext(ctx, "ChatOps: Discord did not take an answer", "connection", c.ID, "error", err)
		return
	}
	start()
}

// slackDial is one Socket Mode connection.
func slackDial(ctx context.Context, m *Module, c Connection, d *dialed) error {
	var open struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		URL   string `json:"url"`
	}
	if err := m.call(ctx, c, "POST", m.address(c, slackAPI)+"/apps.connections.open", bearer(c.secrets["appToken"]), map[string]any{}, &open); err != nil {
		return err
	}
	if !open.OK {
		switch open.Error {
		case "invalid_auth", "not_authed", "token_revoked", "token_expired", "account_inactive", "not_allowed_token_type":
			return dialRefusal{"Slack does not accept the app-level token"}
		case "missing_scope", "no_permission":
			return dialRefusal{"The app-level token needs the connections:write scope"}
		}
		return errors.New("Slack answered: " + clip(oneLine(open.Error), 100))
	}
	conn, err := m.socket(ctx, c, open.URL)
	if err != nil {
		return err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(dialPing):
			}
			one, done := context.WithTimeout(ctx, dialPing)
			err := conn.Ping(one)
			done()
			if err != nil {
				cancel()
				return
			}
		}
	}()
	for {
		var x struct {
			Type     string          `json:"type"`
			Reason   string          `json:"reason"`
			Envelope string          `json:"envelope_id"`
			Payload  json.RawMessage `json:"payload"`
		}
		if err := wsjson.Read(ctx, conn, &x); err != nil {
			return errors.New("the connection to Slack broke")
		}
		switch x.Type {
		case "hello":
			d.up()
		case "disconnect":
			if x.Reason == "link_disabled" {
				return dialRefusal{"Socket Mode is turned off in the Slack app"}
			}
			return nil
		}
		if x.Envelope == "" {
			continue
		}
		// Slack only wants to know that it arrived.
		if err := wsjson.Write(ctx, conn, map[string]string{"envelope_id": x.Envelope}); err != nil {
			return errors.New("the connection to Slack broke")
		}
		f := url.Values{}
		switch x.Type {
		case "slash_commands":
			var fields map[string]any
			_ = json.Unmarshal(x.Payload, &fields)
			for k, v := range fields {
				if s, ok := v.(string); ok {
					f.Set(k, s)
				}
			}
		case "interactive":
			f.Set("payload", string(x.Payload))
		default:
			continue
		}
		in, err := readSlack(c, digest("slack", x.Envelope), f)
		if err != nil {
			continue
		}
		m.aside(ctx, func(ctx context.Context) {
			if _, start, ok := m.arrived(ctx, c, in); ok {
				start()
			}
		})
	}
}
