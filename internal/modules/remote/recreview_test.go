package remote

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tests for the RA2 security review. Each fails on the code before the
// fix it names.

func reviewRec() *recording {
	m := &Module{Now: time.Now}
	return &recording{m: m, id: "r", maxBytes: 1 << 30, maxDur: time.Hour, start: time.Now(), wake: make(chan struct{}, 1)}
}

func storedText(evs []event) string {
	var b bytes.Buffer
	for _, e := range evs {
		if e.kind == kindOutput {
			b.Write(e.data)
		}
	}
	return b.String()
}

// Item 2: what the store writes is cut into chunks well under the read
// limit, so every chunk opens again, however far the store lagged.
func TestChunksStayReadable(t *testing.T) {
	s := testSealer(t)
	rec := reviewRec()
	line := []byte("2026-12-17 10:00:00 INFO request served in 12ms path=/api/x\r\n")
	for rec.pendingBytes < 5<<20 {
		rec.add(kindOutput, bytes.Repeat(line, 500))
	}
	evs := rec.take(false)
	want := len(storedText(evs))
	parts := chunked(evs, chunkPlain)
	if len(parts) < 5 {
		t.Fatalf("%d parts for 5 MiB", len(parts))
	}
	got := 0
	for i, p := range parts {
		plain := encodeEvents(p)
		if len(plain) > chunkPlain {
			t.Fatalf("part %d is %d bytes", i, len(plain))
		}
		sealed, err := s.seal("r", i, "b", plain)
		if err != nil {
			t.Fatal(err)
		}
		back, err := s.open("r", i, "b", sealed)
		if err != nil {
			t.Fatalf("part %d does not open: %v", i, err)
		}
		dec, err := decodeEvents(back)
		if err != nil {
			t.Fatal(err)
		}
		got += len(storedText(dec))
	}
	if got != want {
		t.Fatalf("stored %d of %d bytes", got, want)
	}
	// One event larger than a chunk is cut too.
	big := chunked([]event{{kind: kindOutput, data: bytes.Repeat([]byte("x"), 3*chunkPlain)}}, chunkPlain)
	for _, p := range big {
		if len(encodeEvents(p)) > chunkPlain {
			t.Fatal("a large event makes a chunk over the limit")
		}
	}
}

// Item 1: with typed input recorded, input holds back on its own: output
// goes on, and a hold that nothing follows is let through after a while.
func TestInputHoldDoesNotStallOutput(t *testing.T) {
	now := time.Now()
	rec := reviewRec()
	rec.m.Now = func() time.Time { return now }
	rec.input = true
	rec.add(kindOutput, []byte("Welcome\r\n$ "))
	for _, k := range []string{"c", "a", "t", " ", "b", "i", "g", "\r"} {
		rec.Input([]byte(k))
	}
	line := append(bytes.Repeat([]byte("0123456789abcdef"), 64), '\n')
	for i := 0; i < 300; i++ {
		rec.add(kindOutput, line)
	}
	rec.take(false)
	if rec.pendingBytes > 64<<10 {
		t.Fatalf("output after the first keystroke is held: %d bytes pending", rec.pendingBytes)
	}
	for i := 0; i < 9000 && rec.failed == ""; i++ {
		rec.add(kindOutput, line)
		if i%256 == 0 {
			rec.take(false)
		}
	}
	if rec.failed != "" {
		t.Fatalf("recording failed though the flusher ran: %q", rec.failed)
	}
	// A long line with no space is held no more than maxHold.
	rec2 := reviewRec()
	for i := 0; i < 100; i++ {
		rec2.add(kindOutput, bytes.Repeat([]byte("0123456789abcdef"), 64))
	}
	rec2.take(false)
	if rec2.pendingBytes > maxHold {
		t.Fatalf("%d bytes held", rec2.pendingBytes)
	}
	// The typed input left over goes through once held long enough.
	rec.take(false)
	held := rec.pendingBytes
	now = now.Add(maxHoldAge + time.Second)
	rec.take(false)
	if held == 0 || rec.pendingBytes != 0 {
		t.Fatalf("held %d, then %d", held, rec.pendingBytes)
	}
}

