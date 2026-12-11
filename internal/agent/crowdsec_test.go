package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// cscli JSON fixtures, in the form cscli 1.6 prints them.
var cscliFixtures = map[string]string{
	"version": "version: v1.6.4-debian-pragmatic-amd64-523164f6\nCodename: alphaga\nBuildDate: 2024-11-21\n",
	"decisions list -o json --limit 0": `[{"id":12,"scenario":"crowdsecurity/ssh-bf","source":{"scope":"Ip","value":"203.0.113.9","ip":"203.0.113.9","cn":"NL","as_name":"Example AS"},
 "decisions":[{"id":101,"origin":"crowdsec","type":"ban","scope":"Ip","value":"203.0.113.9","duration":"3h59m30.5s","scenario":"crowdsecurity/ssh-bf","simulated":false}]},
 {"id":13,"scenario":"manual 'ban' from 'web-1'","source":{"scope":"Range","value":"198.51.100.0/24"},
 "decisions":[{"id":102,"origin":"cscli","type":"ban","scope":"Range","value":"198.51.100.0/24","duration":"23h0m0s","until":"2026-11-03T11:00:00Z","scenario":"manual"}]}]`,
	"alerts list -o json --since 24h --limit 1000": `[{"id":12,"scenario":"crowdsecurity/ssh-bf","events_count":6,"machine_id":"web-1","created_at":"2026-11-02T11:00:00Z",
 "source":{"scope":"Ip","value":"203.0.113.9","ip":"203.0.113.9","cn":"NL","as_name":"Example AS","as_number":"64500"},"decisions":[{"id":101}]}]`,
	"bouncers list -o json": `[{"name":"traefik","ip_address":"10.0.0.5","valid":true,"last_pull":"2026-11-02T11:58:00Z","type":"crowdsec-bouncer-traefik","version":"v1.3","auth_type":"api-key"},
 {"name":"old","ip_address":"","revoked":true,"last_pull":"0001-01-01T00:00:00Z","type":"","version":""}]`,
	"machines list -o json": `[{"machineId":"web-1","ipAddress":"10.0.0.2","isValidated":true,"last_heartbeat":"2026-11-02T11:59:30Z","version":"v1.6.4","auth_type":"password","password":"never-read"}]`,
	"hub list -o json": `{"collections":[{"name":"crowdsecurity/linux","status":"enabled","local_version":"0.2","version":"0.2"},{"name":"crowdsecurity/sshd","status":"enabled,update-available","local_version":"0.3","version":"0.4"}],
 "scenarios":[{"name":"crowdsecurity/ssh-bf","status":"enabled,tainted","local_version":"0.3","version":"0.3"}]}`,
	"allowlists list -o json":           `[{"name":"office","description":"Office networks"}]`,
	"allowlists inspect office -o json": `{"name":"office","description":"Office networks","items":[{"value":"192.0.2.0/24","comment":"HQ","expiration":"0001-01-01T00:00:00Z"}]}`,
	"metrics -o json":                   `{"decisions":{"crowdsecurity/ssh-bf":{"crowdsec":{"ban":1}},"lists:firehol_cruzit_web_attacks":{"lists":{"ban":15000}}}}`,
}

type fakeCscli struct {
	answers map[string]string
	calls   []string
	fail    map[string]int
}

func (f *fakeCscli) run(_ context.Context, args ...string) (string, int, error) {
	key := strings.Join(args, " ")
	f.calls = append(f.calls, key)
	if code, bad := f.fail[key]; bad {
		return "error: something", code, nil
	}
	if out, ok := f.answers[key]; ok {
		return out, 0, nil
	}
	if strings.HasPrefix(key, "bouncers add ") {
		return "0123456789abcdef0123456789abcdef\n", 0, nil
	}
	if strings.HasPrefix(key, "decisions ") || strings.HasPrefix(key, "allowlists ") || strings.HasPrefix(key, "hub ") || strings.HasSuffix(key, " delete") || strings.Contains(key, " delete ") {
		return "ok", 0, nil
	}
	return "unknown command", 1, nil
}

