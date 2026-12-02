package fileshare

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"path"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/platform"
)

// Transfers (the File Transfer node, §12.3) copy between shares and File
// Connections as the run's user: a share end through ShareFS with their
// own grants (protocol job), so quota, hidden files and Activity apply; a
// File Connection end needs File sharing management and use of its
// Credential, like browsing it.

const (
	// maxTransferFiles bounds one run's walk of the source.
	maxTransferFiles = 200_000
	// maxTransferActions is how many acted-on files a result lists.
	maxTransferActions = 1000
	trashFolder        = ".wmi-trash"
	// partPrefix starts the names of writes in progress on File
	// Connections (remote.go); agents' part files are .wmi-part-….
	partPrefix = "~wmi-part-"
)

func sortedKeys(m map[string]Entry) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// xend is one end of a transfer, paths absolute within it.
type xend interface {
	Stat(ctx context.Context, p string) (Entry, error)
	List(ctx context.Context, p string) ([]Entry, error)
	Open(ctx context.Context, p string) (File, int64, error)
	// Done records a finished read of p.
	Done(ctx context.Context, p string, n int64, err error)
	Create(ctx context.Context, p string, size int64) (xwriter, error)
	Mkdir(ctx context.Context, p string) error
	Remove(ctx context.Context, p string) error
	// Trash moves p to to, which may be hidden (.wmi-trash).
	Trash(ctx context.Context, p, to string) error
	// MkdirHidden makes a folder that may be hidden (.wmi-trash), and
	// StatHidden describes such a path.
	MkdirHidden(ctx context.Context, p string) error
	StatHidden(ctx context.Context, p string) (Entry, error)
}

type xwriter interface {
	io.WriterAt
	Commit(ctx context.Context) error
	Abort(why string)
}

// shareEnd is a share as the run's user may use it.
type shareEnd struct{ s *ShareFS }

func (e shareEnd) Stat(ctx context.Context, p string) (Entry, error) { return e.s.Stat(ctx, p) }
func (e shareEnd) List(ctx context.Context, p string) ([]Entry, error) {
	return e.s.List(ctx, p)
}
func (e shareEnd) Open(ctx context.Context, p string) (File, int64, error) {
	f, n, _, err := e.s.Open(ctx, p)
	return f, n, err
}
func (e shareEnd) Done(ctx context.Context, p string, n int64, err error) {
	e.s.Record(ctx, "download", p, n, outcome(err))
}
func (e shareEnd) Create(ctx context.Context, p string, size int64) (xwriter, error) {
	u, err := e.s.Create(ctx, p, size, CreateOptions{})
	if err != nil {
		return nil, err
	}
	return shareWriter{u}, nil
}
func (e shareEnd) Mkdir(ctx context.Context, p string) error  { return e.s.Mkdir(ctx, p) }
func (e shareEnd) Remove(ctx context.Context, p string) error { return e.s.Remove(ctx, p, false) }
func (e shareEnd) Trash(ctx context.Context, p, to string) error {
	if !e.s.Access.Caps.Modify {
		e.s.Refused(ctx, "rename", p, "level does not allow changes")
		return errDenied
	}
	if _, err := e.s.clean(p); err != nil {
		return err
	}
	err := e.s.fs.Rename(ctx, p, to, false)
	e.s.Record(ctx, "rename", p+" → "+to, 0, outcome(err))
	return err
}
func (e shareEnd) StatHidden(ctx context.Context, p string) (Entry, error) {
	return e.s.fs.Stat(ctx, p)
}
func (e shareEnd) MkdirHidden(ctx context.Context, p string) error {
	if !e.s.Access.Caps.Modify {
		return errDenied
	}
	return e.s.fs.Mkdir(ctx, p)
}

type shareWriter struct{ u *ShareUpload }

func (w shareWriter) WriteAt(b []byte, off int64) (int, error) { return w.u.WriteAt(b, off) }
func (w shareWriter) Commit(ctx context.Context) error {
	_, err := w.u.Commit(ctx)
	return err
}
func (w shareWriter) Abort(why string) { w.u.Abort(context.Background(), why) }

// connEnd is a File Connection, opened as the run's user.
type connEnd struct{ fs FS }

