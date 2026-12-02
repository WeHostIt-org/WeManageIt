package triggers

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-smtp"
)

// maxEmail is the largest message a trigger accepts.
const maxEmail = 10 << 20

// parseEmail turns a message into a trigger's event: its addresses, subject,
// text and HTML bodies, headers and attachments (base64).
func parseEmail(raw []byte) (map[string]any, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	dec := new(mime.WordDecoder)
	header := func(k string) string {
		v := msg.Header.Get(k)
		if d, err := dec.DecodeHeader(v); err == nil {
			return d
		}
		return v
	}
	headers := map[string]string{}
	for k := range msg.Header {
		headers[k] = header(k)
	}
	event := map[string]any{"from": header("From"), "to": header("To"), "cc": header("Cc"), "subject": header("Subject"),
		"date": header("Date"), "messageId": header("Message-Id"), "headers": headers, "text": "", "html": "", "attachments": []any{}}
	var walk func(h map[string][]string, body io.Reader, depth int) error
	walk = func(h map[string][]string, body io.Reader, depth int) error {
		get := func(k string) string {
			if v := h[k]; len(v) > 0 {
				return v[0]
			}
			return ""
		}
		kind, params, err := mime.ParseMediaType(get("Content-Type"))
		if err != nil {
			kind = "text/plain"
		}
		if strings.HasPrefix(kind, "multipart/") && depth < 10 {
			r := multipart.NewReader(body, params["boundary"])
			for {
				p, err := r.NextRawPart()
				if err == io.EOF {
					return nil
				}
				if err != nil {
					return err
				}
				if err = walk(p.Header, p, depth+1); err != nil {
					return err
				}
			}
		}
		var data []byte
		switch strings.ToLower(get("Content-Transfer-Encoding")) {
		case "base64":
			data, err = io.ReadAll(base64.NewDecoder(base64.StdEncoding, &stripper{r: body}))
		case "quoted-printable":
			data, err = io.ReadAll(quotedprintable.NewReader(body))
		default:
			data, err = io.ReadAll(body)
		}
		if err != nil {
			return err
		}
		disposition, dparams, _ := mime.ParseMediaType(get("Content-Disposition"))
		name := dparams["filename"]
		if name == "" {
			name = params["name"]
		}
		if d, err := dec.DecodeHeader(name); err == nil {
			name = d
		}
		switch {
		case disposition != "attachment" && name == "" && kind == "text/plain" && event["text"] == "":
			event["text"] = string(data)
		case disposition != "attachment" && name == "" && kind == "text/html" && event["html"] == "":
			event["html"] = string(data)
		default:
			event["attachments"] = append(event["attachments"].([]any), map[string]any{
				"filename": name, "contentType": kind, "size": len(data), "base64": base64.StdEncoding.EncodeToString(data)})
		}
		return nil
	}
	h := map[string][]string(msg.Header)
	if err = walk(h, msg.Body, 0); err != nil {
		return nil, err
	}
	return event, nil
}

// stripper drops the line breaks in base64 bodies.
type stripper struct{ r io.Reader }

func (s *stripper) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	j := 0
	for _, c := range p[:n] {
		if c != '\r' && c != '\n' && c != ' ' && c != '\t' {
			p[j] = c
			j++
		}
	}
	if j == 0 && n > 0 && err == nil {
		return s.Read(p)
	}
	return j, err
}

// serveSMTP receives email for SMTP triggers: an address's local part
// names the trigger's address and its token, as address+token@domain.
func (m *Module) serveSMTP(ctx context.Context) {
	l, err := net.Listen("tcp", m.SMTPAddr)
	if err != nil {
		slog.ErrorContext(ctx, "SMTP triggers: listening failed", "addr", m.SMTPAddr, "error", err)
		return
	}
	s := smtp.NewServer(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) { return &session{m: m, ctx: ctx}, nil }))
	s.Domain = m.SMTPDomain
	if s.Domain == "" {
		s.Domain = "localhost"
	}
	s.MaxMessageBytes, s.MaxRecipients = maxEmail, 50
	s.ReadTimeout, s.WriteTimeout = time.Minute, time.Minute
	s.ErrorLog = log.New(io.Discard, "", 0)
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	slog.InfoContext(ctx, "Receiving email for triggers", "addr", l.Addr().String())
	_ = s.Serve(l)
}

type session struct {
	m        *Module
	ctx      context.Context
	from     string
	triggers []Trigger
}