// TestReadCrowdSec reads every part of CrowdSec from cscli's JSON, with
// decision ends from durations and origins kept as text.
func TestReadCrowdSec(t *testing.T) {
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	f := &fakeCscli{answers: cscliFixtures}
	st := readCrowdSec(context.Background(), f.run, now)
	if st.State != agentprotocol.CrowdSecOK || st.Version != "1.6.4" || !st.LAPI {
		t.Fatalf("status %+v", st)
	}
	if len(st.Decisions) != 2 || st.Decisions[0].Origin != "crowdsec" || st.Decisions[0].Country != "NL" || st.Decisions[0].AlertID != 12 {
		t.Fatalf("decisions %+v", st.Decisions)
	}
	if want := now.Add(3*time.Hour + 59*time.Minute + 30*time.Second); st.Decisions[0].Until == nil || !st.Decisions[0].Until.Equal(want) {
		t.Fatalf("until %v, want %v", st.Decisions[0].Until, want)
	}
	if st.Decisions[1].Until == nil || st.Decisions[1].Until.Format(time.RFC3339) != "2026-11-03T11:00:00Z" || st.Decisions[1].Scope != "Range" {
		t.Fatalf("range decision %+v", st.Decisions[1])
	}
	if len(st.Alerts) != 1 || st.Alerts[0].EventsCount != 6 || st.Alerts[0].SourceValue != "203.0.113.9" || st.Alerts[0].Decisions != 1 || st.Alerts[0].ASNumber != "64500" {
		t.Fatalf("alerts %+v", st.Alerts)
	}
	if len(st.Bouncers) != 2 || !st.Bouncers[0].Valid || st.Bouncers[1].Valid || st.Bouncers[1].LastPull != nil || st.Bouncers[0].LastPull == nil {
		t.Fatalf("bouncers %+v", st.Bouncers)
	}
	if len(st.Machines) != 1 || !st.Machines[0].Validated || st.Machines[0].LastHeartbeat == nil {
		t.Fatalf("machines %+v", st.Machines)
	}
	updates, tainted := 0, 0
	for _, h := range st.Hub {
		if h.UpdateAvailable {
			updates++
		}
		if h.Tainted {
			tainted++
		}
	}
	if len(st.Hub) != 3 || updates != 1 || tainted != 1 {
		t.Fatalf("hub %+v", st.Hub)
	}
	if len(st.Allowlist) != 1 || len(st.Allowlist[0].Items) != 1 || st.Allowlist[0].Items[0].Value != "192.0.2.0/24" || st.Allowlist[0].Items[0].Expiration != nil {
		t.Fatalf("allowlists %+v", st.Allowlist)
	}
	if len(st.Counts) != 2 || st.Counts[0].Origin != "lists" || st.Counts[0].Count != 15000 {
		t.Fatalf("counts %+v", st.Counts)
	}
	for _, c := range f.calls {
		for _, verb := range []string{" add", " delete", " remove", "upgrade"} {
			if strings.Contains(c, verb) {
				t.Fatalf("a read ran %q", c)
			}
		}
	}
}

// TestReadCrowdSecStates: no Local API is not running; a machine without
// it lists no bouncers; null decisions are none.
func TestReadCrowdSecStates(t *testing.T) {
	now := time.Now().UTC()
	f := &fakeCscli{answers: cscliFixtures, fail: map[string]int{"decisions list -o json --limit 0": 1}}
	if st := readCrowdSec(context.Background(), f.run, now); st.State != agentprotocol.CrowdSecNotRunning {
		t.Fatalf("no LAPI %+v", st)
	}
	answers := map[string]string{"version": "version: v1.5.5", "decisions list -o json --limit 0": "null"}
	f = &fakeCscli{answers: answers}
	st := readCrowdSec(context.Background(), f.run, now)
	if st.State != agentprotocol.CrowdSecOK || st.Version != "1.5.5" || st.LAPI || len(st.Decisions) != 0 || st.Bouncers == nil {
		t.Fatalf("log processor only %+v", st)
	}
	broken := func(context.Context, ...string) (string, int, error) { return "", -1, errors.New("exec failed") }
	if st := readCrowdSec(context.Background(), broken, now); st.State != agentprotocol.CrowdSecError {
		t.Fatalf("broken %+v", st)
	}
}

