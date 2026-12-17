package iac

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

// RunUID is the user the plan runs as inside its container: nobody, who
// owns only /work, /tmp and the files Core copies in.
const RunUID = 65534

// limits bound what Core copies from a repository into a run.
type limits struct {
	MaxBytes int64 // the whole source
	MaxFile  int64 // one file
	MaxFiles int
}

func (s Settings) limits() limits {
	return limits{MaxBytes: int64(s.MaxSourceMB) << 20, MaxFile: int64(s.MaxFileMB) << 20, MaxFiles: s.MaxFiles}
}

// dropped are names the repository may not bring into a run: Git's own
// folder, the tool's working data and CLI configuration (which could point
// providers, plugins and credentials elsewhere), and Core's own folders.
func dropped(name string) bool {
	for _, part := range strings.Split(name, "/") {
		switch strings.ToLower(part) {
		case ".git", ".terraform", ".terraformrc", "terraform.rc", ".tofurc", "tofu.rc", ".wmi-data", ".wmi-out", ".wmi-home":
			return true
		}
	}
	return false
}

// sourceCheck is what checkSource learnt about a repository's files.
type sourceCheck struct {
	Files     int
	Bytes     int64
	LockFile  bool
	Dropped   []string
	TFFiles   int
	ModuleSrc int
}

// prepareSource reads the commit's archive from r (git archive) and
// writes the archive copied into the container to w: every entry under
// work/, owned by RunUID, with plain permissions. It refuses links that
// leave the repository, hard links and devices, files over the limits,
// and module sources that read local files outside the repository or
// call inside addresses. The project path must hold the dependency lock
// file, so providers are checked against it.
func prepareSource(r io.Reader, w io.Writer, projectPath string, lim limits) (sourceCheck, error) {
	var c sourceCheck
	tr := tar.NewReader(r)
	tw := tar.NewWriter(w)
	now := time.Unix(0, 0)
	dirs := map[string]bool{}
	writeDir := func(name string) error {
		if dirs[name] {
			return nil
		}
		dirs[name] = true
		return tw.WriteHeader(&tar.Header{Name: "work/" + name + "/", Typeflag: tar.TypeDir, Mode: 0o755, Uid: RunUID, Gid: RunUID, ModTime: now, Format: tar.FormatPAX})
	}
	if err := tw.WriteHeader(&tar.Header{Name: "work/", Typeflag: tar.TypeDir, Mode: 0o700, Uid: RunUID, Gid: RunUID, ModTime: now, Format: tar.FormatPAX}); err != nil {
		return c, err
	}
	parents := func(name string) error {
		parts := strings.Split(name, "/")
		for i := 1; i < len(parts); i++ {
			if err := writeDir(strings.Join(parts[:i], "/")); err != nil {
				return err
			}
		}
		return nil
	}
	lockPath := ".terraform.lock.hcl"
	if projectPath != "." {
		lockPath = projectPath + "/" + lockPath
	}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return c, errors.New("Could not read the repository archive")
		}
		if h.Typeflag == tar.TypeXGlobalHeader || h.Typeflag == tar.TypeXHeader {
			continue
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "" || name == "." {
			continue
		}
		if len(name) > 1024 || strings.HasPrefix(name, "/") || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\x00\\") {
			return c, fmt.Errorf("The repository holds a path Core does not copy: %q", name)
		}
		if dropped(name) {
			c.Dropped = append(c.Dropped, name)
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err = parents(name); err != nil {
				return c, err
			}
			if err = writeDir(name); err != nil {
				return c, err
			}
			continue
		case tar.TypeSymlink:
			target := h.Linkname
			if target == "" || strings.HasPrefix(target, "/") || strings.ContainsAny(target, "\x00\\") {
				return c, fmt.Errorf("%s links outside the repository", name)
			}
			resolved := path.Join(path.Dir(name), target)
			if resolved == ".." || strings.HasPrefix(resolved, "../") || dropped(resolved) {
				return c, fmt.Errorf("%s links outside the repository", name)
			}
			if err = parents(name); err != nil {
				return c, err
			}
			if err = tw.WriteHeader(&tar.Header{Name: "work/" + name, Typeflag: tar.TypeSymlink, Linkname: target, Mode: 0o777, Uid: RunUID, Gid: RunUID, ModTime: now, Format: tar.FormatPAX}); err != nil {
				return c, err
			}
			c.Files++
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			return c, fmt.Errorf("%s is not a file, folder or link inside the repository", name)
		}
		c.Files++
		if c.Files > lim.MaxFiles {
			return c, fmt.Errorf("The repository has more than %d files", lim.MaxFiles)
		}
		if h.Size > lim.MaxFile {
			return c, fmt.Errorf("%s is larger than %d MB", name, lim.MaxFile>>20)
		}
		c.Bytes += h.Size
		if c.Bytes > lim.MaxBytes {
			return c, fmt.Errorf("The repository is larger than %d MB", lim.MaxBytes>>20)
		}
		mode := int64(0o644)
		if h.Mode&0o111 != 0 {
			mode = 0o755
		}
		if err = parents(name); err != nil {
			return c, err
		}
		if err = tw.WriteHeader(&tar.Header{Name: "work/" + name, Typeflag: tar.TypeReg, Size: h.Size, Mode: mode, Uid: RunUID, Gid: RunUID, ModTime: now, Format: tar.FormatPAX}); err != nil {
			return c, err
		}
		lower := strings.ToLower(name)
		if (strings.HasSuffix(lower, ".tf") || strings.HasSuffix(lower, ".tf.json") || strings.HasSuffix(lower, ".tofu") || strings.HasSuffix(lower, ".tofu.json")) && h.Size <= 4<<20 {
			var body bytes.Buffer
			if _, err = io.Copy(io.MultiWriter(tw, &body), io.LimitReader(tr, h.Size)); err != nil {
				return c, err
			}
			n, err := checkModuleSources(name, body.String())
			if err != nil {
				return c, err
			}
			c.TFFiles++
			c.ModuleSrc += n
		} else if _, err = io.Copy(tw, io.LimitReader(tr, h.Size)); err != nil {
			return c, err
		}
		if name == lockPath {
			c.LockFile = true
		}
	}
	if projectPath != "." && !dirs[projectPath] {
		return c, fmt.Errorf("The folder %s is not in the commit", projectPath)
	}
	if !c.LockFile {
		return c, errors.New("Commit the dependency lock file (.terraform.lock.hcl) in the project's folder: providers are checked against it, and a run without it is refused")
	}
	return c, tw.Close()
}

