package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func (in Input) field() string {
	if in.Field != "" {
		return in.Field
	}
	return in.Name
}

// live says whether the input names something Core knows.
func (in Input) live() bool {
	return slices.Contains([]string{"server", "website", "container", "stack"}, in.Type)
}

// shown says whether the input's value may be repeated in chat and in the
// activity: free text and numbers may be secrets.
func (in Input) shown() bool { return in.live() || in.Type == "choice" || in.Type == "boolean" }

// read turns typed text into the input's value.
func (in Input) read(s string) (any, error) {
	switch in.Type {
	case "number":
		n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, refuse(400, in.Name+" is a number.")
		}
		return n, nil
	case "boolean":
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "yes", "y", "true", "on", "1":
			return true, nil
		case "no", "n", "false", "off", "0":
			return false, nil
		}
		return nil, refuse(400, in.Name+" is yes or no.")
	case "choice":
		for _, c := range in.Choices {
			if strings.EqualFold(c, strings.TrimSpace(s)) {
				return c, nil
			}
		}
		return nil, refuse(400, in.Name+" is one of "+strings.Join(in.Choices, ", ")+".")
	}
	return s, nil
}

// typed sorts the words after a command into its inputs: name=value by
// name, the rest in order, and the last input takes what is left.
func (x OwnCommand) typed(words []string) (map[string]string, error) {
	out := map[string]string{}
	var loose []string
	for _, w := range words {
		if k, v, ok := strings.Cut(w, "="); ok && slices.ContainsFunc(x.Inputs, func(in Input) bool { return in.Name == strings.ToLower(k) }) {
			out[strings.ToLower(k)] = v
			continue
		}
		loose = append(loose, w)
	}
	var open []string
	for _, in := range x.Inputs {
		if _, named := out[in.Name]; !named {
			open = append(open, in.Name)
		}
	}
	if len(loose) > 0 && len(open) == 0 {
		return nil, refuse(400, "That is more than /"+x.Name+" asks for. "+x.usage())
	}
	for i, name := range open {
		if len(loose) == 0 {
			break
		}
		if i == len(open)-1 {
			out[name] = strings.Join(loose, " ")
			break
		}
		out[name], loose = loose[0], loose[1:]
	}
	return out, nil
}

func (x OwnCommand) usage() string {
	b := "Use /" + x.Name
	for _, in := range x.Inputs {
		if in.Required && in.Default == "" {
			b += " <" + in.Name + ">"
		} else {
			b += " [" + in.Name + "]"
		}
	}
	return b + "."
}

// named is what a live input can be: its name in chat and its ID.
type named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// options are the things of a live type the person may see. Containers are
// named server/container.
func (s *session) options(ctx context.Context, kind string) ([]named, error) {
	var out []named
	switch kind {
	case "server":
		list, err := s.servers(ctx)
		for _, x := range list {
			out = append(out, named{x.ID, x.Name})
		}
		return out, err
	case "website":
		return out, s.api(ctx, "GET", "/api/websites/sites", nil, &out)
	case "stack":
		return out, s.api(ctx, "GET", "/api/stacks", nil, &out)
	}
	return nil, refuse(400, "That input has no list.")
}

// pick finds what a live input names, as the person who asks.
func (s *session) pick(ctx context.Context, in Input, want string) (named, error) {
	if in.Type != "container" {
		list, err := s.options(ctx, in.Type)
		if err != nil {
			return named{}, err
		}
		return find(list, func(x named) string { return x.Name }, want, in.Type)
	}
	host, name, ok := strings.Cut(want, "/")
	if !ok {
		return named{}, refuse(400, in.Name+" is a server and container, as server/container.")
	}
	servers, err := s.servers(ctx)
	if err != nil {
		return named{}, err
	}
	x, err := find(servers, func(x server) string { return x.Name }, host, "server")
	if err != nil {
		return named{}, err
	}
	list, err := s.containers(ctx, x)
	if err != nil {
		return named{}, err
	}
	c, err := find(list, func(c container) string { return c.name }, name, "container")
	return named{c.id, x.Name + "/" + c.name}, err
}

