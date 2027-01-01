package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// An incident room is a thread, or a channel of its own, for one incident.
// The channel gets a message that is kept up to date; the room gets what
// happens, and a summary at the end. Core's API is read as the person who
// saved the posting, as for boards.

type roomRow struct {
	id, incident, channel, message, shown string
	number, last                          int64
	at                                    place
	own                                   bool
	closed                                *time.Time
	created                               time.Time
}

// incidentRoom is what a room shows of an incident.
type incidentRoom struct {
	incident
	Summary     string     `json:"summary"`
	MitigatedAt *time.Time `json:"mitigatedAt"`
	ResolvedAt  *time.Time `json:"resolvedAt"`
	ResolvedBy  string     `json:"resolvedBy"`
	MergedInto  string     `json:"mergedInto"`
	Responders  []struct {
		Username string `json:"username"`
	} `json:"responders"`
}

// happening is an event of an incident's timeline.
type happening struct {
	ID      int64          `json:"id"`
	At      time.Time      `json:"at"`
	Kind    string         `json:"kind"`
	Actor   string         `json:"actorName"`
	By      string         `json:"actorKind"`
	Body    string         `json:"body"`
	Data    map[string]any `json:"data"`
	Deleted bool           `json:"deleted"`
}

const (
	// maxRooms is how many rooms are opened at once: a storm of incidents
	// must not fill a server with channels.
	maxRooms = 5
	// roomBegun is how long a room that was begun may take.
	roomBegun = 2 * time.Minute
)

// takesRooms refuses rooms where the platform has none.
func (m *Module) takesRooms(ctx context.Context, x PostingSpec) error {
	if !m.serves("incidents") {
		return refuse(400, "This edition has no incidents")
	}
	if !x.Own {
		return nil
	}
	var name string
	if err := m.DB.QueryRow(ctx, `SELECT c.provider FROM chatops_channels h JOIN chatops_connections c ON c.id=h.connection_id WHERE h.tenant_id=$1 AND h.id::text=$2`, tenantOf(ctx), x.Channel).Scan(&name); err != nil {
		return err
	}
	if p := providers[name]; p.Room == nil {
		return refuse(400, "The bot cannot make channels on "+p.Label+". Use a thread for each incident.")
	}
	return nil
}

// allowedIn is the channel whose rules hold where an event came from: a
// listed one, or for an incident's room the one it was made for.
func (m *Module) allowedIn(ctx context.Context, s *session) (Channel, bool) {
	if ch, ok := s.c.channel(s.e.ChannelID); ok || s.e.ChannelID == "" || s.c.tenant != tenant.Platform {
		return ch, ok
	}
	var id string
	err := m.DB.QueryRow(ctx, `SELECT p.channel_id::text,r.number FROM chatops_rooms r JOIN chatops_postings p ON p.id=r.posting_id JOIN chatops_channels h ON h.id=p.channel_id
 WHERE r.tenant_id=$1 AND r.place=$2 AND r.closed_at IS NULL AND h.connection_id::text=$3 AND p.enabled LIMIT 1`, tenantOf(ctx), s.e.ChannelID, s.c.ID).Scan(&id, &s.room)
	if err != nil {
		return Channel{}, false
	}
	i := slices.IndexFunc(s.c.Channels, func(x Channel) bool { return x.ID == id })
	if i < 0 {
		return Channel{}, false
	}
	return s.c.Channels[i], true
}

// here puts the room's incident before words that name none.
func (s *session) here(args []string) []string {
	if s.room == 0 {
		return args
	}
	number := "INC-" + strconv.FormatInt(s.room, 10)
	if len(args) == 0 {
		return []string{number}
	}
	if args[0] == "" {
		return append([]string{number}, args[1:]...)
	}
	word := strings.ToLower(args[0])
	if _, step := incidentSteps[word]; step || word == "note" {
		return append([]string{number}, args...)
	}
	return args
}