func (e connEnd) Stat(ctx context.Context, p string) (Entry, error)   { return e.fs.Stat(ctx, p) }
func (e connEnd) List(ctx context.Context, p string) ([]Entry, error) { return e.fs.List(ctx, p) }
func (e connEnd) Open(ctx context.Context, p string) (File, int64, error) {
	return e.fs.Open(ctx, p)
}
func (connEnd) Done(context.Context, string, int64, error) {}
func (e connEnd) Create(ctx context.Context, p string, _ int64) (xwriter, error) {
	w, err := e.fs.Create(ctx, p, CreateOptions{})
	if err != nil {
		return nil, err
	}
	return connWriter{w}, nil
}
func (e connEnd) Mkdir(ctx context.Context, p string) error  { return e.fs.Mkdir(ctx, p) }
func (e connEnd) Remove(ctx context.Context, p string) error { return e.fs.Remove(ctx, p, false) }
func (e connEnd) Trash(ctx context.Context, p, to string) error {
	return e.fs.Rename(ctx, p, to, false)
}
func (e connEnd) MkdirHidden(ctx context.Context, p string) error { return e.fs.Mkdir(ctx, p) }
func (e connEnd) StatHidden(ctx context.Context, p string) (Entry, error) {
	return e.fs.Stat(ctx, p)
}

type connWriter struct{ w Writer }

func (w connWriter) WriteAt(b []byte, off int64) (int, error) { return w.w.WriteAt(b, off) }
func (w connWriter) Commit(ctx context.Context) error {
	_, err := w.w.Commit(ctx)
	return err
}
func (w connWriter) Abort(string) { w.w.Abort() }

// userManages reports whether an account has File sharing management (an
// administrator, or the right), as the account is now.
func (m *Module) userManages(ctx context.Context, userID string) bool {
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&role); err != nil {
		return false
	}
	return role == "admin" || (m.HasRight != nil && m.HasRight(ctx, userID, Right))
}

// openEnd opens one end for c, for need: read, move (read and remove) or
// write.
func (m *Module) openEnd(ctx context.Context, c Caller, e flows.TransferEnd, need string) (xend, string, error) {
	base, err := CleanPath(e.Path)
	if err != nil {
		return nil, "", err
	}
	switch e.Kind {
	case "share":
		s, err := m.Get(ctx, e.ID)
		if err != nil {
			return nil, "", &hostinfo.Error{Status: 404, Message: "The share is not available"}
		}
		a, err := m.AccessTo(ctx, c, s.Slug)
		if err != nil {
			return nil, "", &hostinfo.Error{Status: 403, Message: c.Username + " has no access to share " + s.Name}
		}
		switch {
		case need == "write" && !a.Caps.Create:
			return nil, "", &hostinfo.Error{Status: 403, Message: c.Username + " may not write to share " + s.Name}
		case need != "write" && !a.Caps.Download:
			return nil, "", &hostinfo.Error{Status: 403, Message: c.Username + " may not read share " + s.Name}
		case need == "move" && !a.Caps.Modify:
			return nil, "", &hostinfo.Error{Status: 403, Message: c.Username + " may not remove files from share " + s.Name}
		}
		fs, err := m.OpenShare(ctx, a, c)
		if err != nil {
			return nil, "", err
		}
		return shareEnd{fs}, base, nil
	case "connection":
		if !m.userManages(ctx, c.UserID) {
			return nil, "", &hostinfo.Error{Status: 403, Message: "File Connections need File sharing management, which " + c.Username + " does not have"}
		}
		conn, err := m.connection(ctx, e.ID)
		if err != nil {
			return nil, "", &hostinfo.Error{Status: 404, Message: "The File Connection is not available"}
		}
		fs, err := m.openRemote(ctx, conn, c.UserID, "/")
		if err != nil {
			return nil, "", err
		}
		return connEnd{fs}, base, nil
	}
	return nil, "", &hostinfo.Error{Status: 400, Message: "An end is a share or a File Connection"}
}

// checkTransfer checks a spec's options.
func checkTransfer(s flows.TransferSpec) error {
	switch {
	case s.Mode != "copy" && s.Mode != "move" && s.Mode != "sync":
		return errors.New("mode is copy, move or sync")
	case s.Overwrite != "ifNewer" && s.Overwrite != "never" && s.Overwrite != "always":
		return errors.New("overwrite is ifNewer, never or always")
	case s.Verify != "size" && s.Verify != "sha256":
		return errors.New("verify is size or sha256")
	case s.MirrorDeletions && s.Mode != "sync":
		return errors.New("Mirror Deletions is for Sync only")
	case len(s.Include)+len(s.Exclude) > 100:
		return errors.New("give at most 100 patterns")
	}
	for _, p := range append(append([]string{}, s.Include...), s.Exclude...) {
		if _, err := path.Match(p, ""); err != nil || len(p) > 500 {
			return fmt.Errorf("%q is not a valid pattern", p)
		}
	}
	return nil
}

