package devices

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// What runs on a Windows device now: services, scheduled tasks, processes
// and event logs (docs/WINDOWS.md). Nothing of it is stored.

// LiveChangeInput is one change of what runs on a Windows device.
type LiveChangeInput struct {
	Name    string `json:"name"`
	Action  string `json:"action"`
	Started string `json:"started"`
	// Value is the group of join and leave, and a new account's full name.
	Value string `json:"value"`
	// Secret is a new password. It goes to the device and is not kept.
	Secret string `json:"secret"`
}

// forAdmins reports whether only an administrator reads or changes this:
// a new account, a password or a role is as much as a terminal.
func forAdmins(what string, change bool) bool {
	switch what {
	case agentprotocol.LiveAD:
		return true
	case agentprotocol.LiveUsers, agentprotocol.LiveRoles, agentprotocol.LiveSQL:
		return change
	}
	return false
}

func refuseLive(r *http.Request, what string, change bool) error {
	if forAdmins(what, change) && platform.CurrentUser(r).Role != "admin" {
		return &problem{status: 403, text: "Only administrators do this on a Windows device"}
	}
	return nil
}

// windowsDevice is the Windows device of a request that the caller may
// change and that is not somebody's own.
func (m *Module) windowsDevice(r *http.Request) (Device, error) {
	d, err := m.find(r, "write")
	if err != nil {
		return d, err
	}
	if d.OSFamily != "windows" {
		return d, bad("Only Windows has this")
	}
	if d.Ownership == "personal" {
		return d, clash("This is a personal device: WeManageIt does not show what runs on it")
	}
	return d, nil
}

func (m *Module) serveLive(w http.ResponseWriter, r *http.Request) {
	d, err := m.windowsDevice(r)
	if err != nil {
		answer(w, err)
		return
	}
	v := r.URL.Query()
	q := agentprotocol.LiveQuery{What: r.PathValue("what")}
	if q.What == agentprotocol.LiveEvents {
		q.Log, q.Source, q.Text = clean(v.Get("log"), 200), clean(v.Get("source"), 200), clean(v.Get("text"), 200)
		q.ID, _ = strconv.Atoi(v.Get("id"))
		q.Hours, _ = strconv.Atoi(v.Get("hours"))
		q.Before, _ = strconv.ParseInt(v.Get("before"), 10, 64)
		if q.ID < 0 || q.Hours < 0 || q.Hours > 24*3660 || q.Before < 0 {
			answer(w, bad("The event log cannot be searched like that"))
			return
		}
		for _, l := range strings.Split(v.Get("levels"), ",") {
			if slices.Contains([]string{"critical", "error", "warning", "information"}, l) && !slices.Contains(q.Levels, l) {
				q.Levels = append(q.Levels, l)
			}
		}
	} else if agentprotocol.LiveActions[q.What] == nil {
		platform.Error(w, 404, "Not found")
		return
	} else if q.What == agentprotocol.LiveAD {
		q.Text = clean(v.Get("text"), 200)
	}
	if err := refuseLive(r, q.What, false); err != nil {
		answer(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var out agentprotocol.Live
	if err := m.Ask(ctx, d.ID, agentprotocol.DeviceLiveRead, q, &out); err != nil {
		answer(w, &problem{status: 502, text: err.Error()})
		return
	}
	tidyLive(&out)
	platform.JSON(w, 200, out)
}

func (m *Module) changeLive(w http.ResponseWriter, r *http.Request) {
	d, err := m.windowsDevice(r)
	if err != nil {
		answer(w, err)
		return
	}
	var in LiveChangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	what := r.PathValue("what")
	if in.Name == "" || len(in.Name) > 500 || !slices.Contains(agentprotocol.LiveActions[what], in.Action) {
		answer(w, bad("This cannot be done on a Windows device"))
		return
	}
	if len(in.Value) > 256 || len(in.Secret) > 256 || strings.ContainsFunc(in.Name+in.Value, unicode.IsControl) {
		answer(w, bad("This cannot be done on a Windows device"))
		return
	}
	needs := ""
	switch {
	case (in.Action == "password" || in.Action == "create") && in.Secret == "":
		needs = "a password"
	case (in.Action == "join" || in.Action == "leave") && in.Value == "":
		needs = "a group"
	}
	if needs != "" {
		answer(w, bad("This needs %s", needs))
		return
	}
	if err := refuseLive(r, what, true); err != nil {
		answer(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	err = m.Ask(ctx, d.ID, agentprotocol.DeviceLiveWrite, agentprotocol.LiveChange{What: what, Name: in.Name, Action: in.Action, Started: in.Started, Value: in.Value, Secret: in.Secret}, nil)
	outcome, about := "success", clean(in.Name, 200)
	if in.Value != "" {
		about += " (" + clean(in.Value, 200) + ")"
	}
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "device."+what+"."+in.Action, d.Name+": "+about, outcome)
	if err != nil {
		answer(w, &problem{status: 502, text: err.Error()})
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// tidyLive bounds what a device says before anybody sees it.
func tidyLive(l *agentprotocol.Live) {
	l.Services, _ = cut(l.Services, 2000)
	l.Tasks, _ = cut(l.Tasks, 2000)
	l.Processes, _ = cut(l.Processes, 5000)
	l.Events, _ = cut(l.Events, 200)
	l.Logs, _ = cut(l.Logs, 1000)
	for i := range l.Services {
		s := &l.Services[i]
		s.Name, s.Title, s.Description, s.Account = clean(s.Name, 260), clean(s.Title, 300), clean(s.Description, 1000), clean(s.Account, 200)
		s.State, s.Start = oneOf(s.State, "stopped", "running", "paused", "starting", "stopping", "stopped"), oneOf(s.Start, "manual", "automatic", "delayed", "manual", "disabled")
	}
	for i := range l.Tasks {
		t := &l.Tasks[i]
		t.Path, t.Description, t.Account = clean(t.Path, 500), clean(t.Description, 1000), clean(t.Account, 200)
		t.State, t.LastRun, t.NextRun = oneOf(t.State, "ready", "ready", "running", "queued", "disabled"), when(t.LastRun), when(t.NextRun)
		t.Does, t.When = cleanAll(t.Does, 20, 1000), cleanAll(t.When, 20, 60)
	}
	for i := range l.Processes {
		p := &l.Processes[i]
		p.Name, p.Path, p.Account, p.Started = clean(p.Name, 260), clean(p.Path, 1000), clean(p.Account, 200), when(p.Started)
	}
	for i := range l.Events {
		e := &l.Events[i]
		e.At, e.Source, e.Audit = when(e.At), clean(e.Source, 200), oneOf(e.Audit, "", "success", "failure")
		e.Level = oneOf(e.Level, "information", "critical", "error", "warning", "information", "verbose")
		if len(e.Text) > 8000 {
			e.Text = strings.ToValidUTF8(e.Text[:8000], "")
		}
	}
	l.Logs = cleanAll(l.Logs, 1000, 200)
	tidyExtra(l)
}

func cleanAll(list []string, max, length int) []string {
	out := []string{}
	for _, s := range list {
		if s = clean(s, length); s != "" && len(out) < max {
			out = append(out, s)
		}
	}
	return out
}