// Item 3: secrets at the scanner's piece boundary, after many matches of
// one pattern, and longer than the hold are masked.
func TestMaskingBoundariesAndLongSecrets(t *testing.T) {
	key := "AKIAABCDEFGHIJKLMNOP"
	rec := reviewRec()
	rec.add(kindOutput, []byte(strings.Repeat("x", 64<<10-10)+" "+key+" tail\r\n"))
	if strings.Contains(storedText(rec.take(true)), key) {
		t.Error("AWS key stored unmasked at a 64 KiB boundary")
	}

	var b strings.Builder
	for i := 0; i < 70; i++ {
		b.WriteString("+----------------------------------------+\r\n")
	}
	secret := "Zq8vN3kLp0Xr7TfY2wHs9JmB4cGd6QaE1uVo5RiK"
	b.WriteString("token " + secret + "\r\n")
	rec = reviewRec()
	rec.add(kindOutput, []byte(b.String()))
	if strings.Contains(storedText(rec.take(true)), secret) {
		t.Error("high-entropy token stored unmasked after 64 separator lines")
	}
	b.Reset()
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&b, "DB%d_PASSWORD=val%04dabcd\r\n", i, i)
	}
	rec = reviewRec()
	rec.add(kindOutput, []byte(b.String()))
	if strings.Contains(storedText(rec.take(true)), "val0069abcd") {
		t.Error("password assignment 70 stored unmasked")
	}

	payload := "eyJ" + strings.Repeat("aGVsbG8gd29ybGQgZm9vIGJhcg", 40)
	jwt := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9." + payload + ".SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	cut := len(jwt) - 100
	rec = reviewRec()
	rec.add(kindOutput, []byte("Authorization header: "+jwt[:cut]))
	first := storedText(rec.take(false))
	rec.add(kindOutput, []byte(jwt[cut:]+"\r\n$ "))
	all := first + storedText(rec.take(true))
	if strings.Contains(all, payload[:200]) || strings.Contains(all, "SflKxwRJSMeKKF2QT4fw") {
		t.Errorf("JWT stored unmasked (%d bytes in the first flush)", len(first))
	}

	pem := "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat("MIIEowIBAAKCAQEAu1SU1LfVLPHCozMxH2Mo4lgOEePzNm0tRgeLezV6ffAt0gunVTLw7onLRnrq0\n", 20) + "-----END RSA PRIVATE KEY-----\n"
	rec = reviewRec()
	rec.add(kindOutput, []byte("$ cat id_rsa\r\n"+pem[:900]))
	first = storedText(rec.take(false))
	rec.add(kindOutput, []byte(pem[900:]+"$ "))
	all = first + storedText(rec.take(true))
	if strings.Contains(all, "MIIEowIBAAKCAQEAu1SU1Lf") {
		t.Error("private key stored unmasked")
	}

	// Short Credential values are masked where they cannot be words.
	rec = reviewRec()
	rec.Secrets("ab1!", "root")
	rec.add(kindOutput, []byte("pass ab1! user root\r\n"))
	got := storedText(rec.take(true))
	if strings.Contains(got, "ab1!") || !strings.Contains(got, "root") {
		t.Errorf("short values: %q", got)
	}
}

// Item 4: a chunk is bound to its session: another person, connection,
// target or start time makes it fail to open and its link differ.
func TestChunksBindTheSession(t *testing.T) {
	s := testSealer(t)
	start := time.Date(2026, 12, 17, 10, 0, 0, 123456000, time.UTC)
	bind := binding("s1", "u1", "c1", "host.example.com", start)
	sealed, err := s.seal("r", 0, bind, encodeEvents([]event{{kind: kindOutput, data: []byte("hi")}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{
		binding("s2", "u1", "c1", "host.example.com", start),
		binding("s1", "u2", "c1", "host.example.com", start),
		binding("s1", "u1", "c2", "host.example.com", start),
		binding("s1", "u1", "c1", "other.example.com", start),
		binding("s1", "u1", "c1", "host.example.com", start.Add(time.Second)),
	} {
		if _, err := s.open("r", 0, other, sealed); err == nil {
			t.Fatalf("opens with %q", other)
		}
		if bytes.Equal(s.link("r", 0, other, nil, sealed), s.link("r", 0, bind, nil, sealed)) {
			t.Fatal("the link ignores the session")
		}
	}
	if _, err := s.open("r", 0, bind, sealed); err != nil {
		t.Fatal(err)
	}
}

// Item 6: watchers get the masked output, not what the terminal printed.
func TestWatchersSeeMaskedOutput(t *testing.T) {
	const password = "S3cret-Passw0rd-xyz"
	rec := reviewRec()
	rec.m.live = map[string]*recording{}
	rec.Secrets(password)
	rec.add(kindOutput, []byte("before "+password+"\r\n"))
	rec.take(true)
	f, err := rec.watch("u1")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Stop()
	if bytes.Contains(f.Backlog, []byte(password)) || !bytes.Contains(f.Backlog, []byte("before")) {
		t.Fatalf("backlog %q", f.Backlog)
	}
	rec.add(kindOutput, []byte("after "+password+"\r\n"))
	rec.take(true)
	select {
	case got := <-f.Output:
		if bytes.Contains(got, []byte(password)) || !bytes.Contains(got, []byte("after")) {
			t.Fatalf("watched %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("nothing watched")
	}
}

// Item 7: watches have their own limits per person and per session.
func TestWatchLimits(t *testing.T) {
	m := &Module{Now: time.Now}
	for i := 0; i < maxWatchersPerPerson; i++ {
		if err := m.watchStart("u1"); err != nil {
			t.Fatal(err)
		}
	}
	if m.watchStart("u1") == nil {
		t.Fatal("a person watches past the limit")
	}
	if err := m.watchStart("u2"); err != nil {
		t.Fatal("one person's watches block another's")
	}
	m.watchDone("u1")
	if err := m.watchStart("u1"); err != nil {
		t.Fatal("a finished watch keeps its place")
	}
	rec := reviewRec()
	rec.m = m
	var feeds []func()
	for i := 0; i < maxWatchersPerSession; i++ {
		f, err := rec.watch(fmt.Sprint("p", i))
		if err != nil {
			t.Fatal(err)
		}
		feeds = append(feeds, f.Stop)
	}
	if _, err := rec.watch("p9"); err == nil {
		t.Fatal("a session takes watchers past its limit")
	}
	for _, stop := range feeds {
		stop()
	}
	// A watcher that falls behind is dropped, not waited for.
	f, err := rec.watch("slow")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			rec.add(kindOutput, []byte("line\n"))
			rec.take(true)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a slow watcher blocks the session")
	}
	n := 0
	for range f.Output {
		n++
	}
	if n >= 1000 {
		t.Fatal("the slow watcher was not dropped")
	}
}
