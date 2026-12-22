package uptime

import (
	"strings"
	"testing"
	"time"
)

// checked makes the fixture's monitors active, last checked ago before the
// page is made.
func checked(d *pageData, ago time.Duration, every int) *pageData {
	at := d.now.Add(-ago)
	for id, mon := range d.monitors {
		mon.Active, mon.IntervalSeconds, mon.State.LastCheck = true, every, &at
		d.monitors[id] = mon
	}
	return d
}

func TestPageFreshness(t *testing.T) {
	now := at("2026-10-18T12:00:00Z")
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	mon := func(active bool, every int, last *time.Time) Monitor {
		return Monitor{Active: active, IntervalSeconds: every, State: State{LastCheck: last}}
	}
	for _, c := range []struct {
		name           string
		monitors       []Monitor
		minutes        int
		last           *time.Time
		watched, stale bool
	}{
		{"no monitors", nil, 10, nil, false, false},
		{"never checked", []Monitor{mon(true, 60, nil)}, 10, nil, true, false},
		{"the newest check counts", []Monitor{mon(true, 60, ago(time.Hour)), mon(true, 60, ago(time.Minute))}, 10, ago(time.Minute), true, false},
		{"older than the setting", []Monitor{mon(true, 60, ago(11*time.Minute))}, 10, ago(11 * time.Minute), true, true},
		{"a longer setting", []Monitor{mon(true, 60, ago(11*time.Minute))}, 30, ago(11 * time.Minute), true, false},
		{"a paused monitor does not count", []Monitor{mon(false, 60, ago(time.Minute)), mon(true, 60, ago(time.Hour))}, 10, ago(time.Hour), true, true},
		{"all paused", []Monitor{mon(false, 60, ago(time.Hour))}, 10, nil, false, false},
		{"checked hourly", []Monitor{mon(true, 3600, ago(90*time.Minute))}, 10, ago(90 * time.Minute), true, false},
		{"checked hourly, two missed", []Monitor{mon(true, 3600, ago(121*time.Minute))}, 10, ago(121 * time.Minute), true, true},
	} {
		all := map[string]Monitor{}
		for i, m := range c.monitors {
			all[string(rune('a'+i))] = m
		}
		last, watched, stale := pageFreshness(all, c.minutes, now)
		if (last == nil) != (c.last == nil) || last != nil && !last.Equal(*c.last) || watched != c.watched || stale != c.stale {
			t.Errorf("%s: %v %v %v", c.name, last, watched, stale)
		}
	}
}

// TestPageShowsLastCheck: a page names the last check apart from the time
// it was made, and says so when its results are out of date, with its own
// template too.
func TestPageShowsLastCheck(t *testing.T) {
	m := &Module{}
	body := func(d *pageData) string {
		t.Helper()
		out, err := m.renderPage(d)
		if err != nil {
			t.Fatal(err)
		}
		return string(out.body)
	}
	const notice = `class="st-stale"`
	fresh := body(checked(pageFixture(), 2*time.Minute, 60))
	for _, want := range []string{
		`<p class="st-checked">Last check <time datetime="2026-10-18T11:58:00Z">18 Oct 2026, 11:58 UTC</time></p>`,
		`<p class="st-updated">Page updated <time datetime="2026-10-18T12:00:00Z">18 Oct 2026, 12:00 UTC</time></p>`,
	} {
		if !strings.Contains(fresh, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(fresh, notice) || strings.Contains(fresh, `data-stale="true"`) {
		t.Error("a current page says it is out of date")
	}
	d := checked(pageFixture(), 2*time.Hour, 60)
	d.staleMinutes = 30
	old := body(d)
	if !strings.Contains(old, notice) || !strings.Contains(old, "These results may be out of date.") || !strings.Contains(old, `data-stale="true"`) {
		t.Error("an out of date page does not say so")
	}
	d = checked(pageFixture(), 2*time.Hour, 60)
	d.staleMinutes = 240
	if strings.Contains(body(d), notice) {
		t.Error("the age in Status settings is not used")
	}
	d = checked(pageFixture(), 2*time.Hour, 60)
	d.page.Template = `<h1>Ours</h1><wmi-groups></wmi-groups>`
	if err := d.parseLayout(); err != nil {
		t.Fatal(err)
	}
	if own := body(d); strings.Count(own, notice) != 1 || !strings.Contains(own, "<h1>Ours</h1>") {
		t.Errorf("a page with its own template does not say it is out of date once: %s", own)
	}
	if never := body(func() *pageData {
		d := checked(pageFixture(), 0, 60)
		for id, mon := range d.monitors {
			mon.State.LastCheck = nil
			d.monitors[id] = mon
		}
		return d
	}()); !strings.Contains(never, "Not checked yet") {
		t.Error("a page never checked does not say so")
	}
}
