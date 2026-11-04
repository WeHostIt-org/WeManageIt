package stacks

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// Config drift reads a Git Stack's directory on its Server, never writing:
// the commit it holds and the Git blob hash of each file the repository
// tracks, so Core compares them with Git while file contents stay on the
// Server. Env files are read key by key, each value as an HMAC with a
// nonce Core chose for this check, so values are compared, never sent.

// Probe limits.
const (
	maxProbePaths  = 20000
	maxProbeFile   = 32 << 20
	maxProbeEnv    = 1 << 20
	maxProbeRead   = 1 << 20
	minProbeNonce  = 16
	maxGitHeadRead = 4096
)

var (
	probeProject = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)
	hexSHA       = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// BlobHash is a file's Git blob SHA-1, as git hash-object computes it.
func BlobHash(r io.Reader, size int64) (string, error) {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", size)
	n, err := io.Copy(h, r)
	if err != nil {
		return "", err
	}
	if n != size {
		return "", errors.New("the file changed while it was read")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// EnvHMAC is the hex HMAC-SHA256 of an env value with a check's nonce.
func EnvHMAC(nonce []byte, value string) string {
	mac := hmac.New(sha256.New, nonce)
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// EnvValues parses an env file as Compose reads it.
func EnvValues(text string) map[string]string { return parseEnv(text) }

// probeDirectory resolves the directory a drift check reads.
func (m *Module) probeDirectory(in agentprotocol.StackDriftRequest) (string, error) {
	if in.WorkingDirectory != "" {
		w := in.WorkingDirectory
		if !strings.HasPrefix(w, "/") || path.Clean(w) != w || w == "/" || strings.ContainsAny(w, "\x00\r\n\\") {
			return "", errors.New("Invalid working directory")
		}
		return allowedDirectory(w, m.StackDirs)
	}
	if !probeProject.MatchString(in.Project) || (in.EnvironmentID != "" && !uuidPattern.MatchString(in.EnvironmentID)) {
		return "", errors.New("Invalid project")
	}
	if m.ProjectsDir == "" {
		return "", errors.New(NoProjects)
	}
	base, err := filepath.Abs(m.ProjectsDir)
	if err != nil {
		return "", err
	}
	sub := in.Project
	if in.EnvironmentID != "" {
		sub = in.EnvironmentID + "/" + in.Project
	}
	return filepath.Join(base, filepath.FromSlash(sub)), nil
}

// probePath accepts a clean repository path outside .git.
func probePath(p string) bool {
	return p != "" && len(p) <= 4096 && path.Clean(p) == p && !path.IsAbs(p) && p != "." && p != ".." && !strings.HasPrefix(p, "../") &&
		p != ".git" && !strings.HasPrefix(p, ".git/") && !strings.ContainsAny(p, "\x00\\")
}

// Probe answers a "stack-drift" task on this Server.
func (m *Module) Probe(in agentprotocol.StackDriftRequest) agentprotocol.StackDriftResult {
	res := agentprotocol.StackDriftResult{Files: map[string]string{}}
	nonce, err := hex.DecodeString(in.Nonce)
	if in.Read == "" && (err != nil || len(nonce) < minProbeNonce) {
		res.Error = "Invalid check nonce"
		return res
	}
	if len(in.Paths) > maxProbePaths || len(in.EnvFiles) > 16 {
		res.Error = "Too many paths to check"
		return res
	}
	dir, err := m.probeDirectory(in)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Directory = dir
	root, err := os.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			res.Error = "The Stack's directory " + dir + " does not exist on this Server"
		} else {
			res.Error = err.Error()
		}
		return res
	}
	defer root.Close()
	res.Commit, res.Source = probeCommit(root)
	if in.Read != "" {
		if !probePath(in.Read) {
			res.Error = "Invalid path"
			return res
		}
		content, err := readLimited(root, in.Read, maxProbeRead)
		if err != nil {
			res.Error = err.Error()
			return res
		}
		if in.ReadEnv {
			content = MaskEnv(content)
		}
		res.Content = &content
		return res
	}
	for _, p := range in.Paths {
		if !probePath(p) {
			continue
		}
		res.Files[p] = probeHash(root, p)
	}
	for _, p := range in.EnvFiles {
		if !probePath(p) {
			continue
		}
		text, err := readLimited(root, p, maxProbeEnv)
		if err != nil {
			continue
		}
		if res.Env == nil {
			res.Env = map[string]map[string]string{}
		}
		keys := map[string]string{}
		for k, v := range parseEnv(text) {
			keys[k] = EnvHMAC(nonce, v)
		}
		res.Env[p] = keys
	}
	return res
}

// probeHash is a path's blob hash, or why there is none.
func probeHash(root *os.Root, p string) string {
	info, err := root.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return agentprotocol.DriftMissing
	case err != nil:
		return "error: " + err.Error()
	case info.IsDir():
		return agentprotocol.DriftDir
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := root.Readlink(p)
		if err != nil {
			return "error: " + err.Error()
		}
		sum, _ := BlobHash(strings.NewReader(target), int64(len(target)))
		return sum
	case !info.Mode().IsRegular():
		return "error: not a regular file"
	case info.Size() > maxProbeFile:
		return agentprotocol.DriftTooLarge
	}
	f, err := root.Open(p)
	if err != nil {
		return "error: " + err.Error()
	}
	defer f.Close()
	sum, err := BlobHash(f, info.Size())
	if err != nil {
		return "error: " + err.Error()
	}
	return sum
}

func readLimited(root *os.Root, p string, limit int64) (string, error) {
	info, err := root.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%s is not on the Server", p)
		}
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", p)
	}
	if info.Size() > limit {
		return "", fmt.Errorf("%s is larger than %d KiB", p, limit>>10)
	}
	f, err := root.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit))
	return string(b), err
}

// probeCommit is the commit a directory holds: WeManageIt's manifest, or
// a Git checkout's HEAD read from .git without running git (Komodo's
// clones under /etc/komodo).
func probeCommit(root *os.Root) (string, string) {
	if raw, err := root.ReadFile(projectManifest); err == nil {
		var mf struct{ Commit string }
		if json.Unmarshal(raw, &mf) == nil && hexSHA.MatchString(mf.Commit) {
			return mf.Commit, "manifest"
		}
	}
	if c := gitHead(root); c != "" {
		return c, "git"
	}
	return "", ""
}

func gitHead(root *os.Root) string {
	read := func(p string) string {
		s, err := readLimited(root, p, maxGitHeadRead)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(s)
	}
	head := read(".git/HEAD")
	if hexSHA.MatchString(head) {
		return head
	}
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok || !strings.HasPrefix(ref, "refs/") || path.Clean(ref) != ref || strings.Contains(ref, "..") {
		return ""
	}
	if sha := read(".git/" + ref); hexSHA.MatchString(sha) {
		return sha
	}
	packed, err := readLimited(root, ".git/packed-refs", 8<<20)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(packed, "\n") {
		if sha, name, ok := strings.Cut(strings.TrimSpace(line), " "); ok && name == ref && hexSHA.MatchString(sha) {
			return sha
		}
	}
	return ""
}

// RepositoryRoot is the directory on the Server that holds a Git Stack's
// repository when it has a working directory ("" otherwise: the project
// directory in the projects directory).
func RepositoryRoot(c Configuration) string {
	if c.WorkingDirectory == "" {
		return ""
	}
	return repositoryRoot(c)
}

// EnvPath is where a Git Stack's environment is written, relative to its
// run directory.
func (c Configuration) EnvPath() string { return c.envFilePath() }
