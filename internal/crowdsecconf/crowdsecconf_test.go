package crowdsecconf

import (
	"strings"
	"testing"
)

// TestHubArgsRefuseInjection: only kinds, actions and author/name items
// reach cscli, each its own argument; --force only when confirmed.
func TestHubArgsRefuseInjection(t *testing.T) {
	args, err := HubArgs(Install, "collections", "crowdsecurity/sshd", true)
	if err != nil || strings.Join(args, " ") != "collections install crowdsecurity/sshd" {
		t.Fatalf("install %v %v", args, err)
	}
	args, err = HubArgs(Upgrade, "scenarios", "crowdsecurity/ssh-bf", true)
	if err != nil || strings.Join(args, " ") != "scenarios upgrade crowdsecurity/ssh-bf --force" {
		t.Fatalf("upgrade %v %v", args, err)
	}
	for _, bad := range [][3]string{
		{Install, "collections", "sshd"},
		{Install, "collections", "crowdsecurity/sshd; rm -rf /"},
		{Install, "collections", "-x/sshd"},
		{Install, "collections", "crowdsecurity/../../etc"},
		{Install, "collections", "crowdsecurity/--force"},
		{Install, "bouncers", "crowdsecurity/sshd"},
		{"purge", "collections", "crowdsecurity/sshd"},
		{Install, "collections", "crowdsecurity/ssh d"},
		{Install, "collections", "crowdsecurity/sshd\n"},
	} {
		if _, err := HubArgs(bad[0], bad[1], bad[2], false); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

// TestClassOnlyManagedPaths: fixed names and plain YAML names in fixed
// directories, never a path from elsewhere.
func TestClassOnlyManagedPaths(t *testing.T) {
	for p, want := range map[string]string{"profiles.yaml": ClassProfiles, "local_api_credentials.yaml": ClassCredentials, "acquis.d/wmi-nginx.yaml": ClassAcquisition,
		"notifications/slack.yaml": ClassNotification, "parsers/s02-enrich/my-whitelist.yaml": ClassWhitelist} {
		if got, ok := Class(p); !ok || got != want {
			t.Fatalf("%s: %s %v", p, got, ok)
		}
	}
	for _, bad := range []string{"../etc/passwd", "/etc/crowdsec/profiles.yaml", "acquis.d/../config.yaml", "acquis.d/x/y.yaml", "acquis.d/.hidden.yaml", "acquis.d/x.sh",
		"hub/.index.json", "parsers/s01-parse/x.yaml", "acquis.d/..yaml", "acquis.d/"} {
		if _, ok := Class(bad); ok {
			t.Fatalf("accepted %s", bad)
		}
	}
	if Viewable(ClassCredentials) || Viewable(ClassConfig) || !Viewable(ClassProfiles) || !Sensitive(ClassCredentials) {
		t.Fatal("viewable or sensitive classes")
	}
}

// TestMaskYAML hides secret values, headers and URL paths and tokens, in
// every document, and refuses what is not YAML.
func TestMaskYAML(t *testing.T) {
	in := `type: http
name: slack_default
url: https://hooks.slack.example/services/T000/B000/XXXXXXXXXXXXXXXX
headers:
  Authorization: Bearer abcdef
  X-Other: plain
password: hunter2
api_key: k-123
nested:
  token: t-456
  keep: visible
format: |
  {{ .Alert }}
---
type: email
smtp_host: smtp.example.com
smtp_password: p4ss
auth: &a secretish
again: *a
`
	out, n, err := MaskYAML([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"XXXXXXXX", "abcdef", "hunter2", "k-123", "t-456", "p4ss", "secretish", "/services/"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("leaked %q in\n%s", leaked, out)
		}
	}
	for _, kept := range []string{"https://hooks.slack.example/", "visible", "smtp.example.com", "slack_default", "---"} {
		if !strings.Contains(out, kept) {
			t.Fatalf("lost %q in\n%s", kept, out)
		}
	}
	if n < 7 {
		t.Fatalf("masked %d", n)
	}
	if _, _, err := MaskYAML([]byte("a: [unclosed")); err == nil {
		t.Fatal("accepted invalid YAML")
	}
	if _, _, err := MaskYAML(make([]byte, maxMaskInput+1)); err == nil {
		t.Fatal("accepted a huge file")
	}
	// A deep document does not blow the stack and stays masked below the
	// limit.
	deep := strings.Repeat("[", 100) + strings.Repeat("]", 100)
	if _, _, err := MaskYAML([]byte("a: " + deep)); err != nil {
		t.Fatal(err)
	}
}

// TestRenderTemplates writes YAML through the encoder: hostile input is
// refused, never spliced into the file.
func TestRenderTemplates(t *testing.T) {
	rel, b, err := Render(Template{Kind: TemplateFile, Name: "nginx", Type: "nginx", Paths: []string{"/var/log/nginx/access.log", "/var/log/nginx/*.log"}})
	if err != nil || rel != "acquis.d/wmi-nginx.yaml" {
		t.Fatalf("%s %v", rel, err)
	}
	for _, want := range []string{"source: file", "- /var/log/nginx/access.log", "type: nginx"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("missing %q:\n%s", want, b)
		}
	}
	_, b, err = Render(Template{Kind: TemplateJournald, Name: "ssh", Type: "syslog", Unit: "ssh.service"})
	if err != nil || !strings.Contains(string(b), "_SYSTEMD_UNIT=ssh.service") {
		t.Fatalf("journald %s %v", b, err)
	}
	if rel, b, err := Render(Template{Kind: TemplateRemove, Name: "ssh"}); err != nil || b != nil || rel != "acquis.d/wmi-ssh.yaml" {
		t.Fatal("remove")
	}
	for _, bad := range []Template{
		{Kind: TemplateFile, Name: "x", Type: "nginx", Paths: []string{"/etc/shadow"}},
		{Kind: TemplateFile, Name: "x", Type: "nginx", Paths: []string{"/var/log/../../etc/shadow"}},
		{Kind: TemplateFile, Name: "x", Type: "nginx", Paths: []string{"/var/log/a\nsource: exec"}},
		{Kind: TemplateFile, Name: "../x", Type: "nginx", Paths: []string{"/var/log/a.log"}},
		{Kind: TemplateFile, Name: "x", Type: "nginx\nfoo: bar", Paths: []string{"/var/log/a.log"}},
		{Kind: TemplateJournald, Name: "x", Type: "syslog", Unit: "ssh.service\n_X=1"},
		{Kind: TemplateDocker, Name: "x", Type: "nginx", Containers: []string{"web; rm"}},
		{Kind: "exec", Name: "x", Type: "nginx"},
	} {
		if _, _, err := Render(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if !OwnFile("acquis.d/wmi-nginx.yaml") || OwnFile("acquis.d/nginx.yaml") || OwnFile("acquis.d/wmi-../x.yaml") {
		t.Fatal("own files")
	}
}

// TestStateHash changes with any installed item or file.
func TestStateHash(t *testing.T) {
	hub := []HubState{{Kind: "collections", Name: "a/b", Version: "1.0"}}
	files := map[string]string{"profiles.yaml": "x"}
	h := StateHash(hub, files)
	if h != StateHash(hub, map[string]string{"profiles.yaml": "x"}) {
		t.Fatal("not stable")
	}
	if h == StateHash([]HubState{{Kind: "collections", Name: "a/b", Version: "1.1"}}, files) || h == StateHash(hub, map[string]string{"profiles.yaml": "y"}) ||
		h == StateHash([]HubState{{Kind: "collections", Name: "a/b", Version: "1.0", Tainted: true}}, files) {
		t.Fatal("hash ignores a change")
	}
}
