package git

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// What each commit adds, for Secrets Management's search for values that
// look like secrets. Nothing is checked out, and no attribute, filter or
// external diff of the repository runs.

const (
	commitTime = 5 * time.Minute
	// commitRoom is the most the fetched history may take on disk, and
	// commitDiff the most of its changes that is read at a time.
	commitRoom = 1 << 30
	commitDiff = 256 << 20
	// commitFile is the most of one file's added lines that is read.
	commitFile = 1 << 20
	// commitFirst is how much history is fetched while that is enough.
	commitFirst = 50
)

// CommitText is the lines a commit adds to one file.
type CommitText struct {
	Commit, URL, Path string
	At                time.Time
	// Whole: the commit is the oldest one fetched, so these are all lines
	// of the file, which this or an earlier commit added.
	Whole bool
	Body  string
	// Lines are the numbers of Body's lines in the file.
	Lines []int
}

// CommitRead is how far the commits of a branch were read.
type CommitRead struct {
	Head    string
	Commits int
	// Partial: more had changed than is read at a time.
	Partial bool
}

// ScanRepo is a repository whose commits may be read.
type ScanRepo struct{ ID, Name, Branch string }

// ScanRepos lists the platform's repositories.
func (m *Module) ScanRepos(ctx context.Context) ([]ScanRepo, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,CASE WHEN commit_pin<>'' THEN commit_pin ELSE branch END FROM git_repositories WHERE tenant_id=1 ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ScanRepo])
}

// CommitTexts visits what the commits after since add to the repository's
// branch, oldest first: the last limit commits when since is empty or no
// longer part of the branch.
func (m *Module) CommitTexts(ctx context.Context, id, since string, limit int, visit func(CommitText)) (CommitRead, error) {
	r, c, err := m.Credentials(ctx, id)
	if err != nil {
		return CommitRead{}, err
	}
	return commitTexts(ctx, r, c, since, limit, visit)
}

func commitTexts(ctx context.Context, r Repo, c Credential, since string, limit int, visit func(CommitText)) (out CommitRead, err error) {
	ctx, cancel := context.WithTimeout(ctx, commitTime)
	defer cancel()
	ref := strings.ToLower(r.Commit)
	if ref == "" {
		if out.Head, err = RemoteHead(ctx, r, c); err != nil {
			return out, err
		}
		ref = "refs/heads/" + r.Branch
	} else {
		out.Head = ref
	}
	if out.Head == since {
		return out, nil
	}
	t, err := newTree(ctx, c)
	if err != nil {
		return out, err
	}
	defer t.Close()
	if _, err = t.run(4096, "init", "--bare", "."); err != nil {
		return out, err
	}
	// The repository's own attributes could call a file binary and so hide
	// it. These come before them, and leave it to Git to see what is text.
	if err = os.MkdirAll(filepath.Join(t.dir, "info"), 0o700); err == nil {
		err = os.WriteFile(filepath.Join(t.dir, "info", "attributes"), []byte("* !diff !text !textconv\n"), 0o600)
	}
	if err != nil {
		return out, errors.New("Could not prepare a folder for the repository")
	}
	var over atomic.Bool
	watching, stop := context.WithCancel(ctx)
	dirs, done := make(chan string, 1), make(chan struct{})
	dirs <- t.dir
	go watchSize(watching, dirs, commitRoom, &over, cancel, done)
	defer func() {
		stop()
		<-done
		if over.Load() {
			err = ErrTooLarge
		}
	}()
	known := func() bool {
		if !fullSHA.MatchString(since) {
			return false
		}
		_, err := t.run(128, "merge-base", "--is-ancestor", since, "FETCH_HEAD")
		return err == nil
	}
	depth := limit
	if since != "" {
		depth = min(limit, commitFirst)
	}
	for {
		if _, err = t.run(4096, "fetch", "--no-tags", "--depth="+strconv.Itoa(depth), "--", r.URL, ref); err != nil {
			return out, err
		}
		if known() || depth == limit {
			break
		}
		depth = limit
	}
	head, err := t.run(128, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return out, err
	}
	if out.Head = strings.TrimSpace(head); r.Commit != "" && out.Head != ref {
		return out, errors.New("Fetched commit did not match the requested pin")
	}
	oldest := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(t.dir, "shallow")); err == nil {
		for _, sha := range strings.Fields(string(b)) {
			oldest[sha] = true
		}
	}
	args := []string{"-c", "core.quotePath=false", "-c", "diff.suppressBlankEmpty=false", "log", "--topo-order", "--reverse", "-p", "-U0", "--root", "--diff-merges=first-parent", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames",
		"--src-prefix=a/", "--dst-prefix=b/", "--format=%x00%H %cI", out.Head}
	if known() {
		args = append(args, "^"+since)
	} else if since != "" && len(oldest) > 0 {
		out.Partial = true
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(t.stream(pw, append(args, "--")...)) }()
	err = readCommits(pr, commitDiff, &out, func(x CommitText) {
		x.URL, x.Whole = CommitURL(r, x.Commit), oldest[x.Commit]
		visit(x)
	})
	pr.CloseWithError(io.ErrClosedPipe)
	if err != nil && ctx.Err() == nil && !over.Load() {
		err = errors.New("Could not read the repository's commits")
	}
	return out, err
}