func (s *session) Reset()        { s.from, s.triggers = "", nil }
func (s *session) Logout() error { return nil }
func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	s.from = from
	return nil
}

var noMailbox = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "No such trigger address"}

// Rcpt accepts addresses of enabled SMTP triggers, with their token after a +.
func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	local, domain, _ := strings.Cut(strings.ToLower(strings.Trim(to, "<> ")), "@")
	if want := strings.ToLower(s.m.SMTPDomain); want != "" && domain != want {
		return noMailbox
	}
	address, tok, _ := strings.Cut(local, "+")
	t, err := scan(s.m.DB.QueryRow(s.ctx, `SELECT `+columns+from+` WHERE t.kind='email' AND t.enabled AND t.config->>'mode'='smtp' AND lower(t.config->>'address')=$1`, address))
	if err != nil || !validToken(tok, s.m.tokenOf(t)) {
		return noMailbox
	}
	s.triggers = append(s.triggers, t)
	return nil
}

func (s *session) Data(r io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(r, maxEmail+1))
	if err != nil {
		return err
	}
	if len(raw) > maxEmail {
		return &smtp.SMTPError{Code: 552, EnhancedCode: smtp.EnhancedCode{5, 3, 4}, Message: "Message too large"}
	}
	event, err := parseEmail(raw)
	if err != nil {
		return &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 6, 0}, Message: "Could not read the message"}
	}
	event["envelopeFrom"] = s.from
	for _, t := range s.triggers {
		if err := s.m.emit(s.ctx, t, event); err != nil {
			s.m.status(s.ctx, t.ID, "error", "Could not start a run: "+err.Error())
			return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Try again later"}
		}
	}
	return nil
}

// imapListener polls a mailbox for new messages: the first poll starts
// after the newest one, later polls run each message that arrived since.
func imapListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	user, password := credentials(secret)
	host := str(t.Config, "host")
	opts := &imapclient.Options{}
	var c *imapclient.Client
	switch str(t.Config, "security") {
	case "none":
		c, err = imapclient.DialInsecure(host, opts)
	case "starttls":
		c, err = imapclient.DialStartTLS(host, opts)
	default:
		c, err = imapclient.DialTLS(host, opts)
	}
	if err != nil {
		return fmt.Errorf("could not connect to %s: %w", host, err)
	}
	defer c.Close()
	go func() {
		<-ctx.Done()
		c.Close()
	}()
	if err = c.Login(user, password).Wait(); err != nil {
		return fmt.Errorf("could not sign in: %w", err)
	}
	mailbox := str(t.Config, "mailbox")
	if mailbox == "" {
		mailbox = "INBOX"
	}
	for {
		sel, err := c.Select(mailbox, &imap.SelectOptions{ReadOnly: str(t.Config, "markSeen") == ""}).Wait()
		if err != nil {
			return fmt.Errorf("could not open %s: %w", mailbox, err)
		}
		state := m.loadState(ctx, t)
		last, _ := state["lastUid"].(float64)
		validity, _ := state["uidValidity"].(float64)
		if uint32(validity) != sel.UIDValidity {
			// A new mailbox (or a first poll) starts after its newest message.
			m.saveState(ctx, t, map[string]any{"uidValidity": sel.UIDValidity, "lastUid": uint32(sel.UIDNext) - 1})
		} else if uint32(sel.UIDNext) > uint32(last)+1 {
			var set imap.UIDSet
			set.AddRange(imap.UID(uint32(last)+1), 0)
			fetch := c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: str(t.Config, "markSeen") == ""}}})
			msgs, err := fetch.Collect()
			if err != nil {
				return fmt.Errorf("could not read new messages: %w", err)
			}
			for _, msg := range msgs {
				if uint32(msg.UID) <= uint32(last) || len(msg.BodySection) == 0 {
					continue
				}
				raw := msg.BodySection[0].Bytes
				if len(raw) <= maxEmail {
					event, err := parseEmail(raw)
					if err == nil {
						event["uid"] = uint32(msg.UID)
						err = m.emit(ctx, t, event)
					}
					if err != nil {
						return fmt.Errorf("message %d: %w", msg.UID, err)
					}
				}
				last = float64(msg.UID)
				m.saveState(ctx, t, map[string]any{"uidValidity": sel.UIDValidity, "lastUid": uint32(last)})
			}
		}
		if err = c.Unselect().Wait(); err != nil {
			return err
		}
		if !sleep(ctx, m.interval(t)) {
			return nil
		}
	}
}

func init() { listeners["imap"] = imapListener }
