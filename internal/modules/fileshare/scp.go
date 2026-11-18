package fileshare

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"wemanageit/internal/hostinfo"
)

// The legacy SCP protocol (design §6.1), for `scp -O`: `scp -t` receives
// files from the client, `scp -f` sends them. OpenSSH 9 and later use SFTP
// for scp anyway. Names in the stream are checked so a client cannot
// write outside the target folder, and every file goes through ShareFS.

type scpCommand struct {
	sink, source, recursive, dirTarget bool
	target                             string
}

// parseSCP reads an exec command such as `scp -r -t -- '/drop/my dir'`.
func parseSCP(cmd string) (scpCommand, error) {
	words, err := shellWords(cmd)
	if err != nil {
		return scpCommand{}, err
	}
	if len(words) < 2 || words[0] != "scp" {
		return scpCommand{}, scpErr("only scp may be run")
	}
	var c scpCommand
	var rest []string
	flags := true
	for _, w := range words[1:] {
		if flags && w == "--" {
			flags = false
			continue
		}
		if flags && strings.HasPrefix(w, "-") && len(w) > 1 {
			for _, f := range w[1:] {
				switch f {
				case 't':
					c.sink = true
				case 'f':
					c.source = true
				case 'r':
					c.recursive = true
				case 'd':
					c.dirTarget = true
				case 'p', 'v', 'q':
				default:
					return c, scpErr("scp option -" + string(f) + " is not supported")
				}
			}
			continue
		}
		flags = false
		rest = append(rest, w)
	}
	if c.sink == c.source || len(rest) != 1 {
		return c, scpErr("scp needs one of -t or -f and one path")
	}
	c.target = rest[0]
	if c.target == "" || c.target == "." || c.target == "~" {
		c.target = "/"
	}
	return c, nil
}

// shellWords splits a command as a POSIX shell would for plain words,
// single and double quotes and backslashes; anything else is refused.
func shellWords(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	in := false
	quote := rune(0)
	escaped := false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '\\':
				escaped = true
			default:
				cur.WriteRune(r)
			}
		case r == '\\':
			escaped, in = true, true
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		case strings.ContainsRune("|&;<>()$`*?[]{}!\n", r):
			return nil, scpErr("the command contains shell syntax")
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 || escaped {
		return nil, scpErr("unterminated quote")
	}
	if in {
		out = append(out, cur.String())
	}
	return out, nil
}

// scpName checks a name in the stream: one name, not . or ...
func scpName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return scpErr("invalid name in the scp stream: " + strconv.Quote(name))
	}
	return nil
}

type scpConn struct {
	r *bufio.Reader
	w io.Writer
}

func (c scpConn) ok() error { _, err := c.w.Write([]byte{0}); return err }

// warn sends a non-fatal error the client prints before going on.
func (c scpConn) warn(msg string) error {
	_, err := c.w.Write([]byte("\x01scp: " + strings.ReplaceAll(msg, "\n", " ") + "\n"))
	return err
}

func (c scpConn) fatal(msg string) {
	_, _ = c.w.Write([]byte("\x02scp: " + strings.ReplaceAll(msg, "\n", " ") + "\n"))
}

// ack reads the other side's answer: 0 is fine, 1 and 2 carry a message.
func (c scpConn) ack() error {
	b, err := c.r.ReadByte()
	if err != nil {
		return err
	}
	if b == 0 {
		return nil
	}
	line, _ := c.r.ReadString('\n')
	if b == 1 {
		return &scpWarning{strings.TrimSpace(line)}
	}
	return scpErr(strings.TrimSpace(line))
}

type scpWarning struct{ msg string }

func (w *scpWarning) Error() string { return w.msg }

// message is a short reason for the client.
func message(err error) string {
	var h *hostinfo.Error
	if errors.As(err, &h) {
		return h.Message
	}
	var he *httpError
	if errors.As(err, &he) {
		return he.msg
	}
	return "the operation failed"
}

