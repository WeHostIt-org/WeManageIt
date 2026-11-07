package flows

import (
	"strings"
	"testing"
)

func importOne(t *testing.T, workflow string) (Node, ImportedNode) {
	t.Helper()
	r, err := ImportN8n([]byte(workflow))
	if err != nil {
		t.Fatal(err)
	}
	return r.Graph.Nodes[0], r.Nodes[0]
}

func TestImportN8nSchedules(t *testing.T) {
	cases := []struct {
		node, settings, want string
		note                 string
	}{
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "minutes", "minutesInterval": 15}]}}}`, `{"timezone": "Europe/London"}`,
			`{"every":15,"interval":"minutes","missed":"skip","repeat":"interval","timezone":"Europe/London"}`, ""},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {}}`, `{"timezone": "Europe/London"}`,
			`{"every":1,"interval":"days","missed":"skip","repeat":"interval","time":"00:00","timezone":"Europe/London"}`, ""},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "hours", "hoursInterval": 4, "triggerAtMinute": 10}]}}}`, `{"timezone": "UTC"}`,
			`{"every":4,"interval":"hours","minute":10,"missed":"skip","repeat":"interval","timezone":"UTC"}`, ""},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "weeks", "triggerAtDay": [5, 1], "triggerAtHour": 9}]}}}`, `{"timezone": "UTC"}`,
			`{"interval":"weeks","missed":"skip","repeat":"interval","time":"09:00","timezone":"UTC","weekdays":["mon","fri"]}`, ""},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "weeks", "weeksInterval": 2, "triggerAtDay": [1]}]}}}`, `{"timezone": "UTC"}`,
			`{"interval":"weeks","missed":"skip","repeat":"interval","time":"00:00","timezone":"UTC","weekdays":["mon"]}`, "every 2 weeks"},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "months", "monthsInterval": 3, "triggerAtDayOfMonth": 15, "triggerAtHour": 6}]}}}`, `{"timezone": "UTC"}`,
			`{"dayOfMonth":15,"every":3,"interval":"months","missed":"skip","repeat":"interval","time":"06:00","timezone":"UTC"}`, ""},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "cronExpression", "expression": "0 */5 8-18 * * 1-5"}]}}}`, `{"timezone": "UTC"}`,
			`{"expression":"*/5 8-18 * * 1-5","missed":"skip","repeat":"cron","timezone":"UTC"}`, ""},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "seconds", "secondsInterval": 30}]}}}`, `{"timezone": "UTC"}`,
			`{"every":1,"interval":"minutes","missed":"skip","repeat":"interval","timezone":"UTC"}`, "every 30 seconds"},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "minutes", "minutesInterval": 120}, {"field": "days"}]}}}`, `{"timezone": "UTC"}`,
			`{"every":2,"interval":"hours","minute":0,"missed":"skip","repeat":"interval","timezone":"UTC"}`, "It had 2 rules"},
		{`{"type": "n8n-nodes-base.scheduleTrigger", "parameters": {"rule": {"interval": [{"field": "minutes", "minutesInterval": 5}]}}}`, `{}`,
			`{"every":5,"interval":"minutes","missed":"skip","repeat":"interval","timezone":"UTC"}`, "no time zone"},
		{`{"type": "n8n-nodes-base.cron", "parameters": {"triggerTimes": {"item": [{"mode": "everyWeek", "weekday": 3, "hour": 7, "minute": 5}]}}}`, `{"timezone": "UTC"}`,
			`{"interval":"weeks","missed":"skip","repeat":"interval","time":"07:05","timezone":"UTC","weekdays":["wed"]}`, ""},
		{`{"type": "n8n-nodes-base.cron", "parameters": {"triggerTimes": {"item": [{"mode": "custom", "cronExpression": "30 0 1 * * *"}]}}}`, `{"timezone": "UTC"}`,
			`{"expression":"0 1 * * *","missed":"skip","repeat":"cron","timezone":"UTC"}`, "fired on seconds"},
		{`{"type": "n8n-nodes-base.cron", "parameters": {}}`, `{"timezone": "UTC"}`,
			`{"every":1,"interval":"days","missed":"skip","repeat":"interval","time":"14:00","timezone":"UTC"}`, ""},
		{`{"type": "n8n-nodes-base.interval", "parameters": {"interval": 2, "unit": "hours"}}`, `{"timezone": "UTC"}`,
			`{"every":2,"interval":"hours","minute":0,"missed":"skip","repeat":"interval","timezone":"UTC"}`, ""},
		{`{"type": "n8n-nodes-base.interval", "parameters": {}}`, `{"timezone": "UTC"}`,
			`{"every":1,"interval":"minutes","missed":"skip","repeat":"interval","timezone":"UTC"}`, "every 1 seconds"},
	}
	for _, c := range cases {
		node := strings.Replace(c.node, "{", `{"name": "Tick", `, 1)
		n, rec := importOne(t, `{"nodes": [`+node+`], "connections": {}, "settings": `+c.settings+`}`)
		if n.Type != scheduleType {
			t.Errorf("%s became %s", c.node, n.Type)
			continue
		}
		if got := jsonString(n.Parameters); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.node, got, c.want)
		}
		notes := strings.Join(rec.Notes, " | ")
		if c.note == "" && notes != "" || c.note != "" && !strings.Contains(notes, c.note) {
			t.Errorf("%s notes %q, want %q", c.node, notes, c.note)
		}
		// Every imported schedule must pass the node's own check.
		var problems []string
		scheduleTrigger{}.Check(&n, func(f string, a ...any) { problems = append(problems, f) })
		if len(problems) > 0 {
			t.Errorf("%s fails the check: %v", c.node, problems)
		}
	}
}
