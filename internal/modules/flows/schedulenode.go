package flows

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/platform"
)

// The Schedule node starts its Flow on a timetable. It lives in the graph,
// and saving the Flow registers it as an ordinary Schedule owned by the
// Flow (schedules.SyncManaged): the Schedules worker runs it as whoever
// last saved the Flow, starting the run at the node. A disabled node's
// Schedule is off; removing the node or deleting the Flow removes it.

const scheduleType = "trigger.schedule"

func init() { registerNode(scheduleTrigger{}) }

// ScheduleSync keeps the Schedules a graph Flow's Schedule nodes own; the
// schedules module provides it.
type ScheduleSync interface {
	SyncManaged(ctx context.Context, tx pgx.Tx, flowID, workspaceID, flowName, ownerID string, want []schedules.ManagedSchedule) error
	RemoveManaged(ctx context.Context, tx pgx.Tx, flowID string) error
	Managed(ctx context.Context, flowID string) ([]schedules.Schedule, error)
}

var (
	scheduleRepeats   = []string{"interval", "cron"}
	scheduleIntervals = []string{"minutes", "hours", "days", "weeks", "months"}
	scheduleWeekdays  = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
	scheduleMissed    = []string{"skip", "once"}
)

type scheduleTrigger struct{}

func (scheduleTrigger) Spec() NodeSpec {
	return NodeSpec{Type: scheduleType, Version: 1, Title: "Schedule", Group: "trigger", Trigger: true, Mode: "once", Icon: "clock", Docs: "flow-nodes/schedule.md",
		Description: "Starts the Flow on a timetable: every few minutes, hours, days, weeks or months, or a cron expression, in a time zone, until an optional end date.",
		Parameters: []ParamSpec{
			{Name: "repeat", Label: "Repeat", Type: "options", Options: scheduleRepeats, Default: "interval", Required: true,
				Choices: []Choice{{Value: "interval", Label: "Interval"}, {Value: "cron", Label: "Cron"}}},
			{Name: "interval", Label: "Every", Type: "options", Options: scheduleIntervals, Default: "days", ShowWhen: show("repeat", "interval"),
				Choices: []Choice{{Value: "minutes", Label: "Minutes"}, {Value: "hours", Label: "Hours"}, {Value: "days", Label: "Days"}, {Value: "weeks", Label: "Weeks"}, {Value: "months", Label: "Months"}}},
			{Name: "every", Label: "How many", Type: "number", Default: 1, ShowWhen: show("repeat", "interval"),
				Description: "Minutes 1–59, hours 1–23, days 1–31, months 1–12; weeks run every week on the days chosen."},
			{Name: "minute", Label: "At minute", Type: "number", Default: 0, ShowWhen: show("repeat", "interval", "interval", "hours")},
			{Name: "time", Label: "At time", Type: "string", Default: "02:00", Placeholder: "HH:MM", ShowWhen: show("repeat", "interval", "interval", []string{"days", "weeks", "months"})},
			{Name: "weekdays", Label: "On", Type: "multiOptions", Options: scheduleWeekdays, Default: []any{"mon"}, ShowWhen: show("repeat", "interval", "interval", "weeks"),
				Choices: []Choice{{Value: "sun", Label: "Sun"}, {Value: "mon", Label: "Mon"}, {Value: "tue", Label: "Tue"}, {Value: "wed", Label: "Wed"}, {Value: "thu", Label: "Thu"}, {Value: "fri", Label: "Fri"}, {Value: "sat", Label: "Sat"}}},
			{Name: "dayOfMonth", Label: "On day", Type: "number", Default: 1, ShowWhen: show("repeat", "interval", "interval", "months")},
			{Name: "expression", Label: "Cron expression", Type: "string", Default: "0 2 * * *", ShowWhen: show("repeat", "cron"),
				Description: "Minute · hour · day of month · month · day of week."},
			{Name: "timezone", Label: "Time zone", Type: "string", Default: "UTC", Required: true, Description: "An IANA name, such as Europe/London."},
			{Name: "endAt", Label: "End date", Type: "string", Placeholder: "No end date", Description: "Optional. Nothing runs after this, in the node's time zone."},
			{Name: "missed", Label: "Missed runs", Type: "options", Options: scheduleMissed, Default: "skip",
				Choices: []Choice{{Value: "skip", Label: "Skip"}, {Value: "once", Label: "Run Once"}}, Description: "When Core was down or jobs were paused at the time."},
		}}
}
func (scheduleTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }
func (scheduleTrigger) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "repeat", scheduleRepeats, problem)
	checkOption(n, "interval", scheduleIntervals, problem)
	checkOption(n, "missed", scheduleMissed, problem)
	expr, err := scheduleCron(n)
	if err != nil {
		problem("%v", err)
		return
	}
	tz := scheduleZone(n)
	if err := schedules.Check(expr, tz); err != nil {
		problem("%v", err)
		return
	}
	if _, err := scheduleEnd(n, tz); err != nil {
		problem("%v", err)
	}
}

