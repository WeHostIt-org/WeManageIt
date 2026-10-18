package uptime

import (
	"encoding/json"
	"testing"
	"time"

	"wemanageit/internal/probe"
)

func TestImportant(t *testing.T) {
	cases := []struct {
		prev, next int
		want       bool
	}{
		{-1, Up, true}, {-1, Down, true}, {Up, Up, false}, {Up, Pending, false}, {Up, Down, true},
		{Pending, Pending, false}, {Pending, Down, true}, {Pending, Up, false}, {Down, Down, false}, {Down, Up, true},
		{Maintenance, Maintenance, false}, {Maintenance, Up, true}, {Maintenance, Down, true}, {Down, Maintenance, true}, {Up, Maintenance, true},
	}
	for _, c := range cases {
		if got := important(c.prev, c.next); got != c.want {
			t.Errorf("%s → %s: important %v, want %v", StatusWord(c.prev), StatusWord(c.next), got, c.want)
		}
	}
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr(t time.Time) *time.Time { return &t }

func TestWindows(t *testing.T) {
	cases := []struct {
		name string
		w    Window
		on   []string
		off  []string
	}{
		{"manual on", Window{Strategy: "manual", Active: true}, []string{"2026-10-18T12:00:00Z"}, nil},
		{"manual off", Window{Strategy: "manual"}, nil, []string{"2026-10-18T12:00:00Z"}},
		{"single", Window{Strategy: "single", Active: true, Starts: ptr(at("2026-10-18T10:00:00Z")), Ends: ptr(at("2026-10-18T11:00:00Z"))},
			[]string{"2026-10-18T10:00:00Z", "2026-10-18T10:59:59Z"}, []string{"2026-10-18T09:59:59Z", "2026-10-18T11:00:00Z"}},
		{"inactive single", Window{Strategy: "single", Starts: ptr(at("2026-10-18T10:00:00Z")), Ends: ptr(at("2026-10-18T11:00:00Z"))},
			nil, []string{"2026-10-18T10:30:00Z"}},
		// Sunday and Wednesday, 23:00–01:00 in Toronto (UTC-4 in October).
		{"weekday across midnight", Window{Strategy: "recurring-weekday", Active: true, Timezone: "America/Toronto", Weekdays: []int{0, 3}, StartTime: "23:00", EndTime: "01:00"},
			[]string{"2026-10-19T03:30:00Z", "2026-10-22T04:59:00Z"}, []string{"2026-10-19T05:00:00Z", "2026-10-20T03:30:00Z"}},
		{"last day of month", Window{Strategy: "recurring-day-of-month", Active: true, Timezone: "UTC", DaysOfMonth: []int{-1}, StartTime: "02:00", EndTime: "03:00"},
			[]string{"2026-10-31T02:30:00Z", "2026-11-30T02:00:00Z"}, []string{"2026-10-30T02:30:00Z"}},
		{"every 3 days", Window{Strategy: "recurring-interval", Active: true, Timezone: "UTC", IntervalDays: 3, Starts: ptr(at("2026-10-01T00:00:00Z")), StartTime: "04:00", EndTime: "05:00"},
			[]string{"2026-10-01T04:10:00Z", "2026-10-04T04:10:00Z", "2026-10-19T04:59:00Z"}, []string{"2026-10-02T04:10:00Z", "2026-10-18T04:10:00Z"}},
		{"cron", Window{Strategy: "cron", Active: true, Timezone: "UTC", Cron: "30 3 * * 1", DurationMinutes: 90},
			[]string{"2026-10-19T03:30:00Z", "2026-10-19T04:59:00Z"}, []string{"2026-10-19T05:00:00Z", "2026-10-20T03:45:00Z"}},
		{"bounded recurring", Window{Strategy: "recurring-weekday", Active: true, Timezone: "UTC", Weekdays: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "00:00", EndTime: "23:59",
			Ends: ptr(at("2026-10-10T00:00:00Z"))}, []string{"2026-10-09T12:00:00Z"}, []string{"2026-10-18T12:00:00Z"}},
	}
	for _, c := range cases {
		for _, s := range c.on {
			if !c.w.On(at(s)) {
				t.Errorf("%s: should be on at %s", c.name, s)
			}
		}
		for _, s := range c.off {
			if c.w.On(at(s)) {
				t.Errorf("%s: should be off at %s", c.name, s)
			}
		}
	}
	bad := []Window{
		{Title: "x", Strategy: "single"},
		{Title: "x", Strategy: "recurring-weekday", Weekdays: []int{7}, StartTime: "01:00", EndTime: "02:00"},
		{Title: "x", Strategy: "recurring-weekday", Weekdays: []int{1}, StartTime: "1:00", EndTime: "02:00"},
		{Title: "x", Strategy: "cron", Cron: "not cron", DurationMinutes: 10},
		{Title: "x", Strategy: "manual", Timezone: "Mars/Olympus"},
		{Title: "", Strategy: "manual"},
	}
	for i, w := range bad {
		if err := w.validate(); err == nil {
			t.Errorf("bad window %d accepted", i)
		}
	}
}

func TestSecrets(t *testing.T) {
	var spec map[string]any
	_ = json.Unmarshal([]byte(`{"url":"https://x","headers":{"X-Key":"k"},"auth":{"method":"basic","username":"u","password":"p"},"body":""}`), &spec)
	secrets := splitSecrets(spec)
	if _, ok := spec["headers"]; ok || spec["auth"].(map[string]any)["password"] != nil || spec["auth"].(map[string]any)["username"] != "u" {
		t.Fatalf("secrets left in the spec: %v", spec)
	}
	if len(secrets) != 2 || secrets["auth.password"] != "p" {
		t.Fatalf("secrets %v (an empty body is no secret)", secrets)
	}
	mergeSecrets(spec, secrets)
	b, _ := json.Marshal(spec)
	var s probe.Spec
	_ = json.Unmarshal(b, &s)
	if s.Auth.Password != "p" || s.Headers["X-Key"] != "k" {
		t.Fatalf("merged %+v", s)
	}
}

func TestContainerState(t *testing.T) {
	rows := []map[string]any{
		{"Id": "abcdef0123456789", "Names": []any{"/web"}, "State": "running", "Status": "Up 3 hours (healthy)"},
		{"Id": "1234567890abcdef", "Names": []any{"/job"}, "State": "exited", "Status": "Exited (137) 2 minutes ago"},
	}
	if s := ContainerState(rows, "web"); !s.Exists || s.State != "running" || s.Health != "healthy" {
		t.Fatalf("web %+v", s)
	}
	if s := ContainerState(rows, "1234567890ab"); !s.Exists || s.ExitCode != 137 {
		t.Fatalf("job by ID %+v", s)
	}
	if s := ContainerState(rows, "gone"); s.Exists {
		t.Fatalf("missing container found: %+v", s)
	}
}

func TestTargetHost(t *testing.T) {
	if h := targetHost(&probe.Spec{URL: "https://Example.org:8443/x"}); h != "example.org:8443" {
		t.Fatal(h)
	}
	if h := targetHost(&probe.Spec{Hostname: "db", Port: 5432}); h != "db:5432" {
		t.Fatal(h)
	}
}

func TestWords(t *testing.T) {
	for d, want := range map[time.Duration]string{90 * time.Second: "90 seconds", time.Minute: "1 minute", 24 * time.Hour: "24 hours", 72 * time.Hour: "3 days"} {
		if got := words(d); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}
