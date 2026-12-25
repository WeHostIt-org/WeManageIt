package remote

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

func testSealer(t *testing.T) *sealer {
	t.Helper()
	v, err := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := newSealer(v.Derive(sealPurpose), v.Derive(chainPurpose))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestChunkSealing: chunks round-trip, and a chunk moved to another
// recording or position, or changed, no longer opens; the chain MAC
// depends on everything before it.
func TestChunkSealing(t *testing.T) {
	s := testSealer(t)
	evs := []event{{ms: 0, kind: kindResize, data: []byte("80x24")}, {ms: 15, kind: kindOutput, data: []byte("hello\r\n")}, {ms: 900, kind: kindInput, data: []byte("ls\r")}}
	plain := encodeEvents(evs)
	sealed, err := s.seal("rec-a", 3, "b", plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hello")) {
		t.Fatal("sealed chunk holds plain text")
	}
	got, err := s.open("rec-a", 3, "b", sealed)
	if err != nil {
		t.Fatal(err)
	}
	back, err := decodeEvents(got)
	if err != nil || len(back) != 3 || string(back[1].data) != "hello\r\n" || back[2].ms != 900 || back[0].kind != kindResize {
		t.Fatalf("decoded %+v %v", back, err)
	}
	if _, err := s.open("rec-b", 3, "b", sealed); err == nil {
		t.Fatal("a chunk opens in another recording")
	}
	if _, err := s.open("rec-a", 4, "b", sealed); err == nil {
		t.Fatal("a chunk opens at another position")
	}
	bad := append([]byte(nil), sealed...)
	bad[len(bad)-1] ^= 1
	if _, err := s.open("rec-a", 3, "b", bad); err == nil {
		t.Fatal("a changed chunk opens")
	}
	m1 := s.link("rec-a", 0, "b", nil, sealed)
	m2 := s.link("rec-a", 1, "b", m1, sealed)
	if bytes.Equal(m2, s.link("rec-a", 1, "b", nil, sealed)) || bytes.Equal(m1, s.link("rec-a", 0, "b", nil, bad)) {
		t.Fatal("the chain MAC ignores the MAC before it or the bytes")
	}
	// Malformed plain chunks are refused, not trusted.
	for _, b := range [][]byte{{0, 'x', 1, 'a'}, {0, 'o', 9, 'a'}, {0xff}} {
		if _, err := decodeEvents(b); err == nil {
			t.Fatalf("decoded malformed %v", b)
		}
	}
}

// TestRecordingMasksSecrets: a Credential's value and a token the secret
// scanner knows never reach a stored chunk, even when cut between two
// events and two flushes; typed input is not stored by default.
func TestRecordingMasksSecrets(t *testing.T) {
	const password = "S3cret-Passw0rd-xyz"
	token := "ghp_" + strings.Repeat("A1b2C3d4E5", 3) + "f6G7h8"
	m := &Module{Now: time.Now}
	rec := &recording{m: m, id: "r", maxBytes: 1 << 20, maxDur: time.Hour, start: time.Now(), wake: make(chan struct{}, 1)}
	rec.Secrets(password)
	stored := []event{}
	write := func(s string) { rec.Output([]byte(s)) }
	write("login ok\r\necho " + password[:7])
	stored = append(stored, rec.take(false)...)
	write(password[7:] + "\r\n")
	write("token=" + token[:10])
	stored = append(stored, rec.take(false)...)
	write(token[10:] + " done\r\n")
	rec.Input([]byte("typed " + password + "\r"))
	stored = append(stored, rec.take(true)...)
	var all []byte
	for _, e := range stored {
		if e.kind == kindInput {
			t.Fatal("input stored although the settings do not record it")
		}
		all = append(all, e.data...)
	}
	text := string(all)
	if strings.Contains(text, password) || strings.Contains(text, token) || strings.Contains(text, token[4:20]) {
		t.Fatalf("a secret reached the recording: %q", text)
	}
	if !strings.Contains(text, "login ok") || !strings.Contains(text, " done") {
		t.Fatalf("output lost: %q", text)
	}
	if len(all) != len("login ok\r\necho "+password+"\r\n"+"token="+token+" done\r\n") {
		t.Fatalf("masking changed the length: %d", len(all))
	}
	// With input recorded, typed input is masked too.
	rec2 := &recording{m: m, id: "r", input: true, maxBytes: 1 << 20, maxDur: time.Hour, start: time.Now(), wake: make(chan struct{}, 1)}
	rec2.Secrets(password)
	rec2.Input([]byte("sudo " + password + "\r"))
	for _, e := range rec2.take(true) {
		if bytes.Contains(e.data, []byte(password)) {
			t.Fatal("typed Credential stored")
		}
	}
}

// TestRecordingLimits: past its size or length a recording stops, and a
// required one ends its session.
func TestRecordingLimits(t *testing.T) {
	now := time.Now()
	m := &Module{Now: func() time.Time { return now }}
	stopped := make(chan string, 1)
	rec := &recording{m: m, id: "r", required: true, maxBytes: 10, maxDur: time.Hour, start: now, wake: make(chan struct{}, 1),
		stop: func(reason string) { stopped <- reason }}
	rec.Output([]byte("12345"))
	rec.Output([]byte("678901"))
	select {
	case reason := <-stopped:
		if !strings.Contains(reason, "size limit") {
			t.Fatalf("reason %q", reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a required recording past its size did not end the session")
	}
	rec.Output([]byte("x"))
	if got := storable(rec.take(true)); len(got) != 1 || string(got[0].data) != "12345" {
		t.Fatalf("kept %+v", got)
	}
	// Not required: the recording stops, the session goes on.
	rec2 := &recording{m: m, id: "r", maxBytes: 1 << 20, maxDur: time.Minute, start: now, wake: make(chan struct{}, 1),
		stop: func(string) { t.Error("an optional recording ended its session") }}
	now = now.Add(2 * time.Minute)
	rec2.Output([]byte("late"))
	time.Sleep(50 * time.Millisecond)
	if rec2.failed == "" || len(storable(rec2.take(true))) != 0 {
		t.Fatal("a recording past its length went on")
	}
}

// storable is what the store keeps of what take let through.
func storable(evs []event) []event {
	var out []event
	for _, e := range evs {
		if !e.watchOnly {
			out = append(out, e)
		}
	}
	return out
}

// TestCastIsInert: replay output is JSON text in asciicast v2; markup in
// a host's output stays a string, and UTF-8 cut between events joins up.
func TestCastIsInert(t *testing.T) {
	var b bytes.Buffer
	cw, err := newCastWriter(&b, map[string]any{"version": 2, "width": 80, "height": 24, "title": "<b>x</b>"}, false)
	if err != nil {
		t.Fatal(err)
	}
	euro := []byte("€")
	for _, e := range []event{
		{ms: 0, kind: kindOutput, data: []byte("</script><img src=x onerror=alert(1)>")},
		{ms: 10, kind: kindOutput, data: append([]byte("price "), euro[:2]...)},
		{ms: 20, kind: kindOutput, data: append(euro[2:], '!')},
		{ms: 30, kind: kindInput, data: []byte("secret typed")},
		{ms: 40, kind: kindResize, data: []byte("100x30")},
	} {
		if err := cw.write(e); err != nil {
			t.Fatal(err)
		}
	}
	out := b.String()
	if strings.Contains(out, "<") || strings.Contains(out, "secret typed") {
		t.Fatalf("cast %s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var last []any
	for _, l := range lines {
		if err := json.Unmarshal([]byte(l), new(any)); err != nil {
			t.Fatalf("line %q: %v", l, err)
		}
	}
	_ = json.Unmarshal([]byte(lines[3]), &last)
	if len(lines) != 5 || last[2] != "€!" {
		t.Fatalf("cast lines %q", lines)
	}
}