// TestCrowdSecActions checks every change and its fixed cscli arguments,
// refusing what is not an address, range or safe name.
func TestCrowdSecActions(t *testing.T) {
	for _, c := range []struct {
		in   agentprotocol.CrowdSecAction
		want string
		err  string
	}{
		{agentprotocol.CrowdSecAction{Op: "ban", Scope: "ip", Value: "::ffff:203.0.113.5", Duration: "4h", Reason: "abuse"}, "decisions add --ip 203.0.113.5 --duration 4h0m0s --type ban --reason abuse", ""},
		{agentprotocol.CrowdSecAction{Op: "ban", Scope: "range", Value: "198.51.100.7/24", Duration: "30m", Type: "captcha"}, "decisions add --range 198.51.100.0/24 --duration 30m0s --type captcha", ""},
		{agentprotocol.CrowdSecAction{Op: "ban", Scope: "country", Value: "NL", Duration: "4h"}, "", "scope"},
		{agentprotocol.CrowdSecAction{Op: "ban", Scope: "ip", Value: "203.0.113.5", Duration: "10s"}, "", "duration"},
		{agentprotocol.CrowdSecAction{Op: "ban", Scope: "ip", Value: "203.0.113.5", Duration: "4h", Reason: "--all"}, "", "reason"},
		{agentprotocol.CrowdSecAction{Op: "ban", Scope: "ip", Value: "203.0.113.5", Duration: "4h", Type: "drop"}, "", "type"},
		{agentprotocol.CrowdSecAction{Op: "unban", Scope: "ip", Value: "203.0.113.5"}, "decisions delete --ip 203.0.113.5", ""},
		{agentprotocol.CrowdSecAction{Op: "unban", DecisionID: 42}, "decisions delete --id 42", ""},
		{agentprotocol.CrowdSecAction{Op: "allowlist-add", Name: "office", Value: "192.0.2.0/24", Comment: "HQ", Duration: "168h"}, "allowlists add office 192.0.2.0/24 -e 168h0m0s -d HQ", ""},
		{agentprotocol.CrowdSecAction{Op: "allowlist-remove", Name: "office", Value: "192.0.2.0/24"}, "allowlists remove office 192.0.2.0/24", ""},
		{agentprotocol.CrowdSecAction{Op: "allowlist-add", Name: "office; rm", Value: "192.0.2.1"}, "", "allowlist name"},
		{agentprotocol.CrowdSecAction{Op: "hub-upgrade"}, "hub upgrade", ""},
		{agentprotocol.CrowdSecAction{Op: "bouncer-delete", Name: "old"}, "bouncers delete old", ""},
		{agentprotocol.CrowdSecAction{Op: "machine-delete", Name: "web-2"}, "machines delete web-2", ""},
		{agentprotocol.CrowdSecAction{Op: "config-edit"}, "", "Unknown"},
	} {
		f := &fakeCscli{answers: map[string]string{}}
		res := runCrowdSecAction(context.Background(), f.run, c.in)
		if c.err != "" {
			if res.OK || !strings.Contains(res.Message, c.err) || len(f.calls) != 0 {
				t.Errorf("%+v: %+v %v", c.in, res, f.calls)
			}
			continue
		}
		if !res.OK || len(f.calls) == 0 || f.calls[len(f.calls)-1] != c.want {
			t.Errorf("%+v: %+v %v", c.in, res, f.calls)
		}
	}
	f := &fakeCscli{answers: map[string]string{}}
	res := runCrowdSecAction(context.Background(), f.run, agentprotocol.CrowdSecAction{Op: "bouncer-add", Name: "nginx"})
	if !res.OK || res.Secret != "0123456789abcdef0123456789abcdef" || res.Output != "" || f.calls[0] != "bouncers add nginx -o raw" {
		t.Fatalf("bouncer add %+v %v", res, f.calls)
	}
	f = &fakeCscli{answers: map[string]string{}, fail: map[string]int{"decisions delete --ip 203.0.113.5": 1}}
	if res := runCrowdSecAction(context.Background(), f.run, agentprotocol.CrowdSecAction{Op: "unban", Scope: "ip", Value: "203.0.113.5"}); res.OK || !strings.Contains(res.Message, "refused") {
		t.Fatalf("refusal %+v", res)
	}
}
