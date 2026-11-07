package flows

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Converting n8n's Schedule Trigger, and its older Cron and Interval
// nodes, to the Schedule node (docs/flow-nodes/schedule.md). n8n fires
// in the workflow's time zone; its seconds have no match here, where the
// shortest interval is a minute.

var n8nWeekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func intOf(v any, def int) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%d", &n); err == nil {
			return n
		}
	}
	return def
}

// n8nZone is the workflow's time zone, or UTC with a note.
func n8nZone(c *N8nNode) string {
	if c.Timezone != "" {
		if _, err := time.LoadLocation(c.Timezone); err == nil {
			return c.Timezone
		}
	}
	c.Note("The workflow had no time zone of its own, so the node runs in UTC; check the time zone, as n8n used its instance's.")
	return "UTC"
}

func cronParams(expr string) map[string]any {
	return map[string]any{"repeat": "cron", "expression": expr}
}

// fiveFields drops the seconds field of a six-field n8n cron expression.
func fiveFields(c *N8nNode, expr string) string {
	f := strings.Fields(expr)
	if len(f) == 6 {
		if f[0] != "0" {
			c.Note("Its cron expression %q fired on seconds; it now fires once a minute at most.", expr)
		}
		f = f[1:]
	}
	return strings.Join(f, " ")
}

func hhmm(h, m int) string { return fmt.Sprintf("%02d:%02d", h, m) }

// minutesParams is every n minutes, as hours when it is whole hours.
func minutesParams(n int) map[string]any {
	if n >= 60 && n%60 == 0 {
		return map[string]any{"repeat": "interval", "interval": "hours", "every": n / 60, "minute": 0}
	}
	return map[string]any{"repeat": "interval", "interval": "minutes", "every": max(n, 1)}
}

// scheduleRule converts one rule of a Schedule Trigger.
func scheduleRule(c *N8nNode, r map[string]any) map[string]any {
	minute, hour := intOf(r["triggerAtMinute"], 0), intOf(r["triggerAtHour"], 0)
	switch field, _ := r["field"].(string); field {
	case "seconds":
		c.Note("It ran every %d seconds; it now runs every minute, the shortest interval here.", intOf(r["secondsInterval"], 30))
		return minutesParams(1)
	case "minutes":
		return minutesParams(intOf(r["minutesInterval"], 5))
	case "hours":
		return map[string]any{"repeat": "interval", "interval": "hours", "every": intOf(r["hoursInterval"], 1), "minute": minute}
	case "weeks":
		days := []string{}
		list, _ := r["triggerAtDay"].([]any)
		for _, d := range list {
			if i := intOf(d, -1); i >= 0 && i < 7 && !contains(days, n8nWeekdays[i]) {
				days = append(days, n8nWeekdays[i])
			}
		}
		if len(days) == 0 {
			days = []string{"sun"}
		}
		ordered := []string{}
		for _, d := range n8nWeekdays {
			if contains(days, d) {
				ordered = append(ordered, d)
			}
		}
		if n := intOf(r["weeksInterval"], 1); n > 1 {
			c.Note("It ran every %d weeks; it now runs every week, so add a check if it must skip weeks.", n)
		}
		return map[string]any{"repeat": "interval", "interval": "weeks", "weekdays": ordered, "time": hhmm(hour, minute)}
	case "months":
		return map[string]any{"repeat": "interval", "interval": "months", "every": intOf(r["monthsInterval"], 1),
			"dayOfMonth": intOf(r["triggerAtDayOfMonth"], 1), "time": hhmm(hour, minute)}
	case "cronExpression":
		expr, _ := r["expression"].(string)
		return cronParams(fiveFields(c, expr))
	default: // days, n8n's default
		return map[string]any{"repeat": "interval", "interval": "days", "every": intOf(r["daysInterval"], 1), "time": hhmm(hour, minute)}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// withZone adds the time zone and n8n's missed-run behaviour (skip).
func withZone(c *N8nNode, p map[string]any) map[string]any {
	p["timezone"] = n8nZone(c)
	p["missed"] = "skip"
	return p
}

// moreRules notes the rules after the first, which need their own nodes.
func moreRules(c *N8nNode, rest []map[string]any) {
	if len(rest) == 0 {
		return
	}
	b, _ := json.Marshal(rest)
	c.Note("It had %d rules; this node has the first. Add a Schedule node for each of the others: %s.", len(rest)+1, b)
}

func importScheduleTrigger(c *N8nNode) map[string]any {
	rules := c.List("rule.interval")
	if len(rules) == 0 {
		rules = []map[string]any{{"field": "days"}}
	}
	p := scheduleRule(c, rules[0])
	moreRules(c, rules[1:])
	return withZone(c, p)
}

// cronItem converts one trigger time of the older Cron node.
func cronItem(c *N8nNode, t map[string]any) map[string]any {
	minute, hour := intOf(t["minute"], 0), intOf(t["hour"], 14)
	switch mode, _ := t["mode"].(string); mode {
	case "everyMinute":
		return minutesParams(1)
	case "everyHour":
		return map[string]any{"repeat": "interval", "interval": "hours", "every": 1, "minute": minute}
	case "everyWeek":
		d := intOf(t["weekday"], 1)
		if d < 0 || d > 6 {
			d = 1
		}
		return map[string]any{"repeat": "interval", "interval": "weeks", "weekdays": []string{n8nWeekdays[d]}, "time": hhmm(hour, minute)}
	case "everyMonth":
		return map[string]any{"repeat": "interval", "interval": "months", "every": 1, "dayOfMonth": intOf(t["dayOfMonth"], 1), "time": hhmm(hour, minute)}
	case "everyX":
		n := intOf(t["value"], 2)
		if unit, _ := t["unit"].(string); unit == "hours" {
			return map[string]any{"repeat": "interval", "interval": "hours", "every": n, "minute": 0}
		}
		return minutesParams(n)
	case "custom":
		expr, _ := t["cronExpression"].(string)
		return cronParams(fiveFields(c, expr))
	default: // everyDay
		return map[string]any{"repeat": "interval", "interval": "days", "every": 1, "time": hhmm(hour, minute)}
	}
}

func importCron(c *N8nNode) map[string]any {
	items := c.List("triggerTimes.item")
	if len(items) == 0 {
		items = []map[string]any{{"mode": "everyDay"}}
	}
	p := cronItem(c, items[0])
	moreRules(c, items[1:])
	return withZone(c, p)
}

func importInterval(c *N8nNode) map[string]any {
	n := int(c.Number("interval", 1))
	var p map[string]any
	switch c.String("unit", "seconds") {
	case "hours":
		p = map[string]any{"repeat": "interval", "interval": "hours", "every": max(n, 1), "minute": 0}
	case "minutes":
		p = minutesParams(n)
	default:
		c.Note("It ran every %d seconds; it now runs every minute, the shortest interval here.", n)
		p = minutesParams(1)
	}
	return withZone(c, p)
}
