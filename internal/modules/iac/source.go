package iac

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	hcljson "github.com/hashicorp/hcl/v2/json"
	"github.com/zclconf/go-cty/cty"
)

// RunUID is the user the plan runs as inside its container: nobody, who
// owns only /work, /tmp and the files Core copies in.
const RunUID = 65534

// limits bound what Core copies from a repository into a run.
type limits struct {
	MaxBytes int64 // the whole source
	MaxFile  int64 // one file
	MaxFiles int
	// Resolve resolves module and provider source hosts, so a name for an
	// inside address is refused; nil resolves nothing.
	Resolve func(host string) []net.IP
	// BuiltinState refuses override files that set a backend or cloud
	// block: Core's own override keeps the state with WeManageIt.
	BuiltinState bool
	// Playbook: an Ansible or Pulumi project, which has no Terraform
	// dependency lock file.
	Playbook bool
}

func (s Settings) limits() limits {
	return limits{MaxBytes: int64(s.MaxSourceMB) << 20, MaxFile: int64(s.MaxFileMB) << 20, MaxFiles: s.MaxFiles}
}

// dropped are names the repository may not bring into a run: Git's own
// folder, the tool's working data, CLI configuration and plugin folders
// (which could point providers, plugins and credentials elsewhere, or be
// an implied provider mirror), and Core's own folders.
func dropped(name string) bool {
	for _, part := range strings.Split(name, "/") {
		switch strings.ToLower(part) {
		case ".git", ".terraform", ".terraformrc", "terraform.rc", ".tofurc", "tofu.rc", "terraform.d", ".terraform.d", ".wmi-data", ".wmi-out", ".wmi-home", ".wmi-state", ".wmi-in", ".terraform.tfstate.lock.info":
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
	resolve := cachedResolve(lim.Resolve)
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
		if configFile(name) {
			// Every configuration file is checked, so none may be too
			// large to check.
			if h.Size > maxConfigFile {
				return c, fmt.Errorf("%s is larger than %d MB; configuration files are checked whole and may not be larger", name, maxConfigFile>>20)
			}
			var body bytes.Buffer
			if _, err = io.Copy(io.MultiWriter(tw, &body), io.LimitReader(tr, h.Size)); err != nil {
				return c, err
			}
			n, err := checkSources(name, body.Bytes(), resolve)
			if err != nil {
				return c, err
			}
			if lim.BuiltinState && overrideFile(name) && setsBackend(name, body.Bytes()) {
				return c, fmt.Errorf("%s sets a backend in an override file; an environment with built-in state keeps its state with WeManageIt, so remove it", name)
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
	if !c.LockFile && !lim.Playbook {
		return c, errors.New("Commit the dependency lock file (.terraform.lock.hcl) in the project's folder: providers are checked against it, and a run without it is refused")
	}
	return c, tw.Close()
}

// maxConfigFile bounds one configuration file: larger ones are refused,
// as every configuration file is read and checked.
const maxConfigFile = 4 << 20

// overrideFile reports whether a configuration file is an override file,
// which the tool merges over the others.
func overrideFile(name string) bool {
	base := strings.ToLower(path.Base(name))
	for _, s := range []string{".tf", ".tf.json", ".tofu", ".tofu.json"} {
		if stem, ok := strings.CutSuffix(base, s); ok {
			return stem == "override" || strings.HasSuffix(stem, "_override")
		}
	}
	return false
}

// setsBackend reports whether a configuration file has a terraform block
// with a backend or cloud block; one that cannot be read counts as one.
func setsBackend(file string, body []byte) bool {
	var f *hcl.File
	var diags hcl.Diagnostics
	if strings.HasSuffix(strings.ToLower(file), ".json") {
		f, diags = hcljson.Parse(body, file)
	} else {
		f, diags = hclsyntax.ParseConfig(body, file, hcl.InitialPos)
	}
	if diags.HasErrors() {
		return true
	}
	content, _, _ := f.Body.PartialContent(rootSchema)
	for _, b := range content.Blocks {
		if b.Type != "terraform" {
			continue
		}
		inner, _, _ := b.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "backend", LabelNames: []string{"type"}}, {Type: "cloud"}}})
		if inner != nil && len(inner.Blocks) > 0 {
			return true
		}
	}
	return false
}