// sourceAttr finds source = "…" in HCL and "source": "…" in JSON.
var sourceAttr = regexp.MustCompile(`(?m)(?:^|[\s{,])"?source"?\s*[=:]\s*"([^"\n]{0,1000})"`)

// checkModuleSources checks every module (and provider) source in a file
// and returns how many it found. Local paths must stay in the repository;
// remote sources may not use the file getter or name inside addresses.
func checkModuleSources(file, body string) (int, error) {
	n := 0
	for _, m := range sourceAttr.FindAllStringSubmatch(body, -1) {
		n++
		if err := checkModuleSource(file, m[1]); err != nil {
			return n, fmt.Errorf("%s: %w", file, err)
		}
	}
	return n, nil
}

func checkModuleSource(file, src string) error {
	src = strings.TrimSpace(src)
	if src == "" || strings.ContainsAny(src, "\x00\r") {
		return errors.New("a module source is empty")
	}
	// Interpolation in a source is refused by the tool; leave it to say so.
	if strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") || src == "." || src == ".." {
		joined := path.Join(path.Dir(file), src)
		if joined == ".." || strings.HasPrefix(joined, "../") {
			return fmt.Errorf("module source %q leaves the repository", src)
		}
		return nil
	}
	if strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~") || (len(src) > 1 && src[1] == ':') {
		return fmt.Errorf("module source %q reads a local file outside the repository", src)
	}
	rest := src
	if getter, after, ok := strings.Cut(src, "::"); ok && !strings.Contains(getter, "/") {
		if strings.EqualFold(getter, "file") {
			return fmt.Errorf("module source %q reads local files", src)
		}
		rest = after
	}
	lower := strings.ToLower(rest)
	if strings.HasPrefix(lower, "file:") {
		return fmt.Errorf("module source %q reads local files", src)
	}
	host := ""
	switch {
	case strings.Contains(rest, "://"):
		u, err := url.Parse(rest)
		if err != nil {
			return fmt.Errorf("module source %q is not an address", src)
		}
		if u.Scheme == "file" {
			return fmt.Errorf("module source %q reads local files", src)
		}
		host = u.Hostname()
	case strings.Contains(rest, "@") && strings.Contains(rest, ":"):
		// git@host:path
		at := strings.Index(rest, "@")
		colon := strings.Index(rest[at:], ":")
		host = rest[at+1 : at+colon]
	default:
		first, _, _ := strings.Cut(rest, "/")
		if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
			host = first
		}
	}
	if host != "" && blockedHost(host) {
		return fmt.Errorf("module source %q calls an inside address", src)
	}
	return nil
}