// inputs reads a command's inputs: the values to send by field, and what may
// be said of them.
func (s *session) inputs(ctx context.Context, x OwnCommand, typed map[string]string) (map[string]any, []string, error) {
	values, said := map[string]any{}, []string{}
	for _, in := range x.Inputs {
		text, ok := typed[in.Name]
		if strings.TrimSpace(text) == "" {
			ok = false
		}
		if !ok && in.Default != "" {
			text, ok = in.Default, true
		}
		if !ok {
			if in.Required {
				return nil, nil, refuse(400, "/"+x.Name+" needs "+in.Name+". "+x.usage())
			}
			continue
		}
		var v any
		if in.live() {
			it, err := s.pick(ctx, in, text)
			if err != nil {
				return nil, nil, err
			}
			v, text = it.Name, it.Name
			if in.SendID {
				v = it.ID
			}
		} else {
			var err error
			if v, err = in.read(text); err != nil {
				return nil, nil, err
			}
			if in.Type == "boolean" {
				text = map[any]string{true: "yes", false: "no"}[v]
			}
		}
		values[in.field()] = v
		if in.shown() {
			said = append(said, in.Name+" "+text)
		} else {
			said = append(said, in.Name)
		}
	}
	return values, said, nil
}

// narrowed holds the session to a command's rules: whether it is on, the
// channel, the group and the Discord role.
func (s *session) narrowed(ctx context.Context, name string, r Rules, own bool) error {
	if r.Off {
		return refuse(404, name+" is turned off.")
	}
	if (own || len(r.Channels) > 0) && !slices.Contains(r.Channels, s.ch.ID) {
		return refuse(403, "This channel does not allow "+name+".")
	}
	if r.Group != "" && (s.m.InGroup == nil || !s.m.InGroup(ctx, s.u.ID, r.Group)) {
		return refuse(403, "Only members of a certain group use "+name+". Ask an administrator.")
	}
	// Only what comes from Discord itself (it carries a token) says which
	// roles its person has. What is confirmed in the app was checked when it
	// was sent.
	if len(r.Roles) > 0 && s.c.Provider == "discord" && s.e.Token != "" && !slices.ContainsFunc(r.Roles, func(id string) bool { return slices.Contains(s.e.Roles, id) }) {
		return refuse(403, "Only people with a certain Discord role use "+name+" here. Ask an administrator.")
	}
	return nil
}

// target is what a command runs, as the person may see it.
type target struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Access  string `json:"access"`
}

func (s *session) target(ctx context.Context, x OwnCommand) (target, error) {
	if !s.m.serves(x.Kind + "s") {
		return target{}, refuse(404, "What /"+x.Name+" runs is not available here.")
	}
	var list []target
	if err := s.api(ctx, "GET", "/api/"+x.Kind+"s", nil, &list); err != nil {
		return target{}, err
	}
	i := slices.IndexFunc(list, func(t target) bool { return t.ID == x.Target })
	if i < 0 || (x.Kind == "flow" && list[i].Access == "read") {
		return target{}, refuse(403, "What /"+x.Name+" runs was removed, or you may not run it.")
	}
	return list[i], nil
}

// runOwn answers one of the administrators' commands. Whatever it runs waits
// for a confirmation; only a saved reply is answered at once.
func (s *session) runOwn(ctx context.Context, x OwnCommand, typed map[string]string) (Message, error) {
	if s.c.tenant != tenant.Platform && x.tenantCheck() != nil {
		return Message{}, refuse(404, "That command is not available here.")
	}
	if err := s.narrowed(ctx, "/"+x.Name, x.Rules, true); err != nil {
		return Message{}, err
	}
	s.public = s.cfg.visible(x.Rules)
	if x.Kind == "shortcut" {
		return s.shortcut(ctx, x, typed)
	}
	if x.Kind == "reply" {
		if err := s.m.claim(ctx, "own:"+x.ID, "/"+x.Name, x.Wait); err != nil {
			return Message{}, err
		}
		return Message{Title: x.Help, Lines: strings.Split(x.Reply, "\n")}, nil
	}
	t, err := s.target(ctx, x)
	if err != nil {
		return Message{}, err
	}
	values, said, err := s.inputs(ctx, x, typed)
	if err != nil {
		return Message{}, err
	}
	if err := s.m.resting(ctx, "own:"+x.ID, "/"+x.Name, x.Wait); err != nil {
		return Message{}, err
	}
	body := map[string]any{"version": t.Version}
	switch x.Kind {
	case "action":
		body["arguments"], body["source"] = values, "chatops"
	case "flow":
		body["input"] = values
	}
	kind := map[string]string{"action": "Action", "procedure": "Procedure", "flow": "Flow"}[x.Kind]
	summary := "Run the " + kind + " " + t.Name
	if len(said) > 0 {
		summary += " with " + strings.Join(said, ", ")
	}
	confirm := x.Confirm
	if confirm == "" {
		confirm = s.c.ConfirmIn
	}
	return s.wait(ctx, x.Name, summary, confirm, request{Own: x.ID, Runnable: x.Kind + ":" + t.ID, Method: "POST",
		Path: "/api/" + x.Kind + "s/" + url.PathEscape(t.ID) + "/run", Body: body, Done: "Started " + t.Name + ".", Page: "Executions"})
}

