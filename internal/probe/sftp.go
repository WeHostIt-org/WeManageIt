package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// SFTP v3 packet types and status codes (draft-ietf-secsh-filexfer-02).
const (
	sftpInit    = 1
	sftpVersion = 2
	sftpStat    = 17
	sftpStatus  = 101
	sftpAttrs   = 105

	sftpNoSuchFile       = 2
	sftpPermissionDenied = 3

	sftpAttrSize        = 0x1
	sftpAttrUIDGID      = 0x2
	sftpAttrPermissions = 0x4
)

func init() {
	Register("sftp", checkSFTP)
	RegisterValidator("sftp", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if err := validPort(s.Port); err != nil {
			return err
		}
		c := s.SSH
		if c == nil {
			return errors.New("SSH settings are required")
		}
		if err := need("SSH username", c.Username); err != nil {
			return err
		}
		if err := oneOf("SSH auth method", c.AuthMethod, "password", "key"); err != nil {
			return err
		}
		if c.AuthMethod == "key" {
			if err := need("SSH private key", c.PrivateKey); err != nil {
				return err
			}
		}
		if strings.TrimSpace(c.HostKey) != "" {
			if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.HostKey)); err != nil {
				return fmt.Errorf("SSH host key is not in authorized_keys format: %v", err)
			}
		}
		return nil
	})
}

// checkSFTP logs in over SSH, starts the sftp subsystem and stats a path;
// it is up when the path exists.
func checkSFTP(ctx context.Context, s *Spec, env *Env) Result {
	c := s.SSH
	if c == nil {
		return fail("SSH settings are missing")
	}
	cfg, fingerprint, err := sftpClientConfig(s)
	if err != nil {
		return fail("%v", err)
	}
	addr := s.hostPort(22)
	start := time.Now()
	conn, err := env.dial(ctx, s.network("tcp"), addr)
	if err != nil {
		return fail("%s", netErrText(err))
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		return fail("SSH: %s", sftpSSHErr(err))
	}
	client := ssh.NewClient(sc, chans, reqs)
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return fail("SSH session: %v", err)
	}
	defer sess.Close()
	w, err := sess.StdinPipe()
	if err != nil {
		return fail("SSH session: %v", err)
	}
	r, err := sess.StdoutPipe()
	if err != nil {
		return fail("SSH session: %v", err)
	}
	if err := sess.RequestSubsystem("sftp"); err != nil {
		return fail("server refused the sftp subsystem: %v", err)
	}

	path := s.SFTPPath
	if path == "" {
		path = "."
	}
	if err := sftpWrite(w, sftpInit, binary.BigEndian.AppendUint32(nil, 3)); err != nil {
		return fail("SFTP: %s", netErrText(err))
	}
	typ, body, err := sftpRead(r)
	if err != nil {
		return fail("SFTP: %s", netErrText(err))
	}
	if typ != sftpVersion || len(body) < 4 {
		return fail("SFTP: unexpected answer %d to INIT", typ)
	}
	const id = 1
	req := binary.BigEndian.AppendUint32(nil, id)
	req = sftpAppendString(req, path)
	if err := sftpWrite(w, sftpStat, req); err != nil {
		return fail("SFTP: %s", netErrText(err))
	}
	typ, body, err = sftpRead(r)
	if err != nil {
		return fail("SFTP: %s", netErrText(err))
	}
	latency := time.Since(start)
	suffix := ""
	if *fingerprint != "" {
		suffix = " (host key " + *fingerprint + ")"
	}
	var res Result
	switch {
	case len(body) < 4 || binary.BigEndian.Uint32(body) != id:
		res = fail("SFTP: unexpected answer to STAT")
	case typ == sftpAttrs:
		res = ok("%s exists%s%s", path, sftpKind(body[4:]), suffix)
	case typ == sftpStatus && len(body) >= 8:
		code := binary.BigEndian.Uint32(body[4:])
		switch code {
		case sftpNoSuchFile:
			res = fail("%s does not exist%s", path, suffix)
		case sftpPermissionDenied:
			res = fail("%s: permission denied%s", path, suffix)
		default:
			msg, _ := sftpString(body[8:])
			res = fail("%s: SFTP error %d %s%s", path, code, msg, suffix)
		}
	default:
		res = fail("SFTP: unexpected answer %d to STAT", typ)
	}
	res.Latency = latency
	return res
}