// runFiles are Core's own files in the container: the script, the CLI
// configuration and the run's environment (read once and deleted).
func runFiles(env map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	now := time.Unix(0, 0)
	if err := tw.WriteHeader(&tar.Header{Name: "wmi/", Typeflag: tar.TypeDir, Mode: 0o700, Uid: RunUID, Gid: RunUID, ModTime: now, Format: tar.FormatPAX}); err != nil {
		return nil, err
	}
	files := []struct {
		name string
		mode int64
		body string
	}{{"wmi/run.sh", 0o500, runScript}, {"wmi/cli.tfrc", 0o400, cliConfig}, {"wmi/env", 0o400, envFile(env)}}
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Typeflag: tar.TypeReg, Size: int64(len(f.body)), Mode: f.mode, Uid: RunUID, Gid: RunUID, ModTime: now, Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			return nil, err
		}
	}
	err := tw.Close()
	return buf.Bytes(), err
}

// envFile writes assignments the script reads with set -a: every value in
// single quotes, so no value can run a command or add a flag.
func envFile(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString("='")
		b.WriteString(strings.ReplaceAll(env[k], "'", `'\''`))
		b.WriteString("'\n")
	}
	return b.String()
}

// cliConfig is the tool's CLI configuration: no update checks and the
// default provider installation (the registry, checked against the
// project's lock file).
const cliConfig = "disable_checkpoint = true\n"

// runScript runs the plan. Every value comes from /wmi/env, which it reads
// once and deletes; Core never puts a value into this text.
const runScript = `#!/bin/sh
# WeManageIt plan runner, written by Core.
set -u
umask 077
set -a
. /wmi/env
set +a
rm -f /wmi/env
mkdir -p /work/.wmi-out "$TF_DATA_DIR" "$HOME"
cd "/work/$WMI_PATH" || { echo "The project folder is not in the commit."; exit 3; }
echo "WMI_STEP init"
"$WMI_TOOL" init -input=false -no-color -lockfile=readonly $WMI_BACKEND_FLAG || exit 10
if [ -n "$WMI_WORKSPACE" ]; then
  "$WMI_TOOL" workspace select -or-create=true -no-color "$WMI_WORKSPACE" || exit 11
fi
echo "WMI_STEP plan"
"$WMI_TOOL" plan -input=false -no-color -lock-timeout=120s -detailed-exitcode -out=/work/.wmi-out/plan.bin
code=$?
case "$code" in 0|2) ;; *) exit 12 ;; esac
"$WMI_TOOL" show -json -no-color /work/.wmi-out/plan.bin > /work/.wmi-out/plan.json || exit 13
echo "WMI_PLAN_EXIT $code"
exit 0
`