// patternMatch matches a pattern against a file's path relative to the
// folder (one with a slash) or its name.
func patternMatch(pattern, rel string) bool {
	rel = strings.TrimPrefix(rel, "/")
	if strings.Contains(pattern, "/") {
		ok, _ := path.Match(strings.TrimPrefix(pattern, "/"), rel)
		return ok
	}
	ok, _ := path.Match(pattern, path.Base(rel))
	return ok
}

// selected applies the include and exclude patterns.
func selected(s flows.TransferSpec, rel string) bool {
	if len(s.Include) > 0 {
		in := false
		for _, p := range s.Include {
			if patternMatch(p, rel) {
				in = true
				break
			}
		}
		if !in {
			return false
		}
	}
	for _, p := range s.Exclude {
		if patternMatch(p, rel) {
			return false
		}
	}
	return true
}

// walk lists every file under base, by path relative to it; trash and
// part files are left out.
func walk(ctx context.Context, e xend, base string) (map[string]Entry, error) {
	out := map[string]Entry{}
	queue := []string{"/"}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := queue[0]
		queue = queue[1:]
		list, err := e.List(ctx, path.Join(base, rel))
		if err != nil {
			if rel == "/" {
				return nil, err
			}
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		for _, x := range list {
			if (rel == "/" && x.Name == trashFolder) || strings.HasPrefix(x.Name, partPrefix) {
				continue
			}
			p := path.Join(rel, x.Name)
			switch x.Type {
			case "directory":
				queue = append(queue, p)
			case "file":
				if len(out) >= maxTransferFiles {
					return nil, fmt.Errorf("more than %d files; narrow the folder or the patterns", maxTransferFiles)
				}
				out[p] = x
			}
		}
	}
	return out, nil
}

// Transfer runs one transfer (flows.FileTransfers).
func (m *Module) Transfer(ctx context.Context, s flows.TransferSpec) (flows.TransferResult, error) {
	res := flows.TransferResult{DryRun: s.DryRun, Failures: []flows.TransferFailure{}}
	if err := checkTransfer(s); err != nil {
		return res, err
	}
	logf := s.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	username := s.Username
	if username == "" {
		_ = m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, s.UserID).Scan(&username)
	}
	c := Caller{UserID: s.UserID, Username: username, Protocol: "job", Session: "job:" + s.RunID}
	need := "read"
	if s.Mode == "move" {
		need = "move"
	}
	src, srcBase, err := m.openEnd(ctx, c, s.Source, need)
	if err != nil {
		return res, fmt.Errorf("source: %w", err)
	}
	dst, dstBase, err := m.openEnd(ctx, c, s.Target, "write")
	if err != nil {
		return res, fmt.Errorf("target: %w", err)
	}
	if s.Source.Kind == s.Target.Kind && s.Source.ID == s.Target.ID && overlaps(srcBase, dstBase) {
		return res, errors.New("the source and target folders overlap")
	}
	if e, err := dst.Stat(ctx, dstBase); err != nil || e.Type != "directory" {
		return res, errors.New("target: the folder does not exist")
	}
	files, err := walk(ctx, src, srcBase)
	if err != nil {
		return res, fmt.Errorf("source: %w", err)
	}
	logf("File Transfer: %d files in the source", len(files))
	t := &transferRun{m: m, s: s, src: src, dst: dst, srcBase: srcBase, dstBase: dstBase, res: &res, made: map[string]bool{"/": true}}
	now := time.Now()
	for _, rel := range sortedKeys(files) {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		e := files[rel]
		if !selected(s, rel) || (s.NewerThan > 0 && e.Modified.Before(now.Add(-s.NewerThan))) || (s.LargerThan > 0 && e.Size <= s.LargerThan) {
			continue
		}
		t.file(ctx, rel, e)
	}
	if s.MirrorDeletions {
		t.mirror(ctx, files, now)
	}
	logf("File Transfer: copied %d (%d bytes), skipped %d, moved %d, trashed %d, failed %d", res.Copied, res.Bytes, res.Skipped, res.Moved, res.Trashed, res.Failed)
	if !s.DryRun {
		m.finishTransfer(ctx, s, username, res)
	}
	return res, nil
}

