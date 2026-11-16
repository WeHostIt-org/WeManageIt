package flows

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"path"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/probe"
)

// The Send Email node sends one message per item through an SMTP server
// Connection Resource: implicit TLS when the resource says so, otherwise
// STARTTLS whenever the server offers it. It never sends a password over
// an unencrypted connection, except to a server on the same machine.

func init() { registerNode(emailNode{}) }

type emailNode struct{}

const (
	maxAttachments     = 10 << 20
	maxMessage         = 25 << 20
	maxRecipients      = 100
	defaultEmailWait   = 60
	maxEmailWait       = 300
	emailLineMaxLength = 76
)

func (emailNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.sendEmail", Version: 1, Title: "Send Email", Group: "core", Mode: "once", Icon: "mail", Docs: "flow-nodes/send-email.md",
		Description: "Sends an email for each item through an SMTP server Connection Resource, with text, HTML and attachments.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "SMTP server", Types: []string{"smtp"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "fromEmail", Label: "From", Type: "string", Description: "Empty uses the SMTP server resource's From address.", Placeholder: "Ops <ops@example.com>"},
			{Name: "to", Label: "To", Type: "string", Required: true, Description: "Addresses separated by commas."},
			{Name: "cc", Label: "Cc", Type: "string"},
			{Name: "bcc", Label: "Bcc", Type: "string"},
			{Name: "replyTo", Label: "Reply to", Type: "string"},
			{Name: "subject", Label: "Subject", Type: "string", Required: true},
			{Name: "text", Label: "Text", Type: "string", Description: "The plain-text body. Give text, HTML or both."},
			{Name: "html", Label: "HTML", Type: "string", Description: "The HTML body."},
			{Name: "attachments", Label: "Attachments", Type: "list", Description: "Up to 10 MiB in all.",
				Fields: []ParamSpec{{Name: "fileName", Label: "File name", Type: "string", Required: true},
					{Name: "content", Label: "Content", Type: "string"},
					{Name: "encoding", Label: "Content is", Type: "options", Options: []string{"text", "base64"}, Default: "text"},
					{Name: "contentType", Label: "Content type", Type: "string"}}},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultEmailWait, Description: "For each message, up to 300.", Advanced: true},
		}}
}

func (emailNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (emailNode) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the SMTP server")
	}
	if strings.TrimSpace(paramString(n, "to")) == "" {
		problem("give at least one recipient")
	}
	if strings.TrimSpace(paramString(n, "subject")) == "" {
		problem("give the subject")
	}
	if paramString(n, "text") == "" && paramString(n, "html") == "" && len(listRows(n.Parameters["attachments"])) == 0 {
		problem("give the text, the HTML or both")
	}
	for k, a := range listRows(n.Parameters["attachments"]) {
		if strings.TrimSpace(str(a["fileName"])) == "" {
			problem("attachment %d: give its file name", k+1)
		}
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxEmailWait) {
		problem("a timeout is 1 to %d seconds", maxEmailWait)
	}
}

func (emailNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	res, _, err := c.Resource(ctx, "credential", "smtp")
	if err != nil {
		return nil, err
	}
	server := smtpServerOf(res.Values)
	server.dialer = c.r.egressDialer(ctx, server.host, res.AdminSaved, 15*time.Second)
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	timeout := timeoutParam(c.Node, defaultEmailWait, maxEmailWait)
	out := []Item{}
	sent, recipients := 0, 0
	var runErr error
	for i := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			runErr = itemError(len(in), i, err)
			break
		}
		msg, err := buildEmail(p, server.from)
		if err != nil {
			runErr = itemError(len(in), i, err)
			break
		}
		sctx, cancel := context.WithTimeout(ctx, timeout)
		err = server.send(sctx, msg)
		cancel()
		if err != nil {
			runErr = itemError(len(in), i, scrubSecrets(err, server.password))
			break
		}
		sent++
		recipients += len(msg.rcpt)
		out = append(out, Item{JSON: map[string]any{"messageId": msg.id, "from": msg.from, "to": msg.to, "cc": msg.cc, "bcc": msg.bcc, "subject": msg.subject},
			PairedItem: []Pair{{Item: i}}})
	}
	c.r.changed(ctx, c, "email.send", res.ID, runErr, map[string]any{"resource": res.Name, "messages": sent, "recipients": recipients})
	if runErr != nil {
		return nil, runErr
	}
	c.Logf("sent %d message(s) through %s", sent, res.Name)
	return one(out), nil
}

// smtpServer is an smtp resource's values.
type smtpServer struct {
	host, user, password, from string
	port                       int
	implicitTLS                bool
	// dialer reaches the server through the probe guard; private networks
	// only for an administrator's resource (audit 2026-11 M-4).
	dialer *net.Dialer
}

func smtpServerOf(v map[string]any) smtpServer {
	get := func(k string) string { s, _ := v[k].(string); return strings.TrimSpace(s) }
	s := smtpServer{host: get("host"), user: get("user"), password: get("password"), from: get("from"), implicitTLS: v["tls"] == true}
	s.port = 587
	if s.implicitTLS {
		s.port = 465
	}
	if p, ok := num(v["port"]); ok && p > 0 && p < 65536 {
		s.port = int(p)
	}
	return s
}