// shortcut runs a built-in command with the inputs filled in. It gives
// nothing the built-in one does not: the channel has to allow that too, and
// it is confirmed as it always is.
func (s *session) shortcut(ctx context.Context, x OwnCommand, typed map[string]string) (Message, error) {
	values := map[string]string{}
	for _, in := range x.Inputs {
		text := strings.TrimSpace(typed[in.Name])
		if text == "" {
			text = in.Default
		}
		if text == "" {
			if in.Required {
				return Message{}, refuse(400, "/"+x.Name+" needs "+in.Name+". "+x.usage())
			}
			continue
		}
		switch {
		case in.live():
			it, err := s.pick(ctx, in, text)
			if err != nil {
				return Message{}, err
			}
			text = it.Name
		case in.Type != "text":
			if _, err := in.read(text); err != nil {
				return Message{}, err
			}
		}
		values[in.Name] = text
	}
	// The words are split before the values go in, so a value stays one word
	// whatever it holds. A word whose value was left out goes with it.
	words := []string{}
	for _, w := range split(x.Reply) {
		missing := false
		w = placeholder.ReplaceAllStringFunc(w, func(p string) string {
			v, ok := values[strings.Trim(p, "{}")]
			missing = missing || !ok
			return v
		})
		if !missing {
			words = append(words, w)
		}
	}
	if err := s.m.claim(ctx, "own:"+x.ID, "/"+x.Name, x.Wait); err != nil {
		return Message{}, err
	}
	s.shown = &x.Rules
	return s.run(ctx, parse(Event{Words: words}))
}

var placeholder = regexp.MustCompile(`\{[a-z][a-z0-9_-]{0,31}\}`)

// fromAlert fills a command's inputs from the alert whose button was
// pressed: its server, and an input called alert.
func (s *session) fromAlert(ctx context.Context, x OwnCommand, alert string) (map[string]string, error) {
	id, err := strconv.ParseInt(alert, 10, 64)
	if err != nil {
		return nil, refuse(400, "The button does not name an alert.")
	}
	a, err := s.alert(ctx, id)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, in := range x.Inputs {
		switch {
		case in.Type == "server" && a.Environment != "":
			out[in.Name] = a.Environment
		case in.Name == "alert":
			out[in.Name] = alert
		}
	}
	return out, nil
}

// alert is an open alert the person may see.
func (s *session) alert(ctx context.Context, id int64) (alerts.Alert, error) {
	list, err := s.openAlerts(ctx)
	if err != nil {
		return alerts.Alert{}, err
	}
	i := slices.IndexFunc(list, func(a alerts.Alert) bool { return a.ID == id })
	if i < 0 {
		return alerts.Alert{}, refuse(404, "There is no open alert with that number that you may see.")
	}
	return list[i], nil
}