// sftpClientConfig is the SSH client configuration. The returned string
// is filled with the server key's fingerprint when no key is pinned.
func sftpClientConfig(s *Spec) (*ssh.ClientConfig, *string, error) {
	c := s.SSH
	cfg := &ssh.ClientConfig{User: c.Username}
	switch c.AuthMethod {
	case "key":
		var signer ssh.Signer
		var err error
		if c.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(c.PrivateKey), []byte(c.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(c.PrivateKey))
		}
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, nil, errors.New("SSH private key is encrypted: set its passphrase")
		}
		if err != nil {
			return nil, nil, errors.New("SSH private key cannot be read (wrong passphrase or format)")
		}
		cfg.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	default:
		pw := c.Password
		cfg.Auth = []ssh.AuthMethod{ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = pw
				}
				return answers, nil
			})}
	}
	fingerprint := new(string)
	if strings.TrimSpace(c.HostKey) != "" {
		want, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.HostKey))
		if err != nil {
			return nil, nil, errors.New("SSH host key is not in authorized_keys format")
		}
		cfg.HostKeyAlgorithms = []string{want.Type()}
		if want.Type() == ssh.KeyAlgoRSA {
			cfg.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
		}
		cfg.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if !bytes.Equal(key.Marshal(), want.Marshal()) {
				return fmt.Errorf("host key %s does not match the pinned key", ssh.FingerprintSHA256(key))
			}
			return nil
		}
	} else {
		cfg.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
			*fingerprint = ssh.FingerprintSHA256(key)
			return nil
		}
	}
	return cfg, fingerprint, nil
}

// sftpSSHErr shortens SSH handshake errors.
func sftpSSHErr(err error) string {
	msg := err.Error()
	if strings.Contains(msg, "unable to authenticate") {
		return "authentication failed"
	}
	if strings.Contains(msg, "does not match the pinned key") {
		_, after, _ := strings.Cut(msg, "host key ")
		return "host key " + after
	}
	return netErrText(err)
}

func sftpWrite(w io.Writer, typ byte, payload []byte) error {
	b := make([]byte, 5, 5+len(payload))
	binary.BigEndian.PutUint32(b, uint32(1+len(payload)))
	b[4] = typ
	_, err := w.Write(append(b, payload...))
	return err
}

func sftpRead(r io.Reader) (byte, []byte, error) {
	var l [4]byte
	if _, err := io.ReadFull(r, l[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(l[:])
	if n < 1 || n > 256*1024 {
		return 0, nil, fmt.Errorf("bad SFTP packet length %d", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return 0, nil, err
	}
	return b[0], b[1:], nil
}

func sftpAppendString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

func sftpString(b []byte) (string, []byte) {
	if len(b) < 4 {
		return "", nil
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return "", nil
	}
	return string(b[4 : 4+n]), b[4+n:]
}

// sftpKind says " (directory)" or " (file)" from STAT attributes with
// permissions.
func sftpKind(attrs []byte) string {
	if len(attrs) < 4 {
		return ""
	}
	flags := binary.BigEndian.Uint32(attrs)
	off := 4
	if flags&sftpAttrSize != 0 {
		off += 8
	}
	if flags&sftpAttrUIDGID != 0 {
		off += 8
	}
	if flags&sftpAttrPermissions == 0 || len(attrs) < off+4 {
		return ""
	}
	switch binary.BigEndian.Uint32(attrs[off:]) & 0o170000 {
	case 0o040000:
		return " (directory)"
	case 0o100000:
		return " (file)"
	}
	return ""
}
