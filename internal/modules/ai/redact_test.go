package ai

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"wemanageit/internal/modules/flows/llm"
)

// The redaction rules are tested with the fixtures in testdata/redaction:
// each case is text in, the masked text out, and optionally the rules.
func TestRedactionFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/redaction/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string     `json:"name"`
		Rules    *Redaction `json:"rules"`
		Patterns []string   `json:"patterns"`
		In       string     `json:"in"`
		Out      string     `json:"out"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		rules := defaultRedaction
		if c.Rules != nil {
			rules = *c.Rules
		}
		rules.Patterns = c.Patterns
		r := NewRedactor(rules, nil)
		if got := r.Mask(c.In); got != c.Out {
			t.Errorf("%s:\n got %q\nwant %q", c.Name, got, c.Out)
		}
	}
}

func TestRedactionRoundTrip(t *testing.T) {
	r := NewRedactor(defaultRedaction, nil)
	in := "restart api on web-1.prod.example.com (10.0.0.7), mail admin@example.org, password=topsecret1"
	masked := r.Mask(in)
	for _, leak := range []string{"web-1.prod.example.com", "10.0.0.7", "admin@example.org", "topsecret1"} {
		if strings.Contains(masked, leak) {
			t.Fatalf("%q leaked: %s", leak, masked)
		}
	}
	// A reply naming the placeholders reads with the real names; secrets
	// stay hidden.
	reply := "I will restart api on host-1.example.invalid at ip-1 and tell person-1@example.invalid; the password is [secret-1]."
	want := "I will restart api on web-1.prod.example.com at 10.0.0.7 and tell admin@example.org; the password is [secret-1]."
	if got := r.Restore(reply); got != want {
		t.Fatalf("restore:\n got %q\nwant %q", got, want)
	}
	// Tool arguments are restored too, nested.
	args := r.RestoreValue(map[string]any{"server": "host-1.example.invalid", "list": []any{"ip-1", 3.0}}).(map[string]any)
	if args["server"] != "web-1.prod.example.com" || args["list"].([]any)[0] != "10.0.0.7" {
		t.Fatalf("arguments %v", args)
	}
	// Placeholders are stable across turns through the saved map.
	b, _ := json.Marshal(r)
	var saved Redactor
	_ = json.Unmarshal(b, &saved)
	next := NewRedactor(defaultRedaction, &saved)
	if got := next.Mask("again web-1.prod.example.com and new db.example.net"); got != "again host-1.example.invalid and new host-2.example.invalid" {
		t.Fatalf("next turn %q", got)
	}
	// A placeholder the model made up, or one already restored, is left.
	if got := next.Restore("host-9.example.invalid ip-77"); got != "host-9.example.invalid ip-77" {
		t.Fatalf("unknown placeholders %q", got)
	}
	// Masking placeholders again changes nothing.
	if got := next.Mask("host-1.example.invalid person-1@example.invalid"); got != "host-1.example.invalid person-1@example.invalid" {
		t.Fatalf("placeholders masked again: %q", got)
	}
}

// A secret is masked whole even when the text is cut right through it:
// redaction runs before truncation.
func TestRedactionBeforeTruncation(t *testing.T) {
	r := NewRedactor(defaultRedaction, nil)
	secret := "sk-proj-ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	pad := strings.Repeat("x ", 50)
	text := pad + secret + " tail"
	for cut := len(pad) + 2; cut < len(pad)+len(secret); cut += 7 {
		out, _ := r.MaskThenCut(text, cut)
		if strings.Contains(out, "sk-proj-ABC") || strings.Contains(out, "ABCDEFGH") {
			t.Fatalf("cut at %d leaked part of the secret: %q", cut, out[len(pad):])
		}
	}
	out, cut := r.MaskThenCut(text, 1<<20)
	if cut || !strings.Contains(out, "[token-1]") {
		t.Fatalf("whole text %q", out)
	}
}

// A streamed reply restores a placeholder split between pieces.
func TestRestorerAcrossChunks(t *testing.T) {
	r := NewRedactor(defaultRedaction, nil)
	r.Mask("db.example.net 192.168.1.10 ops@example.com")
	reply := "Check host-1.example.invalid then ip-1, and mail person-1@example.invalid."
	want := "Check db.example.net then 192.168.1.10, and mail ops@example.com."
	for size := 1; size <= 9; size++ {
		s := r.NewRestorer()
		var b strings.Builder
		for i := 0; i < len(reply); i += size {
			end := min(i+size, len(reply))
			b.WriteString(s.Write(reply[i:end]))
		}
		b.WriteString(s.Flush())
		if b.String() != want {
			t.Fatalf("pieces of %d: %q", size, b.String())
		}
		for _, leak := range []string{"host-1", "ip-1", "person-1"} {
			if strings.Contains(b.String(), leak) {
				t.Fatalf("pieces of %d showed a placeholder: %q", size, b.String())
			}
		}
	}
}

// Work is linear: a large hostile text masks quickly, with no regular
// expression that backtracks.
func TestRedactionLargeInput(t *testing.T) {
	r := NewRedactor(Redaction{Secrets: true, Tokens: true, IPs: true, Hostnames: true, Emails: true, Patterns: []string{`(a+)+b`}}, nil)
	text := strings.Repeat("a", 200000) + strings.Repeat("password=x ", 1000) + strings.Repeat("::", 5000)
	if out := r.Mask(text); len(out) == 0 {
		t.Fatal("no output")
	}
}

func TestHereLine(t *testing.T) {
	cases := []struct {
		can  map[string]bool
		want string
	}{
		{map[string]bool{}, "The assistant is not available here"},
		{map[string]bool{"available": true}, "Cannot read, cannot change here"},
		{map[string]bool{"available": true, "read.state": true}, "Can read, cannot change here"},
		{map[string]bool{"available": true, "explain": true, "propose": true}, "Can explain, can propose changes here"},
		{map[string]bool{"available": true, "logs": true, "propose": true, "act": true}, "Can read, can act with approval here"},
	}
	for _, c := range cases {
		if got := hereLine(c.can); got != c.want {
			t.Errorf("%v: %q, want %q", c.can, got, c.want)
		}
	}
}

func TestAlternate(t *testing.T) {
	in := alternate(nil)
	if len(in) != 0 {
		t.Fatal(in)
	}
	var msgs []llm.Message
	for _, m := range [][2]string{{"assistant", "orphan"}, {"user", "a"}, {"user", "b"}, {"assistant", "c"}, {"user", "d"}} {
		msgs = append(msgs, llm.Text(m[0], m[1]))
	}
	got := alternate(msgs)
	// The orphan reply goes, a and b merge, and the last message of the
	// person goes (the new one follows).
	if len(got) != 2 || got[0].Role != "user" || got[1].Role != "assistant" || !strings.Contains(got[0].TextOf(), "b") {
		t.Fatalf("%+v", got)
	}
}