// backendOverride is Core's override file for built-in state: the state is
// a local file Core copies in and reads back.
const backendOverride = "terraform {\n  backend \"local\" {\n    path = \"/work/.wmi-state/terraform.tfstate\"\n  }\n}\n"

// extraFile is a file Core copies into a run besides its script.
type extraFile struct {
	Name string
	Mode int64
	Body []byte
}

// configFile reports whether a file is configuration the tool reads.
func configFile(name string) bool {
	lower := strings.ToLower(name)
	for _, s := range []string{".tf", ".tf.json", ".tofu", ".tofu.json"} {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return false
}

// rootSchema is the part of a configuration file the check reads.
var rootSchema = &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "module", LabelNames: []string{"name"}}, {Type: "terraform"}}}

// checkModuleSources parses a configuration file (native syntax or JSON,
// escapes and all, as the tool does) and checks every module source and
// provider source in it, returning how many it found. Local paths must
// stay in the repository; remote sources may not use the file getter or
// name, or resolve to, inside addresses. It is a first check: the run's
// container and its network are what keep a plan from inside addresses.
func checkModuleSources(file, body string) (int, error) {
	return checkSources(file, []byte(body), nil)
}

func checkSources(file string, body []byte, resolve func(string) []net.IP) (int, error) {
	var f *hcl.File
	var diags hcl.Diagnostics
	if strings.HasSuffix(strings.ToLower(file), ".json") {
		f, diags = hcljson.Parse(body, file)
	} else {
		f, diags = hclsyntax.ParseConfig(body, file, hcl.InitialPos)
	}
	if diags.HasErrors() {
		return 0, fmt.Errorf("%s could not be read as configuration: %s", file, diags[0].Summary)
	}
	content, _, diags := f.Body.PartialContent(rootSchema)
	if diags.HasErrors() {
		return 0, fmt.Errorf("%s could not be read as configuration: %s", file, diags[0].Summary)
	}
	n := 0
	for _, b := range content.Blocks {
		switch b.Type {
		case "module":
			attrs, _, diags := b.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "source"}}})
			if diags.HasErrors() {
				return n, fmt.Errorf("%s: module %s could not be read: %s", file, b.Labels[0], diags[0].Summary)
			}
			a, ok := attrs.Attributes["source"]
			if !ok {
				continue
			}
			n++
			v, diags := a.Expr.Value(nil)
			if diags.HasErrors() || v.IsNull() || !v.IsKnown() || !v.Type().Equals(cty.String) {
				return n, fmt.Errorf("%s: module %s: a module source must be a plain string", file, b.Labels[0])
			}
			if err := checkModuleSource(file, v.AsString(), resolve); err != nil {
				return n, fmt.Errorf("%s: %w", file, err)
			}
		case "terraform":
			inner, _, diags := b.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "required_providers"}}})
			if diags.HasErrors() {
				continue
			}
			for _, rp := range inner.Blocks {
				attrs, diags := rp.Body.JustAttributes()
				if diags.HasErrors() {
					continue
				}
				for name, a := range attrs {
					v, diags := a.Expr.Value(nil)
					if diags.HasErrors() || v.IsNull() || !v.IsKnown() || !v.Type().IsObjectType() {
						continue
					}
					if !v.Type().HasAttribute("source") {
						continue
					}
					s := v.GetAttr("source")
					if s.IsNull() || !s.IsKnown() || !s.Type().Equals(cty.String) {
						return n, fmt.Errorf("%s: provider %s: a provider source must be a plain string", file, name)
					}
					n++
					if err := checkProviderSource(s.AsString(), resolve); err != nil {
						return n, fmt.Errorf("%s: provider %s: %w", file, name, err)
					}
				}
			}
		}
	}
	return n, nil
}

// checkProviderSource checks a provider source address's host, when it
// names one (host/namespace/type).
func checkProviderSource(src string, resolve func(string) []net.IP) error {
	parts := strings.Split(strings.TrimSpace(src), "/")
	if len(parts) == 3 {
		if blockedName(parts[0], resolve) {
			return fmt.Errorf("provider source %q calls an inside address", src)
		}
	}
	return nil
}

// blockedName reports whether a host is an inside address, or a name that
// resolves to one.
func blockedName(host string, resolve func(string) []net.IP) bool {
	if blockedHost(host) {
		return true
	}
	h := strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = strings.Trim(hh, "[]")
	}
	if resolve == nil || net.ParseIP(h) != nil {
		return false
	}
	for _, ip := range resolve(h) {
		if blockedHost(ip.String()) {
			return true
		}
	}
	return false
}