// Run passes on the item the Schedule gave the run; a test or a manual run
// started here gets one for now.
func (scheduleTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 1 && in[0].JSON["scheduledFor"] != nil {
		return one(in), nil
	}
	now := time.Now().UTC()
	return one([]Item{{JSON: scheduleItem(scheduleZone(c.Node), now, now)}}), nil
}

// scheduleZone is a node's time zone, UTC when unset.
func scheduleZone(n *Node) string {
	if tz := strings.TrimSpace(paramString(n, "timezone")); tz != "" {
		return tz
	}
	return "UTC"
}

// scheduleCron is a node's rule as a five-field cron expression.
func scheduleCron(n *Node) (string, error) {
	if optionOr(n, "repeat", "interval") == "cron" {
		expr := strings.Join(strings.Fields(paramString(n, "expression")), " ")
		if expr == "" {
			return "", errors.New("give a cron expression, such as 0 2 * * *")
		}
		return expr, nil
	}
	every := paramInt(n, "every", 1)
	within := func(lo, hi int, what string) error {
		if every < lo || every > hi {
			return fmt.Errorf("every %d to %d %s", lo, hi, what)
		}
		return nil
	}
	step := func(field string) string {
		if every == 1 {
			return field
		}
		return field + "/" + strconv.Itoa(every)
	}
	hour, minute, err := scheduleTime(n)
	switch optionOr(n, "interval", "days") {
	case "minutes":
		if err := within(1, 59, "minutes"); err != nil {
			return "", err
		}
		return step("*") + " * * * *", nil
	case "hours":
		if err := within(1, 23, "hours"); err != nil {
			return "", err
		}
		m := paramInt(n, "minute", 0)
		if m < 0 || m > 59 {
			return "", errors.New("at minute 0 to 59")
		}
		return fmt.Sprintf("%d %s * * *", m, step("*")), nil
	case "days":
		if err != nil {
			return "", err
		}
		if err := within(1, 31, "days"); err != nil {
			return "", err
		}
		return fmt.Sprintf("%d %d %s * *", minute, hour, step("*")), nil
	case "weeks":
		if err != nil {
			return "", err
		}
		if every != 1 {
			return "", errors.New("weeks repeat every week; choose the days, or use cron")
		}
		days := []string{}
		for i, d := range scheduleWeekdays {
			if slices.Contains(stringList(n.Parameters["weekdays"]), d) {
				days = append(days, strconv.Itoa(i))
			}
		}
		if len(days) == 0 {
			return "", errors.New("choose at least one day of the week")
		}
		return fmt.Sprintf("%d %d * * %s", minute, hour, strings.Join(days, ",")), nil
	case "months":
		if err != nil {
			return "", err
		}
		if err := within(1, 12, "months"); err != nil {
			return "", err
		}
		d := paramInt(n, "dayOfMonth", 1)
		if d < 1 || d > 31 {
			return "", errors.New("on day 1 to 31")
		}
		return fmt.Sprintf("%d %d %d %s *", minute, hour, d, step("*")), nil
	}
	return "", errors.New("every is minutes, hours, days, weeks or months")
}

// scheduleTime reads a node's HH:MM.
func scheduleTime(n *Node) (int, int, error) {
	t := strings.TrimSpace(paramString(n, "time"))
	if t == "" {
		t = "02:00"
	}
	at, err := time.Parse("15:04", t)
	if err != nil {
		return 0, 0, errors.New("give the time as HH:MM, such as 02:00")
	}
	return at.Hour(), at.Minute(), nil
}

// scheduleEnd reads a node's end date: an RFC 3339 time, or a local date
// and time (as a date-time field gives it) in the node's time zone.
func scheduleEnd(n *Node, tz string) (*time.Time, error) {
	v := strings.TrimSpace(paramString(n, "endAt"))
	if v == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		t = t.UTC()
		return &t, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, errors.New("Unknown timezone")
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			t = t.UTC()
			return &t, nil
		}
	}
	return nil, errors.New("give the end date as a date and time, such as 2026-12-31T23:59")
}

