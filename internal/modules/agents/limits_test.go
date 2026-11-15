package agents

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// countingReader records how much of a body was read.
type countingReader struct {
	n    int
	data *bytes.Reader
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.data.Read(p)
	c.n += n
	return n, err
}

// TestAgentRequestsBeforeBody (Security 18, L-9): a request without a valid
// signature header is refused before Core reads its body, on the agent and
// uptime routes.
func TestAgentRequestsBeforeBody(t *testing.T) {
	m := &Module{}
	for _, path := range []string{"checkin", "telemetry"} {
		body := &countingReader{data: bytes.NewReader(make([]byte, 8<<20))}
		r := httptest.NewRequest("POST", "/agent/v1/"+path, body)
		r.SetPathValue("action", path)
		r.Header.Set("X-WMI-Time", "1")
		w := httptest.NewRecorder()
		m.authenticated(w, r)
		if w.Code != http.StatusUnauthorized || body.n != 0 {
			t.Fatalf("%s: %d after reading %d bytes", path, w.Code, body.n)
		}
	}
	body := &countingReader{data: bytes.NewReader(make([]byte, 4<<20))}
	w := httptest.NewRecorder()
	m.uptimePost(w, httptest.NewRequest("POST", "/agent/v1/uptime/plan", body))
	if w.Code != http.StatusUnauthorized || body.n != 0 {
		t.Fatalf("uptime: %d after reading %d bytes", w.Code, body.n)
	}
}

// TestAgentTransportLimits (Security 18, L-9): per-agent check-ins and long
// polls are bounded, and one agent's limit does not affect another.
func TestAgentTransportLimits(t *testing.T) {
	m := &Module{}
	l := m.limits()
	now := time.Now()
	for i := 0; i < checkinsPerMinute; i++ {
		if !l.checkins.allow("a", now) {
			t.Fatalf("check-in %d refused", i)
		}
	}
	if l.checkins.allow("a", now) {
		t.Fatal("check-ins not limited")
	}
	if !l.checkins.allow("b", now) || !l.checkins.allow("a", now.Add(time.Minute)) {
		t.Fatal("limit not per agent or not per minute")
	}
	for i := 0; i < pollsPerAgent; i++ {
		if !l.pollStart("a") {
			t.Fatalf("poll %d refused", i)
		}
	}
	if l.pollStart("a") {
		t.Fatal("polls not limited")
	}
	if !l.pollStart("b") {
		t.Fatal("poll limit not per agent")
	}
	l.pollEnd("a")
	if !l.pollStart("a") {
		t.Fatal("ended poll still counted")
	}
	if cap(l.bodies) != largeBodies {
		t.Fatal("body slots")
	}
}

// TestEnrolNamePrintable (Security 18, I-7): enrolment refuses names with
// control or bidirectional characters before looking at the key.
func TestEnrolNamePrintable(t *testing.T) {
	m := &Module{}
	key := strings.Repeat("k", 43)
	for _, name := range []string{"web\x1b[31m", "web‮gnp.exe", "a⁦b", "tab\there"} {
		body, _ := json.Marshal(map[string]string{"Key": key, "Name": name, "CSR": "x"})
		w := httptest.NewRecorder()
		m.enroll(w, httptest.NewRequest("POST", "/agent/v1/enroll", bytes.NewReader(body)))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "printable") {
			t.Errorf("%q: %d %s", name, w.Code, w.Body.String())
		}
	}
}
