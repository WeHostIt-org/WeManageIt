package flows

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net"
	"net/http/httptest"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"wemanageit/internal/modules/credentials"
)

// fakeSMTP is an SMTP server in the test process that keeps what it
// receives.
type fakeSMTP struct {
	mu       sync.Mutex
	messages []fakeMail
	authed   []string
	tls      []bool
}

type fakeMail struct {
	from string
	rcpt []string
	data string
}

type fakeSession struct {
	f    *fakeSMTP
	conn *smtp.Conn
	m    fakeMail
}

func (s *fakeSession) AuthMechanisms() []string { return []string{"PLAIN"} }
func (s *fakeSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, pass string) error {
		if user != "mailer" || pass != "smtp-pass-word" {
			return errors.New("invalid credentials")
		}
		s.f.mu.Lock()
		s.f.authed = append(s.f.authed, user)
		s.f.mu.Unlock()
		return nil
	}), nil
}
func (s *fakeSession) Mail(from string, _ *smtp.MailOptions) error { s.m.from = from; return nil }
func (s *fakeSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.m.rcpt = append(s.m.rcpt, to)
	return nil
}
func (s *fakeSession) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	s.m.data = string(b)
	_, isTLS := s.conn.TLSConnectionState()
	s.f.mu.Lock()
	s.f.messages = append(s.f.messages, s.m)
	s.f.tls = append(s.f.tls, isTLS)
	s.f.mu.Unlock()
	return err
}
func (s *fakeSession) Reset()        { s.m = fakeMail{} }
func (s *fakeSession) Logout() error { return nil }

// serve starts the server: plain, with STARTTLS when config is given, or
// TLS from the start when implicit.
func (f *fakeSMTP) serve(t *testing.T, config *tls.Config, implicit bool) string {
	t.Helper()
	s := smtp.NewServer(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) { return &fakeSession{f: f, conn: c}, nil }))
	s.Domain, s.ErrorLog = "localhost", log.New(io.Discard, "", 0)
	s.ReadTimeout, s.WriteTimeout = 10*time.Second, 10*time.Second
	var l net.Listener
	var err error
	if implicit {
		l, err = tls.Listen("tcp", "127.0.0.1:0", config)
	} else {
		s.TLSConfig = config
		l, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return l.Addr().String()
}

// testCertificate is httptest's certificate for 127.0.0.1, and a pool
// that trusts it.
func testCertificate(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	srv := httptest.NewTLSServer(nil)
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &tls.Config{Certificates: srv.TLS.Certificates}, pool
}

func smtpResource(addr string, extra map[string]any) *fakeResources {
	host, port, _ := net.SplitHostPort(addr)
	v := map[string]any{"host": host, "port": port, "from": "WeManageIt <noreply@example.com>"}
	for k, x := range extra {
		v[k] = x
	}
	return &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: "mail", Type: "smtp", Values: v, AdminSaved: true}}}
}

