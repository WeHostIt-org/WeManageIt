package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Log collection (§5.2): the journal, files and containers, each at all,
// errors only (warnings and above) or off, with secrets masked before
// anything leaves the server.

// severityRank orders severities; "" (unknown) ranks lowest.
var severityRank = map[string]int{"trace": 1, "debug": 2, "info": 3, "warn": 4, "error": 5, "fatal": 6}

// levelWord maps a level word, in any case, to a severity.
func levelWord(w string) string {
	switch strings.ToLower(w) {
	case "fatal", "panic", "emerg", "emergency", "alert":
		return "fatal"
	case "error", "err", "crit", "critical", "severe", "e":
		return "error"
	case "warn", "warning", "w":
		return "warn"
	case "info", "information", "informational", "notice", "i":
		return "info"
	case "debug", "d":
		return "debug"
	case "trace":
		return "trace"
	}
	return ""
}

var (
	// Structured levels: JSON, logfmt, bracketed (nginx, PHP) and klog.
	levelJSON    = regexp.MustCompile(`(?i)"(?:level|lvl|severity|loglevel|log\.level|levelname)"\s*:\s*"([a-z]+)"`)
	levelKV      = regexp.MustCompile(`(?i)(?:^|[\s,{])(?:level|lvl|severity)=["']?([a-z]+)`)
	levelBracket = regexp.MustCompile(`(?i)\[(emerg|alert|crit|critical|error|err|warn|warning|notice|info|debug|fatal|panic)\]`)
	levelKlog    = regexp.MustCompile(`^([IWEF])\d{4} \d\d:\d\d:\d\d`)
	// Unstructured signs, in decreasing severity.
	signFatal = regexp.MustCompile(`(?:^|\s)panic: |(?i)\bfatal\b`)
	signError = regexp.MustCompile(`\b\w*Exception\b|\b[A-Z]\w*Error:|Traceback \(most recent call last\)`)
	signUpper = regexp.MustCompile(`\b(FATAL|PANIC|EMERG|ALERT|CRITICAL|CRIT|SEVERE|ERROR|ERR|WARNING|WARN|INFO|NOTICE|DEBUG|TRACE)\b`)
	// On stderr, plain words count too.
	signStderrError = regexp.MustCompile(`(?i)\b(error|failed|failure|critical|exception|traceback|denied|refused)\b`)
	signStderrWarn  = regexp.MustCompile(`(?i)\b(warn|warning|deprecated)\b`)
)

// textSeverity detects a line's level from its text. A structured level
// wins over words elsewhere in the line; on stderr, plain words such as
// "failed" count as well.
func textSeverity(body string, stderr bool) string {
	for _, re := range []*regexp.Regexp{levelJSON, levelKV, levelBracket, levelKlog} {
		if m := re.FindStringSubmatch(body); m != nil {
			if sev := levelWord(m[1]); sev != "" {
				return sev
			}
		}
	}
	switch {
	case signFatal.MatchString(body):
		return "fatal"
	case signError.MatchString(body):
		return "error"
	}
	if m := signUpper.FindStringSubmatch(body); m != nil {
		return levelWord(m[1])
	}
	if stderr {
		switch {
		case signStderrError.MatchString(body):
			return "error"
		case signStderrWarn.MatchString(body):
			return "warn"
		}
	}
	return ""
}

// journalSeverity maps a syslog priority (0 emerg … 7 debug).
func journalSeverity(priority int) string {
	switch {
	case priority < 0:
		return ""
	case priority <= 1:
		return "fatal"
	case priority <= 3:
		return "error"
	case priority == 4:
		return "warn"
	case priority <= 6:
		return "info"
	}
	return "debug"
}

// logSeverity is a line's severity from the journal priority (-1 when
// there is none), its stream ("stderr" or other) and its text: whichever
// is more severe.
func logSeverity(body, stream string, priority int) string {
	sev := journalSeverity(priority)
	if text := textSeverity(body, stream == "stderr"); severityRank[text] > severityRank[sev] {
		sev = text
	}
	return sev
}

