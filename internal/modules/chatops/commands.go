package chatops

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/alerts"
)

// parsed is a typed command or a pressed button.
type parsed struct {
	name string
	args []string
	// values are the name=value arguments of run.
	values map[string]string
	// own is the administrators' command it is, and typed its inputs by name.
	own   *OwnCommand
	typed map[string]string
	// target is what run starts, as kind:ID, where a form names it so.
	target string
}

const notACommand = "That is not a command. Send help for the list."

var plainWord = regexp.MustCompile(`^[a-z]{1,12}$`)

// word is the command's name as it is recorded. What was typed instead of a
// command may be anything, a link code for one, so only a short word of
// letters is kept.
func (p parsed) word() string {
	if p.own != nil {
		return "/" + p.own.Name
	}
	if !plainWord.MatchString(p.name) {
		return "unknown command"
	}
	return p.name
}

// label is the command as it is recorded. Argument values may be secrets
// and are left out, and so is everything after a word that is no command:
// a mistyped link command holds its code.
func (p parsed) label() string {
	if p.own != nil {
		out := []string{"/" + p.own.Name}
		for _, in := range p.own.Inputs {
			if _, given := p.typed[in.Name]; given {
				out = append(out, in.Name+"=…")
			}
		}
		return strings.Join(out, " ")
	}
	if p.name == "runbook" || p.name == "board" || p.name == "ask" {
		return p.name
	}
	if _, known := specOf(p.name); !known && p.name != "confirm" && p.name != "cancel" {
		return p.word()
	}
	out := append([]string{p.name}, p.args...)
	keys := make([]string, 0, len(p.values))
	for k := range p.values {
		keys = append(keys, k+"=…")
	}
	sort.Strings(keys)
	return strings.Join(append(out, keys...), " ")
}

// spec describes a command: the group a channel allows it by, and the
// module the edition must serve. tenant commands also work inside a tenant.
type spec struct {
	name, group, module, usage, help string
	tenant                           bool
	// under is the group Discord lists it in: /wmi takes at most 25 entries.
	under string
	// later marks a command that came after own commands did: an own command
	// may have its name, and then goes before it.
	later bool
}

var specs = []spec{
	{name: "status", group: "status", module: "environments", usage: "status [server or monitor]", help: "Servers and monitors, or one of them", tenant: true},
	{name: "updates", group: "status", module: "updates", usage: "updates", help: "Image updates that are available", under: "list", later: true},
	{name: "alerts", group: "alerts", module: "alerts", usage: "alerts", help: "Open alerts you may see"},
	{name: "silences", group: "alerts", module: "observability", usage: "silences", help: "What is silenced now", under: "list", later: true},
	{name: "oncall", group: "oncall", module: "incidents", usage: "oncall", help: "Who is on call now"},
	{name: "incident", group: "oncall", module: "incidents", usage: "incident [number] [acknowledge|investigate|mitigate|resolve|note]", help: "Open incidents, one of them, or move one on", later: true},
	{name: "chart", group: "observe", module: "observability", usage: "chart <server> cpu|memory|disk|load [6h]", help: "A chart of a server's metrics"},
	{name: "ack", group: "alert-actions", module: "alerts", usage: "ack <alert number>", help: "Acknowledge an alert"},
	{name: "silence", group: "alert-actions", module: "observability", usage: "silence <alert number> [1h]", help: "Silence an Observe alert"},
	{name: "resolve", group: "alert-actions", module: "alerts", usage: "resolve <alert number>", help: "Resolve an alert"},
	{name: "page", group: "page", module: "incidents", usage: "page <escalation policy or schedule> <message>", help: "Page on-call: opens an incident"},
	{name: "restart", group: "containers", module: "containers", usage: "restart <server>/<container>", help: "Restart a container, after a confirmation", tenant: true},
	{name: "start", group: "power", module: "containers", usage: "start <server>/<container>", help: "Start a container, after a confirmation", tenant: true, under: "container", later: true},
	{name: "stop", group: "power", module: "containers", usage: "stop <server>/<container>", help: "Stop a container, after a confirmation", tenant: true, under: "container", later: true},
	{name: "logs", group: "logs", module: "containers", usage: "logs <server>/<container> [lines]", help: "The end of a container's log", under: "container", later: true},
	{name: "deploy", group: "deploy", module: "stacks", usage: "deploy <Stack>", help: "Deploy a Stack again, after a confirmation", later: true},
	{name: "backup", group: "backups", module: "backuppolicies", usage: "backup [policy]", help: "Back up now, after a confirmation", later: true},
	{name: "run", group: "run", usage: "run <Action or Procedure> [name=value …]", help: "Run one the channel allows, after a confirmation"},
	{name: "approvals", group: "approvals", module: "approvals", usage: "approvals", help: "Approvals waiting for you"},
	{name: "approve", group: "approvals", module: "approvals", usage: "approve <approval>", help: "Approve one, where its policy allows it from chat"},
	{name: "deny", group: "approvals", module: "approvals", usage: "deny <approval> [reason]", help: "Reject one"},
	{name: "issue", group: "issues", module: "work", usage: "issue <project key> <summary>", help: "Create a Work issue"},
	{name: "ask", group: "ask", module: "ai", usage: "ask <question>", help: "Ask the AI Assistant, which only reads", later: true},
	{name: "killswitch", group: "killswitch", usage: "killswitch [switch or all]", help: "Kill switches, or stop one or everything, after a confirmation", later: true},
}