// email is a message ready to send.
type email struct {
	id, from, subject string
	to, cc, bcc       []string
	sender            string
	rcpt              []string
	data              []byte
}

// addresses reads a list of addresses: text separated by commas, or a
// list an expression gave.
func addresses(v any, field string) ([]*mail.Address, error) {
	var text string
	switch x := v.(type) {
	case nil:
		return nil, nil
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			parts = append(parts, str(e))
		}
		text = strings.Join(parts, ", ")
	default:
		text = str(x)
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	list, err := mail.ParseAddressList(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %q is not a list of email addresses", field, text)
	}
	return list, nil
}

func formatAddresses(list []*mail.Address) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return out
}

// buildEmail builds an item's message.
func buildEmail(p map[string]any, defaultFrom string) (email, error) {
	var e email
	fromText := strings.TrimSpace(str(p["fromEmail"]))
	if fromText == "" {
		fromText = defaultFrom
	}
	if fromText == "" {
		return e, errors.New("give the From address, or set one on the SMTP server resource")
	}
	from, err := mail.ParseAddress(fromText)
	if err != nil {
		return e, fmt.Errorf("from: %q is not an email address", fromText)
	}
	to, err := addresses(p["to"], "to")
	if err != nil {
		return e, err
	}
	cc, err := addresses(p["cc"], "cc")
	if err != nil {
		return e, err
	}
	bcc, err := addresses(p["bcc"], "bcc")
	if err != nil {
		return e, err
	}
	replyTo, err := addresses(p["replyTo"], "replyTo")
	if err != nil {
		return e, err
	}
	if len(to) == 0 {
		return e, errors.New("give at least one recipient")
	}
	for _, list := range [][]*mail.Address{to, cc, bcc} {
		for _, a := range list {
			e.rcpt = append(e.rcpt, a.Address)
		}
	}
	if len(e.rcpt) > maxRecipients {
		return e, fmt.Errorf("a message goes to at most %d recipients", maxRecipients)
	}
	subject := str(p["subject"])
	if strings.ContainsAny(subject, "\r\n") {
		return e, errors.New("the subject is one line")
	}
	text, html := str(p["text"]), str(p["html"])
	host := "wemanageit"
	if _, domain, ok := strings.Cut(from.Address, "@"); ok && domain != "" {
		host = domain
	}
	idBytes := make([]byte, 16)
	_, _ = rand.Read(idBytes)
	e.id = "<" + hex.EncodeToString(idBytes) + "@" + host + ">"
	e.from, e.sender, e.subject = from.String(), from.Address, subject
	e.to, e.cc, e.bcc = formatAddresses(to), formatAddresses(cc), formatAddresses(bcc)

	var head bytes.Buffer
	header := func(k, v string) { head.WriteString(k + ": " + v + "\r\n") }
	header("From", from.String())
	header("To", strings.Join(e.to, ", "))
	if len(cc) > 0 {
		header("Cc", strings.Join(e.cc, ", "))
	}
	if len(replyTo) > 0 {
		header("Reply-To", strings.Join(formatAddresses(replyTo), ", "))
	}
	header("Subject", mime.QEncoding.Encode("utf-8", subject))
	header("Date", time.Now().Format(time.RFC1123Z))
	header("Message-ID", e.id)
	header("MIME-Version", "1.0")

	files, err := attachments(p["attachments"])
	if err != nil {
		return e, err
	}
	if text == "" && html == "" && len(files) == 0 {
		return e, errors.New("give the text, the HTML or both")
	}
	var body bytes.Buffer
	ctype, err := writeBody(&body, text, html, files)
	if err != nil {
		return e, err
	}
	header("Content-Type", ctype)
	if !strings.HasPrefix(ctype, "multipart/") {
		header("Content-Transfer-Encoding", "quoted-printable")
	}
	head.WriteString("\r\n")
	e.data = append(head.Bytes(), body.Bytes()...)
	if len(e.data) > maxMessage {
		return e, fmt.Errorf("the message is larger than %d MiB", maxMessage>>20)
	}
	return e, nil
}

// attachment is a file to attach.
type attachment struct {
	name, ctype string
	data        []byte
}

func attachments(v any) ([]attachment, error) {
	var out []attachment
	total := 0
	for k, a := range listRows(v) {
		name := path.Base(strings.ReplaceAll(strings.TrimSpace(str(a["fileName"])), "\\", "/"))
		name = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f || r == '"' {
				return -1
			}
			return r
		}, name)
		if name == "" || name == "." || name == "/" {
			return nil, fmt.Errorf("attachment %d: give its file name", k+1)
		}
		content := str(a["content"])
		var data []byte
		if str(a["encoding"]) == "base64" {
			var err error
			if data, err = base64.StdEncoding.DecodeString(strings.TrimSpace(content)); err != nil {
				return nil, fmt.Errorf("attachment %s is not base64", name)
			}
		} else {
			data = []byte(content)
		}
		total += len(data)
		if total > maxAttachments {
			return nil, fmt.Errorf("attachments are at most %d MiB in all", maxAttachments>>20)
		}
		ctype := strings.TrimSpace(str(a["contentType"]))
		if _, _, err := mime.ParseMediaType(ctype); ctype == "" || err != nil {
			ctype = mime.TypeByExtension(path.Ext(name))
			if ctype == "" {
				ctype = "application/octet-stream"
			}
		}
		out = append(out, attachment{name: name, ctype: ctype, data: data})
	}
	return out, nil
}

