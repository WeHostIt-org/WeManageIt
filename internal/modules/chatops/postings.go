package chatops

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// What the bot posts by itself: status boards, which are one message that is
// changed in place, and reports, which are sent on a schedule. Both read
// Core's API as the person who saved them last, so they show what that
// person may see and stop when the person may no longer act.

// Posting is a status board, a report or what makes incident rooms.
type Posting struct {
	ID string `json:"id"`
	PostingSpec
	// Connection and ChannelName say where it goes, and RunsAs whose view it
	// shows; empty when that person is gone.
	Connection  string     `json:"connection"`
	Provider    string     `json:"provider"`
	ChannelName string     `json:"channelName"`
	RunsAs      string     `json:"runsAs"`
	LastAt      *time.Time `json:"lastAt"`
	NextAt      *time.Time `json:"nextAt"`
	// Problem is why the last try did not work, or what was left out.
	Problem string `json:"problem"`
	Version int    `json:"version"`
	owner   string
	message string
	state   postingState
	due     time.Time
}

// PostingSpec is what a person sets.
type PostingSpec struct {
	// Kind is board, report or room.
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Channel is the ID of a connection's listed channel.
	Channel string `json:"channel"`
	Enabled bool   `json:"enabled"`
	// Every is how often a board looks, in minutes: 1, 5 or 15. Pin pins it.
	Every int  `json:"every"`
	Pin   bool `json:"pin"`
	// When a report is sent: daily, weekdays, weekly (on Day, 0 is Sunday)
	// at Time (HH:MM, in the time zone of messages), or shift, when who is on
	// call changes.
	When string `json:"when"`
	Day  int    `json:"day"`
	Time string `json:"time"`
	// Parts are what it shows (BoardParts, ReportParts).
	Parts []string `json:"parts"`
	// For incident rooms: Own gives each incident a channel of its own in
	// place of a thread, Severity is the least serious that gets one (1 to
	// 4), Summary is posted when it is resolved, and Close closes the room
	// then.
	Own      bool `json:"own"`
	Severity int  `json:"severity"`
	Summary  bool `json:"summary"`
	Close    bool `json:"close"`
	// Chosen limits servers and monitors to the IDs in Servers and Monitors.
	Chosen   bool     `json:"chosen"`
	Servers  []string `json:"servers"`
	Monitors []string `json:"monitors"`
}

// PostingInput is a posting to save. Version is the one that was read.
type PostingInput struct {
	PostingSpec
	Version int `json:"version"`
}

// PostingPreview is what a posting would say now.
type PostingPreview struct {
	Title  string   `json:"title"`
	Lines  []string `json:"lines"`
	Fields []Field  `json:"fields"`
	// Color is red, amber, green or cyan.
	Color string `json:"color"`
}

// postingState is what is remembered between two times.
type postingState struct {
	// Shown is the board's content as it was last sent.
	Shown string `json:"shown,omitempty"`
	// OnCall is who was on call, by schedule.
	OnCall map[string]string `json:"onCall,omitempty"`
	Tries  int               `json:"tries,omitempty"`
	Pinned bool              `json:"pinned,omitempty"`
	// Since is when incident rooms were turned on: older incidents get none.
	Since time.Time `json:"since,omitzero"`
}

// BoardParts and ReportParts are what each kind can show.
var (
	BoardParts  = []string{"servers", "monitors", "alerts", "incidents", "oncall"}
	ReportParts = []string{"servers", "monitors", "alerts", "incidents", "runs", "backups", "certificates", "oncall"}
	RoomParts   = []string{"status", "notes", "alerts", "people"}
)

const (
	maxPostings = 50
	// maxTenantPostings is less, because every tenant has its own.
	maxTenantPostings = 10
	postEvery         = 10 * time.Second
	// boardRest is how long a board that shows the same is left alone;
	// platforms limit how often an old message is changed.
	boardRest = 5 * time.Minute
	// lateReport is how late a report is still worth sending, after Core was
	// down.
	lateReport  = 6 * time.Hour
	reportTries = 3
	certSoon    = 21 * 24 * time.Hour
)

const postingColumns = `p.id::text,p.kind,p.name,p.channel_id::text,p.enabled,p.spec,c.name,c.provider,h.name,COALESCE(u.username,''),COALESCE(p.user_id::text,''),p.message,p.state,p.last_at,p.next_at,p.problem,p.version`
const postingFrom = ` FROM chatops_postings p JOIN chatops_channels h ON h.id=p.channel_id JOIN chatops_connections c ON c.id=h.connection_id LEFT JOIN users u ON u.id=p.user_id WHERE p.tenant_id=$1`