func specOf(name string) (spec, bool) {
	i := slices.IndexFunc(specs, func(s spec) bool { return s.name == name })
	if i < 0 {
		return spec{}, false
	}
	return specs[i], true
}

// parse reads an event as a command. Quotes keep words together.
func parse(e Event) parsed {
	if e.Value != "" {
		kind, rest, _ := strings.Cut(e.Value, ":")
		switch kind {
		case "yes":
			return parsed{name: "confirm", args: []string{rest}}
		case "no":
			return parsed{name: "cancel", args: []string{rest}}
		case "do":
			name, arg, _ := strings.Cut(rest, ":")
			if name == "incident" {
				return parsed{name: name, args: strings.Fields(arg)}
			}
			return parsed{name: name, args: []string{arg}}
		case "own":
			return parsed{name: "own", args: strings.SplitN(rest, ":", 2)}
		case "board":
			return parsed{name: "board", args: []string{rest}}
		case "book":
			return parsed{name: "runbook", args: strings.SplitN(rest, ":", 2)}
		}
		return parsed{name: "unknown"}
	}
	words := e.Words
	if len(words) == 0 {
		words = split(clip(e.Text, 2000))
	}
	// Someone who pastes the whole command where only its rest belongs
	// means the same.
	if len(words) > 0 && slices.Contains([]string{"/wmi", "!wmi"}, strings.ToLower(words[0])) {
		words = words[1:]
	}
	if len(words) == 0 {
		return parsed{name: "help"}
	}
	p := parsed{name: strings.ToLower(words[0]), args: words[1:]}
	if p.name == "run" {
		p.values = map[string]string{}
		names := []string{}
		for _, w := range p.args {
			if k, v, ok := strings.Cut(w, "="); ok && k != "" {
				p.values[k] = v
				continue
			}
			names = append(names, w)
		}
		p.args = names
	}
	return p
}

func split(s string) []string {
	out, cur, quote, had := []string{}, strings.Builder{}, rune(0), false
	for _, r := range s {
		// Phones type curly quotes.
		if r == '\u201c' || r == '\u201d' {
			r = '"'
		}
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote, had = r, true
		case quote == 0 && (r == ' ' || r == '\t' || r == '\n' || r == '\r'):
			if cur.Len() > 0 || had {
				out = append(out, cur.String())
			}
			cur.Reset()
			had = false
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 || had {
		out = append(out, cur.String())
	}
	return out
}

// offered reports whether the edition and the connection's tenant have a
// command at all.
func (s *session) offered(x spec) bool {
	return (x.module == "" || s.m.serves(x.module)) && (x.tenant || s.c.tenant == 1)
}

func (s *session) help(listed bool) Message {
	msg := Message{Title: "WeManageIt Commands"}
	if listed {
		for _, x := range specs {
			if s.offered(x) && slices.Contains(s.ch.Commands, x.group) && !s.hidden(x.name) {
				msg.Lines = append(msg.Lines, x.usage+": "+x.help)
			}
		}
		for _, x := range s.cfg.Commands {
			if !x.Off && slices.Contains(x.Channels, s.ch.ID) {
				msg.Lines = append(msg.Lines, x.Name+": "+x.Help)
			}
		}
	} else {
		msg.Lines = append(msg.Lines, "An administrator has not listed this channel, so only these work here:")
	}
	msg.Lines = append(msg.Lines, "link <code>: Link this chat account to your WeManageIt account", "unlink: Stop this chat account from acting as you", "whoami: Who you act as, and this channel's ID")
	return msg
}

// hidden says whether a built-in command is off here by its rules.
func (s *session) hidden(name string) bool {
	r := s.cfg.BuiltIn[name]
	return r.Off || (len(r.Channels) > 0 && !slices.Contains(r.Channels, s.ch.ID))
}

func (s *session) run(ctx context.Context, cmd parsed) (Message, error) {
	if cmd.own != nil {
		return s.runOwn(ctx, *cmd.own, cmd.typed)
	}
	switch cmd.name {
	case "confirm", "cancel":
		return s.answerRequest(ctx, cmd)
	case "runbook":
		return s.runbook(ctx, cmd.args)
	case "board":
		return s.refresh(ctx, cmd.args)
	}
	x, ok := specOf(cmd.name)
	if !ok {
		return Message{}, refuse(400, notACommand)
	}
	if err := s.ready(ctx, x); err != nil {
		return Message{}, err
	}
	rule, key := s.cfg.BuiltIn[x.name], "wmi:"+x.name
	s.public = s.cfg.visible(rule)
	if s.shown != nil {
		s.public = s.cfg.visible(*s.shown)
		rule.Answer = s.shown.Answer
	}
	// A log and what the assistant found are for the channel only where their
	// own rule says so.
	if (x.name == "logs" || x.name == "ask") && rule.Answer != "channel" {
		s.public = false
	}
	// A command that waits for a confirmation is counted when it runs.
	uses := s.m.claim
	if s.waits(x.name, cmd) || (s.c.appOnly() && (x.group == "alert-actions" || x.group == "page" || (x.name == "incident" && len(cmd.args) > 1))) {
		uses = s.m.resting
	}
	if err := uses(ctx, key, x.name, rule.Wait); err != nil {
		return Message{}, err
	}
	switch x.name {
	case "status":
		return s.status(ctx, strings.Join(cmd.args, " "))
	case "alerts":
		return s.alerts(ctx)
	case "oncall":
		return s.oncall(ctx)
	case "chart":
		return s.chart(ctx, cmd.args)
	case "ack", "silence", "resolve":
		return s.alertAction(ctx, x.name, cmd.args)
	case "page":
		return s.page(ctx, cmd.args)
	case "restart", "start", "stop":
		return s.power(ctx, x.name, cmd.args)
	case "logs":
		return s.logs(ctx, cmd.args)
	case "deploy":
		return s.deploy(ctx, cmd.args)
	case "backup":
		return s.backup(ctx, cmd.args)
	case "updates":
		return s.updates(ctx)
	case "silences":
		return s.silences(ctx)
	case "incident":
		return s.incident(ctx, cmd.args)
	case "killswitch":
		return s.killSwitch(ctx, cmd.args)
	case "run":
		return s.runItem(ctx, cmd)
	case "approvals":
		return s.approvals(ctx)
	case "approve", "deny":
		return s.answerApproval(ctx, x.name, cmd.args)
	case "ask":
		return s.ask(ctx, cmd.args)
	}
	return s.issue(ctx, cmd.args, cmd.values["description"])
}

// ready says whether a built-in command can be used here by this person.
func (s *session) ready(ctx context.Context, x spec) error {
	if !s.offered(x) {
		return refuse(404, "That command is not available here.")
	}
	if !slices.Contains(s.ch.Commands, x.group) {
		return refuse(403, "This channel does not allow "+x.name+".")
	}
	return s.narrowed(ctx, x.name, s.cfg.BuiltIn[x.name], false)
}

// waits says whether a command will wait for a confirmation. Two of them
// only show a list when nothing is named.
func (s *session) waits(name string, cmd parsed) bool {
	if (name == "backup" || name == "killswitch") && len(cmd.args) == 0 {
		return false
	}
	return slices.Contains(waitingOnes, name)
}

func (s *session) appLink(ctx context.Context, label, page string) []Link {
	base := s.m.base(ctx)
	if base == "" {
		return nil
	}
	return []Link{{label, base + "/#" + strings.ReplaceAll(page, " ", "%20")}}
}

// Reads.

type server struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Online     *bool  `json:"online"`
	Connection *struct {
		LastSeen time.Time `json:"lastSeen"`
		Asleep   bool      `json:"asleep"`
	} `json:"connection"`
}

