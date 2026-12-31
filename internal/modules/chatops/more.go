package chatops

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform/tenant"
)

// The built-in commands of the second round: containers beyond restart,
// Stacks, backups, image updates, silences, incidents and kill switches.
// Whatever changes something waits for a confirmation, as restart does.

// containerNamed finds server/container as the person sees it.
func (s *session) containerNamed(ctx context.Context, name, usage string) (server, container, error) {
	host, name, ok := strings.Cut(name, "/")
	if !ok || strings.TrimSpace(name) == "" {
		return server{}, container{}, refuse(400, "Use "+usage+".")
	}
	list, err := s.servers(ctx)
	if err != nil {
		return server{}, container{}, err
	}
	x, err := find(list, func(x server) string { return x.Name }, host, "server")
	if err != nil {
		return x, container{}, err
	}
	all, err := s.containers(ctx, x)
	if err != nil {
		return x, container{}, err
	}
	c, err := find(all, func(c container) string { return c.name }, name, "container")
	return x, c, err
}

// power starts, stops or restarts a container.
func (s *session) power(ctx context.Context, name string, args []string) (Message, error) {
	x, c, err := s.containerNamed(ctx, strings.Join(args, " "), name+" <server>/<container>")
	if err != nil {
		return Message{}, err
	}
	path := "/api/environments/" + x.ID
	if s.c.tenant != tenant.Platform {
		path = "/api/tenant/servers/" + x.ID
	}
	verb := map[string][2]string{"restart": {"Restart", "Restarted"}, "start": {"Start", "Started"}, "stop": {"Stop", "Stopped"}}[name]
	return s.wait(ctx, name, verb[0]+" the container "+c.name+" on "+x.Name, s.confirmIn(name),
		request{Method: "POST", Path: path + "/containers/" + url.PathEscape(c.id) + "/" + name, Done: verb[1] + " " + c.name + " on " + x.Name + "."})
}

// ansi are a terminal's colors and cursor moves.
var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

const (
	logLines    = 20
	maxLogLines = 50
	logSize     = 1400
)

// logs shows the end of a container's log. Lines are scrubbed like all of
// chat, but a log can hold anything, so only the person sees it unless the
// command's own rule says otherwise.
func (s *session) logs(ctx context.Context, args []string) (Message, error) {
	n := logLines
	if len(args) > 1 {
		if v, err := strconv.Atoi(args[len(args)-1]); err == nil {
			if v < 1 || v > maxLogLines {
				return Message{}, refuse(400, "Logs shows 1 to 50 lines. Open the app for more.")
			}
			n, args = v, args[:len(args)-1]
		}
	}
	x, c, err := s.containerNamed(ctx, strings.Join(args, " "), "logs <server>/<container> [lines]")
	if err != nil {
		return Message{}, err
	}
	var out struct {
		Logs string `json:"logs"`
	}
	if err := s.api(ctx, "GET", "/api/environments/"+url.PathEscape(x.ID)+"/containers/"+url.PathEscape(c.id)+"/logs?tail="+strconv.Itoa(n), nil, &out); err != nil {
		return Message{}, err
	}
	msg := Message{Title: "Log of " + c.name + " on " + x.Name, Links: s.appLink(ctx, "Open Containers", "Containers")}
	lines := strings.Split(strings.TrimRight(ansi.ReplaceAllString(out.Logs, ""), "\n"), "\n")
	if len(lines) == 1 && strings.TrimSpace(lines[0]) == "" {
		msg.Lines = []string{"The log is empty."}
		return msg, nil
	}
	// The newest lines are kept when they do not all fit.
	size, from := 0, len(lines)
	for from > 0 {
		l := clip(lines[from-1], 300)
		if size += len([]rune(l)) + 1; size > logSize {
			break
		}
		from--
		lines[from] = l
	}
	msg.Lines, msg.Code = lines[from:], true
	return msg, nil
}