// note writes on an incident's timeline.
func (s *session) note(ctx context.Context, x incident, what, text string) (Message, error) {
	if !slices.Contains(s.ch.Commands, "incidents") {
		return Message{}, refuse(403, "This channel does not allow changing incidents.")
	}
	if text = strings.TrimSpace(text); text == "" {
		return Message{}, refuse(400, "Write the note after the word note.")
	}
	path, body := "/api/incidents/"+url.PathEscape(x.ID)+"/notes", map[string]any{"body": clip(text, 4000)}
	if s.c.appOnly() {
		return s.wait(ctx, "incident", "Add a note to "+what, "app", request{Method: "POST", Path: path, Body: body, Done: "Note added to " + what + "."})
	}
	if err := s.api(ctx, "POST", path, body, nil); err != nil {
		return Message{}, err
	}
	s.m.wakeRooms(ctx)
	return Message{Title: "Note Added", Lines: []string{what}}, nil
}

// wakeRooms has the rooms looked at soon, after an incident changed.
func (m *Module) wakeRooms(ctx context.Context) {
	if _, err := m.DB.Exec(ctx, `UPDATE chatops_postings SET next_at=$1 WHERE tenant_id=1 AND kind='room' AND enabled AND next_at>$1`, m.now()); err != nil {
		slog.WarnContext(ctx, "ChatOps: the incident rooms could not be woken", "error", err)
	}
}