// keepSeverity reports whether a mode keeps a line: "errors" keeps
// warnings and above.
func keepSeverity(mode, sev string) bool {
	switch mode {
	case "all":
		return true
	case "errors":
		return severityRank[sev] >= severityRank["warn"]
	}
	return false
}

const redacted = "[REDACTED]"

var redactions = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?s)-----BEGIN ([A-Z0-9 ]*)PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`), "-----BEGIN ${1}PRIVATE KEY-----" + redacted + "-----END ${1}PRIVATE KEY-----"},
	{regexp.MustCompile(`(?i)(\bauthorization["']?\s*[:=]\s*["']?)[^"'\r\n,}]+`), "${1}" + redacted},
	{regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9\-._~+/]+=*`), "${1}" + redacted},
	{regexp.MustCompile(`\b((?:AKIA|ASIA|AGPA|AIDA|AROA|ANPA)[0-9A-Z]{16})\b`), redacted},
	{regexp.MustCompile(`(?i)([\w.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credentials?)[\w.-]*(?:["']?\s*[=:]\s*["']?))([^\s"'&,;}]+)`), "${1}" + redacted},
	{regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+):[^/\s@]+@`), "${1}:" + redacted + "@"},
}

// redactSecrets masks bearer tokens, password=, secret=, token= and similar
// values, AWS access keys, private key blocks, Authorization header values
// and passwords in URLs.
func redactSecrets(s string) string {
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

// keepLog classifies a line, keeps it when its mode does, and masks
// secrets in what is kept.
func (o *observer) keepLog(mode string, redact bool, e agentprotocol.LogEntry, stream string, priority int) {
	if len(e.Body) > maxLogLine {
		e.Body = e.Body[:maxLogLine]
	}
	e.Severity = logSeverity(e.Body, stream, priority)
	if !keepSeverity(mode, e.Severity) {
		return
	}
	if redact {
		e.Body = redactSecrets(e.Body)
		for k, v := range e.Attrs {
			e.Attrs[k] = redactSecrets(v)
		}
	}
	o.buf.addLog(e)
	o.notify()
}

// readLines calls f for each line of r. Lines longer than max are cut
// (truncate) or skipped.
func readLines(r io.Reader, max int, truncate bool, f func([]byte)) {
	br := bufio.NewReaderSize(r, 64<<10)
	var long []byte
	skipping := false
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			if skipping {
				if chunk[len(chunk)-1] == '\n' {
					skipping = false
				}
			} else {
				long = append(long, chunk...)
				if long[len(long)-1] == '\n' {
					f(bytes.TrimRight(long, "\r\n"))
					long = long[:0]
				} else if len(long) > max {
					if truncate {
						f(long[:max])
					}
					long, skipping = long[:0], true
				}
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if len(long) > 0 && !skipping {
				f(bytes.TrimRight(long, "\r\n"))
			}
			return
		}
	}
}

// journal follows the journal through journalctl (no cgo, no
// libsystemd), from the stored cursor, restarting it when it exits.
func (o *observer) journal(ctx context.Context, src observeSource, redact bool) {
	bin, err := exec.LookPath("journalctl")
	if err != nil {
		slog.WarnContext(ctx, "Logs: journalctl is not available; the journal is not collected")
		return
	}
	dir := ""
	if root := o.c.config.HostRoot; root != "" && root != "/" {
		if st, err := os.Stat(filepath.Join(root, "var", "log", "journal")); err == nil && st.IsDir() {
			dir = filepath.Join(root, "var", "log", "journal")
		}
	}
	for ctx.Err() == nil {
		o.pos.mu.Lock()
		cursor := o.pos.Journal
		o.pos.mu.Unlock()
		cmd := exec.CommandContext(ctx, bin, journalArgs(cursor, src.Units, dir)...)
		platform.IsolateCommand(cmd)
		cmd.WaitDelay = 2 * time.Second
		stdout, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			readLines(stdout, 1<<20, false, func(line []byte) {
				e, priority, cursor, ok := parseJournal(line)
				if !ok {
					return
				}
				if cursor != "" {
					o.pos.update(func(p *positions) { p.Journal = cursor })
				}
				o.keepLog(src.Mode, redact, e, "", priority)
			})
			err = cmd.Wait()
		}
		if ctx.Err() == nil && err != nil {
			slog.ErrorContext(ctx, "Logs: journalctl failed", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(telemetryFlush):
		}
	}
}

// journalArgs follows the journal after cursor, or from now without one.
func journalArgs(cursor string, units []string, dir string) []string {
	args := []string{"--output=json", "--follow", "--no-pager", "--quiet"}
	if cursor != "" {
		args = append(args, "--after-cursor="+cursor)
	} else {
		args = append(args, "--lines=0")
	}
	if dir != "" {
		args = append(args, "--directory="+dir)
	}
	for _, u := range units {
		if u != "" && !strings.HasPrefix(u, "-") {
			args = append(args, "--unit="+u)
		}
	}
	return args
}

// parseJournal reads one entry of journalctl --output=json: the line,
// its priority (-1 when absent) and its cursor.
func parseJournal(line []byte) (agentprotocol.LogEntry, int, string, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(line, &fields) != nil {
		return agentprotocol.LogEntry{}, 0, "", false
	}
	str := func(k string) string {
		raw := fields[k]
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		// Binary fields come as arrays of bytes.
		var b []byte
		var ints []int
		if json.Unmarshal(raw, &ints) == nil {
			for _, n := range ints {
				b = append(b, byte(n))
			}
			return string(b)
		}
		return ""
	}
	e := agentprotocol.LogEntry{Body: strings.TrimRight(str("MESSAGE"), "\n"), Labels: map[string]string{"source": "journald"}}
	if us, err := strconv.ParseInt(str("__REALTIME_TIMESTAMP"), 10, 64); err == nil {
		e.T = us * 1000
	} else {
		e.T = time.Now().UnixNano()
	}
	unit := str("_SYSTEMD_UNIT")
	if unit == "" {
		unit = str("UNIT")
	}
	for k, v := range map[string]string{"unit": unit, "syslog_identifier": str("SYSLOG_IDENTIFIER")} {
		if v != "" {
			e.Labels[k] = v
		}
	}
	if pid := str("_PID"); pid != "" {
		e.Attrs = map[string]string{"pid": pid}
	}
	priority := -1
	if p, err := strconv.Atoi(str("PRIORITY")); err == nil {
		priority = p
	}
	return e, priority, str("__CURSOR"), true
}

// deniedLogPaths are never read, whatever the allowlist says.
var deniedLogPaths = []string{"/etc/shadow", "/etc/gshadow", "/etc/shadow-", "/etc/gshadow-", "/etc/sudoers", "/etc/security/opasswd"}

// /root and Docker's container directories (config.v2.json holds every
// container's environment) are refused whatever Core allows (Security 18).
var deniedLogDirs = []string{"/etc/ssl/private", "/etc/ssh", "/etc/sudoers.d", "/proc", "/sys", "/dev", "/run/secrets", "/var/lib/wemanageit", "/var/lib/wemanageit-agent", "/etc/wemanageit",
	"/root", "/etc/docker", "/var/lib/docker/containers"}

// slashPath is p cleaned with forward slashes.
func slashPath(p string) string { return path.Clean(filepath.ToSlash(p)) }

func withinDir(p, dir string) bool {
	dir = strings.TrimSuffix(dir, "/")
	return p == dir || strings.HasPrefix(p, dir+"/") || dir == ""
}

// allowedLogPath reports whether a file (a host path) may be read: inside
// an allowed path (a directory or glob), and not a secret store, an SSH
// directory or the agent's own state (extra).
func allowedLogPath(p string, allow, extraDenied []string) bool {
	p = slashPath(p)
	for _, d := range deniedLogPaths {
		if p == d {
			return false
		}
	}
	for _, d := range append(append([]string(nil), deniedLogDirs...), extraDenied...) {
		if withinDir(p, slashPath(d)) {
			return false
		}
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".ssh" || part == ".gnupg" || part == ".aws" || part == ".docker" || part == ".kube" {
			return false
		}
	}
	for _, a := range allow {
		if a == "" {
			continue
		}
		a = slashPath(a)
		if withinDir(p, a) {
			return true
		}
		if ok, _ := path.Match(a, p); ok {
			return true
		}
	}
	return false
}

// tailedFile is a file being followed.
type tailedFile struct {
	host    string // the path on the host
	f       *os.File
	info    os.FileInfo
	off     int64
	partial []byte
	pending string
	pendAt  int64
}

// fileTailer follows the files one source names.
type fileTailer struct {
	o        *observer
	src      observeSource
	allow    []string
	denied   []string
	hostRoot string
	start    *regexp.Regexp
	redact   bool
	files    map[string]*tailedFile
}

const maxTailedFiles = 256

func (o *observer) newFileTailer(src observeSource, allow []string, redact bool) *fileTailer {
	t := &fileTailer{o: o, src: src, allow: allow, redact: redact, files: map[string]*tailedFile{}}
	if src.Pattern != "" {
		t.start, _ = regexp.Compile(src.Pattern)
	}
	if root := o.c.config.HostRoot; root != "" && root != "/" {
		t.hostRoot = root
	}
	if o.c.config.StateFile != "" {
		t.denied = []string{filepath.Dir(o.c.config.StateFile)}
	}
	return t
}

// files follows a file source: new data every second, new files every
// telemetryFlush.
func (o *observer) files(ctx context.Context, src observeSource, allow []string, redact bool) {
	t := o.newFileTailer(src, allow, redact)
	defer t.close()
	t.scan(true)
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	last := o.now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
		if o.now().Sub(last) >= telemetryFlush {
			t.scan(false)
			last = o.now()
		}
		t.poll()
	}
}

func (t *fileTailer) close() {
	for _, tf := range t.files {
		t.flush(tf)
		tf.f.Close()
	}
	t.files = map[string]*tailedFile{}
}

// real is where the agent reads a host path.
func (t *fileTailer) real(host string) string {
	if t.hostRoot == "" {
		return filepath.FromSlash(host)
	}
	return filepath.Join(t.hostRoot, filepath.FromSlash(host))
}

// host is the host path of a path the agent reads, or "" outside the host root.
func (t *fileTailer) host(real string) string {
	if t.hostRoot == "" {
		return slashPath(real)
	}
	rel, err := filepath.Rel(t.hostRoot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return "/" + filepath.ToSlash(rel)
}

// scan opens the files the source's globs match. On the first scan a file
// with no stored position is followed from its end; files that appear
// later are read from their start.
func (t *fileTailer) scan(initial bool) {
	for _, pattern := range t.src.Paths {
		matches, _ := filepath.Glob(t.real(slashPath(pattern)))
		for _, real := range matches {
			if len(t.files) >= maxTailedFiles {
				return
			}
			host := t.host(real)
			if host == "" || t.files[host] != nil {
				continue
			}
			t.open(host, real, initial)
		}
	}
}

// open opens a file to follow, at its first scan and again after every
// rotation (Security 18: a reopen must not skip the checks, or a local user
// who can write in a followed directory swaps the log for a link to
// /etc/shadow). The path, and where its links lead, must be allowed; the
// file opened must be the one the links lead to after opening (no swap in
// between), a regular file, and have no other hard links.
func (t *fileTailer) open(host, real string, initial bool) *tailedFile {
	if !allowedLogPath(host, t.allow, t.denied) {
		return nil
	}
	f, err := os.Open(real)
	if err != nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || fileLinks(info) > 1 {
		f.Close()
		return nil
	}
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		f.Close()
		return nil
	}
	rh := t.host(resolved)
	target, err := os.Stat(resolved)
	if rh == "" || !allowedLogPath(rh, t.allow, t.denied) || err != nil || !os.SameFile(info, target) {
		f.Close()
		return nil
	}
	tf := &tailedFile{host: host, f: f, info: info}
	t.o.pos.mu.Lock()
	saved, ok := t.o.pos.Files[host]
	t.o.pos.mu.Unlock()
	ino, hasIno := fileInode(info)
	switch {
	case ok && (!hasIno || saved.Inode == ino) && saved.Offset <= info.Size():
		tf.off = saved.Offset
	case initial:
		tf.off = info.Size()
	}
	if _, err = f.Seek(tf.off, io.SeekStart); err != nil {
		f.Close()
		return nil
	}
	t.files[host] = tf
	t.record(tf)
	return tf
}

func (t *fileTailer) record(tf *tailedFile) {
	ino, _ := fileInode(tf.info)
	off := tf.off - int64(len(tf.partial))
	t.o.pos.update(func(p *positions) { p.Files[tf.host] = filePos{Inode: ino, Offset: off} })
}

// poll reads what was appended to each file, following rotation (a new
// file at the path: the old one is read to its end first) and truncation.
func (t *fileTailer) poll() {
	for host, tf := range t.files {
		real := t.real(host)
		cur, err := os.Stat(real)
		switch {
		case err != nil:
			// Removed: finish it; it is opened again if it comes back.
			t.read(tf)
			t.flush(tf)
			tf.f.Close()
			delete(t.files, host)
			continue
		case !os.SameFile(tf.info, cur):
			t.read(tf)
			t.flush(tf)
			tf.f.Close()
			delete(t.files, host)
			t.o.pos.update(func(p *positions) { delete(p.Files, host) })
			if next := t.open(host, real, false); next != nil {
				t.read(next)
			}
			continue
		case cur.Size() < tf.off:
			// Truncated in place (copytruncate).
			t.flush(tf)
			tf.off, tf.partial = 0, nil
			_, _ = tf.f.Seek(0, io.SeekStart)
		}
		if !t.read(tf) {
			t.flush(tf)
		}
	}
}

// read consumes new data and reports whether there was any.
func (t *fileTailer) read(tf *tailedFile) bool {
	buf := make([]byte, 256<<10)
	got := false
	for total := 0; total < 4<<20; {
		n, err := tf.f.Read(buf)
		if n > 0 {
			got = true
			total += n
			tf.off += int64(n)
			data := append(tf.partial, buf[:n]...)
			for {
				i := bytes.IndexByte(data, '\n')
				if i < 0 {
					break
				}
				t.line(tf, string(bytes.TrimRight(data[:i], "\r")))
				data = data[i+1:]
			}
			if len(data) > maxLogLine {
				t.line(tf, string(data[:maxLogLine]))
				data = nil
			}
			tf.partial = append([]byte(nil), data...)
		}
		if err != nil || n == 0 {
			break
		}
	}
	if got {
		t.record(tf)
	}
	return got
}

// line handles one complete line, joining continuation lines to the
// entry they belong to when the source has a multiline start pattern.
func (t *fileTailer) line(tf *tailedFile, s string) {
	if t.start == nil {
		t.emit(tf, s, t.o.now().UnixNano())
		return
	}
	if tf.pending == "" || t.start.MatchString(s) {
		t.flush(tf)
		tf.pending, tf.pendAt = s, t.o.now().UnixNano()
		return
	}
	if len(tf.pending)+len(s) < maxLogLine {
		tf.pending += "\n" + s
	}
}

func (t *fileTailer) flush(tf *tailedFile) {
	if tf.pending != "" {
		t.emit(tf, tf.pending, tf.pendAt)
		tf.pending = ""
	}
}

func (t *fileTailer) emit(tf *tailedFile, s string, at int64) {
	t.o.keepLog(t.src.Mode, t.redact, agentprotocol.LogEntry{T: at, Labels: map[string]string{"source": "file", "filename": tf.host}, Body: s}, "", -1)
}
