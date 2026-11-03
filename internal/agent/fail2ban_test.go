package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// fakeFail2ban answers fail2ban-client commands from a table, recording
// what ran.
func fakeFail2ban(answers map[string]string, ran *[]string) f2bRun {
	return func(_ context.Context, args ...string) (string, int, error) {
		cmd := strings.Join(args, " ")
		*ran = append(*ran, cmd)
		out, ok := answers[cmd]
		if !ok {
			return "Invalid command", 255, nil
		}
		if strings.HasPrefix(out, "!") {
			return out[1:], 255, nil
		}
		return out, 0, nil
	}
}

const f2bStatus = "Status\n|- Number of jail:\t2\n`- Jail list:\tsshd, nginx-http-auth\n"

func f2bJail(failed, total, banned, totalBanned, list string) string {
	return "Status for the jail: x\n|- Filter\n|  |- Currently failed:\t" + failed + "\n|  |- Total failed:\t" + total +
		"\n|  `- Journal matches:\t_SYSTEMD_UNIT=sshd.service + _COMM=sshd\n`- Actions\n   |- Currently banned:\t" + banned +
		"\n   |- Total banned:\t" + totalBanned + "\n   `- Banned IP list:\t" + list + "\n"
}

// TestReadFail2ban reads jails, counters, settings and bans, with ban
// times from Fail2ban 1.x and addresses only from older versions.
func TestReadFail2ban(t *testing.T) {
	var ran []string
	answers := map[string]string{
		"ping":                                  "Server replied: pong\n",
		"version":                               "1.0.2\n",
		"status":                                f2bStatus,
		"status sshd":                           f2bJail("3", "120", "2", "17", "203.0.113.5 2001:db8::1"),
		"get sshd bantime":                      "600\n",
		"get sshd findtime":                     "600\n",
		"get sshd maxretry":                     "5\n",
		"get sshd banip --with-time":            "203.0.113.5 \t2026-11-02 10:00:00 + 600 = 2026-11-02 10:10:00\n2001:db8::1 \t2026-11-02 09:00:00 + -1 = 9999-12-31 23:59:59\n",
		"status nginx-http-auth":                f2bJail("0", "4", "1", "1", "198.51.100.7"),
		"get nginx-http-auth bantime":           "3600\n",
		"get nginx-http-auth findtime":          "!Invalid",
		"get nginx-http-auth maxretry":          "3\n",
		"get nginx-http-auth banip --with-time": "!Invalid command",
	}
	res := readFail2ban(context.Background(), fakeFail2ban(answers, &ran), time.UTC)
	if res.State != agentprotocol.Fail2banOK || res.Version != "1.0.2" || len(res.Jails) != 2 {
		t.Fatalf("status %+v", res)
	}
	sshd := res.Jails[0]
	if sshd.Name != "sshd" || sshd.CurrentFailed != 3 || sshd.TotalFailed != 120 || sshd.CurrentBanned != 2 || sshd.TotalBanned != 17 ||
		*sshd.BanTime != 600 || *sshd.FindTime != 600 || *sshd.MaxRetry != 5 || len(sshd.Bans) != 2 {
		t.Fatalf("sshd %+v", sshd)
	}
	if b := sshd.Bans[0]; b.Address != "203.0.113.5" || !b.BannedAt.Equal(time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)) || !b.EndsAt.Equal(time.Date(2026, 11, 2, 10, 10, 0, 0, time.UTC)) {
		t.Fatalf("ban %+v", b)
	}
	if b := sshd.Bans[1]; b.Address != "2001:db8::1" || b.EndsAt != nil || b.BannedAt == nil {
		t.Fatalf("permanent ban %+v", b)
	}
	nginx := res.Jails[1]
	if nginx.FindTime != nil || *nginx.BanTime != 3600 || len(nginx.Bans) != 1 || nginx.Bans[0].Address != "198.51.100.7" || nginx.Bans[0].BannedAt != nil {
		t.Fatalf("nginx %+v", nginx)
	}
	for _, cmd := range ran {
		if strings.Contains(cmd, "set ") || strings.Contains(cmd, "unban") {
			t.Fatalf("status changed something: %s", cmd)
		}
	}
}