// rooms opens the rooms that are missing and brings the open ones up to
// date.
func (s *session) rooms(ctx context.Context, p Posting) (bool, error) {
	list, err := s.incidents(ctx)
	if err != nil {
		return false, err
	}
	rows, err := s.m.DB.Query(ctx, `SELECT id::text,incident_id,number,channel,message,place,thread,link,own,last_event,shown,closed_at,created_at FROM chatops_rooms WHERE tenant_id=$1 AND posting_id::text=$2`, tenantOf(ctx), p.ID)
	if err != nil {
		return false, err
	}
	known, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roomRow, error) {
		var x roomRow
		return x, r.Scan(&x.id, &x.incident, &x.number, &x.channel, &x.message, &x.at.Channel, &x.at.Thread, &x.at.Link, &x.own, &x.last, &x.shown, &x.closed, &x.created)
	})
	if err != nil {
		return false, err
	}
	var sent bool
	var problems []error
	slices.SortFunc(list, func(a, b incident) int { return a.TriggeredAt.Compare(b.TriggeredAt) })
	opened := 0
	for _, x := range list {
		i := slices.IndexFunc(known, func(r roomRow) bool { return r.incident == x.ID })
		if i >= 0 {
			r := known[i]
			if r.closed == nil && (r.at.Channel != "" || s.m.now().Sub(r.created) < roomBegun) {
				continue
			}
			// It was opened again, or making its room was cut off.
			if _, err := s.m.DB.Exec(ctx, `DELETE FROM chatops_rooms WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), r.id); err != nil {
				return sent, err
			}
			known = slices.Delete(known, i, i+1)
		} else if x.TriggeredAt.Before(p.state.Since) {
			continue
		}
		if x.Severity > p.Severity || opened == maxRooms {
			continue
		}
		opened++
		r, err := s.openRoom(ctx, p, x)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if r != nil {
			sent = true
			known = append(known, *r)
		}
	}
	for _, r := range known {
		if r.closed != nil || r.at.Channel == "" {
			continue
		}
		did, err := s.renewRoom(ctx, p, r)
		sent = sent || did
		if err != nil {
			problems = append(problems, fmt.Errorf("INC-%d: %w", r.number, err))
		}
	}
	return sent, errors.Join(problems...)
}

var notNamed = strings.NewReplacer("'", "", "’", "")

// roomName is a channel's name: inc-42-shop-is-down.
func roomName(x incident) string {
	words := strings.FieldsFunc(strings.ToLower(notNamed.Replace(x.Title)), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
	name := "inc-" + strconv.FormatInt(x.Number, 10)
	for _, w := range words {
		if len(name)+len(w) > 50 {
			break
		}
		name += "-" + w
	}
	return name
}

var severityNames = map[int]string{1: "Critical", 2: "Major", 3: "Minor", 4: "Low"}

func stateName(s string) string {
	return map[string]string{"triggered": "New", "acknowledged": "Acknowledged", "investigating": "Investigating", "mitigated": "Mitigated", "resolved": "Resolved"}[s]
}

// roomMessage is the message a room belongs to.
func (s *session) roomMessage(ctx context.Context, x incidentRoom, link string) Message {
	msg := Message{Title: fmt.Sprintf("INC-%d: %s", x.Number, clip(oneLine(x.Title), 150)), Color: colors[map[bool]string{true: "red", false: "amber"}[x.Severity <= 2]],
		Fields: []Field{{"Severity", severityNames[x.Severity]}, {"State", stateName(x.State)}}}
	if text := clip(oneLine(x.Summary), 400); text != "" {
		msg.Lines = []string{text}
	}
	people := x.people()
	if len(people) > 0 {
		msg.Fields = append(msg.Fields, Field{"People", few(people, 5)})
	}
	if link != "" {
		msg.Links = append(msg.Links, Link{"Open Room", link})
	}
	msg.Links = append(msg.Links, s.appLink(ctx, "Open Incident", fmt.Sprintf("incident/%d", x.Number))...)
	if x.State == "resolved" {
		msg.Color = colors["green"]
		return msg
	}
	if spec, _ := specOf("incident"); s.offered(spec) && slices.Contains(s.ch.Commands, spec.group) && slices.Contains(s.ch.Commands, "incidents") && !s.hidden("incident") {
		add := func(label, step string) {
			msg.Buttons = append(msg.Buttons, Button{Label: label, Value: fmt.Sprintf("do:incident:INC-%d %s", x.Number, step), Command: fmt.Sprintf("incident INC-%d %s", x.Number, step)})
		}
		if x.State == "triggered" {
			add("Acknowledge", "acknowledge")
		}
		if x.State != "mitigated" {
			add("Mitigated", "mitigate")
		}
		add("Resolve", "resolve")
	}
	return msg
}

func (x incidentRoom) people() []string {
	var out []string
	add := func(name string) {
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	add(x.Commander)
	add(x.AcknowledgedBy)
	for _, r := range x.Responders {
		add(r.Username)
	}
	return out
}

func (s *session) roomIncident(ctx context.Context, id string) (x incidentRoom, err error) {
	return x, s.api(ctx, "GET", "/api/incidents/"+url.PathEscape(id), nil, &x)
}

// openRoom makes an incident's room. It is nil when another Core is at it.
func (s *session) openRoom(ctx context.Context, p Posting, i incident) (*roomRow, error) {
	m, provider := s.m, providers[s.c.Provider]
	x, err := s.roomIncident(ctx, i.ID)
	if err != nil {
		return nil, err
	}
	r := roomRow{id: platform.ID(), incident: i.ID, number: i.Number, channel: s.ch.Channel, own: p.Own, created: m.now()}
	tag, err := m.DB.Exec(ctx, `INSERT INTO chatops_rooms(tenant_id,id,posting_id,incident_id,number,channel,own,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
		tenantOf(ctx), r.id, p.ID, r.incident, r.number, r.channel, r.own, r.created)
	if err != nil || tag.RowsAffected() == 0 {
		return nil, err
	}
	forget := func() {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM chatops_rooms WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), r.id)
	}
	if r.own {
		// The channel comes first, so the message can lead to it.
		if r.at, err = provider.Room(ctx, m, s.c, r.channel, roomName(i)); err != nil {
			forget()
			return nil, fmt.Errorf("the bot could not make a channel for INC-%d: %w", i.Number, err)
		}
	}
	msg := s.roomMessage(ctx, x, r.at.Link)
	if r.message, err = m.post(ctx, s.c, r.channel, "", msg); err != nil && !r.own {
		forget()
		return nil, err
	}
	r.shown = shownRoom(msg)
	if r.own {
		// The room has a message of its own to start from.
		if _, err := m.post(ctx, s.c, r.at.Channel, "", s.roomMessage(ctx, x, "")); err != nil {
			slog.WarnContext(ctx, "ChatOps: an incident's channel could not be written to", "connection", s.c.ID, "error", err)
		}
	} else {
		r.at = place{Channel: r.channel, Thread: r.message}
		if provider.Thread != nil {
			// Without the right to make threads, answers to the message do.
			if at, err := provider.Thread(ctx, m, s.c, r.channel, r.message, fmt.Sprintf("INC-%d %s", i.Number, oneLine(i.Title))); err == nil {
				r.at = at
			} else {
				slog.WarnContext(ctx, "ChatOps: a thread for an incident could not be made", "connection", s.c.ID, "error", err)
			}
		}
	}
	_, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE chatops_rooms SET message=$3,place=$4,thread=$5,link=$6,shown=$7 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), r.id, r.message, r.at.Channel, r.at.Thread, r.at.Link, r.shown)
	return &r, err
}