func (s *session) servers(ctx context.Context) ([]server, error) {
	path := "/api/environments"
	if s.c.tenant != 1 {
		path = "/api/tenant/servers"
	}
	var list []server
	return list, s.api(ctx, "GET", path, nil, &list)
}

// up says how a server is, as far as its agent tells.
func (x server) up(now time.Time) string {
	switch {
	case x.Online != nil && *x.Online:
		return "online"
	case x.Online != nil:
		return "offline"
	case x.Connection == nil:
		return "connected directly"
	case x.Connection.Asleep:
		return "asleep"
	case now.Sub(x.Connection.LastSeen) < 2*time.Minute:
		return "online"
	}
	return "offline"
}

// find picks one item by name: exact first, then the only one that
// contains it.
func find[T any](list []T, name func(T) string, want, what string) (T, error) {
	var none T
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return none, refuse(400, "Name a "+what+".")
	}
	var near []T
	for _, x := range list {
		n := strings.ToLower(name(x))
		if n == want {
			return x, nil
		}
		if strings.Contains(n, want) {
			near = append(near, x)
		}
	}
	if len(near) == 1 {
		return near[0], nil
	}
	if len(near) > 1 {
		return none, refuse(409, "Several match. Use the full name of the "+what+".")
	}
	return none, refuse(404, "No "+what+" you may see has that name.")
}

type monitor struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Cert    *struct {
			NotAfter time.Time `json:"notAfter"`
		} `json:"cert"`
	} `json:"state"`
}

