package alerts

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestAttachments: email carries a notification's files as MIME
// attachments and leaves out the details that link to them; other kinds
// send those links.
func TestAttachments(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	m := setup(t, ctx)
	var mu sync.Mutex
	var hooks []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		hooks = append(hooks, string(body))
		mu.Unlock()
	}))
	defer srv.Close()
	host, port, mails := smtpServer(t)
	// A report goes to the Alerters it names, past their minimum level.
	mail := m.addAlerter(t, ctx, Alerter{Name: "email", Kind: "email", MinLevel: "warning", Destination: Destination{Host: host, Port: port, Security: "none", From: "alerts@example.org", To: []string{"ops@example.org"}}})
	hook := m.addAlerter(t, ctx, Alerter{Name: "webhook", Kind: "webhook", MinLevel: "critical", Destination: Destination{URL: srv.URL + "/in"}})
	m.addAlerter(t, ctx, Alerter{Name: "not chosen", Kind: "webhook", Destination: Destination{URL: srv.URL + "/other"}})

	csv := "Time,Value\n1,2\n"
	ev := Event{Key: "obs:report:r1", Type: ObservabilityReport, Level: "info", Title: "Report Daily", Message: "Report Daily", Route: []string{mail, hook},
		Details:     map[string]string{"snapshot": "#observe/snapshot/k", "csv.1": "#observe/snapshot/k?csv=p1"},
		Attachments: []Attachment{{Name: "Daily-p1.csv", ContentType: "text/csv; charset=utf-8", Data: []byte(csv), Detail: "csv.1"}}}
	if err := m.Notify(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	got := mails()
	if len(got) != 1 {
		t.Fatalf("mails %d", len(got))
	}
	msg := got[0]
	for _, want := range []string{"Content-Type: multipart/mixed; boundary=", `Content-Disposition: attachment; filename=Daily-p1.csv`,
		"Content-Type: text/csv; charset=utf-8; name=Daily-p1.csv",
		base64.StdEncoding.EncodeToString([]byte(csv)), "snapshot: #observe/snapshot/k"} {
		if !strings.Contains(msg, want) {
			t.Errorf("email lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "csv.1:") {
		t.Errorf("email still links the attached CSV:\n%s", msg)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(hooks) != 1 || !strings.Contains(hooks[0], `csv.1: #observe/snapshot/k?csv=p1`) {
		t.Errorf("webhook should keep the link: %q", hooks)
	}
	// Attachments of finished deliveries are pruned after an hour.
	if _, err := m.DB.Exec(ctx, `UPDATE alert_attachments SET created_at=now()-interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	m.pruneAttachments(ctx)
	var left int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM alert_attachments`).Scan(&left)
	if left != 0 {
		t.Errorf("%d attachments left after pruning", left)
	}
	// Unsafe names and oversized files are refused.
	for _, bad := range []Attachment{
		{Name: "a\r\nBcc: x.csv", ContentType: "text/csv", Data: []byte("x")},
		{Name: "big.csv", ContentType: "text/csv", Data: make([]byte, MaxAttachmentBytes+1)},
		{Name: "x.csv", ContentType: "text/csv\r\nX: y", Data: []byte("x")},
	} {
		if checkAttachments([]Attachment{bad}) == nil {
			t.Errorf("accepted %q", bad.Name)
		}
	}
}