// serveSCP runs one scp command; the answer is the exit status.
func (m *Module) serveSCP(ctx context.Context, s *Session, cmd scpCommand, rw io.ReadWriter) int {
	c := scpConn{r: bufio.NewReaderSize(rw, 64<<10), w: rw}
	var err error
	if cmd.sink {
		err = m.scpSink(ctx, s, cmd, c)
	} else {
		err = m.scpSource(ctx, s, cmd, c)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		c.fatal(message(err))
		return 1
	}
	return 0
}

// scpSink receives files into cmd.target.
func (m *Module) scpSink(ctx context.Context, s *Session, cmd scpCommand, c scpConn) error {
	target, err := CleanPath(cmd.target)
	if err != nil {
		return err
	}
	// Is the target a folder (files go inside it) or a file name?
	targetDir := true
	if fs, rest, err := s.Resolve(ctx, target); err == nil && fs != nil && rest != "/" {
		e, err := fs.Stat(ctx, rest)
		targetDir = err == nil && e.Type == "directory"
		if !targetDir && cmd.dirTarget {
			return &hostinfo.Error{Status: 400, Message: target + ": not a folder"}
		}
	} else if err != nil {
		return err
	}
	if err := c.ok(); err != nil {
		return err
	}
	dirs := []string{target}
	first := true
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && line == "" {
				return nil
			}
			return err
		}
		if len(line) > 4096+64 {
			return scpErr("the scp header is too long")
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			return scpErr("empty scp header")
		}
		cwd := dirs[len(dirs)-1]
		switch line[0] {
		case 'T':
			if err := c.ok(); err != nil {
				return err
			}
		case 'E':
			if len(dirs) == 1 {
				return scpErr("unbalanced end of folder")
			}
			dirs = dirs[:len(dirs)-1]
			if err := c.ok(); err != nil {
				return err
			}
		case 'D':
			if !cmd.recursive {
				return scpErr("received a folder without -r")
			}
			_, _, name, err := scpHeader(line)
			if err != nil {
				return err
			}
			dir := path.Join(cwd, name)
			if first && !targetDir {
				dir = target
			}
			first = false
			fs, rest, err := s.Resolve(ctx, dir)
			if err == nil && (fs == nil || rest == "/") {
				err = errRootReadOnly
			}
			if err == nil {
				if e, serr := fs.Stat(ctx, rest); serr != nil {
					err = fs.Mkdir(ctx, rest)
				} else if e.Type != "directory" {
					err = &hostinfo.Error{Status: 409, Message: dir + ": a file with that name exists"}
				}
			}
			if err != nil {
				return err
			}
			dirs = append(dirs, dir)
			if err := c.ok(); err != nil {
				return err
			}
		case 'C':
			_, size, name, err := scpHeader(line)
			if err != nil {
				return err
			}
			file := path.Join(cwd, name)
			if first && !targetDir {
				file = target
			}
			first = false
			if err := m.scpReceive(ctx, s, c, file, size); err != nil {
				return err
			}
		case 1, 2:
			return scpErr(strings.TrimSpace(line[1:]))
		default:
			return scpErr("unknown scp header")
		}
	}
}

// scpHeader parses "C0644 1234 name" or "D0755 0 name".
func scpHeader(line string) (mode string, size int64, name string, err error) {
	f := strings.SplitN(line[1:], " ", 3)
	if len(f) != 3 || len(f[0]) != 4 {
		return "", 0, "", scpErr("invalid scp header")
	}
	size, err = strconv.ParseInt(f[1], 10, 64)
	if err != nil || size < 0 {
		return "", 0, "", scpErr("invalid size in the scp header")
	}
	if err = scpName(f[2]); err != nil {
		return "", 0, "", err
	}
	return f[0], size, f[2], nil
}

