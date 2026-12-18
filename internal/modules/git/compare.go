package git

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// OpenTreeLimited is OpenTree with a bound on the room the fetched objects
// take on disk: a fetch past maxBytes is stopped. The caller bounds its
// time with ctx.
func OpenTreeLimited(ctx context.Context, r Repo, c Credential, commit string, maxBytes int64) (*Tree, error) {
	limited, cancel := context.WithCancel(ctx)
	var over atomic.Bool
	done := make(chan struct{})
	t, err := func() (*Tree, error) {
		dirs := make(chan string, 1)
		go watchSize(limited, dirs, maxBytes, &over, cancel, done)
		return openTreeIn(limited, r, c, commit, dirs)
	}()
	if err != nil {
		cancel()
		<-done
		if over.Load() {
			return nil, ErrTooLarge
		}
		return nil, err
	}
	// The watch keeps going while the tree is open (archives write no
	// objects, but nothing more may be fetched), and ends with it.
	t.stop = func() { cancel(); <-done }
	if over.Load() {
		t.Close()
		return nil, ErrTooLarge
	}
	return t, nil
}

// watchSize stops a fetch whose folder grows past limit.
func watchSize(ctx context.Context, dirs <-chan string, limit int64, over *atomic.Bool, stop func(), done chan<- struct{}) {
	defer close(done)
	var dir string
	select {
	case dir = <-dirs:
	case <-ctx.Done():
		return
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		var size int64
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if info, err := d.Info(); err == nil {
					size += info.Size()
				}
			}
			return nil
		})
		if size > limit {
			over.Store(true)
			stop()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// BranchHas checks that commit is the head of branch or one of its recent
// ancestors, with a fetch of the branch's history and no checkout.
func BranchHas(ctx context.Context, r Repo, c Credential, branch, commit string) error {
	commit = strings.ToLower(commit)
	if !fullSHA.MatchString(commit) || !ValidBranch(branch) {
		return errors.New("A full commit and a branch are required")
	}
	t, err := newTree(ctx, c)
	if err != nil {
		return err
	}
	defer t.Close()
	if _, err = t.run(4096, "init", "--bare", "."); err != nil {
		return err
	}
	return branchContains(t.run, r.URL, branch, commit)
}

// ChangedFile is one file a comparison changes: A, M, D, R or another
// git status letter.
type ChangedFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	// Shown says its changes are in the diff.
	Shown bool `json:"shown"`
}

// Comparison is what a commit changes against a branch: from their merge
// base when the branch's recent history has one, else from its head.
type Comparison struct {
	Base      string        `json:"base"`
	Commit    string        `json:"commit"`
	Files     []ChangedFile `json:"files"`
	Diff      string        `json:"diff"`
	Truncated bool          `json:"truncated"`
}

// Compare fetches a branch's recent history and a commit's, and lists the
// files the commit changes, with the diff of those show selects, up to
// limit bytes of diff. Nothing is checked out and no attribute, filter or
// external diff runs.
func Compare(ctx context.Context, r Repo, c Credential, branch, commit string, show func(path string) bool, limit int) (Comparison, error) {
	commit = strings.ToLower(commit)
	out := Comparison{Commit: commit, Files: []ChangedFile{}}
	if !fullSHA.MatchString(commit) || !ValidBranch(branch) {
		return out, errors.New("A full commit and a branch are required")
	}
	t, err := newTree(ctx, c)
	if err != nil {
		return out, err
	}
	defer t.Close()
	if _, err = t.run(4096, "init", "--bare", "."); err != nil {
		return out, err
	}
	if _, err = t.run(4096, "fetch", "--no-tags", "--depth=200", "--", r.URL, "+refs/heads/"+branch+":refs/wmi/base"); err != nil {
		return out, err
	}
	if _, err = t.run(4096, "fetch", "--no-tags", "--depth=200", "--", r.URL, commit); err != nil {
		return out, err
	}
	head, err := t.run(128, "rev-parse", "--verify", commit+"^{commit}")
	if err != nil || strings.TrimSpace(head) != commit {
		return out, errors.New("The commit was not found in the repository")
	}
	base, err := t.run(128, "merge-base", "refs/wmi/base", commit)
	if err != nil {
		base, err = t.run(128, "rev-parse", "--verify", "refs/wmi/base^{commit}")
		if err != nil {
			return out, err
		}
	}
	out.Base = strings.TrimSpace(base)
	flags := []string{"--literal-pathspecs", "-c", "core.quotePath=false", "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames"}
	listing, err := t.run(1<<20, append(flags, "--name-status", "-z", out.Base, commit)...)
	if err != nil {
		return out, err
	}
	parts := strings.Split(strings.TrimSuffix(listing, "\x00"), "\x00")
	for i := 0; i+1 < len(parts) && len(out.Files) < 2000; i += 2 {
		out.Files = append(out.Files, ChangedFile{Status: parts[i], Path: parts[i+1]})
	}
	left := limit
	var diff strings.Builder
	for i, f := range out.Files {
		if !show(f.Path) || !ValidPath(f.Path) {
			continue
		}
		if left <= 0 {
			out.Truncated = true
			break
		}
		d, err := t.run(left, append(flags, out.Base, commit, "--", f.Path)...)
		if err != nil {
			out.Truncated = true
			break
		}
		diff.WriteString(d)
		left -= len(d)
		out.Files[i].Shown = true
	}
	out.Diff = diff.String()
	return out, nil
}
