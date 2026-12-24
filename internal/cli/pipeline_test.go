package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPipelineCommands(t *testing.T) {
	sent := map[string]map[string]any{}
	authorized := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		authorized[key] = r.Header.Get("Authorization")
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			var in map[string]any
			if err := json.Unmarshal(b, &in); err != nil {
				t.Error(err)
			}
			sent[key] = in
		}
		answer := map[string]string{
			"POST /api/auth/federation/token":            `{"key":"wmi_short","role":"operator","serviceAccount":"ci","expiresAt":"2026-12-23T10:00:00Z"}`,
			"GET /api/stacks":                            `[{"id":"s1","name":"shop"}]`,
			"GET /api/environments":                      `[{"id":"e1","name":"web-1"}]`,
			"POST /api/changes/freezes":                  `{"id":"f1"}`,
			"GET /api/backup-repositories":               `[{"id":"r1","name":"offsite"}]`,
			"GET /api/backup-snapshots":                  `{"items":[{"id":"n2","snapshot":"bbbbbbbbbb"},{"id":"n1","snapshot":"aaaaaaaaaa"}]}`,
			"POST /api/backup-snapshots/n2/restore-test": `{"id":"j1","state":"pending"}`,
			"POST /api/backup-snapshots/n1/restore-test": `{"id":"j2","state":"pending"}`,
		}[key]
		if answer == "" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(answer))
	}))
	defer srv.Close()
	call := func(env map[string]string, args ...string) (int, string, string) {
		env["WMI_CONFIG"] = filepath.Join(t.TempDir(), "c.json")
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}

	// The key alone is on standard output, and the token nowhere.
	code, out, errs := call(map[string]string{"WMI_URL": srv.URL, "WMI_ID_TOKEN": "job.token.value"}, "ci-token", "--minutes", "10")
	if code != 0 || out != "wmi_short\n" || strings.Contains(errs, "wmi_short") || strings.Contains(errs, "job.token") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if in := sent["POST /api/auth/federation/token"]; in["token"] != "job.token.value" || in["minutes"] != 10.0 || authorized["POST /api/auth/federation/token"] != "" {
		t.Fatalf("exchange %v", in)
	}
	if code, _, errs := call(map[string]string{"WMI_URL": "http://wmi.example.com", "WMI_ID_TOKEN": "x"}, "ci-token"); code == 0 || !strings.Contains(errs, "https") {
		t.Fatalf("a token went over plain http: %d %q", code, errs)
	}
	if code, _, _ := call(map[string]string{"WMI_URL": srv.URL}, "ci-token"); code == 0 {
		t.Fatal("no token, yet no failure")
	}

	env := func() map[string]string { return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"} }
	if code, out, errs := call(env(), "changes", "announce", "Release 4.2", "--stack", "shop", "--server", "web-1", "--minutes", "45"); code != 0 || out != "f1\n" {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	in := sent["POST /api/changes/freezes"]
	schedule, scope := in["schedule"].(map[string]any), in["scope"].(map[string]any)
	from, _ := time.Parse(time.RFC3339, schedule["starts"].(string))
	to, _ := time.Parse(time.RFC3339, schedule["ends"].(string))
	if in["mode"] != "warn" || to.Sub(from) != 45*time.Minute || scope["everything"] != false || scope["stacks"].([]any)[0] != "s1" || scope["servers"].([]any)[0] != "e1" {
		t.Fatalf("announced %v", in)
	}
	if code, _, _ := call(env(), "changes", "announce", "Release 4.2"); code == 0 {
		t.Fatal("an entry about nothing was accepted")
	}

	if code, out, errs := call(env(), "repositories", "test-restore", "offsite", "--server", "web-1", "--path", "/srv", "--detach"); code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if in := sent["POST /api/backup-snapshots/n2/restore-test"]; in["environmentId"] != "e1" || in["paths"].([]any)[0] != "/srv" {
		t.Fatalf("restore test %v", in)
	}
	if code, _, errs := call(env(), "repositories", "test-restore", "offsite", "--snapshot", "aaaaaaaa", "--detach"); code != 0 || sent["POST /api/backup-snapshots/n1/restore-test"] == nil {
		t.Fatalf("%d %q", code, errs)
	}
	if code, _, _ := call(env(), "repositories", "test-restore", "offsite", "--snapshot", "cccccccc", "--detach"); code == 0 {
		t.Fatal("an unknown snapshot was accepted")
	}
}
