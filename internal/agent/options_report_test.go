package agent

import (
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// The agent reports the opt-in options it runs with by flag name, never
// their values (paths), for Core's Change Agent Options dialog.
func TestConfigOptions(t *testing.T) {
	if got := agentprotocol.FormatOptions(Config{}.Options()); got != "none" {
		t.Fatalf("no options: %q", got)
	}
	c := Config{HostRoot: "/", Backups: true, MachineBackups: true, Projects: "/var/lib/wemanageit-agent/projects", StackDirs: []string{"/etc/komodo/stacks"}, FileConnector: []string{"nfs"}, Tunnel: true, DockerRestricted: true, Uptime: true}
	got := agentprotocol.FormatOptions(c.Options())
	if got != "host-root,tunnel,file-connector,docker-restricted,projects,stack-dirs,backups,machine-backups,uptime" {
		t.Fatalf("options: %q", got)
	}
	if strings.Contains(got, "/") {
		t.Fatal("a path was reported")
	}
	if parsed, ok := agentprotocol.ParseOptions(got); !ok || len(parsed) != 9 {
		t.Fatalf("Core cannot read %q", got)
	}
}