func (s *session) status(ctx context.Context, want string) (Message, error) {
	servers, err := s.servers(ctx)
	if err != nil {
		return Message{}, err
	}
	var monitors []monitor
	if s.c.tenant == 1 && s.m.serves("uptime") {
		// Someone who may not see monitors still gets the servers.
		_ = s.api(ctx, "GET", "/api/uptime/monitors", nil, &monitors)
	}
	if want == "" {
		on := 0
		msg := Message{Title: "Status"}
		var off []string
		for _, x := range servers {
			if st := x.up(s.m.now()); st == "offline" {
				off = append(off, x.Name)
			} else {
				on++
			}
		}
		msg.Lines = append(msg.Lines, fmt.Sprintf("Servers: %d available, %d offline", on, len(off)))
		if len(off) > 0 {
			msg.Lines = append(msg.Lines, "Offline: "+few(off, 10))
		}
		if len(monitors) > 0 {
			var down []string
			for _, x := range monitors {
				if x.State.Status == "down" {
					down = append(down, x.Name)
				}
			}
			msg.Lines = append(msg.Lines, fmt.Sprintf("Monitors: %d, %d down", len(monitors), len(down)))
			if len(down) > 0 {
				msg.Lines = append(msg.Lines, "Down: "+few(down, 10))
			}
		}
		if s.c.tenant == 1 {
			var open []alerts.Alert
			if s.api(ctx, "GET", "/api/alerts?state=open&limit=1000", nil, &open) == nil {
				msg.Lines = append(msg.Lines, fmt.Sprintf("Open alerts: %d", len(open)))
			}
		}
		return msg, nil
	}
	x, err := find(servers, func(x server) string { return x.Name }, want, "server or monitor")
	if err != nil {
		y, merr := find(monitors, func(x monitor) string { return x.Name }, want, "server or monitor")
		if merr != nil {
			return Message{}, err
		}
		msg := Message{Title: y.Name, Lines: []string{"State: " + y.State.Status}}
		if y.State.Message != "" {
			msg.Lines = append(msg.Lines, clip(y.State.Message, 200))
		}
		return msg, nil
	}
	msg := Message{Title: x.Name, Lines: []string{"State: " + x.up(s.m.now())}}
	if x.Kind != "kubernetes" {
		if list, err := s.containers(ctx, x); err == nil {
			running := 0
			for _, c := range list {
				if c.state == "running" {
					running++
				}
			}
			msg.Lines = append(msg.Lines, fmt.Sprintf("Containers: %d running of %d", running, len(list)))
		}
	}
	if s.c.tenant == 1 && s.m.serves("observability") {
		for _, metric := range []string{"cpu", "memory", "disk"} {
			if v, err := s.series(ctx, x.ID, metric, 15*time.Minute); err == nil && len(v) > 0 {
				msg.Lines = append(msg.Lines, fmt.Sprintf("%s: %.0f%%", chartNames[metric], v[len(v)-1]))
			}
		}
	}
	return msg, nil
}

func few(list []string, n int) string {
	if len(list) > n {
		return strings.Join(list[:n], ", ") + fmt.Sprintf(" and %d more", len(list)-n)
	}
	return strings.Join(list, ", ")
}

func (s *session) openAlerts(ctx context.Context) ([]alerts.Alert, error) {
	var list []alerts.Alert
	return list, s.api(ctx, "GET", "/api/alerts?state=open&limit=1000", nil, &list)
}

func (s *session) alerts(ctx context.Context) (Message, error) {
	list, err := s.openAlerts(ctx)
	if err != nil {
		return Message{}, err
	}
	if len(list) == 0 {
		return Message{Title: "Open Alerts", Lines: []string{"No open alerts that you may see."}}, nil
	}
	rank := map[string]int{"critical": 0, "warning": 1, "info": 2}
	slices.SortStableFunc(list, func(a, b alerts.Alert) int { return rank[a.Level] - rank[b.Level] })
	msg := Message{Title: fmt.Sprintf("Open Alerts: %d", len(list)), Links: s.appLink(ctx, "Open Alerts", "Alerts")}
	for i, a := range list {
		if i == 15 {
			msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", len(list)-i))
			break
		}
		msg.Lines = append(msg.Lines, fmt.Sprintf("#%d %s: %s", a.ID, a.Level, clip(oneLine(a.Title), 120)))
	}
	return msg, nil
}

func (s *session) oncall(ctx context.Context) (Message, error) {
	var list []struct {
		Name   string `json:"name"`
		OnCall *struct {
			Name  string     `json:"name"`
			Until *time.Time `json:"until"`
		} `json:"onCall"`
	}
	if err := s.api(ctx, "GET", "/api/oncall/schedules", nil, &list); err != nil {
		return Message{}, err
	}
	msg := Message{Title: "On Call Now"}
	for _, x := range list {
		line := x.Name + ": nobody"
		if x.OnCall != nil {
			line = x.Name + ": " + x.OnCall.Name
			if x.OnCall.Until != nil {
				line += ", until " + x.OnCall.Until.In(s.cfg.zone()).Format("Mon 15:04 MST")
			}
		}
		msg.Lines = append(msg.Lines, line)
	}
	if len(list) == 0 {
		msg.Lines = []string{"There are no on-call schedules."}
	}
	return msg, nil
}