// overlaps reports whether one folder is the other or inside it.
func overlaps(a, b string) bool {
	inside := func(x, y string) bool { return y == "/" || x == y || strings.HasPrefix(x, y+"/") }
	return inside(a, b) || inside(b, a)
}

type transferRun struct {
	m                *Module
	s                flows.TransferSpec
	src, dst         xend
	srcBase, dstBase string
	res              *flows.TransferResult
	made             map[string]bool
}

func (t *transferRun) fail(rel string, err error) {
	t.res.Failed++
	if len(t.res.Failures) < maxTransferActions {
		t.res.Failures = append(t.res.Failures, flows.TransferFailure{Path: rel, Error: remoteMessage(err)})
	}
}

func (t *transferRun) act(rel, action string, n int64) {
	if len(t.res.Actions) < maxTransferActions {
		t.res.Actions = append(t.res.Actions, flows.TransferAction{Path: rel, Action: action, Bytes: n})
	}
}

// mkdirAll makes the target's folders down to dir (relative).
func (t *transferRun) mkdirAll(ctx context.Context, dir string, hidden bool) error {
	if t.made[dir] {
		return nil
	}
	if err := t.mkdirAll(ctx, path.Dir(dir), hidden); err != nil {
		return err
	}
	full := path.Join(t.dstBase, dir)
	stat := t.dst.Stat
	if hidden {
		stat = t.dst.StatHidden
	}
	if e, err := stat(ctx, full); err == nil {
		if e.Type != "directory" {
			return fmt.Errorf("%s is a file, not a folder", dir)
		}
	} else {
		mk := t.dst.Mkdir
		if hidden {
			mk = t.dst.MkdirHidden
		}
		if err := mk(ctx, full); err != nil {
			return err
		}
	}
	t.made[dir] = true
	return nil
}

// file transfers one source file, if it should be.
func (t *transferRun) file(ctx context.Context, rel string, e Entry) {
	target := path.Join(t.dstBase, rel)
	action := "copy"
	if existing, err := t.dst.Stat(ctx, target); err == nil {
		switch {
		case existing.Type != "file":
			t.fail(rel, errors.New("the target has a folder of that name"))
			return
		case t.s.Overwrite == "never",
			t.s.Overwrite == "ifNewer" && !e.Modified.After(existing.Modified):
			t.res.Skipped++
			return
		}
		action = "replace"
	}
	if t.s.Mode == "move" {
		action = "move"
	}
	if t.s.DryRun {
		t.count(rel, action, e.Size)
		return
	}
	if err := t.mkdirAll(ctx, path.Dir(rel), false); err != nil {
		t.fail(rel, err)
		return
	}
	n, sum, err := t.copy(ctx, rel, e)
	if err == nil {
		err = t.verify(ctx, target, e.Size, n, sum)
	}
	if err != nil {
		t.fail(rel, err)
		return
	}
	if t.s.Mode == "move" {
		if err := t.src.Remove(ctx, path.Join(t.srcBase, rel)); err != nil {
			t.fail(rel, fmt.Errorf("copied, but not removed from the source: %w", err))
			return
		}
	}
	t.count(rel, action, n)
}

func (t *transferRun) count(rel, action string, n int64) {
	t.res.Copied++
	t.res.Bytes += n
	if action == "move" {
		t.res.Moved++
	}
	t.act(rel, action, n)
}

// offsetWriter writes a stream in order through WriteAt.
type offsetWriter struct {
	w   io.WriterAt
	off int64
}

func (o *offsetWriter) Write(b []byte) (int, error) {
	n, err := o.w.WriteAt(b, o.off)
	o.off += int64(n)
	return n, err
}

// copy streams one file into the target, hashing it on the way.
func (t *transferRun) copy(ctx context.Context, rel string, e Entry) (int64, []byte, error) {
	f, size, err := t.src.Open(ctx, path.Join(t.srcBase, rel))
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	w, err := t.dst.Create(ctx, path.Join(t.dstBase, rel), size)
	if err != nil {
		t.src.Done(ctx, path.Join(t.srcBase, rel), 0, err)
		return 0, nil, err
	}
	var h hash.Hash = sha256.New()
	n, err := io.Copy(io.MultiWriter(&offsetWriter{w: w}, h), &ctxReader{ctx: ctx, r: f})
	t.src.Done(ctx, path.Join(t.srcBase, rel), n, err)
	if err == nil && n != size {
		err = fmt.Errorf("read %d of %d bytes", n, size)
	}
	if err != nil {
		w.Abort(err.Error())
		return n, nil, err
	}
	if err := w.Commit(ctx); err != nil {
		return n, nil, err
	}
	return n, h.Sum(nil), nil
}

