package secanalytics

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretscan"
)

// TestKnownIndex finds values however a log line writes them, and not a
// line that every key has.
func TestKnownIndex(t *testing.T) {
	const odd = `Wq$7"zK\9mT'4vB&2xL`
	key := "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQ\n", 2) + "k8Zr3Wq7Lt2Xv9Bn4Mc6Hs1Jd5Fg0PyUaEo\nQ2w3E4r5T6y7U8i9O0pAsDfGhJkLzXcVbN\nend1\n-----END PRIVATE KEY-----\n"
	x := indexKnown([]byte("k"), []KnownSecret{{"a", odd}, {"b", key}, {"c", odd}, {"d", "short"}})
	quoted, _ := json.Marshal(map[string]string{"p": odd})
	for _, line := range []string{"got " + odd + " now", string(quoted), "x " + base64.StdEncoding.EncodeToString([]byte(odd))} {
		ms, of, _ := x.find(line)
		if len(ms) != 1 || len(of[0].ids) != 2 {
			t.Errorf("%q: %v", line, ms)
		}
	}
	for _, form := range platform.SecretForms(odd) {
		if ms, _, _ := x.find("a" + form + "b"); len(ms) == 0 {
			t.Errorf("the form %q was missed", form)
		}
	}
	lines := strings.Split(key, "\n")
	if ms, of, _ := x.find("k8Zr3Wq7Lt2Xv9Bn4Mc6Hs1Jd5Fg0PyUaEo"); len(ms) != 1 || of[0].ids[0] != "b" {
		t.Error("a line from the middle of a key was missed")
	}
	for _, line := range []string{lines[0], lines[1], "short", ""} {
		if ms, _, _ := x.find(line); len(ms) != 0 {
			t.Errorf("%q was found", line)
		}
	}
	// The end of a value in Base64 depends on what follows it, so the whole
	// token is masked; around a line of a key nothing is shown.
	for _, tail := range []string{"", "1", "12"} {
		value := odd + tail
		x := indexKnown([]byte("k"), []KnownSecret{{"a", value}})
		for _, after := range []string{"", ":x", "and more"} {
			token := base64.StdEncoding.EncodeToString([]byte(value + after))
			body := "auth " + token + " sent"
			ms, _, _ := x.find(body)
			if len(ms) != 1 || excerptOf(body, ms, ms[0]) != "auth [redacted:inventory] sent" {
				t.Errorf("%q: %v", body, ms)
			}
		}
	}
	rec := func(body string) *Record {
		return &Record{Key: "1", F: map[string]any{"body": body}}
	}
	found := scanLines([]byte("k"), []*Record{rec("ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789 " + strings.Join(lines[2:6], " "))}, true, x)
	if len(found) == 0 {
		t.Fatal("nothing found in a key on one line")
	}
	for _, f := range found {
		if f.excerpt != "[redacted:inventory]" {
			t.Errorf("the rest of the key is shown: %q", f.excerpt)
		}
	}
	if ms, _, _ := (*knownIndex)(nil).find("x"); ms != nil {
		t.Error("nothing found something")
	}
}

// TestInventoryInLogs: off by default, without the pattern search and with
// it, a finding says that it is one of the inventory's and shows neither its
// value nor its name; Secrets is told which one it was.
func TestInventoryInLogs(t *testing.T) {
	f := newFixture(t)
	var lines []LogLine
	f.fakeLogs(&lines)
	const plain, token = "correct horse battery 9 staple", "ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789"
	asked, broken := 0, error(nil)
	told := []LoggedSecret{}
	f.m.Inventory = func(context.Context) ([]KnownSecret, error) {
		asked++
		return []KnownSecret{{"s1", plain}, {"s2", token}}, broken
	}
	f.m.Logged = func(_ context.Context, list []LoggedSecret) error { told = append(told, list...); return nil }
	n := 0
	add := func(body string) {
		n++
		f.mu.Lock()
		lines = append(lines, LogLine{At: f.now.Add(-time.Second), Env: f.envA, Key: string(rune('a' + n)), Body: body, Labels: map[string]string{"container": "api"}})
		f.mu.Unlock()
	}
	scan := func() (all []SecretFinding) {
		t.Helper()
		if err := f.m.ScanSecretsOnce(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.advance(time.Minute)
		f.admin("GET", "/api/secret-scanning/findings?status=all", nil, &all)
		raw, _ := json.Marshal(all)
		for _, v := range []string{plain, token, "s1", "s2"} {
			if strings.Contains(string(raw), v) {
				t.Fatalf("a finding tells %q: %s", v, raw)
			}
		}
		return all
	}
	add("login failed with " + plain + " and password=hunter2hunter")
	if scan(); asked != 0 {
		t.Fatal("the inventory was read while it is off")
	}
	var s SecretSettings
	f.admin("GET", "/api/secret-scanning/settings", nil, &s)
	if s.Inventory {
		t.Fatal("on by default")
	}
	s.Inventory = true
	f.admin("PUT", "/api/secret-scanning/settings", s, &s)
	all := scan()
	if len(all) != 1 || all[0].Kind != secretscan.Inventory || strings.Contains(all[0].Excerpt, "hunter2") || !strings.Contains(all[0].Excerpt, "[redacted:inventory]") {
		t.Fatalf("%+v", all)
	}
	if len(told) != 1 || told[0].ID != "s1" || told[0].Server != f.envA || told[0].Origin != "container api" {
		t.Fatalf("Secrets was told %+v", told)
	}
	f.mu.Lock()
	e := f.raised[len(f.raised)-1]
	f.mu.Unlock()
	if e.Type != alerts.SecuritySecretLeak || e.Level != "critical" || strings.Contains(e.Message, plain) {
		t.Fatalf("%+v", e)
	}
	// With the pattern search the known one is told once, as what it is.
	s.Enabled = true
	f.admin("PUT", "/api/secret-scanning/settings", s, &s)
	add("clone with token " + token)
	if all = scan(); len(all) != 2 || all[0].Kind != secretscan.Inventory {
		t.Fatalf("%+v", all)
	}
	// Masked at ingest it is still recognised.
	s.MaskAtIngest = true
	f.admin("PUT", "/api/secret-scanning/settings", s, &s)
	masked := f.m.MaskLog(f.ctx, "clone with token "+token)
	if strings.Contains(masked, token) {
		t.Fatal(masked)
	}
	add(masked)
	told = nil
	if all = scan(); len(all) != 2 || len(told) != 1 || told[0].ID != "s2" {
		t.Fatalf("%+v %+v", all, told)
	}
	// When the inventory does not open the patterns are still looked for.
	broken = errors.New("no")
	add("password=hunter2hunter")
	if all = scan(); len(all) != 3 || !strings.Contains(f.m.secrets.note, "could not be read") {
		t.Fatalf("%+v %q", all, f.m.secrets.note)
	}
}