// page opens an incident that pages an escalation policy, or whoever is on
// call on a schedule.
func (s *session) page(ctx context.Context, args []string) (Message, error) {
	title := ""
	if len(args) > 1 {
		title = clip(oneLine(strings.Join(args[1:], " ")), 200)
	}
	if title == "" {
		return Message{}, refuse(400, "Use page <escalation policy or schedule> <message>. Put a name with spaces in quotes.")
	}
	type target struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		by   string
	}
	var list, schedules []target
	if err := s.api(ctx, "GET", "/api/escalation-policies", nil, &list); err != nil {
		return Message{}, err
	}
	if err := s.api(ctx, "GET", "/api/oncall/schedules", nil, &schedules); err != nil {
		return Message{}, err
	}
	for i := range list {
		list[i].by = "escalationPolicyId"
	}
	for _, x := range schedules {
		// A policy goes before a schedule of the same name: it pages the
		// next person when one does not answer.
		if !slices.ContainsFunc(list, func(p target) bool { return strings.EqualFold(p.Name, x.Name) }) {
			list = append(list, target{x.ID, x.Name, "scheduleId"})
		}
	}
	x, err := find(list, func(t target) string { return t.Name }, args[0], "escalation policy or schedule")
	if err != nil {
		return Message{}, err
	}
	body := map[string]any{"title": title, "summary": "Paged from chat by " + s.u.Username + ".", x.by: x.ID}
	if s.c.appOnly() {
		return s.wait(ctx, "page", "Page "+x.Name+": "+title, "app", request{Method: "POST", Path: "/api/oncall/page", Body: body, Done: "Paged " + x.Name + "."})
	}
	var made struct {
		Incident *struct {
			Number int64 `json:"number"`
		} `json:"incident"`
	}
	if err := s.api(ctx, "POST", "/api/oncall/page", body, &made); err != nil {
		return Message{}, err
	}
	msg := Message{Title: "Paged " + x.Name, Lines: []string{title}}
	if made.Incident != nil {
		msg.Lines = append(msg.Lines, fmt.Sprintf("Incident INC-%d is open.", made.Incident.Number))
		msg.Links = s.appLink(ctx, "Open Incident", fmt.Sprintf("incident/%d", made.Incident.Number))
	}
	return msg, nil
}

var chartNames = map[string]string{"cpu": "CPU", "memory": "Memory", "disk": "Disk", "load": "Load"}

var chartQueries = map[string]string{
	"cpu":    `100*(1-avg(rate(node_cpu_seconds_total{mode="idle",wmi_environment="%[1]s"}[5m])))`,
	"memory": `max(100*(1-node_memory_MemAvailable_bytes{wmi_environment="%[1]s"}/node_memory_MemTotal_bytes{wmi_environment="%[1]s"}))`,
	"disk":   `max(100*(1-node_filesystem_avail_bytes{wmi_environment="%[1]s"}/node_filesystem_size_bytes{wmi_environment="%[1]s"}))`,
	"load":   `max(node_load1{wmi_environment="%[1]s"})`,
}

// series reads a metric of a server through Observe, as the person.
func (s *session) series(ctx context.Context, id, metric string, back time.Duration) ([]float64, error) {
	to := s.m.now()
	in := map[string]any{"from": strconv.FormatInt(to.Add(-back).UnixMilli(), 10), "to": strconv.FormatInt(to.UnixMilli(), 10),
		"queries": []map[string]any{{"refId": "A", "datasource": map[string]string{"uid": "wmi-metrics"}, "expr": fmt.Sprintf(chartQueries[metric], id), "maxDataPoints": 120, "intervalMs": max(back.Milliseconds()/120, 15000)}}}
	var out struct {
		Results map[string]struct {
			Error  string `json:"error"`
			Frames []struct {
				Fields []struct {
					Type   string `json:"type"`
					Values []any  `json:"values"`
				} `json:"fields"`
			} `json:"frames"`
		} `json:"results"`
	}
	if err := s.api(ctx, "POST", "/api/observe/query", in, &out); err != nil {
		return nil, err
	}
	res := out.Results["A"]
	if res.Error != "" {
		return nil, refuse(502, clip(res.Error, 200))
	}
	var values []float64
	for _, f := range res.Frames {
		for _, x := range f.Fields {
			if x.Type != "number" {
				continue
			}
			for _, v := range x.Values {
				if n, ok := v.(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
					values = append(values, n)
				}
			}
			return values, nil
		}
	}
	return values, nil
}

func (s *session) chart(ctx context.Context, args []string) (Message, error) {
	if len(args) < 2 || len(args) > 3 || chartQueries[strings.ToLower(args[1])] == "" {
		return Message{}, refuse(400, "Use chart <server> cpu, memory, disk or load, and a time such as 6h.")
	}
	metric, back := strings.ToLower(args[1]), time.Hour
	if len(args) == 3 {
		var err error
		if back, err = duration(args[2], 7*24*time.Hour); err != nil {
			return Message{}, err
		}
	}
	list, err := s.servers(ctx)
	if err != nil {
		return Message{}, err
	}
	x, err := find(list, func(x server) string { return x.Name }, args[0], "server")
	if err != nil {
		return Message{}, err
	}
	values, err := s.series(ctx, x.ID, metric, back)
	if err != nil {
		return Message{}, err
	}
	title := x.Name + " " + chartNames[metric] + ", Last " + span(back)
	if len(values) == 0 {
		return Message{Title: title, Lines: []string{"Observe has no values for this time."}}, nil
	}
	unit := "%"
	if metric == "load" {
		unit = ""
	}
	msg := Message{Title: title, Lines: []string{fmt.Sprintf("Now %.1f%s  Low %.1f%s  High %.1f%s", values[len(values)-1], unit, slices.Min(values), unit, slices.Max(values), unit)},
		Links: s.appLink(ctx, "Open Observe", "Metrics")}
	if len(values) > 1 {
		msg.Picture = chartOf{Title: title, Values: values, Unit: unit, Percent: metric != "load", To: s.m.now(), Back: back, Zone: s.cfg.zone()}.picture()
	}
	return msg, nil
}

