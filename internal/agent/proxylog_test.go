package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func readFixture(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "firewall", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestParseTraefikAccessLines reads Traefik's JSON and common log format
// lines (fixtures written from Traefik's access log documentation) and
// skips its own log lines.
func TestParseTraefikAccessLines(t *testing.T) {
	for _, name := range []string{"traefik-access.json", "traefik-access.clf"} {
		t.Run(name, func(t *testing.T) {
			var got []accessLine
			bad := 0
			for _, line := range strings.Split(strings.TrimSpace(readFixture(t, name)), "\n") {
				a, _, ok := parseAccessLine(line)
				if !ok {
					bad++
					continue
				}
				got = append(got, a)
			}
			if bad != 1 || len(got) < 4 {
				t.Fatalf("parsed %d, unparsed %d", len(got), bad)
			}
			first := got[0]
			if first.Client != "203.0.113.7" || first.Status != 200 || first.Method != "GET" || first.Bytes != 1534 || first.DurationMs != 12 ||
				first.UserAgent != "Mozilla/5.0 (X11; Linux x86_64)" || !strings.HasPrefix(first.Router, "app-router@") {
				t.Fatalf("first %+v", first)
			}
			if u := first.At.UTC(); u.Hour() != 11 || u.Minute() != 58 || u.Second() != 10 {
				t.Fatalf("time %v", first.At)
			}
			if got[1].Status != 401 || got[1].Client != "198.51.100.20" || got[1].Path != "/api/login" {
				t.Fatalf("second %+v", got[1])
			}
			// A time with an offset is kept as UTC.
			if got[2].At.UTC().Hour() != 11 || got[2].Status != 403 {
				t.Fatalf("third %+v", got[2])
			}
			if got[3].Client != "2001:db8::9" || got[3].Status != 429 {
				t.Fatalf("fourth %+v", got[3])
			}
		})
	}
	if _, ok := parseTraefikCLF(`203.0.113.7 - - [01/Dec/2026:11:58:10 +0000] "GET / HTTP/1.1" 200 - "-" "say \"hi\"" 1 "r" "-" 3ms`); !ok {
		t.Fatal("a size of - and escaped quotes should read")
	}
}

// TestProxyAggregate counts per minute and router, keeps the most frequent
// paths without their query string, and lists refused requests.
func TestProxyAggregate(t *testing.T) {
	g := newProxyAgg()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, line := range strings.Split(strings.TrimSpace(readFixture(t, "traefik-access.json")), "\n") {
		if a, _, ok := parseAccessLine(line); ok {
			g.add(a, now)
		}
	}
	var res agentprotocol.ProxyLog
	g.result(&res, 2)
	if res.Lines != 5 || len(res.Minutes) != 3 {
		t.Fatalf("minutes %+v", res.Minutes)
	}
	var total agentprotocol.ProxyMinute
	for _, m := range res.Minutes {
		total.Requests += m.Requests
		total.S2xx += m.S2xx
		total.S4xx += m.S4xx
		total.S5xx += m.S5xx
		total.Denied += m.Denied
		total.AuthFailed += m.AuthFailed
		total.RateLimited += m.RateLimited
	}
	if total.Requests != 5 || total.S2xx != 1 || total.S4xx != 3 || total.S5xx != 1 || total.Denied != 1 || total.AuthFailed != 1 || total.RateLimited != 1 {
		t.Fatalf("totals %+v", total)
	}
	for _, top := range res.Top {
		if strings.Contains(top.Key, "?") || strings.Contains(top.Key, "secret") {
			t.Fatalf("a query string was kept: %+v", top)
		}
	}
	// Three refused, two kept, one counted as dropped.
	if len(res.Events) != 2 || res.Dropped != 1 {
		t.Fatalf("events %+v dropped %d", res.Events, res.Dropped)
	}
}

// TestReadProxyFile reads a file from the end the first time, then only
// new whole lines, starts again after rotation, and refuses links and
// paths outside the allowed places.
func TestReadProxyFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "var", "log", "traefik")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "access.log")
	lines := strings.Split(strings.TrimSpace(readFixture(t, "traefik-access.json")), "\n")
	os.WriteFile(path, []byte(lines[0]+"\n"), 0o644)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	h := proxySources{root: root, now: func() time.Time { return now }}
	res := readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{})
	if res.State != agentprotocol.ProxyOK || res.Lines != 0 || res.Source != "file:/var/log/traefik/access.log" || res.Cursor == "" {
		t.Fatalf("first read %+v", res)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(lines[1] + "\n" + lines[2] + "\n" + `{"partial":`)
	f.Close()
	res = readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{Cursor: res.Cursor})
	if res.Lines != 2 || len(res.Events) != 2 || res.Format != "json" {
		t.Fatalf("second read %+v", res)
	}
	cursor := res.Cursor
	res = readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{Cursor: cursor})
	if res.Lines != 0 {
		t.Fatalf("read again %+v", res)
	}
	// Rotation: a new file (another inode on systems that have them) is
	// read from its start.
	os.Rename(path, path+".1")
	os.WriteFile(path, []byte(lines[3]+"\n"), 0o644)
	res = readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{Cursor: cursor})
	if _, ok := fileInode(mustStat(t, path)); ok && res.Lines != 1 {
		t.Fatalf("after rotation %+v", res)
	}
	// A chosen path must be an allowed one; the agent checks it again.
	for _, p := range []string{"/etc/shadow", "/var/log/../etc/x.log", "var/log/a.log", "/var/log/a.txt", "/var/log/a b.log", "/var/log//a.log"} {
		res = readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{Path: p})
		if res.State != agentprotocol.ProxyError {
			t.Fatalf("path %q accepted: %+v", p, res)
		}
	}
	res = readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{Path: "/var/log/traefik/access.log"})
	if res.State != agentprotocol.ProxyOK {
		t.Fatalf("chosen path %+v", res)
	}
	if err := os.Symlink(path, filepath.Join(dir, "link.log")); err == nil {
		res = readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{Path: "/var/log/traefik/link.log"})
		if res.State != agentprotocol.ProxyNotFound {
			t.Fatalf("a link was read: %+v", res)
		}
	}
	// Nor is one below a directory that is a link, wherever it leads.
	for name, to := range map[string]string{"inside": dir, "outside": t.TempDir()} {
		os.WriteFile(filepath.Join(to, "secret.log"), []byte(lines[0]+"\n"), 0o600)
		at := filepath.Join(h.root, "var", "log", name)
		if os.Symlink(to, at) != nil && (runtime.GOOS != "windows" || exec.Command("cmd", "/c", "mklink", "/J", at, to).Run() != nil) {
			t.Skip("this system makes no links")
		}
		for _, rel := range []string{name + "/secret.log", "traefik/../" + name + "/secret.log"} {
			res = readProxyFile(h, "var/log/"+rel, "", 10)
			if res.State == agentprotocol.ProxyOK || res.Lines != 0 {
				t.Fatalf("read through a link (%s): %+v", rel, res)
			}
		}
	}
	// Without -host-root a chosen file cannot be read.
	res = readProxyLog(context.Background(), proxySources{now: h.now}, agentprotocol.ProxyLogRequest{Path: "/var/log/traefik/access.log"})
	if res.State != agentprotocol.ProxyUnavailable {
		t.Fatalf("no root %+v", res)
	}
}

