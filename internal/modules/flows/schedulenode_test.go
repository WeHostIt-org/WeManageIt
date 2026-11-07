package flows

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func scheduleNode(params map[string]any) *Node {
	return &Node{ID: "tick", Name: "Tick", Type: scheduleType, Parameters: params}
}

func TestScheduleNodeCron(t *testing.T) {
	cases := []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{}, "0 2 * * *"},
		{map[string]any{"interval": "minutes", "every": 15}, "*/15 * * * *"},
		{map[string]any{"interval": "minutes"}, "* * * * *"},
		{map[string]any{"interval": "hours", "every": 2, "minute": 30}, "30 */2 * * *"},
		{map[string]any{"interval": "days", "every": 3, "time": "06:45"}, "45 6 */3 * *"},
		{map[string]any{"interval": "weeks", "weekdays": []any{"fri", "mon", "wed"}}, "0 2 * * 1,3,5"},
		{map[string]any{"interval": "months", "every": 3, "dayOfMonth": 15}, "0 2 15 */3 *"},
		{map[string]any{"repeat": "cron", "expression": " */5  8-18 * * 1-5 "}, "*/5 8-18 * * 1-5"},
	}
	for _, c := range cases {
		got, err := scheduleCron(scheduleNode(c.params))
		if err != nil || got != c.want {
			t.Errorf("%v: %q %v, want %q", c.params, got, err, c.want)
		}
	}
	for _, bad := range []map[string]any{
		{"interval": "minutes", "every": 60},
		{"interval": "weeks", "every": 2, "weekdays": []any{"mon"}},
		{"interval": "weeks", "weekdays": []any{}},
		{"interval": "days", "time": "25:00"},
		{"interval": "months", "dayOfMonth": 32},
		{"repeat": "cron", "expression": ""},
	} {
		if got, err := scheduleCron(scheduleNode(bad)); err == nil {
			t.Errorf("%v gave %q", bad, got)
		}
	}
}

func TestScheduleNodeCheck(t *testing.T) {
	check := func(params map[string]any) []string {
		var out []string
		scheduleTrigger{}.Check(scheduleNode(params), func(f string, a ...any) { out = append(out, f) })
		return out
	}
	if p := check(map[string]any{"timezone": "Europe/London", "endAt": "2030-01-01T00:00"}); len(p) != 0 {
		t.Errorf("good node: %v", p)
	}
	for _, bad := range []map[string]any{
		{"timezone": "Mars/Olympus"},
		{"repeat": "cron", "expression": "every day"},
		{"endAt": "soon"},
		{"repeat": "sometimes"},
	} {
		if p := check(bad); len(p) == 0 {
			t.Errorf("%v passed the check", bad)
		}
	}
}

func TestScheduleNodeEnd(t *testing.T) {
	n := scheduleNode(map[string]any{"endAt": "2030-06-01T09:30"})
	end, err := scheduleEnd(n, "Europe/London")
	if err != nil || !end.Equal(time.Date(2030, 6, 1, 8, 30, 0, 0, time.UTC)) {
		t.Errorf("local end %v %v", end, err)
	}
	n.Parameters["endAt"] = "2030-06-01T09:30:00Z"
	if end, err := scheduleEnd(n, "Europe/London"); err != nil || end.Hour() != 9 {
		t.Errorf("RFC 3339 end %v %v", end, err)
	}
	n.Parameters["endAt"] = ""
	if end, err := scheduleEnd(n, "UTC"); err != nil || end != nil {
		t.Errorf("no end %v %v", end, err)
	}
}

func TestScheduleNodeItem(t *testing.T) {
	due := time.Date(2030, 1, 7, 7, 0, 0, 0, time.UTC)
	item := scheduleItem("America/New_York", due, due.Add(3*time.Second))
	b, _ := json.Marshal(item)
	for _, want := range []string{`"scheduledFor":"2030-01-07T07:00:00Z"`, `"firedAt":"2030-01-07T07:00:03Z"`, `"hour":2`, `"weekday":"Monday"`,
		`"timezone":"America/New_York"`, `"readable":"Monday 7 January 2030, 02:00"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("item %s lacks %s", b, want)
		}
	}
	if item := scheduleItem("Nowhere/Else", due, due); item["timezone"] != "UTC" {
		t.Errorf("bad zone item %v", item)
	}
}

func TestScheduleNodeManaged(t *testing.T) {
	g := &Graph{Nodes: []Node{
		{ID: "a", Name: "Nightly", Type: scheduleType, Parameters: map[string]any{"timezone": "Europe/London", "endAt": "2030-01-01T00:00", "missed": "once"}},
		{ID: "b", Name: "Off", Type: scheduleType, Parameters: map[string]any{"interval": "hours"}, Settings: NodeSettings{Disabled: true}},
		{ID: "c", Name: "Manual", Type: "trigger.manual"},
	}}
	got, err := managedSchedules(g)
	if err != nil || len(got) != 2 {
		t.Fatalf("managed %+v %v", got, err)
	}
	if a := got[0]; a.NodeID != "a" || a.Expression != "0 2 * * *" || a.Timezone != "Europe/London" || a.MissedPolicy != "once" || !a.Enabled || a.EndsAt == nil {
		t.Errorf("a %+v", a)
	}
	if b := got[1]; b.Enabled || b.Expression != "0 * * * *" || b.Timezone != "UTC" {
		t.Errorf("b %+v", b)
	}
	g.Nodes[0].Parameters["time"] = "noon"
	if _, err := managedSchedules(g); err == nil || !strings.Contains(err.Error(), "Node Nightly") {
		t.Errorf("bad node %v", err)
	}
}