func (m *Module) postings(ctx context.Context, where string, args ...any) ([]Posting, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+postingColumns+postingFrom+where, append([]any{tenantOf(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Posting, error) {
		var p Posting
		var spec, state []byte
		err := r.Scan(&p.ID, &p.Kind, &p.Name, &p.Channel, &p.Enabled, &spec, &p.Connection, &p.Provider, &p.ChannelName, &p.RunsAs, &p.owner, &p.message, &state, &p.LastAt, &p.due, &p.Problem, &p.Version)
		if err == nil {
			own := p.PostingSpec
			err = errors.Join(json.Unmarshal(spec, &p.PostingSpec), json.Unmarshal(state, &p.state))
			// The columns are what counts.
			p.Kind, p.Name, p.Channel, p.Enabled = own.Kind, own.Name, own.Channel, own.Enabled
		}
		if p.Enabled && p.When != "shift" {
			due := p.due
			p.NextAt = &due
		}
		return p, err
	})
	if list == nil {
		list = []Posting{}
	}
	return list, err
}

// check validates what was sent and gives every field a value.
func (x PostingSpec) check() (PostingSpec, error) {
	x.Name = oneLine(x.Name)
	parts := BoardParts
	if x.Kind != "room" {
		x.Own, x.Severity, x.Summary, x.Close = false, 0, false, false
	}
	switch x.Kind {
	case "board":
		x.When, x.Time, x.Day = "", "", 0
		if !slices.Contains([]int{1, 5, 15}, x.Every) {
			return x, refuse(400, "A board looks every 1, 5 or 15 minutes")
		}
	case "report":
		parts = ReportParts
		x.Every, x.Pin = 0, false
		if !slices.Contains([]string{"daily", "weekdays", "weekly", "shift"}, x.When) {
			return x, refuse(400, "A report is sent daily, on weekdays, weekly or when the shift changes")
		}
		if x.When == "shift" {
			x.Time, x.Day = "", 0
			break
		}
		if _, err := time.Parse("15:04", x.Time); err != nil || len(x.Time) != 5 {
			return x, refuse(400, "The time is hours and minutes, such as 08:00")
		}
		if x.Day < 0 || x.Day > 6 {
			return x, refuse(400, "The day is a day of the week")
		}
	case "room":
		parts = RoomParts
		x.Every, x.Pin, x.When, x.Time, x.Day, x.Chosen = 0, false, "", "", 0, false
		if x.Severity < 1 || x.Severity > 4 {
			return x, refuse(400, "The severity is 1 to 4")
		}
	default:
		return x, refuse(400, "The kind is board, report or room")
	}
	if x.Name == "" || len(x.Name) > 80 {
		return x, refuse(400, "Give it a name of at most 80 characters")
	}
	if !uuidPattern.MatchString(x.Channel) {
		return x, refuse(400, "Choose a channel")
	}
	kept := []string{}
	for _, p := range parts {
		if slices.Contains(x.Parts, p) {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return x, refuse(400, "Choose at least one thing to show")
	}
	for _, p := range x.Parts {
		if !slices.Contains(parts, p) {
			return x, refuse(400, "Something chosen to show is not known")
		}
	}
	x.Parts = kept
	if !x.Chosen {
		x.Servers, x.Monitors = nil, nil
	}
	for _, list := range [][]string{x.Servers, x.Monitors} {
		if len(list) > 200 || slices.ContainsFunc(list, func(id string) bool { return !uuidPattern.MatchString(id) }) {
			return x, refuse(400, "Choose at most 200 servers and 200 monitors")
		}
	}
	if x.Servers == nil {
		x.Servers = []string{}
	}
	if x.Monitors == nil {
		x.Monitors = []string{}
	}
	return x, nil
}

// checkIn is check, and inside a tenant only what a tenant can see.
func (x PostingSpec) checkIn(ctx context.Context) (PostingSpec, error) {
	x, err := x.check()
	if err != nil || !inTenant(ctx) {
		return x, err
	}
	if x.Kind == "room" || x.When == "shift" {
		return x, refuse(400, "There are no incidents or on-call shifts here")
	}
	if len(x.Parts) != 1 || x.Parts[0] != "servers" {
		return x, refuse(400, "Boards and reports here show servers")
	}
	x.Monitors = []string{}
	return x, nil
}

// next is when a posting is due after now.
func (x PostingSpec) next(now time.Time, zone *time.Location) time.Time {
	if x.Kind == "board" {
		return now.Add(time.Duration(x.Every) * time.Minute)
	}
	if x.When == "shift" || x.Kind == "room" {
		return now.Add(time.Minute)
	}
	at, _ := time.Parse("15:04", x.Time)
	day := now.In(zone)
	for i := 0; ; i++ {
		t := time.Date(day.Year(), day.Month(), day.Day()+i, at.Hour(), at.Minute(), 0, 0, zone)
		if !t.After(now) || (x.When == "weekly" && int(t.Weekday()) != x.Day) || (x.When == "weekdays" && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday)) {
			continue
		}
		return t
	}
}

// since is where a report that was never sent starts.
func (x PostingSpec) since(now time.Time) time.Time {
	switch x.When {
	case "weekly", "shift":
		return now.Add(-7 * 24 * time.Hour)
	}
	return now.Add(-24 * time.Hour)
}

// postDue sends what is due, in every tenant that is active.
func (m *Module) postDue(ctx context.Context) error {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT DISTINCT p.tenant_id FROM chatops_postings p JOIN tenants t ON t.id=p.tenant_id WHERE p.enabled AND p.next_at<=$1 AND t.status='active' ORDER BY 1`, m.now())
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	var failed error
	for _, t := range list {
		failed = errors.Join(failed, m.postDueIn(tenant.With(tenant.AsPlatform(ctx), tenant.ID(t))))
	}
	return failed
}

// postDueIn sends what is due in one tenant. Each is given its next time
// first, so it is not taken twice.
func (m *Module) postDueIn(ctx context.Context) error {
	list, err := m.postings(ctx, ` AND p.enabled AND c.enabled AND p.next_at<=$2 ORDER BY p.next_at LIMIT 50`, m.now())
	if err != nil || len(list) == 0 {
		return err
	}
	cfg, err := m.config(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		now := m.now()
		tag, err := m.DB.Exec(ctx, `UPDATE chatops_postings SET next_at=$3 WHERE tenant_id=$4 AND id::text=$1 AND next_at=$2`, p.ID, p.due, p.next(now, cfg.zone()), tenantOf(ctx))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 || (p.Kind == "report" && now.Sub(p.due) > lateReport) {
			continue
		}
		m.begin(func(ctx context.Context) { m.sendPosting(ctx, p, false) }, ctx)
	}
	return nil
}

// sendPosting sends or renews one, and keeps how it went. asked is a person
// who wants it now.
func (m *Module) sendPosting(ctx context.Context, p Posting, asked bool) error {
	sent, note, err := m.putPosting(ctx, &p, asked)
	problem := note
	if err != nil {
		problem = err.Error()
		slog.WarnContext(ctx, "ChatOps: a post could not be sent", "post", p.ID, "error", err)
	}
	now := m.now()
	retry := false
	if p.Kind == "report" && !asked {
		if err == nil {
			p.state.Tries = 0
		} else if p.state.Tries++; p.state.Tries < reportTries {
			retry = true
		} else {
			p.state.Tries = 0
		}
	}
	state, _ := json.Marshal(p.state)
	if _, dbErr := m.DB.Exec(ctx, `UPDATE chatops_postings SET message=$3,state=$4,problem=$5,last_at=CASE WHEN $6 THEN $7 ELSE last_at END,
 next_at=CASE WHEN $8 THEN LEAST(next_at,$9) ELSE next_at END WHERE tenant_id=$1 AND id::text=$2 AND version=$10`,
		tenantOf(ctx), p.ID, p.message, state, clip(oneLine(problem), 300), sent, now, retry, now.Add(5*time.Minute), p.Version); dbErr != nil {
		slog.WarnContext(ctx, "ChatOps: the state of a post could not be kept", "post", p.ID, "error", dbErr)
	}
	return err
}

// putPosting does the work: whether something was sent, and what is worth
// saying although it was.
func (m *Module) putPosting(ctx context.Context, p *Posting, asked bool) (sent bool, note string, err error) {
	s, ch, err := m.postingSession(ctx, p.Channel, p.owner)
	if err != nil {
		return false, "", err
	}
	if !s.c.Enabled {
		return false, "", errors.New("the chat connection is turned off")
	}
	now := m.now()
	if p.Kind == "room" {
		sent, err := s.rooms(ctx, *p)
		return sent, "", err
	}
	if p.Kind == "report" {
		var lead []string
		if p.When == "shift" && !asked {
			var changed bool
			if lead, changed, err = s.handover(ctx, p); err != nil || !changed {
				return false, "", err
			}
		}
		since := p.since(now)
		if p.LastAt != nil {
			since = *p.LastAt
		}
		msg, err := s.report(ctx, p.PostingSpec, since)
		if err != nil {
			return false, "", err
		}
		if len(lead) > 0 {
			msg.Lines = append(lead, msg.Lines...)
		}
		if _, err = m.post(ctx, s.c, ch.Channel, "", msg); err != nil {
			return false, "", err
		}
		if p.When == "shift" && !asked {
			// Remembered only once it was told.
			p.state.OnCall, err = s.onCallNames(ctx)
		}
		return true, "", err
	}
	msg, err := s.board(ctx, p.PostingSpec)
	if err != nil {
		return false, "", err
	}
	content, _ := json.Marshal([]any{msg.Title, msg.Lines, msg.Fields, msg.Color})
	shown := digest("board", string(content))
	if !asked && p.message != "" && p.state.Shown == shown && p.LastAt != nil && now.Sub(*p.LastAt) < boardRest {
		return false, p.Problem, nil
	}
	msg.Lines = append(msg.Lines, "Updated "+now.In(s.cfg.zone()).Format("Mon 15:04 MST")+".")
	msg.Buttons = s.boardButtons(p.ID)
	provider := providers[s.c.Provider]
	if p.message != "" {
		err := provider.Edit(ctx, m, s.c, ch.Channel, p.message, s.c.clean(msg))
		if err == nil {
			p.state.Shown = shown
			return true, m.pinBoard(ctx, s.c, ch.Channel, p), nil
		}
		if !isGone(err) {
			return false, "", err
		}
	}
	id, err := m.post(ctx, s.c, ch.Channel, "", msg)
	if err != nil {
		return false, "", err
	}
	p.message, p.state.Shown, p.state.Pinned = id, shown, false
	return true, m.pinBoard(ctx, s.c, ch.Channel, p), nil
}

// pinBoard pins a board once; what stops it is said, and tried again with the
// next change.
func (m *Module) pinBoard(ctx context.Context, c Connection, channel string, p *Posting) string {
	pin := providers[c.Provider].Pin
	if !p.Pin || p.state.Pinned || pin == nil || p.message == "" {
		return ""
	}
	if err := pin(ctx, m, c, channel, p.message); err != nil {
		slog.WarnContext(ctx, "ChatOps: a board could not be pinned", "connection", c.ID, "error", err)
		return "The board is posted, but the bot may not pin messages there."
	}
	p.state.Pinned = true
	return ""
}

// isGone says whether a platform refused a change because the message is not
// there any more, or is too old to change.
func isGone(err error) bool {
	s := strings.ToLower(err.Error())
	return slices.ContainsFunc([]string{"answered 404", "message_not_found", "edit_window_closed", "cant_update_message", "message to edit not found", "message can't be edited"}, func(x string) bool { return strings.Contains(s, x) })
}

// postingSession reads for a posting as the person it runs as.
func (m *Module) postingSession(ctx context.Context, channel, owner string) (*session, Channel, error) {
	var connection string
	if err := m.DB.QueryRow(ctx, `SELECT connection_id::text FROM chatops_channels WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), channel).Scan(&connection); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = refuse(404, "The channel is not on a connection's list any more")
		}
		return nil, Channel{}, err
	}
	c, err := m.connection(ctx, connection)
	if err != nil {
		return nil, Channel{}, err
	}
	i := slices.IndexFunc(c.Channels, func(x Channel) bool { return x.ID == channel })
	if i < 0 {
		return nil, Channel{}, refuse(404, "The channel is not on a connection's list any more")
	}
	s := &session{m: m, c: c, ch: c.Channels[i], uid: owner, e: Event{ChannelID: c.Channels[i].Channel, UserID: "posts"}}
	var ok bool
	if s.u, ok = m.ActiveUser(tenant.AsPlatform(ctx), owner); !ok {
		return nil, Channel{}, refuse(409, "The person it runs as can no longer act. Open it and save it to run it as you.")
	}
	if s.cfg, err = m.config(ctx); err != nil {
		return nil, Channel{}, err
	}
	return s, s.ch, nil
}