func checkModuleSource(file, src string, resolve func(string) []net.IP) error {
	src = strings.TrimSpace(src)
	if src == "" || strings.ContainsAny(src, "\x00\r\n") {
		return errors.New("a module source is empty")
	}
	if strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") || src == "." || src == ".." {
		joined := path.Join(path.Dir(file), src)
		if joined == ".." || strings.HasPrefix(joined, "../") || strings.Contains(src, "\\") {
			return fmt.Errorf("module source %q leaves the repository", src)
		}
		return nil
	}
	if strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~") || strings.HasPrefix(src, "\\") || (len(src) > 1 && src[1] == ':') {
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
	if host != "" && blockedName(host, resolve) {
		return fmt.Errorf("module source %q calls an inside address", src)
	}
	return nil
}

// lookupHost resolves a module source's host for the check, briefly.
var lookupHost = func(host string) []net.IP {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out
}

// cachedResolve resolves each host once, and at most 64 hosts per source.
func cachedResolve(resolve func(string) []net.IP) func(string) []net.IP {
	if resolve == nil {
		return nil
	}
	seen := map[string][]net.IP{}
	return func(host string) []net.IP {
		if ips, ok := seen[host]; ok {
			return ips
		}
		if len(seen) >= 64 {
			return nil
		}
		ips := resolve(host)
		seen[host] = ips
		return ips
	}
}