func TestSendEmailNode(t *testing.T) {
	f := &fakeSMTP{}
	addr := f.serve(t, nil, false)
	res := smtpResource(addr, nil)
	params := map[string]any{"to": "{{ $json.email }}", "cc": "Lead <lead@example.com>", "bcc": "audit@example.com", "replyTo": "help@example.com",
		"subject": "Disk on {{ $json.host }} — 95%", "text": "Hello {{ $json.name }},\nthe disk is full.", "html": "<p>Hello <b>{{ $json.name }}</b></p>",
		"attachments": []any{map[string]any{"fileName": "report.csv", "content": "host,used\nweb1,95\n"},
			map[string]any{"fileName": "../../x.png", "content": "iVBORw==", "encoding": "base64"}}}
	out, _, err := runIntegration(t, res, "core.sendEmail", params, "",
		items(map[string]any{"email": "ana@example.com", "name": "Ana", "host": "web1"}, map[string]any{"email": []any{"bo@example.com", "cy@example.com"}, "name": "Bo", "host": "web2"})...)
	if err != nil {
		t.Fatal(err)
	}
	if len(out[0]) != 2 || len(f.messages) != 2 || len(res.done) != 1 || res.done[0] != nil {
		t.Fatalf("sent %d, output %s, audit %v", len(f.messages), jsonString(jsonOf(out[0])), res.done)
	}
	m := f.messages[0]
	if m.from != "noreply@example.com" || strings.Join(m.rcpt, " ") != "ana@example.com lead@example.com audit@example.com" {
		t.Fatalf("envelope: %+v", m)
	}
	if strings.Join(f.messages[1].rcpt[:2], " ") != "bo@example.com cy@example.com" {
		t.Fatalf("a list of recipients: %v", f.messages[1].rcpt)
	}
	msg, err := mail.ReadMessage(strings.NewReader(m.data))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if subject != "Disk on web1 — 95%" || msg.Header.Get("Bcc") != "" || msg.Header.Get("Cc") != `"Lead" <lead@example.com>` ||
		msg.Header.Get("Reply-To") != "<help@example.com>" || msg.Header.Get("Message-Id") != out[0][0].JSON["messageId"] {
		t.Fatalf("headers: %v (subject %q)", msg.Header, subject)
	}
	ctype, mp, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if ctype != "multipart/mixed" {
		t.Fatalf("content type %s", ctype)
	}
	r := multipart.NewReader(msg.Body, mp["boundary"])
	var parts []string
	for {
		p, err := r.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(p)
		parts = append(parts, p.Header.Get("Content-Type")+"|"+p.FileName()+"|"+string(b))
	}
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "multipart/alternative") || !strings.Contains(parts[1], "|report.csv|aG9zdCx1c2Vk") ||
		!strings.HasPrefix(parts[2], "image/png") || !strings.Contains(parts[2], "|x.png|") {
		t.Fatalf("parts: %q", parts)
	}

	// Header injection through the subject is refused.
	if _, _, err := runIntegration(t, res, "core.sendEmail", map[string]any{"to": "a@example.com", "subject": "{{ $json.s }}", "text": "x"}, "",
		items(map[string]any{"s": "Hi\r\nBcc: victim@example.com"})...); err == nil || !strings.Contains(err.Error(), "one line") {
		t.Fatalf("subject with a line break: %v", err)
	}
	if _, _, err := runIntegration(t, res, "core.sendEmail", map[string]any{"to": "not an address", "subject": "x", "text": "x"}, ""); err == nil {
		t.Fatal("sent to an invalid address")
	}
}

func TestSendEmailTLS(t *testing.T) {
	config, pool := testCertificate(t)
	testRoots = pool
	defer func() { testRoots = nil }()
	params := map[string]any{"to": "ops@example.com", "subject": "Hi", "text": "Body"}
	auth := map[string]any{"user": "mailer", "password": "smtp-pass-word"}

	// STARTTLS before signing in.
	f := &fakeSMTP{}
	res := smtpResource(f.serve(t, config, false), auth)
	if _, _, err := runIntegration(t, res, "core.sendEmail", params, ""); err != nil {
		t.Fatal(err)
	}
	if len(f.messages) != 1 || !f.tls[0] || len(f.authed) != 1 {
		t.Fatalf("STARTTLS: tls %v, signed in %v", f.tls, f.authed)
	}

	// Implicit TLS.
	f = &fakeSMTP{}
	auth["tls"] = true
	res = smtpResource(f.serve(t, config, true), auth)
	if _, _, err := runIntegration(t, res, "core.sendEmail", params, ""); err != nil {
		t.Fatal(err)
	}
	if len(f.messages) != 1 || !f.tls[0] || len(f.authed) != 1 {
		t.Fatalf("implicit TLS: tls %v, signed in %v", f.tls, f.authed)
	}

	// A wrong password fails without showing it.
	auth["password"] = "wrong-pass-word"
	res = smtpResource(f.serve(t, config, true), auth)
	_, _, err := runIntegration(t, res, "core.sendEmail", params, "")
	if err == nil || strings.Contains(err.Error(), "wrong-pass-word") || len(res.done) != 1 || res.done[0] == nil {
		t.Fatalf("wrong password: %v, audit %v", err, res.done)
	}

	// An untrusted certificate is refused.
	testRoots = nil
	f = &fakeSMTP{}
	res = smtpResource(f.serve(t, config, false), map[string]any{})
	if _, _, err := runIntegration(t, res, "core.sendEmail", params, ""); err == nil || len(f.messages) != 0 {
		t.Fatalf("untrusted certificate: %v", err)
	}
}