// readCommits reads "git log -p -U0" with the format commitTexts asks for.
// It counts each hunk's lines, so a file cannot pretend to be a header.
func readCommits(in io.Reader, most int64, out *CommitRead, visit func(CommitText)) error {
	limited := &io.LimitedReader{R: in, N: most}
	br := bufio.NewReaderSize(limited, 64<<10)
	var cur CommitText
	var body strings.Builder
	flush := func() {
		if cur.Path != "" && body.Len() > 0 {
			cur.Body = strings.ToValidUTF8(body.String(), "?")
			visit(cur)
		}
		cur.Path, cur.Body, cur.Lines = "", "", nil
		body.Reset()
	}
	// line reads one line, of which it keeps what fits.
	line := func() (string, bool, error) {
		var s []byte
		cut := false
		for {
			part, more, err := br.ReadLine()
			if err != nil {
				return "", false, err
			}
			if room := commitFile + 1 - len(s); len(part) > room {
				part, cut = part[:max(room, 0)], true
			}
			s = append(s, part...)
			if !more {
				return string(s), cut, nil
			}
		}
	}
	removed, added, at := 0, 0, 0
	for {
		s, cut, err := line()
		if errors.Is(err, io.EOF) {
			flush()
			if limited.N <= 0 {
				out.Partial = true
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case removed > 0 && strings.HasPrefix(s, "-"):
			removed--
		case added > 0 && strings.HasPrefix(s, "+"):
			added--
			if cut || body.Len()+len(s) > commitFile {
				out.Partial = true
			} else if cur.Path != "" {
				body.WriteString(s[1:])
				body.WriteByte('\n')
				cur.Lines = append(cur.Lines, at)
			}
			at++
		case strings.HasPrefix(s, "\x00"):
			flush()
			sha, when, _ := strings.Cut(s[1:], " ")
			cur = CommitText{Commit: sha}
			cur.At, _ = time.Parse(time.RFC3339, when)
			cur.At = cur.At.UTC()
			out.Commits++
		case strings.HasPrefix(s, "diff --git "):
			flush()
		case strings.HasPrefix(s, "+++ "):
			cur.Path = diffPath(s[4:])
		case strings.HasPrefix(s, "@@ "):
			// @@ -from,count +from,count @@
			f := strings.Fields(s)
			if len(f) < 3 {
				return errors.New("not a diff")
			}
			_, removed = hunk(f[1])
			at, added = hunk(f[2])
		}
	}
}

func hunk(s string) (from, count int) {
	a, b, ok := strings.Cut(s[1:], ",")
	from, _ = strconv.Atoi(a)
	count = 1
	if ok {
		count, _ = strconv.Atoi(b)
	}
	return from, count
}

// diffPath is the path of a "+++" line; empty for a deleted file.
func diffPath(s string) string {
	s = strings.TrimSuffix(s, "\t")
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
	}
	p, ok := strings.CutPrefix(s, "b/")
	if !ok {
		return ""
	}
	return p
}