// runbook starts a Runbook for an alert, from a button of the alert's
// message. Only the published design's buttons work, and only where alert
// actions are allowed.
func (s *session) runbook(ctx context.Context, args []string) (Message, error) {
	if len(args) != 2 || s.c.tenant != tenant.Platform || !s.m.serves("runbooks") {
		return Message{}, refuse(404, "That command is not available here.")
	}
	if !slices.Contains(s.ch.Commands, "alert-actions") {
		return Message{}, refuse(403, "This channel does not allow alert actions.")
	}
	id, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil {
		return Message{}, refuse(400, "The button does not name an alert.")
	}
	a, err := s.alert(ctx, id)
	if err != nil {
		return Message{}, err
	}
	if !s.offersRunbook(ctx, args[0], id) {
		return Message{}, refuse(404, "This button was taken away.")
	}
	body := map[string]any{}
	if a.EnvironmentID != "" {
		body["subjectKind"], body["subjectId"] = "environment", a.EnvironmentID
	}
	if s.m.IncidentOf != nil {
		if incident := s.m.IncidentOf(ctx, a.ID); incident != "" {
			body["incident"] = incident
		}
	}
	path := "/api/runbooks/" + url.PathEscape(args[0]) + "/runs"
	what := fmt.Sprintf("a Runbook for #%d %s", a.ID, clip(oneLine(a.Title), 150))
	r := request{Method: "POST", Path: path, Body: body, Alert: a.ID, Note: "Runbook started", Done: "Started " + what + ".", Book: args[0], Page: "Runbooks"}
	if s.c.appOnly() {
		return s.wait(ctx, "runbook", "Start "+what, "app", r)
	}
	if err := s.api(ctx, "POST", path, body, nil); err != nil {
		return Message{}, err
	}
	s.m.noteAlert(ctx, a.ID, "Runbook started by "+s.u.Username+".")
	return Message{Title: "Runbook Started", Lines: []string{r.Done}, Links: s.appLink(ctx, "Open Runbooks", "Runbooks")}, nil
}

// offersRunbook says whether an alert's message has a button for a Runbook:
// one the design names, or the one linked to what the alert is about.
func (s *session) offersRunbook(ctx context.Context, book string, alert int64) bool {
	d, designed := s.cfg.Messages["alert"]
	linked := !designed
	for _, b := range d.Buttons {
		if b.Kind == "runbook" && b.Target == book {
			return true
		}
		linked = linked || b.Kind == "linked"
	}
	if !linked || s.m.RunbookFor == nil {
		return false
	}
	a, err := s.alert(ctx, alert)
	return err == nil && s.m.RunbookFor(ctx, a) == book
}

// Waiting between uses. The last use is a row of chatops_rate, so every
// Core shares it.

func (m *Module) resting(ctx context.Context, key, name string, wait int) error {
	if wait <= 0 {
		return nil
	}
	var last time.Time
	err := m.DB.QueryRow(ctx, `SELECT window_start FROM chatops_rate WHERE tenant_id=$1 AND key=$2`, tenantOf(ctx), "use:"+key).Scan(&last)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if left := last.Add(time.Duration(wait) * time.Second).Sub(m.now()); left > 0 {
		return refuse(429, name+" was used a moment ago. Try again in "+soon(left)+".")
	}
	return nil
}

func soon(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(int(d/time.Second)+1) + " seconds"
	}
	n := int((d + time.Minute - 1) / time.Minute)
	if n == 1 {
		return "a minute"
	}
	return strconv.Itoa(n) + " minutes"
}

// claim takes a use, or refuses while the command rests. Of two at the same
// moment only one gets it.
func (m *Module) claim(ctx context.Context, key, name string, wait int) error {
	if wait <= 0 {
		return nil
	}
	now := m.now()
	tag, err := m.DB.Exec(ctx, `INSERT INTO chatops_rate(tenant_id,id,key,window_start,count) VALUES($1,$2,$3,$4,1)
 ON CONFLICT(tenant_id,key) DO UPDATE SET window_start=$4 WHERE chatops_rate.window_start<=$5`, tenantOf(ctx), platform.ID(), "use:"+key, now, now.Add(-time.Duration(wait)*time.Second))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if err := m.resting(ctx, key, name, wait); err != nil {
			return err
		}
		return refuse(429, name+" was used a moment ago.")
	}
	return nil
}

// ruleOf is the rule a waiting command is under now, with the key its uses
// are counted by.
func (s *session) ruleOf(r request) (Rules, string, string, bool) {
	if r.Own != "" {
		x, ok := s.cfg.ownID(r.Own)
		return x.Rules, "own:" + x.ID, "/" + x.Name, ok && x.Kind+":"+x.Target == r.Runnable
	}
	return s.cfg.BuiltIn[r.Command], "wmi:" + r.Command, r.Command, true
}

// A second person.

