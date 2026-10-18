package probe

import (
	"context"
	"fmt"
	"net/textproto"
	"strings"
	"time"
)

func init() {
	Register("smtp", checkSMTP)
	RegisterValidator("smtp", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if err := oneOf("SMTP security", s.SMTPSecurity, "none", "starttls", "tls"); err != nil {
			return err
		}
		return validPort(s.Port)
	})
}

// checkSMTP connects to a mail server, reads its banner, says EHLO
// (upgrading with STARTTLS when asked) and quits.
func checkSMTP(ctx context.Context, s *Spec, env *Env) Result {
	security := s.SMTPSecurity
	if security == "" {
		security = "none"
	}
	defPort := 25
	if security == "tls" {
		defPort = 465
	}
	start := time.Now()
	conn, err := env.dial(ctx, s.network("tcp"), s.hostPort(defPort))
	if err != nil {
		return fail("%s", netErrText(err))
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)
	name := strings.Trim(s.Hostname, "[]")

	var cert *Cert
	result := func(r Result) Result {
		r.Cert = cert
		r.Latency = time.Since(start)
		return r
	}
	if security == "tls" {
		tc, c, err := tlsClientHandshake(ctx, conn, s, env, name)
		cert = c
		if err != nil {
			return result(fail("TLS: %s", netErrText(err)))
		}
		conn = tc
	}
	tp := textproto.NewConn(conn)
	_, banner, err := tp.ReadResponse(220)
	if err != nil {
		return result(fail("banner: %s", smtpErrText(err)))
	}
	ext, err := smtpEHLO(tp)
	if err != nil {
		return result(fail("EHLO: %s", smtpErrText(err)))
	}
	if security == "starttls" {
		if _, ok := ext["STARTTLS"]; !ok {
			return result(fail("server does not offer STARTTLS"))
		}
		if _, _, err := smtpCmd(tp, 220, "STARTTLS"); err != nil {
			return result(fail("STARTTLS: %s", smtpErrText(err)))
		}
		tc, c, err := tlsClientHandshake(ctx, conn, s, env, name)
		cert = c
		if err != nil {
			return result(fail("TLS: %s", netErrText(err)))
		}
		tp = textproto.NewConn(tc)
		if _, err := smtpEHLO(tp); err != nil {
			return result(fail("EHLO after STARTTLS: %s", smtpErrText(err)))
		}
	}
	smtpCmd(tp, 221, "QUIT")
	first, _, _ := strings.Cut(banner, "\n")
	return result(ok("220 %s", first))
}

// smtpEHLO greets the server and returns its extensions.
func smtpEHLO(tp *textproto.Conn) (map[string]string, error) {
	_, msg, err := smtpCmd(tp, 250, "EHLO wemanageit")
	if err != nil {
		return nil, err
	}
	ext := map[string]string{}
	lines := strings.Split(msg, "\n")
	for _, l := range lines[min(1, len(lines)):] {
		k, v, _ := strings.Cut(l, " ")
		ext[strings.ToUpper(k)] = v
	}
	return ext, nil
}

func smtpCmd(tp *textproto.Conn, expect int, format string, args ...any) (int, string, error) {
	id, err := tp.Cmd(format, args...)
	if err != nil {
		return 0, "", err
	}
	tp.StartResponse(id)
	defer tp.EndResponse(id)
	return tp.ReadResponse(expect)
}

func smtpErrText(err error) string {
	if e, ok := err.(*textproto.Error); ok {
		return fmt.Sprintf("%d %s", e.Code, e.Msg)
	}
	return netErrText(err)
}