// deploy deploys a Stack again.
func (s *session) deploy(ctx context.Context, args []string) (Message, error) {
	var list []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Version int    `json:"version"`
	}
	if err := s.api(ctx, "GET", "/api/stacks", nil, &list); err != nil {
		return Message{}, err
	}
	names := make([]target, len(list))
	for i, x := range list {
		names[i] = target{ID: x.ID, Name: x.Name, Version: x.Version}
	}
	x, err := find(names, func(x target) string { return x.Name }, strings.Join(args, " "), "Stack")
	if err != nil {
		return Message{}, err
	}
	return s.wait(ctx, "deploy", "Deploy the Stack "+x.Name, s.confirmIn("deploy"),
		request{Method: "POST", Path: "/api/stacks/" + url.PathEscape(x.ID) + "/deploy", Body: map[string]any{"version": x.Version}, Done: "Started deploying " + x.Name + ".", Page: "Executions"})
}

// backup runs a backup policy now.
func (s *session) backup(ctx context.Context, args []string) (Message, error) {
	var list []target
	if err := s.api(ctx, "GET", "/api/backup-policies", nil, &list); err != nil {
		return Message{}, err
	}
	if len(args) == 0 {
		msg := Message{Title: "Backup Policies"}
		for i, x := range list {
			if i == 20 {
				msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", len(list)-i))
				break
			}
			msg.Lines = append(msg.Lines, x.Name)
		}
		if len(list) == 0 {
			msg.Lines = []string{"There are no backup policies."}
		}
		return msg, nil
	}
	x, err := find(list, func(x target) string { return x.Name }, strings.Join(args, " "), "backup policy")
	if err != nil {
		return Message{}, err
	}
	return s.wait(ctx, "backup", "Run the backup policy "+x.Name+" now", s.confirmIn("backup"),
		request{Method: "POST", Path: "/api/backup-policies/" + url.PathEscape(x.ID) + "/run", Body: map[string]any{}, Done: "Started the backup " + x.Name + ".", Page: "Executions"})
}

func (s *session) updates(ctx context.Context) (Message, error) {
	var out struct {
		Images []struct {
			Environment string   `json:"environment"`
			Image       string   `json:"image"`
			State       string   `json:"state"`
			Outdated    []string `json:"outdated"`
		} `json:"images"`
	}
	if err := s.api(ctx, "GET", "/api/image-updates", nil, &out); err != nil {
		return Message{}, err
	}
	msg := Message{Links: s.appLink(ctx, "Open Updates", "Updates")}
	n := 0
	for _, x := range out.Images {
		if x.State != "available" {
			continue
		}
		if n++; n <= 15 {
			line := x.Environment + ": " + x.Image
			if len(x.Outdated) > 0 {
				line += " (" + few(x.Outdated, 3) + ")"
			}
			msg.Lines = append(msg.Lines, line)
		}
	}
	msg.Title = fmt.Sprintf("Image Updates: %d", n)
	if n > 15 {
		msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", n-15))
	}
	if n == 0 {
		msg.Lines = []string{"No updates were found."}
	}
	return msg, nil
}

func (s *session) silences(ctx context.Context) (Message, error) {
	var list []struct {
		State     string    `json:"state"`
		Comment   string    `json:"comment"`
		CreatedBy string    `json:"createdBy"`
		EndsAt    time.Time `json:"endsAt"`
		Matchers  []struct {
			Name  string `json:"name"`
			Op    string `json:"op"`
			Value string `json:"value"`
		} `json:"matchers"`
	}
	if err := s.api(ctx, "GET", "/api/observe/silences", nil, &list); err != nil {
		return Message{}, err
	}
	msg := Message{Links: s.appLink(ctx, "Open Silences", "Silences")}
	n := 0
	for _, x := range list {
		if x.State != "active" {
			continue
		}
		if n++; n > 15 {
			continue
		}
		what := x.Comment
		if what == "" {
			var parts []string
			for _, y := range x.Matchers {
				parts = append(parts, y.Name+y.Op+y.Value)
			}
			what = few(parts, 3)
		}
		line := clip(oneLine(what), 150) + ", until " + x.EndsAt.In(s.cfg.zone()).Format("Jan 2, 15:04 MST")
		if x.CreatedBy != "" {
			line += ", by " + x.CreatedBy
		}
		msg.Lines = append(msg.Lines, line)
	}
	msg.Title = fmt.Sprintf("Active Silences: %d", n)
	if n > 15 {
		msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", n-15))
	}
	if n == 0 {
		msg.Lines = []string{"Nothing is silenced."}
	}
	return msg, nil
}