// second answers a request that waits for somebody else than who asked. ok
// is false when the ID is not such a request here.
func (s *session) second(ctx context.Context, id string, confirm bool) (msg Message, ok bool, err error) {
	m := s.m
	if len(id) < 8 || strings.Trim(id, "0123456789abcdef-") != "" {
		return Message{}, false, nil
	}
	var full, sealed, summary, user, link, chatUser string
	if err := m.DB.QueryRow(ctx, `SELECT q.id::text,q.sealed,q.summary,q.user_id::text,q.link_id::text,l.chat_user FROM chatops_requests q JOIN chatops_links l ON l.id=q.link_id
 WHERE q.tenant_id=$1 AND q.id::text LIKE $2||'%' AND q.connection_id::text=$3 AND q.channel=$4 AND q.confirm_in='second' AND q.state='waiting' AND q.expires_at>$5 LIMIT 1`,
		tenantOf(ctx), id, s.c.ID, s.e.ChannelID, m.now()).Scan(&full, &sealed, &summary, &user, &link, &chatUser); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Message{}, false, nil
		}
		return Message{}, true, err
	}
	if user == s.u.ID && confirm {
		return Message{}, true, refuse(403, "Another person has to confirm this.")
	}
	plain, err := m.keys().Open(ctx, tenantOf(ctx), requestPurpose, full, sealed)
	if err != nil {
		return Message{}, true, err
	}
	var r request
	if err := json.Unmarshal([]byte(plain), &r); err != nil {
		return Message{}, true, err
	}
	if user != s.u.ID {
		// Whoever confirms could have asked, and does more than look.
		if s.u.Role == "viewer" {
			return Message{}, true, refuse(403, "You do not have permission for this operation")
		}
		if err := s.may(ctx, r); err != nil {
			return Message{}, true, err
		}
	}
	state := map[bool]string{true: "done", false: "cancelled"}[confirm]
	tag, err := m.DB.Exec(ctx, `UPDATE chatops_requests SET state=$3,answered_at=$4 WHERE tenant_id=$1 AND id::text=$2 AND state='waiting'`, tenantOf(ctx), full, state, m.now())
	if err != nil {
		return Message{}, true, err
	}
	if tag.RowsAffected() == 0 {
		return Message{}, true, refuse(404, "Somebody answered this already.")
	}
	// The message the channel sees says how it ended, without its buttons.
	tell := func(f *followed, title string, lines ...string) {
		text := s.c.clean(Message{Title: title, Lines: lines})
		var err error
		at := s.e.MessageID
		if at != "" && s.e.Value != "" {
			err = providers[s.c.Provider].Edit(ctx, m, s.c, s.e.ChannelID, at, text)
		} else {
			at, err = m.post(ctx, s.c, s.e.ChannelID, "", text)
		}
		if err == nil && at != "" {
			m.follow(ctx, s.c, Event{ChannelID: s.e.ChannelID}, s.u, at, f)
		}
		if err != nil {
			slog.WarnContext(ctx, "ChatOps: the end of a request could not be told", "connection", s.c.ID, "error", err)
		}
	}
	if !confirm {
		tell(nil, "Cancelled", summary+".", "Cancelled by "+s.u.Username+".")
		return Message{Title: "Cancelled", Lines: []string{summary + "."}}, true, nil
	}
	fail := func(err error) (Message, bool, error) {
		m.failed(ctx, full, user)
		var x refusal
		why := "WeManageIt could not do that."
		if errors.As(err, &x) {
			why = x.message
		}
		tell(nil, "Not Done", summary+".", why)
		return Message{}, true, err
	}
	u, active := m.ActiveUser(tenant.AsPlatform(ctx), user)
	if !active {
		return fail(refuse(403, "The person who asked may not act any more."))
	}
	asker := &session{m: m, c: s.c, cfg: s.cfg, ch: s.ch, e: Event{UserID: chatUser, ChannelID: s.e.ChannelID}, u: u, uid: u.ID, link: link}
	done, err := asker.do(ctx, r)
	if err != nil {
		return fail(err)
	}
	m.record(ctx, s.c, asker.e, u, r.Command+" confirmed by "+s.u.Username, "done", summary)
	tell(done.follow, "Done", append(slices.Clone(done.Lines), "Asked by "+u.Username+", confirmed by "+s.u.Username+".")...)
	// The channel's message is the one that changes.
	done.follow = nil
	return done, true, nil
}
