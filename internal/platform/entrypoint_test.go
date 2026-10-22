package platform

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// entrypoint runs the server image's entrypoint (scripts/wmi-entrypoint.sh)
// under sh, with id, su-exec, stat, chown and addgroup stubbed on PATH. The
// stubbed su-exec cannot read the files listed in unreadable, and "Core" is a
// script that prints the variables the entrypoint may change and the
// password file it got. It returns that output, the entrypoint's stderr and
// the stubs' log.
func entrypoint(t *testing.T, dir string, env map[string]string, unreadable ...string) (out, stderr, log string) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "wmi-entrypoint.sh"))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	stubs := map[string]string{
		"id":       `case "$1" in -u) echo "${STUB_UID:-0}" ;; -G) echo 10001 ;; *) echo 0 ;; esac`,
		"su-exec":  `shift; if [ "$1" = test ] && [ "$2" = -r ] && grep -qxF -- "$3" "$STUB_UNREADABLE"; then exit 1; fi; exec "$@"`,
		"stat":     `echo 10001`,
		"chown":    `echo "chown $*" >>"$STUB_LOG"`,
		"addgroup": `echo "addgroup $*" >>"$STUB_LOG"`,
		"core": `for v in DATABASE_PASSWORD_FILE MASTER_KEY_FILE TLS_CERT_FILE; do eval "echo $v=\${$v:-}"; done
if [ -n "${DATABASE_PASSWORD_FILE:-}" ] && [ -f "$DATABASE_PASSWORD_FILE" ]; then echo "password=$(cat "$DATABASE_PASSWORD_FILE")"; fi`,
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	list := dir + "/unreadable"
	os.WriteFile(list, []byte(strings.Join(unreadable, "\n")+"\n"), 0o644)
	logFile := dir + "/stub.log"
	os.WriteFile(logFile, nil, 0o644)
	data := dir + "/data"
	os.MkdirAll(data, 0o700)

	var vars []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.EqualFold(k, "PATH"), strings.HasPrefix(k, "DATABASE_"), strings.HasPrefix(k, "TLS_"), strings.HasPrefix(k, "WMI_"),
			strings.HasPrefix(k, "DOCKER_"), k == "MASTER_KEY_FILE", k == "DATA_DIR":
			continue
		}
		vars = append(vars, kv)
	}
	vars = append(vars, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_UNREADABLE="+list, "STUB_LOG="+logFile, "DATA_DIR="+data)
	for k, v := range env {
		vars = append(vars, k+"="+v)
	}
	cmd := exec.Command(sh, script, filepath.Join(bin, "core"))
	cmd.Env = vars
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	if err := cmd.Run(); err != nil {
		t.Fatalf("entrypoint: %v\n%s", err, e.String())
	}
	b, _ := os.ReadFile(logFile)
	return o.String(), e.String(), string(b)
}

func TestEntrypointCopiesUnreadableSecrets(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	password := dir + "/db_password"
	key := dir + "/master.key"
	missing := dir + "/missing.pem"
	os.WriteFile(password, []byte("first-secret\n"), 0o600)
	os.WriteFile(key, []byte("key"), 0o600)
	secrets := dir + "/secrets"
	copied := secrets + "/DATABASE_PASSWORD_FILE"
	env := map[string]string{"WMI_SECRETS_DIR": secrets, "DATABASE_PASSWORD_FILE": password, "MASTER_KEY_FILE": key, "TLS_CERT_FILE": missing}

	// The password file is root's and 0600; the master key wmi can read.
	for i, secret := range []string{"first-secret", "second-secret"} {
		// A restart replaces an earlier copy.
		os.WriteFile(password, []byte(secret+"\n"), 0o600)
		out, stderr, log := entrypoint(t, dir, env, password)
		for _, want := range []string{"DATABASE_PASSWORD_FILE=" + copied, "MASTER_KEY_FILE=" + key, "TLS_CERT_FILE=" + missing, "password=" + secret} {
			if !strings.Contains(out, want+"\n") {
				t.Errorf("run %d: Core got %q, want %q", i, out, want)
			}
		}
		if lines := strings.Count(strings.TrimSpace(stderr), "\n") + 1; lines != 1 || !strings.Contains(stderr, "DATABASE_PASSWORD_FILE") || strings.Contains(stderr, secret) {
			t.Errorf("run %d: stderr %q, want one line naming the variable and not the secret", i, stderr)
		}
		for _, want := range []string{"chown 10001:10001 " + secrets + "\n", "chown 10001:10001 " + copied + "\n"} {
			if !strings.Contains(log, want) {
				t.Errorf("run %d: stubs ran %q, want %q", i, log, want)
			}
		}
		if strings.Contains(log, password) || strings.Contains(log, key) {
			t.Errorf("run %d: the original files were changed: %q", i, log)
		}
		os.Truncate(dir+"/stub.log", 0)
	}
	if b, _ := os.ReadFile(password); string(b) != "second-secret\n" {
		t.Errorf("original password file now %q", b)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{password: 0o600, secrets: os.ModeDir | 0o700, copied: 0o400} {
			if info, err := os.Stat(path); err != nil || info.Mode() != want {
				t.Errorf("%s: mode %v (%v), want %v", path, info.Mode(), err, want)
			}
		}
	}
}

func TestEntrypointLeavesReadableSecrets(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	password := dir + "/db_password"
	os.WriteFile(password, []byte("secret\n"), 0o600)
	secrets := dir + "/secrets"
	for name, env := range map[string]map[string]string{
		"readable":        {},
		"not root":        {"STUB_UID": "10001"},
		"WMI_RUN_AS_ROOT": {"WMI_RUN_AS_ROOT": "true"},
	} {
		env["WMI_SECRETS_DIR"], env["DATABASE_PASSWORD_FILE"] = secrets, password
		var unreadable []string
		if name != "readable" {
			// Unreadable to wmi, but the entrypoint does not switch to wmi.
			unreadable = []string{password}
		}
		out, stderr, _ := entrypoint(t, dir, env, unreadable...)
		if !strings.Contains(out, "DATABASE_PASSWORD_FILE="+password+"\n") || stderr != "" {
			t.Errorf("%s: Core got %q, stderr %q", name, out, stderr)
		}
		if _, err := os.Stat(secrets); err == nil {
			t.Errorf("%s: made %s", name, secrets)
		}
	}
}