func (s *session) boardButtons(id string) []Button {
	var out []Button
	if x, _ := specOf("alerts"); s.offered(x) && slices.Contains(s.ch.Commands, x.group) && !s.hidden("alerts") {
		out = append(out, Button{Label: "Show Alerts", Value: "do:alerts:", Command: "alerts"})
	}
	return append(out, Button{Label: "Refresh", Value: "board:" + id})
}

// refresh renews a board for someone who pressed its button.
func (s *session) refresh(ctx context.Context, args []string) (Message, error) {
	if len(args) != 1 || !uuidPattern.MatchString(args[0]) {
		return Message{}, refuse(404, "This board was taken away.")
	}
	if err := s.m.claim(ctx, "board:"+args[0], "refresh", 10); err != nil {
		return Message{}, err
	}
	list, err := s.m.postings(ctx, ` AND p.id::text=$2 AND h.id::text=$3 AND p.enabled AND p.kind='board'`, args[0], s.ch.ID)
	if err != nil {
		return Message{}, err
	}
	if len(list) == 0 {
		return Message{}, refuse(404, "This board was taken away.")
	}
	if err := s.m.sendPosting(ctx, list[0], true); err != nil {
		return Message{}, refuse(502, "The board could not be updated. ChatOps in WeManageIt says why.")
	}
	return Message{Title: "Board Updated"}, nil
}