func mustStat(t *testing.T, p string) os.FileInfo {
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// TestReadProxyContainer reads a Traefik container's output from the
// cursor, notes Pangolin beside it, and says when nothing is found.
func TestReadProxyContainer(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	lines := strings.Split(strings.TrimSpace(readFixture(t, "traefik-access.clf")), "\n")
	var asked []time.Time
	h := proxySources{now: func() time.Time { return now },
		containers: func(context.Context) ([]proxyContainer, error) {
			return []proxyContainer{{ID: "p1", Name: "pangolin", Image: "fosrl/pangolin:1.9"}, {ID: "t1", Name: "traefik", Image: "docker.io/library/traefik:v3.4"}}, nil
		},
		logs: func(_ context.Context, id string, since time.Time, _ int) ([]string, error) {
			if id != "t1" {
				return nil, errors.New("wrong container")
			}
			asked = append(asked, since)
			out := []string{}
			for i, l := range lines {
				ts := now.Add(time.Duration(i+1) * time.Second)
				if ts.After(since) {
					out = append(out, ts.Format(time.RFC3339Nano)+" "+l)
				}
			}
			return out, nil
		}}
	res := readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{})
	if res.State != agentprotocol.ProxyOK || !res.Pangolin || res.Source != "container:traefik" || res.Lines != 4 || res.Unparsed != 1 || res.Format != "clf" {
		t.Fatalf("container read %+v", res)
	}
	if !asked[0].Equal(now) {
		t.Fatalf("first read starts at %v, want now", asked[0])
	}
	res2 := readProxyLog(context.Background(), h, agentprotocol.ProxyLogRequest{Cursor: res.Cursor})
	if res2.Lines != 0 || !asked[1].Equal(now.Add(5*time.Second)) {
		t.Fatalf("second read %+v from %v", res2, asked[1])
	}
	none := readProxyLog(context.Background(), proxySources{now: h.now, containers: func(context.Context) ([]proxyContainer, error) { return nil, nil }}, agentprotocol.ProxyLogRequest{})
	if none.State != agentprotocol.ProxyNotFound {
		t.Fatalf("nothing found %+v", none)
	}
	if !imageIs("ghcr.io/x/traefik@sha256:abc", "traefik") || imageIs("traefik-forward-auth:2", "traefik") || !imageIs("traefik", "traefik") {
		t.Fatal("imageIs")
	}
}

