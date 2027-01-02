package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

func TestWindowsLive(t *testing.T) {
	onWindows(t, "windowslive.ps1")
	c := &Client{goos: "windows", config: Config{HostRoot: `C:\`, Terminal: true}}
	ask := func(c *Client, command string, in any) (agentprotocol.Live, string) {
		t.Helper()
		args, _ := json.Marshal(in)
		body, _ := json.Marshal(agentprotocol.DeviceRequest{Schema: 1, Command: command, Arguments: args})
		res := c.deviceTask(context.Background(), agentprotocol.Task{Kind: agentprotocol.DeviceTask, Body: body})
		var out agentprotocol.Live
		if res.Data != nil {
			if err := json.Unmarshal(res.Data, &out); err != nil {
				t.Fatal(err)
			}
		}
		return out, res.Message
	}
	read := func(q agentprotocol.LiveQuery) agentprotocol.Live {
		t.Helper()
		out, problem := ask(c, agentprotocol.DeviceLiveRead, q)
		if problem != "" {
			t.Fatalf("%+v: %s", q, problem)
		}
		return out
	}
	t.Run("lists", func(t *testing.T) {
		if s := read(agentprotocol.LiveQuery{What: "services"}).Services; len(s) != 1 || s[0].State != "running" || s[0].Start != "delayed" || s[0].Account != "printer" {
			t.Fatalf("%+v", s)
		}
		if s := read(agentprotocol.LiveQuery{What: "tasks"}).Tasks; len(s) != 1 || s[0].Path != `\Backups\Nightly` || s[0].State != "ready" || !s[0].Highest || s[0].Does[0] != `robocopy D:\ E:\` || s[0].When[0] != "Daily" || s[0].Result != 2147942402 {
			t.Fatalf("%+v", s)
		}
		p := read(agentprotocol.LiveQuery{What: "processes"}).Processes
		if len(p) != 2 {
			t.Fatalf("%+v", p)
		}
		for _, p := range p {
			if p.PID == 900 && (p.CPU != 100 || p.Account != "ada" || p.Started != "2027-01-01T09:00:00Z") || p.PID == 700 && p.CPU != 0 {
				t.Fatalf("%+v", p)
			}
		}
	})
	t.Run("events", func(t *testing.T) {
		got := read(agentprotocol.LiveQuery{What: "events", Levels: []string{"error", "information"}, Source: "disk", Hours: 2, Before: 1200})
		want := "Event 1 of *[System[(Level=2 or Level=0 or Level=4) and Provider[@Name='disk'] and TimeCreated[timediff(@SystemTime) <= 7200000] and EventRecordID<1200]]"
		if len(got.Events) != 100 || got.Older != 900 || got.Events[0].Text != want || got.Events[0].Audit != "failure" || got.Events[1].Text != "D:; 3" || strings.Join(got.Logs, ",") != "System" {
			t.Fatalf("%d older %d %+v %v", len(got.Events), got.Older, got.Events[:2], got.Logs)
		}
		if got = read(agentprotocol.LiveQuery{What: "events", Text: "EVENT 14"}); len(got.Events) != 11 || got.Searched != 150 || got.Older != 0 {
			t.Fatalf("%d of %d, older %d", len(got.Events), got.Searched, got.Older)
		}
		if got = read(agentprotocol.LiveQuery{What: "events", ID: 4}); len(got.Events) != 0 {
			t.Fatalf("%+v", got)
		}
		if _, problem := ask(c, agentprotocol.DeviceLiveRead, agentprotocol.LiveQuery{What: "events", Source: "a'] or *["}); !strings.Contains(problem, "characters") {
			t.Fatal(problem)
		}
	})
	t.Run("changes", func(t *testing.T) {
		for _, x := range []struct {
			to   agentprotocol.LiveChange
			want string
		}{
			{agentprotocol.LiveChange{What: "services", Name: "Spooler", Action: "restart"}, ""},
			{agentprotocol.LiveChange{What: "services", Name: "WeManageItAgent", Action: "stop"}, "the agent itself"},
			{agentprotocol.LiveChange{What: "services", Name: "Spooler", Action: "delete"}, "not a device command"},
			{agentprotocol.LiveChange{What: "tasks", Name: `\Backups\Nightly`, Action: "run"}, ""},
			{agentprotocol.LiveChange{What: "tasks", Name: `\Backups\Weekly`, Action: "run"}, "no such task"},
			{agentprotocol.LiveChange{What: "processes", Name: "900", Action: "end", Started: "2027-01-01T09:00:00Z"}, ""},
			{agentprotocol.LiveChange{What: "processes", Name: "900", Action: "end", Started: "2027-01-01T10:00:00Z"}, "already ended"},
			{agentprotocol.LiveChange{What: "processes", Name: "700", Action: "end", Started: "2027-01-01T08:00:00Z"}, "cannot run without"},
		} {
			if _, problem := ask(c, agentprotocol.DeviceLiveWrite, x.to); (problem == "") != (x.want == "") || !strings.Contains(problem, x.want) {
				t.Errorf("%+v: %q", x.to, problem)
			}
		}
	})
	t.Run("refusals", func(t *testing.T) {
		reader := &Client{goos: "windows", config: Config{HostRoot: `C:\`}}
		if _, problem := ask(reader, agentprotocol.DeviceLiveWrite, agentprotocol.LiveChange{What: "services", Name: "Spooler", Action: "stop"}); !strings.Contains(problem, "may not change") {
			t.Fatal(problem)
		}
		desk := &Client{goos: "windows", config: Config{HostRoot: `C:\`, Profile: agentprotocol.ProfileWorkstation, Shares: []string{"services"}}}
		if _, problem := ask(desk, agentprotocol.DeviceLiveRead, agentprotocol.LiveQuery{What: "processes"}); !strings.Contains(problem, "somebody does") {
			t.Fatal(problem)
		}
		desk.personal.Store(true)
		if _, problem := ask(desk, agentprotocol.DeviceLiveRead, agentprotocol.LiveQuery{What: "services"}); !strings.Contains(problem, "personal") {
			t.Fatal(problem)
		}
	})
}