// writeBody writes the message body and returns its content type: text,
// HTML or both (multipart/alternative), inside multipart/mixed with any
// attachments.
func writeBody(w *bytes.Buffer, text, html string, files []attachment) (string, error) {
	writeQP := func(dst *bytes.Buffer, s string) error {
		q := quotedprintable.NewWriter(dst)
		if _, err := q.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n"))); err != nil {
			return err
		}
		return q.Close()
	}
	textPart := func() (string, []byte, error) {
		var b bytes.Buffer
		switch {
		case text != "" && html != "":
			mw := multipart.NewWriter(&b)
			for _, part := range []struct{ ctype, body string }{{"text/plain; charset=utf-8", text}, {"text/html; charset=utf-8", html}} {
				pw, err := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {part.ctype}, "Content-Transfer-Encoding": {"quoted-printable"}})
				if err != nil {
					return "", nil, err
				}
				var qp bytes.Buffer
				if err := writeQP(&qp, part.body); err != nil {
					return "", nil, err
				}
				if _, err := pw.Write(qp.Bytes()); err != nil {
					return "", nil, err
				}
			}
			if err := mw.Close(); err != nil {
				return "", nil, err
			}
			return "multipart/alternative; boundary=" + strconv.Quote(mw.Boundary()), b.Bytes(), nil
		case html != "":
			err := writeQP(&b, html)
			return "text/html; charset=utf-8", b.Bytes(), err
		default:
			err := writeQP(&b, text)
			return "text/plain; charset=utf-8", b.Bytes(), err
		}
	}
	ctype, body, err := textPart()
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		w.Write(body)
		return ctype, nil
	}
	mw := multipart.NewWriter(w)
	if text != "" || html != "" {
		h := textproto.MIMEHeader{"Content-Type": {ctype}}
		if !strings.HasPrefix(ctype, "multipart/") {
			h.Set("Content-Transfer-Encoding", "quoted-printable")
		}
		pw, err := mw.CreatePart(h)
		if err != nil {
			return "", err
		}
		if _, err := pw.Write(body); err != nil {
			return "", err
		}
	}
	for _, f := range files {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", mime.FormatMediaType(f.ctype, map[string]string{"name": f.name}))
		if h.Get("Content-Type") == "" {
			h.Set("Content-Type", "application/octet-stream")
		}
		h.Set("Content-Transfer-Encoding", "base64")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.name}))
		pw, err := mw.CreatePart(h)
		if err != nil {
			return "", err
		}
		enc := base64.StdEncoding.EncodeToString(f.data)
		for len(enc) > emailLineMaxLength {
			if _, err := pw.Write([]byte(enc[:emailLineMaxLength] + "\r\n")); err != nil {
				return "", err
			}
			enc = enc[emailLineMaxLength:]
		}
		if _, err := pw.Write([]byte(enc + "\r\n")); err != nil {
			return "", err
		}
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	return "multipart/mixed; boundary=" + strconv.Quote(mw.Boundary()), nil
}

// loopback reports whether a host is this machine.
func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// send delivers a message: implicit TLS, or STARTTLS when offered.
func (s smtpServer) send(ctx context.Context, e email) error {
	if s.host == "" {
		return errors.New("the SMTP server resource has no host")
	}
	address := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	dialer := s.dialer
	if dialer == nil {
		dialer = probe.GuardedDialer(false, 15*time.Second)
	}
	config := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12, RootCAs: testRoots}
	var conn net.Conn
	var err error
	if s.implicitTLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: config}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return fmt.Errorf("could not reach %s: %w", address, err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	encrypted := s.implicitTLS
	if !encrypted {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(config); err != nil {
				return fmt.Errorf("STARTTLS failed: %w", err)
			}
			encrypted = true
		}
	}
	if s.user != "" {
		if !encrypted && !loopback(s.host) {
			return errors.New("the server does not offer STARTTLS, and the password is never sent unencrypted; turn on implicit TLS or use a server that offers STARTTLS")
		}
		if err := c.Auth(smtp.PlainAuth("", s.user, s.password, s.host)); err != nil {
			return fmt.Errorf("sign-in failed: %w", err)
		}
	}
	if err := c.Mail(e.sender); err != nil {
		return err
	}
	for _, r := range e.rcpt {
		if err := c.Rcpt(r); err != nil {
			return fmt.Errorf("%s: %w", r, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(e.data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