// TestValidProxyLogPath accepts only clean log paths in the usual places.
func TestValidProxyLogPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/var/log/traefik/access.log": true, "/opt/pangolin/config/traefik/logs/access.json": true, "/srv/proxy/a-b_c.log": true,
		"/etc/passwd": false, "/var/log/../../etc/shadow.log": false, "/var/log/./a.log": false, "/var/log/a.log/": false,
		"/var/log/$(id).log": false, "/var/log/a;b.log": false, "/var/log/": false, "/var/log/.log": true, "": false, "/opt/x.log\n": false,
	} {
		if agentprotocol.ValidProxyLogPath(p) != want {
			t.Errorf("%q: want %v", p, want)
		}
	}
}

func FuzzParseAccessLine(f *testing.F) {
	for _, name := range []string{"traefik-access.json", "traefik-access.clf"} {
		for _, l := range strings.Split(readFixture(f, name), "\n") {
			f.Add(l)
		}
	}
	f.Fuzz(func(t *testing.T, line string) {
		a, _, ok := parseAccessLine(line)
		if ok && (a.Status < 100 || a.Status > 999) {
			t.Fatalf("status %d", a.Status)
		}
		g := newProxyAgg()
		if ok {
			g.add(a, time.Unix(0, 0))
		}
		var res agentprotocol.ProxyLog
		g.result(&res, 1)
	})
}

func FuzzValidProxyLogPath(f *testing.F) {
	for _, s := range []string{"/var/log/traefik/access.log", "/var/log/../x.log", "/opt//a.json"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		if !agentprotocol.ValidProxyLogPath(p) {
			return
		}
		if filepath.ToSlash(filepath.Clean(p)) != p || strings.Contains(p, "..") && strings.Contains(p, "/../") {
			t.Fatalf("accepted unclean %q", p)
		}
	})
}