// TestReadFail2banStates reports a stopped Fail2ban and old versions.
func TestReadFail2banStates(t *testing.T) {
	var ran []string
	res := readFail2ban(context.Background(), fakeFail2ban(map[string]string{
		"ping": "!Failed to access socket path: /var/run/fail2ban/fail2ban.sock. Is fail2ban running?",
	}, &ran), time.UTC)
	if res.State != agentprotocol.Fail2banNotRunning || !strings.Contains(res.Message, "Is fail2ban running") {
		t.Fatalf("stopped %+v", res)
	}
	broken := func(context.Context, ...string) (string, int, error) { return "", -1, errors.New("exec: not found") }
	if res := readFail2ban(context.Background(), broken, time.UTC); res.State != agentprotocol.Fail2banError {
		t.Fatalf("broken %+v", res)
	}
	if v := parseFail2banVersion("Fail2Ban v0.11.2\n\nCopyright (c) 2004-2008 Cyril Jaquier"); v != "0.11.2" {
		t.Fatalf("version %q", v)
	}
	if j := parseFail2banJailList("Status\n|- Number of jail:\t0\n`- Jail list:\t\n"); len(j) != 0 {
		t.Fatalf("empty jails %v", j)
	}
	if j := parseFail2banJailList("`- Jail list:\tsshd, bad;jail, a.b@c"); len(j) != 2 {
		t.Fatalf("jail names %v", j)
	}
}

// TestFail2banAction checks the request on the agent and runs only
// fail2ban-client set <jail> banip|unbanip <address>.
func TestFail2banAction(t *testing.T) {
	answers := map[string]string{
		"status":                        f2bStatus,
		"set sshd banip 203.0.113.9":    "1\n",
		"set sshd unbanip 2001:db8::5":  "1\n",
		"set sshd unbanip 203.0.113.10": "!NOK: ('203.0.113.10' is not banned)",
	}
	for _, c := range []struct {
		in      agentprotocol.Fail2banAction
		ok      bool
		message string
		ran     string
	}{
		{agentprotocol.Fail2banAction{Op: "ban", Jail: "sshd", Address: " 203.0.113.9 "}, true, "", "set sshd banip 203.0.113.9"},
		{agentprotocol.Fail2banAction{Op: "unban", Jail: "sshd", Address: "2001:DB8::5"}, true, "", "set sshd unbanip 2001:db8::5"},
		{agentprotocol.Fail2banAction{Op: "unban", Jail: "sshd", Address: "203.0.113.10"}, false, "is not banned", "set sshd unbanip 203.0.113.10"},
		{agentprotocol.Fail2banAction{Op: "ban", Jail: "sshd", Address: "203.0.113.0/24"}, false, "one IPv4", ""},
		{agentprotocol.Fail2banAction{Op: "ban", Jail: "sshd", Address: "1.2.3.4; reboot"}, false, "one IPv4", ""},
		{agentprotocol.Fail2banAction{Op: "ban", Jail: "sshd; reboot", Address: "1.2.3.4"}, false, "Invalid jail", ""},
		{agentprotocol.Fail2banAction{Op: "ban", Jail: "postfix", Address: "1.2.3.4"}, false, "no jail", ""},
		{agentprotocol.Fail2banAction{Op: "reload", Jail: "sshd", Address: "1.2.3.4"}, false, "Unknown", ""},
	} {
		var ran []string
		res := runFail2banAction(context.Background(), fakeFail2ban(answers, &ran), c.in)
		if res.OK != c.ok || !strings.Contains(res.Message, c.message) {
			t.Fatalf("%+v: %+v", c.in, res)
		}
		last := ""
		if len(ran) > 0 && ran[len(ran)-1] != "status" {
			last = ran[len(ran)-1]
		}
		if last != c.ran {
			t.Fatalf("%+v ran %v", c.in, ran)
		}
	}
}

// TestFail2banRunnerWithoutHost says how to enable host access when
// neither the host nor Docker has Fail2ban.
func TestFail2banRunnerWithoutHost(t *testing.T) {
	c := &Client{}
	if run, _, state, message := c.fail2banRunner(context.Background()); run != nil || state != agentprotocol.Fail2banUnavailable || !strings.Contains(message, "-host-root") {
		t.Fatalf("%v %q %q", run == nil, state, message)
	}
	c = &Client{config: Config{HostRoot: t.TempDir()}}
	if run, _, state, _ := c.fail2banRunner(context.Background()); run != nil || state != agentprotocol.Fail2banNotInstalled {
		t.Fatalf("not installed: %q", state)
	}
}