// verify checks what landed in the target: its size, and with sha256 its
// content read back.
func (t *transferRun) verify(ctx context.Context, target string, want, wrote int64, sum []byte) error {
	e, err := t.dst.Stat(ctx, target)
	if err != nil {
		return fmt.Errorf("could not verify: %w", err)
	}
	if e.Size != want || wrote != want {
		return fmt.Errorf("verification failed: the target has %d bytes, the source %d", e.Size, want)
	}
	if t.s.Verify != "sha256" {
		return nil
	}
	f, _, err := t.dst.Open(ctx, target)
	if err != nil {
		// A target that cannot be read back (Upload Only) is checked by size.
		if errors.Is(err, errDenied) {
			return nil
		}
		return fmt.Errorf("could not verify: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, &ctxReader{ctx: ctx, r: f})
	t.dst.Done(ctx, target, e.Size, err)
	if err != nil {
		return fmt.Errorf("could not verify: %w", err)
	}
	if !bytes.Equal(h.Sum(nil), sum) {
		return errors.New("verification failed: SHA-256 differs")
	}
	return nil
}

// mirror moves target files that are gone from the source (and that the
// patterns select) to .wmi-trash/<date>/ in the target folder.
func (t *transferRun) mirror(ctx context.Context, source map[string]Entry, now time.Time) {
	existing, err := walk(ctx, t.dst, t.dstBase)
	if err != nil {
		t.fail("/", fmt.Errorf("could not list the target: %w", err))
		return
	}
	day := path.Join("/", trashFolder, now.UTC().Format("2006-01-02"))
	for _, rel := range sortedKeys(existing) {
		if _, ok := source[rel]; ok || !selected(t.s, rel) {
			continue
		}
		if t.s.DryRun {
			t.res.Trashed++
			t.act(rel, "trash", existing[rel].Size)
			continue
		}
		to := path.Join(day, rel)
		if err := t.mkdirAll(ctx, path.Dir(to), true); err != nil {
			t.fail(rel, err)
			continue
		}
		if _, err := t.dst.StatHidden(ctx, path.Join(t.dstBase, to)); err == nil {
			to = path.Join(day, fmt.Sprintf("%s.%d", rel, now.Unix()))
		}
		if err := t.dst.Trash(ctx, path.Join(t.dstBase, rel), path.Join(t.dstBase, to)); err != nil {
			t.fail(rel, err)
			continue
		}
		t.res.Trashed++
		t.act(rel, "trash", existing[rel].Size)
	}
}

// ctxReader stops a copy when the run is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

// finishTransfer audits a run and keeps its summary on its Transfer Job.
func (m *Module) finishTransfer(ctx context.Context, s flows.TransferSpec, username string, res flows.TransferResult) {
	ctx = context.WithoutCancel(ctx)
	outcome := "success"
	if res.Failed > 0 {
		outcome = "failed"
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: username, ActorID: s.UserID, Action: "fileshare.transfer.run", Resource: s.FlowID,
		Outcome: outcome, Category: "access", Details: map[string]any{"run": s.RunID, "mode": s.Mode, "source": s.Source, "target": s.Target,
			"copied": res.Copied, "bytes": res.Bytes, "skipped": res.Skipped, "moved": res.Moved, "trashed": res.Trashed, "failed": res.Failed}}); err != nil {
		slog.ErrorContext(ctx, "File Sharing audit: writing failed", "error", err)
	}
	if s.FlowID == "" {
		return
	}
	first := ""
	if len(res.Failures) > 0 {
		first = res.Failures[0].Path + ": " + res.Failures[0].Error
	}
	summary := map[string]any{"run": s.RunID, "at": time.Now().UTC(), "copied": res.Copied, "bytes": res.Bytes, "skipped": res.Skipped,
		"moved": res.Moved, "trashed": res.Trashed, "failed": res.Failed, "firstFailure": first}
	if _, err := m.DB.Exec(ctx, `UPDATE file_transfer_jobs SET runs=(SELECT coalesce(jsonb_agg(x),'[]') FROM (SELECT x FROM jsonb_array_elements(jsonb_build_array($2::jsonb)||runs) x LIMIT 20) y)
 WHERE flow_id::text=$1`, s.FlowID, summary); err != nil {
		slog.ErrorContext(ctx, "File Sharing transfer job: saving the run summary failed", "flow_id", s.FlowID, "error", err)
	}
}
