package chatops

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform/tenant"
)

// Suggestions while someone types a command. They are read as the linked
// person, through Core's own API, so nobody is offered a name they may not
// see. Anything that goes wrong is an empty list: the command itself says
// what is wrong when it is sent.

// Ask is a person typing an input of a command.
type Ask struct {
	Event Event
	// Input is the input's name, Text what is typed so far.
	Input, Text string
}

// Choice is one suggestion: what is shown, and what is filled in.
type Choice struct{ Name, Value string }

const (
	maxSuggestions = 25
	// asksMinute is how many keystrokes of one person are answered a minute.
	asksMinute = 120
	// suggestTime is less than the three seconds Discord waits.
	suggestTime = 2200 * time.Millisecond
	// suggestKept is how long a list is used for the next keystrokes.
	suggestKept = 20 * time.Second
)

// suggestions are lists kept for a moment, by person and list.
type suggestions struct {
	mu   sync.Mutex
	list map[string]keptChoices
}

type keptChoices struct {
	list  []Choice
	until time.Time
}

func (k *suggestions) get(now time.Time, key string) ([]Choice, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	x, ok := k.list[key]
	return x.list, ok && now.Before(x.until)
}

func (k *suggestions) put(now time.Time, key string, list []Choice) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.list) >= 2000 {
		k.list = nil
	}
	if k.list == nil {
		k.list = map[string]keptChoices{}
	}
	k.list[key] = keptChoices{list, now.Add(suggestKept)}
}

// enter is the session of a linked, active person in a listed channel; false
// for anyone else. It answers nothing and records nothing.
func (m *Module) enter(ctx context.Context, c Connection, e Event) (*session, bool) {
	s := &session{m: m, c: c, e: e}
	var ok bool
	if s.ch, ok = c.channel(e.ChannelID); !ok {
		return nil, false
	}
	if m.DB.QueryRow(ctx, `SELECT id::text,user_id::text FROM chatops_links WHERE tenant_id=$1 AND connection_id::text=$2 AND chat_user=$3`, tenantOf(ctx), c.ID, e.UserID).Scan(&s.link, &s.uid) != nil {
		return nil, false
	}
	if s.u, ok = m.ActiveUser(ctx, s.uid); !ok {
		return nil, false
	}
	var err error
	s.cfg, err = m.config(ctx)
	return s, err == nil
}

// suggest answers a person typing.
func (m *Module) suggest(ctx context.Context, c Connection, a Ask) []Choice {
	e := a.Event
	if m.events.add(m.now(), "ask:"+digest(c.ID, e.UserID)) > asksMinute {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, suggestTime)
	defer cancel()
	s, ok := m.enter(ctx, c, e)
	if !ok {
		return nil
	}
	kind := ""
	if e.Slash != "" {
		x, known := s.cfg.own(e.Slash)
		i := slices.IndexFunc(x.Inputs, func(in Input) bool { return in.Name == a.Input })
		if !known || c.tenant != tenant.Platform || i < 0 || !x.Inputs[i].live() || s.narrowed(ctx, "/"+x.Name, x.Rules, true) != nil {
			return nil
		}
		kind = x.Inputs[i].Type
	} else {
		if len(e.Words) == 0 {
			return nil
		}
		x, known := specOf(e.Words[0])
		if !known || s.ready(ctx, x) != nil {
			return nil
		}
		for _, in := range discordInputs[x.name] {
			if in.name == a.Input {
				kind = in.list
			}
		}
	}
	list, err := s.choices(ctx, kind, a.Text)
	if err != nil {
		return nil
	}
	return matching(list, a.Text)
}

// matching are the choices that go with what is typed: the ones that begin
// with it first.
func matching(list []Choice, text string) []Choice {
	text = strings.ToLower(strings.TrimSpace(text))
	var first, then []Choice
	for _, x := range list {
		if x.Value == "" || utf8.RuneCountInString(x.Value) > 100 {
			continue
		}
		name := strings.ToLower(x.Name)
		switch {
		case strings.HasPrefix(name, text):
			first = append(first, x)
		case strings.Contains(name, text):
			then = append(then, x)
		}
	}
	first = append(first, then...)
	return first[:min(len(first), maxSuggestions)]
}

