package sandbox

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	p := Profile{Mode: "process", Network: "allowlist", Hosts: []string{" API.example.org ", "api.example.org", "10.0.0.5:5432"}, ReadPaths: []string{"/srv/data/"}, WritePaths: []string{"/srv/out"}, Runtime: "runsc", User: "1000"}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Hosts, []string{"10.0.0.5:5432", "api.example.org"}) || p.ReadPaths[0] != "/srv/data" || p.Runtime != "" || p.User != "" {
		t.Fatalf("normalized %+v", p)
	}
	none := Profile{Network: "none", MemoryMB: 5}
	if err := none.Normalize(); err != nil || none.Active() || !reflect.DeepEqual(none, Profile{}) {
		t.Fatalf("no mode clears the profile: %+v %v", none, err)
	}
	for _, bad := range []Profile{
		{Mode: "vm"},
		{Mode: "process", Network: "allowlist"},
		{Mode: "process", Network: "allowlist", Hosts: []string{"*.example.org"}},
		{Mode: "process", Network: "allowlist", Hosts: []string{"https://example.org"}},
		{Mode: "process", ReadPaths: []string{"relative/path"}},
		{Mode: "process", WritePaths: []string{"/srv/../etc"}},
		{Mode: "process", ReadPaths: []string{"/"}},
		{Mode: "container", WritePaths: []string{"/var/run/docker.sock"}},
		{Mode: "container", Network: "allowlist", Hosts: []string{"example.org"}},
		{Mode: "container", MemoryMB: -1},
		{Mode: "container", Runtime: "Bad Runtime"},
		{Mode: "container", User: "root; rm"},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// Audit 2026-11 C-1: a sandbox never exposes Core's data directory (the
// master key), a folder containing it, or the host's own secrets.
func TestProtectedPaths(t *testing.T) {
	Protect("/srv/wmi/data", "/run/secrets/master.key")
	for _, bad := range []string{"/srv/wmi/data", "/srv/wmi/data/backups", "/srv/wmi", "/srv", "/etc", "/etc/ssh",
		"/var", "/var/run/postgresql", "/run/secrets", "/var/lib/docker/volumes/app-data/_data", "/proc/1", "/root/.ssh"} {
		p := Profile{Mode: "process", ReadPaths: []string{bad}}
		if err := p.Normalize(); err == nil {
			t.Errorf("exposed %s", bad)
		}
		c := Profile{Mode: "container", WritePaths: []string{bad}}
		if err := c.Normalize(); err == nil {
			t.Errorf("container exposed %s", bad)
		}
	}
	for _, ok := range []string{"/srv/wmi/other", "/mnt/media", "/opt/tools", "/srv/data"} {
		p := Profile{Mode: "process", ReadPaths: []string{ok}}
		if err := p.Normalize(); err != nil {
			t.Errorf("refused %s: %v", ok, err)
		}
	}
}

// Full network still never reaches metadata services, and loopback only
// when the WeManageIt API is there.
func TestDeniedHosts(t *testing.T) {
	got := strings.Join(DenoFlags(Profile{Mode: "process", Network: "full"}, "/w", "core:8080", "X"), " ")
	for _, want := range []string{"--allow-net ", "169.254.169.254", "metadata.google.internal", "127.0.0.1", "localhost"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	local := strings.Join(DenoFlags(Profile{Mode: "process", Network: "full"}, "/w", "127.0.0.1:8080", "X"), " ")
	if strings.Contains(local, "127.0.0.1") || strings.Contains(local, "localhost") || !strings.Contains(local, "169.254.169.254") {
		t.Errorf("loopback API host: %s", local)
	}
}

func TestDenoFlags(t *testing.T) {
	env := "WMI_TOKEN"
	// Unsandboxed runs cannot start subprocesses either (audit H3): a
	// subprocess escapes Deno's permissions and reads /proc.
	if got := DenoFlags(Profile{}, "/w", "core:8080", env); !reflect.DeepEqual(got, []string{"--allow-env=WMI_TOKEN", "--allow-net", "--allow-read=/w", "--allow-write=/w"}) {
		t.Fatalf("unsandboxed %v", got)
	}
	p := Profile{Mode: "process", Network: "allowlist", Hosts: []string{"api.example.org"}, ReadPaths: []string{"/data"}, WritePaths: []string{"/out"}, MemoryMB: 256}
	got := strings.Join(DenoFlags(p, "/w", "core:8080", env), " ")
	if got != "--allow-env=WMI_TOKEN --allow-net=api.example.org,core:8080 --allow-read=/w,/data,/out --allow-write=/w,/out --v8-flags=--max-old-space-size=256" {
		t.Fatalf("allowlist %s", got)
	}
	if got = strings.Join(DenoFlags(Profile{Mode: "process", Network: "none"}, "/w", "core", env), " "); strings.Contains(got, "allow-net") || strings.Contains(got, "allow-run") {
		t.Fatalf("no network %s", got)
	}
}

func TestWrap(t *testing.T) {
	p := Profile{Mode: "process", Network: "none", ReadPaths: []string{"/data"}, WritePaths: []string{"/out"}}
	got := Wrap(p, "/work/run", map[string]bool{"/opt/deno": false, "/cache": true}, []string{"/opt/deno/deno", "run", "main.ts"}, false)
	line := strings.Join(got, " ")
	for _, want := range []string{"bwrap --die-with-parent", "--unshare-net", "--ro-bind-try /usr /usr", "--tmpfs /tmp", "--bind-try /cache /cache", "--ro-bind-try /opt/deno /opt/deno",
		"--ro-bind /data /data", "--bind /out /out", "--bind /work/run /work/run --chdir /work/run -- /opt/deno/deno run main.ts"} {
		if !strings.Contains(line, want) {
			t.Errorf("missing %q in %s", want, line)
		}
	}
	if strings.Contains(line, "--ro-bind-try /etc /etc") {
		t.Error("all of /etc is exposed")
	}
	if line = strings.Join(Wrap(Profile{Mode: "process", Network: "full"}, "/w", nil, []string{"python"}, false), " "); strings.Contains(line, "--unshare-net") {
		t.Errorf("full network unshared: %s", line)
	}
	env := Env([]string{"PATH=/usr/bin", "AWS_SECRET_ACCESS_KEY=x", "LANG=C.UTF-8"}, "/w", []string{"WMI_TOKEN=t"})
	if !reflect.DeepEqual(env, []string{"HOME=/w", "TMPDIR=/tmp", "PATH=/usr/bin", "LANG=C.UTF-8", "WMI_TOKEN=t"}) {
		t.Fatalf("env %v", env)
	}
}

func TestHostConfig(t *testing.T) {
	p := Profile{Mode: "container", Network: "none", MemoryMB: 512, CPUs: 1.5, Pids: 128, ReadOnlyRoot: true, Runtime: "runsc", User: "1000:1000", ReadPaths: []string{"/data"}}
	config, host := map[string]any{}, map[string]any{"Init": true}
	HostConfig(p, config, host, []map[string]any{{"Type": "volume", "Source": "cache", "Target": "/cache"}}, "/work")
	if host["NetworkMode"] != "none" || host["Memory"] != int64(512<<20) || host["NanoCpus"] != int64(1.5e9) || host["PidsLimit"] != 128 || host["Runtime"] != "runsc" ||
		host["ReadonlyRootfs"] != true || config["User"] != "1000:1000" || !reflect.DeepEqual(host["CapDrop"], []string{"ALL"}) || !reflect.DeepEqual(host["SecurityOpt"], []string{"no-new-privileges"}) {
		t.Fatalf("host config %+v %+v", host, config)
	}
	mounts := host["Mounts"].([]map[string]any)
	if len(mounts) != 3 || mounts[1]["Target"] != "/work" || mounts[2]["Source"] != "/data" || mounts[2]["ReadOnly"] != true {
		t.Fatalf("mounts %+v", mounts)
	}
}