// facts are what is so now, read once for a board or a report.
type facts struct {
	spec PostingSpec
	msg  Message
	// worst is 0 for fine, 1 for something to look at and 2 for something
	// broken.
	worst int
	said  []string
	read  int
	err   error
}

func (f *facts) add(name, value string) { f.msg.Fields = append(f.msg.Fields, Field{name, value}) }

// got says whether a part could be read; one that could not is shown so.
func (f *facts) got(name string, err error) bool {
	if err != nil {
		f.err = err
		f.add(name, "Not available")
		return false
	}
	f.read++
	return true
}

func (f *facts) trouble(level int, line string) {
	f.worst = max(f.worst, level)
	f.said = append(f.said, line)
}

func (f *facts) finish() (Message, error) {
	if f.read == 0 && f.err != nil {
		return Message{}, f.err
	}
	f.msg.Color = colors[f.color()]
	return f.msg, nil
}

func (f *facts) color() string { return []string{"green", "amber", "red"}[f.worst] }

func number(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// chosenOnes keeps what a posting is limited to.
func chosenOnes[T any](chosen bool, ids []string, list []T, id func(T) string) []T {
	if !chosen {
		return list
	}
	out := []T{}
	for _, x := range list {
		if slices.Contains(ids, id(x)) {
			out = append(out, x)
		}
	}
	return out
}

// machines and services read a posting's servers and monitors, and say what
// is wrong.
func (s *session) machines(ctx context.Context, f *facts) (up, down []string) {
	list, err := s.servers(ctx)
	if !f.got("Servers", err) {
		return nil, nil
	}
	list = chosenOnes(f.spec.Chosen, f.spec.Servers, list, func(x server) string { return x.ID })
	for _, x := range list {
		if x.up(s.m.now()) == "offline" {
			down = append(down, x.Name)
		} else {
			up = append(up, x.Name)
		}
	}
	if len(list) == 0 {
		f.add("Servers", "None")
		return nil, nil
	}
	f.add("Servers", fmt.Sprintf("%d of %d online", len(up), len(list)))
	if len(down) > 0 {
		f.trouble(2, number(len(down), "server is offline", "servers are offline"))
	}
	return up, down
}

func (s *session) services(ctx context.Context, f *facts) (up, down []string, list []monitor) {
	if !s.m.serves("uptime") {
		return nil, nil, nil
	}
	if !f.got("Monitors", s.api(ctx, "GET", "/api/uptime/monitors", nil, &list)) {
		return nil, nil, nil
	}
	list = chosenOnes(f.spec.Chosen, f.spec.Monitors, list, func(x monitor) string { return x.ID })
	if len(list) == 0 {
		f.add("Monitors", "None")
		return nil, nil, nil
	}
	other := 0
	for _, x := range list {
		switch x.State.Status {
		case "down":
			down = append(down, x.Name)
		case "up":
			up = append(up, x.Name)
		default:
			other++
		}
	}
	line := fmt.Sprintf("%d up, %d down", len(up), len(down))
	if other > 0 {
		line += fmt.Sprintf(", %d paused or waiting", other)
	}
	f.add("Monitors", line)
	if len(down) > 0 {
		f.trouble(2, number(len(down), "monitor is down", "monitors are down"))
	}
	return up, down, list
}

func (s *session) troubles(ctx context.Context, f *facts) []alerts.Alert {
	if !s.m.serves("alerts") {
		return nil
	}
	list, err := s.openAlerts(ctx)
	if !f.got("Open Alerts", err) {
		return nil
	}
	n := map[string]int{}
	for _, a := range list {
		n[a.Level]++
	}
	parts := []string{}
	for _, l := range [][3]string{{"critical", "critical", "critical"}, {"warning", "warning", "warnings"}, {"info", "notice", "notices"}} {
		if n[l[0]] > 0 {
			parts = append(parts, number(n[l[0]], l[1], l[2]))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "None")
	}
	f.add("Open Alerts", strings.Join(parts, ", "))
	if n["critical"] > 0 {
		f.trouble(2, number(n["critical"], "critical alert is open", "critical alerts are open"))
	} else if n["warning"] > 0 {
		f.trouble(1, number(n["warning"], "warning is open", "warnings are open"))
	}
	return list
}

func (s *session) openOnes(ctx context.Context, f *facts) []incident {
	if !s.m.serves("incidents") {
		return nil
	}
	list, err := s.incidents(ctx)
	if !f.got("Open Incidents", err) {
		return nil
	}
	value := "None"
	if len(list) > 0 {
		value = fmt.Sprint(len(list))
		f.trouble(2, number(len(list), "incident is open", "incidents are open"))
	}
	f.add("Open Incidents", value)
	return list
}

// onCallNames are who is on call, by schedule; "" is nobody.
func (s *session) onCallNames(ctx context.Context) (map[string]string, error) {
	var list []struct {
		Name   string `json:"name"`
		OnCall *struct {
			Name string `json:"name"`
		} `json:"onCall"`
	}
	if err := s.api(ctx, "GET", "/api/oncall/schedules", nil, &list); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, x := range list {
		out[x.Name] = ""
		if x.OnCall != nil {
			out[x.Name] = x.OnCall.Name
		}
	}
	return out, nil
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

func (s *session) duty(ctx context.Context, f *facts) {
	if !s.m.serves("incidents") {
		return
	}
	now, err := s.onCallNames(ctx)
	if !f.got("On Call", err) {
		return
	}
	names, empty := []string{}, []string{}
	for _, k := range sortedKeys(now) {
		switch {
		case now[k] == "":
			empty = append(empty, k)
		case len(now) == 1:
			names = append(names, now[k])
		default:
			names = append(names, now[k]+" ("+k+")")
		}
	}
	value := few(names, 6)
	if value == "" {
		value = "Nobody"
	}
	f.add("On Call", value)
	if len(empty) > 0 {
		f.trouble(1, "nobody is on call for "+few(empty, 3))
	}
}

func (s *session) board(ctx context.Context, x PostingSpec) (Message, error) {
	f, err := s.boardFacts(ctx, x)
	if err != nil {
		return Message{}, err
	}
	return f.finish()
}

func (s *session) boardFacts(ctx context.Context, x PostingSpec) (*facts, error) {
	f := &facts{spec: x, msg: Message{Title: x.Name}}
	var up, down, wrong []string
	for _, part := range x.Parts {
		switch part {
		case "servers":
			a, b := s.machines(ctx, f)
			up, down = append(up, a...), append(down, b...)
		case "monitors":
			a, b, _ := s.services(ctx, f)
			up, down = append(up, a...), append(down, b...)
		case "alerts":
			list := s.troubles(ctx, f)
			slices.SortStableFunc(list, func(a, b alerts.Alert) int { return alertRank[a.Level] - alertRank[b.Level] })
			for i, a := range list {
				if i == 5 {
					break
				}
				if a.Level != "info" {
					wrong = append(wrong, "⚠️ "+clip(oneLine(a.Title), 120))
				}
			}
		case "incidents":
			for i, x := range s.openOnes(ctx, f) {
				if i == 5 {
					break
				}
				wrong = append(wrong, fmt.Sprintf("🔔 INC-%d %s", x.Number, clip(oneLine(x.Title), 120)))
			}
		case "oncall":
			s.duty(ctx, f)
		}
	}
	first := "Everything is working."
	if len(f.said) > 0 {
		first = sentence(f.said)
	}
	f.msg.Lines = []string{first}
	if len(down) > 0 {
		f.msg.Lines = append(f.msg.Lines, "❌ "+few(down, 20))
	}
	f.msg.Lines = append(f.msg.Lines, wrong...)
	if len(up) > 0 {
		f.msg.Lines = append(f.msg.Lines, "✅ "+few(up, 30))
	}
	return f, nil
}

var alertRank = map[string]int{"critical": 0, "warning": 1, "info": 2}

// sentence joins what is wrong into one.
func sentence(list []string) string {
	s := strings.Join(list, ", ")
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

func (s *session) report(ctx context.Context, x PostingSpec, since time.Time) (Message, error) {
	f, err := s.reportFacts(ctx, x, since)
	if err != nil {
		return Message{}, err
	}
	return f.finish()
}

func (s *session) reportFacts(ctx context.Context, x PostingSpec, since time.Time) (*facts, error) {
	now := s.m.now()
	f := &facts{spec: x, msg: Message{Title: x.Name, Links: s.appLink(ctx, "Open WeManageIt", "Overview")}}
	look := []string{}
	var watched []monitor
	loaded := false
	for _, part := range x.Parts {
		switch part {
		case "servers":
			if _, down := s.machines(ctx, f); len(down) > 0 {
				look = append(look, "Offline: "+few(down, 10))
			}
		case "monitors":
			var down []string
			if _, down, watched = s.services(ctx, f); len(down) > 0 {
				look = append(look, "Down: "+few(down, 10))
			}
			loaded = true
		case "alerts":
			look = append(look, s.alertsSince(ctx, f, since)...)
		case "incidents":
			for i, x := range s.openOnes(ctx, f) {
				if i == 5 {
					break
				}
				look = append(look, fmt.Sprintf("INC-%d %s: %s", x.Number, x.State, clip(oneLine(x.Title), 120)))
			}
		case "runs":
			look = append(look, s.failedSince(ctx, f, since)...)
		case "backups":
			look = append(look, s.backupsNow(ctx, f)...)
		case "certificates":
			if !s.m.serves("uptime") {
				continue
			}
			if !loaded {
				var err error
				if err = s.api(ctx, "GET", "/api/uptime/monitors", nil, &watched); err == nil {
					watched = chosenOnes(x.Chosen, x.Monitors, watched, func(x monitor) string { return x.ID })
				} else {
					f.got("Certificates", err)
					continue
				}
			}
			f.read++
			look = append(look, certificatesSoon(f, watched, now)...)
		case "oncall":
			s.duty(ctx, f)
		}
	}
	zone := s.cfg.zone()
	f.msg.Lines = []string{now.In(zone).Format("Monday, January 2") + ". Since " + since.In(zone).Format("Mon Jan 2, 15:04 MST") + "."}
	if len(look) > 0 {
		f.msg.Lines = append(append(f.msg.Lines, "To look at:"), look...)
	} else if f.err == nil {
		f.msg.Lines = append(f.msg.Lines, "Nothing needs you.")
	}
	return f, nil
}

func (s *session) alertsSince(ctx context.Context, f *facts, since time.Time) []string {
	if !s.m.serves("alerts") {
		return nil
	}
	var list []alerts.Alert
	if !f.got("Alerts", s.api(ctx, "GET", "/api/alerts?limit=1000", nil, &list)) {
		return nil
	}
	opened, resolved, open := 0, 0, []alerts.Alert{}
	for _, a := range list {
		if a.StartedAt.After(since) {
			opened++
		}
		if a.ResolvedAt == nil {
			open = append(open, a)
		} else if a.ResolvedAt.After(since) {
			resolved++
		}
	}
	f.add("Alerts", fmt.Sprintf("%d opened, %d resolved, %d open now", opened, resolved, len(open)))
	slices.SortStableFunc(open, func(a, b alerts.Alert) int { return alertRank[a.Level] - alertRank[b.Level] })
	out := []string{}
	for _, a := range open {
		if a.Level == "info" || len(out) == 5 {
			break
		}
		f.worst = max(f.worst, map[string]int{"critical": 2, "warning": 1}[a.Level])
		out = append(out, fmt.Sprintf("Alert #%d, %s: %s", a.ID, a.Level, clip(oneLine(a.Title), 120)))
	}
	return out
}

func (s *session) failedSince(ctx context.Context, f *facts, since time.Time) []string {
	var page struct {
		Items []struct {
			Label    string `json:"label"`
			ParentID string `json:"parentId"`
		} `json:"items"`
		Next int64 `json:"nextCursor"`
	}
	if !f.got("Failed Executions", s.api(ctx, "GET", "/api/jobs?state=failed&resolved=false&from="+since.UTC().Format(time.RFC3339), nil, &page)) {
		return nil
	}
	names := []string{}
	for _, j := range page.Items {
		if j.ParentID == "" {
			names = append(names, clip(oneLine(j.Label), 80))
		}
	}
	value := "None"
	if len(names) > 0 {
		value = fmt.Sprint(len(names))
		if page.Next > 0 {
			value += " or more"
		}
	}
	f.add("Failed Executions", value)
	if len(names) == 0 {
		return nil
	}
	f.worst = max(f.worst, 1)
	slices.Sort(names)
	return []string{"Failed: " + few(slices.Compact(names), 8)}
}

func (s *session) backupsNow(ctx context.Context, f *facts) []string {
	if !s.m.serves("backuppolicies") {
		return nil
	}
	var d struct {
		Enabled   int `json:"enabledPolicies"`
		Attention []struct {
			Name   string `json:"policyName"`
			Server string `json:"server"`
			Reason string `json:"reason"`
		} `json:"attention"`
	}
	if !f.got("Backups", s.api(ctx, "GET", "/api/backup-dashboard", nil, &d)) {
		return nil
	}
	if len(d.Attention) == 0 {
		f.add("Backups", number(d.Enabled, "policy", "policies")+", all fine")
		return nil
	}
	f.add("Backups", number(len(d.Attention), "needs attention", "need attention"))
	f.worst = max(f.worst, 1)
	out := []string{}
	for i, a := range d.Attention {
		if i == 5 {
			break
		}
		out = append(out, "Backup "+clip(oneLine(a.Name+" on "+a.Server+": "+a.Reason), 160))
	}
	return out
}

func certificatesSoon(f *facts, list []monitor, now time.Time) []string {
	out := []string{}
	for _, x := range list {
		if c := x.State.Cert; c != nil && !c.NotAfter.IsZero() && c.NotAfter.Sub(now) < certSoon {
			days := int(c.NotAfter.Sub(now).Hours() / 24)
			line := "The certificate of " + x.Name + " expires in " + number(days, "day", "days")
			if !c.NotAfter.After(now) {
				line = "The certificate of " + x.Name + " has expired"
				f.worst = 2
			}
			f.worst = max(f.worst, 1)
			out = append(out, line)
		}
	}
	value := "None expire soon"
	if len(out) > 0 {
		value = number(len(out), "expires soon", "expire soon")
	}
	f.add("Certificates", value)
	return out[:min(len(out), 8)]
}

// handover says who takes over, and whether anyone does. The first look only
// remembers.
func (s *session) handover(ctx context.Context, p *Posting) ([]string, bool, error) {
	now, err := s.onCallNames(ctx)
	if err != nil {
		return nil, false, err
	}
	if p.state.OnCall == nil {
		p.state.OnCall = now
		return nil, false, nil
	}
	lines := []string{}
	for _, k := range sortedKeys(now) {
		was, known := p.state.OnCall[k]
		if !known || was == now[k] {
			continue
		}
		switch {
		case now[k] == "":
			lines = append(lines, k+": nobody is on call now, after "+was)
		case was == "":
			lines = append(lines, k+": "+now[k]+" is on call now")
		default:
			lines = append(lines, k+": "+now[k]+" takes over from "+was)
		}
	}
	if len(lines) == 0 {
		p.state.OnCall = now
		return nil, false, nil
	}
	return lines, true, nil
}

// preview is what a posting would say now, as the person who asks.
func (m *Module) preview(ctx context.Context, x PostingSpec, u platform.User) (PostingPreview, error) {
	s, _, err := m.postingSession(ctx, x.Channel, u.ID)
	if err != nil {
		return PostingPreview{}, err
	}
	var f *facts
	if x.Kind == "board" {
		f, err = s.boardFacts(ctx, x)
	} else {
		f, err = s.reportFacts(ctx, x, x.since(m.now()))
	}
	if err != nil {
		return PostingPreview{}, err
	}
	msg, err := f.finish()
	if err != nil {
		return PostingPreview{}, err
	}
	msg = s.c.clean(msg)
	if x.Kind == "board" {
		msg.Lines = append(msg.Lines, "Updated "+m.now().In(s.cfg.zone()).Format("Mon 15:04 MST")+".")
	}
	if msg.Fields == nil {
		msg.Fields = []Field{}
	}
	return PostingPreview{Title: msg.Title, Lines: msg.Lines, Fields: msg.Fields, Color: f.color()}, nil
}
