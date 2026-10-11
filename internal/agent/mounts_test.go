package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func TestParseBackupMount(t *testing.T) {
	for in, want := range map[string]BackupMount{
		"/srv=/host/srv":     {Host: "/srv", Agent: filepath.Clean("/host/srv")},
		`C:\=/host/c:ro`:     {Host: `C:\`, Agent: filepath.Clean("/host/c"), ReadOnly: true},
		"D:/Data=/host/d/":   {Host: "D:/Data", Agent: filepath.Clean("/host/d")},
		"/a=b=/host/odd-dir": {Host: "/a=b", Agent: filepath.Clean("/host/odd-dir")},
	} {
		if got, err := ParseBackupMount(in); err != nil || got != want {
			t.Errorf("%s: %+v %v, want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"/srv", "srv=/host/srv", "/srv=host/srv", "=/host"} {
		if _, err := ParseBackupMount(bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestTranslate(t *testing.T) {
	c := &Client{config: Config{BackupMounts: []BackupMount{
		{Host: "/srv", Agent: "/host/srv"},
		{Host: "/srv/archive", Agent: "/host/archive", ReadOnly: true},
		{Host: `C:\`, Agent: "/host/c"},
		{Host: "D:/Shares/Team", Agent: "/host/team"},
	}}}
	for host, want := range map[string]string{
		"/srv":                      "/host/srv",
		"/srv/app/config.yml":       "/host/srv/app/config.yml",
		"/srv/archive/2025":         "/host/archive/2025",
		`C:\Users\Kim\Documents`:    "/host/c/Users/Kim/Documents",
		"c:/ProgramData/App":        "/host/c/ProgramData/App",
		`d:\shares\team\Plans.docx`: "/host/team/Plans.docx",
	} {
		got, _, err := c.translate(host)
		if err != nil || got != filepath.FromSlash(want) {
			t.Errorf("%s: %q %v, want %q", host, got, err, want)
		}
	}
	if _, m, _ := c.translate("/srv/archive/x"); m == nil || !m.ReadOnly {
		t.Fatal("the most specific mount was not chosen")
	}
	// Nothing outside the mounts is reached, also through dot parts.
	for _, host := range []string{"/etc/passwd", "/srvx/app", "/srv/../etc", `D:\Shares\Other`, "E:/"} {
		if got, _, err := c.translate(host); err == nil {
			t.Errorf("%s reached %s", host, got)
		}
	}
	// Without mounts the agent sees host paths as they are.
	if got, m, err := (&Client{}).translate("/etc"); got != "/etc" || m != nil || err != nil {
		t.Fatal(got, m, err)
	}
}

// TestBackupMounts backs host paths up through mounts and refuses local
// repositories that are read-only or unavailable before restic writes.
func TestBackupMounts(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	host := func(p string) string { return filepath.Join(dir, "host", p) }
	os.MkdirAll(host("srv/app"), 0700)
	os.WriteFile(host("srv/app/config.yml"), []byte("setting: 1"), 0600)
	os.MkdirAll(host("backups"), 0700)
	os.MkdirAll(host("archive"), 0700)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: filepath.Join(dir, "d.sock"),
		Backups: true, Restic: restic, BackupMounts: []BackupMount{
			{Host: "/srv", Agent: host("srv")},
			{Host: "/backups", Agent: host("backups")},
			{Host: "/archive", Agent: host("archive"), ReadOnly: true},
			{Host: "/gone", Agent: host("gone")},
		}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	spec := agentprotocol.Backup{Name: "mounted", Host: "server-01",
		Sources: []agentprotocol.BackupSource{{Name: "files", Kind: "path", Paths: []string{"/srv/app", "/etc"}}},
		Destinations: []agentprotocol.BackupDestination{
			{ID: "a", Name: "local", Repository: "/backups/restic", Password: "p"},
			{ID: "b", Name: "archive", Repository: "/archive/restic", Password: "p"},
			{ID: "c", Name: "gone", Repository: "/gone/restic", Password: "p"},
			{ID: "d", Name: "outside", Repository: "/var/restic", Password: "p"},
		}}
	run := func(action string) string {
		body, _ := json.Marshal(spec)
		var out bytes.Buffer
		if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &out, http.Header{}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	var items []agentprotocol.BackupItem
	json.Unmarshal([]byte(run("resolve")), &items)
	if len(items) != 2 || !items[0].Protected || items[0].Target != "/srv/app" || items[0].Path != host("srv/app") ||
		items[1].Protected || !strings.Contains(items[1].Reason, "-backup-mount") {
		t.Fatalf("resolved %+v", items)
	}
	_, line, _ := strings.Cut(run("run"), agentprotocol.BackupResultMarker)
	var result agentprotocol.BackupResult
	if err := json.Unmarshal([]byte(line), &result); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"local": "succeeded", "archive": "read-only backup mount", "gone": "not available to the agent", "outside": "not under a directory"}
	for _, d := range result.Destinations {
		if d.Status == "succeeded" && want[d.Name] == "succeeded" {
			continue
		}
		if d.Status != "failed" || !strings.Contains(d.Error, want[d.Name]) {
			t.Errorf("%s: %s %q", d.Name, d.Status, d.Error)
		}
	}
	// The local repository was written through its mount, and nothing was
	// written where the read-only mount points.
	if _, err := os.Stat(host("backups/restic/config")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(host("archive")); len(entries) != 0 {
		t.Fatalf("wrote to the read-only mount: %v", entries)
	}
}