// scpReceive reads one file of size bytes. A refusal before the data is
// a warning the client prints, and it skips the file.
func (m *Module) scpReceive(ctx context.Context, s *Session, c scpConn, file string, size int64) error {
	fs, rest, err := s.Resolve(ctx, file)
	if err == nil && (fs == nil || rest == "/") {
		err = errRootReadOnly
	}
	var up *ShareUpload
	if err == nil {
		up, err = fs.Create(ctx, rest, size, CreateOptions{})
	}
	if err != nil {
		return c.warn(file + ": " + message(err))
	}
	if err := c.ok(); err != nil {
		up.Abort(ctx, "the connection ended")
		return err
	}
	buf := make([]byte, 256<<10)
	var off int64
	var werr error
	for off < size {
		n := int64(len(buf))
		if size-off < n {
			n = size - off
		}
		k, err := io.ReadFull(c.r, buf[:n])
		if werr == nil && k > 0 {
			_, werr = up.WriteAt(buf[:k], off)
		}
		off += int64(k)
		if err != nil {
			up.Abort(ctx, "the connection ended")
			return err
		}
	}
	if err := c.ack(); err != nil {
		up.Abort(ctx, "the client reported an error")
		return err
	}
	if werr != nil {
		up.Abort(ctx, "")
		return c.warn(file + ": " + message(werr))
	}
	if _, err := up.Commit(ctx); err != nil {
		return c.warn(file + ": " + message(err))
	}
	return c.ok()
}

// scpSource sends cmd.target (a file, or a folder with -r).
func (m *Module) scpSource(ctx context.Context, s *Session, cmd scpCommand, c scpConn) error {
	if err := c.ack(); err != nil {
		return err
	}
	fs, rest, err := s.Resolve(ctx, cmd.target)
	if err != nil {
		return err
	}
	if fs == nil {
		return &hostinfo.Error{Status: 400, Message: "Copy from inside a share, such as /" + "share-name/folder"}
	}
	var e Entry
	if rest == "/" {
		e = rootEntry(fs.Access)
	} else if e, err = fs.Stat(ctx, rest); err != nil {
		return err
	}
	name := path.Base(rest)
	if rest == "/" {
		name = fs.Access.Share.Slug
	}
	return m.scpSend(ctx, fs, cmd, c, rest, name, e, 0)
}

func (m *Module) scpSend(ctx context.Context, fs *ShareFS, cmd scpCommand, c scpConn, p, name string, e Entry, depth int) error {
	switch e.Type {
	case "directory":
		if !cmd.recursive {
			return c.warn(name + ": a folder (use -r)")
		}
		if depth > 64 {
			return c.warn(name + ": folders nested too deep")
		}
		list, err := fs.List(ctx, p)
		if err != nil {
			return c.warn(name + ": " + message(err))
		}
		if _, err := fmt.Fprintf(c.w, "D0755 0 %s\n", name); err != nil {
			return err
		}
		if err := c.ack(); err != nil {
			return err
		}
		for _, child := range list {
			if err := m.scpSend(ctx, fs, cmd, c, path.Join(p, child.Name), child.Name, child, depth+1); err != nil {
				var w *scpWarning
				if !errors.As(err, &w) {
					return err
				}
			}
		}
		if _, err := c.w.Write([]byte("E\n")); err != nil {
			return err
		}
		return c.ack()
	case "file":
		f, size, clean, err := fs.Open(ctx, p)
		if err != nil {
			return c.warn(name + ": " + message(err))
		}
		defer f.Close()
		if _, err := fmt.Fprintf(c.w, "C0644 %d %s\n", size, name); err != nil {
			return err
		}
		if err := c.ack(); err != nil {
			return err
		}
		n, err := io.Copy(c.w, io.NewSectionReader(f, 0, size))
		if err == nil && n < size {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			fs.Record(ctx, "download", clean, n, "partial: "+err.Error())
			return err
		}
		if err := c.ok(); err != nil {
			return err
		}
		err = c.ack()
		result := "success"
		if err != nil {
			result = "failed: " + err.Error()
		}
		fs.Record(ctx, "download", clean, n, result)
		return err
	}
	return c.warn(name + ": not a regular file")
}

// scpErr is a problem with the scp stream or command, told to the client.
func scpErr(msg string) error { return &hostinfo.Error{Status: 400, Message: msg} }