// spark draws values as a line of blocks; percent fixes the scale at 0 to
// 100.
func spark(values []float64, percent bool) string {
	low, high := 0.0, 100.0
	if !percent {
		high = max(slices.Max(values), 0.01)
	}
	bars := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for _, v := range values {
		i := int((v - low) / (high - low) * float64(len(bars)))
		b.WriteRune(bars[min(max(i, 0), len(bars)-1)])
	}
	return b.String()
}

// duration reads 30m, 6h or 2d, up to most.
func duration(s string, most time.Duration) (time.Duration, error) {
	s = strings.ToLower(s)
	var d time.Duration
	if n, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil || days > 3650 {
			return 0, refuse(400, "Give a time such as 30m, 6h or 2d.")
		}
		d = time.Duration(days) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return 0, refuse(400, "Give a time such as 30m, 6h or 2d.")
		}
	}
	if d < time.Minute || d > most {
		return 0, refuse(400, "The time is from 1m to "+span(most)+".")
	}
	return d, nil
}

func span(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/time.Minute)) + "m"
}

// Alert actions.

func (s *session) alertAction(ctx context.Context, name string, args []string) (Message, error) {
	if len(args) == 0 {
		return Message{}, refuse(400, "Give the alert's number, such as "+name+" 142.")
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "#"), 10, 64)
	if err != nil {
		return Message{}, refuse(400, "Give the alert's number, such as "+name+" 142.")
	}
	// The alert is looked up as the person: one they may not see does not
	// exist.
	list, err := s.openAlerts(ctx)
	if err != nil {
		return Message{}, err
	}
	i := slices.IndexFunc(list, func(a alerts.Alert) bool { return a.ID == id })
	if i < 0 {
		return Message{}, refuse(404, "There is no open alert with that number that you may see.")
	}
	a := list[i]
	what := fmt.Sprintf("#%d %s", a.ID, clip(oneLine(a.Title), 150))
	// later waits for the confirmation in the app where the platform does
	// not prove who asks.
	later := s.c.appOnly()
	switch name {
	case "ack":
		if s.m.IncidentOf != nil {
			if incident := s.m.IncidentOf(ctx, a.ID); incident != "" {
				// The incident's own change tells the channels (IncidentChanged).
				path := "/api/incidents/" + url.PathEscape(incident) + "/acknowledge"
				if later {
					return s.wait(ctx, name, "Acknowledge "+what, "app", request{Method: "POST", Path: path, Body: map[string]any{}, Done: "Acknowledged " + what + "."})
				}
				if err := s.api(ctx, "POST", path, map[string]any{}, nil); err != nil {
					return Message{}, err
				}
				return Message{Title: "Acknowledged", Lines: []string{what, "Its incident is acknowledged, so nobody else is paged."}}, nil
			}
		}
		// An alert without an incident pages nobody: the channel is told who
		// is looking at it.
		if err := s.acknowledges(); err != nil {
			return Message{}, err
		}
		if later {
			return s.wait(ctx, name, "Acknowledge "+what, "app", request{Alert: a.ID, Note: "Acknowledged", Done: "Acknowledged " + what + "."})
		}
		s.m.noteAlert(ctx, a.ID, "Acknowledged by "+s.u.Username+".")
		return Message{Title: "Acknowledged", Lines: []string{what, "It has no incident, so this only tells the channel that you are looking at it."}}, nil
	case "resolve":
		path := fmt.Sprintf("/api/alerts/%d/resolve", a.ID)
		if later {
			return s.wait(ctx, name, "Resolve "+what, "app", request{Method: "POST", Path: path, Body: map[string]any{}, Done: "Resolved " + what + "."})
		}
		if err := s.api(ctx, "POST", path, map[string]any{}, nil); err != nil {
			return Message{}, err
		}
		return Message{Title: "Resolved", Lines: []string{what, "If the condition persists, a new alert opens."}}, nil
	}
	d := time.Hour
	if len(args) > 1 {
		if d, err = duration(args[1], 30*24*time.Hour); err != nil {
			return Message{}, err
		}
	}
	matchers := []map[string]string{}
	for k, v := range a.Details {
		if label, ok := strings.CutPrefix(k, "label."); ok && v != "" && !strings.HasPrefix(label, "__") {
			matchers = append(matchers, map[string]string{"name": label, "op": "=", "value": v})
		}
	}
	if a.Details["rule_uid"] == "" || len(matchers) == 0 {
		return Message{}, refuse(409, "Only alerts from Observe rules can be silenced. Acknowledge or resolve this one, or change its rule in the app.")
	}
	slices.SortFunc(matchers, func(a, b map[string]string) int { return strings.Compare(a["name"], b["name"]) })
	now := s.m.now()
	body := map[string]any{"matchers": matchers[:min(len(matchers), 32)], "startsAt": now.UTC().Format(time.RFC3339), "endsAt": now.Add(d).UTC().Format(time.RFC3339),
		"comment": "Alert " + strconv.FormatInt(a.ID, 10) + ", from chat"}
	if later {
		return s.wait(ctx, name, "Silence "+what+" for "+span(d), "app", request{Method: "POST", Path: "/api/observe/silences", Body: body, Alert: a.ID, Note: "Silenced for " + span(d), Done: "Silenced " + what + " for " + span(d) + "."})
	}
	if err := s.api(ctx, "POST", "/api/observe/silences", body, nil); err != nil {
		return Message{}, err
	}
	s.m.noteAlert(ctx, a.ID, "Silenced for "+span(d)+" by "+s.u.Username+".")
	return Message{Title: "Silenced for " + span(d), Lines: []string{what}, Links: s.appLink(ctx, "Open Silences", "Silences")}, nil
}