type incident struct {
	ID             string     `json:"id"`
	Number         int64      `json:"number"`
	Title          string     `json:"title"`
	Severity       int        `json:"severity"`
	State          string     `json:"state"`
	TriggeredAt    time.Time  `json:"triggeredAt"`
	AcknowledgedAt *time.Time `json:"acknowledgedAt"`
	AcknowledgedBy string     `json:"acknowledgedBy"`
	Commander      string     `json:"commander"`
}

func (s *session) incidents(ctx context.Context) ([]incident, error) {
	var out struct {
		Items []incident `json:"items"`
	}
	return out.Items, s.api(ctx, "GET", "/api/incidents?state=open&limit=100", nil, &out)
}

// incidentSteps are what a person can move an incident to, with the word for
// what was done.
var incidentSteps = map[string][2]string{"acknowledge": {"Acknowledge", "Acknowledged"}, "investigate": {"Mark as investigating", "Now investigating"}, "mitigate": {"Mark as mitigated", "Mitigated"}, "resolve": {"Resolve", "Resolved"}}

// incident lists the open incidents, shows one, or moves one on.
func (s *session) incident(ctx context.Context, args []string) (Message, error) {
	list, err := s.incidents(ctx)
	if err != nil {
		return Message{}, err
	}
	args = s.here(args)
	if len(args) == 0 {
		msg := Message{Title: fmt.Sprintf("Open Incidents: %d", len(list)), Links: s.appLink(ctx, "Open Incidents", "Incidents")}
		for i, x := range list {
			if i == 15 {
				msg.Lines = append(msg.Lines, fmt.Sprintf("and %d more", len(list)-i))
				break
			}
			msg.Lines = append(msg.Lines, fmt.Sprintf("INC-%d %s, severity %d: %s", x.Number, x.State, x.Severity, clip(oneLine(x.Title), 120)))
		}
		if len(list) == 0 {
			msg.Lines = []string{"No open incidents that you may see."}
		}
		return msg, nil
	}
	number, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimPrefix(strings.ToUpper(args[0]), "#"), "INC-"), 10, 64)
	if err != nil {
		return Message{}, refuse(400, "Give the incident's number, such as incident INC-12.")
	}
	i := slices.IndexFunc(list, func(x incident) bool { return x.Number == number })
	if i < 0 {
		return Message{}, refuse(404, "There is no open incident with that number that you may see.")
	}
	x := list[i]
	link := s.appLink(ctx, "Open Incident", fmt.Sprintf("incident/%d", x.Number))
	what := fmt.Sprintf("INC-%d %s", x.Number, clip(oneLine(x.Title), 150))
	if len(args) == 1 {
		msg := Message{Title: what, Links: link, Lines: []string{fmt.Sprintf("State: %s, severity %d", x.State, x.Severity), "Opened: " + x.TriggeredAt.In(s.cfg.zone()).Format("Jan 2, 15:04 MST")}}
		if x.AcknowledgedAt != nil && x.AcknowledgedBy != "" {
			msg.Lines = append(msg.Lines, "Acknowledged by "+x.AcknowledgedBy)
		}
		if x.Commander != "" {
			msg.Lines = append(msg.Lines, "Commander: "+x.Commander)
		}
		return msg, nil
	}
	step := strings.ToLower(args[1])
	if step == "note" {
		return s.note(ctx, x, what, strings.Join(args[2:], " "))
	}
	words, ok := incidentSteps[step]
	if !ok {
		return Message{}, refuse(400, "An incident takes acknowledge, investigate, mitigate, resolve or note.")
	}
	if !slices.Contains(s.ch.Commands, "incidents") {
		return Message{}, refuse(403, "This channel does not allow changing incidents.")
	}
	path, body := "/api/incidents/"+url.PathEscape(x.ID)+"/"+step, map[string]any{}
	if note := strings.TrimSpace(strings.Join(args[2:], " ")); note != "" {
		body["message"] = clip(note, 1000)
	}
	if s.c.appOnly() {
		return s.wait(ctx, "incident", words[0]+" "+what, "app", request{Method: "POST", Path: path, Body: body, Done: words[1] + ": " + what + "."})
	}
	if err := s.api(ctx, "POST", path, body, nil); err != nil {
		return Message{}, err
	}
	return Message{Title: words[1], Lines: []string{what}, Links: link}, nil
}

