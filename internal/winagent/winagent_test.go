package winagent

import (
	"io"
	"slices"
	"strings"
	"testing"
)

func TestFlags(t *testing.T) {
	base := []string{"-core", "https://core.example.org", "-name", "web 01", "-identity", `C:\ProgramData\WeManageIt Agent\identity.json`}
	parse := func(args ...string) Options {
		t.Helper()
		o, err := Parse(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	got := parse("--os-updates", "--backup-commands", "--profile", "workstation", "--share", "none").Flags(base, `C:\`)
	want := append(slices.Clone(base), "-backup-commands", "-backups", "-host-root", `C:\`, "-os-updates", "-profile", "workstation", "-share", "none")
	if !slices.Equal(got, want) {
		t.Fatalf("install flags\n got %q\nwant %q", got, want)
	}
	// Changing options sets exactly the ones given, keeps the profile, what it
	// shares and what the installer does not know, and turns off by name.
	got = parse("--uptime", "--no-backup-commands").Flags(append(got, "-require-signed-tasks"), `C:\`)
	want = append(slices.Clone(base), "-require-signed-tasks", "-profile", "workstation", "-share", "none", "-uptime")
	if !slices.Equal(got, want) {
		t.Fatalf("changed flags\n got %q\nwant %q", got, want)
	}
	if got := parse("--remote-desktop").Flags(nil, `C:\`); !slices.Equal(got, []string{"-tunnel", "-tunnel-ports", "3389"}) {
		t.Fatalf("remote desktop: %q", got)
	}
	if got := parse("--firewall-rules").Flags(nil, `C:\`); !slices.Equal(got, []string{"-firewall-manage", "-host-root", `C:\`}) {
		t.Fatalf("firewall rules: %q", got)
	}
	if got := parse().Flags([]string{"-docker-restricted=false", "-plugin-relay=true", "-terminal"}, `C:\`); !slices.Equal(got, []string{"-plugin-relay"}) {
		t.Fatalf("inline values: %q", got)
	}
}

func TestParseRefuses(t *testing.T) {
	for _, args := range []string{"--core http://core.example.org", "--core https://u:p@core.example.org", "--profile phone", "--share everything", "--builds", "--core https://core.example.org/x", "extra"} {
		if _, err := Parse(strings.Fields(args), io.Discard); err == nil {
			t.Errorf("%s was accepted", args)
		}
	}
}
