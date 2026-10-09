package containers

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRunArgs(t *testing.T) {
	in := CreateInput{Name: "web", Image: "nginx:1", Restart: "no", Args: []string{
		"--memory=512m", "--cpus", "1.5", "-u", "1000:1000", "--cap-add", "NET_ADMIN", "--cap-add=SYS_TIME", "--read-only",
		"--ulimit", "nofile=1024:2048", "--tmpfs", "/run:size=64m", "--add-host", "db:10.0.0.2", "--health-cmd", "curl -f http://localhost/",
		"--health-interval=30s", "--health-retries", "3", "--log-opt", "max-size=10m", "--log-driver", "json-file", "--gpus", "all",
		"--device", "/dev/fuse", "--sysctl", "net.ipv4.ip_forward=1", "--entrypoint", "/docker-entrypoint.sh", "--init=false",
	}}
	cfg, err := BuildConfig(in)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(cfg)
	var got struct {
		User        string
		Entrypoint  []string
		Healthcheck struct {
			Test     []string
			Interval int64
			Retries  int
		}
		Labels     map[string]string
		HostConfig struct {
			Memory, NanoCpus int64
			CapAdd           []string
			ReadonlyRootfs   bool
			Init             bool
			Ulimits          []struct {
				Name       string
				Soft, Hard int64
			}
			Tmpfs      map[string]string
			ExtraHosts []string
			LogConfig  struct {
				Type   string
				Config map[string]string
			}
			DeviceRequests []struct {
				Count        int
				Capabilities [][]string
			}
			Devices []struct{ PathOnHost, PathInContainer, CgroupPermissions string }
			Sysctls map[string]string
		}
	}
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	h := got.HostConfig
	if h.Memory != 512<<20 || h.NanoCpus != 1_500_000_000 || got.User != "1000:1000" || !reflect.DeepEqual(h.CapAdd, []string{"NET_ADMIN", "SYS_TIME"}) || !h.ReadonlyRootfs || h.Init ||
		len(h.Ulimits) != 1 || h.Ulimits[0].Soft != 1024 || h.Ulimits[0].Hard != 2048 || h.Tmpfs["/run"] != "size=64m" || h.ExtraHosts[0] != "db:10.0.0.2" ||
		!reflect.DeepEqual(got.Healthcheck.Test, []string{"CMD-SHELL", "curl -f http://localhost/"}) || got.Healthcheck.Interval != int64(30*time.Second) || got.Healthcheck.Retries != 3 ||
		h.LogConfig.Type != "json-file" || h.LogConfig.Config["max-size"] != "10m" || h.DeviceRequests[0].Count != -1 || h.Devices[0].PathInContainer != "/dev/fuse" ||
		h.Sysctls["net.ipv4.ip_forward"] != "1" || got.Entrypoint[0] != "/docker-entrypoint.sh" {
		t.Fatalf("translated %s", b)
	}
	var saved []string
	if json.Unmarshal([]byte(got.Labels[argsLabel]), &saved) != nil || !reflect.DeepEqual(saved, in.Args) {
		t.Fatalf("args label %q", got.Labels[argsLabel])
	}

	for args, want := range map[string]string{
		"-e A=1":              "Environment field",
		"--publish 80:80":     "Ports field",
		"--restart always":    "Restart policy field",
		"-v /data:/data":      "Storage field",
		"--rm":                "does not apply",
		"--memory lots":       "use a size",
		"--cpus 0":            "number of CPUs",
		"--made-up 1":         "not a supported",
		"nginx":               "Command",
		"--memory":            "needs a value",
		"--init=maybe":        "true or false",
		"--workdir relative":  "absolute path",
		"--dns not-an-ip":     "IP address",
		"--add-host noip":     "name:ip",
		"--pid other":         "host, private",
		"--ulimit nofile=a:b": "name=soft",
	} {
		_, err := BuildConfig(CreateInput{Name: "web", Image: "nginx:1", Restart: "no", Args: strings.Fields(args)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
}

func TestRunArgsReplacement(t *testing.T) {
	old := &inspection{ID: strings.Repeat("a", 64), Name: "/web", Config: map[string]any{
		"Image": "nginx:1", "Env": []any{"A=1"}, "User": "1000", "Healthcheck": map[string]any{"Test": []any{"CMD-SHELL", "true"}},
		"Labels": map[string]any{argsLabel: `["--user","1000","--health-cmd","true","--memory","256m"]`, buildLabel: "11111111-2222-3333-4444-555555555555"},
	}, HostConfig: map[string]any{"RestartPolicy": map[string]any{"Name": "no"}, "NetworkMode": "bridge", "Memory": 256 << 20, "CpuShares": 512}}
	old.NetworkSettings.Networks = map[string]map[string]any{"bridge": {}}
	in, err := inputFromInspection(old)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in.Args, []string{"--user", "1000", "--health-cmd", "true", "--memory", "256m"}) || in.Build != "11111111-2222-3333-4444-555555555555" || in.Labels[argsLabel] != "" {
		t.Fatalf("read back %+v", in)
	}
	// Unchanged options keep the container's settings, including ones the
	// options do not cover.
	cfg, err := replacementConfig(old, in)
	if err != nil {
		t.Fatal(err)
	}
	host := cfg["HostConfig"].(map[string]any)
	if cfg["User"] != "1000" || fmt.Sprint(host["CpuShares"]) != "512" || cfg["Healthcheck"] == nil {
		t.Fatalf("unchanged %v", cfg)
	}
	// Removing options restores Docker's defaults; new ones apply.
	in.Args = []string{"--cpus", "2"}
	cfg, err = replacementConfig(old, in)
	if err != nil {
		t.Fatal(err)
	}
	host = cfg["HostConfig"].(map[string]any)
	if _, ok := cfg["User"]; ok {
		t.Fatal("removed --user survived")
	}
	if _, ok := cfg["Healthcheck"]; ok {
		t.Fatal("removed --health-cmd survived")
	}
	if _, ok := host["Memory"]; ok || host["NanoCpus"] != int64(2e9) || fmt.Sprint(host["CpuShares"]) != "512" {
		t.Fatalf("host %v", host)
	}
	if labels := cfg["Labels"].(map[string]string); labels[argsLabel] != `["--cpus","2"]` || labels[buildLabel] != in.Build {
		t.Fatalf("labels %v", labels)
	}
}

func TestLogOptions(t *testing.T) {
	o, err := ParseLogOptions(url.Values{"tail": {"200"}, "since": {"2h"}, "stream": {"stderr"}, "q": {"ERR.R"}, "regex": {"true"}, "ignoreCase": {"true"}})
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(o.query())
	if q.Get("tail") != "200" || q.Get("stdout") != "false" || q.Get("stderr") != "true" || q.Get("timestamps") != "true" || q.Get("since") == "" {
		t.Fatalf("docker query %v", q)
	}
	if since := time.Unix(mustInt(q.Get("since")), 0); time.Since(since) < 119*time.Minute || time.Since(since) > 121*time.Minute {
		t.Fatalf("since %v", since)
	}
	lines := []LogLine{{At: "2026-10-08T10:00:02Z", Prefix: "web-1", Text: "an error here"}, {At: "2026-10-08T10:00:01Z", Prefix: "db-1", Text: "Error: first"}, {At: "2026-10-08T10:00:03Z", Prefix: "web-1", Text: "fine"}}
	logs := FormatLogs(lines, o, false)
	if logs.Lines != 3 || logs.Matched != 2 || logs.Logs != "2026-10-08T10:00:01Z db-1 | Error: first\n2026-10-08T10:00:02Z web-1 | an error here\n" {
		t.Fatalf("formatted %+v", logs)
	}
	o.Invert, o.Timestamps = true, false
	if logs = FormatLogs(lines, o, false); logs.Logs != "web-1 | fine\n" {
		t.Fatalf("inverted %q", logs.Logs)
	}
	for _, bad := range []url.Values{{"tail": {"0"}}, {"tail": {"10001"}}, {"since": {"soon"}}, {"stream": {"stdin"}}, {"q": {"("}, "regex": {"true"}}} {
		if _, err := ParseLogOptions(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	// A literal search treats regular expression characters as text.
	o, _ = ParseLogOptions(url.Values{"q": {"a.c"}})
	if logs = FormatLogs([]LogLine{{Text: "abc"}, {Text: "a.c"}}, o, false); logs.Matched != 1 {
		t.Fatalf("literal search %+v", logs)
	}
}

func mustInt(s string) int64 {
	var n int64
	for _, c := range s {
		n = n*10 + int64(c-'0')
	}
	return n
}

func TestMaskEnvironment(t *testing.T) {
	data := map[string]any{"Config": map[string]any{"Env": []any{"PASSWORD=secret", "EMPTY=", "ODD"}}}
	MaskEnvironment(data)
	if got := data["Config"].(map[string]any)["Env"]; !reflect.DeepEqual(got, []any{"PASSWORD=" + Masked, "EMPTY=" + Masked, "ODD"}) {
		t.Fatalf("masked %v", got)
	}
}

func TestDemultiplex(t *testing.T) {
	var stream bytes.Buffer
	frame := func(kind byte, s string) {
		h := make([]byte, 8)
		h[0] = kind
		binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
		stream.Write(h)
		stream.WriteString(s)
	}
	frame(1, "out\n")
	frame(2, "err\n")
	var out bytes.Buffer
	if err := demultiplex(&stream, &out); err != nil || out.String() != "out\nerr\n" {
		t.Fatalf("%q %v", out.String(), err)
	}
	out.Reset()
	if err := demultiplex(strings.NewReader("plain tty output\n"), &out); err != nil || out.String() != "plain tty output\n" {
		t.Fatalf("raw %q %v", out.String(), err)
	}
	for _, c := range []ExecInput{{}, {Command: "ls", Args: []string{"x"}}, {Command: "ls", Workdir: "tmp"}, {Args: []string{"a"}, Shell: true}} {
		if _, err := c.cmd(); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	if cmd, _ := (ExecInput{Command: "echo $HOME", Shell: true}).cmd(); !reflect.DeepEqual(cmd, []string{"/bin/sh", "-c", "echo $HOME"}) {
		t.Fatalf("shell %v", cmd)
	}
}
