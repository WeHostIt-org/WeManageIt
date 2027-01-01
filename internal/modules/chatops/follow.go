package chatops

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A command that starts an execution says so at once, and again when it
// ends: the message changes where the platform lets it, and the person gets
// a second answer where it does not. Only how it ended is said; the output
// stays in the app.

// followed is an execution a message reports.
type followed struct {
	// Run is the execution's ID, and Page the page that shows it.
	Run, Page string
	// Command is what is recorded in the design's fields.
	Command string
}

// RunState is how an execution is now.
type RunState struct {
	// State is pending, running, succeeded, failed or cancelled.
	State string
	Label string
	Took  time.Duration
}

const (
	followEvery = 3 * time.Second
	followLife  = 24 * time.Hour
	// tokenLife is how long Discord lets an answer be changed, less a
	// minute.
	tokenLife     = 14 * time.Minute
	followPurpose = "chatops.follow"
)

// follow keeps a message to change it when its execution ends. message is
// the one to change; without it the person is answered again.
func (m *Module) follow(ctx context.Context, c Connection, e Event, u platform.User, message string, f *followed) {
	if f == nil || f.Run == "" || m.RunStates == nil || c.tenant != tenant.Platform {
		return
	}
	id, sealed := platform.ID(), ""
	if message == "" {
		if e.UserID == "" {
			return
		}
		if e.Token != "" {
			var err error
			if sealed, err = m.keys().Seal(ctx, tenantOf(ctx), followPurpose, id, e.Token); err != nil {
				slog.WarnContext(ctx, "ChatOps: an execution cannot be followed", "connection", c.ID, "error", err)
				return
			}
		}
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO chatops_runs(tenant_id,id,connection_id,channel,message,chat_user,sealed,username,command,run,page,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		tenantOf(ctx), id, c.ID, e.ChannelID, message, e.UserID, sealed, u.Username, f.Command, f.Run, f.Page, m.now()); err != nil {
		slog.WarnContext(ctx, "ChatOps: an execution cannot be followed", "connection", c.ID, "error", err)
	}
}

// followUp says how the executions that ended did. Each is taken from the
// table first, so it is said once.
func (m *Module) followUp(ctx context.Context) error {
	if m.RunStates == nil {
		return nil
	}
	ctx = tenant.With(tenant.AsPlatform(ctx), tenant.Platform)
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT run FROM chatops_runs WHERE tenant_id=1 LIMIT 500`)
	if err != nil {
		return err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(runs) == 0 {
		return err
	}
	states, err := m.RunStates(ctx, runs)
	if err != nil {
		return err
	}
	for _, run := range runs {
		x, known := states[run]
		if known && (x.State == "pending" || x.State == "running") {
			continue
		}
		type row struct{ id, connection, channel, message, user, sealed, name, command, page string }
		rows, err := m.DB.Query(ctx, `DELETE FROM chatops_runs WHERE tenant_id=1 AND run=$1 AND ($2 OR created_at<$3) RETURNING id::text,connection_id::text,channel,message,chat_user,sealed,username,command,page,created_at`, run, known, m.now().Add(-time.Minute))
		if err != nil {
			return err
		}
		type ended struct {
			row
			at time.Time
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ended, error) {
			var e ended
			return e, r.Scan(&e.id, &e.connection, &e.channel, &e.message, &e.user, &e.sealed, &e.name, &e.command, &e.page, &e.at)
		})
		if err != nil {
			return err
		}
		if !known {
			// Its record was removed; there is nothing to say.
			continue
		}
		for _, e := range list {
			m.begin(func(ctx context.Context) {
				if err := m.ended(ctx, e.connection, e.channel, e.message, e.user, e.name, e.command, e.page, run, e.id, e.sealed, e.at, x); err != nil {
					slog.WarnContext(ctx, "ChatOps: the end of an execution could not be told", "connection", e.connection, "error", err)
				}
			}, ctx)
		}
	}
	return nil
}

func (m *Module) ended(ctx context.Context, connection, channel, message, user, name, command, page, run, id, sealed string, at time.Time, x RunState) error {
	c, err := m.connection(ctx, connection)
	if err != nil {
		return err
	}
	if _, listed := m.allowedIn(ctx, &session{m: m, c: c, e: Event{ChannelID: channel}}); !c.Enabled || !listed {
		return nil
	}
	cfg, err := m.config(ctx)
	if err != nil {
		cfg = emptyConfig()
	}
	s := &session{m: m, c: c, cfg: cfg, u: platform.User{Username: name}}
	msg := Message{Title: map[string]string{"succeeded": "Finished", "failed": "Failed", "cancelled": "Cancelled"}[x.State], Links: s.appLink(ctx, "Open "+page, page+"?run="+run)}
	if msg.Title == "" {
		msg.Title = "Ended"
	}
	line := clip(oneLine(x.Label), 200)
	if x.Took > 0 {
		line += ", after " + took(x.Took)
	}
	msg.Lines = []string{line + ".", "Started by " + name + "."}
	kind := "answer"
	if x.State != "succeeded" {
		kind = "error"
	}
	msg = c.clean(cfg.dress(kind, msg, s.words(msg, command)))
	p := providers[c.Provider]
	if message != "" {
		return p.Edit(ctx, m, c, channel, message, msg)
	}
	e := Event{UserID: user, ChannelID: channel}
	if sealed != "" {
		if m.now().Sub(at) > tokenLife {
			// Discord takes no more changes of a private answer, and the
			// channel is not told what only one person was.
			return nil
		}
		if e.Token, err = m.keys().Open(ctx, tenantOf(ctx), followPurpose, id, sealed); err != nil {
			return err
		}
	} else if !p.Private {
		return errors.New("there is no message to change")
	}
	_, err = p.Reply(ctx, m, c, e, msg)
	return err
}

// took says a duration in words.
func took(d time.Duration) string {
	n := int(d.Round(time.Second) / time.Second)
	switch {
	case n <= 1:
		return "a second"
	case n < 60:
		return strconv.Itoa(n) + " seconds"
	case n < 3600:
		return strconv.Itoa(n/60) + " min " + strconv.Itoa(n%60) + " s"
	}
	return strconv.Itoa(n/3600) + " h " + strconv.Itoa(n%3600/60) + " min"
}