type killSwitch struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Stopped   bool   `json:"stopped"`
	StoppedBy string `json:"stoppedBy"`
	Running   int    `json:"running"`
}

type killView struct {
	Switches   []killSwitch `json:"switches"`
	AllStopped bool         `json:"allStopped"`
}

func (s *session) switches(ctx context.Context) (killView, error) {
	var v killView
	return v, s.api(ctx, "GET", "/api/kill-switches", nil, &v)
}

// killSwitch shows the kill switches or turns some on. Turning them off
// needs a reason and a password, so that is done in the app.
func (s *session) killSwitch(ctx context.Context, args []string) (Message, error) {
	v, err := s.switches(ctx)
	if err != nil {
		return Message{}, err
	}
	link := s.appLink(ctx, "Open Kill Switches", "Kill Switches")
	if len(args) == 0 {
		msg := Message{Title: "Kill Switches", Links: link}
		for _, x := range v.Switches {
			var line string
			if x.Stopped {
				line = x.Title + ": STOPPED"
				if x.StoppedBy != "" {
					line += " by " + x.StoppedBy
				}
			} else if x.Running > 0 {
				line = fmt.Sprintf("%s: %d running", x.Title, x.Running)
			} else {
				line = x.Title + ": working"
			}
			msg.Lines = append(msg.Lines, line)
		}
		return msg, nil
	}
	body, what := map[string]any{"reason": "From chat, by " + s.u.Username}, ""
	if want := strings.Join(args, " "); strings.EqualFold(want, "all") {
		if v.AllStopped {
			return Message{Title: "Stopped Already", Lines: []string{"Everything Kill All stops is stopped."}, Links: link}, nil
		}
		body["all"], what = true, "Kill All: stop all automation"
	} else {
		x, err := find(v.Switches, func(x killSwitch) string { return x.Title }, want, "kill switch")
		if err != nil {
			i := slices.IndexFunc(v.Switches, func(x killSwitch) bool { return strings.EqualFold(x.ID, want) })
			if i < 0 {
				return Message{}, err
			}
			x = v.Switches[i]
		}
		body["switches"], what = []string{x.ID}, "Stop "+x.Title+" with its kill switch"
	}
	return s.wait(ctx, "killswitch", what, s.confirmIn("killswitch"), request{Method: "POST", Path: "/api/kill-switches/stop", Body: body, Done: "Stopped. Turn it back on in WeManageIt, under Kill Switches."})
}

// usageOf is the metric an alert is about, "" for any other alert.
func usageOf(a alerts.Alert) string {
	kind, ok := strings.CutPrefix(a.Type, "server_usage_")
	if !ok || !slices.Contains([]string{"cpu", "memory", "disk"}, kind) || a.EnvironmentID == "" {
		return ""
	}
	return kind
}

// alertChart is the last six hours of what an alert is about, nil when
// nothing is known of it.
func (m *Module) alertChart(ctx context.Context, cfg Config, a alerts.Alert) *Picture {
	metric := usageOf(a)
	if metric == "" || m.Usage == nil {
		return nil
	}
	const back = 6 * time.Hour
	values, err := m.Usage(ctx, a.EnvironmentID, metric, back)
	if err != nil || len(values) < 2 {
		return nil
	}
	return chartOf{Title: a.Environment + " " + chartNames[metric] + ", Last 6h", Values: values, Unit: "%", Percent: true, To: m.now(), Back: back, Zone: cfg.zone()}.picture()
}