// acknowledges says whether the person may acknowledge an alert that has no
// incident.
func (s *session) acknowledges() error {
	if s.u.Role != "admin" && s.u.Role != "operator" {
		return refuse(403, "You do not have permission for this operation")
	}
	return nil
}

// Containers.

type container struct{ id, name, state string }

func (s *session) containers(ctx context.Context, x server) ([]container, error) {
	if s.c.tenant != 1 {
		var list []struct{ ID, Name, State string }
		if err := s.api(ctx, "GET", "/api/tenant/servers/"+url.PathEscape(x.ID)+"/containers", nil, &list); err != nil {
			return nil, err
		}
		out := make([]container, len(list))
		for i, c := range list {
			out[i] = container{c.ID, c.Name, c.State}
		}
		return out, nil
	}
	var list []struct {
		ID    string `json:"Id"`
		Names []string
		State string
	}
	if err := s.api(ctx, "GET", "/api/environments/"+url.PathEscape(x.ID)+"/containers", nil, &list); err != nil {
		return nil, err
	}
	out := make([]container, 0, len(list))
	for _, c := range list {
		if len(c.Names) > 0 {
			out = append(out, container{c.ID, strings.TrimPrefix(c.Names[0], "/"), c.State})
		}
	}
	return out, nil
}

// confirmIn is where a built-in command is confirmed: by its rule, or the
// connection's.
func (s *session) confirmIn(name string) string {
	if c := s.cfg.BuiltIn[name].Confirm; c != "" {
		return c
	}
	return s.c.ConfirmIn
}

// Actions and Procedures.