// scheduleItem is the item a Schedule run starts with: when it was due and
// when it fired, and the due time's parts in the node's time zone.
func scheduleItem(tz string, due, fired time.Time) map[string]any {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc, tz = time.UTC, "UTC"
	}
	at := due.In(loc)
	return map[string]any{
		"scheduledFor": due.UTC().Format(time.RFC3339),
		"firedAt":      fired.UTC().Format(time.RFC3339),
		"timezone":     tz,
		"readable":     at.Format("Monday 2 January 2006, 15:04"),
		"year":         at.Year(), "month": int(at.Month()), "day": at.Day(),
		"hour": at.Hour(), "minute": at.Minute(), "weekday": at.Weekday().String(),
	}
}

// managedSchedules are the Schedules a graph's Schedule nodes want.
func managedSchedules(g *Graph) ([]schedules.ManagedSchedule, error) {
	out := []schedules.ManagedSchedule{}
	if g == nil {
		return out, nil
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Type != scheduleType {
			continue
		}
		expr, err := scheduleCron(n)
		if err != nil {
			return nil, fmt.Errorf("Node %s: %w", n.Name, err)
		}
		tz := scheduleZone(n)
		end, err := scheduleEnd(n, tz)
		if err != nil {
			return nil, fmt.Errorf("Node %s: %w", n.Name, err)
		}
		out = append(out, schedules.ManagedSchedule{NodeID: n.ID, Name: n.Name, Expression: expr, Timezone: tz, MissedPolicy: optionOr(n, "missed", "skip"),
			EndsAt: end, Enabled: !n.Settings.Disabled})
	}
	return out, nil
}

// syncSchedules syncs a saved Flow's node Schedules in its save
// transaction.
func (m *Module) syncSchedules(ctx context.Context, tx pgx.Tx, f Flow, owner string) error {
	want := []schedules.ManagedSchedule{}
	if f.Kind == KindGraph {
		var err error
		if want, err = managedSchedules(f.Graph); err != nil {
			return &Problems{List: []string{err.Error()}}
		}
	}
	if m.Schedules == nil {
		if len(want) > 0 {
			return errors.New("Schedule nodes need Schedules, which are unavailable")
		}
		return nil
	}
	if err := m.Schedules.SyncManaged(ctx, tx, f.ID, f.WorkspaceID, f.Name, owner, want); err != nil {
		return &Problems{List: []string{"Node " + err.Error()}}
	}
	return nil
}

// PrepareScheduleNode prepares a run of a graph Flow that starts at its
// Schedule node, for an occurrence due then. The Schedules worker has
// already raised the Flow's owner for this Flow (schedules.raise).
func (m *Module) PrepareScheduleNode(ctx context.Context, flowID, nodeID, timezone string, due time.Time) (schedules.Starter, int, error) {
	f, err := m.load(ctx, "", flowID)
	if err != nil {
		return nil, 0, errors.New("Flow not found")
	}
	var n *Node
	if f.Kind == KindGraph && f.Graph != nil {
		for i := range f.Graph.Nodes {
			if x := &f.Graph.Nodes[i]; x.ID == nodeID && x.Type == scheduleType && !x.Settings.Disabled {
				n = x
			}
		}
	}
	if n == nil {
		return nil, 0, errors.New("the Flow's Schedule node is gone or turned off")
	}
	p, err := m.planGraph(ctx, f.WorkspaceID, f.ID, f.Name, f.Version, *f.Graph, nil, false)
	if err != nil {
		return nil, 0, fmt.Errorf("Flow %s: %w", f.Name, err)
	}
	if due.IsZero() {
		due = time.Now().UTC()
	}
	p.Trigger, p.Input = n.ID, scheduleItem(timezone, due, time.Now())
	editors := m.editors(ctx, f, p)
	label := "Flow: " + f.Name + " (" + n.Name + ")"
	return func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (string, string, error) {
		owner := ownRole(ctx, u)
		if err := m.subFlowsAllowed(ctx, tx, owner, p); err != nil {
			m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
			return "", "", err
		}
		if err := actions.CheckReviewed(ctx, tx, u, editors); err != nil {
			m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
			return "", "", err
		}
		var j jobs.Job
		var err error
		if !unique {
			j, err = m.enqueueRun(ctx, tx, u, f, p, label)
		} else {
			j, err = m.Jobs.EnqueueTx(ctx, tx, u, "flow.run", "flow-step:"+platform.ID(), label, p)
		}
		if err == nil {
			m.started(ctx, tx, owner, f.ID, j.ID, n.Name)
		}
		return j.ID, "flow:" + j.ID, err
	}, f.Version, nil
}