func shownRoom(msg Message) string {
	b, _ := json.Marshal([]any{msg.Title, msg.Lines, msg.Fields, msg.Color})
	return digest("room", string(b))
}

// renewRoom tells a room what happened since the last time.
func (s *session) renewRoom(ctx context.Context, p Posting, r roomRow) (bool, error) {
	m := s.m
	end := func() error {
		_, err := m.DB.Exec(ctx, `UPDATE chatops_rooms SET closed_at=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), r.id, m.now())
		return err
	}
	x, err := s.roomIncident(ctx, r.incident)
	if err != nil {
		var no refusal
		if errors.As(err, &no) && (no.status == 404 || no.status == 403) {
			// Removed, or no longer for the person it runs as.
			return false, end()
		}
		return false, err
	}
	var page struct {
		Items []struct {
			Event *happening `json:"event"`
		} `json:"items"`
	}
	if err := s.api(ctx, "GET", "/api/incidents/"+url.PathEscape(r.incident)+"/timeline?sources=events&limit=100", nil, &page); err != nil {
		return false, err
	}
	all := []happening{}
	for _, i := range slices.Backward(page.Items) {
		if i.Event != nil && !i.Event.Deleted {
			all = append(all, *i.Event)
		}
	}
	last := r.last
	var lines []string
	for _, e := range all {
		if e.ID <= r.last {
			continue
		}
		last = max(last, e.ID)
		if line := e.line(p.Parts); line != "" {
			lines = append(lines, line)
		}
	}
	say := func(msg Message) error {
		_, err := m.post(ctx, s.c, r.at.Channel, r.at.Thread, msg)
		return err
	}
	sent := false
	if last > r.last {
		// Marked first, and taken back when it was not told, so that nothing
		// is told twice.
		tag, err := m.DB.Exec(ctx, `UPDATE chatops_rooms SET last_event=$3 WHERE tenant_id=$1 AND id::text=$2 AND last_event=$4`, tenantOf(ctx), r.id, last, r.last)
		if err != nil || tag.RowsAffected() == 0 {
			return false, err
		}
		if len(lines) > 0 {
			if n := len(lines) - 15; n > 0 {
				lines = append([]string{number(n, "earlier entry is in the app", "earlier entries are in the app") + "."}, lines[n:]...)
			}
			if err := say(Message{Lines: lines}); err != nil {
				_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE chatops_rooms SET last_event=$3 WHERE tenant_id=$1 AND id::text=$2 AND last_event=$4`, tenantOf(ctx), r.id, r.last, last)
				if isGone(err) || strings.Contains(err.Error(), "is_archived") || strings.Contains(err.Error(), "channel_not_found") {
					// Someone took the room away.
					return false, end()
				}
				return false, err
			}
			sent = true
		}
	}
	link := ""
	if r.own {
		link = r.at.Link
	}
	msg := s.roomMessage(ctx, x, link)
	if now := shownRoom(msg); now != r.shown && r.message != "" {
		if err := providers[s.c.Provider].Edit(ctx, m, s.c, r.channel, r.message, s.c.clean(msg)); err != nil && !isGone(err) {
			return sent, err
		}
		if _, err := m.DB.Exec(ctx, `UPDATE chatops_rooms SET shown=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), r.id, now); err != nil {
			return sent, err
		}
		sent = true
	}
	if x.State != "resolved" {
		return sent, nil
	}
	tag, err := m.DB.Exec(ctx, `UPDATE chatops_rooms SET closed_at=$3 WHERE tenant_id=$1 AND id::text=$2 AND closed_at IS NULL`, tenantOf(ctx), r.id, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return sent, err
	}
	if p.Summary {
		if err := say(s.summary(ctx, x, all)); err != nil {
			return sent, err
		}
	}
	if close := providers[s.c.Provider].Close; p.Close && close != nil {
		if err := close(ctx, m, s.c, r.at, r.own); err != nil {
			return true, fmt.Errorf("the room could not be closed: %w", err)
		}
	}
	return true, nil
}

// line says an event in a room, "" for one that is not to be told.
func (e happening) line(parts []string) string {
	str := func(k string) string { v, _ := e.Data[k].(string); return oneLine(v) }
	by := oneLine(e.Actor)
	body := clip(oneLine(e.Body), 800)
	after := func(s string) string {
		if e.By != "system" && by != "" {
			s += " by " + by
		}
		if body != "" {
			return s + ": " + body
		}
		return s + "."
	}
	part, text := "", ""
	switch e.Kind {
	case "state":
		part = "status"
		switch {
		case e.Data["reopened"] == true:
			text = after("Opened again")
		case str("to") == "triggered":
			// The message says that it was opened.
			return ""
		case str("to") == "investigating":
			text = after("Being investigated")
		default:
			text = after(stateName(str("to")))
		}
	case "severity":
		part = "status"
		to, _ := e.Data["to"].(float64)
		text = after("Severity is now " + strings.ToLower(severityNames[int(to)]))
	case "merge":
		part, text = "status", after("Another incident was merged in")
	case "note":
		part, text = "notes", body
		if by != "" {
			text = by + ": " + body
		}
	case "signal":
		part = "alerts"
		if title := clip(str("title"), 200); title != "" {
			text = "Alert added: " + title
		}
	case "assign":
		part = "people"
		if e.Data["removed"] != true {
			text = str("username") + " joined as " + str("role") + "."
		}
	case "page":
		part = "people"
		if text = str("note"); text == "" {
			text = "Paged " + str("username") + "."
		}
	case "escalate":
		part = "people"
		if text = str("note"); text == "" {
			text = "Escalated to the next step."
		}
	}
	if !slices.Contains(parts, part) {
		return ""
	}
	return text
}

// summary is what a room ends with.
func (s *session) summary(ctx context.Context, x incidentRoom, all []happening) Message {
	msg := Message{Title: fmt.Sprintf("Summary of INC-%d", x.Number), Color: colors["green"], Links: s.appLink(ctx, "Open Incident", fmt.Sprintf("incident/%d", x.Number))}
	if x.ResolvedAt != nil {
		msg.Fields = append(msg.Fields, Field{"Lasted", lasted(x.ResolvedAt.Sub(x.TriggeredAt))})
	}
	if x.AcknowledgedAt != nil {
		msg.Fields = append(msg.Fields, Field{"Acknowledged After", lasted(x.AcknowledgedAt.Sub(x.TriggeredAt))})
	}
	people, alerts := x.people(), 0
	for _, e := range all {
		if e.By != "system" && e.Actor != "" && !slices.Contains(people, oneLine(e.Actor)) {
			people = append(people, oneLine(e.Actor))
		}
		if how, _ := e.Data["how"].(string); e.Kind == "signal" && how != "resolved" {
			alerts++
		}
	}
	if len(people) > 0 {
		msg.Fields = append(msg.Fields, Field{"People", few(people, 6)})
	}
	if alerts > 0 {
		msg.Fields = append(msg.Fields, Field{"Alerts", strconv.Itoa(alerts)})
	}
	zone := s.cfg.zone()
	story := []string{x.TriggeredAt.In(zone).Format("15:04") + " Opened"}
	for _, e := range all {
		if line := e.line([]string{"status", "notes"}); line != "" {
			story = append(story, e.At.In(zone).Format("15:04")+" "+clip(line, 200))
		}
	}
	if n := len(story) - 12; n > 0 {
		story = append([]string{story[0], number(n, "more entry is in the app", "more entries are in the app")}, story[n+1:]...)
	}
	msg.Lines = story
	return msg
}

func lasted(d time.Duration) string {
	d = max(d, 0).Round(time.Minute)
	switch {
	case d < time.Minute:
		return "Under a minute"
	case d < time.Hour:
		return number(int(d/time.Minute), "minute", "minutes")
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %d min", d/time.Hour, d%time.Hour/time.Minute)
	}
	return number(int(d/(24*time.Hour)), "day", "days")
}
