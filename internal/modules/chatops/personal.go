package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The bot can write to a person privately about what is theirs. Each person
// chooses this for their own linked account. What is told is read from
// Core's API as that person, so it is what they may see. It carries no
// buttons that change anything: commands are taken from listed channels only.

// Notices are what a person can choose to be told: approvals that wait for
// them, their on-call shifts, their executions that failed, and Work's
// notices to them.
var Notices = []string{"approvals", "oncall", "runs", "work"}

// NotifyInput are the notices chosen for a linked account.
type NotifyInput struct {
	Notify []string `json:"notify"`
}

// NotifyResult says whether the bot could write to the person.
type NotifyResult struct {
	Notify  []string `json:"notify"`
	Problem string   `json:"problem"`
}

// OwnRun is an execution a person started.
type OwnRun struct {
	ID, Label string
	Ended     time.Time
}

// toldState is what a person was told, by notice. One that is missing starts
// from now: what was there before is not told.
type toldState struct {
	Approvals *[]string          `json:"approvals,omitempty"`
	OnCall    *map[string]string `json:"oncall,omitempty"`
	Runs      *time.Time         `json:"runs,omitempty"`
	Work      *int64             `json:"work,omitempty"`
}

const personalEvery = time.Minute

func (m *Module) setNotify(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if inTenant(ctx) {
		platform.Error(w, 404, "Not found")
		return
	}
	var in NotifyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	chosen := []string{}
	for _, n := range Notices {
		if slices.Contains(in.Notify, n) {
			chosen = append(chosen, n)
		}
	}
	for _, n := range in.Notify {
		if !slices.Contains(Notices, n) {
			platform.Error(w, 400, "Choose from approvals, oncall, runs and work")
			return
		}
	}
	var connection, chat, direct string
	var before []string
	var raw []byte
	// Only the person themselves: nobody turns this on for someone else.
	err := m.DB.QueryRow(ctx, `SELECT connection_id::text,chat_user,direct,notify,told FROM chatops_links WHERE tenant_id=$1 AND id::text=$2 AND user_id::text=$3`, tenantOf(ctx), r.PathValue("id"), u.ID).Scan(&connection, &chat, &direct, &before, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Linked account not found")
		return
	}
	var told toldState
	if err == nil {
		err = json.Unmarshal(raw, &told)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	for _, n := range Notices {
		if slices.Contains(chosen, n) && slices.Contains(before, n) {
			continue
		}
		switch n {
		case "approvals":
			told.Approvals = nil
		case "oncall":
			told.OnCall = nil
		case "runs":
			told.Runs = nil
		case "work":
			told.Work = nil
		}
	}
	out := NotifyResult{Notify: chosen}
	if len(chosen) > 0 {
		c, err := m.connection(ctx, connection)
		if err != nil {
			fail(w, r, err)
			return
		}
		if !c.Enabled {
			platform.Error(w, 409, "The chat connection is turned off")
			return
		}
		if len(before) == 0 {
			send, cancel := context.WithTimeout(ctx, 15*time.Second)
			direct, err = m.whisper(send, c, chat, direct, Message{Title: "Private Messages Are On", Lines: []string{"WeManageIt writes to you here about what you chose. Change it in WeManageIt, under ChatOps."}})
			cancel()
			if err != nil {
				out.Problem = clip(oneLine(err.Error()), 300)
			}
		}
	}
	raw, _ = json.Marshal(told)
	if _, err := m.DB.Exec(ctx, `UPDATE chatops_links SET notify=$3,told=$4,direct=$5,told_problem=$6 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), r.PathValue("id"), chosen, raw, direct, out.Problem); err != nil {
		fail(w, r, err)
		return
	}
	m.audit(r, "chatops.link.notify", chat, map[string]any{"notify": before}, map[string]any{"notify": chosen})
	platform.JSON(w, 200, out)
}

// whisper writes to one person and returns the private chat it used.
func (m *Module) whisper(ctx context.Context, c Connection, user, direct string, msg Message) (string, error) {
	if direct == "" {
		var err error
		if direct, err = providers[c.Provider].Direct(ctx, m, c, user); err != nil {
			return "", err
		}
		if direct == "" {
			return "", errors.New("the chat platform did not open a private chat")
		}
	}
	_, err := m.post(ctx, c, direct, "", msg)
	return direct, err
}

// tellPeople looks for news for everyone who chose to be told.
func (m *Module) tellPeople(ctx context.Context) error {
	ctx = tenant.With(tenant.AsPlatform(ctx), tenant.Platform)
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,l.connection_id::text,l.chat_user,l.user_id::text,l.direct,l.notify,l.told FROM chatops_links l JOIN chatops_connections c ON c.id=l.connection_id
 WHERE l.tenant_id=1 AND c.enabled AND cardinality(l.notify)>0 ORDER BY l.id`)
	if err != nil {
		return err
	}
	type person struct {
		id, connection, chat, user, direct string
		notify                             []string
		raw                                []byte
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (person, error) {
		var p person
		return p, r.Scan(&p.id, &p.connection, &p.chat, &p.user, &p.direct, &p.notify, &p.raw)
	})
	if err != nil || len(list) == 0 {
		return err
	}
	cfg, err := m.config(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		m.begin(func(ctx context.Context) {
			u, ok := m.ActiveUser(ctx, p.user)
			if !ok {
				return
			}
			c, err := m.connection(ctx, p.connection)
			if err != nil {
				return
			}
			var told toldState
			_ = json.Unmarshal(p.raw, &told)
			before, _ := json.Marshal(told)
			s := &session{m: m, c: c, cfg: cfg, u: u, uid: p.user, e: Event{UserID: p.chat}}
			news := s.news(ctx, p.notify, &told)
			raw, _ := json.Marshal(told)
			if string(raw) == string(before) && len(news) == 0 {
				return
			}
			// Remembered first: a message that cannot be sent is not tried for
			// ever. If the choice changed meanwhile, the next look tells.
			tag, err := m.DB.Exec(ctx, `UPDATE chatops_links SET told=$2 WHERE tenant_id=1 AND id::text=$1 AND told=$3 AND notify=$4`, p.id, raw, p.raw, p.notify)
			if err != nil || tag.RowsAffected() == 0 || len(news) == 0 {
				return
			}
			direct, problem := p.direct, ""
			for _, msg := range news {
				if direct, err = m.whisper(ctx, c, p.chat, direct, msg); err != nil {
					problem = clip(oneLine(err.Error()), 300)
					slog.WarnContext(ctx, "ChatOps: a private message could not be sent", "connection", c.ID, "error", err)
					break
				}
			}
			_, _ = m.DB.Exec(ctx, `UPDATE chatops_links SET direct=$2,told_problem=$3 WHERE tenant_id=1 AND id::text=$1`, p.id, direct, problem)
		}, ctx)
	}
	return nil
}

// news is what a person has not been told. What cannot be read is left for
// the next look.
func (s *session) news(ctx context.Context, notify []string, told *toldState) []Message {
	var out []Message
	for _, n := range notify {
		switch n {
		case "approvals":
			if s.m.serves("approvals") {
				out = append(out, s.newApprovals(ctx, told)...)
			}
		case "oncall":
			if s.m.serves("incidents") {
				out = append(out, s.newShifts(ctx, told)...)
			}
		case "runs":
			out = append(out, s.newFailures(ctx, told)...)
		case "work":
			if s.m.serves("work") {
				out = append(out, s.newWork(ctx, told)...)
			}
		}
	}
	return out
}

func (s *session) newApprovals(ctx context.Context, told *toldState) []Message {
	var list []approval
	if s.api(ctx, "GET", "/api/approvals", nil, &list) != nil {
		return nil
	}
	ids, fresh := []string{}, []approval{}
	for _, a := range list {
		if a.StartedBy == s.u.Username {
			continue
		}
		ids = append(ids, a.ID)
		if told.Approvals != nil && !slices.Contains(*told.Approvals, a.ID) {
			fresh = append(fresh, a)
		}
	}
	told.Approvals = &ids
	if len(fresh) == 0 {
		return nil
	}
	msg := Message{Title: "Approval Waiting", Links: s.appLink(ctx, "Open Approvals", "Approvals")}
	if len(fresh) > 1 {
		msg.Title = fmt.Sprintf("%d Approvals Waiting", len(fresh))
	}
	for i, a := range fresh {
		if i == 5 {
			msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", len(fresh)-i))
			break
		}
		line := clip(oneLine(a.Title), 200)
		if a.StartedBy != "" {
			line += ", asked by " + a.StartedBy
		}
		msg.Lines = append(msg.Lines, line)
	}
	return []Message{msg}
}

func (s *session) newShifts(ctx context.Context, told *toldState) []Message {
	var mine struct {
		Shifts []struct {
			ID     string    `json:"layer"`
			Name   string    `json:"name"`
			Starts time.Time `json:"starts"`
			Ends   time.Time `json:"ends"`
		} `json:"shifts"`
	}
	if s.api(ctx, "GET", "/api/me/oncall", nil, &mine) != nil {
		return nil
	}
	now, on, until := s.m.now(), map[string]string{}, map[string]time.Time{}
	for _, x := range mine.Shifts {
		if !x.Starts.After(now) && x.Ends.After(now) {
			on[x.ID], until[x.ID] = x.Name, x.Ends
		}
	}
	was := told.OnCall
	told.OnCall = &on
	if was == nil {
		return nil
	}
	var out []Message
	for _, id := range sortedKeys(on) {
		if _, before := (*was)[id]; !before {
			out = append(out, Message{Title: "You Are on Call Now", Lines: []string{on[id] + ", until " + until[id].In(s.cfg.zone()).Format("Mon Jan 2, 15:04 MST") + "."}, Links: s.appLink(ctx, "Open Incidents", "Incidents")})
		}
	}
	for _, id := range sortedKeys(*was) {
		if _, still := on[id]; !still {
			out = append(out, Message{Title: "Your On-Call Shift Ended", Lines: []string{(*was)[id] + "."}})
		}
	}
	return out
}

func (s *session) newFailures(ctx context.Context, told *toldState) []Message {
	if s.m.FailedRuns == nil {
		return nil
	}
	if told.Runs == nil {
		now := s.m.now()
		told.Runs = &now
		return nil
	}
	list, err := s.m.FailedRuns(ctx, s.u.Username, *told.Runs)
	if err != nil || len(list) == 0 {
		return nil
	}
	msg := Message{Title: "Your Execution Failed", Links: s.appLink(ctx, "Open Executions", "Executions")}
	if len(list) > 1 {
		msg.Title = fmt.Sprintf("%d of Your Executions Failed", len(list))
	} else {
		msg.Links = s.appLink(ctx, "Open Execution", "Executions?run="+list[0].ID)
	}
	last := *told.Runs
	for i, x := range list {
		if x.Ended.After(last) {
			last = x.Ended
		}
		if i < 5 {
			msg.Lines = append(msg.Lines, clip(oneLine(x.Label), 200))
		}
	}
	if len(list) > 5 {
		msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", len(list)-5))
	}
	told.Runs = &last
	return []Message{msg}
}

func (s *session) newWork(ctx context.Context, told *toldState) []Message {
	var inbox struct {
		Items []struct {
			ID      int64  `json:"id"`
			Title   string `json:"title"`
			Message string `json:"message"`
			Link    string `json:"link"`
			Context string `json:"context"`
		} `json:"items"`
	}
	if s.api(ctx, "GET", "/api/notifications?limit=50", nil, &inbox) != nil {
		return nil
	}
	last := int64(0)
	if told.Work != nil {
		last = *told.Work
	}
	was := last
	var out []Message
	for _, x := range slices.Backward(inbox.Items) {
		if x.Context != "Work" || x.ID <= was {
			continue
		}
		last = max(last, x.ID)
		if told.Work == nil || len(out) == 5 {
			continue
		}
		msg := Message{Title: clip(oneLine(x.Title), 200), Links: s.appLink(ctx, "Open", "Work")}
		if len(x.Link) > 1 && x.Link[0] == '#' {
			msg.Links = s.appLink(ctx, "Open", x.Link[1:])
		}
		if x.Message != "" {
			msg.Lines = []string{clip(oneLine(x.Message), 500)}
		}
		out = append(out, msg)
	}
	told.Work = &last
	return out
}