// runnable is an Action or Procedure the channel allows.
type runnable struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	InputSchema struct {
		Properties map[string]struct {
			Type        any    `json:"type"`
			Description string `json:"description"`
			Enum        []any  `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	} `json:"inputSchema"`
	kind string
}

// fields are the names of its values, by name.
func (x runnable) fields() []string {
	return slices.Sorted(maps.Keys(x.InputSchema.Properties))
}

// runnables are the ones the person may see; the error says why some are
// missing.
func (s *session) runnables(ctx context.Context) ([]runnable, error) {
	var all []runnable
	var denied error
	for _, kind := range []string{"action", "procedure"} {
		if !s.m.serves(kind + "s") {
			continue
		}
		var list []runnable
		if err := s.api(ctx, "GET", "/api/"+kind+"s?schemas=1", nil, &list); err != nil {
			denied = err
			continue
		}
		for _, x := range list {
			if slices.Contains(s.ch.Runnable, kind+":"+x.ID) {
				x.kind = kind
				all = append(all, x)
			}
		}
	}
	return all, denied
}

func (s *session) runItem(ctx context.Context, cmd parsed) (Message, error) {
	if len(s.ch.Runnable) == 0 {
		return Message{}, refuse(403, "No Actions or Procedures are allowed from this channel.")
	}
	all, denied := s.runnables(ctx)
	if len(cmd.args) == 0 && cmd.target == "" {
		names := []string{}
		for _, x := range all {
			names = append(names, x.Name)
		}
		if len(names) == 0 && denied != nil {
			return Message{}, denied
		}
		return Message{Title: "Allowed Here", Lines: names}, nil
	}
	x, err := runnable{}, error(nil)
	if cmd.target != "" {
		if i := slices.IndexFunc(all, func(x runnable) bool { return x.kind+":"+x.ID == cmd.target }); i >= 0 {
			x = all[i]
		} else {
			err = refuse(403, "This channel does not allow that Action or Procedure.")
		}
	} else {
		x, err = find(all, func(x runnable) string { return x.Name }, strings.Join(cmd.args, " "), "allowed Action or Procedure")
	}
	if err != nil {
		if denied != nil && len(all) == 0 {
			err = denied
		}
		return Message{}, err
	}
	body := map[string]any{"version": x.Version}
	names := []string{}
	if x.kind == "action" {
		args := map[string]any{}
		for k, v := range cmd.values {
			names = append(names, k)
			var typed any
			if x.InputSchema.Properties[k].Type == "string" || json.Unmarshal([]byte(v), &typed) != nil {
				typed = v
			}
			args[k] = typed
		}
		body["arguments"], body["source"] = args, "chatops"
	} else if len(cmd.values) > 0 {
		return Message{}, refuse(400, "Procedures take no values from chat.")
	}
	sort.Strings(names)
	kind := map[string]string{"action": "Action", "procedure": "Procedure"}[x.kind]
	summary := "Run the " + kind + " " + x.Name
	if len(names) > 0 {
		summary += " with " + strings.Join(names, ", ")
	}
	return s.wait(ctx, "run", summary, s.confirmIn("run"), request{Runnable: x.kind + ":" + x.ID, Method: "POST", Path: "/api/" + x.kind + "s/" + url.PathEscape(x.ID) + "/run", Body: body, Done: "Started " + x.Name + ".", Page: "Executions"})
}

// Approvals.

type approval struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	SourceName string    `json:"sourceName"`
	StartedBy  string    `json:"startedBy"`
	ExpiresAt  time.Time `json:"expiresAt"`
	CanRespond bool      `json:"canRespond"`
	Why        string    `json:"why"`
}

func (s *session) approvals(ctx context.Context) (Message, error) {
	var list []approval
	if err := s.api(ctx, "GET", "/api/approvals", nil, &list); err != nil {
		return Message{}, err
	}
	msg := Message{Title: fmt.Sprintf("Approvals Waiting: %d", len(list)), Links: s.appLink(ctx, "Open Approvals", "Approvals")}
	for i, a := range list {
		if i == 10 {
			msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", len(list)-i))
			break
		}
		line := a.ID[:min(8, len(a.ID))] + ": " + clip(oneLine(a.Title), 120)
		if a.StartedBy != "" {
			line += ", asked by " + a.StartedBy
		}
		if !a.CanRespond {
			line += " (answer in the app)"
		}
		msg.Lines = append(msg.Lines, line)
	}
	return msg, nil
}

func (s *session) answerApproval(ctx context.Context, name string, args []string) (Message, error) {
	if len(args) == 0 || len(args[0]) < 8 {
		return Message{}, refuse(400, "Give the approval's ID from the approvals list, such as "+name+" 1a2b3c4d.")
	}
	var list []approval
	if err := s.api(ctx, "GET", "/api/approvals", nil, &list); err != nil {
		return Message{}, err
	}
	var hits []approval
	for _, a := range list {
		if strings.HasPrefix(a.ID, strings.ToLower(args[0])) {
			hits = append(hits, a)
		}
	}
	if len(hits) != 1 {
		return Message{}, refuse(404, "No approval waiting for you has that ID.")
	}
	a := hits[0]
	what := clip(oneLine(a.Title), 150)
	if !a.CanRespond {
		// Approvals that need a person in the app, a recent sign-in, or
		// someone else are answered there.
		return Message{Title: "Answer in the App", Lines: []string{what, clip(oneLine(a.Why), 200)}, Links: s.appLink(ctx, "Open Approvals", "Approvals")}, nil
	}
	if name == "approve" {
		return s.wait(ctx, name, "Approve "+what, "chat", request{Method: "POST", Path: "/api/approvals/" + url.PathEscape(a.ID) + "/approve", Body: map[string]any{"payload": map[string]any{}}, Done: "Approved " + what + "."})
	}
	return s.wait(ctx, name, "Reject "+what, "chat", request{Method: "POST", Path: "/api/approvals/" + url.PathEscape(a.ID) + "/reject", Body: map[string]any{"message": clip(strings.Join(args[1:], " "), 500)}, Done: "Rejected " + what + "."})
}

// Work.

func (s *session) issue(ctx context.Context, args []string, description string) (Message, error) {
	if len(args) < 2 || strings.TrimSpace(args[0]) == "" || strings.TrimSpace(strings.Join(args[1:], "")) == "" {
		return Message{}, refuse(400, "Use issue <project key> <summary>.")
	}
	var projects []struct {
		ID           string   `json:"id"`
		Key          string   `json:"key"`
		IssueTypeIDs []string `json:"issueTypeIds"`
	}
	if err := s.api(ctx, "GET", "/api/work/projects", nil, &projects); err != nil {
		return Message{}, err
	}
	i := slices.IndexFunc(projects, func(p struct {
		ID           string   `json:"id"`
		Key          string   `json:"key"`
		IssueTypeIDs []string `json:"issueTypeIds"`
	}) bool {
		return strings.EqualFold(p.Key, args[0])
	})
	if i < 0 {
		return Message{}, refuse(404, "No project you may see has that key.")
	}
	var types []struct {
		ID       string `json:"id"`
		Level    int    `json:"level"`
		Archived bool   `json:"archived"`
	}
	if err := s.api(ctx, "GET", "/api/work/issue-types", nil, &types); err != nil {
		return Message{}, err
	}
	typeID := ""
	for _, t := range types {
		if t.Level == 0 && !t.Archived && (len(projects[i].IssueTypeIDs) == 0 || slices.Contains(projects[i].IssueTypeIDs, t.ID)) {
			typeID = t.ID
			break
		}
	}
	var made struct {
		Key string `json:"key"`
	}
	summary := clip(oneLine(strings.Join(args[1:], " ")), 255)
	body := map[string]any{"projectId": projects[i].ID, "typeId": typeID, "summary": summary}
	if description != "" {
		body["description"] = description
	}
	if s.c.appOnly() {
		return s.wait(ctx, "issue", "Create an issue in "+projects[i].Key+": "+summary, "app", request{Method: "POST", Path: "/api/work/issues", Body: body, Done: "Created the issue."})
	}
	if err := s.api(ctx, "POST", "/api/work/issues", body, &made); err != nil {
		return Message{}, err
	}
	return Message{Title: "Created " + made.Key, Lines: []string{summary}, Links: s.appLink(ctx, "Open "+made.Key, "work/"+made.Key)}, nil
}