// choices are what an input can be, as the person may see it. Lists are kept
// for a moment, because every keystroke asks.
func (s *session) choices(ctx context.Context, kind, text string) ([]Choice, error) {
	if kind == "" {
		return nil, nil
	}
	key := kind
	host := ""
	if kind == "container" {
		// First the servers; a server's containers once it is named.
		if h, _, named := strings.Cut(text, "/"); named {
			host = strings.TrimSpace(h)
			key += ":" + strings.ToLower(host)
		}
	}
	key = strings.Join([]string{s.c.ID, s.ch.ID, s.u.ID, key}, " ")
	if list, ok := s.m.asked.get(s.m.now(), key); ok {
		return list, nil
	}
	list, err := s.listed(ctx, kind, host)
	if err == nil {
		// Names come from everywhere; what chat shows is one line without
		// secrets.
		for i := range list {
			list[i].Name = clip(s.c.scrub(oneLine(list[i].Name)), 100)
		}
		s.m.asked.put(s.m.now(), key, list)
	}
	return list, err
}

func (s *session) listed(ctx context.Context, kind, host string) ([]Choice, error) {
	out := []Choice{}
	named := func(path string) error {
		var list []struct {
			Name string `json:"name"`
		}
		err := s.api(ctx, "GET", path, nil, &list)
		for _, x := range list {
			out = append(out, Choice{x.Name, x.Name})
		}
		return err
	}
	switch kind {
	case "time":
		for _, t := range []string{"15m", "1h", "6h", "1d", "7d"} {
			out = append(out, Choice{t, t})
		}
	case "server", "container", "status":
		list, err := s.servers(ctx)
		if err != nil {
			return nil, err
		}
		if kind == "container" && host != "" {
			x, err := find(list, func(x server) string { return x.Name }, host, "server")
			if err != nil {
				return nil, err
			}
			all, err := s.containers(ctx, x)
			if err != nil {
				return nil, err
			}
			for _, c := range all {
				out = append(out, Choice{x.Name + "/" + c.name, x.Name + "/" + c.name})
			}
			return out, nil
		}
		for _, x := range list {
			name := x.Name
			if kind == "container" {
				if x.Kind == "kubernetes" {
					continue
				}
				name += "/"
			}
			out = append(out, Choice{name, name})
		}
		if kind == "container" && len(out) == 1 {
			return s.listed(ctx, kind, strings.TrimSuffix(out[0].Value, "/"))
		}
		if kind == "status" && s.c.tenant == tenant.Platform && s.m.serves("uptime") {
			_ = named("/api/uptime/monitors")
		}
	case "website":
		err := named("/api/websites/sites")
		return out, err
	case "stack":
		err := named("/api/stacks")
		return out, err
	case "backup":
		err := named("/api/backup-policies")
		return out, err
	case "page":
		if err := named("/api/escalation-policies"); err != nil {
			return nil, err
		}
		_ = named("/api/oncall/schedules")
		seen := map[string]bool{}
		out = slices.DeleteFunc(out, func(x Choice) bool {
			k := strings.ToLower(x.Name)
			was := seen[k]
			seen[k] = true
			return was
		})
	case "project":
		var list []struct {
			Key  string `json:"key"`
			Name string `json:"name"`
		}
		if err := s.api(ctx, "GET", "/api/work/projects", nil, &list); err != nil {
			return nil, err
		}
		for _, x := range list {
			out = append(out, Choice{x.Key + ": " + x.Name, x.Key})
		}
	case "alert":
		list, err := s.openAlerts(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			out = append(out, Choice{fmt.Sprintf("#%d %s: %s", a.ID, a.Level, a.Title), strconv.FormatInt(a.ID, 10)})
		}
	case "incident":
		list, err := s.incidents(ctx)
		if err != nil {
			return nil, err
		}
		for _, x := range list {
			out = append(out, Choice{fmt.Sprintf("INC-%d %s: %s", x.Number, x.State, x.Title), strconv.FormatInt(x.Number, 10)})
		}
	case "approval":
		var list []approval
		if err := s.api(ctx, "GET", "/api/approvals", nil, &list); err != nil {
			return nil, err
		}
		for _, a := range list {
			if a.CanRespond && len(a.ID) >= 8 {
				out = append(out, Choice{a.Title, a.ID[:8]})
			}
		}
	case "run":
		list, err := s.runnables(ctx)
		for _, x := range list {
			out = append(out, Choice{x.Name, x.Name})
		}
		if len(out) == 0 {
			return nil, err
		}
	case "switch":
		v, err := s.switches(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, Choice{"Everything (Kill All)", "all"})
		for _, x := range v.Switches {
			if !x.Stopped {
				out = append(out, Choice{x.Title, x.ID})
			}
		}
	}
	return out, nil
}