// runFiles are Core's own files in the container: the script, the CLI
// configuration and the run's environment (read once and deleted).
func runFiles(env map[string]string, extra ...extraFile) ([]byte, error) {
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
	for _, f := range extra {
		files = append(files, struct {
			name string
			mode int64
			body string
		}{f.Name, f.Mode, string(f.Body)})
	}
	for _, dir := range []string{"work/.wmi-state/", "work/.wmi-in/", "work/.wmi-in/ssh/", "work/.wmi-in/vault/", "wmi/callbacks/"} {
		if err := tw.WriteHeader(&tar.Header{Name: dir, Typeflag: tar.TypeDir, Mode: 0o700, Uid: RunUID, Gid: RunUID, ModTime: now, Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
	}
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

// cliConfig is the tool's CLI configuration: no update checks, and
// providers installed only from their registries (checked against the
// project's lock file): an explicit installation leaves no implied local
// mirror such as terraform.d/plugins.
const cliConfig = "disable_checkpoint = true\nprovider_installation {\n  direct {}\n}\n"

// runScript runs the plan, or applies a saved plan file (WMI_MODE apply).
// For Ansible it checks the playbook (--check), runs it (apply), lists
// its hosts and tasks without connecting (list), or only checks its syntax
// (an untrusted run, which has no hosts). --diff only when the environment
// shows diffs. Exit statuses are ansible-core's (2.17, checked against
// its source): 0 ok, 1 error, 2 failed hosts, 4 unreachable hosts or a
// parser error, 5 an options error, 8 a play broken by failures, 99 an
// interrupt, 250 an unexpected error. A run that started tasks and then
// failed is 14 (failed partway); one that never started a task is 16.
// Every value comes from /wmi/env, which it reads once and deletes; Core
// never puts a value into this text.
const runScript = `#!/bin/sh
# WeManageIt plan runner, written by Core.
set -u
umask 077
set -a
. /wmi/env
set +a
rm -f /wmi/env
# The time limit, inside the container too: everything the run started
# is killed when it passes, whatever happens to Core or the runner.
( sleep "$WMI_TIMEOUT"; echo "The plan reached its time limit inside the container."; kill -KILL -1 ) &
mkdir -p /work/.wmi-out "$TF_DATA_DIR" "$HOME"
cd "/work/$WMI_PATH" || { echo "The project folder is not in the commit."; exit 3; }
if [ "${WMI_MODE:-plan}" = "scan" ]; then
  # A configuration scan, in its own container from the scanner's image,
  # with the commit only: no variables, no Credentials, no network. Core's
  # own configuration takes the place of any in the repository, so it
  # cannot load plugins or checks, or ignore findings. The scanner's exit
  # status only says it found something: its findings file is the result.
  # The copy Core gave it holds no scanner configuration or ignore files
  # and no inline suppressions; the scanner runs from an empty folder of
  # Core's, with no plugins, and is given the project folder.
  echo "WMI_STEP scan $WMI_SCANNER"
  rm -f /work/.wmi-out/scan.json
  dir="/work/$WMI_PATH"
  mkdir -p /tmp/wmi-scan/plugins && cd /tmp/wmi-scan || exit 3
  export HOME=/tmp/wmi-scan TFLINT_PLUGIN_DIR=/tmp/wmi-scan/plugins
  case "$WMI_SCANNER" in
  tflint) tflint --chdir="$dir" --config=/wmi/tflint.hcl --format=json --no-color > /work/.wmi-out/scan.json ;;
  checkov) checkov --config-file /wmi/checkov.yaml --directory "$dir" --output json --skip-download > /work/.wmi-out/scan.json ;;
  trivy) trivy config --config /wmi/trivy.yaml --ignorefile /wmi/trivyignore --format json --quiet --skip-check-update --show-suppressed --output /work/.wmi-out/scan.json "$dir" ;;
  *) echo "Unknown scanner."; exit 3 ;;
  esac
  [ -s /work/.wmi-out/scan.json ] || { echo "The scanner wrote no findings."; exit 15; }
  exit 0
fi
if [ "$WMI_TOOL" = "ansible" ]; then
  : > /work/.wmi-out/plan.bin
  : > /work/.wmi-out/plan.json
  [ -f "$WMI_PLAYBOOK" ] || { echo "The playbook $WMI_PLAYBOOK is not in the project folder."; exit 3; }
  set -- -i /work/.wmi-in/inventory.json
  [ -n "$WMI_LIMIT" ] && set -- "$@" --limit "$WMI_LIMIT"
  [ -n "$WMI_TAGS" ] && set -- "$@" --tags "$WMI_TAGS"
  [ -s /work/.wmi-in/extra.json ] && set -- "$@" -e @/work/.wmi-in/extra.json
  # Core's connection settings come last: they win over everything else.
  [ -s /work/.wmi-in/connection.json ] && set -- "$@" -e @/work/.wmi-in/connection.json
  for v in /work/.wmi-in/vault/*; do
    [ -f "$v" ] && set -- "$@" --vault-id "${v##*/}@$v"
  done
  [ -n "${WMI_DIFF:-}" ] && set -- "$@" --diff
  case "${WMI_MODE:-plan}" in
  syntax)
    echo "WMI_STEP syntax-check"
    ansible-playbook "$@" --syntax-check "$WMI_PLAYBOOK" || exit 12
    echo "WMI_PLAYBOOK_EXIT 0"
    exit 0 ;;
  list)
    echo "WMI_STEP syntax-check"
    ansible-playbook "$@" --syntax-check "$WMI_PLAYBOOK" || exit 12
    echo "WMI_STEP list"
    ansible-playbook "$@" --list-hosts --list-tasks "$WMI_PLAYBOOK" || exit 12
    echo "WMI_PLAYBOOK_EXIT 0"
    exit 0 ;;
  apply)
    echo "WMI_STEP playbook"
    ansible-playbook "$@" "$WMI_PLAYBOOK"
    code=$?
    case "$code" in
    0) echo "WMI_APPLY_DONE"; exit 0 ;;
    4|5) [ -s /work/.wmi-out/plan.json ] && exit 14; exit 16 ;;
    *) exit 14 ;;
    esac ;;
  *)
    echo "WMI_STEP check"
    ansible-playbook "$@" --check "$WMI_PLAYBOOK"
    code=$?
    case "$code" in
    0|2|8) ;;
    4) [ -s /work/.wmi-out/plan.json ] || exit 12 ;;
    *) exit 12 ;;
    esac
    echo "WMI_PLAYBOOK_EXIT $code"
    exit 0 ;;
  esac
fi
if [ "$WMI_TOOL" = "pulumi" ]; then
  # Pulumi: the stack is the environment's, in the backend its settings
  # name. A preview saves its plan (an update plan, so the apply does
  # exactly what was previewed) and writes its JSON; an apply runs that
  # plan only.
  # Plugins run from Pulumi's home, so it is on the run's disk (which
  # allows programs and is bounded), not the noexec /tmp; plugins the
  # image ships are kept.
  shipped=""
  for d in "${PULUMI_HOME:-}" /root/.pulumi /home/pulumi/.pulumi; do
    if [ -n "$d" ] && [ -d "$d/plugins" ]; then shipped="$d/plugins"; break; fi
  done
  export PULUMI_SKIP_UPDATE_CHECK=true PULUMI_EXPERIMENTAL=true PULUMI_SKIP_CONFIRMATIONS=true PULUMI_HOME=/work/.wmi-pulumi
  mkdir -p "$PULUMI_HOME/plugins"
  if [ -n "$shipped" ]; then
    for p in "$shipped"/*; do [ -e "$p" ] && ln -s "$p" "$PULUMI_HOME/plugins/"; done
  fi
  set -- --non-interactive --color never --stack "$WMI_WORKSPACE"
  if [ "${WMI_MODE:-plan}" = "apply" ]; then
    echo "WMI_STEP apply"
    pulumi up "$@" --yes --skip-preview --plan /work/.wmi-in/plan.bin
    code=$?
    pulumi stack output "$@" --json > /work/.wmi-out/outputs.json 2>/dev/null || true
    [ "$code" = 0 ] || exit 14
    echo "WMI_APPLY_DONE"
    exit 0
  fi
  echo "WMI_STEP preview"
  rm -f /work/.wmi-out/plan.json /work/.wmi-out/plan.bin
  pulumi preview "$@" --save-plan /work/.wmi-out/plan.bin || exit 12
  [ -s /work/.wmi-out/plan.bin ] || { echo "Pulumi saved no plan."; exit 12; }
  echo "WMI_PLAN_EXIT 0"
  exit 0
fi
if [ "${WMI_MODE:-plan}" = "show" ]; then
  # A fresh container that runs no repository code: it reads the sealed
  # plan file Core gave it, with providers installed from the lock file.
  echo "WMI_STEP show"
  echo "$WMI_PLAN_SHA256  /work/.wmi-in/plan.bin" | sha256sum -c - >/dev/null 2>&1 || { echo "The plan file is not the sealed one."; exit 13; }
  "$WMI_TOOL" init -input=false -no-color -lockfile=readonly -backend=false >/dev/null || exit 10
  "$WMI_TOOL" show -json -no-color /work/.wmi-in/plan.bin > /work/.wmi-out/plan.json || exit 13
  if [ -n "${WMI_COST:-}" ]; then
    # An estimate is optional: it never fails the plan.
    echo "WMI_STEP cost"
    if command -v infracost >/dev/null 2>&1; then
      infracost breakdown --path /work/.wmi-out/plan.json --format json --out-file /work/.wmi-out/cost.json --no-color >/dev/null 2>&1 ||
        { echo "The cost estimate failed."; rm -f /work/.wmi-out/cost.json; }
    else
      echo "The runner image has no infracost, so there is no cost estimate."
    fi
  fi
  exit 0
fi
echo "WMI_STEP init"
"$WMI_TOOL" init -input=false -no-color -lockfile=readonly $WMI_BACKEND_FLAG || exit 10
if [ -n "$WMI_WORKSPACE" ]; then
  "$WMI_TOOL" workspace select -no-color "$WMI_WORKSPACE" || { echo "The workspace $WMI_WORKSPACE does not exist in the backend. Plans never create one: create it outside WeManageIt, or change the environment."; exit 11; }
fi
if [ "${WMI_MODE:-plan}" = "apply" ]; then
  # Exactly the saved plan file: the tool refuses it if the state moved on.
  echo "WMI_STEP apply"
  "$WMI_TOOL" apply -input=false -no-color -lock-timeout=120s /work/.wmi-in/plan.bin
  code=$?
  "$WMI_TOOL" output -json -no-color > /work/.wmi-out/outputs.json 2>/dev/null || true
  [ "$code" = 0 ] || exit 14
  echo "WMI_APPLY_DONE"
  exit 0
fi
echo "WMI_STEP plan"
# Only the plan file comes out of this container: its JSON and the cost
# estimate are made in a fresh one, where no repository code runs.
rm -f /work/.wmi-out/plan.json /work/.wmi-out/cost.json
"$WMI_TOOL" plan -input=false -no-color -lock-timeout=120s -detailed-exitcode -out=/work/.wmi-out/plan.bin
code=$?
case "$code" in 0|2) ;; *) exit 12 ;; esac
echo "WMI_PLAN_EXIT $code"
exit 0
`
